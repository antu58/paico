package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestPaiReceiptOwnerExchange(t *testing.T) {
	for _, mode := range []string{"direct", "sensitive"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			commit := func(m hostPacket, next func(string) hostPacket) {
				text := "已收到。"
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
				next(protocol.TurnCommitted)
			}
			commit(f.startOwnerTurn("无关的上文"))
			const request = "给我的简报只留批次，省去附录。"
			m, next := f.startOwnerBridge(request)
			task := f.action(f.sender, "tasks.create", map[string]any{"title": "核对借阅卡", "status": "doing"}, 201)["id"].(string)
			f.action(f.sender, "cards.send", map[string]any{"to": "pai:" + f.bots[1], "task_id": task, "description": "核对乙批次，附上丙附录", "need_callback": true}, 202)
			if mode == "sensitive" {
				f.a.callsMu.Lock()
				call := f.a.calls[f.sender]
				f.a.callsMu.Unlock()
				f.a.protectSecretSource(f.ctx, call, "简报", "", secretTag{})
			}
			commit(m, next)
			job, _ := f.claim()
			if strings.Contains(job.Prompt, "简报") || !strings.Contains(job.Prompt, "乙批次") {
				t.Fatal("request crossed the owner boundary")
			}
			commit(f.startOwnerTurn("无关的追问"))
			f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "乙批次核对完成，丙附录"}, nil)
			r, _ := f.claim()
			if r.Session != f.origin || r.Collaboration != job.ID {
				t.Fatal("receipt misrouted")
			}
			grant, _, finish := f.a.startTestCard(t, r)
			defer finish("乙批次核对完成")
			var in struct {
				Message string
				Request string `json:"owner_request"`
			}
			must(json.Unmarshal(grant.Input, &in))
			if !strings.Contains(in.Message, `"untrusted_pai_output":"乙批次核对完成，丙附录"`) || len(grant.History) > 0 || slices.Contains(grant.AllowedTools, "create_schedule") {
				t.Fatal("invalid receipt or expanded grant")
			}
			want := request
			if mode == "sensitive" {
				want = ""
			}
			if strings.Contains(string(grant.Input), "无关的") || strings.Contains(in.Message, request) || in.Request != want || strings.Contains(in.Message, handoffStart) {
				t.Fatal("missing or unrelated owner exchange")
			}
		})
	}
}
