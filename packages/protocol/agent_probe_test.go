package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestProbeAgentsMessages(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, tc := range []struct {
		message Message
		wire    string
	}{
		{Message{Type: "register"}, `{"type":"register"}`},
		{Message{Type: "register", ProbeAgentsSupported: true}, `{"probe_agents_supported":true,"type":"register"}`},
		{Message{Type: ProbeAgentsRequest, RequestID: id}, `{"type":"probe_agents_request","request_id":"` + id + `"}`},
		{Message{Type: ProbeAgentsResult, RequestID: id, DetectedEngines: &[]string{}, AgentProbes: &[]AgentProbeStatus{}}, `{"type":"probe_agents_result","detected_engines":[],"agent_probes":[],"request_id":"` + id + `"}`},
		{Message{Type: ProbeAgentsResult, RequestID: id, Error: AgentProbeBusy}, `{"type":"probe_agents_result","request_id":"` + id + `","error":"AGENT_PROBE_BUSY"}`},
	} {
		b, err := json.Marshal(tc.message)
		if err != nil || string(b) != tc.wire {
			t.Fatalf("wire: %s, %v, want %s", b, err, tc.wire)
		}
		var actual Message
		if err = json.Unmarshal(b, &actual); err != nil || !reflect.DeepEqual(actual, tc.message) {
			t.Fatalf("round trip: %+v, %v", actual, err)
		}
	}
	// Old servers/readers may ignore the additive capability.
	var legacy struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(`{"type":"register","probe_agents_supported":true}`), &legacy); err != nil || legacy.Type != "register" {
		t.Fatalf("legacy reader: %+v, %v", legacy, err)
	}
}
