package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestWorkbenchPassRequiresCurrentOwnerInput(t *testing.T) {
	f := newEllaFixture(t)
	ctx, a := f.ctx, f.a
	base := f.a.calls[f.sender]
	admit := func(c callContext, want bool) {
		t.Helper()
		tx(ctx, a.db, func(t *sql.Tx) { admitWorkspaceOrigin(ctx, t, &c) })
		pass := c.pass()
		if pass.direct != want || pass.original != want || pass.execute != want || (pass.audience == originOwner) != want {
			t.Fatalf("unexpected workbench pass: %+v", pass)
		}
	}
	admit(base, true)
	wrong := base
	wrong.Actor.Subject = id()
	admit(wrong, false)
	f.tool(f.cap(wrong.Actor, base.Bot, f.origin, f.turn), "read_memory_index", nil, 403)
	wrong = base
	wrong.SourceMessageID = id()
	admit(wrong, false)
	for _, kind := range []string{"feishu", "wechat", "webhook"} {
		exec(ctx, a.db, "UPDATE bot_sessions SET connector_kind=$2 WHERE id=$1", f.origin, kind)
		admit(base, false)
		api := foregroundTestAPI{t, a, f.p, base.Bot, f.origin}
		api.call(a.plainChat, "POST", base.Bot, `{"session_id":"`+f.origin+`","message":"check","delivery":"queue","owner_workbench":true,"execute":true}`, "", 403)
		mid := api.queued("check", nil)
		f.fact("SELECT FROM session_messages WHERE id=$1 AND NOT queue_input ? 'owner_workbench'", mid)
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET connector_kind=NULL,active_turn_expires_at=now()-interval '1 second' WHERE id=$1", f.origin)
	admit(base, false)
	f.tool(f.sender, "save_memory", map[string]any{"note": "late"}, 403)
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_expires_at=NULL WHERE id=$1", f.origin)
	exec(ctx, a.db, `UPDATE session_messages SET queue_input=queue_input||'{"source":{"kind":"forward","root_origin":"owner_workbench"}}' WHERE session_id=$1 AND turn_id=$2`, f.origin, f.turn)
	admit(base, false)
	legacy := id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user','legacy','failed',$3)`, legacy, f.origin, id())
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, a, f.p, base.Bot, f.origin}
	api.call(a.retryChatSession, "POST", f.origin, string(mustJSON(map[string]string{"message_id": legacy})), "", 409)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND NOT queue_input ? 'owner_workbench'", legacy)
}

func TestOwnerFollowsUpInCollaborationSession(t *testing.T) {
	for _, finish := range []string{"natural", "explicit"} {
		t.Run(finish, func(t *testing.T) { ownerFollowUp(t, finish == "explicit") })
	}
}

func ownerFollowUp(t *testing.T, explicit bool) {
	f := newEllaFixture(t)
	a, ctx, bot := f.a, f.ctx, f.bots[1]
	f.send(f.sender, bot, nil, 202)
	job := a.collaborationDispatcher().claim(ctx)
	if job == nil || job.Bot != bot {
		t.Fatal("missing collaboration")
	}
	sid := job.Session
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND source_bot_id=$2`, sid, f.bots[0])
	const first, follow = "你的记忆有更新相关内容了吗？", "有结果了吗？"
	const original, added = "周报标题用青松", "简报先写结论"
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token, Message, Memory string
			Tools                  []string `json:"allowed_tools"`
			Mode                   string   `json:"workspace_write_mode"`
			Audience               string   `json:"memory_audience"`
			Key                    string   `json:"audience_key"`
			History                string   `json:"history_audience"`
			Native                 string   `json:"external_session_id"`
		}
		must(json.NewDecoder(r.Body).Decode(&in))
		if in.Audience != originOwner || in.Key != "" || in.History != "" || !slices.Contains(in.Tools, "save_memory") {
			t.Error("internal turn lost owner history or memory")
		}
		if r.URL.Path == "/collaboration-chat" {
			if in.Mode != "continuation" || slices.Contains(in.Tools, "save_secret") {
				t.Error("wrong card authority")
			}
			f.tool(in.Token, "collaboration_turn_valid", nil, 204)
			f.tool(in.Token, "save_memory", map[string]any{"note": original}, 200)
			if explicit {
				f.tool(in.Token, "use_action", map[string]any{"action": "cards.finish", "input": map[string]string{"card_id": job.ID, "summary": "done", "status": "done"}}, 200)
				f.tool(in.Token, "save_memory", map[string]any{"note": "late"}, 403)
			}
			f.tool(in.Token, "collaboration_turn_valid", nil, 204)
		} else {
			for _, tool := range []string{"read_memory_index", "search_workspace", "create_project_task", "send_to_bot", "dispatch_worker", "save_secret", "export_secret_card"} {
				if in.Mode != "direct" || !slices.Contains(in.Tools, tool) {
					t.Errorf("direct turn missing %s", tool)
				}
			}
			if in.Native != "native-b" || !strings.Contains(in.Memory, original) {
				t.Error("native thread or hot page lost")
			}
			if in.Message == first {
				f.tool(in.Token, "save_memory", map[string]any{"note": added}, 200)
			}
			if !strings.Contains(string(mustJSON(f.tool(in.Token, "read_memory_index", nil, 200)["entries"])), added) {
				t.Error("owner edit unavailable")
			}
		}
		answer := "核对完成"
		if explicit && in.Mode == "continuation" {
			answer = ""
		}
		jsonOut(w, 200, map[string]string{"text": answer, "external_session_id": "native-b"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	a.collaborationDispatcher().runJob(ctx, job)
	// Old external receipts can lack an audience tag. Their card's immutable
	// origin must still prevent replay into a cold owner thread.
	turn, old := id(), id()
	exec(ctx, a.db, `INSERT INTO task_cards(user_id,id,root_id,to_bot_id,target_session_id,turn_id,origin,status,description,need_callback)
	 VALUES($1,$2,$2,$3,$4,$5,'external_webhook','done','external',false)`, f.p.UserID, id(), bot, sid, old)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id) VALUES($1,$2,'assistant','external',$3)`, id(), sid, old)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','external-legacy')`, id(), sid)
	api := foregroundTestAPI{t, a, f.p, bot, sid}
	for _, msg := range []string{first, follow} {
		api.send(msg, "queue", nil, 200)
		f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND content=$2 AND queue_input @> '{"owner_workbench":true}' AND history_audience=''`, sid, msg)
	}
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND external_session_id='native-b' AND external_session_audience=''`, sid)
	exec(ctx, a.db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, sid, turn)
	c := callContext{Actor: f.p, Bot: bot, Session: sid, Turn: turn}
	history := a.handoffPrompt(ctx, c, "next", "", true)
	if !strings.Contains(history, first) || !strings.Contains(history, follow) || strings.Contains(history, "external") {
		t.Fatal("unsafe or incomplete handoff")
	}
}

func TestCollaborationTurnProbeRevoked(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, token := f.claim()
	c := f.a.calls[token]
	c.Collaboration, c.Scheduled, c.SourceMessageID = true, true, j.ID
	tx(f.ctx, f.a.db, func(q *sql.Tx) { admitWorkspaceOrigin(f.ctx, q, &c) })
	f.a.calls[token] = c
	f.tool(token, "collaboration_turn_valid", nil, 204)
	f.tool(token, "schedule_turn_valid", nil, 403)
	exec(f.ctx, f.a.db, "UPDATE task_cards SET lease_until=now()-interval '1 second' WHERE id=$1", j.ID)
	f.tool(token, "collaboration_turn_valid", nil, 403)
	f.tool(token, "read_memory_index", nil, 403)
	exec(f.ctx, f.a.db, "UPDATE task_cards SET status='canceled' WHERE id=$1", j.ID)
	f.tool(token, "collaboration_turn_valid", nil, 403)
}
