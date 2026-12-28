package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

// Only the managed inference executable is scripted. The actual adapter, Kernel
// capability check, WebSocket and Core tool transaction all remain in the loop.
func auditHost(t *testing.T, m hostPacket, next func(string) hostPacket, script string, codes ...string) {
	t.Helper()
	dir := t.TempDir()
	node, err := osexec.LookPath("node")
	must(err)
	adapter, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	must(err)
	exe := filepath.Join(dir, "managed")
	must(os.WriteFile(exe, []byte("#!"+node+"\n"+`
 const {contracts,results,input}=JSON.parse(require('fs').readFileSync(0,'utf8').trim().split('\n').at(-1));
 const call=(tool,args)=>({tool,args});
 const result=(()=>{`+script+`})();
 console.log(JSON.stringify({result:result?JSON.stringify(result):"done"}));
 `), 0700))
	run := func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		cmd := osexec.CommandContext(ctx, node, adapter)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir}
		in, err := cmd.StdinPipe()
		if err != nil {
			return "", err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return "", err
		}
		if err := cmd.Start(); err != nil {
			return "", err
		}
		defer cmd.Wait()
		defer in.Close()
		enc, dec := json.NewEncoder(in), json.NewDecoder(out)
		if err := enc.Encode(map[string]any{"turn": d, "memory": page, "executable": exe}); err != nil {
			return "", err
		}
		for {
			var frame struct {
				protocol.ToolCallPayload
				Type, Text, Code string
			}
			if err := dec.Decode(&frame); err != nil {
				return "", err
			}
			switch frame.Type {
			case "tool":
				v, e := tool(frame.ToolCallPayload)
				if e != nil {
					return "", e
				}
				if frame.Tool == "send_to_bot" && v.OK {
					// Simulate a dropped result and resubmit the identical Host operation.
					v, e = tool(frame.ToolCallPayload)
					if e != nil {
						return "", e
					}
				}
				if err := enc.Encode(v); err != nil {
					return "", err
				}
			case "stream":
				if frame.OperationID == "" {
					stream(frame.Text)
				} else if send := host.StepStream(ctx); send != nil {
					if err := send(frame.OperationID, frame.Text); err != nil {
						return "", err
					}
				}
			case "finish":
				return frame.Text, nil
			default:
				t.Errorf("adapter rejected request: %s", frame.Code)
				return "", os.ErrInvalid
			}
		}
	}
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	k, err := host.NewKernel(t.Context(), dir, "fixture", "user", "fixture-host", m.ConnectionID, host.Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: run}, func(v protocol.Message) error {
		if v.Type == protocol.HostState || v.Type == protocol.TurnReady {
			return nil
		}
		return m.send(v)
	})
	must(err)
	defer k.Close()
	k.Handle(hostEnvelope(protocol.HostSync, m.Message, protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: m.BotID, HostEpoch: m.HostEpoch, SetupAttempt: id()}}}))
	k.Handle(hostEnvelope(protocol.TurnOffer, m.Message, protocol.TurnOfferPayload{TurnEngine: d.TurnEngine, Mode: "internal", Deadline: time.Now().Add(protocol.TurnOfferTimeout)}))
	k.Handle(m.Message)
	for i, code := range codes {
		res := next(protocol.HostToolResult)
		var got protocol.ToolResultPayload
		must(json.Unmarshal(res.Payload, &got))
		if got.OK != (code == "") || got.Code != code || strings.Contains(string(got.Result), "synthetic-private") {
			t.Fatalf("handoff+callback index=%d wantOK=%t gotOK=%t codeMatch=%t private=%t", i, code == "", got.OK, got.Code == code, strings.Contains(string(got.Result), "synthetic-private"))
		}
		k.Handle(res.Message)
	}
	k.Handle(next(protocol.TurnCommitted).Message)
}

func TestAudit866HostHandoff(t *testing.T) {
	start := time.Now()
	t.Logf("handoff+0ms fixture=start procs=%d parallel=%s shuffle=%s", runtime.GOMAXPROCS(0), flag.Lookup("test.parallel").Value, flag.Lookup("test.shuffle").Value)
	t.Cleanup(func() {
		t.Logf("handoff+%dms cleanup=complete failed=%t", time.Since(start).Milliseconds(), t.Failed())
	})
	f := newCollaborationFixture(t)
	f.traceStart = start
	t.Cleanup(func() { f.trace("cleanup=start inUse=%d", f.a.db.Stats().InUse) })
	ctx, db := f.ctx, f.a.db
	target := f.a.createChatSession(ctx, db, f.p, f.bots[1], "visual")
	task := id()
	exec(ctx, db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'target-only',$3,$4,'doing'),($1,$5,'other-marker',$3,$4,'doing')", f.p.UserID, task, f.bots[1], target, id())
	f.trace("step=owner.create-update-delegate-replay")
	m, next := f.startOwnerTurn("handoff")
	attachment := id()
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	exec(ctx, db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'spec.png','image/png',10,'image')`, attachment, f.p.UserID, f.bots[0], f.origin, d.MessageID, id(), id(), id())
	auditHost(t, m, next, fmt.Sprintf(`
 const task_id=results[0]?.result?.id;
 return [call("tasks.create",{title:"parent",status:"doing"}),call("tasks.update",{task_id,summary:"updated"}),
 call("cards.send",{to:"pai:%s",task_id,target_task_id:"%s",description:"review",attachments:["%s"]})][results.length]`, f.bots[1], task, attachment), "", "", "", "")
	f.trace("step=request.unique")
	f.fact("SELECT FROM task_cards WHERE kind='request' HAVING count(*)=1")
	f.trace("step=request.claim")
	j, _ := f.claim()
	session, image, focused, other := j.Session == target, strings.Contains(j.Prompt, attachment), strings.Contains(j.Prompt, "target-only"), strings.Contains(j.Prompt, "other-marker")
	f.trace("route session/image/focused/other want=true/true/true/false got=%t/%t/%t/%t", session, image, focused, other)
	if !session || !image || !focused || other {
		t.Fatal("misrouted")
	}
	f.trace("step=target.finish")
	f.a.collaborationDispatcher().runJob(ctx, j)
	auditHost(t, next(protocol.TurnStart), next, fmt.Sprintf(`const card_id="%s"
return [call("cards.finish",{card_id,status:"done",summary:"accepted"})][results.length]`, j.ID), "")
	f.trace("step=receipt.unique-origin")
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND target_session_id=$2 HAVING count(*)=1", j.ID, f.origin)
	f.trace("step=parent.updated-doing")
	f.fact("SELECT FROM items WHERE id=$1 AND summary='updated' AND status='doing'", j.Task)
	f.trace("step=receipt.claim")
	r, _ := f.claim()
	linked, accepted := r.Collaboration == j.ID, strings.Contains(r.Prompt, "accepted")
	f.trace("receipt linked/accepted want=true/true got=%t/%t", linked, accepted)
	if !linked || !accepted {
		t.Fatal("missing receipt")
	}
	f.trace("step=receipt.grant")
	grant, token, finish := f.a.startTestCard(t, r)
	// startTestCard reads the grant via queuePeers. The original observer
	// also receives that start and must consume its commit before owner.ask.
	receipt := next(protocol.TurnStart)
	if !matchesHost(receipt.Message, r.hostJob.host.frame) {
		t.Fatal("wrong receipt start")
	}
	for _, name := range []string{"create_schedule", "update_schedule", "delete_schedule", "reply_collaboration", "publish_milestone"} {
		allowed := slices.Contains(grant.AllowedTools, name)
		f.trace("grant=%s want=false got=%t", name, allowed)
		if allowed {
			t.Fatal("receipt leaked", name)
		}
		f.tool(token, name, nil, 403)
	}
	f.trace("step=receipt.release")
	finish("ok")
	committed := next(protocol.TurnCommitted)
	if !matchesHost(committed.Message, receipt.Message) {
		t.Fatal("wrong receipt commit")
	}
	var result protocol.TurnCommittedPayload
	if json.Unmarshal(committed.Payload, &result) != nil || result.Status != "succeeded" {
		t.Fatal("invalid receipt commit")
	}
	f.trace("step=owner.ask")
	m, next = f.startOwnerTurn("ask")
	auditHost(t, m, next, fmt.Sprintf(`if(!results.length)return call("cards.send",{to:"owner",task_id:"%s",description:"choice?",options:["A","B"]})`, j.Task), "")
	f.trace("step=decision.pending")
	f.fact("SELECT FROM decisions WHERE session_id=$1 AND task_id=$2 AND status='pending'", f.origin, j.Task)
	f.trace("step=schedule.create-update-list-delete")
	m, next = f.startOwnerTurn("schedule")
	auditHost(t, m, next, `
 const schedule_id=results[0]?.result?.id
 return [call("schedules.create",{schedule_kind:"interval",interval_seconds:43200,content:"audit"}),
 call("schedules.update",{schedule_id,content:"changed"}),call("schedules.list",{}),
 call("schedules.delete",{schedule_id:results[2]?.result?.schedules?.find(x=>x.content==="changed")?.id})][results.length]`, "", "", "", "")
	f.trace("step=schedule.none-enabled")
	f.fact("SELECT WHERE NOT EXISTS (SELECT FROM scheduled_tasks WHERE user_id=$1 AND enabled)", f.p.UserID)
}

func TestAudit866HostToolParity(t *testing.T) {
	f := newCollaborationFixture(t)
	for _, mode := range []string{"ingress", "read_only"} {
		token := f.cap(f.p, f.bots[0], f.origin, f.turn)
		c := f.a.calls[token]
		c.Collaboration = true
		c.WorkspaceWriteMode = "continuation"
		denied := []string{"read_context", "resource_lease", "wait_once", "create_schedule", "update_schedule", "delete_schedule", "reply_collaboration", "publish_milestone"}
		denied = append(denied, "dispatch_worker", "send_to_bot", "create_task", "update_task")
		peer := f
		if mode == "ingress" {
			peer, c = admittedIM(t, botJudged, "limited")
			token = peer.sender
		} else {
			c.Permission = "read_only"
		}
		hints := map[string]any{}
		c.issueTools(hints)
		peer.a.calls[token] = c
		for _, name := range denied {
			if slices.Contains(hints["allowed_tools"].([]string), name) {
				t.Fatalf("%s leaked %s", mode, name)
			}
			peer.tool(token, name, nil, 403)
		}
	}
	other, foreign := id(), id()
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$1)", other)
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,title,status) VALUES($1,$2,'private','doing')", other, foreign)
	m, next := f.startOwnerTurn("refusals")
	// Even when both backends are signed, a forged callback cannot swap targets.
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "ask_task", OperationID: digest(id()), Args: mustJSON(map[string]string{"to": "pai:" + f.bots[1], "description": "invalid"})})))
	var denied protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &denied))
	if denied.OK || denied.Code != "permission_denied" {
		t.Fatal("cross-target callback accepted")
	}
	auditHost(t, m, next, fmt.Sprintf(`
 if(results.length===4 && (results[3].code!=="invalid_arguments" || results[3].result?.reason!=="unknown_field" || results[3].result.message!=="Allowed fields: description, done_means, status, summary, title")) throw Error("validation missing");
 return [call("cards.send",{to:"device:desk",description:"offline"}),
 call("cards.send",{to:"pai:%s",target_task_id:"%s",description:"synthetic-private"}),
 call("cards.send",{to:"pai:%s",description:"loop"}),
 call("tasks.create",{title:"invalid",unexpected:"synthetic-private"})][results.length]`, f.bots[1], foreign, f.bots[0]), "device_offline", "permission_denied", "conflict", "invalid_arguments")
	f.tool(f.sender, "use_action", map[string]any{"action": "tasks.create", "input": map[string]any{"title": "expired"}}, 403)
	f.fact("SELECT WHERE NOT EXISTS (SELECT FROM task_cards) AND NOT EXISTS(SELECT FROM items WHERE user_id=$1) AND NOT EXISTS(SELECT FROM scheduled_tasks)", f.p.UserID)
}

func TestHostResourceDenial(t *testing.T) {
	if resourceDenial(apiError{message: "ACCESS_REVOKED: resource unavailable"}) != "device_access_revoked" || resourceDenial(apiError{message: "ACCESS_REVOKED: synthetic-private"}) != "authorization" {
		t.Fatal("unsafe device error classification")
	}
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("resource denial")
	var logs strings.Builder
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	args := map[string]any{"device": "missing-device", "title": "synthetic-private", "paths": []string{"/synthetic-private/file.txt"}}
	for _, tool := range []string{"reference_files", "propose_transfer"} {
		if tool == "propose_transfer" {
			args["device"], args["target"], args["operation"] = "desk", "missing-target", "copy"
		}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: tool, OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		if out.Code != "permission_denied" || !strings.Contains(logs.String(), "event=host_tool tool="+tool+" code=permission_denied reason=device_unavailable\n") || strings.Contains(logs.String(), "synthetic-private") {
			t.Fatalf("%s: missing or unsafe denial classification (%s)", tool, out.Code)
		}
	}
}

func TestHostValidation(t *testing.T) {
	for _, tc := range []struct {
		status      int
		raw, reason string
	}{
		{400, "missing title", "invalid_input"},
		{400, "invalid title: expected string", "invalid_input"},
		{422, "invalid canvas reference", "invalid_input"},
		{400, "", "invalid_input"},
		{422, "missing synthetic-private", "invalid_input"},
		{400, "missing title\n/private/example", "invalid_input"},
		{422, strings.Repeat("x", 4096), "invalid_input"},
		{403, "missing title", ""},
		{429, "missing title", ""},
	} {
		var out protocol.ToolResultPayload
		class := hostValidation(&out, apiError{status: tc.status, message: tc.raw})
		if class != tc.reason {
			t.Fatalf("classification %q", class)
		}
		if class == "" {
			if out.Code != "" || out.Result != nil {
				t.Fatal("unrelated status")
			}
			continue
		}
		var result struct{ Reason, Message string }
		if out.Code != "invalid_arguments" || json.Unmarshal(out.Result, &result) != nil || result.Reason != class || len(result.Message) == 0 || len(result.Message) > 160 || strings.ContainsAny(result.Message, "/\n") || strings.Contains(result.Message, "synthetic-private") {
			t.Fatal("unsafe validation result")
		}
	}
	defer func() {
		e, ok := recover().(apiError)
		var out protocol.ToolResultPayload
		if !ok || e.status != 422 || hostValidation(&out, e) != "invalid_reference" || strings.Contains(string(out.Result), "synthetic-private") {
			t.Fatal("unsafe canvas reference")
		}
	}()
	parseCanvasBatch(json.RawMessage(`[{"message_id":"synthetic-private","version":1}]`))
}

func TestHostValidationRoutes(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("validation")
	const marker = "synthetic-private"
	const device = "Allowed fields: to, description, task_id, task_code, title, local_path, engine, provider, model, thinking, need_callback, secret_refs, attachments"
	const owner = "Allowed fields: to, description, task_id, task_code, expected_version, options, need_callback, recommended"
	const pai = "Allowed fields: to, description, task_id, task_code, title, target_task_id, need_callback, attachments"
	for _, tc := range []struct{ tool, args, reason, field string }{
		{"ask_task", `{"to":"owner","description":"test","title":"synthetic-private"}`, "forbidden_field", owner},
		{"ask_task", `{"to":"owner","description":"test","options":[{"label":"synthetic-private"}]}`, "invalid_field", "options[0]"},
		{"ask_task", `{"to":"owner","description":"test","recommended":"synthetic-private"}`, "invalid_field", "recommended"},
		{"ask_task", `{"to":"owner","description":"test","options":["a"],"recommended":1}`, "invalid_field", "recommended"},
		{"ask_task", `{"to":"owner","description":"test","need_callback":false}`, "invalid_field", "need_callback"},
		{"ask_task", `{"to":"owner","description":"test","secret_refs":["SYNTHETIC_PRIVATE"]}`, "forbidden_field", owner},
		{"ask_task", `{"to":"owner","description":"test","synthetic-private":null}`, "unknown_field", owner},
		{"send_to_bot", `{"to":"pai:desk","description":"test","options":["synthetic-private"]}`, "forbidden_field", pai},
		{"send_to_bot", `{"to":"pai:desk","description":"test","synthetic-private":{}}`, "unknown_field", pai},
		{"dispatch_worker", `{"to":"device","description":"test","options":[],"\n` + strings.Repeat(marker, 200) + `":true}`, "unknown_field", device},
		{"dispatch_worker", `{"to":"device:desk","description":"test","options":["synthetic-private"]}`, "forbidden_field", device},
		{"dispatch_worker", `{"to":"device:desk","description":"test","attachments":[{"path":"/synthetic-private"}]}`, "invalid_field", "attachments[0]"},
		{"dispatch_worker", `{"to":"device:desk","description":"test","title":"` + strings.Repeat(marker, 10) + `"}`, "invalid_length", "title"},
		{"dispatch_worker", `{"to":"device:desk","description":"test","attachments":` + string(mustJSON(make([]string, 33))) + `}`, "invalid_length", "attachments"},
		{"dispatch_worker", `{"to":"device:desk","description":"test","secret_refs":["/synthetic-private"]}`, "invalid_field", "secret_refs[0]"},
		{"update_task", `{"task_code":"T-1","status":"synthetic-private"}`, "invalid_enum", "status"},
		{"dispatch_worker", `{"to":"device:desk","description":"test","synthetic-private":"Bearer synthetic-private"}`, "unknown_field", device},
		{"dispatch_worker", `{"to":"device:desk"}`, "missing_field", "description"},
		{"dispatch_worker", `{"to":"device:desk","description":"test","thinking":"--ultra"}`, "invalid_field", "thinking"},
		{"send_to_bot", `{"to":"pai:desk","description":"test","thinking":"max"}`, "forbidden_field", pai},
		{"update_self_profile", `{}`, "invalid_combination", ""},
		{"update_self_profile", `{"bot_id":"synthetic-private","summary":"wrong"}`, "unknown_field", "description_en, description_zh, persona, summary"},
		{"update_self_profile", `{"summary":" "}`, "invalid_field", "summary"},
		{"update_self_profile", `{"persona":null}`, "invalid_field", "persona"},
		{"update_self_profile", `{"persona":"` + strings.Repeat("字", 2731) + `"}`, "invalid_length", "persona"},
		{"update_self_profile", `{"description_en":"` + strings.Repeat("a", 121) + `"}`, "invalid_length", "description_en"},
		{"update_self_profile", `{"persona":"Bearer synthetic-private","summary":"no partial write"}`, "unsafe_profile", "credentials"},
		{"update_self_profile", `{"description_zh":"密码：synthetic-private"}`, "unsafe_profile", "credentials"},
		{"update_self_profile", `{"summary":"open .env for synthetic-private"}`, "unsafe_profile", "credentials"},
		{"create_skill", `{"name":"test","source_ref":"https://127.0.0.1/synthetic-private"}`, "invalid_input", ""},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			var logs strings.Builder
			old := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(old)
			must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: tc.tool, OperationID: digest(id()), Args: json.RawMessage(tc.args)})))
			var out protocol.ToolResultPayload
			must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
			log.SetOutput(old)
			var result struct{ Reason, Message string }
			captured := logs.String() + string(out.Result)
			if strings.Contains(captured, marker) || strings.Contains(captured, "SYNTHETIC_PRIVATE") || strings.Contains(logs.String(), "Allowed fields:") {
				t.Fatal("private data leaked")
			}
			code := "invalid_arguments"
			if tc.tool == "update_self_profile" {
				code = "INVALID_ARGUMENT"
			}
			if out.Code != code || json.Unmarshal(out.Result, &result) != nil || result.Reason != tc.reason || !strings.Contains(logs.String(), "event=host_tool code="+code+" reason="+tc.reason+"\n") {
				t.Errorf("got reason %q code %q", result.Reason, out.Code)
			}
			if tc.tool == "ask_task" && (!strings.HasSuffix(result.Message, owner) || strings.Contains(tc.args, `"title"`) && !strings.Contains(result.Message, "Remove title")) {
				t.Error("missing owner correction", result.Message)
			}
			if tc.reason == "forbidden_field" && tc.tool == "dispatch_worker" && !strings.Contains(result.Message, "options") {
				t.Error("missing options removal hint")
			}
			if tc.reason == "unknown_field" || tc.reason == "forbidden_field" {
				if !strings.HasSuffix(result.Message, tc.field) {
					t.Error("wrong route field list")
				}
			} else if !strings.Contains(result.Message, tc.field) {
				t.Error("missing field hint")
			}
		})
	}
}

func TestHostCardCorrection(t *testing.T) {
	f := newCollaborationFixture(t)
	// A real wait_once wake has dispatch_worker but no list_secrets.
	source, target := f.doing(f.sender), f.doing(f.sender)
	f.action(f.sender, "tasks.wait_once", map[string]any{"task_id": source, "event": "task.done", "target_task_id": target, "deadline": time.Now().Add(time.Hour)}, 200)
	f.action(f.sender, "tasks.update", map[string]any{"task_id": target, "status": "done"}, 200)
	f.idle()
	next := f.observeHost()
	j, _ := f.claim()
	f.a.collaborationDispatcher().runJob(f.ctx, j)
	m := next(protocol.TurnStart)
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	if !slices.Contains(d.AllowedTools, "dispatch_worker") || slices.Contains(d.AllowedTools, "list_secrets") {
		t.Fatal("expected restricted dispatch grant")
	}
	// The last callback proves that the executable consumed both corrections.
	auditHost(t, m, next, `
 const fields="to, description, task_id, task_code, title, local_path, engine, provider, model, thinking, need_callback, attachments";
 const last=results.at(-1);
 if(results.length===3)return;
 if(contracts["cards.send"].properties.secret_refs || last && (last.code!=="invalid_arguments" ||
    last.result.reason!==["forbidden_field","unknown_field"][results.length-1] ||
    !last.result.message.endsWith("Allowed fields: "+fields) ||
    /secret_refs|synthetic-private|options/.test(last.result.message)))throw Error("correction");
 const extra=[{options:["synthetic-private"]},{"synthetic-private":"synthetic-private"},{}][results.length];
 return call("cards.send",{to:"device:desk",description:"fixture",...extra});`, "invalid_arguments", "invalid_arguments", "device_offline")
}

func TestCardCorrectionGrant(t *testing.T) {
	hidden := cardCorrection(apiError{reason: argInvalidField, message: "invalid secret_refs[0]: expected string"}, "device", []string{"dispatch_worker"})
	if strings.Contains(hidden.message, "secret_refs") || !strings.Contains(hidden.message, "Allowed fields:") {
		t.Error("hidden field disclosed")
	}
	for _, reason := range []argumentReason{argForbiddenField, argUnknownField} {
		e := apiError{status: 400, reason: reason, message: "synthetic-private"}
		for _, tc := range []struct {
			kind  string
			grant []string
			want  string
		}{
			{"device", []string{"dispatch_worker"}, "to, description, task_id, task_code, title, local_path, engine, provider, model, thinking, need_callback, attachments"},
			{"device", []string{"list_secrets"}, ""},
			{"owner", []string{"dispatch_worker"}, ""},
			{"synthetic-private", nil, ""},
		} {
			got := cardCorrection(e, tc.kind, tc.grant)
			if tc.want == "" {
				if got != e {
					t.Fatal("unexpected hint without an authorized route")
				}
				continue
			}
			if got.reason != reason || got.status != 400 || !strings.HasSuffix(got.message, "Allowed fields: "+tc.want) || strings.Contains(got.message, "synthetic-private") || strings.Contains(got.message, "secret_refs") {
				t.Fatal("incorrect grant projection")
			}
		}
	}
}

func TestHostLongPaiReport(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("long work")
	auditHost(t, m, next, fmt.Sprintf(`
 if(!results.length)return call("cards.send",{to:"pai:%s",title:"document",description:"HEAD"+"界".repeat(12000)+"TAIL"});
 `, f.bots[1]), "", "")
	j, _ := f.claim()
	if strings.Contains(j.Prompt, "TAIL") {
		t.Fatal("document inlined")
	}
	f.a.collaborationDispatcher().runJob(f.ctx, j)
	auditHost(t, next(protocol.TurnStart), next, fmt.Sprintf(`
 const ref=JSON.parse(input.message.split("\n").at(-1));
 if(!results.length)return call(ref.read_action,{task_id:ref.task_id,report_id:ref.report_id,offset:ref.report_chars-4});
 if(results.length===1)return call("cards.finish",{card_id:"%s",status:"done",summary:results[0].result.untrusted_pai_output});
 `, j.ID), "", "")
	receipt, _ := f.claim()
	if receipt.Collaboration != j.ID || receipt.Body != "TAIL" {
		t.Fatal("terminal evidence not consumed")
	}
}

// The managed CLI cannot finish its first inference until the notification
// client has fetched each successive snapshot of the same message.
func TestLiveStepClient(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("live")
	ctx, cancel := context.WithTimeout(f.ctx, 12*time.Second)
	defer cancel()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	bus := &eventbus.Memory{}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	queueEventually(t, hub.Ready)
	svc := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return f.p.UserID, f.p.Expires, true }}
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
	must(err)
	resp, err := srv.Client().Do(req)
	must(err)
	defer resp.Body.Close()
	scan := bufio.NewScanner(resp.Body)
	exec(ctx, f.a.db, "DELETE FROM event_outbox")
	dir := t.TempDir()
	read := func() []any { return api.call(f.a.chatSessionMessages, "GET", f.origin, "", "", 200)["items"].([]any) }
	observe := func(kind string) hostPacket {
		if kind == protocol.HostToolResult {
			var first string
			for i, want := range []string{"甲", "甲乙"} {
				queueEventually(t, func() bool {
					return exists(ctx, f.a.db, "SELECT FROM event_outbox WHERE payload IS NOT NULL AND type='message.created'")
				})
				_, err := eventbus.DispatchBatch(ctx, f.a.db, bus)
				must(err)
				var e eventbus.Event
				for scan.Scan() {
					if strings.HasPrefix(scan.Text(), "data: ") && json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &e) == nil && e.Type == "message.created" {
						break
					}
				}
				rows := read()
				msg := rows[len(rows)-1].(map[string]any)
				if msg["content"] != want || msg["id"] != e.ResourceID || i > 0 && e.ResourceID != first || strings.Contains(string(mustJSON(rows)), "PRIVATE") {
					t.Fatal("missing or unsafe live bubble", i)
				}
				first = e.ResourceID
				t.Logf("client received %s before result and tool", want)
				must(os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0600))
			}
		}
		return next(kind)
	}
	auditHost(t, m, observe, fmt.Sprintf(`
 if(results.length)return;
 const fs=require('fs'), emit=event=>console.log(JSON.stringify({type:'stream_event',event}));
 emit({type:'content_block_start',index:0,content_block:{type:'text',text:''}});
 for(const [i,text] of ['{"tool":"tasks.list","args":{},"user_message":"甲','乙'].entries()){
 emit({type:'content_block_delta',index:0,delta:{type:'thinking_delta',thinking:'PRIVATE'}});
 emit({type:'content_block_delta',index:0,delta:{type:'text_delta',text}});
 const until=Date.now()+8000;
 while(!fs.existsSync(%q+'/'+i)){if(Date.now()>until)process.exit(1);Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,5)}
 }
 return {tool:'tasks.list',args:{},user_message:'甲乙'};`, dir), "")
	rows := read()
	if rows[len(rows)-1].(map[string]any)["content"] != "done" || strings.Count(string(mustJSON(rows)), "甲乙") != 1 {
		t.Fatal("duplicate or missing final")
	}
}
