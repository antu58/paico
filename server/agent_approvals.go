package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// Only the runtime holds the server callback capability. Neither the CLI nor
// MCP receives it. Keep the callback open: losing it revokes the live request.
func (a *app) requestApproval(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	require(ok && len(token) == 64, 401, "invalid callback capability")
	a.callsMu.Lock()
	call, ok := a.calls[token]
	a.callsMu.Unlock()
	require(ok && call.Until.After(time.Now()), 401, "invalid callback capability")
	require(taskWriteAllowed(call), 403, "owner turn required")
	ctx := r.Context()
	i := readInputLimit(w, r, 2048)
	scheduleFields(i, "operation", "target", "timeout_seconds", "action")
	op := i.str("operation")
	label := map[string]string{"command": "执行命令", "file": "修改文件", "permissions": "扩大访问权限", "tool": "调用外部工具"}[op]
	require(label != "", 400, "invalid operation")
	target := i.str("target")
	targetLabel := map[string]string{"workspace": "当前工作区", "network": "网络资源", "external": "外部服务", "skiff": "派派协作工具"}[target]
	require(targetLabel != "", 400, "invalid target")
	if target == "skiff" {
		action := i.raw("action")
		spec, known := actionCatalog[action]
		require(op == "tool" && known, 400, "specific action required")
		a.authorizeTool(ctx, call, spec.Backend)
		targetLabel += " · " + spec.Label
	} else {
		require(i["action"] == nil, 400, "invalid action target")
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
	a.approvals.Store(activity, answer)
	defer a.approvals.Delete(activity)
	engine := firstConfigured(externalAgentNames[call.ChatEngine], "智能体")
	summary := engine + " 请求" + label + " · " + targetLabel
	card := map[string]any{"kind": "agent-approval", "title": "权限申请", "description": summary, "engine_name": engine, "approval_id": approval, "operation": op, "target": target, "expires_at": deadline.UTC(), "options": []string{"allow", "deny"}}
	if target == "skiff" {
		action := i.raw("action")
		card["action_key"] = action
		card["action_label"] = actionCatalog[action].Label
		card["action_label_en"] = actionCatalog[action].LabelEN
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		taskWriteCapability(ctx, t, call)
		require(deadline.After(time.Now()), 409, "approval expired")
		task := a.decisionTask(ctx, t, call, "权限申请", card)
		insertDecision(ctx, t, call.Actor.UserID, call.Session, call.Turn, task, activity, summary, card, nil, nil)
		changed(ctx, t, `UPDATE bot_sessions SET has_unread=true,unread_count=unread_count+1,last_message_at=clock_timestamp(),last_message_preview=$3 WHERE id=$1 AND active_turn_id=$2`, call.Session, call.Turn, summary)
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
			if exists(cleanup, t, "SELECT FROM session_messages WHERE id=$1 AND card_status IS NULL FOR UPDATE", activity) {
				settleDecision(cleanup, t, call.Actor.UserID, call.Session, activity, "expired")
			}
		})
		status = "expired"
		err := a.db.QueryRowContext(cleanup, `SELECT card_status FROM session_messages WHERE id=$1`, activity).Scan(&status)
		if err != sql.ErrNoRows {
			must(err)
		}
	}
	log.Printf("event=approval_result activity_id=%s status=%s elapsed_ms=%d", activity, status, time.Since(start).Milliseconds())
	jsonOut(w, 200, map[string]string{"status": status, "activity_id": activity, "approval_id": approval})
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
	require(ok, 409, "approval no longer active")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		res, err := t.ExecContext(ctx, `UPDATE session_messages m SET card_status=$6 FROM bot_sessions s
   WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL AND m.session_id=s.id AND m.turn_id=s.active_turn_id
   AND m.id=$3 AND m.question_card->>'task_id'=$4 AND m.question_card->>'approval_id'=$5
   AND m.question_card->>'kind'='agent-approval' AND m.card_status IS NULL
   AND (m.question_card->>'expires_at')::timestamptz>clock_timestamp()`, p.UserID, session, activity, task, approval, status)
		must(err)
		n, err := res.RowsAffected()
		must(err)
		require(n == 1, 409, "approval no longer active")
		decisionChanged(ctx, t, p.UserID, session, activity)
	})
	waiter.(chan string) <- status
	jsonOut(w, 200, map[string]string{"status": status, "task_id": task, "activity_id": activity, "approval_id": approval})
}

// On restart there are no live callbacks. A stop only revokes that turn.
func expireApprovals(ctx context.Context, t *sql.Tx, session, turn string) {
	rows, err := t.QueryContext(ctx, `SELECT s.user_id,m.session_id,m.id FROM session_messages m JOIN bot_sessions s ON m.session_id=s.id
	WHERE ($1='' OR (m.session_id=$1 AND m.turn_id=$2)) AND m.question_card->>'kind'='agent-approval' AND m.card_status IS NULL FOR UPDATE OF m`, session, turn)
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
		settleDecision(ctx, t, row[0], row[1], row[2], "expired")
	}
}
