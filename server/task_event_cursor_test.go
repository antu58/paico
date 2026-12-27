package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTaskEventCursor(t *testing.T) {
	type event struct {
		Seq      int64
		Activity string `json:"activity_id"`
		Type     string `json:"event_type"`
	}
	read := func(t *testing.T, f *collaborationFixture, task string, cursor int64) []event {
		t.Helper()
		path := fmt.Sprintf("/api/v1/tasks?task_id=%s&after=%d", task, cursor)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		f.a.listTasks(w, r.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
		var page struct{ Events []event }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatal("event page", w.Code)
		}
		for _, private := range []string{"target_task_id", "target_epoch", "deadline", "wait_id"} {
			if strings.Contains(w.Body.String(), private) {
				t.Errorf("internal wait field %s in event", private)
			}
		}
		return page.Events
	}
	t.Run("independent handoffs", func(t *testing.T) {
		f := newCollaborationFixture(t)
		source := f.doing(f.sender)
		var ids []string
		for range 2 {
			target := f.doing(f.sender)
			args := map[string]any{"task_id": source, "event": "task.done", "target_task_id": target, "deadline": time.Now().Add(time.Hour)}
			ids = append(ids, f.action(f.sender, "tasks.wait_once", args, 200)["wait_id"].(string))
			exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", target)
		}
		initial := read(t, f, source, 0)
		cursor := initial[len(initial)-1].Seq
		f.idle()
		d := f.a.collaborationDispatcher()
		for _, id := range ids {
			j := d.claimWait(f.ctx)
			if j == nil || j.Collaboration != id {
				t.Fatal("lost or reordered handoff")
			}
			next := read(t, f, source, cursor)
			if len(next) != 1 || next[0].Type != "wait.claimed" || next[0].Activity != id {
				t.Fatal("handoff missing after previous cursor", next)
			}
			cursor = next[0].Seq
			_, _, finish := f.a.startTestCard(t, j)
			finish("received")
		}
		if d.claimWait(f.ctx) != nil {
			t.Fatal("claimed a third time")
		}
		all := read(t, f, source, 0)
		if len(all) != len(initial)+2 {
			t.Fatal("prior registrations were lost")
		}
		f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type IN ('wait.pending','wait.claimed') HAVING count(*)=4 AND bool_and(evidence_ref='')", source)
	})
	t.Run("explicit management", func(t *testing.T) {
		f, _, mid := personalFixture(t)
		memoryDeviceDispatcher(t, f, mid)
		job := f.action(f.sender, "cards.send", map[string]any{"to": "device:My laptop", "description": "verify", "need_callback": false}, 202)
		task := job["task_id"].(string)
		initial := read(t, f, task, 0)
		cursor := initial[len(initial)-1].Seq
		for range 2 {
			f.action(f.sender, "tasks.update", map[string]any{"task_id": task, "status": "doing"}, 200)
		}
		next := read(t, f, task, cursor)
		if len(next) != 1 || next[0].Type != "dispatch.managed" || next[0].Activity != job["activity"] {
			t.Fatal("management transition lost or duplicated", next)
		}
		f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type='dispatch.auto'", task)
		f.idle()
		exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", job["activity"])
		f.a.recoverDispatchTasks(f.ctx)
		f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
	})
}
