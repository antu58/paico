package main

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestReceiptForegroundDelivery(t *testing.T) {
	for _, mode := range []string{"covered", "repeat", "new-work", "late", "failed", "other-task", "device"} {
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
			covered := mode == "covered" || mode == "repeat" || mode == "new-work" || mode == "device"
			if strings.Contains(in.Continuation, "已在前台") != covered {
				t.Fatal("wrong delivery evidence")
			}
			want := "追加核验结果"
			if mode == "repeat" {
				want = ""
				finish(answer)
			} else if mode == "covered" || mode == "device" || mode == "new-work" {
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

func TestReceiptDeliveryScope(t *testing.T) {
	for _, mode := range []string{"repeat", "no-image", "contradiction", "marker", "reported-work", "reported-work-text", "placeholder", "partial", "both"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, db, user := f.ctx, f.a.db, f.p.UserID
			queue := func(result string) string {
				task := f.doing(f.sender)
				w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
				changed(ctx, db, "UPDATE workers SET status='succeeded',log_summary=$2 WHERE id=$1", w, result)
				return task
			}
			tasks := []string{queue("37")}
			if mode == "partial" || mode == "both" {
				tasks = append(tasks, queue("42"))
			}
			m, next := f.startOwnerBridge("汇总后结项")
			for _, task := range tasks {
				f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			}
			answer := "本月完成 37 项。"
			switch mode {
			case "placeholder":
				answer = "已结项，等收到汇总再回复。"
			case "partial":
				answer += "乙稍后补。"
			case "both":
				answer += "乙完成 42 项。"
			default:
				work := f.action(f.sender, "resources.artifact", map[string]any{"name": "stats.html", "content": "<p>37</p>"}, 200)
				answer += "\n\n" + work["markdown"].(string)
			}
			text := answer
			reported := strings.HasPrefix(mode, "reported")
			if reported {
				var p protocol.TurnStartPayload
				var in struct {
					Receipts []struct{ ID string } `json:"untrusted_receipts"`
				}
				must(json.Unmarshal(m.Payload, &p))
				must(json.Unmarshal(p.Input, &in))
				if len(in.Receipts) != 1 {
					t.Fatal("expected one offered receipt")
				}
				text = string(mustJSON(map[string]any{"answer": answer, "reported_receipts": []string{in.Receipts[0].ID}}))
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text})))
			next(protocol.TurnCommitted)
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND content=$2 AND status='sent'", m.TurnID, answer)
			for range tasks {
				r, _ := f.claim()
				var before int
				must(db.QueryRow("SELECT unread_count FROM bot_sessions WHERE id=$1", f.origin).Scan(&before))
				_, token, finish := f.a.startTestCard(t, r)
				body, want, key := answer, "", ""
				switch mode {
				case "no-image":
					body = "本月完成 37 项。"
				case "contradiction":
					body = "尚未收到结果，无法结项。"
				case "marker":
					body = "NO_REPLY。"
				case "reported-work", "reported-work-text":
					work := f.action(token, "resources.artifact", map[string]any{"name": "extra.html", "content": "<p>跨月明细</p>"}, 200)
					key, want = work["message_id"].(string), work["markdown"].(string)
					body = "NO_REPLY"
					if mode == "reported-work-text" {
						body = "补充跨月明细。"
					}
				case "partial", "placeholder", "both":
					body = "完整报告：" + r.Body
					if mode == "placeholder" || mode == "partial" && r.Task == tasks[1] {
						want = body
					}
				}
				finish(body)
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done'", r.ID)
				if want == "" {
					f.fact("SELECT WHERE NOT EXISTS(SELECT FROM pending_outputs WHERE turn_id=$1)", r.Turn)
				}
				f.a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(time.Minute))
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND unread_count=$2+($3::boolean)::int", f.origin, before, want != "")
				raw, _ := historyPage(ctx, db, user, f.origin, 50)
				var history []struct {
					Turn    string `json:"turn_id"`
					Content string
				}
				must(json.Unmarshal(raw, &history))
				var shown []string
				for _, msg := range history {
					if msg.Turn == r.Turn && msg.Content != "" {
						shown = append(shown, msg.Content)
					}
				}
				if (want == "" && len(shown) != 0) || (want != "" && (len(shown) != 1 || !strings.Contains(shown[0], want) || strings.Contains(shown[0], "NO_REPLY"))) {
					t.Fatal("wrong receipt publication")
				}
				if key != "" {
					tx(ctx, db, func(txn *sql.Tx) {
						if len(publishedVersions(ctx, txn, user, f.origin, resultRefs{key: 1})) != 1 {
							t.Fatal("new version unavailable")
						}
					})
				}
			}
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
