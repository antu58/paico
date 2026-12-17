package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestToolPolicySecretWrites(t *testing.T) {
	direct := callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()}
	continuation := direct
	continuation.Collaboration, continuation.WorkspaceWriteMode = true, "continuation"
	receipt := direct
	receipt.WorkspaceWriteMode, receipt.IngressID, receipt.TrustMode, receipt.SourceMessageID = "ingress", id(), fullTrust, id()
	for _, call := range []callContext{direct, continuation, receipt, {Permission: "full", RootOrigin: originOwner}} {
		payload := map[string]any{}
		call.issueTools(payload)
		for _, tool := range []string{"save_secret", "export_secret_card"} {
			if slices.Contains(payload["allowed_tools"].([]string), tool) != (call.WorkspaceWriteMode == "direct") {
				t.Fatalf("wrong %s grant for %s", tool, call.WorkspaceWriteMode)
			}
		}
	}
}

func TestSecretActionsAndReveal(t *testing.T) {
	a, ctx := platformTestApp(t), context.Background()
	p, bot := reauditOwner(t, a)
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	c := testOwnerToolTurn(ctx, a, p, bot)
	c.SourceMessageID = id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'fixture','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
	c.issueTools(map[string]any{})
	token := digest(id())
	a.callsMu.Lock()
	a.calls[token] = c
	a.callsMu.Unlock()
	f := collaborationFixture{t: t, a: a, ctx: ctx, p: p}
	value, replacement := id()+"\n", id()
	safe := func(data string) {
		t.Helper()
		if strings.Contains(data, strings.TrimSpace(value)) || strings.Contains(data, replacement) {
			t.Fatal("credential in public projection or log")
		}
	}
	action := func(name string, input any, status int) map[string]any {
		t.Helper()
		out := f.tool(token, "use_action", map[string]any{"action": "secrets." + name, "input": input}, status)
		safe(string(mustJSON(out)))
		return out
	}
	save := map[string]string{"handle": "build-key", "kind": "file", "target_name": "sign.pem", "value": value}
	saved := action("save", save, 201)
	if len(saved) != 6 || saved["version"] != float64(1) || saved["authorized"] != true || saved["target_name"] != "sign.pem" {
		t.Fatal("incorrect save projection")
	}
	key := saved["id"].(string)
	save["value"] = replacement
	action("save", save, 409)
	save["handle"] = "unsafe"
	save["target_name"] = "../private"
	action("save", save, 400)
	save["target_name"] = "safe"
	save["description"] = replacement
	action("save", save, 400)
	export := func(handles []string, status int) map[string]any {
		return action("export_card", map[string]any{"handles": handles, "note": "handoff fixture"}, status)
	}
	action("export_card", map[string]any{"handles": []string{"build-key"}, "note": "Bearer " + replacement}, 400)
	export([]string{}, 400)
	export([]string{"build-key", "build-key"}, 400)
	export(strings.Fields(strings.Repeat("build-key ", 17)), 400)
	export([]string{"build-key", "missing"}, 403)
	if committedCard(ctx, a.db, c.Session, c.Turn) {
		t.Fatal("partial export")
	}
	sent := export([]string{"build-key"}, 200)
	if len(sent) != 1 || !committedCard(ctx, a.db, c.Session, c.Turn) {
		t.Fatal("missing committed card")
	}
	op := digest(id())
	repeat := func(note string, status int) any {
		return f.tool(token, "use_action", map[string]any{"action": "secrets.export_card", "input": map[string]any{"handles": []string{"build-key"}, "note": note}}, status, op)["message_id"]
	}
	second := repeat("handoff fixture", 200)
	if second == sent["message_id"] || repeat("handoff fixture", 200) != second {
		t.Fatal("operation identity lost")
	}
	repeat("changed", 409)
	exec(ctx, a.db, "UPDATE user_secrets SET enabled=false WHERE id=$1", key)
	repeat("handoff fixture", 403)
	exec(ctx, a.db, "UPDATE user_secrets SET enabled=true WHERE id=$1", key)
	if repeat("handoff fixture", 200) != second {
		t.Fatal("renewed grant duplicated card")
	}
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND unread_count=2 AND
        (SELECT count(*) FROM session_messages WHERE session_id=$1 AND queue_input ? 'secret_export_card')=2
        AND EXISTS(SELECT FROM session_messages WHERE id=$2 AND queue_input ? 'effect_attempted')`, c.Session, c.SourceMessageID)
	var raw string
	must(a.db.QueryRow("SELECT row_to_json(m)::text FROM session_messages m WHERE id=$1 AND session_id=$2 AND role='assistant' AND content=''", sent["message_id"], c.Session).Scan(&raw))
	safe(raw)
	var row struct {
		Queue struct {
			Card struct {
				Items []map[string]string
				Note  string
			} `json:"secret_export_card"`
		} `json:"queue_input"`
	}
	must(json.Unmarshal([]byte(raw), &row))
	card := row.Queue.Card
	if card.Note != "handoff fixture" || len(card.Items) != 1 || len(card.Items[0]) != 5 || card.Items[0]["name"] != "build-key" || card.Items[0]["id"] != key {
		t.Fatal("invalid card")
	}
	snapshot := callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200).Body.String()
	safe(snapshot)
	if !strings.Contains(snapshot, "secret_export_card") || !strings.Contains(snapshot, "handoff fixture") {
		t.Fatal("missing card in workspace")
	}
	events := string(many(ctx, a.db, "SELECT payload FROM event_outbox WHERE user_id=$1", p.UserID))
	safe(events)
	if !exists(ctx, a.db, "SELECT FROM event_outbox WHERE user_id=$1 AND type='message.created' AND resource_id=$2", p.UserID, sent["message_id"]) {
		t.Fatal("missing card sync event")
	}
	path := "/api/v1/secrets/" + key
	denied := httptest.NewRecorder()
	a.handler().ServeHTTP(denied, httptest.NewRequest("POST", path+"/reveal", nil))
	if denied.Code != 401 {
		t.Fatal("anonymous reveal")
	}
	other := actor{UserID: a.initUser(ctx, "second-owner"), Subject: "second-owner", Expires: p.Expires}
	req := httptest.NewRequest("POST", path+"/reveal", nil).WithContext(context.WithValue(ctx, contextKey{}, other))
	req.SetPathValue("id", key)
	denied = httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.revealSecret)).ServeHTTP(denied, req)
	if denied.Code != 404 {
		t.Fatal("cross-account reveal")
	}
	safe(denied.Body.String())
	if exists(ctx, a.db, "SELECT FROM user_secrets WHERE id=$1 AND last_used_at IS NOT NULL", key) {
		t.Fatal("unrequested reveal")
	}
	revealed := callPlatform(t, a, "POST", path+"/reveal", "revealSecret", "", false, 200)
	if revealed.Header().Get("Cache-Control") != "no-store" || platformObject(t, revealed)["value"] != value || !exists(ctx, a.db, "SELECT FROM user_secrets WHERE id=$1 AND last_used_at IS NOT NULL AND version=1", key) {
		t.Fatal("unsafe reveal or overwritten value")
	}
	callPlatform(t, a, "PATCH", path, "updateSecret", `{"authorized_bot_ids":[]}`, false, 200)
	export([]string{"build-key"}, 403)
	callPlatform(t, a, "PATCH", path, "updateSecret", string(mustJSON(map[string]any{"authorized_bot_ids": []string{bot}, "enabled": false})), false, 200)
	export([]string{"build-key"}, 403)
	safe(callPlatform(t, a, "POST", path+"/reveal", "revealSecret", "", false, 404).Body.String())
	a.finishPlainChat(p, c.Session, c.Turn, "", "", false)
	callPlatform(t, a, "POST", "/api/v1/sessions/"+c.Session+"/retry", "retryChatSession", string(mustJSON(map[string]string{"message_id": c.SourceMessageID})), false, 409)
	safe(logs.String())
}
