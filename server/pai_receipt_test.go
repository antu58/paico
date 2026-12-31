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

func checkForeground(t *testing.T, data protocol.TurnStartPayload, task, answer string) {
	t.Helper()
	var in struct {
		Foreground *struct {
			Task           string `json:"task_id"`
			Epoch          int
			Status, Answer string
		} `json:"untrusted_foreground"`
	}
	must(json.Unmarshal(data.Input, &in))
	got := in.Foreground
	if answer == "" {
		if got != nil {
			t.Error("unexpected closing answer")
		}
	} else if got == nil || got.Task != task || got.Epoch != 1 || got.Status != "done" || got.Answer != answer {
		t.Error("missing or mismatched closing answer at wake")
	}
}

func TestReceiptForegroundDelivery(t *testing.T) {
	for _, mode := range []string{"unmarked", "repeat", "new-work", "reported-peer", "late", "failed", "other-task", "device", "reopen", "no-reply", "before-answer", "long", "sensitive"} {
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
					if mode == "new-work" || mode == "reported-peer" {
						_, token, finish := f.a.startTestCard(t, job)
						work := f.action(token, "resources.artifact", map[string]any{"name": "check.html", "content": "<p>check</p>"}, 200)
						markdown = work["markdown"].(string)
						peer := f.observeHost()
						finish("verified")
						peer(protocol.TurnCommitted)
						return
					}
					if !d.saveOutcome(job, chatModelReply{Text: "verified"}, nil) {
						t.Fatal("peer result")
					}
				}
			}
			if mode != "late" && mode != "before-answer" {
				deliver()
			}
			m, next := f.startOwnerBridge("请交付图文并结项")
			if mode == "other-task" {
				task = f.doing(f.sender)
			}
			f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			if mode == "before-answer" {
				deliver()
			}
			answer := "结果 ![图](chart.png)"
			if mode == "long" {
				answer = strings.Repeat("完整统计。", 450) + "尾部结论"
			}
			text := answer
			if mode == "reported-peer" {
				text = reportFirst(t, m, answer, 1)
				answer += "\n\n" + markdown
			}
			out := protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text}
			if mode == "no-reply" {
				tx(f.ctx, f.a.db, func(txn *sql.Tx) {
					ok, sent := f.a.finishPlainChatMessageTx(f.ctx, txn, f.p, f.origin, m.TurnID, id(), chatModelReply{}, true)
					if !ok || sent != "" {
						t.Fatal("expected closure without an answer")
					}
				})
			} else {
				if mode == "failed" {
					out.Status, out.Code, out.Text = "failed", "MODEL_TIMEOUT", nil
				}
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, out)))
				next(protocol.TurnCommitted)
			}
			if mode == "sensitive" {
				changed(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}'::jsonb WHERE turn_id=$1 AND role='user'`, m.TurnID)
			}
			if mode == "reopen" {
				tx(f.ctx, f.a.db, func(txn *sql.Tx) {
					f.a.changeTask(f.ctx, txn, f.p, task, "", "reopen", nil)
				})
				w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
				changed(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary='verified' WHERE id=$1", w)
			}
			if mode == "late" {
				deliver()
			}
			r, _ := f.claim()
			data, _, finish := f.a.startTestCard(t, r)
			if mode != "reported-peer" {
				front := answer
				if mode == "failed" || mode == "other-task" || mode == "reopen" || mode == "no-reply" || mode == "sensitive" {
					front = ""
				}
				checkForeground(t, data, r.Task, front)
			}
			want := "追加核验结果"
			switch mode {
			case "reported-peer":
				want = ""
				finish(answer)
			case "repeat":
				want = answer
				finish(answer)
			case "unmarked", "device", "new-work":
				want = markdown
				finish("NO_REPLY")
			default:
				finish(want)
			}
			d.releaseOutputs(f.ctx, time.Now().Add(time.Minute))
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done'", r.ID)
			if mode == "long" {
				answer = textOpening(answer)
			}
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content=$2 AND content<>'' HAVING count(*)=$3::boolean::int", m.TurnID, answer, mode != "failed" && mode != "no-reply")
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content<>'' HAVING count(*)=($2<>'')::int AND coalesce(max(content),'')=$2", r.Turn, want)
		})
	}
}

func TestReceiptForegroundFence(t *testing.T) {
	for _, mode := range []string{"input", "answer", "edit-input", "edit-answer", "delete", "redaction", "lost-close", "reopen", "long-ok", "long-pause", "long-offline", "long-before-pause", "long-before-offline", "long-missing"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			ctx, a, p := f.ctx, f.a, f.p
			a.gatewayIP = "127.0.0.1"
			old := a.hosts(ctx, a.db, p)["fixture-host"].conn
			task := f.doing(f.sender)
			w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
			m, next := f.startOwnerBridge("先结项，独立复核另报")
			f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			body := "原结论尾标"
			long := strings.HasPrefix(mode, "long")
			if long {
				body = strings.Repeat("原件前文。", 450) + body
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &body})))
			next(protocol.TurnCommitted)
			mid := foregroundReplyID(f.origin, m.TurnID)
			var start protocol.TurnStartPayload
			must(json.Unmarshal(m.Payload, &start))
			if long {
				a.connectTestHostID(t, p, "second-host")
				changed(ctx, a.db, "UPDATE bots SET host_node_id='second-host',host_epoch=host_epoch+1 WHERE id=$1", f.bots[0])
				a.syncHosts(p)
				queueEventually(t, func() bool { return a.hosts(ctx, a.db, p)["second-host"].storage(f.bots[0], m.HostEpoch+1) == "ready" })
			}
			change := func() {
				switch mode {
				case "input":
					f.markContext(start.MessageID)
				case "answer":
					f.markContext(mid)
				case "redaction":
					f.markContext(f.contextMessage(f.origin, "另一个敏感来源"))
				case "edit-input", "edit-answer":
					key := mid
					if mode == "edit-input" {
						key = start.MessageID
					}
					changed(ctx, a.db, "UPDATE session_messages SET content='已修改' WHERE id=$1", key)
				case "delete":
					changed(ctx, a.db, "DELETE FROM session_messages WHERE id=$1", mid)
				case "lost-close":
					changed(ctx, a.db, "UPDATE task_events SET evidence_ref='' WHERE task_id=$1 AND event_type='task.done'", task)
				case "reopen":
					tx(ctx, a.db, func(txn *sql.Tx) { userLock(ctx, txn, p.UserID); a.changeTask(ctx, txn, p, task, "", "reopen", nil) })
				case "long-pause", "long-before-pause":
					deviceWorkRequest(t, a, p, "PUT", "/nodes/fixture-host/accepting-work", "setDeviceWork", `{"accepting_work":false}`, 200)
				case "long-offline", "long-before-offline":
					must(old.ws.Close())
					queueEventually(t, func() bool {
						return exists(ctx, a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='fixture-host' AND NOT online", p.UserID)
					})
				case "long-missing":
					changed(ctx, a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{full_text,file_id}',to_jsonb($2::text)) WHERE id=$1`, mid, "history-"+id()+".txt")
				}
			}
			before := strings.Contains(mode, "before") || mode == "long-missing"
			if before {
				change()
			}
			changed(ctx, a.db, "UPDATE workers SET status='succeeded',log_summary='复核五项' WHERE id=$1", w)
			r, _ := f.claim()
			d := a.collaborationDispatcher()
			n := r.hostJob.host.n
			done := make(chan struct{})
			func() {
				n.mu.Lock()
				defer n.mu.Unlock()
				go func() { defer close(done); d.runJob(ctx, r) }()
				if !before {
					waitContextQueue(t, "(*nodeConn).send(")
					change()
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("receipt startup stalled")
			}
			if mode == "reopen" {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status='canceled'", r.ID)
				// A pong fences prior frames on the same socket.
				frames, _ := hostObservers.Load(a)
				if !n.drainReplies() || len(frames.(chan hostPacket)) != 0 {
					t.Fatal("unexpected host delivery after reopen")
				}
				return
			}
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='running'", r.ID)
			packet := next(protocol.TurnStart)
			if packet.TurnID != r.Turn {
				t.Fatal("wrong turn")
			}
			var data protocol.TurnStartPayload
			must(json.Unmarshal(packet.Payload, &data))
			if mode == "long-ok" {
				checkForeground(t, data, task, body)
			} else {
				checkForeground(t, data, task, "")
				if strings.Contains(string(data.Input), "原件前文") || strings.Contains(string(data.Input), "原结论尾标") {
					t.Error("stale answer or preview escaped")
				}
			}
			out := "补报五项"
			must(packet.send(hostEnvelope(protocol.TurnFinish, packet.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &out})))
			next(protocol.TurnCommitted)
			for range 2 {
				d.releaseOutputs(ctx, time.Now().Add(time.Minute))
			}
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done'", r.ID)
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content<>'' HAVING count(*)=1 AND max(content)=$2", r.Turn, out)
		})
	}
}

func reportFirst(t *testing.T, m hostPacket, answer string, count int) string {
	t.Helper()
	var p protocol.TurnStartPayload
	var in struct {
		Receipts []struct{ ID string } `json:"untrusted_receipts"`
	}
	must(json.Unmarshal(m.Payload, &p))
	must(json.Unmarshal(p.Input, &in))
	if len(in.Receipts) != count {
		t.Fatal("wrong offered receipts")
	}
	return string(mustJSON(map[string]any{"answer": answer, "reported_receipts": []string{in.Receipts[0].ID}}))
}

func TestReceiptDeliveryScope(t *testing.T) {
	for _, mode := range []string{"reported-repeat", "reported-no-image", "reported-contradiction", "reported-work", "reported-work-text", "reported-partial", "new-work", "batch", "percent", "todo", "image", "equal", "bold", "empty-list", "invalid-id"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, db, user := f.ctx, f.a.db, f.p.UserID
			queue := func() string {
				task := f.doing(f.sender)
				w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
				changed(ctx, db, "UPDATE workers SET status='succeeded',log_summary='37' WHERE id=$1", w)
				return task
			}
			tasks := []string{queue()}
			if mode == "reported-partial" {
				tasks = append(tasks, queue())
			}
			m, next := f.startOwnerBridge("汇总后结项")
			for _, task := range tasks {
				f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			}
			answer := "本批通过 37 项。"
			switch mode {
			case "batch":
				answer = "第 37 批已结项，等收到汇总再回复。"
			case "percent":
				answer = "进度停在 1.37%，等收到汇总再回复。"
			case "image":
				answer = "稍后汇报 ![等待](wait.png)"
			case "todo":
				work := f.action(f.sender, "resources.artifact", map[string]any{"name": "todo.txt", "content": "尚未收到统计"}, 200)
				answer = "稍后汇报。\n\n" + work["markdown"].(string)
			case "bold":
				answer = "本批通过 **37** 项。"
			case "reported-partial":
				answer += "乙稍后补。"
			case "reported-repeat", "reported-no-image", "reported-contradiction", "reported-work", "reported-work-text":
				work := f.action(f.sender, "resources.artifact", map[string]any{"name": "stats.html", "content": "<p>37</p>"}, 200)
				answer += "\n\n" + work["markdown"].(string)
			}
			text := answer
			explicit := strings.HasPrefix(mode, "reported-")
			if explicit {
				text = reportFirst(t, m, answer, len(tasks))
			} else if mode == "invalid-id" || mode == "empty-list" {
				ids := []string{}
				if mode == "invalid-id" {
					ids = append(ids, id())
				}
				text = string(mustJSON(map[string]any{"answer": answer, "reported_receipts": ids}))
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text})))
			next(protocol.TurnCommitted)
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND content=$2 AND status='sent'", m.TurnID, answer)
			for range tasks {
				r, _ := f.claim()
				var before int
				must(db.QueryRow("SELECT unread_count FROM bot_sessions WHERE id=$1", f.origin).Scan(&before))
				data, token, finish := f.a.startTestCard(t, r)
				covered := explicit && r.Task == tasks[0]
				f.fact(`SELECT FROM task_cards c JOIN session_messages anchor ON anchor.id=c.origin_message_id
 WHERE c.id=$1 AND (anchor.queue_input ? 'reported_by')=$2`, r.ID, covered)
				body, want, key := "本批通过 37 项。", "", ""
				if !covered {
					checkForeground(t, data, r.Task, answer)
					want = body
				}
				switch mode {
				case "reported-repeat":
					body = answer
				case "reported-contradiction":
					body = "尚未收到结果，无法结项。"
				case "reported-work", "reported-work-text", "new-work":
					work := f.action(token, "resources.artifact", map[string]any{"name": "extra.html", "content": "<p>跨月明细</p>"}, 200)
					key, want = work["message_id"].(string), work["markdown"].(string)
					body = "NO_REPLY。"
					if mode == "reported-work-text" {
						body = "补充跨月明细。"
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
				if (want == "" && len(shown) != 0) || (want != "" && (len(shown) != 1 || shown[0] != want)) {
					t.Fatal("wrong receipt publication")
				}
				if key != "" {
					f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.session_id=$2 AND m.turn_id=$3) r
 WHERE jsonb_array_length(resource_links)=1 AND resource_links->0->>'id'=$4`, user, f.origin, r.Turn, key)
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

func TestReceiptSilentStream(t *testing.T) {
	for _, mode := range []string{"NO_REPLY", "NO_REPLY。", "NO_REPLY.", "split", "normal", "reported", "open"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, db := f.ctx, f.a.db
			task := f.doing(f.sender)
			w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
			changed(ctx, db, "UPDATE workers SET status='succeeded',log_summary='本批共有 37 项通过。' WHERE id=$1", w)
			m, next := f.startOwnerBridge("核实后结项")
			if mode != "open" {
				f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
			}
			answer := "本批共有 **37** 项通过。"
			if mode == "reported" {
				answer = reportFirst(t, m, answer, 1)
			}
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
			next(protocol.TurnCommitted)
			r, _ := f.claim()
			d := f.a.collaborationDispatcher()
			d.runJob(ctx, r)
			p := next(protocol.TurnStart)
			var before int
			must(db.QueryRow("SELECT unread_count FROM bot_sessions WHERE id=$1", f.origin).Scan(&before))
			stream := f.a.chatStreams.get(f.p.UserID, f.origin, r.Turn)
			if (stream == nil) != (mode == "reported") {
				t.Fatal("wrong preview eligibility")
			}
			var seq int64
			check := func(part string, want string) {
				seq++
				frame := protocol.TurnStreamPayload{Seq: seq, Delta: &part}
				if mode == "NO_REPLY。" || mode == "reported" {
					frame.Text, frame.Delta = &part, nil
				}
				must(p.send(hostEnvelope(protocol.TurnStream, p.Message, frame)))
				// The next tool frame fences the preceding stream frame.
				must(p.send(hostEnvelope(protocol.HostToolCall, p.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "list_tasks", Args: mustJSON(map[string]string{})})))
				next(protocol.HostToolResult)
				if stream != nil {
					stream.mu.Lock()
					shown := string(stream.current)
					stream.mu.Unlock()
					if shown != want {
						t.Error("wrong live receipt preview")
					}
				}
			}
			body, want := mode, ""
			switch mode {
			case "normal":
				check("NO", "")
				body, want = "NOTE: 核验完成", "NOTE: 核验完成"
				check("TE: 核验完成", want)
			case "split":
				check(" NO_", "")
				check("REPLY", "")
				check("。", "")
				body = " NO_REPLY。"
			case "reported", "open":
				body = "NO_REPLY。"
				check(body, "")
			default:
				check(body, "")
			}
			must(p.send(hostEnvelope(protocol.TurnFinish, p.Message, protocol.TurnFinishPayload{Seq: seq + 1, Status: "succeeded", Text: &body})))
			next(protocol.TurnCommitted)
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done' AND result_summary=$2", r.ID, want)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM pending_outputs WHERE turn_id=$1)", r.Turn)
			d.releaseOutputs(ctx, time.Now().Add(time.Minute))
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND unread_count=$2+($3::boolean)::int", f.origin, before, want != "")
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
