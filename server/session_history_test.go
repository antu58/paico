package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

var historyObservers sync.Map

func TestSessionHistory(t *testing.T) {
	f := topicFixture(t, "开头")
	a, p, ctx, main, bot := f.a, f.p, f.ctx, f.main(), f.bots[0]
	a.gatewayIP = "127.0.0.1"
	path := "/api/v1/sessions/" + main + "/history"
	preview := func() string {
		t.Helper()
		return platformObject(t, callPlatformAs(t, a, p.Subject, "GET", path, "getSessionHistory", "", false, 200))["version"].(string)
	}
	clear := func(v string, status int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatformAs(t, a, p.Subject, "DELETE", path+"?version="+v, "clearSessionHistory", "", false, status))
	}
	read := func(cursor string) map[string]any {
		url, op := "/api/v1/workspace?message_limit=30&history_id="+main, "workspaceSnapshot"
		if cursor != "" {
			url, op = "/api/v1/workspace/delta?since="+cursor+"&domains=sessions&session_ids="+main+"&message_limit=30", "workspaceDelta"
		}
		return platformObject(t, callPlatformAs(t, a, p.Subject, "GET", url, op, "", false, 200))
	}
	clear(preview(), 409)
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL,last_message_preview='开头',unread_count=1 WHERE id=$1", main)
	other := f.create(bot, "独立话题")
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','独立消息')", id(), other)
	old := preview()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,engine_switch,queue_input) VALUES($1,$2,'system','旧摘要','{}','{"context_cursor":"before","context_fence":"before"}')`, id(), main)
	clear(old, 409)
	files := host.SessionStore{State: t.TempDir(), Service: "test", User: p.UserID, Node: "desk"}
	write := func() string {
		t.Helper()
		var generation string
		tx(ctx, a.db, func(q *sql.Tx) { generation = sessionDirectory(ctx, q, p.UserID, bot, main, files.Node) })
		dir, err := files.Directory(bot, main, generation, true, "tmp")
		must(err)
		defer dir.Close()
		must(dir.WriteFile("design.html", []byte("<p>preview</p>"), 0600))
		return filepath.Join(dir.Name(), "design.html")
	}
	oldFile := write()
	exec(ctx, a.db, `INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,'过期回复')`, p.UserID, main, id(), id())
	worker := f.worker(main, bot, "desk", "succeeded")
	exec(ctx, a.db, `UPDATE workers SET session_ref='native-reference',resume_history='[{}]' WHERE id=$1`, worker)
	invalidated := make(chan protocol.Message, 4)
	historyObservers.Store(a, invalidated)
	defer historyObservers.Delete(a)
	check := func(session string) {
		t.Helper()
		select {
		case m := <-invalidated:
			if m.SessionID != session || m.BotID != bot || m.ConnectionID == "" {
				t.Fatal("invalidation scope")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing host.invalidate")
		}
	}
	base := read("")["cursor"].(string)
	v := preview()
	stranger := id()
	a.initUser(ctx, stranger)
	callPlatformAs(t, a, stranger, "GET", path, "getSessionHistory", "", false, 403)
	callPlatformAs(t, a, stranger, "DELETE", path+"?version="+v, "clearSessionHistory", "", false, 403)
	callPlatformAs(t, a, p.Subject, "DELETE", path+"?version="+v+"&node_id=desk", "clearSessionHistory", "", false, 400)
	search := func() int {
		return a.workspaceSearch(ctx, p, parseSearchOptions("开头", "messages", "", "", "", 50), nil).Counts["messages"]
	}
	if search() == 0 {
		t.Fatal("history not searchable before clear")
	}
	reply := clear(v, 200)
	check(main)
	if search() != 0 {
		t.Fatal("cleared history still searchable")
	}
	through, ok := reply["history_cleared_through"].(float64)
	if !ok || through <= 0 || reply["pending"] != true {
		t.Fatal("missing offline cleanup or cutoff", reply)
	}
	if clear(v, 200)["history_cleared_through"] != through {
		t.Fatal("retried clear moved cutoff")
	}
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND is_main AND title='Origin' AND last_message_preview='' AND unread_count=0", main)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='独立消息'", other)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 UNION ALL SELECT FROM pending_outputs WHERE session_id=$1)", main)
	f.fact("SELECT FROM host_bot_cleanup WHERE node_id='desk' AND bot_id LIKE $1", bot+":"+main+":%")
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM host_bot_cleanup WHERE bot_id=$1)", bot)
	f.fact("SELECT FROM host_bot_cleanup WHERE node_id='desk' AND bot_id=$1", bot+":"+main+":worker:"+worker)
	f.fact("SELECT FROM workers WHERE id=$1 AND session_ref='' AND resume_history='[]'", worker)
	for _, cursor := range []string{"", base} {
		found := false
		for _, s := range read(cursor)["sessions"].([]any) {
			session := s.(map[string]any)
			if session["id"] == main {
				found = session["history_cleared_through"] == through
			}
		}
		if !found {
			t.Fatal("snapshot or delta lost clear")
		}
	}
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','新内容')", id(), main)
	clear(v, 409)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND position>$2 AND content='新内容'", main, through)
	if clear(preview(), 200)["history_cleared_through"].(float64) <= through {
		t.Fatal("cutoff did not advance")
	}
	check(main)
	f.fact("SELECT count(*) FROM session_intent_receipts WHERE session_id=$1 AND scope='history-clear' HAVING count(*)=1", main)
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+main, "deleteChatSession", "", false, 409)
	f.a.changeTopic(ctx, p, other, true, nil)
	path = "/api/v1/sessions/" + other + "/history"
	clear(preview(), 200)
	check(other)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NOT NULL", other)
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+other, "deleteChatSession", "", false, 204)
	check(other)
	path = "/api/v1/sessions/" + id() + "/history"
	callPlatformAs(t, a, p.Subject, "GET", path, "getSessionHistory", "", false, 403)
	clear(v, 403)

	// The offline generation and the first new turn can contain the same filename.
	newFile := write()
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatal("offline file lost before registration")
	}
	a.connectHostWithStore(t, p, false, files)
	queueEventually(t, func() bool {
		return !exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND starts_with(bot_id,$3) AND strpos(bot_id,':worker:')=0", p.UserID, files.Node, bot+":"+main+":")
	})
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("receipt preceded physical cleanup")
	}
	if raw, err := os.ReadFile(newFile); err != nil || string(raw) != "<p>preview</p>" {
		t.Fatal("replay damaged the replacement generation")
	}
	// This fixture cannot retire a native session. Its refused receipt must remain pending.
	f.fact("SELECT FROM host_bot_cleanup WHERE node_id='desk' AND bot_id=$1", bot+":"+main+":worker:"+worker)
}
