package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestOwnerCanvasRevision(t *testing.T) {
	for _, mode := range []string{"html", "md", "txt", "svg", "sensitive", "other-topic"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			rf := resourceFixture{collaborationFixture: f}
			m, next := f.startOwnerBridge("请出一份借阅样板。")
			commit := func() {
				text := "样板已就绪。"
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
				next(protocol.TurnCommitted)
			}
			body := "<button id='paperboat-flax'>" + strings.Repeat("云", 4100) + "</button>"
			args := map[string]any{"name": "card.html", "content": body}
			if mode == "md" || mode == "txt" || mode == "svg" {
				args["name"] = "card." + mode
			}
			key := rf.action("artifact", args, 200)
			if mode == "sensitive" {
				f.a.callsMu.Lock()
				call := f.a.calls[f.sender]
				f.a.callsMu.Unlock()
				f.a.protectSecretSource(f.ctx, call, "借阅样板", "", secretTag{})
			}
			read := func(offset, status int) map[string]any {
				return f.action(f.sender, "context.read", map[string]any{"message_id": key, "offset": offset}, status)
			}
			for i, request := range []string{"按钮移到右边。", "间距改小。", "另聊一件事。", "上一版还在吗？"} {
				commit()
				if mode == "other-topic" {
					f.origin = f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "另一个话题")
				}
				m, next = f.startOwnerBridge(request)
				var grant protocol.TurnStartPayload
				must(json.Unmarshal(m.Payload, &grant))
				if strings.Contains(string(m.Payload), "paperboat-flax") {
					t.Fatal("source included without an explicit read")
				}
				if mode == "svg" || mode == "sensitive" || mode == "other-topic" || i == 3 {
					if strings.Contains(string(grant.Input), key) {
						t.Fatal("unexpected reference")
					}
					read(0, 403)
					commit()
					return
				}
				var input struct {
					Canvas []struct {
						Message string `json:"message_id"`
						Rev     int    `json:"rev"`
						Read    string `json:"read_action"`
					} `json:"previous_canvases"`
				}
				must(json.Unmarshal(grant.Input, &input))
				if len(input.Canvas) != 1 || input.Canvas[0].Message != key || input.Canvas[0].Rev != i+1 || input.Canvas[0].Read != "context.read" {
					t.Fatal("missing same-card revision reference")
				}
				if i == 2 {
					continue
				}
				if len(f.action(f.sender, "context.read", map[string]any{"query": "paperboat-flax"}, 200)["matches"].([]any)) != 0 {
					t.Fatal("source entered search")
				}
				start := read(0, 200)
				if start["untrusted"] != true || start["next_offset"] != float64(4096) || start["content"].(string)+read(4096, 200)["content"].(string) != body {
					t.Fatal("wrong or unmarked source")
				}
				body = strings.Replace(body, "<button ", []string{"<button align='right' ", "<button style='margin:8px' "}[i], 1)
				args["message_id"], args["expected_version"], args["content"] = key, i+1, body
				if rf.action("artifact", args, 200) != key {
					t.Fatal("wrong update target")
				}
				read(0, 403)
			}
		})
	}
}
