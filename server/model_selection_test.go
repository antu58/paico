package main

import (
	"encoding/json"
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

func TestHostAgySelection(t *testing.T) {
	f := newAgentProbeFixture(t)
	p := protocol.AgentProbeStatus{Engine: "agy", Found: true, Version: "1.6.7", Managed: true, Available: true, Runnable: true, SupportsChat: true, Status: "ready", Models: []protocol.AgentModelCapability{{ID: "gemini-4-neon", Name: "Neon", SupportedThinkingLevels: []string{"high"}}}}
	p.PopulateModels()
	ws := f.connect("desk", true, nil, nil, &[]protocol.AgentProbeStatus{p})
	bot := id()
	exec(t.Context(), f.a.db, `INSERT INTO bots(user_id,id,host_node_id,host_epoch,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk',1,'Pai','file','test.png')`, f.p.UserID, bot)
	f.a.syncHosts(f.p)
	sync := readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(hostEnvelope(protocol.HostState, sync, protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{{ID: bot, HostEpoch: 1, State: "ready"}}})))
	queueEventually(t, func() bool { return f.a.hosts(t.Context(), f.a.db, f.p)["desk"].RuntimeReady })
	const choice = `{"chat_model":{"engine":"agy","provider":"google","model":"gemini-4-neon","thinking":"high"}}`
	f.patchSelection("desk", bot, choice, 200)
	f.patchSelection("desk", bot, strings.Replace(choice, "high", "low", 1), 409)
	f.patchSelection("desk", bot, strings.Replace(choice, "google", "other", 1), 409)
}

func TestHostModelChannel(t *testing.T) {
	f := newAgentProbeFixture(t)
	p := protocol.AgentProbeStatus{Engine: "codex", Found: true, Version: "0.180.0", Managed: true, Available: true, Runnable: true, SupportsChat: true, Status: "ready", Models: []protocol.AgentModelCapability{{ID: "same", Name: "Sol", ModelOption: protocol.ModelOption{Provider: "channel-7", ProviderLabel: "旧名", CustomProvider: true, SpeedLevels: []string{"default", "fast"}}, SupportedThinkingLevels: []string{"high"}}}}
	p.PopulateModels()
	probes := []protocol.AgentProbeStatus{p}
	ws := f.connect("desk", true, nil, nil, &probes)
	row := func() map[string]any {
		return platformObject(t, f.call(f.p.Subject, "GET", "/nodes/desk", "getNode", ""))
	}
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { ch <- f.call(f.p.Subject, "POST", "/nodes/desk/probe-agents", "probeNodeAgents", "") }()
	m := readAgentProbeFrame(t, ws)
	if m.Type != protocol.ProbeAgentsRequest || len(m.Payload) != 0 {
		t.Fatal("expected read-only rescan")
	}
	p.Models[0].ProviderLabel = "飞天橙子"
	p.Models[0].Speed = "fast"
	must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: m.RequestID, DetectedEngines: &[]string{"codex"}, AgentProbes: &probes}))
	assertProbeHTTP(t, <-ch, 200, "")
	r := row()
	page := platformObject(t, f.call(f.p.Subject, "GET", "/workspace", "workspaceSnapshot", ""))
	found := false
	for _, item := range page["nodes"].([]any) {
		n := item.(map[string]any)
		if n["node_id"] == "desk" {
			found = n["model_catalog"].([]any)[0].(map[string]any)["provider_label"] == "飞天橙子"
		}
	}
	if !found {
		t.Fatal("workspace lost label")
	}
	for _, key := range []string{"effective_chat_model", "effective_worker_model"} {
		v := r[key].(map[string]any)
		if v["provider"] != "channel-7" || v["model_label"] != "Sol" || v["provider_label"] != "飞天橙子" || v["speed"] != "standard" {
			t.Fatal(key, v)
		}
	}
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
	check("first", off, q)
	check("first", off)
	check("first", p)
}

func TestHostModelSelection(t *testing.T) {
	f := newAgentProbeFixture(t)
	a, p, ctx, bot := f.a, f.p, t.Context(), id()
	var probes []protocol.AgentProbeStatus
	windows := map[string]int{"pi-agent": 16384, "codex": 204800}
	for _, engine := range []string{"pi-agent", "codex", "opencode"} {
		model := "openai/same"
		if engine == "codex" {
			model = "same"
		}
		m := protocol.AgentModelCapability{ID: model, SupportedThinkingLevels: []string{"high"}, ModelOption: protocol.ModelOption{SpeedLevels: []string{"fast"}, ContextWindow: windows[engine]}}
		probe := protocol.AgentProbeStatus{Engine: engine, Found: true, Available: true, Runnable: true, Managed: true, SupportsChat: true, Status: "ready", Version: "1.11.0", Models: []protocol.AgentModelCapability{m}}
		if engine == "pi-agent" && cleanAgentProbe(probe).Models[0].Provider != "" {
			t.Fatal("legacy probe would lose its qualified model")
		}
		if engine == "codex" {
			probe.Models[0].SupportedThinkingLevels = []string{"high", "max"}
			probe.Permissions = []protocol.PermissionMode{{Key: "full", Label: "全部", LabelEN: "Full", Default: true}, {Key: "fixture", Label: "测试", LabelEN: "Fixture"}}
		}
		probe.PopulateModels()
		probes = append(probes, probe)
	}
	ws := f.connect("desk", true, nil, nil, &probes)
	exec(ctx, a.db, `INSERT INTO bots(user_id,id,host_node_id,host_epoch,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk',1,'Pai','file','test.png')`, p.UserID, bot)
	a.syncHosts(p)
	sync := readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(hostEnvelope(protocol.HostState, sync, protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{{ID: bot, HostEpoch: 1, State: "ready"}}})))
	queueEventually(t, func() bool { return a.hosts(ctx, a.db, p)["desk"].RuntimeReady })
	if h := a.hosts(ctx, a.db, p)["desk"]; h.DefaultChatModel != nil || h.DefaultWorkerModel != nil || h.project().Ready {
		t.Fatal("ambiguous candidates selected without the owner")
	}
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
		var summary map[string]any
		if json.Unmarshal(mustJSON(b["effective_chat_model"]), &summary) != nil || summary["provider_label"] != "OpenAI" || summary["model_label"] != "same" || summary["engine"] != engine {
			t.Fatal("incomplete bot summary", summary)
		}
		if (b["chat_model"] == nil) != (engine == "pi-agent") {
			t.Fatal("override did not round trip")
		}
		x, err := a.turnRoute(ctx, a.db, &foregroundJob{p: p, bot: bot, session: id()})
		if x == nil {
			t.Fatal(err)
		}
		v := x.offer.TurnEngine
		if x.contextWindow != windows[engine] || v.Engine != engine || v.Provider != "openai" || v.Model != "same" || v.Speed != speed || v.Thinking != thinking {
			t.Fatal(v)
		}
		r := a.routeExecution(ctx, a.db, p, bot, "desk")
		if r.Status != "ready" || r.Engine != "codex" || r.Model != "same" || r.Provider != "openai" || r.Speed != "fast" || r.Thinking != "high" {
			t.Fatal(r)
		}
	}
	const guarded = `{"engine":"codex","provider":"openai","model":"same","speed":"fast","thinking":"high","permission":"fixture"}`
	patch(`{"default_chat_model":`+guarded+`}`, 409)
	patch(`{"default_worker_model":`+strings.Replace(guarded, "fixture", "", 1)+`}`, 400)
	patch(`{"default_worker_model":`+strings.Replace(guarded, "fixture", "invalid", 1)+`}`, 409)
	maxModel := strings.Replace(guarded, "high", "max", 1)
	patch(`{"default_worker_model":`+maxModel+`}`, 200)
	if r := a.routeExecution(ctx, a.db, p, bot, "desk"); r.Thinking != "max" || r.Permission != "fixture" {
		t.Fatal(r)
	}
	got := platformObject(t, patch(`{"default_worker_model":`+guarded+`}`, 200))
	if got["default_worker_model"].(map[string]any)["permission"] != "fixture" || a.routeExecution(ctx, a.db, p, bot, "desk").Permission != "fixture" {
		t.Fatal("lost permission", got["default_worker_model"], a.routeExecution(ctx, a.db, p, bot, "desk"))
	}
	if r := a.routeWorker(ctx, a.db, p, bot, "desk", protocol.ModelSelection{Thinking: "max"}, nil); r.Thinking != "max" || r.Speed != "fast" || r.Permission != "fixture" {
		t.Fatal(r)
	}
	h := a.hosts(ctx, a.db, p)["desk"]
	for idx := range h.Probes {
		h.Probes[idx].Permissions = nil
	}
	if h.supports(*h.DefaultWorkerModel, false) || h.resolveDefault(h.DefaultWorkerModel, false).Permission != "fixture" {
		t.Fatal("permission disappeared during probe refresh")
	}
	// An older client updating another dimension cannot silently clear the policy.
	patch(`{"default_worker_model":`+strings.Replace(guarded, `,"permission":"fixture"`, "", 1)+`}`, 200)
	if a.routeExecution(ctx, a.db, p, bot, "desk").Permission != "fixture" {
		t.Fatal("legacy edit relaxed permission")
	}
	if r := a.routeWorker(ctx, a.db, p, bot, "desk", protocol.ModelSelection{Engine: "pi-agent", Provider: "openai", Model: "same"}, nil); r.Status != "permission_unavailable" {
		t.Fatal("override escaped owner permission", r)
	}
	patch(`{"default_worker_model":`+chat+`}`, 409)
	f.patchSelection("desk", bot, `{"chat_model":`+guarded+`}`, 400)
	check("pi-agent", "standard", "high")
	f.patchSelection("desk", bot, `{"chat_model":`+worker+`}`, 200)
	check("codex", "fast", "")
	// Replay pre-upgrade rows without passing through the current write API.
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_model=jsonb_set(default_worker_model,'{speed}','"priority"') WHERE user_id=$1 AND id='desk'`, p.UserID)
	for _, old := range []string{"priority", "", "default", "normal", "standard"} {
		exec(ctx, a.db, "UPDATE bots SET chat_speed=$2 WHERE id=$1", bot, old)
		want := "standard"
		if old == "priority" {
			want = "fast"
		}
		check("codex", want, "")
	}
	f.patchSelection("desk", bot, `{"chat_model":null}`, 200)
	check("pi-agent", "standard", "high")
	patch(`{"default_chat_model":null,"default_worker_model":null}`, 200)
	f.patchSelection("desk", bot, `{"chat_model":`+worker+`}`, 200)
	patch(`{"default_chat_model":`+worker+`,"default_worker_model":`+worker+`}`, 200)
	var agent string
	must(a.db.QueryRowContext(ctx, "SELECT id FROM node_agents WHERE user_id=$1 AND node_id='desk' AND engine='codex'", p.UserID).Scan(&agent))
	assertProbeHTTP(t, f.call(p.Subject, "PATCH", "/nodes/desk/agents/"+agent, "updateNodeAgent", `{"enabled":false}`), 200, "")
	row = platformObject(t, f.call(p.Subject, "GET", "/nodes/desk", "getNode", ""))
	for _, key := range []string{"default_chat_model", "default_worker_model"} {
		m := row[key].(map[string]any)
		if m["engine"] != "codex" || m["provider"] != "openai" || m["speed"] != "fast" {
			t.Fatal("changed disabled source", key, m)
		}
	}
	b := a.hostBot(ctx, a.db, p, bot)
	if b["inherited"] == true || b["effective_chat"] != nil {
		t.Fatal("stale override inherited another account")
	}
	x, _ := a.turnRoute(ctx, a.db, &foregroundJob{p: p, bot: bot, session: id()})
	if x != nil {
		t.Fatal("dispatched with a disabled source")
	}
}

func TestModelSpeedMigration(t *testing.T) {
	for _, tier := range []string{"priority", "fast"} {
		p := protocol.AgentProbeStatus{Engine: "codex", Found: true, Available: true, Runnable: true, SupportsChat: true, Models: []protocol.AgentModelCapability{{ID: "same", ModelOption: protocol.ModelOption{SpeedLevels: []string{tier}}}}}
		p.PopulateModels()
		h := hostFacts{Agents: []hostAgent{{Engine: "codex", Enabled: true, Ready: true, Authorized: true}}, Probes: []protocol.AgentProbeStatus{p}}
		for _, chat := range []bool{true, false} {
			c := h.resolveDefault(nil, chat)
			if c.Speed != "standard" || !h.supports(*c, chat) {
				t.Errorf("implicit %s: %v", tier, c)
			}
			for _, speed := range []string{"priority", "fast"} {
				c.Speed = speed
				if !h.supports(*c, chat) || h.resolveDefault(c, chat).Speed != "fast" {
					t.Errorf("reconnect %s -> %s", speed, tier)
				}
			}
			c.Speed = "turbo"
			if h.supports(*c, chat) {
				t.Fatal("invalid speed")
			}
		}
		h.RuntimeReady = true
		h.DefaultChatModel = h.resolveDefault(nil, true)
		local := hostSnapshot{hostFacts: h}
		managed := hostSnapshot{hostFacts: hostFacts{TrustedCloud: true, ManagedModels: true, ManagedReady: true, RuntimeReady: true}}
		choice := *h.DefaultChatModel
		choice.Speed = "priority"
		for _, target := range []*hostSnapshot{&managed, &local, &managed, &local} {
			// The destination binds its own provider and engine. Carry the speed across both wire shapes.
			if target == &managed {
				choice.Engine = ""
			} else {
				choice.Engine = "codex"
			}
			choice = *parseSelection(mustJSON(choice), target.ManagedModels)
			got, status := target.effective(hostChat{ModelSelection: choice})
			if status != "ready" || got.Speed != "fast" || got.Source != "bot" {
				t.Fatal("host handoff", status, got)
			}
			choice = got.ModelSelection
		}
		// A failed override must not silently switch to a faster device default.
		local.DefaultChatModel.Speed = "fast"
		for _, speed := range []string{"", "standard", "priority", "turbo"} {
			invalid := choice
			invalid.Speed, invalid.Thinking = speed, "high"
			if _, status := local.effective(hostChat{ModelSelection: invalid}); status != "model_unavailable" {
				t.Errorf("invalid thinking with speed %q inherited device default", speed)
			}
		}
		local.DefaultChatModel.Speed = "standard"
		p.Models[0].SpeedLevels = nil
		if _, status := local.effective(hostChat{ModelSelection: choice}); status != "model_unavailable" {
			t.Fatal("unsupported override silently inherited", status)
		}
		if p.Models[0].Matches("openai", "same", "", "fast") {
			t.Fatal("unsupported fast")
		}
	}
	for _, managed := range []bool{true, false} {
		engine := ""
		if !managed {
			engine = `"engine":"codex",`
		}
		c := parseSelection(json.RawMessage(`{`+engine+`"provider":"openai","model":"same","speed":"priority"}`), managed)
		if c.Speed != "fast" {
			t.Error("legacy write", c.Speed)
		}
	}
}

func TestExplicitSourceUnavailable(t *testing.T) {
	old := &protocol.ModelSelection{Engine: "codex", Provider: "removed", Model: "same"}
	h := hostSnapshot{}
	h.DefaultChatModel = &protocol.ModelSelection{Engine: "codex", Provider: "other", Model: "same"}
	if got := h.resolveDefault(old, true); got == nil || *got != *old {
		t.Error("lost explicit device source")
	}
	if got, status := h.effective(hostChat{ModelSelection: *old}); status == "ready" || got.Provider != old.Provider {
		t.Error("silently changed bot source")
	}
}

func TestWorkerSelectionIntent(t *testing.T) {
	h := readyHost()
	p := &h.Probes[0]
	p.Models = []protocol.AgentModelCapability{{ID: "same", ModelOption: protocol.ModelOption{Provider: "one"}}}
	p.PopulateModels()
	if c := h.resolveDefault(nil, false); c == nil || c.Provider != "one" {
		t.Fatal("missing unique candidate")
	}
	p.Models = append(p.Models, protocol.AgentModelCapability{ID: "same", ModelOption: protocol.ModelOption{Provider: "two"}})
	p.PopulateModels()
	if c := h.resolveDefault(nil, false); c != nil {
		t.Errorf("ambiguous sources chose %+v", c)
	}
	h.RuntimeReady = true
	p.DefaultModel = "same"
	if _, why := (&hostSnapshot{hostFacts: h}).effective(hostChat{ModelSelection: protocol.ModelSelection{Engine: "codex", Model: "same"}}); why == "ready" {
		t.Error("legacy chat inferred a provider from an ambiguous model ID")
	}
	// Explicit overrides select a complete model, never a guessed source or a permission.
	if c, why := h.workerSelection(protocol.ModelSelection{Engine: "codex", Provider: "two", Model: "same"}); why != "" || c.Provider != "two" {
		t.Errorf("explicit choice: %+v %s", c, why)
	}
	if c, _ := h.workerSelection(protocol.ModelSelection{Engine: "codex", Model: "same"}); c != nil {
		t.Errorf("guessed source %+v", c)
	}
	h.DefaultWorkerEngine = "claude"
	p.Models = p.Models[:1]
	if c := h.resolveDefault(nil, false); c != nil {
		t.Errorf("replaced missing Claude with %+v", c)
	}
	h.DefaultWorkerEngine = ""
	h.Agents[0].Enabled = false
	if c := h.resolveDefault(nil, false); c != nil {
		t.Errorf("enabled disabled engine %+v", c)
	}
	h.Agents[0].Enabled = true
	h.DefaultChatModel = &protocol.ModelSelection{Engine: "codex", Provider: "one", Model: "same"}
	if c, why := (&hostSnapshot{hostFacts: h}).effective(hostChat{ModelSelection: protocol.ModelSelection{Engine: "claude"}}); why == "ready" || c.Engine != "claude" {
		t.Errorf("missing chat override fell through to %+v", c)
	}
}

func TestDispatchReadinessBatch(t *testing.T) {
	f := newAgentProbeFixture(t)
	probes := []protocol.AgentProbeStatus{}
	for _, engine := range []string{"codex", "claude", "gemini", "agy"} {
		probes = append(probes, protocol.AgentProbeStatus{Engine: engine, Found: true, Available: true, Runnable: true})
	}
	f.connect("desk", true, nil, nil, &probes)
	bot := id()
	ctx := t.Context()
	exec(ctx, f.a.db, `INSERT INTO bots(user_id,id,host_node_id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'desk','Pai','file','test.png')`, f.p.UserID, bot)
	exec(ctx, f.a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='desk'`, f.p.UserID)
	read := func(status string) {
		t.Helper()
		q := &readCounter{querier: f.a.db}
		route := f.a.routeExecution(ctx, q, f.p, bot, "desk")
		t.Logf("route with 4 engines: %d reads including locale and last device", q.reads)
		if route.Status != status || route.Engine != "codex" {
			t.Errorf("wrong projection: %+v", route)
		}
		if q.reads > 3 {
			t.Errorf("readiness fanned out to %d reads", q.reads)
		}
	}
	read("ready")
	exec(ctx, f.a.db, `UPDATE node_agents SET auth_status='unauthenticated' WHERE user_id=$1 AND node_id='desk' AND engine='codex'`, f.p.UserID)
	read("agent_unavailable")
	exec(ctx, f.a.db, `UPDATE node_agents SET auth_status='authenticated' WHERE user_id=$1 AND node_id='desk' AND engine='codex'`, f.p.UserID)
	exec(ctx, f.a.db, `UPDATE agent_nodes SET connection_id='obsolete' WHERE user_id=$1 AND id='desk'`, f.p.UserID)
	read("agent_unavailable")
}

func TestManagedChatNeverUsesNodeDefault(t *testing.T) {
	obsolete := protocol.ModelSelection{Provider: "former", Model: "node"}
	h := hostSnapshot{hostFacts: hostFacts{TrustedCloud: true, ManagedModels: true, ManagedReady: true, RuntimeReady: true, DefaultChatModel: &obsolete}}
	if got, why := h.effective(hostChat{}); why != "ready" || got.Provider != "" || got.Model != "" || got.Source != "platform" {
		t.Errorf("used obsolete node selection: %+v %s", got, why)
	}
	c := hostChat{ModelSelection: protocol.ModelSelection{Provider: "owner", Model: "chosen", Thinking: "persistent"}}
	if got, why := h.effective(c); why != "ready" || got.Provider != "owner" || got.Model != "chosen" || got.Thinking != "persistent" || got.Source != "bot" {
		t.Errorf("lost explicit Pai setting: %+v %s", got, why)
	}
}
