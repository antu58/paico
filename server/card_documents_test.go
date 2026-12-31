package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func (f *imageTurn) work(name, body string) string {
	f.t.Helper()
	r := f.invoke(digest(id()), "publish_artifact", map[string]any{"name": name, "content": body})
	if !r.OK {
		f.t.Fatal(r.Code)
	}
	var result struct {
		ID string `json:"message_id"`
	}
	must(json.Unmarshal(r.Result, &result))
	return result.ID
}

func (f *imageTurn) uploadDocument(name, body string) string {
	f.finish()
	api := foregroundTestAPI{f.t, f.a, f.p, f.bots[0], f.origin}
	key := api.upload(name, body)
	api.send("核对附件", "queue", []string{key}, 202)
	f.packet = f.next(protocol.TurnStart)
	return key
}

func TestContextTextAttachments(t *testing.T) {
	f := startImageTurn(t)
	f.finish()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	image := api.upload("V.png", string(f.picture))
	body := strings.Repeat("文", 205) + "\n\f\n" + strings.Repeat("画", 410) + "\n\f\n末页暗纹🌱"
	doc := api.upload("guide.txt", body)
	fake := api.upload("fake.md", strings.Repeat("a", 600)+"\x00")
	mid := api.send("核对附件", "queue", []string{image, doc, fake}, 202)["message_id"]
	f.packet = f.next(protocol.TurnStart)
	f.finish()
	read := map[string]any{"message_id": mid}
	f.origin = f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Other")
	f.packet, f.next = f.startOwnerTurn("不同话题")
	if f.invoke(digest(id()), "read_context", read).OK {
		t.Fatal("attachment visible across topics")
	}
	f.finish()
	f.origin = api.session
	f.packet, f.next = f.startOwnerTurn("转交上一轮附件")
	other := f.p
	other.UserID = id()
	f.action(f.cap(other, f.bots[0], f.origin, f.turn), "context.read", read, 403)
	page := f.invoke(digest(id()), "read_context", read)
	var result struct {
		Images []map[string]string
		Docs   []map[string]any `json:"text_attachments"`
	}
	must(json.Unmarshal(page.Result, &result))
	if !page.OK || strings.Contains(string(page.Result), "末页暗纹") || len(result.Images) != 1 || result.Images[0]["attachment_id"] != image || len(result.Docs) != 1 {
		t.Fatal("missing mixed attachment IDs or exposed binary")
	}
	d := result.Docs[0]
	if len(d) != 4 || d["attachment_id"] != doc || d["filename"] != "guide.txt" || d["mime_type"] != "text/plain" || d["size_bytes"] != float64(len(body)) {
		t.Fatal("unexpected text metadata")
	}
	send := map[string]any{"to": "pai:" + f.bots[1], "description": "核对末页", "attachments": []any{image, d["attachment_id"]}}
	if r := f.invoke(digest(id()), "send_to_bot", send); !r.OK {
		t.Fatal(r.Code)
	}
	f.finish()
	j, _ := f.claim()
	_, token, finish := f.a.startTestCard(t, j)
	args := map[string]any{"task_id": j.Task, "report_id": "attachment-" + doc}
	f.action(f.cap(f.p, f.bots[2], j.Session, j.Turn), "tasks.read_report", args, 403)
	if f.action(token, "tasks.read_report", args, 200)["untrusted_pai_output"] != body {
		t.Fatal("lost page break or last page")
	}
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, mid)
	f.action(token, "tasks.read_report", args, 403)
	finish("已撤销")
	f.packet, f.next = f.startOwnerTurn("再看一次")
	if f.invoke(digest(id()), "read_context", read).OK || f.invoke(digest(id()), "send_to_bot", send).OK {
		t.Fatal("sensitive message still visible")
	}
	f.finish()
}

func TestCardDocument(t *testing.T) {
	for _, kind := range []string{"work", "file", "cross-host"} {
		t.Run(kind, func(t *testing.T) {
			f := startImageTurn(t)
			a, ctx, target := f.a, f.ctx, f.bots[1]
			if kind == "cross-host" {
				exec(ctx, a.db, "UPDATE bots SET host_node_id='macbook',host_epoch=host_epoch+1 WHERE id=$1", target)
				a.syncHosts(f.p)
				queueEventually(t, func() bool {
					return a.hosts(ctx, a.db, f.p)["macbook"].storage(target, f.packet.HostEpoch+1) == "ready"
				})
			}
			args := map[string]any{"to": "pai:" + target, "description": strings.Repeat("文", 2197)}
			if f.invoke(digest(id()), "send_to_bot", args).OK {
				t.Fatal("oversize sent")
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards)")
			body := strings.Repeat("清单😀\n", 2200) + "\n\f\n末行暗号7"
			var ref string
			if kind == "file" {
				ref = f.uploadDocument("list.txt", body)
			} else {
				ref = f.work("list.md", body)
			}
			args["description"], args["attachments"] = "核对清单", []string{ref}
			if kind == "work" {
				args["attachments"] = []string{f.source, ref}
			}
			op := digest(id())
			for range 2 {
				r := f.invoke(op, "send_to_bot", args)
				if !r.OK || strings.Contains(string(r.Result), "approval_required") != (kind == "cross-host") {
					t.Fatal("short delegation", r.Code)
				}
			}
			if kind != "file" && !f.invoke(digest(id()), "publish_artifact", map[string]any{"name": "new.txt", "content": "changed", "message_id": ref, "expected_version": 1}).OK {
				t.Fatal("revise")
			}
			f.finish()
			if kind == "cross-host" {
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE kind='request')")
				f.allow(f.origin)
			}
			job, _ := f.claim()
			data, token, finish := a.startTestCard(t, job)
			f.packet = f.next(protocol.TurnStart)
			if kind == "work" {
				f.fact(`SELECT FROM task_cards WHERE id=$1 AND jsonb_array_length(attachments)=2 AND attachments @> '[{"document":true,"managed_copy":true}]'`, job.ID)
			}
			var payload struct {
				Docs []struct {
					Action string         `json:"action"`
					Input  map[string]any `json:"input"`
				} `json:"text_attachments"`
			}
			must(json.Unmarshal(data.Input, &payload))
			if len(payload.Docs) != 1 || payload.Docs[0].Action != "tasks.read_report" || strings.Contains(string(data.Input), "末行暗号") || strings.Contains(string(data.Input), f.peer.state) {
				t.Fatal("missing scoped read action or leaked source")
			}
			read := payload.Docs[0].Input
			read["task_id"] = id()
			f.action(token, "tasks.read_report", read, 404)
			read["task_id"] = job.Task
			wrong := map[string]any{"task_id": job.Task, "report_id": "attachment-" + id()}
			f.action(token, "tasks.read_report", wrong, 404)
			var got strings.Builder
			for {
				out := f.invoke(digest(id()), "list_tasks", read)
				if !out.OK {
					t.Fatal("host could not read", out.Code)
				}
				var page map[string]any
				must(json.Unmarshal(out.Result, &page))
				part := page["untrusted_pai_output"].(string)
				if len(part) == 0 || len(part) > 16<<10 {
					t.Fatal("invalid report page size")
				}
				got.WriteString(part)
				if page["next_offset"] == nil {
					break
				}
				read["offset"] = page["next_offset"]
			}
			if got.String() != body {
				t.Fatal("wrong document version or tail")
			}
			f.fact(`SELECT FROM task_cards WHERE id=$1 AND description='核对清单' AND attachments->0->>'ref'=$2 AND attachments::text NOT LIKE '%末行暗号%'`, job.ID, ref)
			if kind == "file" {
				exec(ctx, a.db, "UPDATE session_attachments SET deleting=true WHERE id=$1", ref)
				f.action(token, "tasks.read_report", read, 403)
			}
			if kind == "work" {
				exec(ctx, a.db, "UPDATE session_messages SET interrupted=true WHERE id=$1", ref)
				f.action(token, "tasks.read_report", read, 404)
			}
			finish("核对完毕")
			f.action(token, "tasks.read_report", read, 403)
		})
	}
}

func TestCardDocumentClear(t *testing.T) {
	f := newCollaborationFixture(t)
	a, p, ctx := f.a, f.p, f.ctx
	a.gatewayIP = "127.0.0.1"
	frame, next := f.startOwnerBridge("delegate the checklist")
	body := strings.Repeat(strings.Repeat("x", 103)+"\n", 21) + "last-line-007"
	send := map[string]any{"to": "pai:" + f.bots[1], "description": body, "need_callback": false}
	f.action(f.sender, "cards.send", send, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards) AND NOT EXISTS(SELECT FROM items)")
	ref := f.action(f.sender, "resources.artifact", map[string]any{"name": "list.txt", "content": body}, 200)["message_id"].(string)
	src := loadResource(ctx, a.db, p, ref).Artifacts[1]
	send["description"], send["attachments"] = "count lines and verify the last line", []string{ref}
	f.action(f.sender, "cards.send", send, 202)
	reply := "sent"
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &reply})))
	next(protocol.TurnCommitted)
	j, _ := f.claim()
	_, token, finish := a.startTestCard(t, j)
	read := map[string]any{"report_id": "attachment-" + ref, "task_id": j.Task}
	if f.action(token, "tasks.read_report", read, 200)["untrusted_pai_output"] != body {
		t.Fatal("wrong checklist")
	}
	finish("verified")
	exec(ctx, a.db, "UPDATE items SET status='done' WHERE id=$1", j.Task)
	for _, s := range []string{f.origin, j.Session} {
		callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+s+"/history?version="+historyVersion(ctx, a.db, p.UserID, s), "clearSessionHistory", "", false, 200)
	}
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id IN ($1,$2)) AND NOT EXISTS(SELECT FROM host_bot_cleanup) AND NOT EXISTS(SELECT FROM chat_uploads) AND NOT EXISTS(SELECT FROM task_cards WHERE attachments::text LIKE '%last-line-007%')`, f.origin, j.Session)
	if size, ok := a.cacheRPC(ctx, p.UserID, src.Bot, src.Session, src.Node, src.Cache, "session_cache_size"); !ok || size != 0 {
		t.Fatal("source directory not reclaimed")
	}
}

func TestDeviceDocument(t *testing.T) {
	f := startImageTurn(t)
	body := strings.Repeat("界😀", 5500) + "\n\f\ndevice-tail"
	ref := f.work("brief.html", body)
	args := map[string]any{"to": "device:fixture-host", "description": "核对", "attachments": []string{ref, f.source}}
	must(f.packet.send(hostEnvelope(protocol.HostToolCall, f.packet.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(args)})))
	job := f.next("dispatch").Job
	f.next(protocol.HostToolResult)
	f.finish()
	if !strings.Contains(job.Task, string(mustJSON(body))) || len(job.Images) != 1 {
		t.Fatal("device missing text or image")
	}
	f.fact(`SELECT FROM workers w JOIN task_cards c USING(user_id,id) WHERE w.id=$1 AND w.task='核对' AND c.attachments::text NOT LIKE '%device-tail%' AND jsonb_array_length(c.attachments)=2`, job.ID)
	node := f.a.hosts(f.ctx, f.a.db, f.p)[job.NodeID].conn
	q := protocol.WorkerQuestionPayload{Kind: "decision", Title: "选择", Summary: "继续？", Options: []protocol.WorkerOption{{ID: "retry", Label: "继续"}, {ID: "cancel", Label: "取消"}}}
	if !f.a.workerQuestion(f.ctx, f.p.UserID, job.NodeID, node.generation, job.ID, "", true, &q) {
		t.Fatal("question missing")
	}
	var qid string
	must(f.a.db.QueryRow("SELECT pending_question_id FROM workers WHERE id=$1", job.ID).Scan(&qid))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.answerWorkerDecision, "POST", f.origin, decisionInput(f.a.db, f.origin, string(mustJSON(map[string]string{"worker_id": job.ID, "question_id": qid, "option_id": "retry"}))), "", 200)
	resumed := f.next(protocol.WorkerResume).Job
	if resumed.Task != job.Task || len(resumed.Images) != 1 {
		t.Fatal("resume lost document or image")
	}
	f.fact(`SELECT FROM worker_commands WHERE worker_id=$1 AND payload::text NOT LIKE '%device-tail%'`, job.ID)
}

func TestDeviceDocumentLimits(t *testing.T) {
	t.Run("aggregate before consent", func(t *testing.T) {
		f := startImageTurn(t)
		files := []string{f.work("first.txt", strings.Repeat("x", protocol.ResourceChunk/2)), f.work("second.md", strings.Repeat("y", protocol.ResourceChunk/2+1))}
		if out := f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:macbook", "description": "check", "attachments": files}); out.OK || out.Code != "TOOL_INPUT_TOO_LARGE" {
			t.Fatal("missing budget rejection", out.Code)
		}
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions) AND NOT EXISTS(SELECT FROM workers)")
		f.finish()
	})
	t.Run("disguised work", func(t *testing.T) {
		f := startImageTurn(t)
		ref := f.work("list.txt", "%PDF-1.7\nnot plain text")
		if f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:fixture-host", "description": "check", "attachments": []string{ref}}).OK {
			t.Fatal("disguised document sent")
		}
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
		f.finish()
	})
	for _, body := range []string{"%PDF-1.7\nnot plain text", strings.Repeat("a", 600) + "\x00", strings.Repeat("a", 600) + "\xff", strings.Repeat("a", protocol.ResourceChunk+1)} {
		f := startImageTurn(t)
		ref := f.uploadDocument("fake.txt", body)
		if f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:fixture-host", "description": "check", "attachments": []string{ref}}).OK {
			t.Fatal("invalid device document accepted")
		}
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
		f.finish()
	}
}

func TestTemporaryPaiDelegation(t *testing.T) {
	f := startImageTurn(t)
	exec(f.ctx, f.a.db, `UPDATE bots SET setup_hash='temporary:'||id,name=CASE WHEN id=$2 THEN 'L1复核派' ELSE name END WHERE user_id=$1`, f.p.UserID, f.bots[1])
	found := f.invoke(digest(id()), "lookup_bots", map[string]any{"query": "复核"})
	if !found.OK || !strings.Contains(string(found.Result), f.bots[1]) {
		t.Fatal("missing temporary peer", found.Code)
	}
	args := map[string]any{"to": "pai:L1复核派", "description": "请独立复核"}
	// resources.files returns a message_id, but it is not a portable document.
	file := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'assistant',$3,'','{"resource_card":{"kind":"files"}}')`, file, f.origin, f.turn)
	args["attachments"] = []string{file}
	if bad := f.invoke(digest(id()), "send_to_bot", args); bad.Code != "invalid_arguments" || !strings.Contains(string(bad.Result), "resources.files") {
		t.Fatalf("no corrective hint: %s", bad.Code)
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE from_bot_id=$1)", f.bots[0])
	delete(args, "attachments")
	r := f.invoke(digest(id()), "send_to_bot", args)
	if !r.OK {
		t.Fatal("same host handoff", r.Code)
	}
	args["to"] = "pai:" + f.bots[2]
	if !f.invoke(digest(id()), "send_to_bot", args).OK {
		t.Fatal("handoff by ID")
	}
	args["to"] = "pai:" + id()
	if f.invoke(digest(id()), "send_to_bot", args).OK {
		t.Fatal("unowned peer")
	}
	f.finish()
	f.fact(`SELECT FROM task_cards WHERE from_bot_id=$1 AND to_bot_id IN ($2,$3) HAVING count(*)=2`, f.bots[0], f.bots[1], f.bots[2])
}

func TestCardDocumentScope(t *testing.T) {
	f := startImageTurn(t)
	const body = "private document\n\f\n末页"
	ref := f.work("guide.txt", body)
	f.finish()
	source := f.origin
	f.origin = f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Other")
	f.packet, f.next = f.startOwnerTurn("different topic")
	args := map[string]any{"to": "pai:" + f.bots[1], "description": "check", "attachments": []string{ref}}
	if f.invoke(digest(id()), "send_to_bot", args).OK {
		t.Fatal("other topic supplied a work")
	}
	f.finish()
	f.origin = source
	f.packet, f.next = f.startOwnerTurn("send existing")
	if r := f.invoke(digest(id()), "send_to_bot", args); !r.OK {
		t.Fatal("published work", r.Code)
	}
	f.finish()
	j, _ := f.claim()
	_, token, finish := f.a.startTestCard(t, j)
	f.next(protocol.TurnStart)
	if got := f.action(token, "cards.send", map[string]any{"to": "pai:" + f.bots[2], "description": "relay", "attachments": []string{ref}}, 202); got["question_id"] == nil {
		t.Fatal("relay without consent")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE to_bot_id=$1)", f.bots[2])
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_intent_receipts WHERE scope='image-copy')")
	finish("等待确认")
	f.next(protocol.TurnCommitted)
	f.allow(j.Session)
	relay, _ := f.claim()
	if relay.Bot != f.bots[2] {
		t.Fatal("unexpected recipient")
	}
	_, token, finish = f.a.startTestCard(t, relay)
	f.next(protocol.TurnStart)
	if out := f.action(token, "tasks.read_report", map[string]any{"task_id": relay.Task, "report_id": "attachment-" + ref}, 200); out["untrusted_pai_output"] != body {
		t.Fatal("relay missing original")
	}
	if got := f.action(token, "cards.send", map[string]any{"to": "device:fixture-host", "description": "check", "attachments": []string{ref}}, 202); got["question_id"] == nil {
		t.Fatal("device relay without consent")
	}
	finish("等待确认")
	f.next(protocol.TurnCommitted)
	f.allow(relay.Session)
	if job := f.next("dispatch").Job; !strings.Contains(job.Task, string(mustJSON(body))) {
		t.Fatal("device relay lost the last page")
	}
}

func TestDeviceDocumentCrossHost(t *testing.T) {
	f := startImageTurn(t)
	body := strings.Repeat("Z", 2197)
	ref := f.uploadDocument("list.txt", body)
	args := map[string]any{"to": "device:macbook", "description": "check", "attachments": []string{ref}}
	if out := f.invoke(digest(id()), "dispatch_worker", args); !out.OK || !strings.Contains(string(out.Result), "approval_required") {
		t.Fatal("no owner confirmation", out.Code)
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
	f.finish()
	f.allow(f.origin)
	j := f.next("dispatch").Job
	if j.NodeID != "macbook" || !strings.Contains(j.Task, body) || len(j.Images) != 0 {
		t.Fatal("file not delivered to approved host")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM chat_uploads WHERE node_id='macbook')")
}
