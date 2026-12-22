package main

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/antu58/paico/server/internal/connector"
)

func finishIngressFixture(t *testing.T, a *app, ctx context.Context, p actor, source, how string) {
	t.Helper()
	var session, task, approval, decision, key string
	must(a.db.QueryRow("SELECT session_id,task_id,id,coalesce(decision_id,''),actor FROM admissions WHERE source_id=$1 AND parent_admission_id IS NULL", source).Scan(&session, &task, &approval, &decision, &key))
	if decision != "" {
		tx(ctx, a.db, func(q *sql.Tx) {
			userLock(ctx, q, p.UserID)
			decideAdmission(ctx, q, p, session, task, decision, approval, "allowed", nil)
		})
	}
	d := a.collaborationDispatcher()
	j := d.claim(ctx)
	if j == nil || j.Session != session {
		t.Fatal("claim")
	}
	c := callContext{Actor: p, Bot: j.Bot, Session: session, Turn: j.Turn, SourceMessageID: j.ID, Permission: "plain_chat", Until: p.Expires}
	tx(ctx, a.db, func(q *sql.Tx) { admitWorkspaceOrigin(ctx, q, &c) })
	reply := "private turn"
	switch how {
	case "done", "rotate":
		a.updateTaskTool(ctx, c, input{"task_id": mustJSON(task), "status": mustJSON("done")})
		if ingressLive(ctx, a.db, c) {
			t.Fatal("closed task still executable")
		}
		reply = ""
		if how == "rotate" {
			exec(ctx, a.db, "UPDATE connectors SET secret_ciphertext=$2 WHERE id=$1", key, id())
		}
	case "cancel":
		tx(ctx, a.db, func(q *sql.Tx) { userLock(ctx, q, p.UserID); a.changeTask(ctx, q, p, task, "", "canceled", nil) })
	}
	if !d.saveOutcome(j, chatModelReply{Text: reply}, nil) {
		t.Fatal("save failed")
	}
	a.settleIngress(ctx)
	a.settleIngress(ctx)
	if !exists(ctx, a.db, "SELECT FROM admissions WHERE id=$1 AND finalized_at IS NOT NULL", approval) {
		t.Fatal("unsettled ingress")
	}
}

func TestIMTerminalPublication(t *testing.T) {
	for _, mode := range []string{requireApproval, fullTrust} {
		for _, how := range []string{"natural", "done", "cancel", "rotate"} {
			t.Run(mode+"/"+how, func(t *testing.T) {
				f := newIMFixture(t)
				e := f.external("feishu", "p2p")
				d := f.a.imDispatcher()
				if mode == fullTrust {
					t.Setenv("CONNECTOR_ENCRYPTION_KEY", digest(id()))
					exec(f.ctx, f.a.db, "UPDATE connectors SET secret_ciphertext=$1 WHERE id=$2", f.a.encrypt("fixture-only"), e.ConnectorID)
					var code string
					d.send = func(_ context.Context, _, _ string, v connector.Delivery) error {
						code = v.Text[len(v.Text)-16:]
						return nil
					}
					f.submit(e, "/bind")
					callPlatform(t, f.a, "PATCH", "/api/v1/bots/"+f.bot+"/connectors/"+e.ConnectorID, "updateBotConnector", string(mustJSON(map[string]string{"trust_mode": fullTrust, "binding_code": code})), false, 200)
				}
				event, _ := f.submit(e, "check")
				var source string
				must(f.a.db.QueryRow("SELECT seq FROM connector_inbox WHERE external_message_id=$1", event.MessageID).Scan(&source))
				finishIngressFixture(t, f.a, f.ctx, f.p, source, how)
				sent := 0
				d.send = func(_ context.Context, _, _ string, v connector.Delivery) error {
					if v.ReplyID != event.ReplyID || strings.Contains(v.Text, "private") || !strings.Contains(v.Text, "T-") || strings.Contains(v.Text, "未能") {
						t.Error("unsafe or incorrect reply")
					}
					sent++
					return nil
				}
				d.workReply(f.ctx)
				d.workReply(f.ctx)
				if sent != map[bool]int{true: 1}[how == "done" || how == "natural"] {
					t.Fatal(sent)
				}
			})
		}
	}
}

func TestIngressBlockedPrefix(t *testing.T) {
	f := newIMFixture(t)
	d := f.a.db
	ctx := f.ctx
	for n := 0; n < 129; n++ {
		e := f.external("feishu", "p2p")
		exec(ctx, d, "UPDATE connectors SET trust_mode='bot_judged' WHERE id=$1", e.ConnectorID)
		f.submit(e, "check")
	}
	exec(ctx, d, "UPDATE admissions SET outcome='succeeded' WHERE status='active'")
	exec(ctx, d, "UPDATE task_cards SET status='done' WHERE id=(SELECT id FROM admissions ORDER BY created_at DESC LIMIT 1)")
	f.a.settleIngress(ctx)
	if !exists(ctx, d, "SELECT FROM connector_inbox WHERE state='reply' HAVING count(*)=1") || !exists(ctx, d, "SELECT FROM admissions WHERE finalized_at IS NULL HAVING count(*)=128") {
		t.Fatal("blocked prefix starved a completed result")
	}
}
