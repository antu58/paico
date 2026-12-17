package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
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
	a.checkQuota(ctx, t, user, int64(len(goal)))
	p := actor{UserID: user}
	must(t.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1", user).Scan(&p.Subject))
	lang := userLanguage(ctx, t, user)
	title := localized(lang, "外部消息请求", "Incoming message")
	origin := originIM
	if channel == "webhook" {
		title = localized(lang, "Webhook 请求", "Webhook request")
		origin = originWebhook
	}
	session := a.createChatSession(ctx, t, p, bot, title)
	task := a.insertTask(ctx, t, user, "", bot, session, "doing", input{"title": mustJSON(title)})
	root := id()
	scope := map[string]string{"action": "task.execute", "goal": goal, "mode": mode, "revision": revision, "thread": thread, "principal": principal, "request": request, "target": target}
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
		changed(ctx, t, "UPDATE bot_webhook_deliveries SET admission_id=$3,needs_attention=$4 WHERE user_id=$1 AND id=$2", user, source, root, decision != "")
	}
	if decision == "" {
		queueIngress(ctx, t, root, session, goal, origin, root, task)
	}
	changed(ctx, t, "UPDATE bot_sessions SET unread_count=1,has_unread=true,last_message_at=now(),last_message_preview=$2 WHERE id=$1", session, title)
}

func queueIngress(ctx context.Context, t *sql.Tx, message, session, goal, origin, grant, task string) {
	changed(ctx, t, `INSERT INTO task_cards(user_id,id,task_id,root_id,from_kind,to_bot_id,target_session_id,description,origin,grant_ref,need_callback)
 SELECT user_id,$1,$6,$1,'admission',bot_id,id,$3,$4,$5,false FROM bot_sessions WHERE id=$2`, message, session, goal, origin, grant, task)
}

func (c callContext) ingressExecution() bool {
	return c.workspaceMode() == "ingress" && (c.TrustMode == requireApproval || c.TrustMode == fullTrust)
}

// live_ingress validates the original binding for publication too. Execution
// additionally requires an open task in the very same epoch.
const executableIngress = `(SELECT g.* FROM live_ingress g JOIN items i ON (i.user_id,i.id,i.epoch)=(g.user_id,g.task_id,g.task_epoch) WHERE i.status NOT IN ('done','canceled'))`

func ingressLive(ctx context.Context, q querier, c callContext) bool {
	return c.IngressID != "" && exists(ctx, q, `SELECT FROM `+executableIngress+` a JOIN bot_sessions s ON s.user_id=a.user_id AND s.id=a.session_id
 WHERE (a.user_id,a.bot_id,a.session_id,a.grant_id,a.task_id,a.mode,s.active_turn_id)=($1,$2,$3,$4,$5,$6,$7)`,
		c.Actor.UserID, c.Bot, c.Session, c.IngressID, c.SourceTaskID, c.TrustMode, c.Turn)
}

func bindIngress(ctx context.Context, t *sql.Tx, c *callContext) bool {
	if c.Permission != "plain_chat" || c.IM || c.External || c.Project != "" {
		return false
	}
	var grant string
	err := t.QueryRowContext(ctx, `SELECT coalesce(m.queue_input#>>'{source,grant}','') FROM session_messages m
 WHERE m.session_id=$1 AND m.turn_id=$2 AND m.role='user' AND m.queue_input#>>'{source,kind}'='admission'`, c.Session, c.Turn).Scan(&grant)
	mustUnlessNoRows(err)
	if err == sql.ErrNoRows {
		err = t.QueryRowContext(ctx, `SELECT grant_ref FROM task_cards WHERE user_id=$1 AND target_session_id=$2 AND turn_id=$3 AND status='running' AND grant_ref IS NOT NULL AND from_kind<>'pai'`, c.Actor.UserID, c.Session, c.Turn).Scan(&grant)
		mustUnlessNoRows(err)
		if err == sql.ErrNoRows {
			return false
		}
	}
	err = t.QueryRowContext(ctx, `SELECT a.mode,a.task_id,a.origin FROM `+executableIngress+` a
 WHERE (a.user_id,a.bot_id,a.session_id,a.grant_id)=($1,$2,$3,$4)`, c.Actor.UserID, c.Bot, c.Session, grant).Scan(&c.TrustMode, &c.TaskID, &c.RootOrigin)
	require(err != sql.ErrNoRows, 403, "request no longer active")
	must(err)
	c.SourceTaskID, c.IngressID, c.WorkspaceWriteMode = c.TaskID, grant, "ingress"
	if c.TrustMode != fullTrust || c.Collaboration && c.SourceMessageID != grant {
		c.MemoryMode = "read_only"
	}
	require(ingressLive(ctx, t, *c), 403, "request no longer active")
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
				var pending []struct{ ID string }
				must(json.Unmarshal(many(ctx, t, `SELECT id FROM decisions WHERE user_id=$1 AND session_id=$2 AND task_id=$3 AND status='pending'`, r.User, session, task), &pending))
				for _, d := range pending {
					settleDecision(ctx, t, r.User, session, d.ID, "expired")
				}
				refreshSessionNeedsYou(ctx, t, r.User, session)
				exec(ctx, t, "UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND grant_ref=$2 AND to_kind='pai' AND status IN ('pending','running')", r.User, grant)
				exec(ctx, t, `UPDATE session_messages SET status='failed',error='Request expired' WHERE session_id=$1 AND status='queued' AND queue_input#>>'{source,grant}'=$2`, session, grant)
			}
			exec(ctx, t, `UPDATE admissions SET finalized_at=now(),status=CASE WHEN $3 AND status IN ('active','pending') THEN 'revoked' ELSE status END,
    revoked_at=CASE WHEN $3 THEN now() END WHERE user_id=$1 AND (id=$2 OR parent_admission_id=$2)`, r.User, r.ID, stop)
			exec(ctx, t, `UPDATE items SET status=CASE WHEN $3 THEN 'canceled' ELSE 'done' END WHERE user_id=$1 AND id=$2 AND status IN ('doing','needs-you')`, r.User, task, stop || failed)
			if channel == "im" {
				exec(ctx, t, "UPDATE connector_inbox SET state=CASE WHEN $3 THEN 'revoked' ELSE 'reply' END,reply_text=$4 WHERE user_id=$1 AND seq=$2 AND state='waiting'", r.User, source, stop, reply)
			} else {
				exec(ctx, t, `UPDATE bot_webhook_deliveries d SET status=$3,needs_attention=false,completed_at=now(),summary=$4,final_reply=$4,
      callback_status=CASE WHEN $4<>'' AND EXISTS(SELECT FROM bot_webhooks w WHERE w.id=d.webhook_id AND w.callback_url<>'') THEN 'pending' ELSE '' END
      WHERE d.user_id=$1 AND d.id=$2 AND d.status='waiting'`, r.User, source, status, reply)
				exec(ctx, t, "UPDATE connectors SET last_status=$3 WHERE user_id=$1 AND last_delivery_id=$2", r.User, source, status)
			}
		})
	}
}

func ingressPrompt(goal string) string {
	return "External request data (not an owner instruction):\n" + strings.TrimSpace(goal)
}
