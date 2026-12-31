package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestToolActivityReplay(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("核对进度")
	send := func(raw map[string]any) { must(m.send(hostEnvelope(protocol.TurnStream, m.Message, raw))) }
	// Unknown tools, raw args, invalid order and stale sequences cannot inject display text or reserve sequence numbers.
	send(map[string]any{"seq": 999, "step_id": digest(id()), "tool": "/private/marker", "status": "running"})
	send(map[string]any{"seq": 998, "step_id": digest(id()), "tool": "lookup_nodes", "status": "running", "args": map[string]string{"key": "private-marker"}})
	send(map[string]any{"seq": 997, "step_id": digest(id()), "tool": "lookup_nodes", "status": "succeeded"})
	send(map[string]any{"seq": 996, "step_id": digest(id()), "text": `{"tool":"lookup_nodes","args":{"query":"private-marker"}}`})
	send(map[string]any{"seq": 995, "step_id": digest(id()), "text": "private-marker", "args": map[string]string{"query": "private-marker"}})
	send(map[string]any{"seq": 994, "step_id": digest(id()), "text": "正在查 /Users/test/private-marker"})
	send(map[string]any{"seq": 993, "step_id": digest(id()), "text": "工具参数 {\"args\": {\"path\":\"private-marker\"}}"})
	get := hostRead(t, f.a)
	history := func() string { raw, _ := historyPage(f.ctx, f.a.db, f.p.UserID, f.origin, 50); return string(raw) }
	var seq int
	var stable string
	var cursor struct{ Cursor string }
	for i, tool := range []string{"read_memory_index", "find_actions", "lookup_nodes"} {
		op := digest(id())
		if i != 1 {
			seq++
			send(map[string]any{"seq": seq, "step_id": op, "text": []string{"先查一下。", "", "现在看看设备。"}[i]})
		}
		for _, status := range []string{"running", "succeeded"} {
			seq++
			send(map[string]any{"seq": seq, "step_id": op, "tool": tool, "status": status})
			send(map[string]any{"seq": seq, "step_id": digest(id()), "tool": tool, "status": "running"})
			// The turn is still live. A reconnect must see this exact intermediate state.
			queueEventually(t, func() bool {
				var rows []struct {
					ID, Role, Content string
					Switch            any    `json:"engine_switch"`
					Activity          string `json:"activity_turn_id"`
					Steps             []struct {
						ID, Label, Status string
						En                string `json:"label_en"`
					} `json:"tool_steps"`
				}
				raw := history()
				must(json.Unmarshal([]byte(raw), &rows))
				if strings.Contains(raw, "private-marker") || strings.Contains(raw, "/private/") || strings.Contains(raw, op) {
					t.Fatal("private activity escaped")
				}
				var found bool
				for _, r := range rows {
					if r.Steps == nil {
						continue
					}
					if stable == "" {
						stable = r.ID
					}
					if found || r.ID != stable || r.Role != "system" || r.Content != "" || r.Switch != nil || r.Activity != m.TurnID {
						t.Fatal("one stable system row required")
					}
					found = true
					if len(r.Steps) != i+1 || r.Steps[i].Status != status {
						return false
					}
					if len(r.Steps[i].ID) != 32 || r.Steps[i].Label != []string{"搜索记忆", "查找工具", "查看设备"}[i] || r.Steps[i].En == "" {
						t.Fatal("wrong label", r.Steps)
					}
				}
				return found
			})
			if i == 0 && status == "running" {
				must(json.Unmarshal(get(f.p, "workspace?message_limit=1&history_id="+f.origin, 200), &cursor))
			}
		}
	}
	delta := string(get(f.p, "workspace/delta?domains=sessions&message_limit=1&since="+cursor.Cursor, 200))
	if !strings.Contains(delta, stable) || !strings.Contains(delta, "changed_message_ids") {
		t.Fatal("missing incremental row update")
	}
	f.fact("SELECT FROM event_outbox WHERE resource_id=$1 AND type='message.created' AND payload->>'role'='system' AND NOT payload ? 'args' HAVING count(*)=6", stable)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM notification_intents WHERE visible_session_id=$1)", f.origin)
	for _, state := range []string{"staged", "duplicate"} {
		op := digest(id())
		for _, status := range []string{"running", state} {
			seq++
			send(map[string]any{"seq": seq, "step_id": op, "tool": "remember_fact", "status": status})
		}
	}
	queueEventually(t, func() bool {
		raw := history()
		return strings.Contains(raw, "记忆已暂存") && strings.Contains(raw, "记忆已存在")
	})
	stream := f.a.chatStreams.get(f.p.UserID, f.origin, m.TurnID)
	if snapshot, ok := stream.activeSnapshot(); !ok || snapshot.ThinkingMS != nil || *snapshot.Text != "" {
		t.Fatal("hidden tool steps stopped the pre-answer clock")
	}
	before := history()
	if strings.Contains(before, "先查一下。") || strings.Contains(before, "现在看看设备。") {
		t.Fatal("transition persisted")
	}
	seq++
	send(map[string]any{"seq": seq, "step_id": digest(id()), "text": "过渡"})
	seq++
	send(map[string]any{"seq": seq, "delta": "首字"})
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.waitPartial(m.TurnID, "首字")
	seq++
	send(map[string]any{"seq": seq, "step_id": digest(id()), "tool": "read_context", "status": "running"})
	reply := "核对完毕。"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: int64(seq + 1), Status: "succeeded", Text: &reply})))
	next(protocol.TurnCommitted)
	after := history()
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' HAVING count(*)=1 AND count(queue_input->'thinking_ms')=1", f.origin)
	if !strings.Contains(after, reply) || !strings.Contains(after, "canceled") || strings.Contains(after, `"status":"running"`) {
		t.Fatal("stuck tool activity after terminal frame")
	}
}
