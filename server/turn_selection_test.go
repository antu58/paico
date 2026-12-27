package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestTurnAdmissionSnapshot(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, a := f.ctx, f.a
	job := &foregroundJob{p: f.p, bot: f.bots[0], session: f.origin, messageID: id(), turn: id()}
	q := &readCounter{querier: a.db}
	turn, why := a.turnRoute(ctx, q, job)
	if turn == nil {
		t.Fatal(why)
	}
	t.Logf("prepare reads including generation: %d", q.reads)
	if q.reads > 2 {
		t.Error("re-read session after host lookup")
	}
	// Unrelated catalog damage must not take down the active host.
	exec(ctx, a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,host_protocol,agent_probes)
 VALUES($1,'unrelated',$2,'Other',1,'{}')`, f.p.UserID, f.p.Subject)
	if turn, why := a.turnRoute(ctx, a.db, job); turn == nil {
		t.Fatal(why)
	}
	if a.hostBot(ctx, a.db, f.p, job.bot)["online"] != true {
		t.Fatal("unrelated device changed host availability")
	}
}

func TestForegroundPreferenceRace(t *testing.T) {
	for _, mode := range []string{"one change", "two changes", "revoked", "moved", "new turn"} {
		t.Run(mode, func(t *testing.T) {
			f := newAgentProbeFixture(t)
			a, p, ctx := f.a, f.p, t.Context()
			probe := protocol.AgentProbeStatus{Engine: "codex", Managed: true, Version: "0.180.0", Status: "ready", Found: true, Available: true, Runnable: true, SupportsChat: true, DefaultModel: "first",
				Models: []protocol.AgentModelCapability{{ID: "first"}, {ID: "second"}}}
			probe.PopulateModels()
			ws := f.connect("desk", true, nil, nil, &[]protocol.AgentProbeStatus{probe})
			bot := id()
			exec(ctx, a.db, `INSERT INTO bots(user_id,id,host_node_id,host_epoch,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk',1,'Pai','file','test.png')`, p.UserID, bot)
			session := a.createChatSession(ctx, a.db, p, bot, "Preference")
			a.syncHosts(p)
			sync := readAgentProbeFrame(t, ws)
			must(ws.WriteJSON(hostEnvelope(protocol.HostState, sync, protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{{ID: bot, HostEpoch: 1, State: "ready"}}})))
			queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
			api := foregroundTestAPI{t, a, p, bot, session}
			delivery := "queue"
			if mode == "new turn" {
				delivery = "interrupt"
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", session, id())
			}
			done := api.asyncDelivery("one message", delivery)
			first := readAgentProbeFrame(t, ws)
			if first.Type != protocol.TurnOffer {
				t.Fatal(first.Type)
			}
			change := func(model string) {
				exec(ctx, a.db, `UPDATE bots SET chat_engine='codex',chat_provider='openai',chat_model=$2 WHERE id=$1`, bot, model)
			}
			switch mode {
			case "new turn":
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", session, id())
			case "moved":
				exec(ctx, a.db, `UPDATE bots SET host_epoch=host_epoch+1 WHERE id=$1`, bot)
			case "revoked":
				exec(ctx, a.db, `UPDATE node_agents SET enabled=false WHERE user_id=$1 AND node_id='desk'`, p.UserID)
			default:
				change("second")
			}
			ready := protocol.TurnReadyPayload{OK: true}
			must(ws.WriteJSON(hostEnvelope(protocol.TurnReady, first, ready)))
			if mode == "one change" || mode == "two changes" {
				received := make(chan protocol.Message, 1)
				go func() {
					var m protocol.Message
					if ws.ReadJSON(&m) == nil {
						received <- m
					}
				}()
				var second protocol.Message
				select {
				case code := <-done:
					t.Fatalf("returned %d instead of checking the changed selection", code)
				case second = <-received:
				case <-time.After(4 * time.Second):
					t.Fatal("second selection check missing")
				}
				var payload protocol.TurnOfferPayload
				must(json.Unmarshal(second.Payload, &payload))
				if second.Type != protocol.TurnOffer || second.RequestID == first.RequestID || second.TurnID != first.TurnID || payload.Model != "second" {
					t.Fatal("retry lost turn identity or ignored model")
				}
				if mode == "two changes" {
					change("first")
				}
				must(ws.WriteJSON(hostEnvelope(protocol.TurnReady, second, ready)))
				if mode == "one change" {
					assertAsyncCode(t, done, 202)
					start := readAgentProbeFrame(t, ws)
					var body protocol.TurnStartPayload
					must(json.Unmarshal(start.Payload, &body))
					if start.Type != protocol.TurnStart || start.RequestID != second.RequestID || body.Model != "second" {
						t.Fatal("wrong model started")
					}
					text := "reply"
					must(ws.WriteJSON(hostEnvelope(protocol.TurnFinish, start, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
					if readAgentProbeFrame(t, ws).Type != protocol.TurnCommitted {
						t.Fatal("reply not committed")
					}
					if !exists(ctx, a.db, `SELECT FROM session_messages WHERE session_id=$1 AND role='user' HAVING count(*)=1`, session) {
						t.Fatal("duplicate owner message")
					}
					return
				}
			}
			assertAsyncCode(t, done, 409)
			if exists(ctx, a.db, `SELECT FROM session_messages WHERE session_id=$1`, session) {
				t.Fatal("started despite stale authorization")
			}
		})
	}
}
