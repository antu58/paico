package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestSessionTitle(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, key := f.a, f.ctx, f.origin
	api := foregroundTestAPI{t, a, f.p, f.bots[0], key}
	other := api
	other.p = actor{Subject: id(), UserID: id()}
	exec(ctx, a.db, `INSERT INTO users(id,subject) VALUES($1,$2)`, other.p.UserID, other.p.Subject)
	for _, endpoint := range []struct {
		method, suffix string
		h              http.HandlerFunc
	}{{"PATCH", "state", a.updateChatSession}, {"POST", "title/generate", a.generateChatSessionTitle}} {
		r := httptest.NewRequest(endpoint.method, "/api/v1/sessions/"+key+"/"+endpoint.suffix, nil)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != 401 || other.call(endpoint.h, endpoint.method, key, `{"title":"wrong"}`, "", 403)["code"] != "SESSION_ACCESS_DENIED" {
			t.Fatal("title endpoint not owner-only")
		}
	}
	save := func(title any, status int) map[string]any {
		return api.call(a.updateChatSession, "PATCH", key, string(mustJSON(map[string]any{"title": title})), "", status)
	}
	for _, bad := range []any{nil, 42, "\t　 ", strings.Repeat("界", 61)} {
		if save(bad, 400)["code"] != "INVALID_SESSION_TITLE" {
			t.Fatal("missing structured validation")
		}
	}
	events := func() int {
		var n int
		must(a.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='session.updated' AND resource_id=$2`, f.p.UserID, key).Scan(&n))
		return n
	}
	custom := strings.Repeat("🌊", 60)
	cursor := api.call(a.workspaceSnapshot, "GET", "", "", "", 200)["cursor"].(string)
	before := events()
	if save("  甲 ", 200)["title"] != "甲" || save("\t"+custom+"　", 200)["title"] != custom || events() != before+2 {
		t.Fatal("rune validation, trim or session event")
	}
	var delta struct{ Sessions []struct{ ID, Title string } }
	must(json.Unmarshal(hostRead(t, a)(f.p, "workspace/delta?since="+cursor, 200), &delta))
	if len(delta.Sessions) != 1 || delta.Sessions[0].ID != key || delta.Sessions[0].Title != custom {
		t.Fatal("workspace delta lost title")
	}
	generate := func(status int) map[string]any {
		return api.call(a.generateChatSessionTitle, "POST", key, `{}`, "", status)
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES
		($1,$6,'user','hi','{"owner_workbench":true}'),($2,$6,'assistant','private system','{"source":{}}'),
		($3,$6,'user','password=fixture','{"owner_workbench":true}'),($4,$6,'user','private@fixture.test','{"owner_workbench":true}'),
		($5,$6,'user','secret event','{"owner_workbench":true,"sensitive":[]}')`, id(), id(), id(), id(), id(), key)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,engine_switch) VALUES($1,$2,'system','engine changed','{}')`, id(), key)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','read .env.local tomorrow','{"owner_workbench":true}')`, id(), key)
	if generate(422)["code"] != "INSUFFICIENT_CONTEXT" {
		t.Fatal("short or private text reached host")
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','Plan Friday reports','{"owner_workbench":true}')`, id(), key)
	exec(ctx, a.db, `UPDATE users SET preferred_locale='en' WHERE id=$1`, f.p.UserID)
	before = events()
	starts, cancels := make(chan protocol.Message, 4), make(chan protocol.Message, 4)
	answers := make(chan protocol.TurnFinishPayload, 4)
	queuePeers.Store(a, func(m protocol.Message, send func(protocol.Message) error) {
		if m.Type == protocol.TurnCancel {
			cancels <- m
			return
		}
		starts <- m
		if answer := <-answers; answer.Status != "" {
			must(send(hostEnvelope(protocol.TurnFinish, m, answer)))
		}
	})
	defer queuePeers.Delete(a)
	candidate := "  “ Friday\n reports   " + custom + "” "
	answers <- protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &candidate}
	result := generate(200)
	if len(result) != 1 || result["title"] != textPreview("Friday reports "+custom, 60) {
		t.Fatal("candidate was not normalized")
	}
	m := <-starts
	var turn protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &turn))
	if m.TurnID == f.turn || m.BotID != f.bots[0] || turn.Engine != "claude" || turn.MemoryMode != "" || len(turn.AllowedTools) != 0 || len(turn.History) != 2 || !strings.Contains(string(turn.History[1]), "Friday") || !strings.Contains(string(turn.Input), "English") {
		t.Fatal("wrong engine, language, privacy or grant")
	}
	for _, tc := range []struct {
		code, want string
		status     int
	}{{"CLI_MODEL_UNAVAILABLE", "HOST_MODEL_UNAVAILABLE", 409}, {"private stderr", "TITLE_GENERATION_FAILED", 502}} {
		answers <- protocol.TurnFinishPayload{Status: "failed", Code: tc.code, Text: &candidate}
		if got := generate(tc.status); got["code"] != tc.want || strings.Contains(string(mustJSON(got)), "private") {
			t.Fatal("unsafe failure")
		}
		<-starts
	}
	cancelCtx, cancel := context.WithCancel(context.WithValue(ctx, contextKey{}, f.p))
	defer cancel()
	r := httptest.NewRequest("POST", "/", nil).WithContext(cancelCtx)
	r.SetPathValue("id", key)
	done := make(chan struct{})
	answers <- protocol.TurnFinishPayload{}
	go func() {
		defer close(done)
		recoverHTTP(http.HandlerFunc(a.generateChatSessionTitle)).ServeHTTP(httptest.NewRecorder(), r)
	}()
	select {
	case m = <-starts:
	case <-time.After(3 * time.Second):
		t.Fatal("missing title turn")
	}
	cancel()
	deadline := time.After(2 * time.Second)
waitCancel:
	for {
		select {
		case stop := <-cancels:
			if matchesHost(m, stop) {
				<-done
				break waitCancel
			}
		case <-deadline:
			t.Fatal("request cancellation did not stop the title turn")
		}
	}
	exec(ctx, a.db, `UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id='fixture-host'`, f.p.UserID)
	if generate(409)["code"] != "PAI_HOST_OFFLINE" || events() != before {
		t.Fatal("offline or unsolicited event")
	}
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND title=$2 AND title_customized AND active_turn_id=$3 AND (SELECT count(*) FROM session_messages WHERE session_id=$1)=8`, key, custom, f.turn)
	items := api.call(a.chatSessions, "GET", f.bots[0], "", "", 200)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["title"] != custom {
		t.Fatal("session list lost saved title")
	}
}
