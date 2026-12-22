package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestResolveExecutionEngineDiscovery(t *testing.T) {
	home := isolatedAgentHome(t)
	dir := filepath.Join(home, "bin")
	t.Setenv("PATH", dir)
	c := config{Engines: map[string]engine{}, discovery: &agentDiscovery{}}
	// Cache a negative initial scan, then simulate installation on this
	// still-running device. Every supported external name can resolve.
	reportAgentProbes(context.Background(), c, true)
	for _, name := range []string{"codex", "claude", "agy", "zcode"} {
		if _, ok := resolveExecutionEngine(c, name); ok {
			t.Fatalf("uninstalled engine %s accepted", name)
		}
		writeAgentFixture(t, home, "bin/"+name, "#!/bin/sh\nexit 0\n", 0700)
		if e, ok := resolveExecutionEngine(c, name); !ok || e.Executable != filepath.Join(dir, name) || len(e.Args) != 0 {
			t.Fatalf("installed %s: %+v, %v", name, e, ok)
		}
	}
	writeAgentFixture(t, home, "bin/unknown", "#!/bin/sh\nexit 0\n", 0700)
	for _, name := range []string{"unknown", "../codex", filepath.Join(dir, "codex"), "CODEX", "codex --help"} {
		if _, ok := resolveExecutionEngine(c, name); ok {
			t.Fatalf("nonstandard engine %q accepted", name)
		}
	}
	if err := os.Chmod(filepath.Join(dir, "codex"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveExecutionEngine(c, "codex"); ok {
		t.Fatal("cached but no longer executable CLI was accepted")
	}
	if err := os.Remove(filepath.Join(dir, "claude")); err != nil {
		t.Fatal(err)
	}
	detected, _ := reportAgentProbes(context.Background(), c, true)
	if slices.Contains(*detected, "codex") || slices.Contains(*detected, "claude") {
		t.Fatalf("stale detection: %v", *detected)
	}
	// Configured adapters, including local flags for ZCode, take priority
	// over both a cached PATH executable and the operator environment.
	custom := filepath.Join(home, "custom-zcode")
	writeAgentFixture(t, home, "custom-zcode", "#!/bin/sh\nexit 0\n", 0700)
	t.Setenv("SKIFF_AGENT_CONFIG", `{"zcode":{"executable":"zcode"}}`)
	c.Engines["zcode"] = engine{Executable: custom, Args: []string{"--custom"}}
	if e, ok := resolveExecutionEngine(c, "zcode"); !ok || e.Executable != custom || !slices.Equal(e.Args, []string{"--custom"}) {
		t.Fatalf("explicit adapter lost priority: %+v, %v", e, ok)
	}
	c.Engines["zcode"] = engine{Executable: filepath.Join(home, "missing")}
	if _, ok := resolveExecutionEngine(c, "zcode"); ok {
		t.Fatal("unavailable explicit adapter must not silently switch executables")
	}
}

func TestSharedAgentDiscoveryRemainsExplicit(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	for _, name := range externalEngines {
		writeAgentFixture(t, home, "bin/"+name, "#!/bin/sh\nexit 0\n", 0700)
	}
	c := config{Engines: map[string]engine{}, discovery: &agentDiscovery{}}
	reportAgentProbes(context.Background(), c, true) // even an existing physical-device cache must not widen shared mode.
	c.shared = &sharedTenant{}
	t.Setenv("SKIFF_AGENT_CONFIG", `{"codex":{"executable":"codex"}}`)
	for _, name := range []string{"codex", "claude", "agy", "zcode"} {
		if _, ok := resolveExecutionEngine(c, name); ok {
			t.Fatalf("shared tenant accepted undeclared engine %s", name)
		}
	}
	detected, _ := reportAgentProbes(context.Background(), c, true)
	if len(*detected) != 0 {
		t.Fatalf("shared probe advertised host CLI: %v", *detected)
	}
	c.Engines["codex"] = engine{Executable: "codex"}
	if e, ok := resolveExecutionEngine(c, "codex"); !ok || e.Executable != filepath.Join(home, "bin", "codex") {
		t.Fatalf("explicit shared adapter not preserved: %+v, %v", e, ok)
	}
	// The real shared-host supervisor explicitly provisions the existing
	// read-only cloud CLI mount and honors operator adapter overrides.
	host := sharedHostEngines()
	if host["codex"].Executable != "codex" || host["agy"].Executable != filepath.Join("/data/cloud-agents/bin", "agy") || len(host) != len(externalEngines) {
		t.Fatalf("shared host configuration: %+v", host)
	}
	conn, frames := workerSocket(t)
	operations := newDeviceOperations(context.Background(), c, "", conn)
	id := strings.Repeat("a", 32)
	if !operations.handle(protocol.Message{Type: protocol.ProbeAgentsRequest, RequestID: id}) {
		t.Fatal("probe command should be recognized")
	}
	response := requireFrame(t, frames, protocol.ProbeAgentsResult, "")
	if response.RequestID != id || response.Error != protocol.AgentProbeUnavailable || response.AgentProbes != nil || response.DetectedEngines != nil {
		t.Fatalf("shared probe response: %+v", response)
	}
}

func TestDispatchDiscoveredEngineWithoutConfigChange(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("ZCODE_API_KEY", "fixture-key")
	const script = `printf '%s\n' '{"type":"worker_result","summary":"dynamic adapter completed"}'`
	c, j, _ := localFixture(t, "zcode", script)
	c.Engines = map[string]engine{}
	c.discovery = &agentDiscovery{}
	writeAgentFixture(t, home, "bin/zcode", "#!/bin/sh\n"+script+"\n", 0700)
	detected, probes := reportAgentProbes(context.Background(), c, true)
	if !slices.Contains(*detected, "zcode") || !slices.ContainsFunc(*probes, func(p protocol.AgentProbeStatus) bool { return p.Engine == "zcode" && p.Available }) {
		t.Fatalf("external install not found: %v, %v", *detected, *probes)
	}
	conn, frames := workerSocket(t)
	if question := runJob(context.Background(), c, &cache{}, conn, j); question != nil {
		t.Fatal(question)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	if result.Status != "succeeded" || result.Log != "dynamic adapter completed" || len(c.Engines) != 0 {
		t.Fatalf("dynamic execution failed or mutated config: %+v, %+v", result, c.Engines)
	}
	for _, name := range []string{"claude", filepath.Join(home, "bin", "zcode"), "not-a-standard-engine"} {
		j.Engine = name
		if question := runJob(context.Background(), c, &cache{}, conn, j); question != nil {
			t.Fatal(question)
		}
		if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "failed" || result.Failure == nil || result.Failure.Code != "agent_not_installed" {
			t.Fatalf("unauthorized executable selection %q: %+v", name, result)
		}
	}
}

func TestAgentProbeSnapshotCannotRegressHeartbeat(t *testing.T) {
	discovery := &agentDiscovery{}
	old := []protocol.AgentProbeStatus{{Engine: "codex", Found: true}}
	current := []protocol.AgentProbeStatus{{Engine: "claude", Found: true}}
	discovery.publish(2, &[]string{"claude"}, &current)
	discovery.publish(1, &[]string{"codex"}, &old)
	conn, frames := workerSocket(t)
	conn.discovery = discovery
	if err := conn.heartbeat(protocol.Message{DetectedEngines: &[]string{"codex"}, AgentProbes: &old}); err != nil {
		t.Fatal(err)
	}
	m := requireFrame(t, frames, "heartbeat", "")
	if !slices.Equal(*m.DetectedEngines, []string{"claude"}) || (*m.AgentProbes)[0].Engine != "claude" {
		t.Fatalf("old periodic snapshot overwrote newer probe: %+v", m)
	}
}

func TestConnectOnDemandAgentProbeConcurrentDispatch(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("ZCODE_API_KEY", "fixture-private")
	c, j, _ := localFixture(t, "zcode", "exit 1")
	c.DeviceType = "server" // Only standalone servers discover external adapters.
	c.Engines = map[string]engine{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sockets := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			defer ws.Close()
			sockets <- ws
			<-ctx.Done()
		}
	}))
	defer server.Close()
	c.Server = server.URL
	done := make(chan error, 1)
	go func() { done <- connect(ctx, c, "fixture", &nodeTelemetry{}) }()
	defer func() { cancel(); <-done }()
	var ws *websocket.Conn
	select {
	case ws = <-sockets:
	case <-ctx.Done():
		t.Fatal("no connection")
	}
	read := func() protocol.Message {
		t.Helper()
		var m protocol.Message
		_ = ws.SetReadDeadline(time.Now().Add(4 * time.Second))
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	write := func(m protocol.Message) {
		t.Helper()
		if err := ws.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	if m := read(); m.Type != "register" || !m.ProbeAgentsSupported || m.DetectedEngines == nil || slices.Contains(*m.DetectedEngines, "zcode") {
		t.Fatalf("register: %+v", m)
	}
	write(protocol.Message{Type: "registered", NodeID: c.NodeID})
	if m := read(); m.Type != "heartbeat" || slices.Contains(*m.DetectedEngines, "zcode") {
		t.Fatalf("initial heartbeat: %+v", m)
	}
	// Install after registration. A slow version probe must not hold up
	// dispatch, and concurrent requests must each get their correlation ID.
	writeAgentFixture(t, home, "bin/zcode", `#!/bin/sh
if [ "$1" = "--version" ]; then
  /bin/sleep 0.6
  printf 'zcode 1.2.3\n'
else
  printf '%s\n' '{"type":"worker_result","summary":"executed during probe"}'
fi
`, 0700)
	requests := map[string]bool{strings.Repeat("c", 32): false, strings.Repeat("d", 32): false}
	for id := range requests {
		write(protocol.Message{Type: protocol.ProbeAgentsRequest, RequestID: id})
	}
	write(protocol.Message{Type: "dispatch", Job: &j})
	completed := false
	remaining := len(requests)
	for remaining > 0 || !completed {
		m := read()
		switch m.Type {
		case protocol.WorkerResult:
			if m.WorkerID != j.ID || m.Status != "succeeded" || m.Log != "executed during probe" {
				t.Fatalf("dispatch: %+v", m)
			}
			completed = true
		case protocol.ProbeAgentsResult:
			if !completed {
				t.Fatal("slow probe blocked dispatch")
			}
			if seen, ok := requests[m.RequestID]; !ok || seen || m.Error != "" || m.DetectedEngines == nil || !slices.Contains(*m.DetectedEngines, "zcode") || m.AgentProbes == nil {
				t.Fatalf("probe response: %+v", m)
			}
			if !slices.ContainsFunc(*m.AgentProbes, func(p protocol.AgentProbeStatus) bool {
				return p.Engine == "zcode" && p.Available && p.Found && p.Version == "1.2.3"
			}) {
				t.Fatalf("missing fresh probe: %+v", *m.AgentProbes)
			}
			wire, _ := json.Marshal(m)
			if strings.Contains(string(wire), home) || strings.Contains(string(wire), "fixture-private") {
				t.Fatal("response leaked private paths or credentials")
			}
			requests[m.RequestID] = true
			remaining--
		}
	}
}

func writeManagedFixture(t *testing.T, b *toolbox, name, script string) {
	t.Helper()
	b.checked[name] = time.Now()
	writeAgentFixture(t, b.root, name+"/current", "v-1\n", 0600)
	exe := managedEngine(name, filepath.Join(b.root, name, "v-1")).Executable
	writeAgentFixture(t, filepath.Dir(exe), filepath.Base(exe), script, 0700)
}

func TestDesktopToolboxCatalog(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("SKIFF_AGENT_CONFIG", `{"zcode":{"executable":"zcode"}}`)
	script := "#!/bin/sh\necho called >> \"$HOME/invoked\"\n"
	for _, name := range externalEngines {
		writeAgentFixture(t, home, "bin/"+name, script, 0700)
	}
	c := config{DeviceType: "desktop", toolbox: newToolbox(t.TempDir()), discovery: &agentDiscovery{}, Engines: map[string]engine{"zcode": {Executable: "zcode"}}}
	empty := c
	empty.toolbox = nil
	if _, rows := reportAgentProbes(t.Context(), empty, false); len(*rows) != 0 || len(c.discovery.paths) != 0 {
		t.Fatal("missing toolbox used PATH")
	}
	for _, local := range []bool{true, false} {
		found, rows := reportAgentProbes(t.Context(), c, local)
		var want []string
		for _, name := range externalEngines {
			if supportedPlatform() && protocol.ManagedCLI(name) {
				want = append(want, name)
			}
			if _, ok := resolveExecutionEngine(c, name); ok {
				t.Fatalf("PATH supplied %s", name)
			}
		}
		var got []string
		for _, row := range *rows {
			if !row.Managed || row.Found || row.Status != "not_installed" {
				t.Fatalf("bad status: %+v", row)
			}
			got = append(got, row.Engine)
		}
		if len(*found) != 0 || !slices.Equal(got, want) || len(c.discovery.paths) != 0 {
			t.Fatalf("unexpected discovery: %v %v", *found, got)
		}
		t.Logf("local=%t catalog=%v found=%v PATH entries cached=%d", local, got, *found, len(c.discovery.paths))
	}
	if !supportedPlatform() {
		return
	}
	b := c.toolbox
	writeManagedFixture(t, b, "codex", script)
	if _, code := b.begin(t.Context(), "claude", "install"); code != "" {
		t.Fatal(code)
	}
	defer b.begin(t.Context(), "claude", "cancel")
	for _, row := range c.toolboxStatus() {
		if row.Found != (row.Engine == "codex") || (row.Progress != nil) != (row.Engine == "claude") {
			t.Fatalf("status %+v", row)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "invoked")); !os.IsNotExist(err) {
		t.Fatal("metadata read ran an executable")
	}
	c.DeviceType = "server"
	if _, ok := resolveExecutionEngine(c, "zcode"); !ok {
		t.Fatal("server lost configured adapter")
	}
}
