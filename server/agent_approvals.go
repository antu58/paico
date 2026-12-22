package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type approvalWaiter struct {
	call   callContext
	answer chan string
}

// Only the runtime holds the server callback capability. Neither the CLI nor
// MCP receives it. Keep the callback open: losing it revokes the live request.
func (a *app) requestApproval(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	require(ok && len(token) == 64, 401, "invalid callback capability")
	a.callsMu.Lock()
	call, ok := a.calls[token]
	a.callsMu.Unlock()
	require(ok && call.Until.After(time.Now()), 401, "invalid callback capability")
	a.approveTool(w, r.Context(), call, token, readInputLimit(w, r, 2048))
}
func (a *app) approveTool(w http.ResponseWriter, ctx context.Context, call callContext, token string, i input) {
	require(call.pass().execute, 403, "owner turn required")
	scheduleFields(i, "operation", "target", "timeout_seconds", "action", "args_digest", "item_digest", "connector_id", "session_id", "name", "summary", "host_node_id")
	require(i["host_node_id"] == nil || call.host != nil, 400, "unexpected host")
	lang := userLanguage(ctx, a.db, call.Actor.UserID)
	op := i.str("operation")
	label := map[string]string{"command": localized(lang, "执行命令", "run a command"), "file": localized(lang, "修改文件", "modify files"), "permissions": localized(lang, "扩大访问权限", "expand access"), "tool": localized(lang, "调用外部工具", "use an external tool")}[op]
	require(label != "", 400, "invalid operation")
	target := i.str("target")
	targetLabel := map[string]string{"workspace": localized(lang, "当前工作区", "current workspace"), "network": localized(lang, "网络资源", "network"), "external": localized(lang, "外部服务", "external service"), "skiff": localized(lang, "派派协作工具", "PaiCo tools")}[target]
	require(targetLabel != "", 400, "invalid target")
	var suffix, destination, actionLabel string
	action := i.raw("action")
	spec, known := actionCatalog[action]
	if action != "connectors.send" {
		require(i["connector_id"] == nil && i["session_id"] == nil, 400, "unexpected destination")
	}
	pai := action == "pais.create"
	if !pai {
		require(i["name"] == nil && i["summary"] == nil, 400, "unexpected Pai preview")
	}
	if target == "skiff" {
		if strings.HasPrefix(action, "mcp.") {
			spec.Backend, known = "call_mcp_tool", true
		}
		require(op == "tool" && known, 400, "specific action required")
		require(approvalHash.MatchString(i.raw("args_digest")) && approvalHash.MatchString(i.raw("item_digest")), 400, "approval binding required")
		a.authorizeTool(ctx, call, spec.Backend)
		if spec.Backend == "call_mcp_tool" {
			server, tool := a.mcpAction(ctx, call.Actor.UserID, action)
			spec.Label = "MCP · " + server.name + " · " + tool
			spec.LabelEN = spec.Label
			destination = server.destination()
		}
		if pai {
			spec.Properties["name"].validate("name", i["name"])
			spec.Properties["summary"].validate("summary", i["summary"])
			require(i.str("name") != "" && i.str("summary") != "", 400, "missing Pai preview")
			suffix = " · " + i.str("name") + " — " + i.str("summary")
			if call.host != nil {
				node := i.raw("host_node_id")
				require(validNode.MatchString(node), 400, "invalid host")
				if _, code := a.prepareTarget(ctx, a.db, call.Actor, node); code != "" {
					panic(hostError{code, node, false})
				}
				suffix += " → " + node
			}
			destination = paiPreviewDigest(i)
		}
		if action == "connectors.send" {
			name, fingerprint := connectorDestination(ctx, a.db, call, i)
			suffix, destination = " → "+name, fingerprint
		}
		actionLabel = localized(lang, spec.Label, spec.LabelEN)
		targetLabel += " · " + actionLabel + suffix
	} else {
		require(i["action"] == nil && i["item_digest"] == nil && i["args_digest"] == nil, 400, "invalid action target")
	}
	seconds := 150
	if _, found := i["timeout_seconds"]; found {
		require(json.Unmarshal(i["timeout_seconds"], &seconds) == nil && seconds >= 1 && seconds <= 180, 400, "invalid timeout")
	}
	start := time.Now()
	deadline := start.Add(time.Duration(seconds) * time.Second)
	if call.Until.Before(deadline) {
		deadline = call.Until
	}
	approval, activity := id(), id()
	answer := make(chan string, 1)
	a.approvals.Store(activity, approvalWaiter{call, answer})
	defer a.approvals.Delete(activity)
	engine := firstConfigured(externalAgentNames[call.ChatEngine], localized(lang, "智能体", "Agent"))
	summary := engine + localized(lang, " 请求", " requests permission to ") + label + " · " + targetLabel
	title := localized(lang, "权限申请", "Permission request")
	card := map[string]any{"kind": "agent-approval", "title": title, "description": summary, "engine_name": engine, "approval_id": approval, "operation": op, "target": target, "expires_at": deadline.UTC(), "options": []string{"allow", "deny"}}
	if target == "skiff" {
		card["action_key"] = action
		card["action_label"] = actionLabel + suffix
		card["action_label_en"] = spec.LabelEN + suffix
		if pai {
			title, summary = actionLabel+" · "+i.str("name"), actionLabel+suffix
			card["title"], card["description"] = title, i.str("summary")
			if call.host != nil {
				card["description"] = i.str("summary") + " → " + i.raw("host_node_id")
			}
		}
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		if pai {
			authorizeCreatePai(ctx, t, call)
			a.checkPaiText(ctx, t, call.Actor.UserID, token, i.str("name"), i.str("summary"))
		} else {
			requireWorkspaceTurn(ctx, t, call)
		}
		require(deadline.After(time.Now()), 409, approvalExpiredCode+": approval expired")
		if target == "skiff" {
			require(!exists(ctx, t, `SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND queue_input->>'approval_item'=$3`, call.Session, call.Turn, i.raw("item_digest")), 409, "duplicate approval item")
		}
		task := a.decisionTask(ctx, t, call, title, card)
		insertDecision(ctx, t, call.Actor.UserID, call.Session, call.Turn, task, activity, summary, card, nil, nil)
		if target == "skiff" {
			changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('approval_item',$2::text,'approval_digest',$3::text,'approval_destination',$4::text) WHERE id=$1`, activity, i.raw("item_digest"), i.raw("args_digest"), destination)
		}
		changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=clock_timestamp(),last_message_preview=$3 WHERE id=$1 AND active_turn_id=$2`, call.Session, call.Turn, summary)
	})
	log.Printf("event=approval_requested activity_id=%s operation=%s", activity, op)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	var status string
	select {
	case status = <-answer:
	case <-ctx.Done():
	case <-timer.C:
	}
	if status == "" {
		// A commit just before the deadline wins even if delivery was delayed.
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tx(cleanup, a.db, func(t *sql.Tx) {
			userLock(cleanup, t, call.Actor.UserID)
			if exists(cleanup, t, "SELECT FROM decisions WHERE user_id=$1 AND session_id=$2 AND id=$3 AND kind='agent-approval' AND status='pending' FOR UPDATE", call.Actor.UserID, call.Session, activity) {
				settleDecision(cleanup, t, call.Actor.UserID, call.Session, activity, "expired", nil)
			}
		})
		status = "expired"
		err := a.db.QueryRowContext(cleanup, `SELECT `+publicCardStatus+` FROM decisions d WHERE user_id=$1 AND session_id=$2 AND id=$3`, call.Actor.UserID, call.Session, activity).Scan(&status)
		if err != sql.ErrNoRows {
			must(err)
		}
	}
	log.Printf("event=approval_result activity_id=%s status=%s elapsed_ms=%d", activity, status, time.Since(start).Milliseconds())
	jsonOut(w, 200, map[string]string{"status": status, "activity_id": activity, "approval_id": approval})
}

var approvalHash = regexp.MustCompile("^[0-9a-f]{64}$")

// Runtime owns engine selection and full_auto. Once an interactive tool
// review exists on this turn, a naked callback cannot bypass the binding.
// Burn before execution: a lost response must not authorize another write.
func consumeApproval(ctx context.Context, q querier, c callContext, i input, r *http.Request) string {
	approval, item := r.Header.Get("X-Skiff-Approval"), r.Header.Get("X-Skiff-Item")
	if approval == "" && item == "" {
		require(i.raw("action") != "connectors.send" && i.raw("action") != "pais.create", 403, "approval required")
		if !actionCatalog[i.raw("action")].Internal && (c.ChatEngine == "codex" || !readOnlyCollaborationTool(actionCatalog[i.raw("action")].Backend)) {
			require(!exists(ctx, q, `SELECT FROM session_messages m JOIN decisions d USING(session_id,id,turn_id) WHERE session_id=$1 AND turn_id=$2 AND d.user_id=$3 AND queue_input ? 'approval_item' AND d.payload_json#>>'{card,action_key}' NOT IN ('connectors.send','pais.create')`, c.Session, c.Turn, c.Actor.UserID), 403, "approval required")
		}
		return ""
	}
	var args any
	must(json.Unmarshal(i["input"], &args))
	hash := digest(string(mustJSON(map[string]any{"action": i.raw("action"), "input": args})))
	var destination string
	err := q.QueryRowContext(ctx, `UPDATE session_messages m SET queue_input=m.queue_input||'{"approval_spent":true}'::jsonb
	FROM bot_sessions s JOIN decisions d ON (d.user_id,d.session_id,d.turn_id)=(s.user_id,s.id,s.active_turn_id)
    WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.deleting_at IS NULL
    AND (m.session_id,m.id,m.turn_id)=(d.session_id,d.id,d.turn_id) AND d.status='accepted' AND d.kind='agent-approval' AND d.payload_json#>>'{card,kind}'='agent-approval'
    AND d.target_id=$5 AND d.payload_json#>>'{card,approval_id}'=$5 AND d.payload_json#>>'{card,action_key}'=$6
    AND d.expires_at>clock_timestamp()
	AND m.queue_input->>'approval_item'=$7 AND m.queue_input->>'approval_digest'=$8 AND NOT m.queue_input ? 'approval_spent' RETURNING m.queue_input->>'approval_destination'`,
		c.Actor.UserID, c.Bot, c.Session, c.Turn, approval, i.raw("action"), item, hash).Scan(&destination)
	require(err != sql.ErrNoRows, 403, "approval mismatch or already consumed")
	must(err)
	return destination
}

func (a *app) answerApproval(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	i := readInput(w, r)
	scheduleFields(i, "task_id", "activity_id", "decision")
	session, approval := safeID(r.PathValue("id")), safeID(r.PathValue("approval"))
	task, activity := safeID(i.str("task_id")), safeID(i.str("activity_id"))
	status := map[string]string{"allow": "allowed", "deny": "denied"}[i.str("decision")]
	require(status != "", 400, "invalid decision")
	waiter, ok := a.approvals.Load(activity)
	if !ok {
		if exists(ctx, a.db, "SELECT FROM decisions WHERE user_id=$1 AND id=$2 AND session_id=$3 AND kind='agent-approval'", p.UserID, activity, session) {
			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if exists(ctx, t, "SELECT FROM decisions WHERE user_id=$1 AND id=$2 AND status='pending'", p.UserID, activity) {
					settleDecision(ctx, t, p.UserID, session, activity, "expired", nil)
				}
			})
			fail(409, "approval expired")
		}
		var preflight *foregroundJob
		if status == "allowed" {
			bot := a.chatSessionBot(ctx, a.db, p, session)
			preflight = &foregroundJob{p: p, bot: bot, session: session, messageID: approval, turn: id()}
			if e := a.offerHost(ctx, preflight, "internal"); e.code != "" {
				panic(e)
			}
		}
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.chatSessionBot(ctx, t, p, session)
			if preflight != nil {
				if e := a.recheckHost(ctx, t, preflight); e.code != "" {
					panic(e)
				}
			}
			decideAdmission(ctx, t, p, session, task, activity, approval, status, preflight)
		})
		a.foregroundDispatcher().signal()
		jsonOut(w, 200, map[string]string{"status": status, "task_id": task, "activity_id": activity, "approval_id": approval})
		return
	}
	live := waiter.(approvalWaiter)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var valid bool
		err := t.QueryRowContext(ctx, `SELECT d.expires_at>clock_timestamp() AND EXISTS(
          SELECT FROM items i WHERE (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch) AND i.status IN `+taskActive+`)
          FROM decisions d WHERE (d.user_id,d.session_id,d.id,d.task_id,d.turn_id)=($1,$2,$3,$4,$5)
          AND d.payload_json#>>'{card,approval_id}'=$6 AND d.kind='agent-approval' AND d.status='pending' FOR UPDATE`,
			p.UserID, session, activity, task, live.call.Turn, approval).Scan(&valid)
		require(err != sql.ErrNoRows, 409, "approval no longer active")
		must(err)
		if !valid || !live.call.workspaceLive(ctx, t) {
			status = "expired"
		}
		settleDecision(ctx, t, p.UserID, session, activity, status, nil)
	})
	live.answer <- status
	require(status != "expired", 409, approvalExpiredCode+": approval expired")
	jsonOut(w, 200, map[string]string{"status": status, "task_id": task, "activity_id": activity, "approval_id": approval})
}

// On restart there are no live callbacks. A stop only revokes that turn.
func expireApprovals(ctx context.Context, t *sql.Tx, session, turn string) {
	rows, err := t.QueryContext(ctx, `SELECT m.user_id,m.session_id,m.id FROM decisions m
	WHERE m.status='pending' AND (
	    (m.kind='agent-approval' AND ($1='' OR (m.session_id=$1 AND m.turn_id=$2)))
	    OR ($1='' AND m.kind IN ('project-relation','project-bootstrap'))
	) FOR UPDATE OF m`, session, turn)
	must(err)
	var pending [][3]string
	for rows.Next() {
		var row [3]string
		must(rows.Scan(&row[0], &row[1], &row[2]))
		pending = append(pending, row)
	}
	rows.Close()
	must(rows.Err())
	for _, row := range pending {
		settleDecision(ctx, t, row[0], row[1], row[2], "expired", nil)
	}
}
