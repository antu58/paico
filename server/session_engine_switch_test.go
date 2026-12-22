package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSessionHandoffHistoryBudget(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user := a.testOwner(t, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner"}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	session := a.createChatSession(ctx, a.db, p, bot, "context budget")
	turn := id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", session, turn)
	call := callContext{Actor: p, Bot: bot, Session: session, Turn: turn, SourceMessageID: id()}
	mid, source := id(), id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,thinking,turn_id,queue_input,reply_to_message_id)
		VALUES($1,$2,'user','','',$3,'{"owner_workbench":true}',NULL),($4,$2,'assistant','收到','private reasoning',$3,'{}',$1)`, mid, session, source, id())
	for _, name := range []string{"plan.png", "gone.png", "/private/path.png", "sk-historysecret123.png"} {
		exec(ctx, a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind,deleting)
			VALUES($1,$2,$3,$4,$5,$1,'private batch','private upload',$6,'image/png',10,'image',$6='gone.png')`, id(), user, bot, session, mid, name)
	}
	card := func() string {
		key := id()
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text))`, key, session, source)
		return key
	}
	for i, summary := range []string{"构建通过\nprivate log", "构建通过", "failed result", "pending result", "/private/data", "secret=private", "sk-historysecret123"} {
		key := id()
		exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,message_id,status,root_origin)
			VALUES($1,$2,$3,'fixture-host','codex','private task',$4,$5,'running','owner_workbench')`, user, key, bot, session, card())
		status := "succeeded"
		if i == 2 {
			status = "failed"
		}
		exec(ctx, a.db, "UPDATE workers SET status=$2,log_summary=$3 WHERE id=$1", key, status, summary)
		if i != 3 {
			exec(ctx, a.db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1", key)
		}
	}
	peer, key := id(), id()
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'peer','file','avatar.webp')`, user, peer)
	peerSession := a.createChatSession(ctx, a.db, p, peer, "peer")
	exec(ctx, a.db, `INSERT INTO task_cards(user_id,id,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,root_id,status,description)
		VALUES($1,$2,$3,$4,$5,$6,$7,$2,'running','private request')`, user, key, bot, session, card(), peer, peerSession)
	exec(ctx, a.db, "UPDATE task_cards SET status='done',result_summary='校验完成' WHERE id=$1", key)
	exec(ctx, a.db, "UPDATE task_cards SET status='done' WHERE reply_to_card_id=$1", key)
	actual := a.handoffPrompt(ctx, a.db, call, "current", "", true)
	for _, want := range []string{"image (image/png): plan.png", "[redacted]", "device result: \"构建通过\"", "pai result: \"校验完成\""} {
		if strings.Count(actual, want) != 1 {
			t.Fatalf("missing or duplicate %q", want)
		}
	}
	for _, bad := range []string{"private", "gone.png", "failed result", "pending result", "historysecret"} {
		if strings.Contains(actual, bad) {
			t.Fatal("unsafe handoff", bad)
		}
	}
	other := call
	other.historyAudience = digest("foreign")
	if a.handoffPrompt(ctx, a.db, other, "current", "", true) != "current" {
		t.Fatal("metadata crossed audience")
	}
	exec(ctx, a.db, `UPDATE session_messages SET queue_input=queue_input||'{"sensitive":[]}' WHERE id=$1`, mid)
	if a.handoffPrompt(ctx, a.db, call, "current", "", true) != "current" {
		t.Fatal("sensitive source leaked")
	}
	for i := 0; i < 205; i++ {
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, id(), session, fmt.Sprintf("history-%03d", i))
	}
	actual = a.handoffPrompt(ctx, a.db, call, "current", "", true)
	if strings.Count(actual, "user:") != 200 || strings.Contains(actual, "history-004") || !strings.Contains(actual, "history-005") ||
		!strings.Contains(actual, "history-204") || !strings.Contains(actual, handoffTruncated) || strings.Index(actual, "history-005") >= strings.Index(actual, "history-204") {
		t.Fatal("count or chronology limit violated")
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'user',$3,clock_timestamp(),'{"owner_workbench":true}')`, id(), session, strings.Repeat("中文😀", 20000)+"newest-tail")
	actual = a.handoffPrompt(ctx, a.db, call, "current", "", true)
	if !utf8.ValidString(actual) || len(actual)-len("current") > handoffMaxBytes || !strings.Contains(actual, "newest-tail") || !strings.Contains(actual, handoffTruncated) {
		t.Fatal("UTF-8 byte limit violated", len(actual))
	}
}
