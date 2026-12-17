package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"log"
	"strings"
	"sync"
	"time"
)

type collaborationContextKey struct{}

type collaborationDispatcher struct {
	app  *app
	wake chan struct{}
}

func (a *app) collaborationDispatcher() *collaborationDispatcher {
	a.collaborationOnce.Do(func() { a.collaborationQueue = &collaborationDispatcher{app: a, wake: make(chan struct{}, 1)} })
	return a.collaborationQueue
}

func (d *collaborationDispatcher) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

type collaborationJob struct {
	ID, User, Collaboration, Kind, Body, Session, Bot, Turn     string
	Name, Persona, ExternalID, Prompt, TargetWorker, TargetTask string
	Targeted                                                    bool
	Actor                                                       actor
	Target                                                      cloudChatTarget
	EngineErr                                                   error
	WorkerID, LegacyReplyID                                     string
	Attempts                                                    int
	batch                                                       []string
	started                                                     time.Time
}

const receiptMaxAttempts = 3

// Receipts have no user message. Only when devices are bound do we wrap
// the claimed input. The turn ID is random and assigned after enqueue, so
// even JSON device text can't supply its own metadata. Restore the original
// text before any new claim or batch, including after a process restart.
const receiptInput = `(CASE WHEN starts_with(body,turn_id||':') THEN substr(body,length(turn_id)+2)::jsonb END)`
const releaseCollaborationTurn = `body=CASE WHEN kind='request' THEN body ELSE coalesce(` + receiptInput + `->>'body',body) END,turn_id=NULL`

// A job stays in PostgreSQL until the model response has committed. Before
// replaying an interrupted turn, startup fences its old capability and keeps
// the original user message ID, including for origin-session receipts.
func (a *app) recoverCollaborationTurns(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		// A committed handoff survives restart; only unclaimed requests requeue.
		exec(ctx, t, `WITH accepted AS (
			DELETE FROM bot_collaboration_turns q USING bot_collaborations c,bot_sessions s
			WHERE (c.user_id,c.id)=(q.user_id,q.collaboration_id) AND (s.user_id,s.id)=(q.user_id,q.session_id)
			 AND q.kind='request' AND q.turn_id IS NOT NULL
			 AND (c.status IN ('completed','failed') OR (c.status IN ('running','waiting_user') AND `+collaborationHasPending+`))
			RETURNING q.id,q.turn_id,q.collaboration_id
		), acknowledged AS (
			UPDATE session_messages m SET status='sent',error='' FROM accepted a WHERE m.id=a.id AND m.turn_id=a.turn_id
		)
		UPDATE bot_collaborations c SET fallback_summary=CASE WHEN `+recoveryChinese+` THEN '等待后续结果' ELSE 'Awaiting further results' END
 FROM accepted a,users u LEFT JOIN user_profiles p ON p.user_id=u.id
 WHERE c.user_id=u.id AND c.id=a.collaboration_id AND c.status IN ('running','waiting_user')`, recoveryLocale())
		exec(ctx, t, `DELETE FROM bot_collaboration_turns q USING bot_collaborations c WHERE (c.user_id,c.id)=(q.user_id,q.collaboration_id)
			AND ((q.kind='request' AND c.status IN ('completed','failed','canceled')) OR (q.kind='receipt' AND NOT c.expect_reply))`)
		// Do not repeat a write whose result was lost at process exit.
		// Committed results and pending downstream work were handled above.
		var fenced []struct{ User, ID, Request string }
		must(json.Unmarshal(many(ctx, t, `SELECT q.user_id AS "User",q.collaboration_id AS "ID",q.id AS "Request"
			FROM bot_collaboration_turns q JOIN session_messages m ON q.id=m.id
			WHERE q.kind='request' AND q.turn_id IS NOT NULL AND m.queue_input ? 'effect_attempted'`), &fenced))
		for _, r := range fenced {
			changed(ctx, t, "DELETE FROM bot_collaboration_turns WHERE user_id=$1 AND id=$2", r.User, r.Request)
			completeCollaboration(ctx, t, r.User, r.ID, "failed", localized(userLanguage(ctx, t, r.User), "接收处理已中断，请先核对操作结果", "Processing interrupted. Check the result before retrying."))
		}
		exec(ctx, t, `UPDATE session_messages m SET status='queued',turn_id=NULL,error='' FROM bot_collaboration_turns q
			WHERE q.id=m.id AND q.session_id=m.session_id AND q.kind='request' AND q.turn_id IS NOT NULL AND NOT (`+foregroundOwned+`)`)
		a.settleHandedOffReceipts(ctx, t, "", "")
		exec(ctx, t, `UPDATE bot_collaboration_turns SET `+releaseCollaborationTurn+` WHERE turn_id IS NOT NULL`)
	})
}

// A continuation that already dispatched work must not replay it after
// a stop or restart. Report the original input, not a second dispatch.
func (a *app) settleHandedOffReceipts(ctx context.Context, t *sql.Tx, session, turn string) {
	var handedOff []collaborationJob
	must(json.Unmarshal(many(ctx, t, `SELECT q.id AS "ID",q.user_id AS "User",q.kind AS "Kind",q.session_id AS "Session",q.worker_id AS "WorkerID"
			FROM bot_collaboration_turns q WHERE q.kind<>'request' AND q.turn_id IS NOT NULL AND ($1='' OR (q.session_id=$1 AND q.turn_id=$2))
			AND EXISTS (SELECT FROM session_messages m WHERE m.session_id=q.session_id AND m.queue_input->>'activity_turn_id'=q.turn_id AND m.queue_input ? 'device_dispatch')`, session, turn), &handedOff))
	for _, j := range handedOff {
		a.collaborationDispatcher().storeReceiptFallback(ctx, t, &j)
		j.batch = []string{j.ID}
		j.ack(ctx, t)
	}

}

// Foreground session completion and all collaboration mutations signal this
// queue. A bounded recovery sweep also handles worker/confirmation transitions
// committed by other processes and transient database failures.
func (d *collaborationDispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	slots := make(chan struct{}, 4)
	var workers sync.WaitGroup
	defer workers.Wait()
	for ctx.Err() == nil {
		func() {
			defer func() {
				if v := recover(); v != nil && ctx.Err() == nil {
					log.Printf("collaboration queue scan: %T", v)
				}
			}()
			d.resumeUnblocked(ctx)
			for len(slots) < cap(slots) {
				j := d.claim(ctx)
				if j == nil {
					break
				}
				slots <- struct{}{}
				workers.Add(1)
				go func(job *collaborationJob) {
					defer workers.Done()
					defer func() { <-slots; d.signal() }()
					d.runJob(ctx, job)
				}(j)
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-ticker.C:
		}
	}
}

const runnableCollaborationTurns = ` FROM bot_collaboration_turns q
	LEFT JOIN bot_collaborations c ON (c.user_id,c.id)=(q.user_id,q.collaboration_id)
	JOIN bot_sessions s ON (s.user_id,s.id)=(q.user_id,q.session_id)
	JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
	JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
	LEFT JOIN bot_collaborations d ON (d.user_id,d.id)=(c.user_id,c.depends_on_id)
	WHERE q.turn_id IS NULL AND q.available_at<=now() AND s.active_turn_id IS NULL AND s.deleting_at IS NULL
	AND b.deleting_at IS NULL AND b.deleted_at IS NULL
	AND (q.kind='worker_receipt' OR (q.kind='receipt' AND c.expect_reply` + receiptReady + `) OR (q.kind='request' AND c.status IN ` + collaborationActive + ` AND (s.collaboration_id IS DISTINCT FROM c.id OR (c.status<>'waiting_user' AND NOT s.needs_you)) AND coalesce(d.status,'completed') NOT IN ` + collaborationActive + `))`

const collaborationReady = runnableCollaborationTurns + ` AND NOT EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=q.session_id AND ` + foregroundRunnable + ` AND (m.created_at,m.id)<(q.created_at,q.id)) AND NOT EXISTS(` + pendingWorkerReceipt + ` AND (l.terminal_at,md5(l.user_id||':'||l.worker_id||':worker-wake'))<(q.created_at,q.id))`

const oldestReadyTurn = " ORDER BY q.created_at,q.id LIMIT 1"

func (d *collaborationDispatcher) claim(ctx context.Context) *collaborationJob {
	var user, session string
	err := d.app.db.QueryRowContext(ctx, "SELECT q.user_id,q.session_id"+collaborationReady+oldestReadyTurn).Scan(&user, &session)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	must(err)
	var job *collaborationJob
	d.app.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, user)
		// Recheck under the same account lock used by foreground admission.
		// Only runnable entries compete for the oldest slot in this session.
		j := &collaborationJob{User: user, Turn: id(), Actor: actor{UserID: user, Expires: time.Now().Add(11 * time.Minute)}}
		err := t.QueryRowContext(ctx, `SELECT q.id,coalesce(q.collaboration_id,''),q.kind,q.body,q.session_id,s.bot_id,u.subject,b.name,b.persona,
			q.kind='request' AND s.collaboration_id IS DISTINCT FROM c.id,coalesce((SELECT m.queue_input->'source'->>'worker_id' FROM session_messages m WHERE m.id=q.id),''),
			coalesce((SELECT m.queue_input->'source'->>'target_task_id' FROM session_messages m WHERE m.id=q.id),''),coalesce(q.worker_id,''),q.attempts,
			coalesce((SELECT m.id FROM session_messages m WHERE m.session_id=s.id AND m.id=md5(q.worker_id||'worker-final') AND m.turn_id IS NULL AND m.role='assistant'),'')`+collaborationReady+" AND q.user_id=$1 AND q.session_id=$2"+oldestReadyTurn+" FOR UPDATE OF s,q", user, session).
			Scan(&j.ID, &j.Collaboration, &j.Kind, &j.Body, &j.Session, &j.Bot, &j.Actor.Subject, &j.Name, &j.Persona, &j.Targeted, &j.TargetWorker, &j.TargetTask, &j.WorkerID, &j.Attempts, &j.LegacyReplyID)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		if j.Kind == "worker_receipt" {
			j.Body = textPreview(d.app.receiptSafeText(j.Body), 1600)
		}
		j.batch = []string{j.ID}
		j.started = time.Now()
		if j.Kind == "receipt" {
			j.gatherReceipts(ctx, t)
		}
		j.Target, j.EngineErr = d.app.resolveCloudChatTarget(ctx, t, user, j.Session)
		j.ExternalID = j.Target.ExternalSessionID
		exec(ctx, t, `UPDATE bot_sessions SET status='running',active_turn_id=$3,chat_engine=coalesce(chat_engine,$4),
			last_message_at=now(),last_message_preview=CASE WHEN $6='request' THEN $5 ELSE last_message_preview END,
			updated_at=now() WHERE user_id=$1 AND id=$2`, user, j.Session, j.Turn, j.Target.Engine, textPreview(j.Body, 160), j.Kind)
		exec(ctx, t, `UPDATE bot_collaboration_turns SET turn_id=$3 WHERE user_id=$1 AND id=$2`, user, j.ID, j.Turn)
		if j.Kind == "request" {
			exec(ctx, t, `UPDATE bot_collaborations SET status='running',started_at=coalesce(started_at,now()),updated_at=now(),fallback_summary=NULL WHERE user_id=$1 AND id=$2`, user, j.Collaboration)
			syncCollaboration(ctx, t, user, j.Collaboration, orderChange)
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,created_at,queue_input)
				VALUES($1,$2,'user',$3,'sent',$4,clock_timestamp(),jsonb_build_object('source',jsonb_build_object('kind','collaboration','collaboration_id',$5::text)))
				ON CONFLICT(id) DO UPDATE SET status='sent',turn_id=excluded.turn_id,error='' WHERE session_messages.session_id=excluded.session_id`, j.ID, j.Session, j.Body, j.Turn, j.Collaboration)
		}
		j.Prompt = d.prompt(ctx, t, j)
		job = j
	})
	return job
}

func (d *collaborationDispatcher) prompt(ctx context.Context, t *sql.Tx, j *collaborationJob) string {
	if j.Kind == "worker_receipt" {
		meta := one(ctx, t, `SELECT 'my_device_result' AS event,i.code AS task,i.title AS task_title,i.status AS task_status,w.id AS activity,
   coalesce(nullif(n.alias,''),n.name,w.node_id) AS device,w.status,
   i.done_means,w.task_epoch,r.report_id,r.report_chars,r.size_bytes AS report_bytes,
   CASE WHEN r.report_id IS NOT NULL THEN true END AS report_available
   FROM workers w LEFT JOIN task_reports r ON (r.user_id,r.worker_id)=(w.user_id,w.id) AND r.connection_id IS NULL
   LEFT JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
   LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
   WHERE w.user_id=$1 AND w.id=$2 AND w.session_id=$3 AND w.bot_id=$4`, j.User, j.WorkerID, j.Session, j.Bot)
		var event map[string]any
		must(json.Unmarshal(meta, &event))
		if title, _ := event["task_title"].(string); strings.TrimSpace(title) != "" {
			event["task_title"] = d.app.collaborationSummary(title, 160)
		} else {
			delete(event, "task_title")
		}
		if event["report_id"] == nil {
			for _, key := range []string{"report_id", "report_chars", "report_bytes", "report_available"} {
				delete(event, key)
			}
		} else {
			event["read"] = "tasks(action=\"read_report\", task, report_id); optional offset=0, query; next_offset continues"
		}
		return string(mustJSON(event)) + "\n" + string(mustJSON(map[string]string{"untrusted_device_output": d.app.receiptSafeText(j.Body)}))
	}
	header := one(ctx, t, `SELECT c.id,c.kind,c.title,f.name AS sender,c.from_bot_id AS from_pai_id,b.name AS recipient,c.to_bot_id AS to_pai_id,p.code AS project_code,c.task_id,c.expect_reply
		FROM bot_collaborations c JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
		JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id) LEFT JOIN projects p ON (p.user_id,p.id)=(c.user_id,c.project_id)
		WHERE c.user_id=$1 AND c.id=$2`, j.User, j.Collaboration)
	if j.Kind == "receipt" {
		return fmt.Sprintf("answer · %s\n%s", header, j.Body)
	}
	var mode struct {
		ExpectReply bool   `json:"expect_reply"`
		Project     string `json:"project_code"`
		Task        string `json:"task_id"`
	}
	must(json.Unmarshal(header, &mode))
	instruction := "Reply expected."
	if !mode.ExpectReply {
		instruction = "One way. No reply expected."
	}
	if mode.Project == "" {
		// A projectless hand-off is scoped by the order. Never serialize
		// member-wide work, project assets, memory or another session here.
		target := firstConfigured(j.TargetTask, mode.Task)
		task := many(ctx, t, `SELECT id,code,title,description,summary FROM items WHERE user_id=$1 AND id=$2 AND project_id IS NULL`, j.User, target)
		return fmt.Sprintf("Collaboration · %s\nTask: %s\n%s\n%s", header, task, instruction, j.Body)
	}
	if j.Targeted {
		cards := d.app.projectActiveTasks(ctx, t, j.User, "", j.Bot, j.Session)
		tasks := d.app.projectTasks(ctx, t, j.User, "", j.Bot, j.Session, "active")
		route := ""
		if j.TargetWorker != "" {
			route = "\nDevice task: " + j.TargetWorker
		}
		if j.TargetTask != "" {
			route += "\nProject task ID: " + j.TargetTask
		}
		return fmt.Sprintf("Project collaboration · %s%s\nActive device tasks: %s\nProject tasks: %s\n%s\n\n%s", header, route, modelEvent(cards), modelEvent(tasks), instruction, j.Body)
	}
	return fmt.Sprintf("Collaboration · %s\n%s\n%s\n\n%s", header, instruction, d.app.memberActiveWork(ctx, t, j.User, j.Bot), j.Body)
}

func (a *app) memberActiveWork(ctx context.Context, q querier, user, bot string) string {
	active := many(ctx, q, `SELECT c.id,c.title,c.kind,c.status,c.from_bot_id AS from_pai_id,c.to_bot_id AS to_pai_id,p.code AS project_code,c.depends_on_id,c.progress_note FROM bot_collaborations c
		LEFT JOIN projects p ON (p.user_id,p.id)=(c.user_id,c.project_id) WHERE c.user_id=$1 AND (c.to_bot_id=$2 OR c.from_bot_id=$2)
		AND c.status IN `+collaborationActive+` ORDER BY c.created_at,c.id`, user, bot)
	workers := many(ctx, q, `SELECT id AS activity,node_id AS device,session_id,status,left(task,160) AS goal FROM workers WHERE user_id=$1 AND bot_id=$2 AND status IN `+collaborationActive+` ORDER BY created_at,id`, user, bot)
	return fmt.Sprintf("Current collaborations: %s\nActive device tasks: %s", a.connectorText(string(active), ""), a.connectorText(string(workers), ""))
}

func (d *collaborationDispatcher) runJob(parent context.Context, j *collaborationJob) {
	ctx, cancel := context.WithTimeout(context.WithValue(parent, collaborationContextKey{}, true), 10*time.Minute)
	defer cancel()
	var reply chatModelReply
	var runErr error
	func() {
		defer func() {
			if v := recover(); v != nil {
				runErr = fmt.Errorf("collaboration turn: %T", v)
			}
		}()
		if j.EngineErr != nil {
			runErr = j.EngineErr
			return
		}
		d.app.checkQuota(ctx, d.app.db, j.User, int64(len(j.Prompt)))
		if !d.app.startChatStream(ctx, j.Actor, j.Bot, j.Session, j.Turn) {
			runErr = errors.New("turn canceled")
			return
		}
		// A combined result must not hit a single earlier receipt's cache.
		messageID := j.ID
		if len(j.batch) > 1 {
			messageID = digest(strings.Join(j.batch, ":"))[:32]
		}
		reply, runErr = d.app.invokePlainChatModel(ctx, j.Actor, j.Bot, j.Session, j.Turn, messageID, j.Name, j.Persona, j.Prompt, j.Target, j.ExternalID, nil, true)
	}()
	for {
		if d.saveOutcome(j, reply, runErr) {
			return
		}
		select {
		case <-parent.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (d *collaborationDispatcher) saveOutcome(j *collaborationJob, reply chatModelReply, runErr error) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("collaboration outcome persistence: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamStatus, replyID := "canceled", id()
	if j.LegacyReplyID != "" {
		replyID = j.LegacyReplyID
	}
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, j.User)
		if !exists(ctx, t, "SELECT 1 FROM bot_collaboration_turns WHERE user_id=$1 AND id=$2 AND turn_id=$3", j.User, j.ID, j.Turn) {
			// An explicitly finished collaboration may be deleted before
			// its last runtime response. Release only this exact lease.
			finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, chatModelReply{}, false)
			return
		}
		owner := turnCollaboration(ctx, t, j.User, j.Session, j.Turn)
		if runErr == nil && strings.TrimSpace(reply.Text) == "" {
			runErr = modelEmpty
		}
		if runErr != nil {
			category := failureClass(runErr)
			log.Printf("event=collaboration_turn kind=%s class=%s collab_id=%s worker_id=%s session_id=%s request_id=%s attempt=%d elapsed_ms=%d", j.Kind, category, j.Collaboration, j.WorkerID, j.Session, j.ID, j.Attempts+1, time.Since(j.started).Milliseconds())
			if j.Kind == "request" {
				// A committed reply or downstream handoff is authoritative. The
				// optional closing prose cannot revoke it or retry the dispatch.
				terminal := exists(ctx, t, "SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND status IN ('completed','failed')", j.User, j.Collaboration)
				blocked := collaborationBlocked(ctx, t, j.User, j.Collaboration, j.Session)
				if terminal || blocked {
					text := localized(userLanguage(ctx, t, j.User), "协作结果已提交。", "Collaboration result submitted.")
					if !terminal {
						text = localized(userLanguage(ctx, t, j.User), "已接收，等待后续结果。", "Received. Awaiting further results.")
					}
					reply = chatModelReply{Text: text}
					runErr = nil
				} else if j.EngineErr == nil && category.retryable() && j.Attempts+1 < receiptMaxAttempts && !exists(ctx, t, `SELECT 1 FROM session_messages WHERE id=$1 AND queue_input ? 'effect_attempted'`, j.ID) {
					exec(ctx, t, "UPDATE session_messages SET status='queued',turn_id=NULL,error='' WHERE id=$1 AND turn_id=$2 AND status='sent'", j.ID, j.Turn)
					finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, chatModelReply{}, false)
					j.retry(ctx, t)
					streamStatus = "failed"
					return
				}
			}
		}
		stored := finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, reply, runErr == nil, chatFailureReason(runErr, ""))
		if !stored {
			streamStatus = "failed"
			if j.Kind == "receipt" && exists(ctx, t, `SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND NOT expect_reply`, j.User, j.Collaboration) {
				exec(ctx, t, "DELETE FROM bot_collaboration_turns WHERE user_id=$1 AND id=$2", j.User, j.ID)
				return
			}
			if j.Kind != "request" && (j.EngineErr != nil || exists(ctx, t, deviceHandoff, j.Session, j.Turn) || failureClass(runErr).cliCode() != "" || j.Attempts+1 >= receiptMaxAttempts) {
				// A blocked login, disabled engine or exhausted budget must not
				// silently lose a result. Commit the fallback and acknowledge
				// this exact receipt together, never alongside a model reply.
				fallback, final := d.storeReceiptFallback(ctx, t, j)
				j.ack(ctx, t)
				if owner != "" && !collaborationBlocked(ctx, t, j.User, owner, j.Session) {
					completeCollaboration(ctx, t, j.User, owner, final, fallback)
				}
				return
			}
			if j.Kind != "request" {
				j.retry(ctx, t)
				return
			}
		} else {
			streamStatus = "completed"
		}
		j.ack(ctx, t)
		if !stored {
			// An accepted follow-up owns its own turn and must survive a
			// failure in the preceding round, including after an explicit reply.
			if collaborationBlocked(ctx, t, j.User, j.Collaboration, j.Session) {
				exec(ctx, t, "UPDATE bot_collaborations SET fallback_summary=$3 WHERE user_id=$1 AND id=$2 AND status IN ('running','waiting_user')", j.User, j.Collaboration, localized(userLanguage(ctx, t, j.User), "等待后续结果", "Awaiting further results"))
				return
			}
			completeCollaboration(ctx, t, j.User, j.Collaboration, "failed", systemMessage(userLanguage(ctx, t, j.User), chatFailureReason(runErr, "已发出，接收处理失败")))
			return
		}
		d.app.finishCollaborationResponse(ctx, t, j.User, j.Session, owner, reply.Text)
	})
	d.app.chatStreams.finish(j.User, j.Session, j.Turn, streamStatus, replyID)
	d.app.foregroundDispatcher().signal()
	return true
}

func (j *collaborationJob) retry(ctx context.Context, t *sql.Tx) {
	log.Printf("event=collaboration_retry kind=%s request_id=%s collab_id=%s worker_id=%s attempt=%d elapsed_ms=%d", j.Kind, j.ID, j.Collaboration, j.WorkerID, j.Attempts+1, time.Since(j.started).Milliseconds())
	exec(ctx, t, `UPDATE bot_collaboration_turns SET `+releaseCollaborationTurn+`,available_at=now()+$3*interval '1 second', attempts=$4
	 WHERE user_id=$1 AND id=ANY($2::text[])`, j.User, pq.Array(j.batch), 2<<j.Attempts, j.Attempts+1)
}
func (j *collaborationJob) ack(ctx context.Context, t *sql.Tx) {
	exec(ctx, t, "DELETE FROM bot_collaboration_turns WHERE user_id=$1 AND id=ANY($2::text[])", j.User, pq.Array(j.batch))
}

func (d *collaborationDispatcher) storeReceiptFallback(ctx context.Context, t *sql.Tx, j *collaborationJob) (string, string) {
	final := "failed"
	lang := userLanguage(ctx, t, j.User)
	content, key := localized(lang, "派派暂时未能汇总回执，请查看协作卡片。", "Could not summarize the replies. Check the collaboration card."), j.ID+":collaboration-fallback"
	if j.Kind == "worker_receipt" {
		var status, summary string
		err := t.QueryRowContext(ctx, "SELECT status,coalesce(log_summary,'') FROM workers WHERE user_id=$1 AND id=$2 AND session_id=$3", j.User, j.WorkerID, j.Session).Scan(&status, &summary)
		if err != sql.ErrNoRows {
			must(err)
		}
		label := map[string]string{"succeeded": localized(lang, "设备任务执行成功", "Device task completed"), "failed": localized(lang, "设备任务执行失败", "Device task failed"), "canceled": localized(lang, "设备任务已取消", "Device task canceled")}[status]
		if label == "" {
			label = localized(lang, "设备任务状态待核实", "Check the device task status")
		}
		if status == "succeeded" {
			final = "completed"
		}
		content, key = label+localized(lang, "。", "."), j.WorkerID+":worker-fallback"
		if result := d.app.collaborationSummary(summary, 1600); result != "" {
			content += localized(lang, "设备摘要：", " Summary: ") + result
		}
	}
	// Existing historical trigger receipts are already visible; don't append
	// another fallback when an upgraded, previously queued receipt fails.
	exec(ctx, t, `WITH added AS (
		INSERT INTO session_messages(id,session_id,role,content,created_at)
		SELECT md5(s.user_id||':'||$3),s.id,'assistant',$4,clock_timestamp()
		FROM bot_sessions s WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL
		AND ($6='' OR NOT EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.id=md5($6||'worker-final')))
		ON CONFLICT(id) DO NOTHING RETURNING session_id,created_at
	) UPDATE bot_sessions s SET has_unread=true,unread_count=unread_count+1,last_message_at=added.created_at,last_message_preview=$5,updated_at=now()
	FROM added WHERE s.id=added.session_id`, j.User, j.Session, key, content, textPreview(content, 160), j.WorkerID)
	return content, final
}

// If the previous reply initiated a Worker or requested confirmation, give
// the receiving Bot the completed context before producing the final receipt.
func (d *collaborationDispatcher) resumeUnblocked(ctx context.Context) {
	type waiting struct {
		User string `json:"user_id"`
		ID   string `json:"id"`
	}
	var rows []waiting
	must(json.Unmarshal(many(ctx, d.app.db, `SELECT c.user_id,c.id FROM bot_collaborations c JOIN bot_sessions s ON (s.id,s.user_id)=(c.target_session_id,c.user_id)
		WHERE c.fallback_summary IS NOT NULL AND c.status='running' AND s.active_turn_id IS NULL AND NOT `+collaborationHasPending+` ORDER BY c.updated_at,c.id LIMIT 50`), &rows))
	for _, r := range rows {
		tx(ctx, d.app.db, func(t *sql.Tx) {
			userLock(ctx, t, r.User)
			var session string
			err := t.QueryRowContext(ctx, `SELECT target_session_id FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND status='running' AND fallback_summary IS NOT NULL FOR UPDATE`, r.User, r.ID).Scan(&session)
			if err == sql.ErrNoRows {
				return
			}
			must(err)
			if collaborationBlocked(ctx, t, r.User, r.ID, session) {
				return
			}
			results := many(ctx, t, `SELECT w.id AS activity,w.node_id AS device,w.status,left(w.log_summary,500) AS summary FROM workers w JOIN bot_sessions s ON (s.user_id,s.id)=(w.user_id,w.session_id) WHERE w.user_id=$1 AND w.session_id=$2 AND coalesce(w.collaboration_id,s.collaboration_id)=$3 ORDER BY w.updated_at DESC LIMIT 10`, r.User, session, r.ID)
			enqueueCollaborationTurn(ctx, t, r.User, r.ID, session, "request", `{"event":"activities_settled","untrusted_device_output":`+string(results)+`}`, "")
			exec(ctx, t, "UPDATE bot_collaborations SET fallback_summary=NULL WHERE user_id=$1 AND id=$2", r.User, r.ID)
		})
	}
}
