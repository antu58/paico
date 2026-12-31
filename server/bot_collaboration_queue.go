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
	"unicode/utf8"
)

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
	ownerMentions                                           []string
	ownerAnswer                                             string
	cancelable                                              map[string]string
	hostJob                                                 *foregroundJob
	peers                                                   []map[string]any
	ID, User, Collaboration, Kind, Body, Session, Bot, Turn string
	Prompt, TargetTask                                      string
	Actor                                                   actor

	WorkerID, Schedule, From, Parent, Task, Attachments, ResultStatus string
	Attempts                                                          int
	periodic, delivered                                               bool
}

// The leader owns startup recovery. Never replay a possible mutation. A
// request with children stays running without a lease until the exact child
// result has been handled.
func (a *app) recoverCollaborationTurns(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		var jobs []collaborationJob
		must(json.Unmarshal(many(ctx, t, `SELECT id,user_id AS "User" FROM task_cards WHERE to_kind='pai' AND status='running' AND turn_id IS NOT NULL FOR UPDATE`), &jobs))
		for _, j := range jobs {
			settleCard(ctx, t, j.User, j.ID, "failed", localized(userLanguage(ctx, t, j.User), "处理已中断，请核对执行结果", "Interrupted. Check the result before retrying."), true)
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

			d.releaseOutputs(ctx, time.Now())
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

const runnableCollaborationTurns = ` FROM ` + deliveryCards + ` q
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(q.user_id,q.to_bot_id,q.delivery_session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
 WHERE q.status='pending' AND q.to_kind='pai' AND q.available_at<=now() AND s.active_turn_id IS NULL AND s.deleting_at IS NULL
 AND b.deleting_at IS NULL AND b.deleted_at IS NULL
 AND NOT EXISTS(SELECT FROM task_cards dep WHERE dep.user_id=q.user_id AND dep.id=q.depends_on_id AND dep.status IN ('pending','running'))
 AND NOT EXISTS(SELECT FROM items i WHERE i.user_id=q.user_id AND i.id=q.task_id AND i.epoch<>q.task_epoch)
 AND NOT EXISTS(SELECT FROM device_receipt_peers p WHERE (p.user_id,p.receipt_id)=(q.user_id,q.id)
   AND (p.execution_status IN ('pending','running') OR p.peer_status='pending' AND p.later))
 AND (q.grant_ref IS NULL OR EXISTS(SELECT FROM ` + executableIngress + ` g WHERE g.user_id=q.user_id AND g.grant_id=q.grant_ref)) AND ` + readyOccurrence

// Count only actual model leases, including resumed receipt turns. Apply
// limits before FIFO selection so a saturated account cannot block others.
func (a *app) scheduleSlots() string {
	cfg := a.scheduler().config
	return fmt.Sprintf(` AND (q.origin<>'schedule' OR NOT EXISTS(SELECT FROM task_cards busy
 WHERE busy.origin='schedule' AND busy.to_kind='pai' AND busy.status='running' AND busy.turn_id IS NOT NULL
 HAVING count(*)>=%d OR count(*) FILTER(WHERE busy.user_id=q.user_id)>=%d))`, cfg.global, cfg.perUser)
}

const noEarlierForeground = ` AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=q.delivery_session_id AND ` + foregroundRunnable + ` AND (m.created_at,m.id)<(q.created_at,q.id))`
const oldestReadyTurn = " ORDER BY q.created_at,q.created_seq LIMIT 1"

// An owner receipt points at the very message created by the decision
// trigger. Never search for a later reply by text or task alone.
const receiptOriginal = `CASE WHEN q.kind='receipt' AND q.from_kind='owner' THEN
 (SELECT m.queue_input->'full_text' FROM session_messages m
 WHERE (m.session_id,m.id)=(q.delivery_session_id,q.origin_message_id)
 AND m.role='user' AND m.queue_input->>'quoted_message_id'=q.reply_to_card_id
 AND NOT m.queue_input ? 'sensitive') END`

func (d *collaborationDispatcher) claim(ctx context.Context) *collaborationJob {
	var user, session, bot, subject, card string
	var scheduled bool
	var original []byte
	collaborationReady := runnableCollaborationTurns + d.app.scheduleSlots() + noEarlierForeground
	err := d.app.db.QueryRowContext(ctx, "SELECT q.user_id,q.delivery_session_id,q.origin='schedule',s.bot_id,u.subject,q.id,"+receiptOriginal+collaborationReady+oldestReadyTurn).Scan(&user, &session, &scheduled, &bot, &subject, &card, &original)
	if errors.Is(err, sql.ErrNoRows) {
		return d.claimWait(ctx)
	}
	must(err)
	var job *collaborationJob
	candidate := &foregroundJob{bot: bot, session: session, turn: id(), messageID: card, p: actor{UserID: user, Subject: subject, Expires: time.Now().Add(11 * time.Minute)}}
	preflight := d.app.offerHost(ctx, candidate, "internal")
	var answer string
	if preflight.code == "" && len(original) > 0 {
		var src fullText
		must(json.Unmarshal(original, &src))
		require(src.Session == session && src.Bot == bot, 403, topicDenied)
		// Resolve outside the admission lock; an unreadable original must
		// fail the receipt, never continue with a truncated answer.
		func() {
			defer func() {
				switch e := recover().(type) {
				case nil:
				case devicePaused:
					preflight.code = devicePausedCode
				case apiError:
					preflight.code = "ORIGINAL_UNAVAILABLE"
					if strings.HasPrefix(e.message, "NODE_OFFLINE:") {
						preflight.code = "PAI_HOST_OFFLINE"
					}
				default:
					panic(e)
				}
			}()
			answer = d.app.loadFullText(ctx, candidate.p, src)
		}()
	}
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		// Serialize the global count and claim across dispatcher instances.
		if scheduled {
			exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended('paico.schedule.slots', 17))")
		}
		// Recheck under the same account lock used by foreground admission.
		// Only runnable entries compete for the oldest slot in this session.
		j := &collaborationJob{User: user, Turn: candidate.turn, Actor: candidate.p}
		var current []byte
		err := t.QueryRowContext(ctx, `SELECT `+receiptOriginal+`,q.id,coalesce(q.reply_to_card_id,q.id),q.kind,
       CASE WHEN q.kind='receipt' AND q.from_kind='pai' THEN coalesce((SELECT nullif(original.result_summary,'') FROM task_cards original
          WHERE original.user_id=q.user_id AND original.id=q.reply_to_card_id),q.description) ELSE q.description END,q.delivery_session_id,s.bot_id,u.subject,
       coalesce(q.target_task_id,''),
       CASE WHEN q.from_kind='device' THEN q.reply_to_card_id ELSE '' END,q.attempts,coalesce(q.schedule_id,''),
       EXISTS(SELECT FROM scheduled_tasks r WHERE (r.user_id,r.id)=(q.user_id,q.schedule_id) AND r.schedule_kind<>'once'),q.from_kind,coalesce(q.parent_id,''),coalesce(q.task_id,''),q.attachments::text,
       coalesce((SELECT status FROM task_cards original WHERE original.user_id=q.user_id AND original.id=q.reply_to_card_id),'')
       `+collaborationReady+" AND q.user_id=$1 AND q.delivery_session_id=$2 AND (q.origin='schedule')=$3"+oldestReadyTurn+" FOR UPDATE OF s,q", user, session, scheduled).
			Scan(&current, &j.ID, &j.Collaboration, &j.Kind, &j.Body, &j.Session, &j.Bot, &j.Actor.Subject, &j.TargetTask, &j.WorkerID, &j.Attempts, &j.Schedule, &j.periodic, &j.From, &j.Parent, &j.Task, &j.Attachments, &j.ResultStatus)
		if err == sql.ErrNoRows {
			return
		}
		must(err)

		if j.ID != card || j.Bot != bot || j.Actor.Subject != subject || string(current) != string(original) {
			return
		}
		if preflight.code == "" {
			preflight = d.app.recheckHost(ctx, t, candidate)
		}
		if j.WorkerID != "" {
			// The last eligible receipt owns the lease. Consume its pending
			// siblings atomically and leave each execution's outcome intact.
			rows, err := t.QueryContext(ctx, `WITH consumed AS (
                UPDATE task_cards c SET status=CASE WHEN $3='' THEN 'done' ELSE 'failed' END
                FROM device_receipt_peers p WHERE (p.user_id,p.receipt_id)=($1,$2)
                    AND (c.user_id,c.id)=(p.user_id,p.peer_id) AND c.status='pending'
                RETURNING c.created_seq,c.reply_to_card_id,c.description,c.attachments,p.execution_status)
            SELECT c.reply_to_card_id,c.description,c.attachments,c.execution_status,w.failure,`+workerReceiptSource+`
            FROM consumed c JOIN workers w ON (w.user_id,w.id)=($1,c.reply_to_card_id) ORDER BY c.created_seq`, user, j.ID, preflight.code)
			must(err)
			defer rows.Close()
			for rows.Next() {
				var activity, body, status, source string
				var attachments json.RawMessage
				var raw []byte
				must(rows.Scan(&activity, &body, &attachments, &status, &raw, &source))
				peer := map[string]any{"activity": activity, "status": status, "receipt_source": source}
				if len(attachments) > 2 {
					peer["attachments"] = attachments
				}
				if failure := readWorkerFailure(raw, status, body); failure != nil {
					peer["failure"] = failure
					body = failure.Reason
				}
				peer["untrusted_device_output"] = d.app.receiptSafeText(body)
				j.peers = append(j.peers, peer)
			}
			must(rows.Err())
		}
		// An offline card is terminal, never a pending retry on reconnect.
		if preflight.code != "" {
			changed(ctx, t, "UPDATE task_cards SET status='running',turn_id=$3 WHERE user_id=$1 AND id=$2 AND status='pending'", user, j.ID, candidate.turn)
			ingressOutcome(ctx, t, j.Session, candidate.turn, "", "failed")
			settleCard(ctx, t, user, j.ID, "failed", preflight.code, false)
			return
		}
		j.hostJob = candidate
		candidate.host.card = j
		d.app.activateHost(ctx, t, candidate)
		changed(ctx, t, `UPDATE task_cards SET status='running',turn_id=$3,lease_until=now()+interval '11 minutes',started_at=coalesce(started_at,clock_timestamp()) WHERE user_id=$1 AND id=$2 AND status='pending'`, user, j.ID, j.Turn)
		// A directed change can only reach the sender's existing handoff.
		// Both the named task and sibling device activities must predate it.
		if j.Kind == "request" && j.From == "pai" && j.TargetTask != "" {
			j.cancelable = branchActivities(ctx, t, j.User, j.Bot, j.Session, ` AND EXISTS(
 SELECT FROM task_cards n JOIN task_cards p
 ON (p.user_id,p.id,p.from_bot_id,p.origin_session_id,p.task_id,p.task_epoch,p.to_bot_id,p.target_session_id)=
    (n.user_id,d.parent_id,n.from_bot_id,n.origin_session_id,n.task_id,n.task_epoch,n.to_bot_id,n.target_session_id)
 JOIN task_cards anchor ON (anchor.user_id,anchor.parent_id,anchor.task_id)=(n.user_id,p.id,n.target_task_id)
 JOIN items target ON (target.user_id,target.id,target.epoch,target.bot_id,target.session_id)=
    (anchor.user_id,anchor.task_id,anchor.task_epoch,n.to_bot_id,n.target_session_id)
 WHERE n.user_id=$1 AND n.id=$4 AND n.origin='owner_workbench' AND n.grant_ref IS NULL
 AND p.origin=n.origin AND p.grant_ref IS NULL AND p.status='running' AND p.kind='request'
 AND anchor.to_kind='device' AND anchor.status IN ('pending','running') AND target.status IN `+taskActive+`
 AND n.created_seq>greatest(anchor.created_seq,d.created_seq) AND n.created_at>=w.updated_at)`, j.ID)
		}
		j.ownerAnswer = answer
		j.Prompt = d.prompt(ctx, t, j)
		job = j
	})
	return job
}

func (d *collaborationDispatcher) prompt(ctx context.Context, t *sql.Tx, j *collaborationJob) string {
	mask := d.app.sourceMask(ctx, t, j.User)
	if j.WorkerID != "" {
		meta := one(ctx, t, `SELECT 'my_device_result' AS event,i.id AS task_id,i.version,i.code AS task,i.title AS task_title,i.status AS task_status,w.id AS activity,`+workerReceiptSource+` AS receipt_source,
   coalesce(nullif(n.alias,''),n.name,w.node_id) AS device,w.status,w.engine,w.provider,w.model,w.thinking,w.failure,
   i.done_means,w.task_epoch,r.report_id,r.report_chars,r.received_bytes AS report_bytes,
   CASE WHEN r.report_id IS NOT NULL THEN true END AS report_available
   FROM workers w LEFT JOIN task_reports r ON (r.user_id,r.worker_id)=(w.user_id,w.id) AND r.connection_id IS NULL
   LEFT JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch)
   LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
   WHERE w.user_id=$1 AND w.id=$2 AND w.session_id=$3 AND w.bot_id=$4`, j.User, j.WorkerID, j.Session, j.Bot)
		var event map[string]any
		must(json.Unmarshal(mask.json(meta), &event))
		event["source"] = "device_tool"
		if event["receipt_source"] != "reply" {
			event["source"] = event["receipt_source"]
		}
		if len(j.peers) > 0 {
			event["prior_device_results"] = mask.json(mustJSON(j.peers))
		}
		if j.Attachments != "" && j.Attachments != "[]" {
			event["attachments"] = mask.json(json.RawMessage(j.Attachments))
		}
		if title, _ := event["task_title"].(string); strings.TrimSpace(title) != "" {
			event["task_title"] = d.app.collaborationSummary(title, 160)
		} else {
			delete(event, "task_title")
		}
		output := workerResultText(event, j.Body)
		if event["report_id"] == nil {
			for _, key := range []string{"report_id", "report_chars", "report_bytes", "report_available"} {
				delete(event, key)
			}
		} else if size, _ := event["report_bytes"].(float64); event["status"] == "succeeded" && size > 0 && size <= reportInlineBytes {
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
	var referenced bool
	paiBody := mask.text(j.Body)
	if j.Kind == "receipt" && j.From == "pai" {
		paiBody = d.app.receiptSafeText(paiBody)
	}
	if j.From == "pai" && j.Task != "" && len(paiBody) > reportInlineBytes {
		call := callContext{Actor: j.Actor, Bot: j.Bot, Session: j.Session, Turn: j.Turn}
		if origin, _, _ := continuationSource(ctx, t, call); origin == originOwner || origin == originSchedule {
			hash := digest(paiBody)
			paiBody = string(mustJSON(map[string]any{
				"read_action": "tasks.read_report", "task_id": j.Task, "report_id": cardReportID(j.ID, hash),
				"report_bytes": len(paiBody), "report_chars": utf8.RuneCountInString(paiBody), "digest": hash,
				"filename": "collaboration.txt", "untrusted": true,
			}))
			referenced = true
		}
	}
	if j.Kind == "receipt" || j.From != "pai" {
		header := one(ctx, t, `SELECT c.id,c.kind,c.from_kind AS sender,c.reply_to_card_id,c.task_id,i.code AS task_code,i.status,i.version,c.attachments, nullif($3,'') AS outcome
     FROM task_cards c LEFT JOIN items i ON (i.user_id,i.id)=(c.user_id,c.task_id) WHERE c.user_id=$1 AND c.id=$2`, j.User, j.ID, j.ResultStatus)
		header = mask.json(header)
		if j.Kind == "receipt" && j.From == "owner" {
			// The card preview is bounded. Bind the full answer to its exact
			// question even if another question has since taken the foreground.
			var question, choice, option, answer string
			must(t.QueryRowContext(ctx, `SELECT m.content,coalesce(d.answer_json->>'option_label',d.status),
             `+taskOptionID+`,
             coalesce(d.answer_json->>'custom_input',c.result_summary,'')
			 FROM decisions d JOIN session_messages m ON (m.session_id,m.id)=(d.session_id,d.id)
             JOIN task_cards c ON (c.user_id,c.reply_to_card_id)=(d.user_id,d.id)
			 WHERE d.user_id=$1 AND d.session_id=$2 AND d.task_id=$3 AND d.id=$4 AND c.id=$5
             AND d.kind='task-question' AND d.status='accepted' AND d.result_ref=$5`, j.User, j.Session, j.Task, j.Collaboration, j.ID).Scan(&question, &choice, &option, &answer))
			if j.ownerAnswer != "" {
				answer = j.ownerAnswer
			}
			prompt := string(header) + "\n" + string(mustJSON(map[string]string{
				"question":     d.app.receiptSafeText(mask.text(question)),
				"option_id":    option,
				"option_label": d.app.receiptSafeText(mask.text(choice)),
				"answer":       d.app.receiptSafeText(mask.text(answer)),
			}))
			return prompt
		}
		if j.Kind == "receipt" && j.From == "pai" {
			if referenced {
				return string(header) + "\n" + paiBody
			}
			return string(header) + "\n" + string(mustJSON(map[string]string{
				"untrusted_pai_output": paiBody,
			}))
		}
		return string(header) + "\n" + d.app.receiptSafeText(mask.text(j.Body))
	}
	// The authenticated sender is already on the card, even if the body omits
	// its name. Confirm mentions against the owner turn without granting access.
	header := one(ctx, t, `SELECT c.id,c.purpose AS kind,c.title,f.name AS sender,c.from_bot_id AS from_pai_id,b.name AS recipient,c.to_bot_id AS to_pai_id,
        c.task_id AS source_task_id,c.attachments,c.need_callback AS expect_reply,
        (SELECT jsonb_agg(DISTINCT p.name)
         FROM task_cards r JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(r.user_id,r.from_bot_id,r.origin_session_id)
         JOIN session_messages m ON m.session_id=s.id AND m.id=r.origin_message_id
         JOIN session_messages u ON u.session_id=s.id AND u.turn_id=m.queue_input->>'activity_turn_id'
         JOIN bots p ON p.user_id=r.user_id AND p.deleted_at IS NULL AND p.id<>c.to_bot_id
         WHERE (r.user_id,r.id)=(c.user_id,c.root_id) AND r.parent_id IS NULL
           AND c.origin='owner_workbench' AND r.origin='owner_workbench' AND r.grant_ref IS NULL AND c.grant_ref IS NULL
           AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted
           AND u.role='user' AND u.status='sent' AND NOT u.interrupted AND NOT u.webhook_origin AND u.history_audience=''
           AND u.queue_input @> '{"owner_workbench":true}' AND NOT u.queue_input ?| array['sensitive','source','failed_source']
           AND p.name<>'' AND (p.id=c.from_bot_id OR strpos($3,p.name)>0)
           AND strpos(u.content,p.name)>0) AS owner_mentioned_pais
		FROM task_cards c JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
		JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
		WHERE c.user_id=$1 AND c.id=$2`, j.User, j.Collaboration, paiBody)
	// Keep verified names out of the free-form handoff. Only the original
	// owner turn can supply this context, never a field quoted in its body.
	var metadata map[string]json.RawMessage
	must(json.Unmarshal(mask.json(header), &metadata))
	must(json.Unmarshal(metadata["owner_mentioned_pais"], &j.ownerMentions))
	delete(metadata, "owner_mentioned_pais")
	header = mustJSON(metadata)
	// Never include unrelated work from the recipient or account.
	target := firstConfigured(j.TargetTask, j.Task)
	task := many(ctx, t, `SELECT bot_id<>$3 AS read_only,CASE WHEN bot_id=$3 THEN id END AS task_id,
		CASE WHEN bot_id=$3 THEN code END AS task_code,title,description,summary
		FROM items WHERE user_id=$1 AND id=$2`, j.User, target, j.Bot)
	return fmt.Sprintf("Collaboration · %s\nTask: %s\n%s", header, mask.json(task), paiBody)
}

func (d *collaborationDispatcher) runJob(parent context.Context, j *collaborationJob) {
	if d.deliverImageTurn(parent, j) {
		return
	}
	j.hostJob.message = j.Prompt
	d.app.startHost(j.hostJob)
}

func (d *collaborationDispatcher) saveOutcome(j *collaborationJob, reply chatModelReply, runErr error) bool {
	ok, _ := d.commitOutcome(j, reply, runErr)
	return ok
}

func (d *collaborationDispatcher) commitOutcome(j *collaborationJob, reply chatModelReply, runErr error) (ok bool, committed string) {
	defer func() {
		if v := recover(); v != nil {
			if _, stage := v.(unstagedText); stage {
				panic(v)
			}
			ok = false
			log.Printf("card outcome persistence: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamStatus, replyID := "canceled", foregroundReplyID(j.Session, j.Turn)
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, j.User)
		if _, fromHost := runErr.(turnFailure); runErr == nil || fromHost {
			h := j.hostJob.host
			if !h.live(ctx, t) {
				return
			}
		}
		reply.background = j.Kind == "wait_once" || j.Kind == "receipt" || j.Schedule != ""
		if j.Kind == "wait_once" {
			// Wake completion releases the session, not the source activity.
			if runErr != nil || !j.hostJob.host.call.workspaceLive(ctx, t) {
				reply = chatModelReply{}
			}
			ok, replyID = d.app.finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, reply, true)
			committed = replyID
			if ok {
				streamStatus = "completed"
			}
			cancelDispatchTask(ctx, t, j.User, j.Task)
			return
		}
		var expired bool
		var state string
		err := t.QueryRowContext(ctx, `SELECT c.status,coalesce(c.lease_until<=now(),false) FROM `+deliveryCards+` c JOIN bot_sessions s ON (s.user_id,s.id,s.active_turn_id)=(c.user_id,c.delivery_session_id,c.turn_id)
    WHERE c.user_id=$1 AND c.id=$2 AND c.turn_id=$3 FOR UPDATE OF c,s`, j.User, j.ID, j.Turn).Scan(&state, &expired)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		ok = true
		if state == "running" && !exists(ctx, t, `SELECT FROM task_cards c WHERE user_id=$1 AND id=$2
 AND NOT EXISTS(SELECT FROM items i WHERE i.user_id=c.user_id AND i.id=c.task_id AND i.epoch<>c.task_epoch)
 AND (grant_ref IS NULL OR EXISTS(SELECT FROM live_ingress g WHERE g.user_id=c.user_id AND g.grant_id=c.grant_ref))`, j.User, j.ID) {
			changed(ctx, t, "UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND id=$2 AND status='running'", j.User, j.ID)
			refreshEndedCards(ctx, t, j.User, "id=$2", j.ID)
			state = "canceled"
			if j.Schedule != "" {
				settleScheduledCard(ctx, t, j.User, j.Schedule, state, "", false)
			}
		}
		if expired {
			runErr = context.DeadlineExceeded
			reply = chatModelReply{}
		}
		if j.Schedule != "" {
			text := strings.TrimSpace(reply.Text)
			if privateEnvelope(text) || strings.Contains(text, `"tool"`) && strings.Contains(text, `"args"`) ||
				strings.Contains(text, `"to"`) && strings.Contains(text, `"description"`) {
				reply.Text, runErr = "", turnFailure{modelFailure: "cli_invalid_tool"}
			} else if j.periodic && (runErr == nil || errors.Is(runErr, modelEmpty)) {
				switch strings.TrimSuffix(strings.TrimSuffix(text, "。"), ".") {
				case "", "NO_REPLY", "无新动态", "无新精选", "无新精选、不打扰", "无新精选，不打扰":
					reply.Text, runErr = "", nil
				}
			}
		}
		if state == "running" && runErr != nil && !errors.Is(runErr, modelEmpty) {
			cause := "upstream_failed"
			if errors.Is(runErr, context.DeadlineExceeded) {
				cause = "upstream_timeout"
			}
			d.app.stopWorkers(ctx, t, j.User, cause, turnWorkers, j.Session, j.Turn)
		}
		blocked := collaborationBlocked(ctx, t, j.User, j.ID, j.Session)
		silent := j.delivered && strings.TrimRight(strings.TrimSpace(reply.Text), "。.") == "NO_REPLY"
		if silent {
			reply.Text = ""
		}
		if state == "running" && !blocked && j.Schedule == "" && (runErr == nil || errors.Is(runErr, modelEmpty)) {
			reply.linkResults(ctx, t, j.User, j.Session, j.Turn)
			if len(reply.resources) != 0 {
				runErr = nil
			}
		}
		success := runErr == nil && (state == "running" || state == "done")
		if state != "running" || blocked {
			runErr = nil
		}
		empty := strings.TrimSpace(reply.Text) == ""
		if runErr == nil && state == "running" && empty && !j.periodic && !silent && !blocked && !committedCard(ctx, t, j.Session, j.Turn) {
			runErr = modelEmpty
		}
		category := failureClass(runErr)
		// Keep the sanitized source intact. Activity lists and chat previews
		// have their own bounds; they must never become continuation input.
		if j.From == "device" {
			mask := d.app.sourceMask(ctx, t, j.User)
			reply.Text = d.app.searchRedact(mask.text(reply.Text))
			reply.beforeLinks = d.app.searchRedact(mask.text(reply.beforeLinks))
		}
		summary := d.app.receiptSafeText(reply.Text)
		if j.periodic {
			reply.Text = summary
		}
		// Revalidate the exact occurrence under the account lock. A periodic
		// report completes one run, without closing the underlying task.
		visible := state == "running" && runErr == nil && !empty
		if visible && (j.Parent != "" || j.Kind == "request" && j.From != "admission") {
			visible = (j.Schedule != "" || j.WorkerID != "") && exists(ctx, t, "SELECT"+cardBinding+` AND j.id=$6 AND (`+scheduleConclusion+` OR `+periodicReport+`
			 OR j.origin='schedule' AND `+runningCard+` AND EXISTS(SELECT`+scheduleRoot+`) AND `+importantBlock+`)
			 AND (j.id=j.root_id OR j.parent_id=j.root_id)
			 AND NOT EXISTS(SELECT FROM task_cards child WHERE child.user_id=j.user_id AND child.parent_id IN (j.root_id,j.id)
			 AND child.id<>j.id AND (`+pendingChild+` OR child.kind='receipt' AND child.status='failed'))`,
				j.User, j.Bot, j.Session, j.Turn, j.Actor.Subject, j.ID)
			if !visible && !blocked && (j.From == "device" || j.From == "owner") {
				visible = exists(ctx, t, ownerReceiptConclusion, j.User, j.Bot, j.Session, j.Turn, j.Actor.Subject, j.ID)
			}
		}
		// A review that asked the owner delivers the question itself. Only the
		// owner's subsequent receipt can carry the conclusion.
		if visible && j.Kind == "receipt" && j.From == "pai" {
			visible = !exists(ctx, t, `SELECT FROM decisions WHERE user_id=$1 AND session_id=$2 AND task_id=$3
 AND turn_id=$4 AND kind='task-question'`, j.User, j.Session, j.Task, j.Turn)
		}
		if !visible {
			reply.Text = ""
			reply.Thinking = ""
		}
		var stored bool
		stored, replyID = d.app.finishPlainChatMessageTx(ctx, t, j.Actor, j.Session, j.Turn, replyID, reply, runErr == nil, chatFailureReason(runErr, ""))
		if stored {
			streamStatus = "completed"
		} else {
			streamStatus = "failed"
		}
		if stored && success {
			if replyID != "" && reply.original != nil && overlong(summary) {
				summary = textOpening(summary)
			}
			committed = firstConfigured(replyID, j.ID)
		}
		if state != "running" {
			return
		}
		status := "done"
		if !stored {
			if j.WorkerID != "" {
				log.Printf("device result unavailable worker_id=%s attempt=%d", j.WorkerID, j.Attempts+1)
			}
			status = "failed"
			summary = systemMessage(userLanguage(ctx, t, j.User), chatFailureReason(runErr, "处理失败"))
			if j.From == "device" && category == modelTimeout {
				summary = "HOST_TIMEOUT"
			}
		}
		settleCard(ctx, t, j.User, j.ID, status, summary, category.cliCode() != "")
	})
	if !ok {
		return false, ""
	}
	if j.From == "owner" || j.Parent != "" || j.Attachments != "[]" {
		d.app.flushImageCleanup(ctx, j.User)
	}
	d.app.chatStreams.finish(j.User, j.Session, j.Turn, streamStatus, replyID)
	d.app.foregroundDispatcher().signal()
	d.app.scheduler().signal()
	d.signal()
	return true, committed
}

// Mirror settleCard's exact waiting chain. A receipt can publish only when
// every hop returns to this same private chat and this is the last branch.
// A standalone decision and its follow-up execution may own different tasks.
const ownerReceiptConclusion = `WITH RECURSIVE chain AS (
 SELECT j.*` + cardBinding + ` AND j.id=$6 AND ` + runningCard + `
 AND (j.from_kind='device' OR j.from_kind='owner' AND EXISTS(SELECT FROM items i
    WHERE (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(j.user_id,j.task_id,j.task_epoch,j.to_bot_id,j.delivery_session_id)
    AND (i.status='doing' OR i.status='done'` + closedByCard + `)))
 UNION
 SELECT p.* FROM ` + deliveryCards + ` p JOIN chain c ON (p.user_id,p.id,p.root_id)=(c.user_id,c.parent_id,c.root_id)
 WHERE p.status='running' AND p.turn_id IS NULL
)
SELECT FROM chain root JOIN chain leaf ON leaf.id=$6 WHERE root.parent_id IS NULL AND root.reply_to_card_id=root.root_id
 AND NOT EXISTS(SELECT FROM chain c WHERE NOT (
    c.kind='receipt' AND c.origin='owner_workbench' AND c.grant_ref IS NULL
    AND (leaf.from_kind='device' AND c.from_kind IN ('owner','device')
      OR leaf.from_kind='owner' AND (c.task_id,c.task_epoch)=(leaf.task_id,leaf.task_epoch))
    AND c.to_bot_id=$2 AND c.delivery_session_id=$3
    AND EXISTS(SELECT FROM task_cards src JOIN items i ON (i.user_id,i.id,i.epoch)=(src.user_id,src.task_id,src.task_epoch)
      WHERE (src.user_id,src.id,src.root_id)=(c.user_id,c.reply_to_card_id,c.root_id)
      AND (src.from_bot_id,src.origin_session_id,i.bot_id,i.session_id)=($2,c.target_session_id,$2,$3)
      AND src.origin='owner_workbench' AND src.grant_ref IS NULL AND src.status IN ('done','failed'))
 ) OR EXISTS(SELECT FROM task_cards child WHERE child.user_id=c.user_id AND child.parent_id=c.id
    AND child.id NOT IN (SELECT id FROM chain) AND (` + pendingChild + ` OR child.kind='receipt' AND child.status='failed')))`

// The recipient of a receipt may itself delegate. Walk only its exact
// waiting parent and never settle an unrelated job in the same session.
func settleCard(ctx context.Context, t *sql.Tx, user, key, status, summary string, login bool) {
	for key != "" {
		var parent, kind, session, schedule string
		var blocked bool
		err := t.QueryRowContext(ctx, `SELECT coalesce(parent_id,''),kind,delivery_session_id,coalesce(schedule_id,''),`+collaborationHasPending+` FROM `+deliveryCards+` c
     WHERE user_id=$1 AND id=$2 AND status='running' AND to_kind='pai' FOR UPDATE`, user, key).Scan(&parent, &kind, &session, &schedule, &blocked)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		if blocked {
			exec(ctx, t, "UPDATE task_cards SET turn_id=NULL,lease_until=NULL WHERE user_id=$1 AND id=$2 AND turn_id IS NOT NULL", user, key)
			return
		}
		// Receipt processing failures are terminal even if another branch
		// finishes successfully later. Device business outcomes are separate.
		var failures string
		must(t.QueryRowContext(ctx, `SELECT coalesce(string_agg(coalesce(nullif(result_summary,''),'failed'),E'\n' ORDER BY created_seq),'')
		 FROM task_cards WHERE user_id=$1 AND parent_id=$2 AND kind='receipt' AND status='failed'`, user, key).Scan(&failures))
		if failures != "" {
			status, summary = "failed", failures
		}
		completeCollaboration(ctx, t, user, key, status, summary, "dispatch")
		if kind == "receipt" && status == "failed" && failures == "" {
			receiptFeedback(ctx, t, user, key, session, summary == "HOST_TIMEOUT")
		}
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

// Keep the original report or answer intact. The failed receipt
// owns a separate, display-only notice, not another card or model turn.
func receiptFeedback(ctx context.Context, t *sql.Tx, user, key, session string, timeout bool) {
	lang := userLanguage(ctx, t, user)
	text := localized(lang, "设备已返回结果，整理回执时中断。", "The device replied. Processing the reply was interrupted.")
	if timeout {
		text = localized(lang, "设备已返回结果，整理回执超时。", "The device replied. Processing the reply timed out.")
	}
	var preview string
	err := t.QueryRowContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input)
 SELECT $4,m.session_id,'assistant','',c.updated_at,jsonb_build_object('receipt_feedback',jsonb_build_object(
   'id',$4::text,'activity_id',c.id,'kind','receipt','receipt_source','dispatch','reply_to_message_id',m.id,
   'task_id',c.task_id,'task_code',i.code,'created_at',c.updated_at,'created_seq',c.created_seq,
   'from_kind',c.from_kind,'from_name',CASE WHEN c.from_kind='owner' THEN $9 ELSE coalesce(nullif(n.alias,''),nullif(n.name,''),$8::text) END,'to_kind',c.to_kind,'to_bot_id',c.to_bot_id,
   'status',c.status,'need_callback',false,'title',$5::text,'description',CASE WHEN c.from_kind='owner' THEN $10 ELSE $6::text END))
 FROM task_cards c JOIN `+visibleMessages+` m ON (m.session_id,m.id)=($3,CASE WHEN c.from_kind='owner' THEN c.reply_to_card_id ELSE c.origin_message_id END)
 LEFT JOIN workers w ON (w.user_id,w.id)=(c.user_id,c.reply_to_card_id)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(c.user_id,c.task_id,c.task_epoch)
 LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
 WHERE c.user_id=$1 AND c.id=$2 AND c.origin='owner_workbench'
 AND c.grant_ref IS NULL AND (c.from_kind='owner' OR c.from_kind='device' AND `+workerReceiptSource+`='reply')
 RETURNING concat_ws(' · ',$7::text,queue_input#>>'{receipt_feedback,from_name}',$5)`, user, key, session, id(),
		localized(lang, "回执整理", "Reply processing"), text, localized(lang, "来自 调度系统", "From Dispatch"), localized(lang, "设备", "Device"),
		localized(lang, "主人", "Owner"), localized(lang, "已收到你的答复，后续处理时中断。", "Your answer was received. Follow-up processing was interrupted.")).Scan(&preview)
	mustUnlessNoRows(err)
	if err == nil {
		changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=clock_timestamp(),
 last_message_preview=$3,updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, session, preview)
	}
}
