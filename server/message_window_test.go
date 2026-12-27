package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestMessageWindow(t *testing.T) {
	f := newCollaborationFixture(t)
	get := hostRead(t, f.a)
	// Thousands of equal timestamps force a stable tie break on every page.
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content)
        SELECT md5($1||n::text),$1,'user',n::text FROM generate_series(1,4800) n`, f.origin)
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET unread_count=7 WHERE id=$1`, f.origin)
	var target string
	must(f.a.db.QueryRow("SELECT id FROM session_messages WHERE session_id=$1 AND content='125'", f.origin).Scan(&target))
	path := "sessions/" + f.origin + "/messages?"
	type page struct {
		Items []struct {
			ID, Content string
			Position    int64
		}
		Before string `json:"next_before_cursor"`
		After  string `json:"next_after_cursor"`
		More   bool   `json:"has_more"`
	}
	check := func(query string, first, last int) page {
		t.Helper()
		var p page
		must(json.Unmarshal(get(f.p, path+query, 200), &p))
		if len(p.Items) != last-first+1 || p.More != (first > 1) || (p.Before != "") != p.More || (p.After != "") != (last < 4800) {
			t.Fatalf("window %d..%d: size=%d, previous=%t next=%t", first, last, len(p.Items), p.Before != "", p.After != "")
		}
		for i, m := range p.Items {
			if m.Content != strconv.Itoa(first+i) || m.Position <= 0 || i > 0 && p.Items[i-1].Position >= m.Position {
				t.Fatalf("unstable window at index %d, content %q", i, m.Content)
			}
		}
		return p
	}
	check("message_id="+target, 101, 148)
	p := check("message_limit=5&message_id="+target, 123, 127)
	check("message_limit=1&message_id="+target, 125, 125)
	check("message_limit=5&message_id="+p.Items[0].ID, 121, 125)
	t.Log("4800 messages: target 125 in one request, 5 projected rows")
	exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id IN ($1,$2)", p.Items[0].ID, p.Items[4].ID)
	check("message_limit=5&before_cursor="+url.QueryEscape(p.Before), 118, 122)
	check("message_limit=5&after_cursor="+url.QueryEscape(p.After), 128, 132)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND unread_count=7", f.origin)
	ref := string(get(f.p, path+"message_id="+id(), 404))
	absent := func(p actor, path string) {
		t.Helper()
		if string(get(p, path, 404)) != ref {
			t.Fatal("message existence leaked")
		}
	}
	absent(f.p, path+"message_id="+p.Items[0].ID)
	hidden := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,engine_switch) VALUES($1,$2,'system','internal','{}')`, hidden, f.origin)
	absent(f.p, path+"message_id="+hidden)
	absent(actor{UserID: id(), Subject: id()}, path+"message_id="+target)
	absent(actor{UserID: f.p.UserID, Subject: id()}, path+"message_id="+target)
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Other")
	absent(f.p, "sessions/"+other+"/messages?message_id="+target)
	for _, arg := range []string{"message_id=", "message_id=bad", "message_limit=0", "message_limit=101", "after_cursor=oops", "before_cursor=", "message_id=" + target + "&client_message_id=x", "message_id=" + target + "&message_id=" + target, "message_id=" + target + "&before_cursor=x", "after_cursor=x&before_cursor=y", "message_limit=1&message_limit=2"} {
		get(f.p, path+arg, 400)
	}
	for _, update := range []string{"activated_at=NULL", "activated_at=now(),deleting_at=now()"} {
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET "+update+" WHERE id=$1", f.origin)
		absent(f.p, path+"message_id="+target)
	}
}

type readCounter struct {
	querier
	reads int
}

func (q *readCounter) QueryRowContext(ctx context.Context, sqlText string, args ...any) *sql.Row {
	q.reads++
	return q.querier.QueryRowContext(ctx, sqlText, args...)
}
func (q *readCounter) QueryContext(ctx context.Context, sqlText string, args ...any) (*sql.Rows, error) {
	q.reads++
	return q.querier.QueryContext(ctx, sqlText, args...)
}

func TestConversationBatches(t *testing.T) {
	f := newCollaborationFixture(t)
	changes := workspaceSelection{limit: 48, messageIDs: map[string][]string{}}
	var rows []map[string]string
	var messages, turns []string
	for i := range 12 {
		session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Batch")
		turn, mid := id(), id()
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
		exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user',$3)", mid, session, fmt.Sprint(i))
		messages = append(messages, mid)
		turns = append(turns, turn)
		rows = append(rows, map[string]string{"id": session})
	}
	for i, row := range rows {
		k := i
		if i < 2 {
			k = 1 - i
		} // Crossed pairs must fail even if both columns independently match.
		session := row["id"]
		changes.messageIDs[session] = []string{messages[k]}
		f.a.chatStreams.start(nil, f.p.UserID, f.bots[0], session, turns[k], 1)
		defer f.a.chatStreams.finish(f.p.UserID, session, turns[k], "canceled", "")
	}
	q := &readCounter{querier: f.a.db}
	var got []struct {
		Messages []struct{ ID string }
		Changed  []string `json:"changed_message_ids"`
	}
	must(json.Unmarshal(changes.windowSessions(f.ctx, q, f.p.UserID, mustJSON(rows)), &got))
	if len(got) != len(rows) || q.reads != 1 {
		t.Errorf("%d sessions took %d message reads", len(got), q.reads)
	}
	for i, row := range got {
		if len(row.Changed) != 1 || i < 2 && len(row.Messages) != 0 || i >= 2 && (len(row.Messages) != 1 || row.Messages[0].ID != messages[i]) {
			t.Fatalf("wrong message scope at %d", i)
		}
	}
	q.reads = 0
	streams := f.a.chatStreams.snapshots(f.ctx, q, f.p.UserID)
	if len(streams) != 10 || q.reads != 1 {
		t.Fatalf("got %d stream pairs in %d reads", len(streams), q.reads)
	}
	t.Log("12 sessions: one message query and one stream query, crossed pairs excluded")
}

func TestConversationOrder(t *testing.T) {
	f := newCollaborationFixture(t)
	get := hostRead(t, f.a)
	key := f.origin
	a, b, reply := id(), id(), id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id)
        VALUES($1,$4,'user','A','sent',$5),($2,$4,'user','B','queued',NULL),($3,$4,'assistant','reply','sent',$5)`, a, b, reply, key, f.turn)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET status='sent',turn_id=$2 WHERE id=$1`, b, id())
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET unread_count=1 WHERE id=$1`, key)
	var page struct{ Items []struct{ ID string } }
	must(json.Unmarshal(get(f.p, "sessions/"+key+"/messages?message_limit=3", 200), &page))
	if len(page.Items) != 3 || page.Items[0].ID != a || page.Items[1].ID != reply || page.Items[2].ID != b {
		t.Error("claimed input jumped ahead of the answer")
	}
	var revision int64
	must(f.a.db.QueryRow("SELECT revision FROM bot_sessions WHERE id=$1", key).Scan(&revision))
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET unread_count=2,active_turn_id=$2 WHERE id=$1", key, id())
	read := func(v int64) (int64, int) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", fmt.Sprintf("/read?through_revision=%d", v), nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		req.SetPathValue("id", key)
		f.a.readChatSession(w, req)
		var s struct {
			Revision int64
			Unread   int `json:"unread_count"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &s))
		return s.Revision, s.Unread
	}
	current, count := read(revision)
	if current <= revision || count != 2 {
		t.Fatal("stale receipt cleared newer messages")
	}
	confirmed, count := read(current)
	if confirmed <= current || count != 0 {
		t.Fatal("current receipt failed")
	}
	if v, _ := read(confirmed); v != confirmed {
		t.Fatal("re-reading an unchanged topic emitted a redundant update")
	}
}
