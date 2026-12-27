package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestPaiBootstrapAndCleanup(t *testing.T) {
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false") // This host accepts only setup turns.
	f := newAgentProbeFixture(t)
	ctx, p, a := t.Context(), f.p, f.a
	root := t.TempDir()
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	skill, mcp, recommended := id(), "mcp_"+id(), id()
	exec(ctx, a.db, "INSERT INTO recommended_skills(id,slug,name,content,content_hash) VALUES($1,'test-glossary','Glossary','Glossary',$2)", recommended, digest("Glossary"))
	exec(ctx, a.db, "INSERT INTO skills(user_id,id,name) VALUES($1,$2,'Translation')", p.UserID, skill)
	exec(ctx, a.db, "INSERT INTO mcp_servers(user_id,id,name,url) VALUES($1,$2,'Glossary','https://example.invalid')", p.UserID, mcp)
	builtin := digest(p.UserID + ":user-onboarding")[:32]
	late, workerOnly := id(), id()
	exec(ctx, a.db, "INSERT INTO skills(user_id,id,name,scope) VALUES($1,$2,'Worker only','worker')", p.UserID, workerOnly)
	var calls atomic.Int32
	rt := host.Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
		if d.Origin != "pai_setup" || d.Engine != "claude" || d.Model != "sonnet" || d.Thinking != "medium" || page != "" || len(d.AllowedTools) != 0 || !strings.Contains(string(d.Input), "Translate") || !strings.Contains(string(d.Input), mcp) || strings.Contains(string(d.Input), recommended) || strings.Contains(string(d.Profile), "recommended_ids") || strings.Contains(string(d.Input), "example.invalid") {
			t.Error("wrong setup scope")
		}
		var catalog struct{ Skills []struct{ ID string } }
		must(json.Unmarshal(d.Input, &catalog))
		attempt := calls.Add(1)
		if attempt <= 2 && (len(catalog.Skills) != 1 || catalog.Skills[0].ID != skill) || attempt > 2 && len(catalog.Skills) != 0 {
			t.Error("setup exposed non-personal skills", catalog)
		}
		if attempt == 1 {
			return "invalid", nil
		}
		if attempt == 2 {
			exec(ctx, a.db, "INSERT INTO skills(user_id,id,name) VALUES($1,$2,'Not offered')", p.UserID, late)
		}
		return string(mustJSON(map[string]any{"soul": "Translator", "description_zh": "翻译", "description_en": "Translate", "skill_ids": []string{skill, builtin, recommended, late, workerOnly}, "recommended_ids": []string{recommended}, "mcp_server_ids": []string{mcp, "mcp_" + id()}})), nil
	}}
	connect := func() func() {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/node", f.headers(p.Subject, "nodeSocket"))
		must(err)
		c := host.NewConnection(ws, p.UserID, "desk")
		probes := []protocol.AgentProbeStatus{{Engine: "claude", Found: true, Available: true, Runnable: true, Managed: true, SupportsChat: true, Status: "ready", Version: "2.1.1", Models: []protocol.AgentModelCapability{{ID: "sonnet", SupportedThinkingLevels: []string{"medium"}}}}}
		must(c.Send(protocol.Message{Type: "register", NodeVersion: f.version, UserID: p.UserID, NodeID: "desk", Name: "desk", HostProtocol: 1, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
		r := readAgentProbeFrame(t, ws)
		child, cancel := context.WithCancel(ctx)
		k, err := host.NewKernel(child, root, srv.URL, p.UserID, "desk", r.ConnectionID, rt, c.Send)
		must(err)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer k.Close()
			_ = c.Run(child, host.Loop{Load: idleHostLoad, Handle: k.Handle})
		}()
		stop := sync.OnceFunc(func() {
			cancel()
			c.Close()
			<-done
			queueEventually(t, func() bool {
				return !exists(context.Background(), a.db, "SELECT FROM agent_nodes WHERE id='desk' AND online")
			})
		})
		t.Cleanup(stop)
		queueEventually(t, func() bool { h := a.hosts(ctx, a.db, p)["desk"]; return h != nil && h.readyForBots() })
		return stop
	}
	stop := connect()
	call := func(method, path, op, body string, status int) map[string]any {
		t.Helper()
		w := f.call(p.Subject, method, path, op, body)
		assertProbeHTTP(t, w, status, "")
		if status == 204 {
			return nil
		}
		return platformObject(t, w)
	}
	node := call("GET", "/nodes/desk", "getNode", "", 200)
	if node["ready_for_bots"] != true || node["has_configured_agent"] != true || node["is_cloud_pc"] != false {
		t.Fatal("missing readiness")
	}
	for _, key := range []string{"default_chat_model", "default_worker_model"} {
		v := node[key].(map[string]any)
		effective := node[strings.Replace(key, "default_", "effective_", 1)].(map[string]any)
		if effective["inherited"] != false || effective["reasoning_effort"] != "medium" || v["model"] != "sonnet" || v["provider"] != "anthropic" || v["speed"] != "standard" || v["reasoning"] != "medium" {
			t.Fatal(v)
		}
	}
	if call("GET", "/workspace", "workspaceSnapshot", "", 200)["show_onboarding_guide"] != true {
		t.Fatal("first ready computer suppressed Pai tutorial")
	}
	first := call("POST", "/bots/first", "createFirstPai", `{"name":"Ella","host_node_id":"desk"}`, 201)["bot"].(map[string]any)["id"].(string)
	if !exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND onboarding_complete", p.UserID) {
		t.Fatal("missing completion watermark")
	}
	// Simulate an account created before successful setup persisted the flag.
	exec(ctx, a.db, "UPDATE users SET onboarding_complete=false WHERE id=$1", p.UserID)
	if call("GET", "/workspace", "workspaceSnapshot", "", 200)["show_onboarding_guide"] != false {
		t.Fatal("first Pai did not complete tutorial")
	}
	remove := func(bot string) {
		call("DELETE", "/bots/"+bot, "delete_bots", "", 204)
		page := call("GET", "/workspace", "workspaceSnapshot", "", 200)
		if page["show_onboarding_guide"] != false || len(page["bots"].([]any)) != 0 || page["onboarding"].(map[string]any)["stage"] != "complete" || exists(ctx, a.db, "SELECT FROM bot_sessions WHERE user_id=$1 AND bot_id=$2", p.UserID, bot) {
			t.Fatal("zero-Pai workspace")
		}
	}
	remove(first)
	queueEventually(t, func() bool { return !exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE user_id=$1", p.UserID) })
	// Exercise async creation independently as a new account.
	exec(ctx, a.db, "UPDATE users SET onboarding_complete=false WHERE id=$1", p.UserID)
	const body = `{"name":"Translator","host_node_id":"desk","purpose":"Translate","idempotency_key":"once"}`
	call("POST", "/bots", "create_bots", strings.Replace(body, "Translate\"", " \"", 1), 400)
	result := call("POST", "/bots", "create_bots", body, 201)
	bot := result["id"].(string)
	photo, _ := result["avatar"].(string)
	if !validJellyAvatar(photo, false) {
		t.Fatal("missing default photo during setup")
	}
	if result["setup_status"] != "initializing" {
		t.Fatal("setup skipped")
	}
	if call("POST", "/bots", "create_bots", body, 200)["id"] != bot {
		t.Fatal("duplicate")
	}
	call("POST", "/bots", "create_bots", strings.Replace(body, "Translator", "Different", 1), 409)
	queueEventually(t, func() bool {
		return exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND setup_status='failed' AND setup_error<>''", bot)
	})
	if call("GET", "/workspace", "workspaceSnapshot", "", 200)["show_onboarding_guide"] != true {
		t.Fatal("failed setup completed tutorial")
	}
	call("POST", "/bots/"+bot+"/retry-setup", "retryBotSetup", "{}", 202)
	queueEventually(t, func() bool { return exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND setup_status='ready'", bot) })
	if !exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND avatar=$2", bot, photo) {
		t.Fatal("default photo changed on retry")
	}
	if !exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND onboarding_complete", p.UserID) {
		t.Fatal("successful retry did not complete tutorial")
	}
	call("POST", "/bots/"+bot+"/retry-setup", "retryBotSetup", "{}", 409)
	if exists(ctx, a.db, "SELECT FROM skills WHERE user_id=$1 AND recommended_skill_id=$2 UNION ALL SELECT FROM bot_skills WHERE bot_id=$3 AND skill_id<>$4", p.UserID, recommended, bot, skill) {
		t.Fatal("setup installed or bound a skill outside the personal catalog")
	}
	row := call("GET", "/bots/"+bot, "get_bots", "", 200)
	model := row["effective_chat_model"].(map[string]any)
	if model["inherited"] != true || model["inherited_from"] != "device" || row["description_zh"] != "翻译" || row["description_en"] != "Translate" || row["inherited"] != true || len(row["mcp_server_ids"].([]any)) != 1 || calls.Load() != 2 || !exists(ctx, a.db, "SELECT FROM bot_skills WHERE bot_id=$1 AND skill_id=$2", bot, skill) || !exists(ctx, a.db, "SELECT FROM event_outbox WHERE resource_id=$1 AND type='bot.updated'", bot) {
		t.Fatal("setup result incomplete")
	}
	files, _ := filepath.Glob(filepath.Join(root, "hosts", "*", bot, "SOUL.md"))
	if len(files) != 1 {
		t.Fatal("missing SOUL.md")
	}
	data, err := os.ReadFile(files[0])
	if err != nil || string(data) != "Translator\n" {
		t.Fatal("wrong soul")
	}
	dir := filepath.Dir(files[0])
	if data, err := os.ReadFile(filepath.Join(dir, "MEMORY.md")); err != nil || len(data) != 0 {
		t.Fatal("missing or nonempty initial memory")
	}
	if _, err := os.Stat(filepath.Join(dir, "memory.sqlite")); !os.IsNotExist(err) {
		t.Fatal("unexpected SQLite primary")
	}
	stop()
	remove(bot)
	if !exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE bot_id=$1", bot) {
		t.Fatal("missing tombstone")
	}
	if exists(ctx, a.db, "SELECT FROM bot_skills WHERE bot_id=$1 UNION ALL SELECT FROM bot_mcp_servers WHERE bot_id=$1", bot) {
		t.Fatal("deleted Pai retained mounts")
	}
	if call("POST", "/bots", "create_bots", body, 409)["code"] != "node_offline" {
		t.Fatal("offline admission")
	}
	connect()
	queueEventually(t, func() bool {
		_, err := os.Stat(filepath.Dir(files[0]))
		return os.IsNotExist(err) && !exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE bot_id=$1", bot)
	})
	exec(ctx, a.db, "UPDATE skills SET deleted_at=now() WHERE user_id=$1 AND id IN ($2,$3)", p.UserID, skill, late)
	empty := call("POST", "/bots", "create_bots", `{"name":"开发派派","host_node_id":"desk","purpose":"Translate","idempotency_key":"empty"}`, 201)["id"].(string)
	queueEventually(t, func() bool { return exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND setup_status='ready'", empty) })
	a.refreshBuiltinSkills(ctx)
	if exists(ctx, a.db, "SELECT FROM bot_skills WHERE bot_id=$1 UNION ALL SELECT FROM skills WHERE user_id=$2 AND recommended_skill_id=$3", empty, p.UserID, recommended) {
		t.Fatal("empty personal catalog must not install or mount skills, including on restart")
	}
	t.Run("TemporaryHistory", func(t *testing.T) {
		add := func(bot, status string) string {
			session := a.createChatSession(ctx, a.db, p, bot, "draft")
			key := id()
			exec(ctx, a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'draft',$5)", p.UserID, key, bot, session, status)
			return key
		}
		ordinary := add(empty, "done")
		const request = `{"name":"Paper boat","host_node_id":"desk","purpose":"Translate","idempotency_key":"boat","temporary":true}`
		call("POST", "/bots", "create_bots", strings.Replace(request, "true", `"true"`, 1), 400)
		temp := call("POST", "/bots", "create_bots", request, 201)["id"].(string)
		if replay := call("POST", "/bots", "create_bots", request, 200); replay["id"] != temp || replay["temporary"] != true {
			t.Fatal("temporary setup retry lost its retention policy")
		}
		call("POST", "/bots", "create_bots", strings.Replace(request, "true", "false", 1), 409)
		call("PATCH", "/bots/"+empty, "update_bots", `{"temporary":true}`, 400)
		call("PATCH", "/bots/"+temp, "update_bots", `{"temporary":false}`, 400)
		queueEventually(t, func() bool { return exists(ctx, a.db, "SELECT FROM bots WHERE id=$1 AND setup_status='ready'", temp) })
		active, done := add(temp, "doing"), add(temp, "done")
		call("DELETE", "/bots/"+temp, "delete_bots", "", 409)
		changed(ctx, a.db, "UPDATE items SET status='canceled' WHERE id=$1", active)
		call("DELETE", "/bots/"+temp, "delete_bots", "", 204)
		call("DELETE", "/bots/"+empty, "delete_bots", "", 204)
		for _, key := range []string{active, done, ordinary} {
			keep := key == ordinary
			if exists(ctx, a.db, "SELECT FROM items WHERE id=$1", key) != keep ||
				exists(ctx, a.db, "SELECT FROM task_events WHERE task_id=$1", key) != keep {
				t.Fatal("wrong history retention")
			}
		}
	})
}
