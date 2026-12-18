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
	page := a.upkeepExcerptSources(ctx, a.db, user, bot, nil, 1024, nil)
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

func TestProjectSecretSource(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	for _, order := range []string{"forward", "reverse", "failed", "denied"} {
		t.Run(order, func(t *testing.T) {
			f, _, mid := personalFixture(t)
			c := f.a.calls[f.sender]
			c.SourceMessageID, c.sourceGuard = mid, &sourceGuard{}
			f.a.calls[f.sender] = c
			x, y := id()[:14], id()[:14]
			user, db, ctx := f.p.UserID, f.a.db, f.ctx
			exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, f.project, c.Bot)
			exec(ctx, db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, x+" 与 "+y)
			if order == "reverse" {
				x, y = y, x
			}
			attempt := func(text string, status int) {
				t.Helper()
				f.tool(f.sender, "use_action", map[string]any{"action": "projects.create", "input": map[string]string{"name": "新项目", "description": text}}, status)
				for _, field := range []string{"description", "context_note", "relation_description"} {
					data := map[string]any{"code": f.code, field: text}
					if field == "context_note" {
						data["append_context_note"] = true
					}
					f.tool(f.sender, "use_action", map[string]any{"action": "projects.update", "input": data}, status)
					f.tool(f.sender, "propose_project_relation", map[string]any{"action": "link_existing", "code": f.code, field: text}, status)
				}
			}
			save := func(handle, target, value string, status int) {
				f.tool(f.sender, "use_action", map[string]any{"action": "secrets.save", "input": map[string]string{"handle": handle, "kind": "env", "target_name": target, "value": value}}, status)
			}
			save("ci", "FIRST", x, 201)
			attempt("记录 "+x, 400)
			switch order {
			case "failed":
				save("next", "PATH", y, 400)
			case "denied":
				f.tool(f.sender, "protect_secret_source", map[string]any{"tag": sourceTag([]byte(f.sender), y)}, 200)
			default:
				save("next", "SECOND", y, 201)
			}
			for _, v := range []string{x, y} {
				attempt("核对 "+v, 400)
			}
			f.tool(f.sender, "use_action", map[string]any{"action": "projects.update", "input": map[string]string{"code": f.code, "description": "凭据代号 ci", "context_note": "只用 ci", "relation_description": "核对 ci"}}, 200)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions) AND (SELECT count(*) FROM projects)=1")
			f.send(f.sender, f.bots[1], nil, 202)
			j, _ := f.claim()
			view := j.Prompt + strings.Join(f.a.projectNotes(ctx, db, user, c.Bot), "") + string(f.a.lookupProjects(ctx, db, f.p, "", "", c.Bot))
			if strings.Contains(view, x) || strings.Contains(view, y) || !strings.Contains(j.Prompt, "凭据代号 ci") {
				t.Fatal("unsafe project context")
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
	note := map[string]any{"note": "说明：" + value}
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
	f.tool(up, "remember_fact", map[string]any{"fact": "unsafe\n" + value}, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE strpos(body,$1)>0)", value)
	must(filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() && strings.Contains(memoryContents(t, path), value) {
			t.Error("plaintext persisted in memory file")
		}
		return err
	}))
}

func TestProjectSourceAfterWrite(t *testing.T) {
	f, _, mid := personalFixture(t)
	ctx, a, user := f.ctx, f.a, f.p.UserID
	c := a.calls[f.sender]
	c.SourceMessageID, c.sourceGuard = mid, &sourceGuard{}
	a.calls[f.sender] = c
	say := func(s string) { exec(ctx, a.db, "UPDATE session_messages SET content=$2 WHERE id=$1", mid, s) }
	say("请新建项目春游计划")
	project := f.tool(f.sender, "use_action", map[string]any{"action": "projects.create", "input": map[string]any{"name": "春游计划"}}, 201)
	say("项目说明改成三月出发，代号 spring，职责是行程规划")
	f.tool(f.sender, "use_action", map[string]any{"action": "projects.update", "input": map[string]any{"code": project["code"], "description": "三月出发", "context_note": "代号 spring", "relation_description": "行程规划"}}, 200)
	exec(ctx, a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, f.project, c.Bot)
	value := id() + "中文"
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "description": value, "context_note": "内容 " + value, "relation_description": value}, 200)
	f.tool(f.sender, "save_memory", map[string]any{"note": "短行 " + value}, 200)
	f.tool(f.sender, "save_memory", map[string]any{"note": strings.Repeat("记", 89) + value + strings.Repeat("记", 400)}, 200)
	say("保存 " + value)
	a.protectSecretSource(ctx, c, value, "", secretTag{})
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "description": a.runtimeSecret}, 400)
	f.send(f.sender, f.bots[1], nil, 202)
	j, _ := f.claim()
	check := func(text string) {
		t.Helper()
		if strings.Contains(text, value[:6]) || !strings.Contains(text, "[redacted]") {
			t.Fatal("source not isolated")
		}
	}
	check(j.Prompt)
	check(strings.Join(a.projectNotes(ctx, a.db, user, c.Bot), ""))
	check(string(a.lookupProjects(ctx, a.db, f.p, "", "", c.Bot)))
	check(string(mustJSON(a.searchWorkspaceTool(ctx, c, input{"query": mustJSON(f.code), "scope": mustJSON("projects")}))))
	check(a.hotPage(ctx, a.db, c))
	setupNightlyScheduleFixture(t, f)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,turn_id) VALUES($1,$2,'user',$3,'{"owner_workbench":true}',$4)`, id(), f.origin, value, id())
	attempt, claim := a.claimMemoryUpkeep(ctx, defaultUpkeepScheduleForTest(t), user, c.Bot, nil)
	if claim != upkeepClaimed {
		t.Fatal("missing upkeep")
	}
	check(attempt.payload["memory"].(string))
	check(attempt.payload["message"].(string))
}
