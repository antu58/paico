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
			body := strings.Repeat("清单😀\n", 2200) + "末行暗号7"
			var ref string
			if kind == "file" {
				ref = f.uploadDocument("list.txt", body)
			} else {
				ref = f.work("list.md", body)
			}
			args["description"], args["attachments"] = "核对清单", []string{ref}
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
				got.WriteString(page["untrusted_pai_output"].(string))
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

func TestDeviceDocument(t *testing.T) {
	f := startImageTurn(t)
	body := strings.Repeat("a", 2190) + "device-tail"
	ref := f.work("brief.html", body)
	args := map[string]any{"to": "device:fixture-host", "description": "核对", "attachments": []string{ref, f.source}}
	must(f.packet.send(hostEnvelope(protocol.HostToolCall, f.packet.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(args)})))
	job := f.next("dispatch").Job
	f.next(protocol.HostToolResult)
	f.finish()
	if !strings.Contains(job.Task, body) || len(job.Images) != 1 {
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
	for _, body := range []string{"%PDF-1.7\nnot plain text", strings.Repeat("a", 600) + "\x00", strings.Repeat("a", protocol.ResourceChunk+1)} {
		f := startImageTurn(t)
		ref := f.uploadDocument("fake.txt", body)
		if f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:fixture-host", "description": "check", "attachments": []string{ref}}).OK {
			t.Fatal("invalid device document accepted")
		}
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
		f.finish()
	}
}

func TestCardDocumentScope(t *testing.T) {
	f := startImageTurn(t)
	ref := f.work("source.txt", "private document")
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
