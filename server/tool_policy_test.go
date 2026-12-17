package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Exercise write tools with the same live owner lease as a real conversation.
func testOwnerToolTurn(ctx context.Context, a *app, p actor, bot string) callContext {
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Tool test"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	return callContext{Actor: p, Bot: bot, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: session, Turn: turn, Until: p.Expires}
}

func TestLegacyToolChatReadOnly(t *testing.T) {
	f := newEllaFixture(t)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Token, Memory string
			Mode          string   `json:"memory_mode"`
			Write         string   `json:"workspace_write_mode"`
			Key           string   `json:"audience_key"`
			History       string   `json:"history_audience"`
			Project       string   `json:"project_id"`
			Allowed       []string `json:"allowed_tools"`
		}
		must(json.NewDecoder(r.Body).Decode(&payload))
		if payload.Write != "none" {
			t.Error("legacy write mode")
		}
		if payload.Project == "" {
			if !slices.Contains(payload.Allowed, "lookup_nodes") || payload.Memory == "" || payload.Mode != "read_only" || len(payload.Key) != 64 || payload.History != payload.Key {
				t.Error("missing private read projection")
			}
			f.tool(payload.Token, "read_memory_index", nil, 200)
		} else {
			if payload.Project != f.project || payload.Memory != "" || len(payload.Allowed) != 3 || !slices.Contains(payload.Allowed, "lookup_projects") || !slices.Contains(payload.Allowed, "lookup_bots") {
				t.Error("unexpected project projection")
			}
			f.tool(payload.Token, "list_project_tasks", nil, 200)
			f.tool(payload.Token, "list_project_tasks", map[string]any{"project_id": id()}, 403)
			for _, name := range []string{"request_external_admission", "read_memory_index", "lookup_nodes"} {
				f.tool(payload.Token, name, nil, 403)
			}
		}
		f.tool(payload.Token, "save_memory", map[string]any{"note": "blocked"}, 403)
		for _, name := range payload.Allowed {
			if !readOnlyCollaborationTool(name) {
				t.Error("legacy write grant", name)
			}
		}
		for _, action := range []string{
			`{"action":"devices.rename","input":{"device":"desk","alias":"changed"}}`,
			`{"action":"cards.send","input":{"to":"device:desk","description":"fixture"}}`,
			`{"action":"projects.create","input":{"name":"changed"}}`,
		} {
			req := httptest.NewRequest("POST", "/internal/tools/use_action", strings.NewReader(action))
			req.Header.Set("Authorization", "Bearer "+payload.Token)
			res := httptest.NewRecorder()
			f.a.handler().ServeHTTP(res, req)
			if res.Code != 403 {
				t.Errorf("unguarded write: %s (%d)", action, res.Code)
			}
		}
		jsonOut(w, 200, map[string]string{"text": "ok"})
	}))
	defer model.Close()
	f.a.runtimeURL = model.URL
	req := httptest.NewRequest("POST", "/api/v1/bots/"+f.bots[0]+"/tool-chat", strings.NewReader(`{"message":"read only"}`))
	req.SetPathValue("id", f.bots[0])
	w := httptest.NewRecorder()
	f.a.chat(w, req.WithContext(context.WithValue(req.Context(), contextKey{}, f.p)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "ok") {
		t.Fatal(w.Code, w.Body)
	}
	_, err := f.a.chatRun(f.ctx, f.p, f.bots[0], "bound", "full", f.project)
	must(err)
	f.fact("SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND coalesce(alias,'')=''", f.p.UserID)
	// A transport/parser error must not become the legacy HTTP message.
	f.a.runtimeURL = "://invalid-runtime"
	bad := httptest.NewRequest("POST", "/", strings.NewReader(`{"message":"read only"}`))
	bad.SetPathValue("id", f.bots[0])
	w = httptest.NewRecorder()
	f.a.chat(w, bad.WithContext(context.WithValue(bad.Context(), contextKey{}, f.p)))
	if w.Code != 503 || strings.Contains(w.Body.String(), "invalid-runtime") || !strings.Contains(w.Body.String(), `"code":"MODEL_REJECTED"`) {
		t.Fatal("unsafe runtime error")
	}
}

func TestToolGrantCeiling(t *testing.T) {
	for _, tc := range []struct {
		name        string
		call        callContext
		allow, deny []string
	}{
		{"direct", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"save_memory", "create_project_task", "search_workspace"}, []string{"remember_fact", "update_item", "create_pai", "forward_to_session", "list_workers", "update_collaboration_progress", "rename_device", "mount_skill"}},
		{"stateless", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct"},
			nil, []string{"dispatch_worker", "rename_device", "mount_skill", "save_memory", "create_schedule"}},
		{"forwarded", callContext{Permission: "plain_chat", RootOrigin: originIM, Collaboration: true, Session: id(), Turn: id()},
			nil, []string{"list_project_tasks", "lookup_projects", "lookup_bots", "create_pai", "save_memory", "update_project_task", "search_workspace", "mount_skill"}},
		{"unadmitted owner root", callContext{Permission: "plain_chat", RootOrigin: originOwner, Session: id(), Turn: id()},
			nil, []string{"search_workspace", "save_memory", "read_memory_index", "dispatch_worker", "save_secret", "export_secret_card"}},
		{"shared project", callContext{Permission: "read_only", Project: id(), RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"lookup_projects", "list_project_tasks"}, []string{"read_memory_index", "save_memory", "save_secret", "export_secret_card", "update_project", "dispatch_worker", "send_to_bot"}},
		{"webhook", callContext{Permission: "plain_chat", External: true, Webhook: webhookTurn{ID: id(), Permission: "analyze_only"}},
			[]string{"request_external_admission"}, []string{"dispatch_worker", "send_to_bot", "read_memory_topic", "update_project_task"}},
		{"upkeep", callContext{Permission: "memory_upkeep", Turn: id()},
			[]string{"remember_fact", "forget_fact"}, []string{"update_session_title", "save_memory", "create_skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"is_secretary": true, "has_connectors": true, "memory_audience": originOwner, "owner_memory_write": true, "search_restricted": false}
			c := tc.call
			c.issueTools(payload)
			names := payload["allowed_tools"].([]string)
			for _, name := range tc.allow {
				if !slices.Contains(names, name) {
					t.Errorf("missing %s", name)
				}
			}
			for _, name := range tc.deny {
				if slices.Contains(names, name) {
					t.Errorf("unexpected %s", name)
				}
			}
			slices.Sort(names)
			if len(slices.Compact(names)) != len(names) {
				t.Fatal("duplicate operation")
			}
		})
	}
}
