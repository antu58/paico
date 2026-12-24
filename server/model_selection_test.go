package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func (f *agentProbeFixture) patchSelection(node, bot, body string, status int) {
	f.t.Helper()
	r := httptest.NewRequest("PATCH", "/api/v1/bots/"+bot, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header = f.headers(f.p.Subject, "update_bots")
	r.Header.Set("X-Pai-Host-Epoch", "1")
	r.Header.Set("X-Pai-Host-Revision", f.a.hosts(f.t.Context(), f.a.db, f.p)[node].project().Revision)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	assertProbeHTTP(f.t, w, status, "")
}

func TestHostModelFirstLoginLogout(t *testing.T) {
	f := newAgentProbeFixture(t)
	off := protocol.AgentProbeStatus{Engine: "codex", Version: "0.180.0", Managed: true, Found: true, Status: "needs_login"}
	ws := f.connect("desk", true, nil, &[]string{"codex"}, &[]protocol.AgentProbeStatus{off})
	on := func(engine, model string) protocol.AgentProbeStatus {
		p := protocol.AgentProbeStatus{Engine: engine, Found: true, Version: "0.180.0", Managed: true, Available: true, Runnable: true, SupportsChat: true, Status: "ready", DefaultModel: model, Models: []protocol.AgentModelCapability{{ID: model, IsDefault: true}}}
		p.PopulateModels()
		return p
	}
	check := func(want string, probes ...protocol.AgentProbeStatus) {
		t.Helper()
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat", AgentProbes: &probes}))
		for readAgentProbeFrame(t, ws).Type != "heartbeat" {
		}
		row := platformObject(t, f.call(f.p.Subject, "GET", "/nodes/desk", "getNode", ""))
		for _, k := range []string{"default_chat_model", "default_worker_model"} {
			if want == "" && row[k] == nil {
				continue
			}
			m, _ := row[k].(map[string]any)
			if m["model"] != want || m["provider"] == "" {
				t.Fatal(k, want, row[k], row["model_catalog"])
			}
		}
	}
	p, q := on("codex", "first"), on("claude", "sonnet")
	check("first", p)
	check("first", p, q)
	check("sonnet", off, q)
	check("", off)
	check("first", p)
}

func TestHostModelSelection(t *testing.T) {
	f := newAgentProbeFixture(t)
	a, p, ctx, bot := f.a, f.p, t.Context(), id()
	var probes []protocol.AgentProbeStatus
	for _, engine := range []string{"pi-agent", "codex", "opencode"} {
		model := "openai/same"
		if engine == "codex" {
			model = "same"
		}
		m := protocol.AgentModelCapability{ID: model, SupportedThinkingLevels: []string{"high"}, ModelOption: protocol.ModelOption{SpeedLevels: []string{"fast"}}}
		probe := protocol.AgentProbeStatus{Engine: engine, Found: true, Available: true, Runnable: true, Managed: true, SupportsChat: true, Status: "ready", Version: "1.11.0", Models: []protocol.AgentModelCapability{m}}
		if engine == "pi-agent" && cleanAgentProbe(probe).Models[0].Provider != "" {
			t.Fatal("legacy probe would lose its qualified model")
		}
		probe.PopulateModels()
		probes = append(probes, probe)
	}
	ws := f.connect("desk", true, nil, nil, &probes)
	exec(ctx, a.db, `INSERT INTO bots(user_id,id,host_node_id,host_epoch,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk',1,'Pai','file','test.png')`, p.UserID, bot)
	a.syncHosts(p)
	sync := readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(hostEnvelope(protocol.HostState, sync, protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{{ID: bot, HostEpoch: 1, State: "ready"}}})))
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
	patch := func(body string, status int) *httptest.ResponseRecorder {
		w := f.call(p.Subject, "PATCH", "/nodes/desk", "updateNode", body)
		assertProbeHTTP(t, w, status, "")
		return w
	}
	const chat = `{"provider":"openai","engine":"pi-agent","model":"same","thinking":"high"}`
	const worker = `{"provider":"openai","engine":"codex","model":"same","speed":"fast"}`
	row := platformObject(t, patch(`{"default_chat_model":`+chat+`,"default_worker_model":`+worker+`}`, 200))
	if len(row["model_catalog"].([]any)) != 3 || row["default_chat_model"].(map[string]any)["engine"] != "pi-agent" || row["default_worker_model"].(map[string]any)["speed"] != "fast" {
		t.Fatal("missing defaults or catalog")
	}
	patch(`{"default_worker_model":null,"default_chat_model":{"engine":"opencode","provider":"openai","model":"same"}}`, 409)
	patch(`{"default_worker_model":{"engine":"pi-agent","provider":"openai","model":"same","speed":"fast"}}`, 409)
	f.patchSelection("desk", bot, `{"chat_model":{"engine":"codex","model":"same"}}`, 400)
	f.patchSelection("desk", bot, `{"chat_model":{"engine":"codex","provider":"other","model":"same"}}`, 409)
	check := func(engine, speed, thinking string) {
		b := a.hostBot(ctx, a.db, p, bot)
		if (b["chat_model"] == nil) != (engine == "pi-agent") {
			t.Fatal("override did not round trip")
		}
		x, err := a.turnRoute(ctx, a.db, &foregroundJob{p: p, bot: bot, session: id()})
		if x == nil {
			t.Fatal(err)
		}
		v := x.offer.TurnEngine
		if v.Engine != engine || v.Provider != "openai" || v.Model != "same" || v.Speed != speed || v.Thinking != thinking {
			t.Fatal(v)
		}
		r := a.routeExecution(ctx, a.db, p, bot, "desk")
		if r.Status != "ready" || r.Engine != "codex" || r.Model != "same" || r.Provider != "openai" || r.Speed != "fast" || r.Thinking != "high" {
			t.Fatal(r)
		}
	}
	check("pi-agent", "", "high")
	f.patchSelection("desk", bot, `{"chat_model":`+worker+`}`, 200)
	check("codex", "fast", "")
	f.patchSelection("desk", bot, `{"chat_model":null}`, 200)
	check("pi-agent", "", "high")
	patch(`{"default_chat_model":null,"default_worker_model":null}`, 200)
	f.patchSelection("desk", bot, `{"chat_model":`+worker+`}`, 200)
	patch(`{"default_chat_model":`+worker+`,"default_worker_model":`+worker+`}`, 200)
	var agent string
	must(a.db.QueryRowContext(ctx, "SELECT id FROM node_agents WHERE user_id=$1 AND node_id='desk' AND engine='codex'", p.UserID).Scan(&agent))
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", "/nodes/desk/agents/"+agent, "updateNodeAgent", `{"enabled":false}`), 200, "")
	row = platformObject(t, f.call(p.Subject, "GET", "/nodes/desk", "getNode", ""))
	for _, key := range []string{"default_chat_model", "default_worker_model"} {
		m := row[key].(map[string]any)
		if m["engine"] == "codex" || m["provider"] != "openai" || m["reasoning"] != "high" || m["speed"] != "standard" {
			t.Fatal("fallback", key, m)
		}
	}
	b := a.hostBot(ctx, a.db, p, bot)
	if b["inherited"] != true || b["effective_chat"].(hostChat).Engine == "codex" {
		t.Fatal("stale override")
	}
	x, _ := a.turnRoute(ctx, a.db, &foregroundJob{p: p, bot: bot, session: id()})
	if x == nil || x.offer.Engine == "codex" || x.offer.Model != "same" || x.offer.Speed != "" {
		t.Fatal("invalid fallback wire selection")
	}
	if !exists(ctx, a.db, `SELECT FROM agent_nodes WHERE id='desk' AND default_worker_model->>'speed'='standard' AND default_chat_model->>'reasoning'='high'`) {
		t.Fatal("incomplete persisted choice")
	}
}
