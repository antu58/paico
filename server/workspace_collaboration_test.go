package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestCollaborationOutboxToNotificationStream(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	bus := testLiveBus(t, "skiff:test-collaboration:")
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	service := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) {
		return f.p.UserID, f.p.Expires, true
	}}
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/notifications/stream", nil)
	must(err)
	r, err := server.Client().Do(req)
	must(err)
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatal(r.Status)
	}
	c := f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	for {
		count, err := eventbus.DispatchBatch(ctx, f.a.db, bus)
		must(err)
		if count < 100 {
			break
		}
	}
	scan := bufio.NewScanner(r.Body)
	for scan.Scan() {
		if scan.Text() != "event: collaboration.updated" || !scan.Scan() {
			continue
		}
		var e eventbus.Event
		must(json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &e))
		var payload struct {
			ExpectReply *bool `json:"expect_reply"`
		}
		must(json.Unmarshal(e.Payload, &payload))
		if e.UserID != f.p.UserID || e.ResourceType != "collaboration" || e.ResourceID != c["id"] || payload.ExpectReply == nil || *payload.ExpectReply {
			t.Fatalf("unexpected collaboration event %+v", e)
		}
		return
	}
	t.Fatal("missing collaboration event", scan.Err())
}

func TestSessionWorkersUseWorkspaceProjection(t *testing.T) {
	f := newCollaborationFixture(t)
	var bot map[string]json.RawMessage
	must(json.Unmarshal(one(f.ctx, f.a.db, botSelect+" AND x.id=$2", f.p.UserID, f.bots[0]), &bot))
	if bot["profile_seq"] != nil || bot["last_memory_upkeep_message_at"] != nil || bot["last_memory_upkeep_at"] != nil {
		t.Fatal("unexpected bot watermarks")
	}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET unread_count=2 WHERE id=$1", f.origin)
	message := id()
	exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','')", message, f.origin)
	for range 2 {
		worker := f.worker(f.origin, f.bots[0], "desk", "running")
		exec(f.ctx, f.a.db, "UPDATE workers SET message_id=$1 WHERE id=$2", message, worker)
	}
	var workers []map[string]any
	must(json.Unmarshal(many(f.ctx, f.a.db, workerSelect, f.p.UserID), &workers))
	if len(workers) != 2 || workers[0]["id"] == workers[1]["id"] {
		t.Fatal("incomplete worker projection")
	}
	for _, w := range workers {
		if w["message_id"] != message || w["session_id"] != f.origin {
			t.Fatal("worker source lost")
		}
		for _, key := range strings.Fields("user_subject session_ref resume_history pending_question pending_question_id root_origin task_title task_description task_epoch") {
			if _, ok := w[key]; ok {
				t.Fatal("internal worker field", key)
			}
		}
	}
	for index, row := range []json.RawMessage{
		one(f.ctx, f.a.db, chatSessionSelect+"WHERE id=$1", f.origin),
		one(f.ctx, f.a.db, "SELECT "+publicSessionMessageColumns+" FROM session_messages m"+messageDecision+" WHERE m.id=$2", f.p.UserID, message),
	} {
		var data map[string]json.RawMessage
		must(json.Unmarshal(row, &data))
		if index == 0 && string(data["unread_count"]) != "2" {
			t.Fatal("missing unread count")
		}
		if data["has_unread"] != nil || data["worker_ids"] != nil || data["workers"] != nil || data["title_customized"] != nil || data["webhook_origin"] != nil {
			t.Fatal("unexpected session/message projection")
		}
	}
}

// Use real database triggers and the HTTP projection, including the partial
// merge boundary: unrelated session transcripts must never accompany a card update.
func TestWorkspaceDeltaCollaborationAttention(t *testing.T) {
	f := newCollaborationFixture(t)
	read := func(path string) map[string]json.RawMessage {
		r := httptest.NewRequest("GET", path, nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		w := httptest.NewRecorder()
		if path == "/api/v1/workspace" {
			f.a.workspaceSnapshot(w, r)
		} else {
			f.a.workspaceDelta(w, r)
		}
		var response map[string]json.RawMessage
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		must(json.Unmarshal(w.Body.Bytes(), &response))
		return response
	}
	cursor := func(r map[string]json.RawMessage) string {
		var value string
		must(json.Unmarshal(r["cursor"], &value))
		return value
	}
	f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[2], "Unrelated history")
	snapshot := read("/api/v1/workspace")
	if string(snapshot["collaborations"]) != "[]" {
		t.Fatal("unexpected initial collaborations")
	}
	c := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	target := c["target_session_id"].(string)
	delta := func(r map[string]json.RawMessage) map[string]json.RawMessage {
		return read("/api/v1/workspace/delta?since=" + url.QueryEscape(cursor(r)))
	}
	first := delta(snapshot)
	check := func(r map[string]json.RawMessage, status string, needs bool, note string) {
		t.Helper()
		var ids []string
		must(json.Unmarshal(r["session_ids"], &ids))
		if len(ids) != 2 || !(ids[0] == f.origin && ids[1] == target || ids[1] == f.origin && ids[0] == target) {
			t.Fatal("unexpected histories", ids)
		}
		if string(r["resync_required"]) != "false" || r["bots"] != nil || r["nodes"] != nil {
			t.Fatal("unexpected full refresh")
		}
		var cs []struct {
			ID, Status  string
			ExpectReply bool `json:"expect_reply"`
		}
		if r["collaborations"] != nil {
			must(json.Unmarshal(r["collaborations"], &cs))
			if len(cs) != 1 || cs[0].ID != c["id"] || cs[0].Status != status || !cs[0].ExpectReply {
				t.Fatal(cs)
			}
		}
		var sessions []struct {
			ID            string
			Needs         bool   `json:"needs_you"`
			Source        string `json:"source_bot_id"`
			Collaboration string `json:"collaboration_id"`
			Messages      []struct {
				Card struct {
					Kind, Status string
					Note         string `json:"progress_note"`
				} `json:"task_card"`
			}
		}
		must(json.Unmarshal(r["sessions"], &sessions))
		for _, s := range sessions {
			if note != "" && (len(s.Messages) != 1 || s.Messages[0].Card.Note != note) {
				t.Fatal("missing progress on collaboration anchor")
			}
			if s.ID == target && (s.Source != f.bots[0] || s.Collaboration != c["id"]) {
				t.Fatal("target source", s)
			}
			if s.ID == f.origin && (s.Needs != needs || len(s.Messages) != 1 || s.Messages[0].Card.Kind != "request" || s.Messages[0].Card.Status != map[string]string{"queued": "pending", "running": "running"}[status]) {
				t.Fatal("origin card", s)
			}
		}
	}
	check(first, "queued", false, "")
	f.attention(target, true)
	beforeStart := delta(first)
	check(beforeStart, "queued", true, "")
	f.attention(target, false)
	first = delta(beforeStart)
	check(first, "queued", false, "")
	job, token := f.claim()
	f.attention(target, true)
	waiting := delta(first)
	check(waiting, "running", true, "")
	f.attention(target, false)
	running := delta(waiting)
	check(running, "running", false, "")
	f.direct(token, "update_collaboration_progress", map[string]any{"collaboration_id": job.ID, "progress_note": "核对中"}, 200)
	change := read("/api/v1/workspace/delta?message_limit=48&since=" + url.QueryEscape(cursor(running)))
	check(change, "running", false, "核对中")
}
