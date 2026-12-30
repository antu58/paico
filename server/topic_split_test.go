package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

func (f topicTest) propose() string {
	f.t.Helper()
	return f.tool(f.sender, "suggest_topic_split", map[string]any{"title": "展厅灯光", "context_summary": "核对灯光预算和附图"}, 200)["proposal_id"].(string)
}

func (f topicTest) accept(proposal string, want int) map[string]any {
	f.t.Helper()
	return f.request("POST", "sessions/"+f.origin+"/topic-split", map[string]string{"proposal_id": proposal, "decision": "accept"}, want)
}

// Replay the two orderings of a result racing with an owner's split. Both
// the dispatch and the conclusion travel through the real card/Host path.
func TestTopicSplitDevice(t *testing.T) {
	for _, phase := range []string{"queued", "running", "same-turn", "receipt", "failed", "parallel", "stop"} {
		t.Run(phase, func(t *testing.T) {
			base, _, mid := personalFixture(t)
			f := topicTest{base}
			a, ctx, user, main := f.a, f.ctx, f.p.UserID, f.main()
			memoryDeviceDispatcher(t, base, mid)
			dispatch := func(title string) map[string]any {
				return f.action("cards.send", map[string]any{"to": "device:My laptop", "description": title, "need_callback": true}, 202)
			}
			var other string
			if phase == "parallel" {
				other = dispatch("无关的票务任务")["activity"].(string)
				a.finishPlainChat(f.p, main, f.turn, "已交票务", "", true)
				f.turn = id()
				exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", main, f.turn)
				exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','请核对灯光','{"owner_workbench":true}')`, id(), main, f.turn)
				f.sender = f.cap(f.p, f.bots[0], main, f.turn)
			}
			var frame hostPacket
			var next func(string) hostPacket
			if phase == "same-turn" {
				frame, next = f.startOwnerBridge("核对灯光，单独开个话题")
			}
			work := dispatch("核对灯光")
			worker, task := work["activity"].(string), work["task_id"].(string)
			state := func(status string) {
				tx(ctx, a.db, func(q *sql.Tx) {
					userLock(ctx, q, user)
					changed(ctx, q, `UPDATE workers SET status=$2,log_summary='核对结果：余款 1400 元' WHERE id=$1`, worker, status)
					syncWorker(ctx, q, user, worker)
				})
			}
			if phase != "queued" {
				state("running")
			}
			if phase != "same-turn" {
				a.finishPlainChat(f.p, main, f.turn, "已派工", "", true)
				frame, next = f.startOwnerBridge("把刚才的任务拆成话题")
			}
			proposal := f.propose()
			if phase == "receipt" {
				state("succeeded")
			}
			result := f.accept(proposal, 200)
			topic := result["session_id"].(string)
			workers, receipts, left := 1, 0, 0
			if phase == "receipt" {
				workers, receipts = 0, 1
			}
			if other != "" {
				left = 1
			}
			activity := func(row map[string]any, running, pending int) {
				t.Helper()
				r := row["runtime_activity"].(map[string]any)
				if r["running_workers"] != float64(running) || r["pending_receipts"] != float64(pending) {
					t.Fatalf("want workers=%d receipts=%d, got %v", running, pending, r)
				}
			}
			activity(result["session"].(map[string]any), workers, receipts)
			anchor := result["session"].(map[string]any)["messages"].([]any)[1].(map[string]any)
			if card, _ := anchor["task_card"].(map[string]any); card["session_id"] != topic || card["id"] != worker || card["message_id"] != anchor["id"] {
				t.Fatal("missing dispatch in the new timeline")
			}
			activity(f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)["main_session"].(map[string]any), left, 0)
			f.fact(`SELECT FROM items i JOIN workers w ON (i.user_id,i.id,i.epoch,i.session_id)=(w.user_id,w.task_id,w.task_epoch,w.session_id) WHERE i.id=$1 AND w.id=$2 AND i.session_id=$3`, task, worker, topic)
			f.fact("SELECT FROM ("+taskActivities+") a WHERE a.id=$2 AND a.task_id=$3 AND a.session_id=$4", user, worker, task, topic)
			if other != "" {
				f.fact("SELECT FROM workers WHERE id=$1 AND session_id=$2", other, main)
			}
			// A push read after commit must contain the same counts for BOTH sessions.
			sub, cancel := context.WithCancel(ctx)
			defer cancel()
			bus := &eventbus.Memory{}
			events, err := bus.Subscribe(sub)
			must(err)
			_, err = eventbus.DispatchBatch(sub, a.db, bus)
			must(err)
			seen := map[string]bool{}
			for len(events) > 0 {
				ev := <-events
				if ev.Type == "session.updated" && (ev.ResourceID == topic || ev.ResourceID == main) {
					var payload map[string]any
					must(json.Unmarshal(ev.Payload, &payload))
					if ev.ResourceID == topic {
						activity(payload, workers, receipts)
					} else {
						activity(payload, left, 0)
					}
					seen[ev.ResourceID] = true
				}
			}
			if len(seen) != 2 {
				t.Fatal("missing session.updated after split")
			}
			late := "请再次确认拆分"
			must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &late})))
			next(protocol.TurnCommitted)
			api := foregroundTestAPI{t, a, f.p, f.bots[0], topic}
			clearHistory := func(session string, want int) {
				t.Helper()
				a.gatewayIP = "127.0.0.1"
				url := "/api/v1/sessions/" + session + "/history"
				preview := platformObject(t, callPlatformAs(t, a, f.p.Subject, "GET", url, "getSessionHistory", "", false, 200))
				r := callPlatformAs(t, a, f.p.Subject, "DELETE", url+"?version="+preview["version"].(string), "clearSessionHistory", "", false, want)
				if want == 409 && !strings.Contains(r.Body.String(), "SESSION_CACHE_BUSY") {
					t.Fatal("running worker must protect its original cache")
				}
			}
			if phase == "running" {
				clearHistory(topic, 409)
				clearHistory(main, 409)
			}
			if phase == "stop" {
				api.call(a.stopChatSession, "POST", main, `{"scope":"all"}`, "", 200)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='running'", worker)
				api.call(a.stopChatSession, "POST", topic, `{"scope":"all"}`, "", 200)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", worker)
				return
			}
			if phase != "receipt" {
				if phase == "failed" {
					state("failed")
				} else {
					state("succeeded")
				}
				f.fact(`SELECT FROM event_outbox WHERE type='message.created' AND resource_id=$1 AND payload->>'session_id'=$2 AND payload->>'operation'='update'`, anchor["id"], topic)
			}
			if phase == "running" {
				clearHistory(main, 200)
			}
			page := f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)
			activity(page["main_session"].(map[string]any), left, 0)
			activity(page["items"].([]any)[0].(map[string]any), 0, 1)
			api.call(a.deleteChatSession, "DELETE", topic, "", "", 409)
			j, _ := f.claim()
			if j.Session != topic || j.WorkerID != worker || j.Task != task || (j.ResultStatus == "failed") != (phase == "failed") {
				t.Fatal("receipt routed outside the new topic")
			}
			input, _, finish := a.startTestCard(t, j)
			if phase != "failed" && (!strings.Contains(j.Prompt, "1400") || !strings.Contains(string(input.Input), "1400")) || strings.Contains(string(input.Input), "票务") {
				t.Fatal("wrong continuation input")
			}
			answer, wantStatus, notices := "已核对，余款 1400 元", "done", 1
			if phase == "failed" {
				answer, wantStatus, notices = "核对失败，请检查设备。", "doing", 0
			}
			finish(answer)
			d := a.collaborationDispatcher()
			d.saveOutcome(j, chatModelReply{Text: "重复"}, nil)
			d.releaseOutputs(ctx, time.Now().Add(time.Minute))
			f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' HAVING count(*)=1 AND bool_and(session_id=$2 AND content=$3)", j.Turn, topic, answer)
			f.fact("SELECT FROM task_cards c JOIN session_messages m ON m.id=c.origin_message_id WHERE c.reply_to_card_id=$1 AND c.status='done' AND m.session_id=$2", worker, topic)
			f.fact("SELECT FROM notification_intents WHERE message_id=$1 HAVING count(*)=$2 AND count(*) FILTER (WHERE visible_session_id<>$3)=0", foregroundReplyID(topic, j.Turn), notices, topic)
			f.fact("SELECT FROM items WHERE id=$1 AND status=$3 AND session_id=$2", task, topic, wantStatus)
			t.Logf("after accept main=%d topic=%d pending=%d; one conclusion in topic", left, workers, receipts)
		})
	}
}

// Do not scan past a newer exchange to find a convenient screenshot.
func TestTopicSplitSource(t *testing.T) {
	f := newCollaborationFixture(t)
	tx(f.ctx, f.a.db, func(q *sql.Tx) {
		file, answer, latest, current, firstTurn, lastTurn := id(), id(), id(), id(), id(), id()
		exec(f.ctx, q, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input,attachment_count,reply_to_message_id) VALUES
		 ($2,$1,'user',$6,'图','{"owner_workbench":true}',1,NULL),
		 ($3,$1,'assistant',$6,'已看','{}',0,$2),
		 ($4,$1,'user',$7,'另件事','{"owner_workbench":true}',0,NULL),
		 ($5,$1,'user',$8,'转题','{"owner_workbench":true}',0,NULL)`, f.origin, file, answer, latest, current, firstTurn, lastTurn, f.turn)
		check := func(want, prior string) {
			t.Helper()
			got, turn := topicSource(f.ctx, q, f.origin, current)
			if got != want || turn != prior {
				t.Fatal("topic source escaped the selected exchange")
			}
		}
		check("", lastTurn)
		exec(f.ctx, q, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('quoted_message_id',$2::text) WHERE id=$1`, current, answer)
		check(file, firstTurn)
		exec(f.ctx, q, `UPDATE session_messages SET attachment_count=1 WHERE id=$1`, current)
		check(current, firstTurn)
		exec(f.ctx, q, `UPDATE session_messages SET attachment_count=0 WHERE id=$1`, current)
		exec(f.ctx, q, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":true}' WHERE id=$1`, file)
		check("", "")
	})
}

func TestTopicSplitDecision(t *testing.T) {
	for _, mode := range []string{"repropose", "late-answer", "late-question", "targeted", "draft", "superseded", "stop", "relay", "relay-first"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			main := f.main()
			frame, next := f.startOwnerBridge("提炼灯光话题")
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], main}
			late := "是否再拆为话题？"
			if mode == "relay-first" {
				other := f.request("POST", "bots/"+f.bots[0]+"/topics", map[string]string{"title": "已有话题"}, 201)
				f.action("topics.send", map[string]any{"session_id": other["id"], "message": "已有话题"}, 200)
				f.tool(f.sender, "suggest_topic_split", map[string]any{"title": "另拆", "context_summary": "迟到拆分"}, 409)
				return
			}
			if mode == "draft" {
				f.a.chatStreams.get(f.p.UserID, main, f.turn).append(late, true)
			}
			var task string
			if mode == "targeted" {
				tx(f.ctx, f.a.db, func(q *sql.Tx) {
					task = f.a.insertTask(f.ctx, q, f.p.UserID, f.bots[0], main, "doing", input{"title": mustJSON("灯光")})
				})
			}
			pid := f.propose()
			switch mode {
			case "superseded":
				must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &late})))
				next(protocol.TurnCommitted)
				f.startOwnerBridge("这件事先放下，聊另一个项目")
			case "stop":
				api.call(f.a.stopChatSession, "POST", main, `{"scope":"turn"}`, "", 200)
			case "relay":
				other := f.request("POST", "bots/"+f.bots[0]+"/topics", map[string]string{"title": "已有话题"}, 201)
				f.action("topics.send", map[string]any{"session_id": other["id"], "message": "转入已有话题"}, 200)
			default:
				f.accept(pid, 200)
				if mode == "repropose" {
					f.tool(f.sender, "suggest_topic_split", map[string]any{"title": "改名建议", "context_summary": "原轮晚到"}, 409)
				}
				if mode == "late-question" {
					f.tool(f.sender, "ask_task", map[string]any{"question": late}, 409)
				}
				if mode == "targeted" {
					f.tool(f.sender, "ask_task", map[string]any{"task_id": task, "question": late}, 409)
				}
				must(frame.send(hostEnvelope(protocol.TurnStream, frame.Message, protocol.TurnStreamPayload{Seq: 1, StepID: digest(id()), Text: &late})))
				must(frame.send(hostEnvelope(protocol.TurnStream, frame.Message, protocol.TurnStreamPayload{Seq: 2, Text: &late})))
				must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 3, Status: "succeeded", Text: &late})))
				next(protocol.TurnCommitted)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND content=$2) AND NOT EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending')", main, late)
				f.fact("SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{topic_split,status}'='accepted'", pid)
				return
			}
			f.accept(pid, 409)
			f.fact("SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{topic_split,status}'='expired'", pid)
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND last_message_preview NOT LIKE '%展厅灯光%'", main)
		})
	}
}

func TestTopicSplitBeforeUpgrade(t *testing.T) {
	f := topicFixture(t, "提炼灯光话题")
	main := f.main()
	old := f.propose()
	// A direct exchange admitted before expiry was introduced left the old
	// proposal pending. Do not require a data migration to retire it.
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
 VALUES($1,$2,'user','聊点别的','{"owner_workbench":true}')`, id(), main)
	page, _ := historyPage(f.ctx, f.a.db, f.p.UserID, main, 30)
	if !strings.Contains(string(page), `"expired"`) {
		t.Error("stale pending proposal on first load")
	}
	f.accept(old, 409)
	f.startOwnerBridge("现在拆分灯光话题")
	f.accept(f.propose(), 200)
}
