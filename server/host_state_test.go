package main

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func readyHost() hostFacts {
	return hostFacts{NodeID: "desk", DeviceType: "desktop", Protocol: protocol.HostProtocol, Owned: true,
		Online: true, RuntimeReady: true, ConnectionID: "generation", ConfiguredAt: time.Unix(1, 0),
		Capabilities: hostCapabilities{Chat: true},
		Agents:       []hostAgent{{Engine: "codex", Enabled: true, Ready: true, Authorized: true}},
		Probes:       []protocol.AgentProbeStatus{{Engine: "codex", Managed: true, Found: true, Available: true, Runnable: true, SupportsChat: true, Status: "ready"}},
	}
}

func TestHostStates(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		change                                func(*hostFacts)
		attached, configured, disabled, ready bool
	}{
		{"ready", func(h *hostFacts) {}, true, true, false, true},
		{"server", func(h *hostFacts) { h.DeviceType = "server" }, true, true, false, true},
		{"update available", func(h *hostFacts) { h.Probes[0].Status = "update_available" }, true, true, false, true},
		{"first attach", func(h *hostFacts) { h.ConfiguredAt = time.Time{}; h.Agents = nil }, true, false, false, false},
		{"offline", func(h *hostFacts) { h.Online = false }, true, true, false, false},
		{"unknown connection", func(h *hostFacts) { h.ConnectionID = "" }, true, true, false, false},
		{"initializing", func(h *hostFacts) { h.RuntimeReady = false }, true, true, false, false},
		{"not authorized", func(h *hostFacts) { h.Agents[0].Authorized = false }, true, true, false, false},
		{"no chat capability", func(h *hostFacts) { h.Capabilities.Chat = false }, true, true, false, false},
		{"disabled", func(h *hostFacts) { h.Agents[0].Enabled = false }, true, true, true, false},
		{"disabled offline", func(h *hostFacts) { h.Agents[0].Enabled = false; h.Online = false; h.Probes = nil }, true, true, true, false},
		{"uninstalled", func(h *hostFacts) { h.Probes = nil }, true, true, false, false},
		{"no agents", func(h *hostFacts) { h.Agents = nil; h.Probes = nil }, true, true, false, false},
		{"worker only", func(h *hostFacts) { h.Probes[0].SupportsChat = false }, true, true, false, false},
		{"worker adapter", func(h *hostFacts) { h.Agents[0].Engine = "cursor"; h.Agents[0].Enabled = false }, true, true, false, false},
		{"unmanaged", func(h *hostFacts) { h.Probes[0].Managed = false }, true, true, false, false},
		{"stale", func(h *hostFacts) { h.Probes[0].Status = "checking" }, true, true, false, false},
		{"not runnable", func(h *hostFacts) { h.Probes[0].Runnable = false }, true, true, false, false},
		{"model removed", func(h *hostFacts) { h.Agents[0].Model = "missing" }, true, true, false, false},
		{"foreign", func(h *hostFacts) { h.Owned = false }, false, false, false, false},
		{"browser", func(h *hostFacts) { h.NodeID = "browser-xy" }, false, false, false, false},
		{"ios", func(h *hostFacts) { h.DeviceType = "ios" }, false, false, false, false},
		{"android", func(h *hostFacts) { h.DeviceType = "android" }, false, false, false, false},
		{"legacy", func(h *hostFacts) { h.Protocol = 0 }, false, false, false, false},
		{"unknown protocol", func(h *hostFacts) { h.Protocol++ }, false, false, false, false},
		{"virtual cloud", func(h *hostFacts) { h.DeviceType = "cloud" }, false, false, false, false},
		{"no physical cloud agent", func(h *hostFacts) { h.DeviceType = "cloud"; h.TrustedCloud = true }, true, true, false, false},
		{"managed", func(h *hostFacts) {
			h.DeviceType = "cloud"
			h.TrustedCloud = true
			h.Probes = nil
			h.Agents[0].Engine = protocol.ManagedEngine
		}, true, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := readyHost()
			tc.change(&h)
			v := h.project()
			if v.Attached != tc.attached || v.Configured != tc.configured || v.AllAgentsDisabled != tc.disabled || v.Ready != tc.ready || (v.DefaultChatEngine != nil) != tc.ready || (v.Revision != "") != tc.attached {
				t.Fatal(v)
			}
		})
	}
}

func TestHostProgressRevision(t *testing.T) {
	h := readyHost()
	before := h.project().Revision
	p := &protocol.CLIProgress{Action: "install", Bytes: 1, Total: 10}
	h.Probes[0].Progress = p
	start := h.project().Revision
	p.Bytes, p.Total = 5, 20
	if start == before || start != h.project().Revision || p.Bytes != 5 || p.Total != 20 {
		t.Fatal("only byte counters are presentation data; preserve the wire progress")
	}
	p.Error = "failed"
	if start == h.project().Revision {
		t.Fatal("an install failure must invalidate the revision")
	}
}

func TestHostDefaultAndRevision(t *testing.T) {
	h := readyHost()
	h.Agents = append(h.Agents, h.Agents[0])
	h.Agents[1].Engine = "agy"
	h.Probes = append(h.Probes, h.Probes[0])
	h.Probes[1].Engine = "agy"
	check := func(engine string) string {
		t.Helper()
		v := h.project()
		var selected string
		if v.DefaultChatEngine != nil {
			selected = *v.DefaultChatEngine
		}
		if selected != engine || v.Ready != (engine != "") || strings.Contains(v.Revision, h.ConnectionID) {
			t.Fatal(v)
		}
		return v.Revision
	}
	rev := check("")
	if check("") != rev {
		t.Fatal("pure refresh changed revision")
	}
	h.DefaultWorkerEngine = "codex"
	if check("") == rev {
		t.Fatal("unchanged default revision")
	}
	h.Agents[0].Enabled = false
	if h.project().AllAgentsDisabled {
		t.Fatal("one disabled")
	}
	rev = check("agy")
	for _, change := range []func(){func() { h.ConnectionID = "new" }, func() { h.Capabilities.ConfigureChat = true }, func() { h.Probes[1].Models = []protocol.AgentModelCapability{{ID: "a"}} }, func() { h.Agents[1].Model = "a" }, func() { h.Agents[0].Ready = false }} {
		change()
		if next := check("agy"); next == rev {
			t.Fatal("stale revision")
		} else {
			rev = next
		}
	}
}

func TestHostOnboardingSamples(t *testing.T) {
	data, err := os.ReadFile("../packages/protocol/testdata/host-v1/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct{ Body json.RawMessage }
	must(json.Unmarshal(data, &cases))
	h := readyHost()
	h.NodeID = "desk-1"
	for name, o := range map[string]onboarding{
		"zero":     projectOnboarding(true, false, "", "", nil),
		"removed":  projectOnboarding(true, true, "", "", nil),
		"first":    projectOnboarding(true, true, "", "", []hostFacts{h}),
		"complete": projectOnboarding(true, true, strings.Repeat("b", 32), strings.Repeat("c", 32), []hostFacts{h}),
	} {
		var got map[string]any
		must(json.Unmarshal(mustJSON(o), &got))
		var sample struct{ Onboarding map[string]any }
		must(json.Unmarshal(cases[name].Body, &sample))
		if !reflect.DeepEqual(got, sample.Onboarding) {
			t.Fatal(name, got)
		}
	}
}

func TestHostOnboarding(t *testing.T) {
	for _, ever := range []bool{false, true} {
		o := projectOnboarding(true, ever, "", "", nil)
		if o.EverConfigured != ever || o.Stage != "host_required" || o.SetupHostNodeID != nil || o.CanCreateFirst || o.Configured == nil || o.Ready == nil || o.Extensions != (hostExtensions{}) {
			t.Fatal(o)
		}
	}
	a, b, c := readyHost(), readyHost(), readyHost()
	a.NodeID = "a"
	b.NodeID = "b"
	c.NodeID = "c"
	c.ConfiguredAt = time.Unix(0, 0)
	c.Online = false
	if o := projectOnboarding(true, true, "", "", []hostFacts{c}); o.Stage != "first_pai_required" || o.CanCreateFirst || !o.EverConfigured {
		t.Fatal(o)
	}
	hosts := []hostFacts{b, c, a}
	for _, owner := range []bool{false, true} {
		o := projectOnboarding(owner, true, "", "", hosts)
		if o.Stage != "first_pai_required" || o.CanCreateFirst != owner || *o.SetupHostNodeID != "c" || !slices.Equal(o.Configured, []string{"c", "a", "b"}) || !slices.Equal(o.Ready, []string{"a", "b"}) || hosts[0].NodeID != "b" {
			t.Fatal(o)
		}
	}
	for _, session := range []string{"", "welcome"} {
		o := projectOnboarding(true, true, "first", session, hosts)
		if o.Stage != "complete" || o.CanCreateFirst || *o.FirstBotID != "first" || (session == "") != (o.FirstSessionID == nil) {
			t.Fatal(o)
		}
	}
	if o := projectOnboarding(true, true, "first", "", nil); o.Stage != "complete" || o.CanCreateFirst {
		t.Fatal(o)
	}
}
