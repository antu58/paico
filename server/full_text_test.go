package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func TestFullTextSearch(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, p, ctx := f.a, f.p, f.ctx
	old := a.hosts(ctx, a.db, p)["fixture-host"].conn
	short := f.contextMessage(f.origin, "合成检索词 旧稿")
	prev, next := f.startOwnerTurn("旧稿" + strings.Repeat("旧", 2400))
	var original protocol.TurnStartPayload
	must(json.Unmarshal(prev.Payload, &original))
	finish := func(m hostPacket, n func(string) hostPacket) {
		reply := "done"
		must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Text: &reply, Status: "succeeded"})))
		n(protocol.TurnCommitted)
	}
	finish(prev, next)
	a.connectTestHostID(t, p, "second-host")
	exec(ctx, a.db, "UPDATE bots SET host_node_id='second-host',host_epoch=host_epoch+1 WHERE id=$1", f.bots[0])
	a.syncHosts(p)
	queueEventually(t, func() bool {
		return a.hosts(ctx, a.db, p)["second-host"].storage(f.bots[0], prev.HostEpoch+1) == "ready"
	})
	var mid string
	for i := 0; i < 8; i++ {
		body := strings.Repeat("新", 2400) + "合成检索词"
		if i == 0 {
			body += " 旧稿"
		}
		msg, n := f.startOwnerTurn(body)
		var d protocol.TurnStartPayload
		must(json.Unmarshal(msg.Payload, &d))
		mid = d.MessageID
		finish(msg, n)
	}
	frame, n := f.startOwnerTurn("查询合成项目")
	defer finish(frame, n)
	h := a.hosts(ctx, a.db, p)["second-host"].conn.host
	h.mu.Lock()
	cc := h.turns[frame.TurnID].call
	h.mu.Unlock()
	a.callsMu.Lock()
	a.calls[f.sender] = cc
	a.callsMu.Unlock()
	query := func() {
		page := f.action("context.read", map[string]any{"query": "合成检索词"}, 200)
		matches := page["matches"].([]any)
		if len(matches) != 8 || page["coverage_gap"] != nil {
			t.Fatalf("matched %d", len(matches))
		}
	}
	query()
	if hits := f.action("context.read", map[string]any{"query": "旧稿"}, 200)["matches"].([]any); len(hits) != 3 {
		t.Fatal("missed online original after first batch")
	}
	must(old.ws.Close())
	queueEventually(t, func() bool {
		return exists(ctx, a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='fixture-host' AND NOT online", p.UserID)
	})
	got := f.action("context.read", map[string]any{"message_id": mid}, 200)["content"].(string)
	if !strings.HasSuffix(got, "合成检索词") {
		t.Fatal("target unavailable")
	}
	query()
	page := f.action("context.read", map[string]any{"query": "旧稿"}, 200)
	hits := page["matches"].([]any)
	if page["coverage_gap"] != true || page["reason"] != "NODE_OFFLINE" || page["warning"] == nil || len(hits) != 2 ||
		hits[0].(map[string]any)["offset"] != float64(2406) || hits[1].(map[string]any)["message_id"] != short {
		t.Fatal("offline original hid other hits or was replaced with its preview")
	}
	f.action("context.read", map[string]any{"message_id": original.MessageID}, 409)
	exec(ctx, a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{full_text,stamp}','"invalid"') WHERE id=$1`, original.MessageID)
	f.action("context.read", map[string]any{"query": "旧稿"}, 403)
	matches := f.action("topics.read", map[string]any{"session_id": f.origin, "query": "合成检索词"}, 200)["matches"].([]any)
	if len(matches) != 8 {
		t.Fatal("topic missed page")
	}
}

func TestFullTextStop(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	m, _ := f.startOwnerBridge("review")
	body := strings.Repeat("段", 2200) + "中断尾记"
	must(m.send(hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: 1, Delta: &body})))
	queueEventually(t, func() bool {
		s := f.a.chatStreams.get(f.p.UserID, f.origin, m.TurnID)
		if s == nil {
			return false
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return string(s.current) == body
	})
	mid := api.call(f.a.stopChatSession, "POST", f.origin, "{}", "", 200)["interrupted_message_id"]
	var n, total int
	must(f.a.db.QueryRow("SELECT length(content),coalesce((queue_input#>>'{full_text,length}')::int,0) FROM session_messages WHERE id=$1 AND interrupted", mid).Scan(&n, &total))
	if n > 500 || total != 2204 {
		t.Errorf("stored=%d meta=%d", n, total)
	}
	f.a.gatewayIP = "127.0.0.1"
	path := "/api/v1/sessions/" + f.origin + "/messages/" + mid.(string) + "/full-text"
	w := callPlatformAs(t, f.a, f.p.Subject, "GET", path, "readMessageFullText", "", false, 200)
	var out struct{ Content string }
	must(json.Unmarshal(w.Body.Bytes(), &out))
	if out.Content != body {
		t.Fatal("lost partial")
	}
	callPlatformAs(t, f.a, f.p.Subject, "DELETE", "/api/v1/sessions/"+f.origin+"/history?version="+historyVersion(f.ctx, f.a.db, f.p.UserID, f.origin), "clearSessionHistory", "", false, 200)
	callPlatformAs(t, f.a, f.p.Subject, "GET", path, "readMessageFullText", "", false, 403)
}

func TestFullTextLifecycle(t *testing.T) {
	// One disconnected source held originals from three independent operations.
	f := topicFixture(t, "owner")
	a, p, ctx, bot := f.a, f.p, f.ctx, f.bots[0]
	a.gatewayIP = "127.0.0.1"
	files := host.SessionStore{State: t.TempDir(), Service: "test", User: p.UserID, Node: "desk"}
	body := strings.Repeat("😀", 2001)
	write := func(bot, session string) string {
		src := fullText{artifactSource: artifactSource{Node: files.Node, Bot: bot, Session: session, Cache: id(), File: "history-" + id() + ".txt", Hash: digest(body)}, Length: 2001}
		m := protocol.Message{UserID: p.UserID, NodeID: files.Node, BotID: bot, SessionID: session, Data: []byte(body), Resource: &protocol.ResourceRPC{Op: "put_artifact", Identity: src.Cache, Artifact: src.File}}
		if code := files.Artifact(m, &protocol.Message{}, nil); code != "" {
			t.Fatal(code)
		}
		dir, err := files.Directory(bot, session, src.Cache, false, "full-text")
		must(err)
		defer dir.Close()
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user',$3,jsonb_build_object('full_text',$4::jsonb))`, id(), session, textOpening(body), string(mustJSON(src)))
		return filepath.Join(dir.Name(), src.File)
	}
	main, topic := f.main(), f.create(bot, "topic")
	other := a.createChatSession(ctx, a.db, p, f.bots[1], "other")
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", main)
	originals := []string{write(bot, main), write(bot, topic), write(f.bots[1], other)}
	tx(ctx, a.db, func(t *sql.Tx) { retireLocalSessionFiles(ctx, t, p.UserID, bot, main, "desk") })
	f.fact("SELECT WHERE NOT EXISTS (SELECT FROM host_bot_cleanup WHERE node_id='desk')")
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+main+"/history?version="+historyVersion(ctx, a.db, p.UserID, main), "clearSessionHistory", "", false, 200)
	a.deleteSession(ctx, p, topic, nil)
	tx(ctx, a.db, func(t *sql.Tx) { a.deleteBotRows(ctx, t, p.UserID, f.bots[1]) })
	f.fact("SELECT count(*) FROM host_bot_cleanup WHERE node_id='desk' HAVING count(*)=3")
	for _, path := range originals {
		if b, err := os.ReadFile(path); err != nil || string(b) != body {
			t.Fatal("offline original missing")
		}
	}
	replacement := write(bot, main)
	a.connectHostWithStore(t, p, false, files)
	queueEventually(t, func() bool { return !exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE node_id='desk'") })
	for _, path := range originals {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("stale history file after reconnect")
		}
	}
	if b, err := os.ReadFile(replacement); err != nil || string(b) != body {
		t.Fatal("reconnect deleted replacement")
	}
}

func TestFullTextQueue(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, p, ctx := f.a, f.p, f.ctx
	api := foregroundTestAPI{t, a, p, f.bots[0], f.origin}
	body := strings.Repeat("甲😀", 12000) + "排队尾文"
	mid := api.queued(body, nil)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND length(content)=500 AND status='queued'", mid)
	next := f.observeHost()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	job := a.foregroundDispatcher().claimAccount(ctx, p.UserID)
	if job == nil {
		t.Fatal("no claim")
	}
	a.runBackgroundForeground(ctx, job)
	frame := next(protocol.TurnStart)
	if !strings.Contains(string(frame.Payload), "排队尾文") || job.message != body {
		t.Fatal("queue lost tail")
	}
	done := strings.Repeat("😀", 2000)
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &done})))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content=$2 AND NOT queue_input ? 'full_text'", frame.TurnID, done)
}

func TestFullText(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	ctx, a, p := f.ctx, f.a, f.p
	a.gatewayIP = "127.0.0.1"
	short := strings.Repeat("😀", 2000)
	d, finish := f.contextTurn(short)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND content=$2 AND NOT queue_input ? 'full_text'", d.MessageID, short)
	finish()
	prefix := strings.Repeat("字", 350) + "。"
	body := prefix + strings.Repeat("😀", 1649) + "尾"
	frame, next := f.startOwnerBridge(body)
	must(json.Unmarshal(frame.Payload, &d))
	if !strings.Contains(string(d.Input), "尾") {
		t.Fatal("current turn lost tail")
	}
	f.fact("SELECT FROM session_messages WHERE id=$1 AND content=$2 AND queue_input ? 'full_text' AND queue_input::text NOT LIKE '%尾%'", d.MessageID, prefix)
	if f.action("context.read", map[string]any{"message_id": d.MessageID}, 200)["content"] != body {
		t.Fatal("context lost tail")
	}
	for _, to := range []string{"owner", "pai:" + f.bots[1], "device:desk"} {
		f.action("cards.send", map[string]any{"to": to, "description": body}, 400)
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE user_id=$1)", p.UserID)
	}
	reply := strings.Repeat("答", 2100) + "结尾"
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND length(content)=500 AND queue_input#>>'{full_text,length}'='2102' AND queue_input::text NOT LIKE '%结尾%'", frame.TurnID)
	read := func(session, mid string, status int) string {
		w := callPlatformAs(t, a, p.Subject, "GET", "/api/v1/sessions/"+session+"/messages/"+mid+"/full-text", "readMessageFullText", "", false, status)
		var out struct{ Content string }
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out.Content
	}
	if read(f.origin, d.MessageID, 200) != body || read(f.origin, foregroundReplyID(f.origin, frame.TurnID), 200) != reply {
		t.Fatal("originals changed")
	}
	stranger := id()
	a.initUser(ctx, stranger)
	callPlatformAs(t, a, stranger, "GET", "/api/v1/sessions/"+f.origin+"/messages/"+d.MessageID+"/full-text", "readMessageFullText", "", false, 403)
	read(a.createChatSession(ctx, a.db, p, f.bots[0], "Other"), d.MessageID, 403)
	tx(ctx, a.db, func(q *sql.Tx) { retireLocalSessionFiles(ctx, q, p.UserID, f.bots[0], f.origin, "fixture-host") })
	if read(f.origin, d.MessageID, 200) != body {
		t.Fatal("cleared original with media")
	}
	_, finish = f.contextTurn("more")
	if matches := f.action("context.read", map[string]any{"query": "结尾"}, 200)["matches"].([]any); len(matches) != 1 {
		t.Fatal("search missed reply tail")
	}
	if f.action("topics.read", map[string]any{"session_id": f.origin, "message_id": d.MessageID}, 200)["content"] != body {
		t.Fatal("topic lost tail")
	}
	finish()
	exec(ctx, a.db, "UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id='fixture-host'", p.UserID)
	w := callPlatformAs(t, a, p.Subject, "GET", "/api/v1/sessions/"+f.origin+"/messages/"+d.MessageID+"/full-text", "readMessageFullText", "", false, 409)
	var offline struct{ Code string }
	must(json.Unmarshal(w.Body.Bytes(), &offline))
	if offline.Code != "NODE_OFFLINE" {
		t.Fatal("offline hint unavailable", w.Body.String())
	}
	f.fact("SELECT FROM ("+projectedMessages+") r WHERE id=$2 AND content=$3 AND full_text_length=$4", p.UserID, d.MessageID, prefix, utf8.RuneCountInString(body))
	version := historyVersion(ctx, a.db, p.UserID, f.origin)
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+f.origin+"/history?version="+version, "clearSessionHistory", "", false, 200)
	read(f.origin, d.MessageID, 403)
}
