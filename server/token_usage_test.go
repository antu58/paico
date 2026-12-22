package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/nats-io/nats.go"
)

func TestTokenUsageSocket(t *testing.T) {
	f := newCollaborationFixture(t)
	f.a.nodes = map[string]*nodeConn{}
	ws, _ := connectProgressFixture(t, f, "desk", true)
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	for _, seq := range []int64{2, 2, 1} {
		must(ws.WriteJSON(protocol.Message{Type: "worker_usage", WorkerID: worker, Usage: &protocol.WorkerUsage{Seq: seq, Model: "claude-sonnet", Input: seq * 10, Output: 2, Final: true}}))
	}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	var heartbeat protocol.Message
	must(ws.ReadJSON(&heartbeat))
	if heartbeat.Type != "heartbeat" {
		t.Fatal(heartbeat.Type)
	}
	f.fact("SELECT FROM token_usage WHERE user_id=$1 AND run_id=$2 AND seq=2 AND input_tokens=20", f.p.UserID, worker+":0")
	f.fact("SELECT FROM event_outbox WHERE user_id=$1 AND type='token_usage.updated' HAVING count(*)=1", f.p.UserID)
}

func TestTokenUsage(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user := f.a, f.ctx, f.p.UserID
	read := func(p actor, query string, status int) []byte {
		r := httptest.NewRequest("GET", "/api/v1/me/token-usage?"+query, nil).WithContext(context.WithValue(ctx, contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.tokenUsage)).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("GET %d: %s", w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	const today = "days=1&tz=America%2FNew_York"
	const week = "days=7&tz=America%2FNew_York"
	read(f.p, "days=2&tz=UTC", 400)
	read(f.p, "days=1&tz=Local", 400)
	read(f.p, "days=1&tz=", 400)
	read(actor{UserID: user, Subject: id()}, today, 403)
	post := func(run, model string, seq, input int, auth bool, status int) {
		data := map[string]any{"user_id": user, "bot_id": f.bots[0], "run_id": run, "engine": "pi", "provider": "openai", "usage": map[string]any{"model": model, "seq": seq, "input_tokens": input, "output_tokens": 2, "final": seq > 1}}
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/internal/v1/token-usage", bytes.NewReader(mustJSON(data)))
		if auth {
			r.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
		}
		recoverHTTP(http.HandlerFunc(a.chatTokenUsage)).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("POST %d: %s", w.Code, w.Body)
		}
	}
	run := id()
	post(run, "gpt-5", 1, 10, false, 401)
	post(run, "gpt-5", 1, 10, true, 204)
	post(run, "gpt-5", 3, 30, true, 204)
	post(run, "gpt-5", 3, 90, true, 204)
	post(run, "gpt-5", 2, 80, true, 204)
	post(id(), "gpt-5", 1, 4, true, 204)
	post(id(), "claude-sonnet", 1, 10, true, 204)
	f.fact("SELECT FROM event_outbox WHERE user_id=$1 AND type='token_usage.updated' HAVING count(*)=4", user)
	other := actor{UserID: id(), Subject: id()}
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", other.UserID, other.Subject)
	if b := read(other, today, 200); bytes.Contains(b, []byte("total_tokens")) || !bytes.Contains(b, []byte(`"bots":[]`)) {
		t.Fatal(string(b))
	}
	w := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(ctx, a.db, "UPDATE agent_nodes SET connection_id='active' WHERE user_id=$1", user)
	usage := &protocol.WorkerUsage{Model: "claude-opus", Input: 8, Output: 2, Seq: 1, Final: true}
	a.workerTokenUsage(ctx, user, "cloud", "active", w, usage)
	a.workerTokenUsage(ctx, user, "desk", "old", w, usage)
	f.fact("SELECT FROM token_usage WHERE source='worker' HAVING count(*)=0")
	a.workerTokenUsage(ctx, user, "desk", "active", w, usage)
	exec(ctx, a.db, `UPDATE workers SET resume_history='[{}]' WHERE id=$1`, w)
	usage.ResumeIndex = 1
	usage.Model = "claude-haiku"
	usage.Input = 15
	a.workerTokenUsage(ctx, user, "desk", "active", w, usage)
	a.workerTokenUsage(ctx, user, "desk", "active", w, usage)
	check := func(query string, total int64) {
		var got struct {
			Bots, Nodes []usageGroup
			Total       int64 `json:"total_tokens"`
			Input       int64 `json:"input_tokens"`
			Output      int64 `json:"output_tokens"`
		}
		b := read(f.p, query, 200)
		must(json.Unmarshal(b, &got))
		if got.Total != total || got.Input+got.Output != total || len(got.Bots) != 1 || len(got.Nodes) != 1 ||
			got.Nodes[0].Name != "Desk" || got.Nodes[0].Total != 27 || len(got.Nodes[0].Models) != 2 ||
			got.Nodes[0].Models[0] != (usageModel{"Claude", "claude-haiku", 17}) || got.Bots[0].Total != total-27 || len(got.Bots[0].Models) != 2 {
			t.Fatalf("want %d: %s", total, b)
		}
	}
	check(today, 77)
	exec(ctx, a.db, `UPDATE token_usage SET occurred_at=(date_trunc('day',now() AT TIME ZONE 'America/New_York') AT TIME ZONE 'America/New_York')-interval '1 second' WHERE run_id=$1`, run)
	check(today, 45)
	exec(ctx, a.db, `UPDATE users SET preferred_timezone='America/New_York' WHERE id=$1`, user)
	check("days=1", 45)
	check(week, 77)
	expired := id()
	post(expired, "gpt-5", 1, 12, true, 204)
	exec(ctx, a.db, "UPDATE token_usage SET occurred_at=now()-interval '91 days' WHERE run_id=$1", expired)
	exec(ctx, a.db, "UPDATE workspace_sync_meta SET checkpoint_at=now()-interval '1 hour'")
	must(pruneWorkspaceChanges(ctx, a.db))
	f.fact("SELECT FROM token_usage WHERE user_id=$1 HAVING count(*)=5", user)
	check("days=30&tz=UTC", 77)
	a.issuer = "https://identity.example"
	msg := nats.NewMsg(identityEventSubject)
	event := id()
	msg.Header.Set(nats.MsgIdHdr, event)
	msg.Data = mustJSON(map[string]any{"schema_version": 1, "event_id": event, "event_type": "user.deleted", "issuer": a.issuer, "sub": f.p.Subject, "occurred_at": time.Now()})
	must(a.consumeIdentityEvent(ctx, msg))
	post(id(), "gpt-5", 1, 8, true, 204)
	a.workerTokenUsage(ctx, user, "desk", "active", w, usage)
	f.fact("SELECT FROM token_usage WHERE user_id=$1 HAVING count(*)=0", user)
	read(f.p, today, 403)
}
