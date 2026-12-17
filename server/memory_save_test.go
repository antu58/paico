package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/antu58/paico/server/eventbus"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testTopicPath(f *collaborationFixture, name string) string {
	var key string
	must(f.a.db.QueryRow("SELECT topic FROM memory_topic_names WHERE user_id=$1 AND bot_id=$2 AND name=$3", f.p.UserID, f.bots[0], name).Scan(&key))
	return topicPath(key)
}

func TestSynchronousMemorySave(t *testing.T) {
	f, dir, _ := personalFixture(t)
	bus := &eventbus.Memory{}
	f.a.liveBus = bus
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	events, err := bus.Subscribe(ctx)
	must(err)
	save := func(args map[string]any, want string) {
		t.Helper()
		got := f.tool(f.sender, "save_memory", args, 200)
		if got["async"] != false || got["queued"] != false || got["saved"] != (want == "saved") || got["status"] != want || got["summary"] == "" {
			t.Fatal(got)
		}
		select {
		case ev := <-events:
			var payload map[string]any
			must(json.Unmarshal(ev.Payload, &payload))
			if ev.ResourceID != f.origin || ev.Type != "memory.save.status" || payload["status"] != want || payload["summary"] != got["summary"] || payload["count"] != got["count"] {
				t.Fatal(ev, payload)
			}
		case <-time.After(time.Second):
			t.Fatal("missing memory status")
		}
	}
	for n := range 14 {
		p := map[string]any{"topic": "preferences", "note": fmt.Sprintf("偏好 %d", n)}
		save(p, "saved")
		save(p, "noop")
	}
	f.tool(f.sender, "save_memory", map[string]any{"note": "优先总结 token=" + strings.Repeat("x", 12)}, 400)
	body := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
	if strings.Contains(body, strings.Repeat("x", 12)) || strings.Count(memoryContents(t, filepath.Join(dir, testTopicPath(f, "preferences"))), "偏好 ") != 14 {
		t.Fatal("incorrect durable notes")
	}
	save(map[string]any{"note": "适用中文"}, "saved")
	save(map[string]any{"action": "update", "previous": "适用中文", "note": "使用中文"}, "saved")
	save(map[string]any{"action": "forget", "note": "使用中文"}, "saved")
	save(map[string]any{"action": "update", "note": "无法确定旧事实"}, "rejected")
	f.fact("SELECT 1 FROM bot_memory_events WHERE bot_id=$1 HAVING count(*)=17", f.bots[0])
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_memory_save_requests WHERE status IN ('queued','processing'))")
}

func TestDirectTopicDistinctDetailsAndCrossTurnDuplicates(t *testing.T) {
	f, dir, _ := personalFixture(t)
	prefix := strings.Repeat("主", 100)
	for _, end := range []string{"甲", "乙", "甲"} {
		session, turn := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "更正"), id()
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','记录新偏好','{"owner_workbench":true}')`, id(), session, turn)
		f.tool(f.cap(f.p, f.bots[0], session, turn), "save_memory", map[string]any{"note": prefix + end, "topic": "preferences"}, 200)
	}
	body := memoryContents(t, filepath.Join(dir, testTopicPath(f, "preferences")))
	if strings.Count(body, prefix) != 2 || !strings.Contains(body, prefix+"乙") || strings.Count(memoryContents(t, filepath.Join(dir, "MEMORY.md")), testTopicPath(f, "preferences")) != 1 {
		t.Fatal("incorrect topic index or duplicate detail")
	}
}
