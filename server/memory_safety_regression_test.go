package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestUnicodeExcerptOriginalOffsets(t *testing.T) {
	for _, prefix := range []string{"İ", "Ⱥ", "K"} {
		want := "中文e\u0301🙂Needle"
		got := memoryExcerpt(strings.Repeat(prefix, 4000)+want+strings.Repeat("末", 600), "needle")
		if !utf8.ValidString(got) || !strings.Contains(got, want) || len(got) > 1536 {
			t.Fatal(prefix)
		}
	}
}

func TestTopicUpkeepFenceRenameAndSelfReference(t *testing.T) {
	f, dir, _ := personalFixture(t)
	topic := "发布规范"
	f.tool(f.sender, "save_memory", map[string]any{"topic": topic, "note": "验证正文"}, 200)
	patch := func(text string) {
		section := f.tool(f.sender, "read_memory_topic", map[string]any{"topic": topic}, 200)["sections"].([]any)[0].(map[string]any)
		f.tool(f.sender, "save_memory", map[string]any{"action": "update", "section_id": section["section_id"], "expected_revision": section["revision"], "note": text}, 200)
	}
	patch("新版甲")
	index := filepath.Join(dir, "MEMORY.md")
	before := memoryContents(t, index)
	token := personalUpkeepToken(f, "")
	f.tool(token, "read_memory_topic", map[string]any{"topic": topic}, 200)
	patch("新版乙")
	if memoryContents(t, index) != before {
		t.Fatal("test requires unchanged index")
	}
	stale := map[string]any{"topic": topic, "fact": "旧版", "detail": "旧版", "replace_topic": true}
	f.tool(token, "remember_fact", stale, 409)
	f.tool(token, "forget_fact", map[string]any{"topic": topic, "archive_to": "archive"}, 409)
	key := testTopicPath(f, topic)
	path := filepath.Join(dir, key)
	if !strings.Contains(memoryContents(t, path), "新版乙") {
		t.Fatal("lost owner edit")
	}
	f.tool(f.sender, "save_memory", map[string]any{"action": "rename", "topic": topic, "note": "发版红线"}, 200)
	if body := memoryContents(t, index); strings.Contains(body, topic) || !strings.Contains(body, "专题：发版红线") || !strings.Contains(body, key) {
		t.Fatal("stale pointer")
	}
	f.fact("SELECT FROM memory_revisions WHERE status='current' AND topic='' AND body LIKE '%专题：发版红线%'")
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE status='current' AND topic='' AND body LIKE '%专题：发布规范%')")
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1", f.p.UserID)
	token = personalUpkeepToken(f, "")
	f.tool(token, "read_memory_topic", map[string]any{"topic": "发版红线"}, 200)
	idx := parsePersonalIndex(memoryContents(t, index))
	f.tool(token, "demote_fact", map[string]any{"fact": idx.lines[idx.personal[0]], "topic": "发版红线"}, 200)
	if body := memoryContents(t, path); strings.Contains(body, key) || strings.Count(body, "新版乙") != 1 {
		t.Fatal("demotion created self reference")
	}
	// A fresh snapshot does not confer permission to overwrite a locked section.
	exec(f.ctx, f.a.db, "UPDATE memory_revisions SET owner_locked=true WHERE topic<>'' AND status='current'")
	f.tool(token, "read_memory_topic", map[string]any{"topic": "发版红线"}, 200)
	stale["topic"] = "发版红线"
	f.tool(token, "remember_fact", stale, 403)
	if !strings.Contains(memoryContents(t, path), "新版乙") {
		t.Fatal("lost locked section")
	}
}

func TestUpkeepLongMessageAndCatchUp(t *testing.T) {
	c := defaultUpkeepScheduleForTest(t)
	f, _, mid := personalFixture(t)
	count := setupNightlyScheduleFixture(t, f)
	ctx, a, user, bot := f.ctx, f.a, f.p.UserID, f.bots[0]
	at := time.Now().Truncate(time.Millisecond).Add(-time.Hour)
	text := strings.Repeat("Go周一🙂", 440) + "更正：改到周五 16:00"
	exec(ctx, a.db, "UPDATE session_messages SET content=$2,created_at=$3 WHERE id=$1", mid, text, at)
	excerpt, mark := a.upkeepExcerpt(ctx, a.db, user, bot, nil, 8<<10)
	if mark == nil || !mark.Equal(at) || !strings.Contains(excerpt, text) {
		t.Fatal("lost correction")
	}
	// Force a split and verify that no timestamp is acknowledged early.
	page := a.upkeepExcerptSources(ctx, a.db, user, bot, nil, 1024)
	if !page.more || page.mark != nil || page.offsets[mid] <= 0 || !utf8.ValidString(page.text) {
		t.Fatal("partial advance")
	}
	for n := 1; n <= 200; n++ {
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
  VALUES($1,$2,'user',$3,'{"owner_workbench":true}',$4)`, id(), f.origin, fmt.Sprint(n), at.Add(time.Duration(n)*time.Second))
	}
	a.memoryUpkeepCycle(ctx, c)
	if count.Load() != 3 {
		t.Fatal("expected bounded catch-up", count.Load())
	}
	f.fact("SELECT FROM bots WHERE id=$1 AND last_memory_upkeep_message_at=$2", bot, at.Add(200*time.Second))
}

func TestUpkeepTimestampGroupAndPersistedOffset(t *testing.T) {
	f, _, mid := personalFixture(t)
	c := defaultUpkeepScheduleForTest(t)
	setupNightlyScheduleFixture(t, f)
	a, ctx, user, bot := f.a, f.ctx, f.p.UserID, f.bots[0]
	at := time.Now().Truncate(time.Millisecond).Add(-time.Hour)
	body := strings.Repeat("周一🙂", 8500) + "更正为周二"
	exec(ctx, a.db, "UPDATE session_messages SET content=$2,created_at=$3 WHERE id=$1", mid, body, at)
	// A group larger than the page size may also contain a split message.
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
 SELECT md5(n::text),$1,'user',n::text,'{"owner_workbench":true}',$2 FROM generate_series(1,100) n`, f.origin, at)
	var text strings.Builder
	var complete bool
	for range 4 {
		attempt, state := a.claimMemoryUpkeep(ctx, c, user, bot, nil)
		if state != upkeepClaimed {
			t.Fatal("missing page")
		}
		part := attempt.payload["message"].(string)
		if !utf8.ValidString(part) {
			t.Fatal("invalid UTF-8")
		}
		text.WriteString(part)
		if !a.executeMemoryUpkeep(ctx, c, attempt) {
			t.Fatal("review failed")
		}
		if !attempt.more {
			complete = true
			break
		}
		f.fact("SELECT FROM bots WHERE id=$1 AND last_memory_upkeep_message_at IS NULL", bot)
		c.catchUp = true
	}
	if !complete || strings.Count(text.String(), "周一🙂") < 8499 || strings.Count(text.String(), "更正为周二") != 1 {
		t.Fatal("lost or repeated continuation")
	}
	f.fact("SELECT FROM bots WHERE id=$1 AND last_memory_upkeep_message_at=$2", bot, at)
}

func TestLocallyRejectedSecretSource(t *testing.T) {
	f, _, mid := personalFixture(t)
	value := "凭据" + id()
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, "使用 "+value)
	c := f.a.calls[f.sender]
	c.RootOrigin = originOwner
	c.WorkspaceWriteMode = "direct"
	f.a.calls[f.sender] = c
	for _, key := range []string{digest(id()), f.sender} {
		tag := sourceTag([]byte(key), value)
		f.tool(f.sender, "protect_secret_source", map[string]any{"tag": tag}, 200)
		if exists(f.ctx, f.a.db, "SELECT FROM session_messages WHERE id=$1 AND queue_input ? 'sensitive'", mid) != (key == f.sender) {
			t.Fatal("unbound hint")
		}
	}
	f.tool(f.sender, "save_memory", map[string]any{"note": value}, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM user_secrets WHERE user_id=$1)", f.p.UserID)
}

func TestOwnerTurnSecondSecretAfterRedaction(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	for _, outcome := range []string{"saved", "invalid", "local-rejection"} {
		t.Run(outcome, func(t *testing.T) {
			f, dir, mid := personalFixture(t)
			c := f.a.calls[f.sender]
			c.SourceMessageID, c.sourceGuard = mid, &sourceGuard{}
			f.a.calls[f.sender] = c
			first, second := id()[:12], id()[:12]
			const safe = "简报先写结论"
			exec(f.ctx, f.a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, first+" 和 "+second+"；"+safe)
			save := func(handle, target, value string, status int) {
				f.tool(f.sender, "use_action", map[string]any{"action": "secrets.save", "input": map[string]string{"kind": "env", "handle": handle, "target_name": target, "value": value}}, status)
			}
			save("first", "FIRST", first, 201)
			f.fact("SELECT FROM session_messages WHERE id=$1 AND strpos(content,$2)=0 AND queue_input ? 'sensitive'", mid, second)
			for _, text := range []string{second, safe} {
				add := map[string]any{"action": "memory", "input": map[string]string{"op": "add", "text": text}}
				if f.tool(f.sender, "use_action", add, 200)["status"] != "pending" {
					t.Fatal("copy published before second secret was processed")
				}
			}
			switch outcome {
			case "saved":
				save("second", "SECOND", second, 201)
			case "invalid":
				save("second", "PATH", second, 400)
			case "local-rejection":
				f.tool(f.sender, "protect_secret_source", map[string]any{"tag": sourceTag([]byte(f.sender), second)}, 200)
			}
			f.a.finishSourceGuard(f.ctx, c, f.sender, true)
			f.tool(f.sender, "save_memory", map[string]any{"note": second}, 400)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE strpos(body,$1)>0)", second)
			page := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
			if strings.Contains(page, second) || !strings.Contains(page, safe) {
				t.Fatal("incorrect memory after secret review")
			}
		})
	}
}

func TestSecretSourceCrossTurnProtection(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	f, dir, mid := personalFixture(t)
	ctx, a, p := f.ctx, f.a, f.p
	value := "arbitrary" + id()
	original := "使用 " + value + " 完成任务"
	exec(ctx, a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, original)
	exec(ctx, a.db, "UPDATE bot_sessions SET title=$2,last_message_preview=$3 WHERE id=$1", f.origin, textPreview(original, 24), textPreview(original, 160))
	c := callContext{Actor: p, Bot: f.bots[0], Session: f.origin, SourceMessageID: mid, Turn: f.turn, RootOrigin: originOwner, WorkspaceWriteMode: "direct", Permission: "plain_chat", Until: p.Expires, sourceGuard: &sourceGuard{}}
	a.calls[f.sender] = c
	note := map[string]any{"note": "说明：" + value, "topic": "handoff"}
	if f.tool(f.sender, "save_memory", note, 200)["status"] != "pending" {
		t.Fatal("early publication")
	}
	save := map[string]any{"action": "secrets.save", "input": map[string]string{"handle": "fixture", "kind": "env", "target_name": "TEST_KEY", "value": value}}
	f.tool(f.sender, "use_action", save, 201)
	other := id()
	save["input"].(map[string]string)["value"] = other
	f.tool(f.sender, "use_action", save, 409)
	f.tool(f.sender, "save_memory", map[string]any{"note": other}, 400)
	api := foregroundTestAPI{t, a, p, c.Bot, f.origin}
	api.call(a.memory, "POST", c.Bot, string(mustJSON(map[string]string{"content": value})), "", 400)
	f.tool(f.sender, "save_memory", note, 400)
	a.finishSourceGuard(ctx, c, f.sender, true)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND queue_input ? 'sensitive' AND content<>$2", mid, original)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND title<>$2 AND last_message_preview<>$3", f.origin, textPreview(original, 24), textPreview(original, 160))
	f.tool(f.sender, "use_action", map[string]any{"action": "secrets.export_card", "input": map[string]any{"handles": []string{"fixture"}, "note": value}}, 400)
	tx(ctx, a.db, func(q *sql.Tx) {
		finishPlainChatMessageTx(ctx, q, p, f.origin, f.turn, id(), chatModelReply{Text: "reply-excluded"}, true)
	})
	if text, _ := a.upkeepExcerpt(ctx, a.db, p.UserID, c.Bot, nil, 8192); text != "" {
		t.Fatal("sensitive turn selected for review")
	}
	f.nextWorkspaceTurn()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
 VALUES($1,$2,'user','new turn',$3,'{"owner_workbench":true}')`, id(), f.origin, f.turn)
	c.Turn, c.SourceMessageID = f.turn, id()
	if a.handoffPrompt(ctx, c, "fresh", "", true) != "fresh" {
		t.Fatal("sensitive exchange replayed")
	}
	f.tool(f.sender, "save_memory", note, 400)
	f.tool(f.sender, "save_memory", map[string]any{"note": "代号 fixture"}, 200)
	up := personalUpkeepToken(f, "")
	f.tool(up, "remember_fact", map[string]any{"fact": "unsafe", "topic": "test", "detail": value}, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE strpos(body,$1)>0)", value)
	must(filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() && strings.Contains(memoryContents(t, path), value) {
			t.Error("plaintext persisted in memory file")
		}
		return err
	}))
}
