package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
)

func TestSecretEnvelopeAndGrantLifecycle(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	p, bot := reauditOwner(t, a)
	other := a.testOwner(t, "unrelated-owner")
	var otherBot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", other).Scan(&otherBot))
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	original, rotated := id(), id()
	call := func(method, path, op string, body any, status int) string {
		t.Helper()
		out := callPlatform(t, a, method, "/api/v1/"+path, op, string(mustJSON(body)), false, status).Body.String()
		for _, v := range []string{original, rotated} {
			if strings.Contains(out, v) {
				t.Fatal("credential in API output")
			}
		}
		return out
	}
	create := map[string]any{"name": "CI", "handle": "ci", "kind": "env", "env_var_name": "CI_ACCESS", "value": original, "description": "build"}
	res := call("POST", "secrets", "createSecret", create, 201)
	var meta struct {
		ID        string
		Version   int
		UpdatedAt string `json:"updated_at"`
	}
	must(json.Unmarshal([]byte(res), &meta))
	if meta.ID == "" || meta.Version != 1 || strings.Contains(res, "ciphertext") {
		t.Fatal("unsafe secret metadata")
	}
	path := "secrets/" + meta.ID
	call("POST", "secrets", "createSecret", create, 409)
	for _, target := range []string{"X=abc", "HOME", "LD_PRELOAD", "A-B", ""} {
		create["env_var_name"] = target
		call("POST", "secrets", "createSecret", create, 400)
	}
	call("POST", "secrets", "createSecret", map[string]string{"name": "bad", "handle": "ci-f", "kind": "file", "file_name": "../bad", "value": original}, 400)
	read := func(expected string, version int64) []byte {
		t.Helper()
		var wrapped, ct, nonce []byte
		must(a.db.QueryRow("SELECT wrapped_dek,ciphertext,nonce FROM user_secrets WHERE id=$1", meta.ID).Scan(&wrapped, &ct, &nonce))
		if len(nonce) != 12 || len(wrapped) != 60 || bytes.Contains(ct, []byte(expected)) {
			t.Fatal("bad envelope")
		}
		tx(ctx, a.db, func(q *sql.Tx) {
			store := openVault(q)
			if store.Health(ctx) != nil || !store.Capabilities().Rotation {
				t.Fatal("driver health")
			}
			value, v, err := store.Get(ctx, secrets.Ref{UserID: p.UserID, ID: meta.ID})
			if err != nil || v != version || string(value) != expected {
				t.Fatal("decrypt")
			}
			clear(value)
			if _, _, err = store.Get(ctx, secrets.Ref{UserID: other, ID: meta.ID}); err == nil {
				t.Fatal("cross-user read")
			}
		})
		return wrapped
	}
	initial := read(original, 1)
	// Verify ordinary file names, auto-derived path variable, and initial grant.
	file := call("POST", "secrets", "createSecret", map[string]any{"name": "Test file", "handle": "my-ci", "kind": "file", "file_name": "ci.pem", "value": id(), "authorized_bot_ids": []string{bot}}, 201)
	var created struct {
		ID  string
		Env string `json:"env_var_name"`
	}
	must(json.Unmarshal([]byte(file), &created))
	if created.Env != "PAICO_MY_CI_FILE" || !strings.Contains(file, bot) {
		t.Fatal("file target or grant missing")
	}
	call("DELETE", "secrets/"+created.ID, "deleteSecret", nil, 204)
	call("PATCH", path, "updateSecret", map[string]any{"if_updated_at": "not a timestamp"}, 400)
	call("PATCH", path, "updateSecret", map[string]any{"if_updated_at": "2001-01-01T00:00:00Z", "enabled": false}, 409)
	call("PATCH", path, "updateSecret", map[string]any{"value": rotated, "authorized_bot_ids": []string{otherBot}}, 403)
	read(original, 1)
	dispatch := func(status int) {
		t.Helper()
		call("POST", "bots/"+bot+"/workers", "dispatchWorker", map[string]any{"task": "fixture", "node_id": "device", "secret_refs": []string{"ci"}}, status)
	}
	dispatch(403)
	patch := func(fields map[string]any) { t.Helper(); call("PATCH", path, "updateSecret", fields, 200) }
	patch(map[string]any{"if_updated_at": meta.UpdatedAt, "value": rotated, "authorized_bot_ids": []string{bot}})
	call("POST", "bots/"+bot+"/workers", "dispatchWorker", map[string]any{"task": "fixture", "node_id": "device", "secret_refs": []string{"ci", "missing"}}, 403)
	if bytes.Equal(initial, read(rotated, 2)) {
		t.Fatal("DEK reused")
	}
	if !strings.Contains(call("GET", "secrets", "listSecrets", nil, 200), bot) {
		t.Fatal("missing grant")
	}
	tx(ctx, a.db, func(q *sql.Tx) {
		exec(ctx, q, "UPDATE user_secrets SET version=version+1 WHERE id=$1", meta.ID)
		if _, _, err := openVault(q).Get(ctx, secrets.Ref{UserID: p.UserID, ID: meta.ID}); err == nil {
			t.Fatal("AAD tampering not rejected")
		}
		exec(ctx, q, "UPDATE user_secrets SET version=version-1 WHERE id=$1", meta.ID)
	})
	q, err := a.db.BeginTx(ctx, nil)
	must(err)
	defer q.Rollback()
	exec(ctx, q, "UPDATE user_secrets SET ciphertext=set_byte(ciphertext,0,get_byte(ciphertext,0)#1) WHERE id=$1", meta.ID)
	if _, _, err := openVault(q).Get(ctx, secrets.Ref{UserID: p.UserID, ID: meta.ID}); err == nil {
		t.Fatal("ciphertext tampering not rejected")
	}
	must(q.Rollback())
	c := testOwnerToolTurn(ctx, a, p, bot)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input) VALUES($1,$2,'user','fixture',$3,'sending','{"owner_workbench":true}')`, id(), c.Session, c.Turn)
	tool := func(c callContext, body string, code int) string {
		t.Helper()
		token := id() + id()
		c.issueTools(map[string]any{})
		a.callsMu.Lock()
		a.calls[token] = c
		a.callsMu.Unlock()
		r := httptest.NewRequest(http.MethodPost, "/internal/tools/use_action", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Skiff-Tool-Operation", digest(id()))
		w := httptest.NewRecorder()
		a.toolTestHandler().ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), rotated) {
			t.Fatal("unsafe callback output")
		}
		if w.Code != code {
			t.Fatalf("callback status %d, expected %d or unsafe body", w.Code, code)
		}
		return w.Body.String()
	}
	list := func() string { return tool(c, `{"action":"secrets.list","input":{}}`, 200) }
	var projected []map[string]string
	must(json.Unmarshal([]byte(list()), &projected))
	if len(projected) != 1 || len(projected[0]) != 3 || projected[0]["handle"] != "ci" {
		t.Fatal("model projection exceeded grant")
	}
	request := `{"action":"cards.send","input":{"to":"device:device","description":"fixture","secret_refs":["ci"]}}`
	for _, mode := range []string{"external", "im", "hook", "forwarded"} {
		x := c
		switch mode {
		case "external":
			x.External = true
		case "im":
			x.IM = true
		case "hook":
			x.External, x.RootOrigin = true, originWebhook
		case "forwarded":
			x.RootOrigin = originWebhook
		}
		tool(x, request, 403)
	}
	patch(map[string]any{"enabled": false})
	dispatch(403)
	if strings.TrimSpace(list()) != "[]" {
		t.Fatal("disabled handle visible")
	}
	patch(map[string]any{"enabled": true, "authorized_bot_ids": []string{}})
	dispatch(403)
	if exists(ctx, a.db, "SELECT FROM workers WHERE user_id=$1", p.UserID) {
		t.Fatal("rejected dispatch started")
	}
	patch(map[string]any{"authorized_bot_ids": []string{bot}})
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	must(err)
	connect, disconnect := reauditSocket(t, a, p, "claude", priv.PublicKey().Bytes())
	ws := connect("device")
	disconnect(ws, "device")
	patch(map[string]any{"authorized_bot_ids": []string{}})
	ws = connect("device")
	defer disconnect(ws, "device")
	dispatch(403)
	if exists(ctx, a.db, "SELECT FROM workers WHERE user_id=$1 UNION ALL SELECT FROM user_secrets WHERE user_id=$1 AND last_used_at IS NOT NULL", p.UserID) {
		t.Fatal("offline grant survived reconnect")
	}
	patch(map[string]any{"authorized_bot_ids": []string{bot}})
	tool(c, request, 202)
	frame := readSharedDispatch(t, ws)
	if !exists(ctx, a.db, `SELECT FROM task_cards WHERE user_id=$1 AND to_kind='device' AND secret_refs='["ci"]'::jsonb`, p.UserID) {
		t.Fatal("dispatch card did not retain exactly the authorized handle")
	}
	if frame.SecretBox == nil || frame.Job == nil || bytes.Contains(mustJSON(frame), []byte(rotated)) {
		t.Fatal("delivery not encrypted")
	}
	items, err := frame.SecretBox.Open(priv, *frame.Job)
	must(err)
	if len(items) != 1 || string(items[0].Value) != rotated {
		t.Fatal("wrong delivery")
	}
	protocol.ClearCredentials(items)
	changedJob := *frame.Job
	changedJob.ID = id()
	if _, err = frame.SecretBox.Open(priv, changedJob); err == nil {
		t.Fatal("envelope replay across jobs")
	}
	if !exists(ctx, a.db, "SELECT FROM user_secrets WHERE id=$1 AND last_used_at IS NOT NULL", meta.ID) {
		t.Fatal("missing usage audit")
	}
	call("GET", "workspace", "workspaceSnapshot", nil, 200)
	for _, table := range []string{"workers", "session_messages", "task_events", "worker_commands"} {
		if exists(ctx, a.db, "SELECT FROM "+table+" x WHERE strpos(row_to_json(x)::text,$1)>0", rotated) {
			t.Fatal("credential persisted", table)
		}
	}
	call("DELETE", path, "deleteSecret", nil, 204)
	dispatch(403)
	if exists(ctx, a.db, "SELECT FROM user_secrets UNION ALL SELECT FROM user_secret_grants") {
		t.Fatal("delete retained data")
	}
}

func TestSecretStoreFailClosed(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", "")
	if _, err := secrets.Open(nil); err == nil {
		t.Fatal("unconfigured local encryption")
	}
	t.Setenv("PAICO_SECRET_STORE", "openbao")
	s, err := secrets.Open(nil)
	if err != nil || s.Health(t.Context()) == nil || s.Capabilities().Driver != "openbao" {
		t.Fatal("unexpected fallback")
	}
}
