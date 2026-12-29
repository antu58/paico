package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestContextDamagedCorrection(t *testing.T) {
	for _, name := range []string{"sensitive", "edited", "deleted", "validOldUnhidden", "badNewest", "badNewestOldUnhidden", "badNewestCorrectionDeleted", "onlyCheckpoint", "onlyCheckpointDeleted"} {
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			const old, correction = "决定周五直接群发。", "更正，先别发。"
			var rows []contextQuote
			for _, text := range []string{old, correction} {
				r := contextRow{id: f.contextMessage(f.origin, text), role: "user", text: text}
				must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", r.id).Scan(&r.position))
				r.sentences(func(q contextQuote) { rows = append(rows, q) })
			}
			pending := f.contextMessage(f.origin, "未答原文")
			exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), pending)
			c := callContext{Actor: f.p, Bot: f.bots[0], Session: f.origin}
			tx(f.ctx, f.a.db, func(db *sql.Tx) {
				store := func(n int, choice string) {
					s, ok := selectedSnapshot([]byte(choice), rows[:n], false)
					if !ok {
						t.Fatal("invalid selection")
					}
					end := rows[n-1]
					recordContext(f.ctx, db, c, &contextPoint{through: end.ID, position: end.position, count: n, snapshot: s})
				}
				if !strings.HasPrefix(name, "onlyCheckpoint") {
					store(1, `{"pick":[["decisions",1]],"replace":[]}`)
				}
				store(2, `{"pick":[["decisions",1],["corrections",2]],"replace":[[2,1]]}`)
			})
			c.SourceMessageID = f.contextMessage(f.origin, "下一步")
			read := func() string {
				restored := app{db: f.a.db}
				var history string
				tx(f.ctx, f.a.db, func(db *sql.Tx) {
					x := &hostTurn{call: c, pendingInputs: []string{pending}, maxContextBytes: protocol.MaxContextBytes}
					history = string(mustJSON(restored.ownerContext(f.ctx, db, x, nil, 32000, protocol.MaxContextBytes)))
				})
				return history
			}
			if h := read(); !strings.Contains(h, "superseded_by") || !strings.Contains(h, correction) {
				t.Fatal("missing original correction", h)
			}
			if name == "validOldUnhidden" {
				// Existing reference snapshots have no separate integrity field.
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input-'context_fence','{context_snapshot,version}','1') WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
				if h := read(); !strings.Contains(h, "superseded_by") || !strings.Contains(h, correction) {
					t.Fatal("legacy correction lost")
				}
			}
			if strings.HasSuffix(name, "OldUnhidden") {
				f.markContext(rows[0].ID)
			}
			if name == "edited" {
				exec(f.ctx, f.a.db, "UPDATE session_messages SET content='变更' WHERE id=$1", rows[1].ID)
			} else if name == "deleted" || strings.HasSuffix(name, "Deleted") {
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", rows[1].ID)
			} else {
				f.markContext(rows[1].ID)
			}
			check := func() {
				t.Helper()
				h := read()
				if !strings.Contains(h, `"coverage_gap":true`) || strings.Contains(h, old) || strings.Contains(h, correction) || name != "edited" && strings.Contains(h, rows[1].ID) || !strings.Contains(h, "未答原文") {
					t.Errorf("lost gap or revived invalid evidence: %s", h)
				}
			}
			check()
			if name == "validOldUnhidden" {
				exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'sensitive' WHERE id=$1", rows[0].ID)
				check()
			}
			exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_snapshot,version}','99') WHERE session_id=$1 AND queue_input->>'context_cursor'=$2`, f.origin, rows[1].ID)
			if strings.HasSuffix(name, "OldUnhidden") {
				check()
				exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'sensitive' WHERE id=$1", rows[0].ID)
			}
			check()
			// With no usable cursor and no saved position, even raw fallback
			// must leave the uncertain prefix out and keep the unanswered input.
			exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_snapshot'-'context_cursor' WHERE session_id=$1 AND queue_input->>'context_cursor'=$2`, f.origin, rows[1].ID)
			check()
		})
	}
}

func (f topicTest) clearContextCache() {
	f.a.gatewayIP = "127.0.0.1"
	url := "/api/v1/sessions/" + f.origin + "/cache"
	version := platformObject(f.t, callPlatformAs(f.t, f.a, f.p.Subject, "GET", url, "getSessionCache", "", false, 200))["version"].(string)
	callPlatformAs(f.t, f.a, f.p.Subject, "DELETE", url+"?version="+version, "clearSessionCache", "", false, 200)
}

func (f topicTest) contextExchange(question, answer string) (string, string) {
	q, a, turn := f.contextMessage(f.origin, question), id(), id()
	exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", turn, q)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id) VALUES($1,$2,'assistant',$3,$4,$5)`, a, f.origin, answer, turn, q)
	return q, a
}

func (f topicTest) longExchanges() {
	for i := range 20 {
		f.contextExchange(fmt.Sprintf("Q%02d-%s", i, strings.Repeat("甲", 355)), fmt.Sprintf("A%02d-%s", i, strings.Repeat("乙", 307)))
	}
}

func (f topicTest) restartCore() topicTest {
	old := f.a
	conn := old.hosts(f.ctx, old.db, f.p)["fixture-host"].conn
	must(conn.ws.Close())
	select {
	case <-conn.host.done:
	case <-time.After(4 * time.Second):
		f.t.Fatal("connection did not end")
	}
	fresh := &app{db: old.db, root: old.root, calls: map[string]callContext{}, sourceSecret: old.sourceSecret}
	fresh.recoverChatTurns(f.ctx)
	fresh.connectTestHost(f.t, f.p)
	return topicTest{&collaborationFixture{t: f.t, ctx: f.ctx, a: fresh, p: f.p, bots: f.bots, origin: f.origin}}
}

func TestContextWindowRecovery(t *testing.T) {
	for _, name := range []string{"control", "clear", "reconnect", "epoch", "clearTwice", "clearReconnect",
		"restartWide", "restartNarrow", "clearRestartNarrow", "secondRestart", "damagedBudget", "legacyRestart", "changeModel"} {
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("sonnet", 200000)
			f.longExchanges()
			next := f.contextPeer(protocol.MaxContextBytes)
			talk := func(label string) (hostPacket, protocol.TurnStartPayload) {
				api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
				api.send(label, "queue", nil, 202)
				m, d := f.readParts(next)
				reply := "done"
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
				next(protocol.TurnCommitted)
				return m, d
			}
			first, large := talk("large")
			if len(large.History) != 40 {
				t.Fatal("incomplete initial view")
			}
			if strings.HasPrefix(name, "clear") {
				f.clearContextCache()
			}
			if name == "legacyRestart" {
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_budget'-'context_generation' WHERE session_id=$1`, f.origin)
			}
			restart := func() {
				f = f.restartCore()
				next = f.contextPeer(protocol.MaxContextBytes)
			}
			if strings.Contains(strings.ToLower(name), "restart") {
				restart()
			}
			if name == "reconnect" || name == "clearReconnect" {
				f.a.connectTestHost(t, f.p)
			}
			if name == "epoch" {
				exec(f.ctx, f.a.db, "UPDATE bots SET host_epoch=host_epoch+1 WHERE id=$1", f.bots[0])
				f.a.syncHosts(f.p)
				queueEventually(t, func() bool {
					return f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].storage(f.bots[0], first.HostEpoch+1) == "ready"
				})
			}
			if name == "changeModel" {
				f.contextModel("new-model", 16<<10)
				_, small := talk("first small")
				if small.EngineGeneration == large.EngineGeneration {
					t.Fatal("model generation unchanged")
				}
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=0`, f.origin)
				talk("stable small")
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=1`, f.origin)
				return
			}
			window := 16 << 10
			if name == "restartWide" {
				window = 200000
			}
			f.contextModel("sonnet", window)
			m, limited := talk("limited")
			if limited.Model != large.Model || limited.EngineGeneration != large.EngineGeneration || limited.Provider != large.Provider || limited.Engine != large.Engine || limited.ContextWindow != window ||
				(window == 200000 && len(limited.History) != 42) || (window != 200000 && len(limited.History) >= 40) ||
				strings.HasSuffix(strings.ToLower(name), "reconnect") && first.ConnectionID == m.ConnectionID || name == "epoch" && first.HostEpoch == m.HostEpoch {
				t.Fatal("unexpected route, window or host")
			}
			want := 44
			if name == "clearTwice" || name == "secondRestart" || name == "damagedBudget" {
				if name == "clearTwice" {
					f.clearContextCache()
				} else {
					if name == "damagedBudget" {
						exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_budget}','null') WHERE session_id=$1 AND turn_id=$2 AND role='user'`, f.origin, m.TurnID)
					}
					restart()
					f.contextModel("sonnet", 16<<10)
				}
				if _, again := talk("narrow again"); len(again.History) >= 40 {
					t.Fatal("second small view missing")
				}
				want += 2
			}
			f.contextModel("sonnet", 200000)
			_, again := talk("large again")
			var count int
			must(f.a.db.QueryRowContext(f.ctx, `SELECT count(*) FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin).Scan(&count))
			t.Logf("history=%d/%d/%d compactions=%d", len(large.History), len(limited.History), len(again.History), count)
			if count != 0 || len(again.History) != want || !bytes.Equal(mustJSON(large.History), mustJSON(again.History[:40])) {
				t.Fatal("temporary downgrade changed the shared history")
			}
		})
	}
}

func TestContextHiddenAnswer(t *testing.T) {
	for _, mode := range []string{"onlyBadSnapshot", "onlyHiddenAnswer", "badAndHiddenAnswer", "badAndDeletedAnswer", "badOldUnhidden", "badAndNoCursor", "validGapAndHiddenAnswer", "lostLink", "lostLinkAndFence", "legacyLostLink", "deletedAnswerOnly",
		"fenceRollback", "cursorRollback", "chainMiddle", "chainLast"} {
		t.Run(mode, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("long", 200000)
			_ = f.contextMessage(f.origin, "start")
			const old = "决定周五直接群发。"
			const correction = "更正，先别发。"
			const pending = "这条还没回复。"
			const final = "以新稿为准，等签字。"
			messages := []string{old, correction}
			choice := `{"pick":[["decisions",1],["corrections",2]],"replace":[[2,1]]}`
			if strings.HasPrefix(mode, "chain") {
				messages = append(messages, final)
				choice = `{"pick":[["decisions",1],["corrections",2],["constraints",3]],"replace":[[2,1],[3,2]]}`
			}
			var quotes []contextQuote
			var answers []string
			var boundary int64
			for _, text := range messages {
				mid, answer := f.contextExchange(text, "已记录。")
				row := contextRow{id: mid, text: text, role: "user"}
				answers = append(answers, answer)
				must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", row.id).Scan(&row.position))
				row.sentences(func(q contextQuote) { quotes = append(quotes, q) })
				must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", answer).Scan(&boundary))
				f.fact("SELECT FROM session_messages origin WHERE origin.id=$1 AND "+ownerExchangeComplete, row.id)
			}
			snap, ok := selectedSnapshot([]byte(choice), quotes, mode == "validGapAndHiddenAnswer")
			if !ok || len(snap.Refs) != len(messages) || snap.Refs[0].SupersededBy != snap.Refs[1].key() {
				t.Fatal("expected an explicit replacement")
			}
			c := callContext{Actor: f.p, Bot: f.bots[0], Session: f.origin}
			waiting := f.contextMessage(f.origin, pending)
			exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", id(), waiting)
			tx(f.ctx, f.a.db, func(db *sql.Tx) {
				recordContext(f.ctx, db, c, &contextPoint{through: answers[len(answers)-1], position: boundary, count: len(answers) * 2, snapshot: snap})
			})
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'context_cursor'=$2 HAVING count(*)=1", f.origin, answers[len(answers)-1])
			if mode == "badOldUnhidden" {
				f.markContext(quotes[0].ID)
			}
			if mode == "chainLast" {
				f.markContext(quotes[2].ID)
			} else {
				f.markContext(quotes[1].ID)
			}
			if mode == "badAndDeletedAnswer" || mode == "deletedAnswerOnly" {
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", answers[0])
			} else if mode != "onlyBadSnapshot" {
				f.markContext(answers[0])
			}
			switch mode {
			case "fenceRollback":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_fence,position}',to_jsonb($2::bigint)) WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin, quotes[0].position-1)
			case "cursorRollback":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input-'context_snapshot','{context_cursor}',to_jsonb($2::text)) WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin, quotes[0].ID)
			case "lostLink", "lostLinkAndFence", "legacyLostLink":
				if mode == "legacyLostLink" {
					exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input-'context_fence','{context_snapshot,version}','1') WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
				}
				if mode == "lostLinkAndFence" {
					exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_fence' WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
				}
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input #- '{context_snapshot,refs,0,superseded_by}' WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
			case "badAndNoCursor":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'context_snapshot'-'context_cursor' WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
			case "onlyBadSnapshot", "badAndDeletedAnswer", "badAndHiddenAnswer", "badOldUnhidden":
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_snapshot,version}','99') WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
			}
			if mode == "badOldUnhidden" {
				exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=queue_input-'sensitive' WHERE id=$1", quotes[0].ID)
			}
			next := f.contextPeer(protocol.MaxContextBytes)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.send("核对这件事", "queue", nil, 202)
			m, d := f.readParts(next)
			text := string(mustJSON(d.History))
			if !strings.Contains(text, "\"coverage_gap\":true") || !strings.Contains(text, pending) || strings.Contains(text, correction) || strings.Contains(text, final) != (mode == "chainMiddle") {
				t.Error("gap, true pending input or hidden correction was mishandled")
			}
			n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
			n.host.mu.Lock()
			x := n.host.turns[m.TurnID]
			n.host.mu.Unlock()
			x.delivery.Lock()
			onlyPending := slices.Equal(x.pendingInputs, []string{waiting})
			x.delivery.Unlock()
			if strings.Contains(text, old) || !onlyPending {
				t.Error("superseded instruction became active or admitted as pending input", text, x.pendingInputs)
			}
			answer := "done"
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
			next(protocol.TurnCommitted)
		})
	}
}

// Fault at the actual snapshot insert during a normal foreground reply.
func TestContextCheckpointCommit(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "ok"
		if fail {
			name = "snapshotError"
		}
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("tiny", 16<<10)
			f.longExchanges()
			if fail {
				exec(f.ctx, f.a.db, "ALTER TABLE session_messages ADD CONSTRAINT qa_refuse_snapshot CHECK (NOT (queue_input ? 'context_compaction'))")
			}
			next := f.contextPeer(protocol.MaxContextBytes)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.send("test commit", "queue", nil, 202)
			m, body := f.readParts(next)
			if len(body.History) == 0 || !strings.Contains(string(body.History[0]), "summary") {
				t.Fatal("no real cut")
			}
			n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
			n.host.mu.Lock()
			x := n.host.turns[m.TurnID]
			n.host.mu.Unlock()
			if x.compaction == nil {
				t.Fatal("expected compaction")
			}
			text := "answer survived"
			must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
			committed := next(protocol.TurnCommitted)
			var ack protocol.TurnCommittedPayload
			must(json.Unmarshal(committed.Payload, &ack))
			if ack.Status != "succeeded" {
				t.Fatal("answer not committed")
			}
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent' AND content=$3 HAVING count(*)=1", f.origin, m.TurnID, text)
			if !fail {
				tx(f.ctx, f.a.db, func(db *sql.Tx) { recordContext(f.ctx, db, x.call, x.compaction) })
			}
			want := 1
			if fail {
				want = 0
			}
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=$2", f.origin, want)
			f.fact("SELECT FROM event_outbox WHERE user_id=$1 AND type='message.created' AND payload ? 'context_compaction' HAVING count(*)=$2", f.p.UserID, want)
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", f.origin)
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='user'
 AND (queue_input ? 'context_fence')=$3 AND (queue_input->>'context_budget')::int=$4`, f.origin, m.TurnID, !fail, x.normalBudget)
			f.fact(`SELECT FROM event_outbox e JOIN event_outbox r ON r.transaction_id=e.transaction_id AND r.user_id=e.user_id
 JOIN session_messages a ON a.id=r.resource_id WHERE a.session_id=$1 AND a.turn_id=$2 AND a.role='assistant'
 AND e.type='message.created' AND e.resource_id=a.reply_to_message_id HAVING count(*)=1`, f.origin, m.TurnID)
			if !fail {
				exec(f.ctx, f.a.db, `DELETE FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin)
				f.contextModel("tiny", 200000)
				api.send("after lost checkpoint", "queue", nil, 202)
				after, view := f.readParts(next)
				h := string(mustJSON(view.History))
				if !strings.Contains(h, `"coverage_gap":true`) || strings.Contains(h, "Q00-") || !strings.Contains(h, "Q19-") {
					t.Error("missing checkpoint reopened a completed prefix or dropped the active suffix")
				}
				must(after.send(hostEnvelope(protocol.TurnFinish, after.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &text})))
				next(protocol.TurnCommitted)
			}
			t.Logf("snapshot_injected_failure=%v answer=1 events=%d", fail, want)
		})
	}
}

func TestContextRevisionScope(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	archive := f.contextMessage(f.origin, "unused")
	ref := f.contextMessage(f.origin, "quoted")
	cursor := f.contextMessage(f.origin, "cursor")
	tail := f.contextMessage(f.origin, "recent")
	c := callContext{Actor: f.p, Bot: f.bots[0], Session: f.origin, SourceMessageID: f.contextMessage(f.origin, "current")}
	p := contextPoint{through: cursor, count: 3}
	must(f.a.db.QueryRowContext(f.ctx, "SELECT position FROM session_messages WHERE id=$1", cursor).Scan(&p.position))
	contextRow{id: ref, role: "user", text: "quoted"}.sentences(func(q contextQuote) {
		q.Section = "goals"
		p.snapshot, _ = snapshotQuotes([]contextQuote{q}, false)
	})
	tx(f.ctx, f.a.db, func(db *sql.Tx) { recordContext(f.ctx, db, c, &p) })
	stamp := func() string { return contextRevision(f.ctx, f.a.db, c, 0) }
	prior := stamp()
	for _, mid := range []string{archive, ref, cursor, tail, c.SourceMessageID, contextRecordID(c.Session, cursor)} {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET content=content||'x' WHERE id=$1", mid)
		after := stamp()
		if (after == prior) != (mid == archive) {
			t.Errorf("wrong delivery scope for %s (archived=%t)", mid, mid == archive)
		}
		prior = after
	}
}
