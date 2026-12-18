package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"time"
)

// One external source can propose one bounded operation. It never receives a
// workspace capability, an internal conversation ID or the result of the job.
func (a *app) proposeAdmission(ctx context.Context, t *sql.Tx, user, bot, channel, source, origin, actorID, goal string) {
	require(source != "" && (channel == "webhook" || channel == "im" || channel == "shared"), 400, "invalid external source")
	goal = required(a.connectorText(goal, ""))
	require(len(goal) <= 32<<10, 400, "goal too long")
	var prior string
	err := t.QueryRowContext(ctx, `SELECT scope_json->>'goal' FROM admissions WHERE user_id=$1 AND channel=$2 AND source_id=$3`, user, channel, source).Scan(&prior)
	if err == nil {
		require(prior == goal, 409, "source intent changed")
		return
	}
	mustUnlessNoRows(err)
	p := actor{UserID: user}
	must(t.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1", user).Scan(&p.Subject))
	a.checkQuota(ctx, t, user, int64(len(goal)))
	lang := userLanguage(ctx, t, user)
	title := map[string]string{"webhook": localized(lang, "Webhook 执行请求", "Webhook execution request"), "im": localized(lang, "外部消息执行请求", "External message execution request"), "shared": localized(lang, "共享访客执行请求", "Guest execution request")}[channel]
	session := a.createChatSession(ctx, t, p, bot, title)
	task := a.insertTask(ctx, t, user, "", bot, session, "doing", input{"title": mustJSON(title)})
	changed(ctx, t, `UPDATE items SET status='needs-you' WHERE user_id=$1 AND id=$2`, user, task)
	key, activity := id(), id()
	expires := time.Now().UTC().Add(24 * time.Hour)
	scope := map[string]string{"action": "devices.use", "goal": goal}
	card := map[string]any{"kind": "agent-approval", "decision_kind": "admission", "approval_id": key, "title": title, "description": goal,
		"engine_name": localized(lang, "派派", "Pai"), "operation": "tool", "target": "skiff", "target_kind": "admission", "target_id": key, "action_key": "devices.use", "action_label": title, "action_label_en": "External device request", "options": []string{"allow", "deny"}, "expires_at": expires}
	insertDecision(ctx, t, user, session, "", task, activity, title+"\n"+goal, card, scope, nil)
	exec(ctx, t, `INSERT INTO admissions(user_id,id,channel,origin,source_id,actor,audience,bot_id,session_id,task_id,task_epoch,decision_id,scope_json,status,expires_at)
 VALUES($1,$2,$3,$4,$5,$6,'external',$7,$8,$9,1,$10,$11,'pending',$12)`, user, key, channel, origin, source, actorID, bot, session, task, activity, string(mustJSON(scope)), expires)
	changed(ctx, t, `UPDATE bot_sessions SET unread_count=1,has_unread=true,last_message_at=now(),last_message_preview=$2 WHERE id=$1`, session, title)
}

func (a *app) requestExternalAdmission(ctx context.Context, c callContext, i input) {
	scheduleFields(i, "task")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		channel, source, actorID := "shared", c.SourceMessageID, digest(c.Actor.Subject)
		origin := originIM
		switch {
		case c.Webhook.ID != "":
			require(webhookTurnValid(ctx, t, c.Webhook, c.Actor, c.Bot, c.Session, c.Turn, false) && exists(ctx, t, "SELECT FROM bot_webhook_deliveries WHERE id=$1 AND NOT is_sample", c.Webhook.DeliveryID), 403, "invalid webhook")
			channel, source, actorID = "webhook", c.Webhook.DeliveryID, c.Webhook.ID
			origin = originWebhook
		case c.IM:
			channel = "im"
			err := t.QueryRowContext(ctx, `SELECT i.connector_id FROM connector_inbox i
                JOIN connectors c ON (c.user_id,c.id,c.bot_id,c.app_id)=(i.user_id,i.connector_id,i.bot_id,i.source_app_id)
                WHERE i.user_id=$1 AND i.bot_id=$2 AND i.session_id=$3 AND i.turn_id=$4 AND i.state='running' AND c.enabled
                AND EXISTS(SELECT`+activeSession+`)`, c.liveArgs()...).Scan(&actorID)
			require(err != sql.ErrNoRows, 403, "conversation access expired")
			must(err)
		default:
			require(c.pass().shared && a.sharedProjectAccess(ctx, t, c.Actor, c.Project, c.Bot), 403, "shared context required")
		}
		a.proposeAdmission(ctx, t, c.Actor.UserID, c.Bot, channel, source, origin, actorID, i.str("task"))
	})
}

// The decision, its one child grant and the durable command commit together.
// Only this owner-only endpoint can mint the latter. No external text is
// replayed as an owner instruction, even on a retry after a crash.
func decideAdmission(ctx context.Context, t *sql.Tx, p actor, session, task, activity, approval, status string) {
	var goal, origin string
	var version int
	err := t.QueryRowContext(ctx, `SELECT a.scope_json->>'goal',a.origin,a.policy_version FROM admissions a JOIN decisions d ON (d.user_id,d.id,d.task_id,d.session_id,d.task_epoch)=(a.user_id,a.decision_id,a.task_id,a.session_id,a.task_epoch)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 WHERE a.user_id=$1 AND a.session_id=$2 AND a.task_id=$3 AND a.decision_id=$4 AND a.id=$5 AND a.status='pending' AND i.status='needs-you'
 AND a.expires_at>clock_timestamp() AND a.revoked_at IS NULL AND (a.policy_version=1 OR EXISTS(SELECT FROM bound_ingress r WHERE (r.user_id,r.id)=(a.user_id,a.id))) AND d.revision=1 AND d.kind='admission' AND d.status='pending'
 AND d.target_id=a.id AND d.payload_json->'proposal'=a.scope_json AND d.payload_json#>>'{card,description}'=a.scope_json->>'goal'
 AND (a.channel='shared' OR EXISTS(SELECT FROM connectors c WHERE (a.policy_version<>1 OR c.updated_at<=a.created_at) AND c.user_id=a.user_id AND c.bot_id=a.bot_id AND c.id=a.actor AND c.enabled AND (a.channel<>'webhook' OR c.config @> '{"inbound_enabled":true}')) OR $6='denied') FOR UPDATE`, p.UserID, session, task, activity, approval, status).Scan(&goal, &origin, &version)
	require(err != sql.ErrNoRows, 409, "approval no longer active")
	must(err)
	settleDecision(ctx, t, p.UserID, session, activity, status)
	accept := status == "allowed"
	changed(ctx, t, `UPDATE admissions SET status=CASE WHEN $3 THEN 'approved' ELSE 'declined' END WHERE user_id=$1 AND id=$2`, p.UserID, approval, accept)
	changed(ctx, t, `UPDATE items SET status=CASE WHEN $3 THEN 'doing' ELSE 'canceled' END WHERE user_id=$1 AND id=$2`, p.UserID, task, accept)
	if !accept {
		return
	}
	command := id()
	changed(ctx, t, `INSERT INTO admissions(user_id,id,channel,origin,source_id,parent_admission_id,actor,audience,bot_id,session_id,task_id,task_epoch,decision_id,scope_json,status,expires_at,policy_version)
 SELECT user_id,$3,'internal',origin,$3,id,actor,'internal',bot_id,session_id,task_id,task_epoch,decision_id,scope_json,'active',least(expires_at,now()+interval '1 hour'),policy_version
 FROM admissions WHERE user_id=$1 AND id=$2`, p.UserID, approval, command)
	if version == 2 {
		changed(ctx, t, "UPDATE decisions SET result_ref=$3 WHERE user_id=$1 AND id=$2 AND result_ref IS NULL", p.UserID, activity, command)
		queueIngress(ctx, t, command, session, goal, origin, command, task)
		return
	}
	exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,queue_input) VALUES($1,$2,'user',$3,'queued','{"source":{"kind":"admission"}}')`, command, session, goal)
}

type admissionCommand struct{ ID, Task, Goal, Origin string }

// Keep pre-M1 devices.use proposals narrow. They cannot become task.execute
// grants. New connector requests never enter this compatibility path.
func (a *app) runLegacyDeviceAdmission(ctx context.Context, j *foregroundJob) bool {
	var cmd admissionCommand
	err := a.db.QueryRowContext(ctx, `SELECT id,task_id,scope_json->>'goal',origin,expires_at FROM admissions WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND id=$4 AND channel='internal' AND policy_version=1 AND scope_json->>'action'='devices.use'`, j.p.UserID, j.bot, j.session, j.messageID).Scan(&cmd.ID, &cmd.Task, &cmd.Goal, &cmd.Origin, &j.p.Expires)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	ctx = context.WithValue(ctx, admissionCommand{}, cmd)
	args := input{"task": mustJSON(cmd.Goal), "task_id": mustJSON(cmd.Task)}
	route := a.resolveExecution(ctx, a.db, j.p, j.bot, "", "")
	if route.Status != "ready" {
		a.finishPlainChat(j.p, j.session, j.turn, route.Message, "", true)
		return true
	}
	args["node_id"] = mustJSON(route.NodeID)
	a.dispatch(ctx, j.p, j.bot, args, "plain_chat", "", dispatchOrigin{Session: j.session, Turn: j.turn})
	a.finishPlainChat(j.p, j.session, j.turn, localized(userLanguage(ctx, a.db, j.p.UserID), "已提交设备执行。", "Submitted for device execution."), "", true)
	return true
}

func consumeAdmission(ctx context.Context, t *sql.Tx, user, bot, task, goal, job string, origin dispatchOrigin) {
	cmd, ok := ctx.Value(admissionCommand{}).(admissionCommand)
	if !ok {
		return
	}
	res, err := t.ExecContext(ctx, `UPDATE decisions d SET result_ref=$7 FROM admissions a JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 JOIN admissions parent ON (parent.user_id,parent.id)=(a.user_id,a.parent_admission_id)
 WHERE (a.user_id,a.bot_id,a.session_id,a.id,a.task_id)=($1,$2,$3,$4,$5) AND a.scope_json->>'goal'=$6 AND a.scope_json->>'action'='devices.use'
 AND a.status='active' AND a.revoked_at IS NULL AND a.expires_at>clock_timestamp() AND a.policy_version=1 AND i.status='doing'
 AND parent.status='approved' AND parent.revoked_at IS NULL AND parent.scope_json=a.scope_json AND parent.decision_id=a.decision_id
 AND (parent.channel='shared' OR EXISTS(SELECT FROM connectors c WHERE c.updated_at<=parent.created_at AND c.user_id=a.user_id AND c.bot_id=a.bot_id AND c.id=a.actor AND c.enabled AND (parent.channel<>'webhook' OR c.config @> '{"inbound_enabled":true}')))
 AND (d.user_id,d.id,d.task_id,d.task_epoch)=(a.user_id,a.decision_id,a.task_id,a.task_epoch) AND d.result_ref IS NULL AND d.status='accepted' AND d.payload_json->'proposal'=a.scope_json
 AND EXISTS(SELECT FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$8 AND s.deleting_at IS NULL AND s.active_turn_expires_at>clock_timestamp())`, user, bot, origin.Session, cmd.ID, task, goal, job, origin.Turn)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	require(n == 1, 409, "admission expired or consumed")
}

// Bind pending decisions to the original grant, not merely its reusable task.
func (a *app) expireGrantDecisions(ctx context.Context, t *sql.Tx, user, task, grant string) {
	var pending []struct{ ID, Session, Worker, Node, Path, Question string }
	must(json.Unmarshal(many(ctx, t, `SELECT DISTINCT d.id,d.session_id AS session,w.id AS worker,w.node_id AS node,w.local_path AS path,w.pending_question_id AS question FROM decisions d
 JOIN admissions g ON (g.user_id,g.task_id,g.task_epoch)=(d.user_id,d.task_id,d.task_epoch)
 LEFT JOIN workers w ON d.kind='worker-decision' AND w.status='waiting_user'
 AND (w.user_id,w.id,w.task_id,w.task_epoch,w.session_id,w.pending_question_id)=
     (d.user_id,d.target_id,d.task_id,d.task_epoch,d.session_id,d.payload_json#>>'{card,worker_decision,question_id}')
 WHERE g.user_id=$1 AND g.task_id=$2 AND ($3='' OR g.id=$3) AND g.finalized_at IS NULL AND d.status='pending'
 AND (d.id=g.decision_id OR EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.id,c.grant_ref)=(d.user_id,d.id,g.id)))`, user, task, grant), &pending))
	for _, d := range pending {
		settleDecision(ctx, t, user, d.Session, d.ID, "expired")
		if d.Worker != "" {
			var job workerJob
			job.UserID, job.ID, job.NodeID, job.Path = user, d.Worker, d.Node, d.Path
			cancelWorkerTx(ctx, t, job, "", d.Question)
			onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), user, d.Node) })
		}
	}
}

// A completed ingress turn retains only its original, expiring publication
// binding. The task is already closed, so executableIngress excludes it.
func closeTaskAdmissions(ctx context.Context, t *sql.Tx, user, task, grant string) {
	exec(ctx, t, `UPDATE admissions SET status='revoked',revoked_at=now()
	 WHERE user_id=$1 AND task_id=$2 AND status IN ('pending','active') AND finalized_at IS NULL
	 AND NOT (policy_version=2 AND status='active' AND id=$3)`, user, task, grant)
	if grant != "" {
		changed(ctx, t, `UPDATE admissions SET outcome='succeeded' WHERE user_id=$1 AND task_id=$2 AND id=$3 AND status='active' AND outcome IS DISTINCT FROM 'stopped'`, user, task, grant)
	}
}

func (a *app) expireAdmissions(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("admission expiration deferred")
		}
	}()
	a.settleIngress(ctx)
	var due []struct{ User, Session, Decision string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS "User",session_id AS "Session",decision_id AS "Decision" FROM admissions WHERE status='pending' AND expires_at<=now() LIMIT 100`), &due))
	for _, d := range due {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.User)
			if !exists(ctx, t, `SELECT FROM admissions WHERE user_id=$1 AND decision_id=$2 AND status='pending' AND expires_at<=now() FOR UPDATE`, d.User, d.Decision) {
				return
			}
			settleDecision(ctx, t, d.User, d.Session, d.Decision, "expired")
			exec(ctx, t, `UPDATE admissions SET status='expired' WHERE user_id=$1 AND decision_id=$2`, d.User, d.Decision)
			exec(ctx, t, `UPDATE items i SET status='canceled',cancel_reason=$3 FROM admissions g
 WHERE g.user_id=$1 AND g.decision_id=$2 AND (i.user_id,i.id,i.epoch)=(g.user_id,g.task_id,g.task_epoch)
 AND i.project_id IS NULL AND i.status='needs-you'`, d.User, d.Decision, localized(userLanguage(ctx, t, d.User), "请求已过期", "Request expired"))
		})
	}
}
