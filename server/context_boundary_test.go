package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type contextReplay struct {
	topicTest
	api  foregroundTestAPI
	next func(string) hostPacket
}

func (f topicTest) replay(window int) contextReplay {
	f.contextModel("sonnet", window)
	return contextReplay{f, foregroundTestAPI{f.t, f.a, f.p, f.bots[0], f.origin}, f.contextPeer(protocol.MaxContextBytes)}
}

func (f topicTest) activeContext(m hostPacket) *hostTurn {
	link := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn.host
	link.mu.Lock()
	defer link.mu.Unlock()
	x := link.turns[m.TurnID]
	if x == nil {
		f.t.Fatal("missing active owner turn")
	}
	return x
}

func (f contextReplay) start(text string) (hostPacket, protocol.TurnStartPayload, *hostTurn) {
	f.api.send(text, "queue", nil, 202)
	m, body := f.readParts(f.next)
	return m, body, f.activeContext(m)
}

func (f contextReplay) finish(m hostPacket, text string) {
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
	var ack protocol.TurnCommittedPayload
	must(json.Unmarshal(f.next(protocol.TurnCommitted).Payload, &ack))
	if ack.Status != "succeeded" {
		f.t.Fatal("reply not committed", ack.Status)
	}
}

func (f contextReplay) position(id string) int64 {
	var p int64
	must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE session_id=$1 AND id=$2", f.origin, id).Scan(&p))
	return p
}

type savedCut struct {
	event, cursor string
	pos           int64
}

func (f contextReplay) checkpoint(owner string) savedCut {
	var cut savedCut
	var raw []byte
	must(f.a.db.QueryRowContext(f.ctx, `SELECT id,queue_input->>'context_cursor',queue_input->'context_fence'
 FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' ORDER BY position DESC LIMIT 1`, f.origin).Scan(&cut.event, &cut.cursor, &raw))
	cut.pos = f.position(cut.cursor)
	var proof contextFence
	must(json.Unmarshal(raw, &proof))
	if proof.Position != cut.pos || len(proof.Hash) != 64 || cut.event != contextRecordID(f.origin, cut.cursor) || cut.pos >= f.position(owner) {
		f.t.Fatal("invalid checkpoint", cut)
	}
	f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input->'context_fence'=$2::jsonb AND queue_input ? 'context_budget'`, owner, raw)
	return cut
}

// A queued question moves to the end on dispatch. The earlier position
// falls between the question and answer of the turn that did compact.
func TestContextQueueBoundary(t *testing.T) {
	for _, mode := range []string{"clean", "cutOnly", "systemOnly", "systemAndCut", "metadataOnly", "metadataAndCut", "snapshotAndCut", "fenceAndCut", "ownerDamagedAndCut", "legacyAndCut"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}.replay(16 << 10)
			f.longExchanges()
			const question, answer, pending = "请整理", "整理完成", "保留这条未答输入"
			m, body, x := f.start(question)
			if len(body.History) < 2 || !bytes.Contains(body.History[0], []byte("summary")) {
				t.Fatal("no real compaction")
			}
			wait := f.api.queued(pending, nil)
			f.finish(m, answer)
			cut := f.checkpoint(x.call.SourceMessageID)
			wp, event := f.position(wait), f.position(cut.event)
			if f.position(x.call.SourceMessageID) >= wp || wp >= event {
				t.Fatal("wrong queue order")
			}
			f.contextModel("sonnet", 200000)
			func() {
				defer runForegroundTestQueue(f.a)()
				h, run := f.readParts(f.next)
				if !bytes.Contains(run.Input, []byte(pending)) {
					t.Fatal("wrong queue item")
				}
				r := f.api.call(f.a.stopChatSession, "POST", f.origin, string(mustJSON(map[string]string{"turn_id": h.TurnID})), "", 200)
				if r["stopped_turn_id"] != h.TurnID || f.position(wait) <= event {
					t.Fatal("waiting turn was not dispatched and stopped")
				}
			}()
			if mode == "cutOnly" || strings.HasSuffix(mode, "AndCut") {
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", cut.cursor)
			}
			switch mode {
			case "systemOnly", "systemAndCut":
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", cut.event)
			case "ownerDamagedAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_fence,position}',to_jsonb($2::bigint)) WHERE id=$1`, x.call.SourceMessageID, cut.pos-2)
			case "legacyAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input #- '{context_fence,record}' #- '{context_fence,owner}' #- '{context_fence,seal}' WHERE id=$1`, x.call.SourceMessageID)
				fallthrough
			case "metadataOnly", "metadataAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_cursor'-'context_snapshot'-'context_fence' WHERE id=$1`, cut.event)
			case "snapshotAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_snapshot,through_position}',to_jsonb($2::bigint)) WHERE id=$1`, cut.event, wp)
			case "fenceAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_fence,position}',to_jsonb($2::bigint)) WHERE id=$1`, cut.event, wp)
			}
			f = f.restartCore().replay(200000)
			h, d, turn := f.start("继续")
			base := contextBase(f.ctx, f.a.db, turn.call)
			n := len(body.History)
			if base.position != cut.pos || len(d.History) != n+3 || !bytes.Equal(mustJSON(body.History[1:]), mustJSON(d.History[1:n])) || !slices.Equal(turn.pendingInputs, []string{wait}) {
				t.Fatalf("cut %d -> %d, raw suffix %d -> %d, pending=%v", cut.pos, base.position, n+2, len(d.History)-1, turn.pendingInputs)
			}
			for i, want := range []struct{ Role, Content string }{{"user", question}, {"assistant", answer}, {"user", pending}} {
				var got struct{ Role, Content string }
				must(json.Unmarshal(d.History[n+i], &got))
				if got != want {
					t.Fatalf("tail %d: %v", i, got)
				}
			}
			f.finish(h, "done")
		})
	}
}

func TestContextBoundaryRollback(t *testing.T) {
	checkContextRollback(t, false, "healthy", "staleOnly", "cutOnly", "entireRowAndCut", "staleAndCut", "staleQuotesAndCut", "unhiddenStaleAndCut", "lostBackupAndCut", "rolledBackupAndCut", "copiedOwnerAndCut")
}

func TestContextUpgrade(t *testing.T) {
	checkContextRollback(t, true, "clean", "noCursor", "ownerOnly", "missingAndPosition", "missingAndCopy", "missingAndCopyUnhidden", "wrongAndCopy", "forwardOnly", "missingAndForward", "wrongAndForward")
}

func checkContextRollback(t *testing.T, legacy bool, modes ...string) {
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}.replay(16 << 10)
			f.longExchanges()
			say := func(text string) string {
				m, _, x := f.start(text)
				f.finish(m, "收到")
				return x.call.SourceMessageID
			}
			prior := say("整理上一段")
			prev := f.checkpoint(prior)
			const old, change = "决定周五直接群发。", "更正，先别发。"
			first, last := say(old), say(change)
			for range 5 {
				f.contextMessage(f.origin, strings.Repeat("字", 565)+"。")
			}
			m, d, x := f.start("继续记录")
			if x.prepare == nil || x.prepare.point.position <= f.position(last) {
				t.Fatal("expected both decisions in selection")
			}
			question := f.position(x.call.SourceMessageID)
			f.finish(m, strings.Repeat("回", (x.prepare.budget-x.prepare.history)*2/3))
			aux, ask := f.readParts(f.next)
			if ask.Origin != protocol.ContextSelectOrigin || len(ask.AllowedTools) != 0 || ask.Model != d.Model || aux.ConnectionID != m.ConnectionID {
				t.Fatal("wrong selector")
			}
			ids := map[string]int{}
			for _, raw := range ask.History {
				var r struct {
					ID      int
					Content string
				}
				must(json.Unmarshal(raw, &r))
				ids[r.Content] = r.ID
			}
			a, b := ids[old], ids[change]
			if a == 0 || b <= a {
				t.Fatal("missing candidate sentences")
			}
			pick := fmt.Sprintf(`{"pick":[["decisions",%d],["corrections",%d]],"replace":[[%d,%d]]}`, a, b, b, a)
			must(aux.send(hostEnvelope(protocol.TurnFinish, aux.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &pick})))
			queueEventually(t, func() bool { return f.a.preparedContext(f.origin, prev.cursor) != nil })
			f.contextMessage(f.origin, strings.Repeat("补", 2400))
			m, before, x := f.start("核对一下")
			f.finish(m, "收到")
			owner := x.call.SourceMessageID
			cut := f.checkpoint(owner)
			if prev.pos >= f.position(first) || f.position(last) >= cut.pos || cut.pos >= question || !bytes.Contains(mustJSON(before.History), []byte("继续记录")) {
				t.Fatal("wrong exchange order")
			}
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=2`, f.origin)
			f.fact(`SELECT FROM session_messages m,jsonb_array_elements(m.queue_input->'context_snapshot'->'refs') ref
 WHERE m.id=$1 AND ref->>'message_id'=$2 AND ref->>'superseded_by'=$3`, cut.event, first, last+":0")
			f.markContext(last)
			unhide := mode == "unhiddenStaleAndCut" || mode == "missingAndCopyUnhidden"
			if unhide {
				f.markContext(first)
			}
			if legacy {
				// Remove only the newer binding fields. Both original cuts,
				// snapshots and the replacement relation still exist.
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=(queue_input-'context_budget_hash')
 #- '{context_fence,record}' #- '{context_fence,owner}' #- '{context_fence,seal}'
 WHERE session_id=$1 AND queue_input ?| array['context_budget_hash','context_fence']`, f.origin)
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_fence'
 AND NOT (queue_input->'context_fence' ?| array['record','owner','seal']) HAVING count(*)=4`, f.origin)
				if strings.HasPrefix(mode, "wrong") {
					exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_cursor}',to_jsonb($2::text)) WHERE id=$1`, cut.event, prev.cursor)
				} else if mode == "noCursor" || strings.HasPrefix(mode, "missing") {
					exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'context_cursor' WHERE id=$1", cut.event)
				}
				var moved int64
				switch mode {
				case "forwardOnly", "missingAndForward", "wrongAndForward":
					moved = question
				case "ownerOnly", "missingAndPosition":
					moved = prev.pos
				}
				if moved != 0 {
					exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_fence,position}',to_jsonb($2::bigint)) WHERE id=$1`, owner, moved)
				}
			}
			if mode == "cutOnly" || strings.HasSuffix(mode, "AndCut") {
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", cut.cursor)
			}
			copied := mode == "rolledBackupAndCut" || mode == "copiedOwnerAndCut"
			if copied || strings.Contains(mode, "Copy") {
				exec(f.ctx, f.a.db, `UPDATE session_messages m SET queue_input=jsonb_set(m.queue_input,'{context_fence}',p.queue_input->'context_fence') FROM session_messages p WHERE m.id=$1 AND p.id=$2`, owner, prior)
			}
			switch mode {
			case "entireRowAndCut", "copiedOwnerAndCut":
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", cut.event)
			case "lostBackupAndCut":
				exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'context_fence' WHERE id=$1", owner)
				fallthrough
			case "staleOnly", "staleAndCut", "unhiddenStaleAndCut":
				exec(f.ctx, f.a.db, "UPDATE session_messages m SET queue_input=p.queue_input FROM session_messages p WHERE m.id=$1 AND p.id=$2", cut.event, prev.event)
			case "staleQuotesAndCut", "rolledBackupAndCut":
				exec(f.ctx, f.a.db, `UPDATE session_messages m SET queue_input=m.queue_input||jsonb_build_object('context_snapshot',p.queue_input->'context_snapshot','context_fence',p.queue_input->'context_fence')
 FROM session_messages p WHERE m.id=$1 AND p.id=$2`, cut.event, prev.event)
			}
			if unhide {
				exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'sensitive' WHERE id=$1", first)
			}
			f = f.restartCore().replay(200000)
			h, view, turn := f.start("继续处理")
			recovered := contextBase(f.ctx, f.a.db, turn.call)
			text := string(mustJSON(view.History))
			if n := len(view.History); n > 1 && (!bytes.Contains(view.History[n-2], []byte("核对一下")) || !bytes.Contains(view.History[n-1], []byte("收到"))) {
				t.Fatal("recovery split the last exchange")
			}
			lostBoth := mode == "lostBackupAndCut" || copied
			if n := len(before.History); !lostBoth && (len(view.History) != n+2 || !bytes.Equal(mustJSON(before.History[1:]), mustJSON(view.History[1:n]))) {
				t.Error("recovery changed the original exchanges after the cut")
			}
			if recovered.through == "" && len(recovered.snapshot.Refs) != 0 {
				t.Error("position alone restored claims")
			}
			if recovered.position < cut.pos || !lostBoth && recovered.position != cut.pos || !strings.Contains(text, `"coverage_gap":true`) || strings.Contains(text, old) || strings.Contains(text, change) {
				t.Errorf("cut %d -> %d, superseded=%v hidden=%v", cut.pos, recovered.position, strings.Contains(text, old), strings.Contains(text, change))
			}
			f.finish(h, "完成")
		})
	}
}

func TestContextWindowWatermark(t *testing.T) {
	for _, tc := range []struct{ name, damage string }{
		{"clean", ""}, {"missing", "null"}, {"invalidZero", "0"}, {"invalidText", `"unreadable"`},
		{"truncatedPositive", "1"}, {"wrongType", `"8192"`}, {"narrowInsteadOfWatermark", "8192"},
		{"tooLarge", "999999999"}, {"stringHigh", `"999999"`}, {"fraction", "900000.5"}, {"oversizedInteger", "9223372036854775809"},
		{"plausibleHigh", "999999"}, {"legacySmall", "8192"}, {"legacyString", `"999999"`}, {"legacyHigh", "999999999"},
		{"otherGeneration", "999999"}, {"stringGeneration", "999999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}.replay(200000)
			f.longExchanges()
			budget := contextBudget(200000, 0)
			talk := func(q string) (protocol.TurnStartPayload, string) {
				m, d, x := f.start(q)
				f.finish(m, "收到")
				f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input->'context_budget'=to_jsonb($2::int)`, x.call.SourceMessageID, budget)
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=0`, f.origin)
				return d, x.call.SourceMessageID
			}
			wide, first := talk("wide")
			f.clearSessionFiles()
			f.contextModel("sonnet", 16<<10)
			small, newest := talk("small")
			if tc.damage != "" {
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_budget}',$2::jsonb) WHERE id=$1`, newest, tc.damage)
			}
			if strings.HasPrefix(tc.name, "legacy") || strings.HasSuffix(tc.name, "Generation") {
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_budget_hash' WHERE session_id=$1 AND role='user'`, f.origin)
			}
			switch tc.name {
			case "stringGeneration":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_generation}',to_jsonb(queue_input->>'context_generation')) WHERE id=$1`, newest)
			case "otherGeneration":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_generation}',to_jsonb($2::bigint)) WHERE id=$1`, newest, wide.EngineGeneration+1)
			}
			f = f.restartCore().replay(16 << 10)
			f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input->'context_budget'=to_jsonb($2::int)`, first, budget)
			again, _ := talk("small again")
			f.contextModel("sonnet", 200000)
			restored, _ := talk("wide again")
			for _, d := range []protocol.TurnStartPayload{small, again, restored} {
				if d.Engine != wide.Engine || d.Provider != wide.Provider || d.Model != wide.Model || d.EngineGeneration != wide.EngineGeneration {
					t.Fatal("route changed")
				}
			}
			if len(wide.History) != 40 || len(small.History) >= 40 || len(again.History) >= 40 || small.ContextWindow != 16<<10 || again.ContextWindow != 16<<10 || len(restored.History) != 46 || !bytes.Equal(mustJSON(wide.History), mustJSON(restored.History[:40])) {
				t.Fatalf("history lengths %d/%d/%d/%d", len(wide.History), len(small.History), len(again.History), len(restored.History))
			}
		})
	}
}

// Intercept the real kernel's output before the fixture can echo the receipt.
func TestContextKernelRoundtrip(t *testing.T) {
	for _, mode := range []string{"large", "short", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("long", 200000)
			if mode == "large" {
				exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) SELECT md5($1||n::text),$1,'user',repeat('字',1600),'{"owner_workbench":true}' FROM generate_series(1,44)n`, f.origin)
			}
			const marker = "回环原文"
			mid := f.contextMessage(f.origin, marker)
			if mode == "large" {
				exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), mid)
			}
			limit := protocol.MaxContextBytes
			if mode == "legacy" {
				limit = 0
			}
			next := f.contextPeer(limit)
			foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}.send("核对", "queue", nil, 202)
			h := next(protocol.TurnStart)
			turn := f.activeContext(h)
			var head protocol.TurnStartPayload
			must(json.Unmarshal(h.Payload, &head))
			if head.BodyFollows != (limit > 0) || h.ContextReceipt != "" {
				t.Fatal("unexpected header")
			}
			calls := make(chan bool, 2)
			replies := make(chan protocol.Message, 16)
			runtime := host.Runtime{MaxContextBytes: limit, Ready: func(protocol.TurnEngine) bool { return true },
				Run: func(_ context.Context, d protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, emit func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
					calls <- bytes.Contains(mustJSON(d.History), []byte(marker))
					res, err := tool(protocol.ToolCallPayload{Tool: "read_context", OperationID: digest("read original"), Args: mustJSON(map[string]string{"message_id": mid})})
					if err != nil || !res.OK || !bytes.Contains(res.Result, []byte(marker)) {
						return "", fmt.Errorf("missing original: %v", err)
					}
					emit("draft")
					return "complete", nil
				}}
			k, err := host.NewKernel(t.Context(), t.TempDir(), "synthetic", f.p.UserID, "desk", h.ConnectionID, runtime, func(m protocol.Message) error { replies <- m; return nil })
			must(err)
			defer k.Close()
			receive := func() protocol.Message {
				t.Helper()
				select {
				case m := <-replies:
					return m
				case <-time.After(5 * time.Second):
					t.Fatal("missing kernel response")
					return protocol.Message{}
				}
			}
			k.Handle(hostEnvelope(protocol.HostSync, h.Message, protocol.HostSyncPayload{Timezone: "UTC", Bots: []protocol.HostAssignment{{ID: h.BotID, HostEpoch: h.HostEpoch, SetupAttempt: id()}}}))
			if receive().Type != protocol.HostState {
				t.Fatal("no host state")
			}
			offer := turn.offer
			offer.Deadline = time.Now().Add(5 * time.Second)
			k.Handle(hostEnvelope(protocol.TurnOffer, h.Message, offer))
			ready := receive()
			var result protocol.TurnReadyPayload
			must(json.Unmarshal(ready.Payload, &result))
			if ready.Type != protocol.TurnReady || !result.OK || ready.ContextReceipt != "" {
				t.Fatal("reservation failed")
			}
			k.Handle(h.Message)
			receipt := ""
			count, offset := 0, 0
			for head.BodyFollows && receipt == "" {
				if len(calls) != 0 || len(replies) != 0 || k.ActiveTurns(false) != 1 {
					t.Fatal("incomplete turn started or aborted")
				}
				part := next(protocol.TurnContext)
				var body protocol.TurnContextPayload
				must(json.Unmarshal(part.Payload, &body))
				if !matchesHost(h.Message, part.Message) || body.Offset != offset || body.Text == "" || len(mustJSON(part.Message))+1 > protocol.MaxHostFrameBytes {
					t.Fatal("bad fragment")
				}
				count++
				offset += len(body.Text)
				receipt = part.ContextReceipt
				if (offset == body.Total) != (receipt != "") {
					t.Fatal("wrong receipt position")
				}
				k.Handle(part.Message)
			}
			if mode == "large" && count < 2 || mode == "short" && count != 1 {
				t.Fatal("fragment count", count)
			}
			if limit > 0 {
				for _, v := range []string{"", id(), receipt} {
					m := hostEnvelope(protocol.TurnStream, h.Message, protocol.TurnStreamPayload{Seq: 1, Text: new("control")})
					m.ContextReceipt = v
					if turn.delivery.accepts(turn.n, m, &turn.pendingDelivery, nil) != (v == receipt) {
						t.Fatal("wrong receipt accepted")
					}
				}
			}
			tools, draft := 0, false
			for {
				reply := receive()
				if !matchesHost(h.Message, reply) || reply.ContextReceipt != receipt || len(mustJSON(reply))+1 > protocol.MaxHostFrameBytes {
					t.Fatal("wrong reply identity", reply.Type)
				}
				must(h.send(reply))
				switch reply.Type {
				case protocol.HostToolCall:
					tools++
					k.Handle(next(protocol.HostToolResult).Message)
				case protocol.TurnStream:
					var v protocol.TurnStreamPayload
					must(json.Unmarshal(reply.Payload, &v))
					draft = draft || v.Text != nil && *v.Text == "draft"
				case protocol.TurnFinish:
					k.Handle(next(protocol.TurnCommitted).Message)
				default:
					t.Fatal("unexpected reply", reply.Type)
				}
				if reply.Type == protocol.TurnFinish {
					break
				}
			}
			if len(calls) != 1 || !<-calls || !draft || tools != 1 || k.ActiveTurns(false) != 0 || len(replies) != 0 {
				t.Fatal("incomplete or repeated run")
			}
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent' AND content='complete' HAVING count(*)=1", f.origin, h.TurnID)
		})
	}
}
