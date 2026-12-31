package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestReceiptForegroundDelivery(t *testing.T) {
	for _, mode := range []string{"covered", "new-result", "new-work", "late", "failed", "other-task", "device"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			task := f.doing(f.sender)
			d := f.a.collaborationDispatcher()
			var deliver func()
			var markdown string
			if mode == "device" {
				w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
				deliver = func() {
					exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary='verified' WHERE id=$1", w)
				}
			} else {
				f.send(f.sender, f.bots[1], map[string]any{"task_id": task}, 202)
				job, _ := f.claim()
				deliver = func() {
					if mode == "new-work" {
						_, token, finish := f.a.startTestCard(t, job)
						work := f.action(token, "resources.artifact", map[string]any{"name": "check.html", "content": "<p>check</p>"}, 200)
						markdown = work["markdown"].(string)
						finish("verified")
						return
					}
					if !d.saveOutcome(job, chatModelReply{Text: "verified"}, nil) {
						t.Fatal("peer result")
					}
				}
			}
			if mode != "late" {
				deliver()
			}
			m, next := f.startOwnerBridge("请交付图文并结项")
			if mode == "other-task" {
				task = f.doing(f.sender)
			}
			f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			answer := "结果 ![图](chart.png)"
			out := protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &answer}
			if mode == "failed" {
				out.Status, out.Code, out.Text = "failed", "MODEL_TIMEOUT", nil
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, out)))
			next(protocol.TurnCommitted)
			if mode == "late" {
				deliver()
			}
			r, _ := f.claim()
			data, _, finish := f.a.startTestCard(t, r)
			var in struct {
				Continuation string
			}
			must(json.Unmarshal(data.Input, &in))
			covered := mode == "covered" || mode == "new-result" || mode == "new-work" || mode == "device"
			if strings.Contains(in.Continuation, "NO_REPLY") != covered {
				t.Fatal("wrong delivery evidence")
			}
			want := "追加核验结果"
			if mode == "covered" || mode == "device" || mode == "new-work" {
				want = markdown
				finish("NO_REPLY")
			} else {
				finish(want)
			}
			d.releaseOutputs(f.ctx, time.Now().Add(time.Minute))
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done'", r.ID)
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND content=$2 HAVING count(*)=$3::boolean::int", m.TurnID, answer, mode != "failed")
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content<>'' HAVING count(*)=($2<>'')::int AND coalesce(max(content),'')=$2", r.Turn, want)
		})
	}
}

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
