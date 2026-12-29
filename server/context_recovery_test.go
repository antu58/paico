package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestContextDamagedCorrection(t *testing.T) {
	for _, name := range []string{"badNewest", "badNewestOldUnhidden", "badNewestCorrectionDeleted", "onlyCheckpoint", "onlyCheckpointDeleted"} {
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
				if strings.HasPrefix(name, "badNewest") {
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
			if name == "badNewestOldUnhidden" {
				f.markContext(rows[0].ID)
			}
			if strings.HasSuffix(name, "Deleted") {
				exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", rows[1].ID)
			} else {
				f.markContext(rows[1].ID)
			}
			check := func() {
				t.Helper()
				h := read()
				if !strings.Contains(h, `"coverage_gap":true`) || strings.Contains(h, old) || strings.Contains(h, correction) || strings.Contains(h, rows[1].ID) || !strings.Contains(h, "未答原文") {
					t.Errorf("lost gap or revived invalid evidence: %s", h)
				}
			}
			check()
			exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{context_snapshot,version}','99') WHERE session_id=$1 AND queue_input->>'context_cursor'=$2`, f.origin, rows[1].ID)
			if name == "badNewestOldUnhidden" {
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

func TestContextWindowRecovery(t *testing.T) {
	for _, name := range []string{"control", "clear", "reconnect", "epoch"} {
		t.Run(name, func(t *testing.T) {
			f := topicTest{newCollaborationFixture(t)}
			f.contextModel("sonnet", 200000)
			for i := range 20 {
				q := f.contextMessage(f.origin, fmt.Sprintf("Q%02d-%s", i, strings.Repeat("甲", 355)))
				turn := id()
				exec(f.ctx, f.a.db, "UPDATE session_messages SET turn_id=$1 WHERE id=$2", turn, q)
				exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id) VALUES($1,$2,'assistant',$3,$4,$5)`, id(), f.origin, fmt.Sprintf("A%02d-%s", i, strings.Repeat("乙", 307)), turn, q)
			}
			next := f.contextPeer(protocol.MaxContextBytes)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			talk := func(label string) (hostPacket, protocol.TurnStartPayload) {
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
			if name == "reconnect" {
				f.a.connectTestHost(t, f.p)
			}
			if name == "epoch" {
				exec(f.ctx, f.a.db, "UPDATE bots SET host_epoch=host_epoch+1 WHERE id=$1", f.bots[0])
				f.a.syncHosts(f.p)
				queueEventually(t, func() bool {
					return f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].storage(f.bots[0], first.HostEpoch+1) == "ready"
				})
			}
			f.contextModel("sonnet", 16<<10)
			if name == "clear" {
				f.clearContextCache()
			}
			m, limited := talk("limited")
			if limited.Model != large.Model || limited.EngineGeneration != large.EngineGeneration || len(limited.History) >= 40 || name == "reconnect" && first.ConnectionID == m.ConnectionID || name == "epoch" && first.HostEpoch == m.HostEpoch {
				t.Fatal("missing temporary downgrade or host change")
			}
			f.contextModel("sonnet", 200000)
			_, again := talk("large again")
			var count int
			must(f.a.db.QueryRowContext(f.ctx, `SELECT count(*) FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction'`, f.origin).Scan(&count))
			t.Logf("history=%d/%d/%d compactions=%d", len(large.History), len(limited.History), len(again.History), count)
			if count != 0 || len(again.History) != 44 || !bytes.Equal(mustJSON(large.History), mustJSON(again.History[:40])) {
				t.Fatal("temporary downgrade changed the shared history")
			}
		})
	}
}
