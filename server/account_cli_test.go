package main

import (
	"github.com/antu58/paico/packages/protocol"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAccountCLISelections(t *testing.T) {
	a := platformTestApp(t)
	t.Setenv("SKIFF_CLOUD_AUTH_MODE", "user_cli")
	a.loadCloudPolicy(t.Context())
	a.initUser(t.Context(), "platform-owner")
	for _, tc := range []struct{ engine, chat, exec string }{{"copilot", "gpt-mini", "claude-opus"}, {"cursor", "auto", "composer"}, {"kimi", "kimi-code/flash", "kimi-code/thinking"}} {
		t.Run(tc.engine, func(t *testing.T) {
			runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/internal/user-cli/probe" {
					t.Error(r.URL.Path)
				}
				p := protocol.AgentProbeStatus{Engine: tc.engine, Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: tc.exec, SupportedThinkingLevels: []string{"high"}}, {ID: tc.chat}}}
				jsonOut(w, 200, cliCatalog{Engines: []cliEngine{{AgentProbeStatus: p, LoggedIn: true, Chat: &platformChatDefaults{Engine: tc.engine, Model: "unknown"}}}})
			}))
			defer runtime.Close()
			a.runtimeURL = runtime.URL
			view := platformObject(t, callPlatform(t, a, "GET", "/api/v1/cloud/agents", "listUserCloudAgents", "", false, 200))
			chat, exec := view["recommended_chat"].(map[string]any), view["recommended_exec"].(map[string]any)
			if chat["model"] != tc.chat || exec["model"] != tc.exec || chat["thinking"] != "" {
				t.Fatal(view)
			}
			save := func(status int) {
				body := string(mustJSON(map[string]any{"chat": chat, "exec": exec, "complete_onboarding": true}))
				callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", body, false, status)
			}
			save(200)
			exec["thinking"] = "high"
			save(400)
			if !allowedEngine[tc.engine] || !validAgentKind(tc.engine) || externalAgentNames[tc.engine] == "" {
				t.Fatal("engine rejected")
			}
		})
	}
}
