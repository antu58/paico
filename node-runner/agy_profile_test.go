package main

import (
	"context"
	"testing"
)

func TestAgyUnifiedFastProbeAndEvents1531(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\necho 'gemini-test'\n", 0700)
	writeAgentFixture(t, home, agyUnified, "synthetic-first", 0600)
	writeAgentFixture(t, home, agySession, "", 0600)
	p := probeAgentWithCache(context.Background(), nil, "agy", false, true, nil)
	if !p.Found || !p.Available {
		t.Fatal("cold probe missed unified pair")
	}
	before, _ := agyCredentials(home, "agy")
	writeAgentFixture(t, home, agyUnified, "synthetic-other", 0600)
	if after, _ := agyCredentials(home, "agy"); after == before {
		t.Fatal("cache survived rotation")
	}
	writeAgentFixture(t, home, agySession, "x", 0600)
	if probeAgentWithCache(context.Background(), nil, "agy", false, false, nil).Available {
		t.Fatal("models overrode invalid pair")
	}
	for _, denied := range []string{`{"command":true}`, `["command"]`} {
		s := newWorkerSummary("agy", nil, "")
		s.agyEvent([]byte(`{"event":"step_update","step_index":8,"step_type":"CORTEX_STEP_TYPE_AGENT_RESPONSE","step_update":{"text_delta":"partial"}}`))
		if s.agyStepIndex != 8 || s.agyStepType != "agent_response" || s.summary != "" {
			t.Fatal("bad progress")
		}
		s.agyEvent([]byte(`{"event":"result","denied_actions":` + denied + `,"result":{"status":"SUCCESS","conversation_id":"fixture-test","response":"answer"}}`))
		if s.summary != "answer" || s.outcome.failure() != approvalFailure {
			t.Fatal("denied action lost")
		}
	}
	stopped := 0
	w := agyAuthWatch{stop: func() { stopped++ }}
	w.Write([]byte("{\"text\":\"Waiting for authentication\"}\n"))
	if stopped != 0 {
		t.Fatal("quoted text stopped process")
	}
	w.Write([]byte("Waiting for authen"))
	w.Write([]byte("tication..."))
	if stopped != 1 {
		t.Fatal("did not stop auth wait")
	}
}
