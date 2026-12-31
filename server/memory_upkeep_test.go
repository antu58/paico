package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// Exercise the real node connection, including JSON escaping and Host v1's frame limit.
func upkeepReader(f *collaborationFixture) func(any) protocol.UpkeepResultPayload {
	f.t.Helper()
	f.t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f.idle()
	n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
	next := f.observeHost()
	return func(cursor any) protocol.UpkeepResultPayload {
		f.t.Helper()
		m := protocol.Message{Type: protocol.UpkeepContext, ConnectionID: n.generation, BotID: f.bots[0], HostEpoch: 1, RequestID: id(), Payload: mustJSON(cursor)}
		f.a.hostFrame(f.ctx, n, m)
		frame := next(protocol.UpkeepResult)
		var result protocol.UpkeepResultPayload
		if !matchesHost(m, frame.Message) || !frame.FitsHostFrame() || json.Unmarshal(frame.Payload, &result) != nil || !result.Enabled {
			f.t.Fatal("invalid upkeep result")
		}
		return result
	}
}

func TestMemoryUpkeepCursor(t *testing.T) {
	f := newCollaborationFixture(t)
	read := upkeepReader(f)
	topic := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "另一个话题")
	at := time.Date(2026, 1, 14, 23, 4, 5, 123456000, time.UTC)
	add := func(i int, session string) string {
		key := fmt.Sprintf("%032x", i)
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
		VALUES($1,$2,'user',$3,'{"owner_workbench":true}',$4)`, key, session, fmt.Sprint(i), at)
		return key
	}
	first, anchor := add(1, f.origin), add(2, topic)
	type legacy struct {
		AfterMessage string `json:"after_message"`
		Limit        int    `json:"limit"`
	}
	check := func(cursor any, expected string, count int) json.RawMessage {
		t.Helper()
		r := read(cursor)
		var old legacy
		var stamp struct {
			At string `json:"after_message_at"`
		}
		must(json.Unmarshal(r.Next, &old))
		must(json.Unmarshal(r.Next, &stamp))
		got, err := time.Parse(time.RFC3339Nano, stamp.At)
		if len(r.Messages) != count || old.AfterMessage != expected || err != nil || !got.Equal(at) {
			t.Errorf("wrong cursor or count: rows=%d expected=%d anchor=%t timestamp=%t", len(r.Messages), count, old.AfterMessage == expected, got.Equal(at))
		}
		return r.Next
	}
	next := check(legacy{first, 1}, anchor, 1)
	check(legacy{anchor, 1}, anchor, 0) // Upgrade even on a quiet day.
	after := add(3, f.origin)
	f.a.deleteSession(f.ctx, f.p, topic, nil)
	next = check(next, after, 1)
	check(next, after, 0)
	// A v1 host that discarded the optional timestamp must not replay old rows.
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	r := read(legacy{anchor, 1})
	var old legacy
	must(json.Unmarshal(r.Next, &old))
	if len(r.Messages) != 0 || old.AfterMessage != after || !strings.Contains(logs.String(), "reason=missing_legacy_anchor") || strings.Contains(logs.String(), anchor) {
		t.Fatal("deleted legacy anchor must re-anchor without replay or ID disclosure")
	}
	check(old, add(4, f.origin), 1)
}

func TestMemoryUpkeepLateReply(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, a, bot := f.ctx, f.a, f.bots[0]
	api := foregroundTestAPI{t, a, f.p, bot, f.origin}
	early := api.queued("早排队晚答复", nil)
	f.idle()
	exec(ctx, a.db, "UPDATE bot_sessions SET is_main=true WHERE id=$1", f.origin)
	busy := a.createChatSession(ctx, a.db, f.p, f.bots[1], "占用账号队列")
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2,active_turn_expires_at=now()+interval '1 hour' WHERE id=$1", busy, id())
	if a.foregroundDispatcher().claimAccount(ctx, f.p.UserID) != nil {
		t.Fatal("unexpected queue claim")
	}
	finish := func(next func(string) hostPacket) {
		t.Helper()
		m := next(protocol.TurnStart)
		answer := "ok"
		must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &answer})))
		next(protocol.TurnCommitted)
	}
	api.session = a.createChatSession(ctx, a.db, f.p, bot, "先答复")
	next := f.observeHost()
	late := api.send("晚发早答复", "queue", nil, 202)["message_id"].(string)
	finish(next)
	read := upkeepReader(f)
	page := read(protocol.UpkeepContextPayload{Limit: 1})
	if len(page.Messages) != 1 || !bytes.Contains(page.Messages[0], []byte(late)) {
		t.Fatal("expected only the completed exchange")
	}
	if len(read(protocol.UpkeepContextPayload{AfterMessage: late, Limit: 1}).Messages) != 0 {
		t.Fatal("ID-only cursor replayed completed exchange")
	}
	a.deleteSession(ctx, f.p, api.session, nil)
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,active_turn_expires_at=NULL,status='idle' WHERE id=$1", busy)
	job := a.foregroundDispatcher().claimAccount(ctx, f.p.UserID)
	if job == nil || job.messageID != early {
		t.Fatal("queued turn not claimed")
	}
	next = f.observeHost()
	a.runBackgroundForeground(ctx, job)
	finish(next)
	read = upkeepReader(f)
	page = read(page.Next)
	if len(page.Messages) != 1 || !bytes.Contains(page.Messages[0], []byte(early)) {
		t.Fatal("late successful reply skipped after deleted cursor")
	}
	if len(read(page.Next).Messages) != 0 {
		t.Fatal("replayed completed exchange")
	}
	version := historyVersion(ctx, a.db, f.p.UserID, f.origin)
	callPlatformAs(t, a, f.p.Subject, "DELETE", "/api/v1/sessions/"+f.origin+"/history?version="+version, "clearSessionHistory", "", false, 200)
	if len(read(protocol.UpkeepContextPayload{Limit: 64}).Messages) != 0 {
		t.Fatal("deleted evidence resurfaced")
	}
}

func TestMemoryUpkeepOriginal(t *testing.T) {
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f := newCollaborationFixture(t)
	body := "开头约定" + strings.Repeat("中", 3600) + "尾部约定"
	m, next := f.startOwnerTurn(body)
	answer := "ok"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &answer})))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='user' AND queue_input ? 'full_text' AND length(content)=500", m.TurnID)
	// Use the same socket for the request and the artifact response.
	req := m.Message
	req.RequestID, req.SessionID, req.TurnID = id(), "", ""
	must(m.send(hostEnvelope(protocol.UpkeepContext, req, protocol.UpkeepContextPayload{Limit: 1})))
	var out protocol.UpkeepResultPayload
	must(json.Unmarshal(next(protocol.UpkeepResult).Payload, &out))
	if len(out.Messages) != 1 || !bytes.Contains(out.Messages[0], []byte("开头约定")) || !bytes.Contains(out.Messages[0], []byte("尾部约定")) || !bytes.Contains(out.Messages[0], []byte(`"truncated":true`)) {
		t.Fatal("upkeep only saw the stored preview")
	}
	// An unavailable original is not a successful read of the preview.
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{full_text,sha256}',to_jsonb($2::text)) WHERE turn_id=$1 AND role='user'`, m.TurnID, digest("changed"))
	req.RequestID = id()
	must(m.send(hostEnvelope(protocol.UpkeepContext, req, protocol.UpkeepContextPayload{Limit: 1})))
	var failed protocol.UpkeepResultPayload
	must(json.Unmarshal(next(protocol.UpkeepResult).Payload, &failed))
	if failed.Enabled || len(failed.Messages) > 0 || len(failed.Next) > 0 && string(failed.Next) != "null" {
		t.Fatal("unverified original supplied evidence or advanced the cursor")
	}
	// Even a valid original cannot be borrowed by a different session.
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, m.BotID, "不同话题")
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
 SELECT $1,$2,'user',content,jsonb_set(queue_input,'{full_text,sha256}',to_jsonb($3::text)) FROM session_messages WHERE turn_id=$4 AND role='user'`, id(), other, digest(body), m.TurnID)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE turn_id=$1 AND role='user'`, m.TurnID)
	if page := upkeepReader(f)(protocol.UpkeepContextPayload{Limit: 64}); len(page.Messages) > 0 {
		t.Fatal("cross-session or sensitive original entered upkeep")
	}
}

func TestMemoryUpkeepSourceRevocation(t *testing.T) {
	for _, scenario := range []string{"control", "delete", "replace", "pause", "write-control", "write-delete", "write-replace", "write-pause", "write-owner", "write-expired"} {
		t.Run(scenario, func(t *testing.T) {
			change, writing := strings.CutPrefix(scenario, "write-")
			t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
			f := newCollaborationFixture(t)
			a, p, ctx, bot := f.a, f.p, f.ctx, f.bots[0]
			a.gatewayIP = "127.0.0.1"
			a.connectTestHostID(t, p, "source")
			var peer hostPacket
			send := func(node string, epoch int64, tail string) string {
				exec(ctx, a.db, "UPDATE bots SET host_node_id=$2,host_epoch=$3 WHERE id=$1", bot, node, epoch)
				a.syncHosts(p)
				queueEventually(t, func() bool { return a.hosts(ctx, a.db, p)[node].storage(bot, epoch) == "ready" })
				long := node == "source" || !writing
				if long {
					tail = strings.Repeat("文", 2200) + tail
				}
				m, next := f.startOwnerTurn(tail)
				peer = m
				var d protocol.TurnStartPayload
				must(json.Unmarshal(m.Payload, &d))
				answer := "ok"
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &answer})))
				next(protocol.TurnCommitted)
				if long {
					f.fact("SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{full_text,node_id}'=$2 AND length(content)=500", d.MessageID, node)
				}
				return d.MessageID
			}
			first := send("source", 2, "first-tail")
			second := send("fixture-host", 3, "second-tail")
			next := f.observeHost()
			n := a.hosts(ctx, a.db, p)["fixture-host"].conn
			start := mustJSON(protocol.UpkeepContextPayload{Limit: 2})
			req := protocol.Message{Type: protocol.UpkeepContext, ConnectionID: n.generation, BotID: bot, HostEpoch: 3}
			request := func(cursor json.RawMessage) {
				req.RequestID, req.Payload = id(), cursor
				must(peer.send(req))
			}
			receive := func() protocol.UpkeepResultPayload {
				var page protocol.UpkeepResultPayload
				frame := next(protocol.UpkeepResult)
				if !matchesHost(req, frame.Message) || !frame.FitsHostFrame() {
					t.Fatal("unexpected upkeep frame")
				}
				must(json.Unmarshal(frame.Payload, &page))
				return page
			}
			work := func(value string) {
				deviceWorkRequest(t, a, p, "PUT", "/nodes/source/accepting-work", "setDeviceWork", `{"accepting_work":`+value+`}`, 200)
			}
			// A long second message blocks its RPC; a short one lets the page
			// reach the writer. Neither wait may retain the account lock.
			func() {
				n.mu.Lock()
				defer n.mu.Unlock()
				request(start)
				queueEventually(t, func() bool {
					if writing {
						ticket, _ := n.host.upkeep.Load(bot)
						return ticket == req.RequestID
					}
					n.sessionMu.Lock()
					defer n.sessionMu.Unlock()
					for _, v := range n.probePending {
						if v.kind == protocol.ResourceRequest {
							return true
						}
					}
					return false
				})
				switch change {
				case "delete", "replace":
					callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/nodes/source", "deleteNode", "", false, 204)
					if change == "replace" {
						deviceWorkRequest(t, a, p, "POST", "/nodes/register-device", "registerDevice", `{"node_id":"source","name":"New","device_type":"server"}`, 200)
						a.connectTestHostID(t, p, "source")
					}
				case "pause":
					work("false")
				case "owner":
					exec(ctx, a.db, "UPDATE agent_nodes SET owner_subject=$2 WHERE user_id=$1 AND id='source'", p.UserID, id())
				case "expired":
					exec(ctx, a.db, "UPDATE agent_nodes SET connection_expires_at=now() WHERE user_id=$1 AND id='source'", p.UserID)
				}
			}()
			page := receive()
			want := 1
			if change != "delete" && change != "replace" {
				if change != "control" {
					if page.Enabled || len(page.Messages) != 0 || len(page.Next) > 0 && string(page.Next) != "null" {
						t.Fatal("unavailable source supplied evidence or advanced the cursor")
					}
					if change == "pause" {
						work("true")
					} else {
						exec(ctx, a.db, "UPDATE agent_nodes SET owner_subject=$2,connection_expires_at=now()+interval '1 hour' WHERE user_id=$1 AND id='source'", p.UserID, p.Subject)
					}
					request(start)
					page = receive()
				}
				want = 2
				if len(page.Messages) != 2 || !bytes.Contains(page.Messages[0], []byte(first)) || !bytes.Contains(page.Messages[0], []byte("first-tail")) {
					t.Fatal("resume did not restore the original from the same cursor")
				}
			}
			if !page.Enabled || len(page.Messages) != want || !bytes.Contains(page.Messages[want-1], []byte(second)) || !bytes.Contains(page.Messages[want-1], []byte("second-tail")) || bytes.Contains(page.Messages[want-1], []byte("first-tail")) {
				t.Fatal("removed source replayed, or surviving original blocked")
			}
			request(page.Next)
			if last := receive(); !last.Enabled || len(last.Messages) != 0 {
				t.Fatal("surviving original replayed")
			}
		})
	}
}

func TestMemoryUpkeepBudget(t *testing.T) {
	f := newCollaborationFixture(t)
	read := upkeepReader(f)
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	const start, end = "私有开头", "尾部偏好"
	secret := id()
	for i := range 64 {
		text := start + strings.Repeat("<界", 3000) + end
		if i == 0 {
			text = start + strings.Repeat("字", 1364) + " password=" + secret + " " + strings.Repeat("文", 2500) + end
		}
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
		VALUES($1,$2,'user',$3,'{"owner_workbench":true}','2026-01-15T12:30:00Z')`, fmt.Sprintf("%032x", i+1), f.origin, text)
	}
	cursor := json.RawMessage(mustJSON(protocol.UpkeepContextPayload{Limit: 64}))
	seen := map[string]bool{}
	for range 65 {
		page := read(cursor)
		if len(page.Messages) == 0 {
			break
		}
		for _, raw := range page.Messages {
			var item struct {
				ID, Content string
				Truncated   bool
			}
			must(json.Unmarshal(raw, &item))
			if seen[item.ID] || item.ID == fmt.Sprintf("%032x", 1) || !item.Truncated || !strings.HasPrefix(item.Content, start) || !strings.HasSuffix(item.Content, end) ||
				!utf8.ValidString(item.Content) || strings.ContainsRune(item.Content, utf8.RuneError) || len(item.Content) > 8192 || strings.Contains(string(raw), secret) {
				t.Fatal("duplicated, broken, unbounded or unsafe evidence")
			}
			seen[item.ID] = true
		}
		cursor = page.Next
	}
	if len(seen) != 63 {
		t.Errorf("lost eligible long messages: got %d, want 63", len(seen))
	}
	if s := logs.String(); !strings.Contains(s, "filtered=1") || strings.Contains(s, start) || strings.Contains(s, secret) {
		t.Error("missing or unsafe filter diagnostic")
	}
}

func TestMemoryReceiptInvalidation(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("待确认的原始消息")
	answer := "ok"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &answer})))
	var result protocol.TurnCommittedPayload
	must(json.Unmarshal(next(protocol.TurnCommitted).Payload, &result))
	if !result.MemoryWrite {
		t.Fatal("no receipt to revoke")
	}
	n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
	frame := hostEnvelope(protocol.MemoryChanged, m.Message, protocol.MemoryChangedPayload{Added: 1})
	frame.RequestID = result.MessageID
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, m.BotID, "兄弟话题")
	sibling := frame
	sibling.SessionID, sibling.RequestID, sibling.TurnID = other, id(), id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id) VALUES($1,$2,'assistant','ok',$3)`, sibling.RequestID, other, sibling.TurnID)
	n.registerMemory(sibling, protocol.TurnCommittedPayload{MemoryWrite: true, Status: "succeeded", MessageID: sibling.RequestID})
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	upkeep := func() protocol.Message {
		t.Helper()
		req := protocol.Message{Type: protocol.UpkeepContext, RequestID: id(), ConnectionID: n.generation, BotID: m.BotID, HostEpoch: m.HostEpoch, Payload: mustJSON(protocol.UpkeepContextPayload{Limit: 1})}
		f.a.hostFrame(f.ctx, n, req)
		r := next(protocol.UpkeepResult)
		var out protocol.UpkeepResultPayload
		must(json.Unmarshal(r.Payload, &out))
		if !out.Enabled || len(out.Messages) != 1 {
			t.Fatal("missing upkeep evidence")
		}
		return hostEnvelope(protocol.MemoryChanged, req, struct{}{})
	}
	stale := upkeep()
	exec(f.ctx, f.a.db, `UPDATE bots SET memory_updated_at='2026-01-01 UTC' WHERE id=$1`, m.BotID)
	exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE session_id=$1", m.SessionID)
	f.a.invalidateHost(f.p, "", m.BotID, m.SessionID)
	f.a.hostFrame(f.ctx, n, frame)
	f.a.hostFrame(f.ctx, n, stale)
	if exists(f.ctx, f.a.db, "SELECT FROM session_messages WHERE session_id=$1", m.SessionID) ||
		!exists(f.ctx, f.a.db, "SELECT FROM bots WHERE id=$1 AND memory_updated_at='2026-01-01 UTC'", m.BotID) {
		t.Fatal("late receipt recreated chat history or advanced the watermark")
	}
	f.a.hostFrame(f.ctx, n, sibling)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'memory_update'", other)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','新内容','{"owner_workbench":true}')`, id(), other)
	fresh := upkeep()
	exec(f.ctx, f.a.db, `UPDATE bots SET memory_updated_at=NULL WHERE id=$1`, m.BotID)
	f.a.hostFrame(f.ctx, n, fresh)
	f.fact("SELECT FROM bots WHERE id=$1 AND memory_updated_at IS NOT NULL", m.BotID)
	exec(f.ctx, f.a.db, `UPDATE bots SET memory_updated_at=NULL WHERE id=$1`, m.BotID)
	f.a.hostFrame(f.ctx, n, fresh)
	f.fact("SELECT FROM bots WHERE id=$1 AND memory_updated_at IS NULL", m.BotID)
}
