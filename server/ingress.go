package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

const (
	requireApproval = "require_approval"
	botJudged       = "bot_judged"
	fullTrust       = "full_trust"
)

func trustInput(i input, previous string) string {
	// Compatibility clients never silently change the owner's existing choice.
	if i["trust_mode"] == nil && previous != "" {
		return previous
	}
	switch mode := i.str("trust_mode"); mode {
	case fullTrust, botJudged:
		return mode
	}
	return requireApproval
}

// An intake is all or nothing. The only execution input is the bounded,
// normalized text on the card, never an unreviewed tail of the provider body.
func (a *app) intake(ctx context.Context, t *sql.Tx, user, bot, channel, key, source, thread, mode, principal, goal string) {
	var revision, request, target string
	if channel == "im" {
		must(t.QueryRowContext(ctx, `SELECT c.policy_revision::text,m.request_digest,encode(sha256(convert_to(
   jsonb_build_array(m.source_app_id,m.external_chat_id,m.chat_type,m.sender_id,m.reply_id,c.policy_revision)::text,'UTF8')),'hex')
   FROM connector_inbox m JOIN connectors c ON (c.user_id,c.id)=(m.user_id,m.connector_id) WHERE m.user_id=$1 AND m.seq=$2`, user, source).Scan(&revision, &request, &target))
	} else {
		must(t.QueryRowContext(ctx, `SELECT c.policy_revision::text,d.request_digest,encode(sha256(convert_to(
   jsonb_build_array(d.delivery_id,d.event_key,c.id,c.policy_revision)::text,'UTF8')),'hex')
   FROM bot_webhook_deliveries d JOIN connectors c ON (c.user_id,c.id)=(d.user_id,d.webhook_id) WHERE d.user_id=$1 AND d.id=$2`, user, source).Scan(&revision, &request, &target))
	}
	goal = required(goal)
	require(len(goal) <= 32<<10, 400, "request too long")

	p := actor{UserID: user}
	var session, provider string
	must(t.QueryRowContext(ctx, `SELECT u.subject,c.kind,coalesce(s.id,'')
		FROM connectors c JOIN users u ON u.id=c.user_id
		LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(c.user_id,c.bot_id,c.default_topic_id)
			AND s.closed_at IS NULL AND NOT s.is_main AND `+internalTopic+`
		WHERE c.user_id=$1 AND c.bot_id=$2 AND c.id=$3`, user, bot, key).Scan(&p.Subject, &provider, &session))
	if session == "" {
		session = a.mainSession(ctx, t, p, bot)
	}
	lang := userLanguage(ctx, t, user)
	title := localized(lang, "外部消息请求", "Incoming message")
	origin := originIM
	if channel == "webhook" {
		title = localized(lang, "Webhook 请求", "Webhook request")
		origin = originWebhook
	}
	// A concurrent owner turn in this chat is never the source of an admission.
	task, root := id(), id()
	exec(ctx, t, "INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,$5,'doing')", user, task, bot, session, title)
	scope := map[string]string{"action": "task.execute", "goal": goal, "mode": mode, "revision": revision, "thread": thread, "entry": session, "principal": principal, "request": request, "target": target}
	expires := time.Now().UTC().Add(24 * time.Hour)
	state, decision := "active", ""
	if mode == requireApproval {
		decision, state = id(), "pending"
		changed(ctx, t, "UPDATE items SET status='needs-you' WHERE user_id=$1 AND id=$2", user, task)
		card := map[string]any{"kind": "agent-approval", "decision_kind": "admission", "approval_id": root, "title": title, "description": goal,
			"engine_name": localized(lang, "派派", "Pai"), "operation": "tool", "target": "skiff", "target_kind": "admission", "target_id": root,
			"action_key": "task.execute", "action_label": title, "action_label_en": "External request", "options": []string{"allow", "deny"}, "expires_at": expires}
		insertDecision(ctx, t, user, session, "", task, decision, title+"\n"+goal, card, scope, nil)
	} else {
		expires = time.Now().UTC().Add(time.Hour)
	}
	changed(ctx, t, `INSERT INTO admissions(user_id,id,channel,origin,source_id,actor,audience,bot_id,session_id,task_id,task_epoch,decision_id,scope_json,status,expires_at,policy_version)
 VALUES($1,$2,$3,$4,$5,$6,'external',$7,$8,$9,1,nullif($10,''),$11,$12,$13,2)`, user, root, channel, origin, source, key, bot, session, task, decision, string(mustJSON(scope)), state, expires)
	if channel == "im" {
		changed(ctx, t, "UPDATE connector_inbox SET admission_id=$3 WHERE user_id=$1 AND seq=$2", user, source, root)
	} else {
		changed(ctx, t, "UPDATE bot_webhook_deliveries SET admission_id=$3 WHERE user_id=$1 AND id=$2", user, source, root)
	}
	if decision == "" {
		// Show the admitted text without granting an owner turn or exposing the grant.
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,history_audience,queue_input)
			VALUES($1,$2,'user',$3,$4,jsonb_build_object('source',jsonb_build_object('kind','admission','channel',$5::text)))`, root, session, goal, origin, provider)
		queueIngress(ctx, t, root, session, goal, origin, root, task)
	}
	changed(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=clock_timestamp(),last_message_preview=$2 WHERE id=$1", session, title)
}

func queueIngress(ctx context.Context, t *sql.Tx, message, session, goal, origin, grant, task string) {
	changed(ctx, t, `INSERT INTO task_cards(user_id,id,task_id,root_id,from_kind,to_bot_id,target_session_id,description,origin,grant_ref,need_callback)
 SELECT user_id,$1,$6,$1,'admission',bot_id,id,$3,$4,$5,false FROM bot_sessions WHERE id=$2`, message, session, goal, origin, grant, task)
}

// live_ingress validates the original binding for publication too. Execution
// additionally requires an open task in the very same epoch.
const executableIngress = `(SELECT g.* FROM live_ingress g JOIN items i ON (i.user_id,i.id,i.epoch)=(g.user_id,g.task_id,g.task_epoch) WHERE i.status NOT IN ('done','canceled'))`

const ingressTurn = ` FROM ` + executableIngress + ` a
 WHERE (a.user_id,a.bot_id,a.session_id,a.grant_id)=($1,$2,$3,$6)
 AND EXISTS(SELECT` + activeSession + `)
 AND (EXISTS(SELECT FROM task_cards j WHERE (j.user_id,j.target_session_id,j.turn_id,j.grant_ref,j.id)=($1,$3,$4,$6,$7)
     AND j.status='running' AND j.lease_until>clock_timestamp())
 OR EXISTS(SELECT FROM session_messages m WHERE (m.session_id,m.turn_id,m.id)=($3,$4,$7)
     AND m.role='user' AND m.queue_input#>>'{source,grant}'=$6))`

// External admissions are minted for exactly one task. The
// binding view checks its current state; also fence resolved/replayed objects.
func (c callContext) checkIngressTarget(task string) {
	require(c.IngressID == "" || task == c.SourceTaskID, 403, "request target mismatch")
}

func ingressLive(ctx context.Context, q querier, c callContext) bool {
	return exists(ctx, q, "SELECT"+ingressTurn+" AND (a.task_id,a.mode)=($8,$9)", append(c.liveArgs(), c.IngressID, c.SourceMessageID, c.SourceTaskID, c.TrustMode)...)
}

func bindIngress(ctx context.Context, t *sql.Tx, c *callContext) bool {
	var grant string
	err := t.QueryRowContext(ctx, `SELECT grant_ref FROM task_cards
        WHERE user_id=$1 AND target_session_id=$2 AND turn_id=$3 AND status='running' AND grant_ref IS NOT NULL AND from_kind<>'pai'
        UNION ALL SELECT coalesce(queue_input#>>'{source,grant}','') FROM session_messages
        WHERE session_id=$2 AND turn_id=$3 AND role='user' AND queue_input#>>'{source,kind}'='admission'`,
		c.Actor.UserID, c.Session, c.Turn).Scan(&grant)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	err = t.QueryRowContext(ctx, "SELECT a.mode,a.task_id,a.origin"+ingressTurn, append(c.liveArgs(), grant, c.SourceMessageID)...).Scan(&c.TrustMode, &c.TaskID, &c.RootOrigin)
	require(err != sql.ErrNoRows, 403, "request no longer active")
	must(err)
	c.SourceTaskID, c.IngressID, c.WorkspaceWriteMode = c.TaskID, grant, "ingress"
	return true
}

// Only a committed turn of the root (or a bound answer/receipt) may
// contribute an outcome. A different conversation turn is never a result.
func ingressOutcome(ctx context.Context, t *sql.Tx, session, turn, message, outcome string) {
	exec(ctx, t, `UPDATE admissions a SET outcome=$3,result_message_id=nullif($4,'')
 WHERE a.session_id=$1 AND a.policy_version=2 AND a.status='active' AND a.finalized_at IS NULL AND a.outcome IS DISTINCT FROM 'stopped' AND (
  EXISTS(SELECT FROM session_messages m WHERE m.session_id=$1 AND m.turn_id=$2 AND m.role='user' AND m.queue_input#>>'{source,grant}'=a.id)
  OR EXISTS(SELECT FROM task_cards j WHERE j.user_id=a.user_id AND j.target_session_id=$1 AND j.turn_id=$2 AND j.grant_ref=a.id))`, session, turn, outcome, message)
}

// Result publication is a separate capability. Private free text, tool output,
// URLs and errors are never a valid group/webhook result. Only public status
// and the permanent task reference leave this boundary.
func ingressConclusion(lang, code string, failed bool) string {
	if failed {
		return code + " · " + localized(lang, "请求未能完成。", "The request could not be completed.")
	}
	return code + " · " + localized(lang, "请求已完成。", "The request is complete.")
}

const ingressBlocked = `EXISTS(SELECT FROM task_cards b WHERE b.user_id=r.user_id AND (b.grant_ref=g.id OR (b.task_id=r.task_id AND b.task_epoch=r.task_epoch)) AND b.status IN ('pending','running'))`
const ingressStopped = `EXISTS(SELECT FROM task_cards b WHERE b.user_id=r.user_id AND b.grant_ref=g.id AND b.status='canceled')`

func (a *app) settleIngress(ctx context.Context) {
	var roots []struct{ User, ID string }
	must(json.Unmarshal(many(ctx, a.db, `WITH bound AS MATERIALIZED (SELECT user_id,id FROM bound_ingress WHERE finalized_at IS NULL)
 SELECT r.user_id AS "User",r.id AS "ID" FROM admissions r
 JOIN admissions g ON g.user_id=r.user_id AND (g.parent_admission_id=r.id OR (r.status<>'approved' AND g.id=r.id))
 WHERE r.policy_version=2 AND r.parent_admission_id IS NULL AND r.finalized_at IS NULL AND (
  NOT EXISTS(SELECT FROM bound x WHERE x.user_id=r.user_id AND x.id=r.id)
  OR r.status IN ('declined','revoked','expired')
  OR g.expires_at<=now() OR g.revoked_at IS NOT NULL
  OR g.outcome='stopped' OR `+ingressStopped+`
  OR (g.outcome IS NOT NULL AND NOT `+ingressBlocked+`))
 ORDER BY r.created_at,r.id LIMIT 128`), &roots))
	for _, r := range roots {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, r.User)
			var channel, source, session, task, code, grant, outcome string
			var valid, failed, blocked, stopped bool
			err := t.QueryRowContext(ctx, `SELECT r.channel,r.source_id,r.session_id,r.task_id,i.code,
     g.id,coalesce(g.outcome,''),
     EXISTS(SELECT FROM bound_ingress x WHERE x.user_id=r.user_id AND x.id=r.id)
       AND (r.status='pending' OR EXISTS(SELECT FROM live_ingress x WHERE x.user_id=r.user_id AND x.grant_id=g.id)),
     EXISTS(SELECT FROM task_cards b WHERE b.user_id=r.user_id AND b.grant_ref=g.id AND b.status='failed'),
     `+ingressBlocked+`,`+ingressStopped+`
    FROM admissions r JOIN items i ON i.user_id=r.user_id AND i.id=r.task_id
    JOIN admissions g ON g.user_id=r.user_id AND (g.parent_admission_id=r.id OR (r.status<>'approved' AND g.id=r.id))
    WHERE r.user_id=$1 AND r.id=$2 AND r.finalized_at IS NULL FOR UPDATE OF r,g`, r.User, r.ID).Scan(&channel, &source, &session, &task, &code, &grant, &outcome, &valid, &failed, &blocked, &stopped)
			mustUnlessNoRows(err)
			if err == sql.ErrNoRows {
				return
			}
			stop := !valid || stopped || outcome == "stopped"
			if !stop && (blocked || outcome == "") {
				return
			}
			failed = failed || outcome == "failed"
			status := "succeeded"
			if failed {
				status = "failed"
			}
			reply := ingressConclusion(userLanguage(ctx, t, r.User), code, failed)
			if stop {
				status, reply = "revoked", ""
				a.expireGrantDecisions(ctx, t, r.User, task, grant)
				exec(ctx, t, "UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND grant_ref=$2 AND to_kind='pai' AND status IN ('pending','running')", r.User, grant)
				refreshEndedCards(ctx, t, r.User, "grant_ref=$2 AND status='canceled'", grant)
				exec(ctx, t, `UPDATE session_messages SET status='failed',error='Request expired' WHERE session_id=$1 AND status='queued' AND queue_input#>>'{source,grant}'=$2`, session, grant)
			}
			exec(ctx, t, `UPDATE items i SET status=CASE WHEN $3 THEN 'canceled' ELSE 'done' END FROM admissions g
 WHERE g.user_id=$1 AND g.id=$2 AND g.status<>'revoked' AND (i.user_id,i.id,i.epoch)=(g.user_id,g.task_id,g.task_epoch)
 AND i.status IN ('doing','needs-you')`, r.User, grant, stop || failed)
			exec(ctx, t, `UPDATE admissions SET finalized_at=now(),status=CASE WHEN $3 AND status IN ('active','pending') THEN 'revoked' ELSE status END,
    revoked_at=CASE WHEN $3 THEN now() END WHERE user_id=$1 AND (id=$2 OR parent_admission_id=$2)`, r.User, r.ID, stop)
			if channel == "im" {
				exec(ctx, t, "UPDATE connector_inbox SET state=CASE WHEN $3 THEN 'revoked' ELSE 'reply' END,reply_text=$4 WHERE user_id=$1 AND seq=$2 AND state='waiting'", r.User, source, stop, reply)
			} else {
				exec(ctx, t, `UPDATE bot_webhook_deliveries d SET status=$3,completed_at=now(),final_reply=$4,
      callback_status=CASE WHEN $4<>'' AND EXISTS(SELECT FROM `+webhookSource+` WHERE (w.user_id,w.bot_id,w.id)=(d.user_id,d.bot_id,d.webhook_id) AND w.callback_url<>'') THEN 'pending' ELSE '' END
      WHERE d.user_id=$1 AND d.id=$2 AND d.status='waiting'`, r.User, source, status, reply)
				exec(ctx, t, "UPDATE connectors SET last_status=$3 WHERE user_id=$1 AND last_delivery_id=$2", r.User, source, status)
			}
		})
	}
}
