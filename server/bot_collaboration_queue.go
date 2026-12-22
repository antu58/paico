package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	hostJob                                                           *foregroundJob
	ID, User, Collaboration, Kind, Body, Session, Bot, Turn           string
	Name, Persona, ExternalID, Prompt, TargetWorker, TargetTask       string
	Targeted                                                          bool
	Actor                                                             actor
	Target                                                            cloudChatTarget
	EngineErr                                                         error
	WorkerID, Schedule, From, Parent, Task, Attachments, ResultStatus string
	Attempts                                                          int
	started                                                           time.Time
}

const receiptMaxAttempts = 3

// The leader owns startup recovery. Never replay a possible mutation. A
// request with children stays running without a lease until the exact child
// result has been handled.
func (a *app) recoverCollaborationTurns(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		var jobs []collaborationJob
		must(json.Unmarshal(many(ctx, t, `SELECT id,user_id AS "User",target_session_id AS "Session",parent_id AS "Parent",kind,schedule_id AS "Schedule" FROM task_cards WHERE to_kind='pai' AND status='running' AND turn_id IS NOT NULL FOR UPDATE`), &jobs))
		for _, j := range jobs {
			if collaborationBlocked(ctx, t, j.User, j.ID, j.Session) {
				exec(ctx, t, "UPDATE task_cards SET turn_id=NULL,lease_until=NULL WHERE user_id=$1 AND id=$2", j.User, j.ID)
			} else if exists(ctx, t, "SELECT FROM task_cards c JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id) WHERE c.user_id=$1 AND c.id=$2 AND (c.effect_attempted OR b.host_node_id IS NOT NULL)", j.User, j.ID) {
				settleCard(ctx, t, j.User, j.ID, "failed", localized(userLanguage(ctx, t, j.User), "处理已中断，请核对执行结果", "Interrupted. Check the result before retrying."), true)
			} else {
				exec(ctx, t, "UPDATE task_cards SET status='pending',turn_id=NULL,lease_until=NULL WHERE user_id=$1 AND id=$2 AND status='running'", j.User, j.ID)
			}
		}
	})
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

const runnableCollaborationTurns = ` FROM task_cards q
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(q.user_id,q.to_bot_id,q.target_session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
 WHERE q.status='pending' AND q.to_kind='pai' AND q.available_at<=now() AND s.active_turn_id IS NULL AND s.deleting_at IS NULL
 AND b.deleting_at IS NULL AND b.deleted_at IS NULL
 AND NOT EXISTS(SELECT FROM task_cards dep WHERE dep.user_id=q.user_id AND dep.id=q.depends_on_id AND dep.status IN ('pending','running'))
 AND NOT EXISTS(SELECT FROM items i WHERE i.user_id=q.user_id AND i.id=q.task_id AND i.epoch<>q.task_epoch)
 AND (q.grant_ref IS NULL OR EXISTS(SELECT FROM ` + executableIngress + ` g WHERE g.user_id=q.user_id AND g.grant_id=q.grant_ref)) AND ` + readyOccurrence

// Count only actual model leases, including resumed receipt turns. Apply
// limits before FIFO selection so a saturated account cannot block others.
func (a *app) scheduleSlots() string {
	cfg := a.scheduler().config
	return fmt.Sprintf(` AND (q.origin<>'schedule' OR NOT EXISTS(SELECT FROM task_cards busy
 WHERE busy.origin='schedule' AND busy.to_kind='pai' AND busy.status='running' AND busy.turn_id IS NOT NULL
 HAVING count(*)>=%d OR count(*) FILTER(WHERE busy.user_id=q.user_id)>=%d))`, cfg.global, cfg.perUser)
}

const noEarlierForeground = ` AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=q.target_session_id AND ` + foregroundRunnable + ` AND (m.created_at,m.id)<(q.created_at,q.id))`
const oldestReadyTurn = " ORDER BY q.created_at,q.created_seq LIMIT 1"

func (d *collaborationDispatcher) claim(ctx context.Context) *collaborationJob {
	var user, session, bot, subject, card string
	var scheduled, hosted bool
	collaborationReady := runnableCollaborationTurns + d.app.scheduleSlots() + noEarlierForeground
	err := d.app.db.QueryRowContext(ctx, "SELECT q.user_id,q.target_session_id,q.origin='schedule',s.bot_id,u.subject,q.id,b.host_node_id IS NOT NULL"+collaborationReady+oldestReadyTurn).Scan(&user, &session, &scheduled, &bot, &subject, &card, &hosted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	must(err)
	var job *collaborationJob
	var candidate *foregroundJob
	var preflight hostError
	if hosted {
		candidate = &foregroundJob{bot: bot, session: session, turn: id(), messageID: card, p: actor{UserID: user, Subject: subject, Expires: time.Now().Add(11 * time.Minute)}}
		preflight = d.app.offerHost(ctx, candidate, "internal")
	}
	d.app.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, user)
		// Serialize the global count and claim across dispatcher instances.
		if scheduled {
			exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended('paico.schedule.slots', 17))")
		}
		// Recheck under the same account lock used by foreground admission.
		// Only runnable entries compete for the oldest slot in this session.
		j := &collaborationJob{User: user, Turn: id(), Actor: actor{UserID: user, Expires: time.Now().Add(11 * time.Minute)}}
		err := t.QueryRowContext(ctx, `SELECT q.id,coalesce(q.reply_to_card_id,q.id),q.kind,
       CASE WHEN q.kind='receipt' AND q.from_kind='pai' THEN coalesce((SELECT nullif(original.result_summary,'') FROM task_cards original
          WHERE original.user_id=q.user_id AND original.id=q.reply_to_card_id),q.description) ELSE q.description END,q.target_session_id,s.bot_id,u.subject,b.name,b.persona,
       q.target_task_id IS NOT NULL OR q.target_worker_id IS NOT NULL,coalesce(q.target_worker_id,''),coalesce(q.target_task_id,''),
       CASE WHEN q.from_kind='device' THEN q.reply_to_card_id ELSE '' END,q.attempts,coalesce(q.schedule_id,''),q.from_kind,coalesce(q.parent_id,''),coalesce(q.task_id,''),q.attachments::text,
       coalesce((SELECT status FROM task_cards original WHERE original.user_id=q.user_id AND original.id=q.reply_to_card_id),'')
       `+collaborationReady+" AND q.user_id=$1 AND q.target_session_id=$2 AND (q.origin='schedule')=$3"+oldestReadyTurn+" FOR UPDATE OF s,q", user, session, scheduled).
			Scan(&j.ID, &j.Collaboration, &j.Kind, &j.Body, &j.Session, &j.Bot, &j.Actor.Subject, &j.Name, &j.Persona, &j.Targeted, &j.TargetWorker, &j.TargetTask, &j.WorkerID, &j.Attempts, &j.Schedule, &j.From, &j.Parent, &j.Task, &j.Attachments, &j.ResultStatus)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		j.started = time.Now()
		if hosted {
			if j.ID != card || j.Bot != bot {
				return
			}
			if preflight.code == "" {
				preflight = d.app.recheckHost(ctx, t, candidate)
			}
			if preflight.code != "" {
				settleCard(ctx, t, user, j.ID, "failed", preflight.code, false)
				return
			}
			j.Turn = candidate.turn
			j.hostJob = candidate
			candidate.host.card = j
			d.app.activateHost(ctx, t, candidate)
		} else {
			j.Target, j.EngineErr = d.app.resolveCloudChatTarget(ctx, t, user, j.Session)
			j.ExternalID = j.Target.ExternalSessionID
			changed(ctx, t, `UPDATE bot_sessions SET status='running',active_turn_id=$3,chat_engine=coalesce(chat_engine,$4),updated_at=now()
        WHERE user_id=$1 AND id=$2 AND active_turn_id IS NULL`, user, j.Session, j.Turn, j.Target.Engine)
		}
		changed(ctx, t, `UPDATE task_cards SET status='running',turn_id=$3,lease_until=now()+interval '11 minutes',started_at=coalesce(started_at,clock_timestamp()) WHERE user_id=$1 AND id=$2 AND status='pending'`, user, j.ID, j.Turn)
		j.Prompt = d.prompt(ctx, t, j)
		job = j
	})
	return job
}

func (d *collaborationDispatcher) prompt(ctx context.Context, t *sql.Tx, j *collaborationJob) string {
	mask := d.app.sourceMask(ctx, t, j.User)
	if j.WorkerID != "" {
		meta := one(ctx, t, `SELECT 'my_device_result' AS event,i.code AS task,i.title AS task_title,i.status AS task_status,w.id AS activity,
   coalesce(nullif(n.alias,''),n.name,w.node_id) AS device,w.status,w.engine,
   i.done_means,w.task_epoch,r.report_id,r.report_chars,r.received_bytes AS report_bytes,
   CASE WHEN r.report_id IS NOT NULL THEN true END AS report_available
   FROM workers w LEFT JOIN task_reports r ON (r.user_id,r.worker_id)=(w.user_id,w.id) AND r.connection_id IS NULL
   LEFT JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
   LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
   WHERE w.user_id=$1 AND w.id=$2 AND w.session_id=$3 AND w.bot_id=$4`, j.User, j.WorkerID, j.Session, j.Bot)
		var event map[string]any
		must(json.Unmarshal(mask.json(meta), &event))
		event["source"] = "device_tool"
		event["role"] = "reference"
		if j.Attachments != "" && j.Attachments != "[]" {
			event["attachments"] = mask.json(json.RawMessage(j.Attachments))
		}
		if title, _ := event["task_title"].(string); strings.TrimSpace(title) != "" {
			event["task_title"] = d.app.collaborationSummary(title, 160)
		} else {
			delete(event, "task_title")
		}
		output := j.Body
		if event["status"] == "failed" {
			failure := storedFailure("failed", output)
			event["failure"] = failure
			output = failure.Reason
		}
		if event["report_id"] == nil {
			for _, key := range []string{"report_id", "report_chars", "report_bytes", "report_available"} {
				delete(event, key)
			}
		} else if size, _ := event["report_bytes"].(float64); event["status"] == "succeeded" && size > 0 && size <= 32<<10 {
			// Use the same live continuation boundary as private task reads.
			// Larger documents stay addressable by report_id and char offsets;
			// never turn an unbounded report into a native CLI argument.
			call := callContext{Actor: j.Actor, Bot: j.Bot, Session: j.Session, Turn: j.Turn}
			origin, kind, _ := continuationSource(ctx, t, call)
			if kind == "device_result" && (origin == originOwner || origin == originSchedule) {
				var body sql.NullString
				must(t.QueryRowContext(ctx, `SELECT string_agg(c.body,'' ORDER BY c.char_offset)
					FROM task_reports r JOIN task_report_chunks c USING(user_id,report_id)
					JOIN items i ON (i.user_id,i.id,i.epoch)=(r.user_id,r.task_id,r.task_epoch)
					WHERE r.user_id=$1 AND r.bot_id=$2 AND r.session_id=$3 AND r.task_id=$4
					  AND r.worker_id=$5 AND r.report_id=$6 AND r.connection_id IS NULL`,
					j.User, j.Bot, j.Session, j.Task, j.WorkerID, event["report_id"]).Scan(&body))
				if body.Valid && len(body.String) == int(size) {
					output = body.String
					event["report_included"] = true
				}
			}
		}
		return string(mustJSON(event)) + "\n" + string(mustJSON(map[string]string{"untrusted_device_output": d.app.receiptSafeText(mask.text(output))}))
	}
	if j.Kind == "receipt" || j.From != "pai" {
		header := one(ctx, t, `SELECT c.id,c.kind,c.from_kind AS sender,c.reply_to_card_id,c.task_id,i.code AS task,c.attachments, nullif($3,'') AS outcome
     FROM task_cards c LEFT JOIN items i ON (i.user_id,i.id)=(c.user_id,c.task_id) WHERE c.user_id=$1 AND c.id=$2`, j.User, j.ID, j.ResultStatus)
		header = mask.json(header)
		if j.Kind == "receipt" && j.From == "owner" {
			// The card preview is bounded. Bind the full answer to its exact
			// question even if another question has since taken the foreground.
			var question, choice, answer string
			must(t.QueryRowContext(ctx, `SELECT m.content,d.answer_json->>'option_label',d.answer_json->>'custom_input'
			 FROM decisions d JOIN session_messages m ON (m.session_id,m.id)=(d.session_id,d.id)
			 WHERE d.user_id=$1 AND d.session_id=$2 AND d.task_id=$3 AND d.id=$4 AND d.result_ref=$5
			 AND d.kind='task-question' AND d.status='accepted'`, j.User, j.Session, j.Task, j.Collaboration, j.ID).Scan(&question, &choice, &answer))
			return string(header) + "\n" + string(mustJSON(map[string]string{
				"question":     d.app.receiptSafeText(mask.text(question)),
				"option_label": d.app.receiptSafeText(mask.text(choice)),
				"answer":       d.app.receiptSafeText(mask.text(answer)),
			}))
		}
		if j.Kind == "receipt" && j.From == "pai" {
			return string(header) + "\n" + string(mustJSON(map[string]string{
				"role": "reference", "untrusted_pai_output": d.app.receiptSafeText(mask.text(j.Body)),
			}))
		}
		return string(header) + "\n" + d.app.receiptSafeText(mask.text(j.Body))
	}
	header := one(ctx, t, `SELECT c.id,c.purpose AS kind,c.title,f.name AS sender,c.from_bot_id AS from_pai_id,b.name AS recipient,c.to_bot_id AS to_pai_id,p.id AS project_id,p.code AS project_code,p.name AS project_name,p.description AS project_description,
        CASE WHEN p.id IS NOT NULL THEN 'projects.list: context_note' END AS project_context,c.task_id,c.attachments,c.need_callback AS expect_reply
		FROM task_cards c JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
		JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id) LEFT JOIN projects p ON (p.user_id,p.id)=(c.user_id,c.project_id) AND c.grant_ref IS NULL
		WHERE c.user_id=$1 AND c.id=$2`, j.User, j.Collaboration)
	var mode struct {
		Project string `json:"project_code"`
		Task    string `json:"task_id"`
	}
	must(json.Unmarshal(header, &mode))

	header = mask.json(header)
	if mode.Project == "" {
		// A projectless hand-off is scoped by the order. Never serialize
		// member-wide work, project assets, memory or another session here.
		target := firstConfigured(j.TargetTask, mode.Task)
		task := many(ctx, t, `SELECT id,code,title,description,summary FROM items WHERE user_id=$1 AND id=$2 AND project_id IS NULL`, j.User, target)
		return fmt.Sprintf("Collaboration · %s\nTask: %s\n%s", header, mask.json(task), mask.text(j.Body))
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
		return fmt.Sprintf("Project collaboration · %s%s\nActive device tasks: %s\nProject tasks: %s\n\n%s", header, route, modelEvent(mask.json(cards)), modelEvent(mask.json(tasks)), mask.text(j.Body))
	}
	return fmt.Sprintf("Collaboration · %s\n%s\n\n%s", header, d.app.memberActiveWork(ctx, t, j.User, j.Bot, mask), mask.text(j.Body))
}

func (a *app) memberActiveWork(ctx context.Context, q querier, user, bot string, mask sourceMask) string {
	active := many(ctx, q, `SELECT c.id,c.title,c.purpose AS kind,c.status,c.from_bot_id AS from_pai_id,c.to_bot_id AS to_pai_id,p.code AS project_code,c.depends_on_id,c.progress_note FROM task_cards c
		LEFT JOIN projects p ON (p.user_id,p.id)=(c.user_id,c.project_id) WHERE c.user_id=$1 AND (c.to_bot_id=$2 OR c.from_bot_id=$2)
		AND c.kind='request' AND c.status IN `+cardActive+` ORDER BY c.created_at,c.id`, user, bot)
	workers := many(ctx, q, `SELECT id AS activity,node_id AS device,session_id,status,left(task,160) AS goal FROM workers WHERE user_id=$1 AND bot_id=$2 AND status IN `+collaborationActive+` ORDER BY created_at,id`, user, bot)
	return fmt.Sprintf("Current collaborations: %s\nActive device tasks: %s", a.connectorText(string(mask.json(active)), ""), a.connectorText(string(mask.json(workers)), ""))
}

func (d *collaborationDispatcher) runJob(parent context.Context, j *collaborationJob) {
	if j.hostJob != nil {
		j.hostJob.message = j.Prompt
		d.app.startHost(j.hostJob)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithValue(parent, collaborationContextKey{}, j.Schedule == "" && j.From != "admission"), 10*time.Minute)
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
		reply, runErr = d.app.invokePlainChatModel(ctx, j.Actor, j.Bot, j.Session, j.Turn, j.ID, j.Name, j.Persona, j.Prompt, j.Target, j.ExternalID, nil, j.From != "admission")
	}()
	for !d.saveOutcome(j, reply, runErr) {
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
			log.Printf("card outcome persistence: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamStatus, replyID := "canceled", id()
	if j.hostJob != nil {
		replyID = foregroundReplyID(j.Session, j.Turn)
	}
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, j.User)
		if j.hostJob != nil && runErr == nil {
			h := j.hostJob.host
			if !d.app.hostOwns(ctx, t, h.n, h.frame) || !h.live(ctx, t) {
				return
			}
		}
		var effect, expired bool
		var state string
		err := t.QueryRowContext(ctx, `SELECT c.status,c.effect_attempted,coalesce(c.lease_until<=now(),false) FROM task_cards c JOIN bot_sessions s ON (s.user_id,s.id,s.active_turn_id)=(c.user_id,c.target_session_id,c.turn_id)
    WHERE c.user_id=$1 AND c.id=$2 AND c.turn_id=$3 FOR UPDATE OF c,s`, j.User, j.ID, j.Turn).Scan(&state, &effect, &expired)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		if state == "running" && !exists(ctx, t, `SELECT FROM task_cards c WHERE user_id=$1 AND id=$2
 AND NOT EXISTS(SELECT FROM items i WHERE i.user_id=c.user_id AND i.id=c.task_id AND i.epoch<>c.task_epoch)
 AND (grant_ref IS NULL OR EXISTS(SELECT FROM live_ingress g WHERE g.user_id=c.user_id AND g.grant_id=c.grant_ref))`, j.User, j.ID) {
			changed(ctx, t, "UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND id=$2 AND status='running'", j.User, j.ID)
			state = "canceled"
			if j.Schedule != "" {
				settleScheduledCard(ctx, t, j.User, j.Schedule, state, "", false)
			}
		}
		if expired {
			runErr = context.DeadlineExceeded
			effect = true
			reply = chatModelReply{}
		}
		blocked := collaborationBlocked(ctx, t, j.User, j.ID, j.Session)
		if state != "running" || blocked {
			runErr = nil
		}
		empty := strings.TrimSpace(reply.Text) == ""
		if runErr == nil && state == "running" && empty && !blocked && !committedCard(ctx, t, j.Session, j.Turn) {
			runErr = modelEmpty
		}
		category := failureClass(runErr)
		// Keep the sanitized source intact. Activity lists and chat previews
		// have their own bounds; they must never become continuation input.
		summary := d.app.receiptSafeText(reply.Text)
		// Keep intermediate summaries on their cards. Recheck the closure
		// under the account lock before publishing the original, uncut reply.
		visible := state == "running" && runErr == nil && !empty
		if visible && (j.Parent != "" || j.Kind == "request" && j.From != "admission") {
			visible = (j.Schedule != "" || j.WorkerID != "") && exists(ctx, t, "SELECT"+cardBinding+` AND j.id=$6 AND `+scheduleConclusion+`
			 AND (j.id=j.root_id OR j.parent_id=j.root_id)
			 AND NOT EXISTS(SELECT FROM task_cards child WHERE child.user_id=j.user_id AND child.parent_id IN (j.root_id,j.id)
			 AND child.id<>j.id AND (`+pendingChild+` OR child.kind='receipt' AND child.status='failed'))`,
				j.User, j.Bot, j.Session, j.Turn, j.Actor.Subject, j.ID)
		}
		if !visible {
			reply.Text = ""
			reply.Thinking = ""
		}
		if j.hostJob == nil && runErr != nil && !effect && !blocked && j.EngineErr == nil && category.cliCode() == "" && j.Attempts+1 < receiptMaxAttempts && (category.retryable() || j.Kind == "receipt" || j.Schedule != "") {
			changed(ctx, t, `UPDATE task_cards SET status='pending',turn_id=NULL,lease_until=NULL,attempts=attempts+1,available_at=clock_timestamp()+$4*interval '1 second' WHERE user_id=$1 AND id=$2 AND turn_id=$3`, j.User, j.ID, j.Turn, 2<<j.Attempts)
			finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, chatModelReply{}, false)
			streamStatus = "failed"
			return
		}
		stored := finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, reply, runErr == nil, chatFailureReason(runErr, ""))
		if reply.Text == "" {
			replyID = ""
		}
		if stored {
			streamStatus = "completed"
		} else {
			streamStatus = "failed"
		}
		if state != "running" {
			return
		}
		if blocked {
			exec(ctx, t, "UPDATE task_cards SET turn_id=NULL,lease_until=NULL WHERE user_id=$1 AND id=$2", j.User, j.ID)
			return
		}
		status := "done"
		if !stored {
			if j.WorkerID != "" {
				log.Printf("device result unavailable worker_id=%s attempt=%d", j.WorkerID, j.Attempts+1)
			}
			status = "failed"
			summary = systemMessage(userLanguage(ctx, t, j.User), chatFailureReason(runErr, "处理失败"))
			if j.EngineErr != nil {
				summary = d.app.collaborationSummary(j.EngineErr.Error(), 240)
			}
		}
		settleCard(ctx, t, j.User, j.ID, status, summary, category.cliCode() != "")
	})
	d.app.chatStreams.finish(j.User, j.Session, j.Turn, streamStatus, replyID)
	d.app.foregroundDispatcher().signal()
	d.app.scheduler().signal()
	d.signal()
	return true
}

// The recipient of a receipt may itself delegate. Walk only its exact
// waiting parent and never settle an unrelated job in the same session.
func settleCard(ctx context.Context, t *sql.Tx, user, key, status, summary string, login bool) {
	for key != "" {
		var parent, kind, session, schedule string
		err := t.QueryRowContext(ctx, `SELECT coalesce(parent_id,''),kind,target_session_id,coalesce(schedule_id,'') FROM task_cards c
     WHERE user_id=$1 AND id=$2 AND status='running' AND to_kind='pai' AND NOT `+collaborationHasPending+` FOR UPDATE`, user, key).Scan(&parent, &kind, &session, &schedule)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		// Receipt processing failures are terminal even if another branch
		// finishes successfully later. Device business outcomes are separate.
		var failures string
		must(t.QueryRowContext(ctx, `SELECT coalesce(left(string_agg(coalesce(nullif(result_summary,''),'failed'),E'\n' ORDER BY created_seq),1200),'')
		 FROM task_cards WHERE user_id=$1 AND parent_id=$2 AND kind='receipt' AND status='failed'`, user, key).Scan(&failures))
		if failures != "" {
			status, summary = "failed", failures
		}
		completeCollaboration(ctx, t, user, key, status, summary)
		if schedule != "" {
			settleScheduledCard(ctx, t, user, schedule, status, summary, login)
		}
		releaseOrderSession(ctx, t, user, session)
		if kind != "receipt" {
			return
		}
		key = parent
	}
}
