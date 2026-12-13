package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-collaboration:" + id()}
	}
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

func TestSessionSummaryKeepsEveryWorkerInMessage(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,worker_ids,workers)
		VALUES($1,$2,'assistant','','["one","two"]','[{"id":"one"},{"id":"two"}]')`, id(), f.origin)
	var summary struct {
		IDs     []string `json:"worker_ids"`
		Workers []struct{ ID string }
	}
	must(json.Unmarshal(one(f.ctx, f.a.db, "SELECT "+chatSessionColumns+" FROM bot_sessions WHERE user_id=$1 AND id=$2", f.p.UserID, f.origin), &summary))
	if len(summary.IDs) != 2 || summary.IDs[1] != "two" || len(summary.Workers) != 2 || summary.Workers[1].ID != "two" {
		t.Fatal("incomplete session summary", summary)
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
	check := func(r map[string]json.RawMessage, status string, needs bool) {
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
		must(json.Unmarshal(r["collaborations"], &cs))
		if len(cs) != 1 || cs[0].ID != c["id"] || cs[0].Status != status || !cs[0].ExpectReply {
			t.Fatal(cs)
		}
		var sessions []struct {
			ID            string
			Needs         bool   `json:"needs_you"`
			Source        string `json:"source_bot_id"`
			Collaboration string `json:"collaboration_id"`
			Messages      []struct {
				Card struct {
					Kind          string
					Collaboration struct{ Status string }
				} `json:"question_card"`
			}
		}
		must(json.Unmarshal(r["sessions"], &sessions))
		for _, s := range sessions {
			if s.ID == target && (s.Source != f.bots[0] || s.Collaboration != c["id"]) {
				t.Fatal("target source", s)
			}
			if s.ID == f.origin && (s.Needs != needs || len(s.Messages) != 1 || s.Messages[0].Card.Kind != "bot-collaboration" || s.Messages[0].Card.Collaboration.Status != status) {
				t.Fatal("origin card", s)
			}
		}
	}
	check(first, "queued", false)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET needs_you=true WHERE id=$1", target)
	beforeStart := delta(first)
	check(beforeStart, "waiting_user", true)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET needs_you=false WHERE id=$1", target)
	first = delta(beforeStart)
	check(first, "queued", false)
	f.claim()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET needs_you=true WHERE id=$1", target)
	waiting := delta(first)
	check(waiting, "waiting_user", true)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET needs_you=false WHERE id=$1", target)
	check(delta(waiting), "running", false)
}
