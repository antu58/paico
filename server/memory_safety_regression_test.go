package main

import (
	"database/sql"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	f.tool(f.sender, "save_memory", map[string]any{"note": value}, 403)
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
				f.tool(f.sender, "use_action", add, 403)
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
			f.tool(f.sender, "save_memory", map[string]any{"note": second}, 403)
			mask := f.a.sourceMask(f.ctx, f.a.db, f.p.UserID)
			if mask.text(second) != "[redacted]" || mask.text(first) != "[redacted]" || mask.text(safe) != safe {
				t.Fatal("incorrect source filtering")
			}
			if _, err := os.Stat(filepath.Join(dir, "MEMORY.md")); !os.IsNotExist(err) {
				t.Fatal("Core wrote a private page")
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
					f.tool(f.sender, "propose_project_relation", map[string]any{"action": "link_existing", "code": f.code, field: text}, 403)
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
	f.tool(f.sender, "save_memory", note, 403)
	save := map[string]any{"action": "secrets.save", "input": map[string]string{"handle": "fixture", "kind": "env", "target_name": "TEST_KEY", "value": value}}
	f.tool(f.sender, "use_action", save, 201)
	other := id()
	save["input"].(map[string]string)["value"] = other
	f.tool(f.sender, "use_action", save, 409)
	f.tool(f.sender, "save_memory", map[string]any{"note": other}, 403)
	api := foregroundTestAPI{t, a, p, c.Bot, f.origin}
	api.call(a.memory, "POST", c.Bot, string(mustJSON(map[string]string{"content": value})), "", 405)
	f.tool(f.sender, "save_memory", note, 403)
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
	if a.handoffPrompt(ctx, a.db, c, "fresh", "", true) != "fresh" {
		t.Fatal("sensitive exchange replayed")
	}
	f.tool(f.sender, "save_memory", note, 403)
	mask := a.sourceMask(ctx, a.db, p.UserID)
	if mask.text(value) != "[redacted]" || mask.text(other) != "[redacted]" || mask.text("代号 fixture") != "代号 fixture" {
		t.Fatal("cross-turn masking failed")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("Core retained private directory")
	}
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
	f.tool(f.sender, "save_memory", map[string]any{"note": "短行 " + value}, 403)
	f.tool(f.sender, "save_memory", map[string]any{"note": strings.Repeat("记", 89) + value + strings.Repeat("记", 400)}, 403)
	say("保存 " + value)
	a.protectSecretSource(ctx, c, value, "", secretTag{})
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "description": a.sourceSecret}, 400)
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
	check(a.sourceMask(ctx, a.db, user).text(value))
}

func TestHostSecretSourceCommitAndNightCursor(t *testing.T) {
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f := newCollaborationFixture(t)
	ctx, a := f.ctx, f.a
	secret := id()[:14]
	m, next := f.startOwnerTurn("记录 " + secret)
	var start protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &start))
	n := a.hosts(ctx, a.db, f.p)["fixture-host"].conn
	n.host.mu.Lock()
	call := n.host.turns[m.TurnID].call
	n.host.mu.Unlock()
	a.protectSecretSource(ctx, call, secret, "", secretTag{})
	finish := func(turn hostPacket) protocol.TurnCommittedPayload {
		reply := "done"
		must(turn.send(hostEnvelope(protocol.TurnFinish, turn.Message, protocol.TurnFinishPayload{Seq: 1, Text: &reply, Status: "succeeded"})))
		var ack protocol.TurnCommittedPayload
		must(json.Unmarshal(next(protocol.TurnCommitted).Payload, &ack))
		if ack.Status != "succeeded" || ack.MessageID == "" {
			t.Fatal("no durable reply")
		}
		return ack
	}
	if finish(m).MemoryWrite {
		t.Fatal("credential copied before final verdict")
	}
	api := foregroundTestAPI{t, a, f.p, f.bots[0], f.origin}
	api.send("记住："+secret, "queue", nil, 202)
	following := next(protocol.TurnStart)
	must(json.Unmarshal(following.Payload, &start))
	if start.MemoryMode == "read_write" || strings.Contains(string(following.Payload), secret) || finish(following).MemoryWrite {
		t.Fatal("source leaked across turns")
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if response := api.call(a.memory, method, f.bots[0], string(mustJSON(map[string]string{"content": secret})), "", 405); len(response) > 0 {
			t.Fatal("mutation reflected content")
		}
	}
	var stamp string
	must(a.db.QueryRow("SELECT clock_timestamp()::text").Scan(&stamp))
	for _, v := range []struct {
		text        string
		interrupted bool
	}{
		{"记住：" + strings.Repeat("周", 1000) + "不能截断", false}, {"记住：中断内容", true}, {"记住：周报使用中文", false}, {"记住：另一个约定", false},
	} {
		mid, turn := id(), id()
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at,turn_id) VALUES($1,$2,'user',$3,'{"owner_workbench":true}',$4,$5)`, mid, f.origin, v.text, stamp, turn)
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,reply_to_message_id,turn_id,interrupted) VALUES($1,$2,'assistant','answer',$3,$4,$5)`, id(), f.origin, mid, turn, v.interrupted)
	}
	cursor := protocol.UpkeepContextPayload{Limit: 1}
	read := func() protocol.UpkeepResultPayload {
		frame := m.Message
		frame.SessionID = ""
		frame.TurnID = ""
		frame.RequestID = id()
		must(m.send(hostEnvelope(protocol.UpkeepContext, frame, cursor)))
		var out protocol.UpkeepResultPayload
		must(json.Unmarshal(next(protocol.UpkeepResult).Payload, &out))
		return out
	}
	seen := ""
	for i := 0; i < 8; i++ {
		page := read()
		if !page.Enabled {
			t.Fatal("no night context")
		}
		seen += string(mustJSON(page.Messages))
		prev := cursor.AfterMessage
		must(json.Unmarshal(page.Next, &cursor))
		if cursor.AfterMessage == prev {
			break
		}
	}
	if strings.Count(seen, "周报使用中文") != 1 || strings.Count(seen, "另一个约定") != 1 || strings.Contains(seen, secret) || strings.Contains(seen, "中断") || strings.Contains(seen, "周周") {
		t.Fatal("unsafe night evidence or cursor gap")
	}
	exec(ctx, a.db, "UPDATE users SET memory_upkeep_enabled=false WHERE id=$1", f.p.UserID)
	cursor.AfterMessage = ""
	if page := read(); page.Enabled || len(page.Messages) > 0 {
		t.Fatal("disabled upkeep supplied data")
	}
}
