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
			var got strings.Builder
			for {
				page := f.action(token, "tasks.read_report", read, 200)
				got.WriteString(page["untrusted_attachment"].(string))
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
			finish("核对完毕")
			f.action(f.cap(f.p, job.Bot, job.Session, id()), "tasks.read_report", read, 404)
		})
	}
}

func TestDeviceDocument(t *testing.T) {
	f := startImageTurn(t)
	body := strings.Repeat("a", 2190) + "device-tail"
	ref := f.work("brief.html", body)
	args := map[string]any{"to": "device:fixture-host", "description": "核对", "attachments": []string{ref, f.source}}
	if r := f.invoke(digest(id()), "dispatch_worker", args); !r.OK {
		t.Fatal(r.Code)
	}
	job := f.next("dispatch").Job
	if !strings.Contains(job.Task, body) || len(job.Images) != 1 {
		t.Fatal("device missing text or image")
	}
	f.fact(`SELECT FROM workers w JOIN task_cards c USING(user_id,id) WHERE w.id=$1 AND w.task='核对' AND c.attachments::text NOT LIKE '%device-tail%' AND jsonb_array_length(c.attachments)=2`, job.ID)
}
