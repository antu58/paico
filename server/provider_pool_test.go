package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Two different owners use the same system account. Only the credential
// lease is shared; chat, worker, native history, and usage must not be.
func TestProviderInheritanceAndTenancy(t *testing.T) {
	for _, engine := range []string{"pi", "agy"} {
		t.Run(engine, func(t *testing.T) {
			ctx := t.Context()
			t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
			secret := strings.Repeat("r", 32)
			t.Setenv("CLOUD_NODE_SECRET", secret)
			a := platformTestApp(t)
			a.gatewayIP = "127.0.0.1"
			a.loadCloudPolicy(ctx)
			exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
			var owners = map[string]foregroundTestAPI{}
			rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/internal/user-cli/models":
					jsonOut(w, 200, map[string]any{"models": []modelOption{{ID: "shared", Thinking: []string{"high"}}}})
				case "/internal/user-cli/probe":
					p := protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: "shared", SupportedThinkingLevels: []string{"high", "low"}}}}
					jsonOut(w, 200, cliCatalog{Binding: "verified", Google: &cliEngine{p, true}})
				case "/chat":
					var body map[string]any
					must(json.NewDecoder(r.Body).Decode(&body))
					f, ok := owners[body["user_id"].(string)]
					if !ok || body["engine"] != engine || body["model"] != "shared" || body["thinking"] != "high" || body["bot_id"] != f.bot || bytes.Contains(mustJSON(body), []byte("pool-only-material")) {
						t.Error("wrong chat tenant or model")
					}
					if engine == "pi" {
						l, ok := a.modelLeases.Load(r.Header.Get("X-Model-Lease"))
						if !ok || l.(*modelLease).User != providerPool {
							t.Error("invalid shared lease")
						}
					}
					usage := map[string]any{"user_id": f.p.UserID, "bot_id": f.bot, "run_id": id(), "provider": "fixture", "engine": engine, "usage": protocol.WorkerUsage{Model: "shared", Seq: 1, Input: 5, Output: 2, Final: true}}
					req := httptest.NewRequest("POST", "/internal/v1/token-usage", bytes.NewReader(mustJSON(usage)))
					req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
					rec := httptest.NewRecorder()
					a.handler().ServeHTTP(rec, req)
					if rec.Code != 204 {
						t.Error("chat usage not accepted", rec.Code)
					}
					reply := map[string]any{"text": "reply-" + f.bot, "external_session_id": "native-" + f.bot}
					if m, ok := body["memory_sync"].(map[string]any); ok {
						reply["memory_ack"] = m["current"]
					}
					jsonOut(w, 200, reply)
				default:
					w.WriteHeader(404)
				}
			}))
			defer rt.Close()
			a.runtimeURL = rt.URL
			key := platformObject(t, callPlatform(t, a, "POST", providerRoot, "", `{"provider":"openai","name":"Public","model":"shared","api_key":"pool-only-material"}`, true, 201))["id"].(string)
			account, other := key, googleID
			if engine == "agy" {
				account, other = googleID, key
			}
			system := chatChoice{account, "shared", "high"}
			patch := func(d any) string { return string(mustJSON(map[string]any{"chat": d})) }
			callPlatform(t, a, "PATCH", providerRoot+"/defaults", "", string(mustJSON(map[string]any{"chat": system, "exec": system})), true, 204)
			srv := httptest.NewServer(a.handler())
			defer srv.Close()
			sockets := map[string]*websocket.Conn{}
			for _, subject := range []string{"platform-owner", "second"} {
				user := a.initUser(ctx, subject)
				f := foregroundTestAPI{t: t, a: a, p: actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}}
				must(a.db.QueryRow("SELECT bot_id,id FROM bot_sessions WHERE user_id=$1", user).Scan(&f.bot, &f.session))
				owners[user] = f
				ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/node", http.Header{"Authorization": []string{"Bearer " + tenantNodeToken(secret, user)}})
				must(err)
				defer func() {
					ws.Close()
					reauditWait(t, a, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND NOT online", user)
				}()
				probes := []protocol.AgentProbeStatus{{Engine: "agy", Found: true}}
				must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: "cloud", UserID: user, Name: "cloud", PiWorkerSupported: true, UserCLISupported: true, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
				if readAgentProbeFrame(t, ws).Type != "registered" {
					t.Fatal("not registered")
				}
				sockets[user] = ws
				// Pre-upgrade preferences cannot change the catalog, chat or pool login.
				exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"shared":{"chat_selection":{"account_id":"oauth_google","model":"old"},"google_disabled":true}}' WHERE id=$1`, user)
				w := callPlatformAs(t, a, subject, "GET", directoryRoot, "listUserCloudAgents", "", false, 200)
				var c struct {
					Chat, Exec chatChoice
					Inherited  bool `json:"chat_inherited"`
				}
				must(json.Unmarshal(w.Body.Bytes(), &c))
				if !c.Inherited || c.Chat != system || c.Exec != system {
					t.Fatal("new owner did not inherit")
				}
				for _, field := range []string{"pool-only-material", "base_url", "methods", "quota", `"revision":`, "binding", `"api_key":`} {
					if strings.Contains(w.Body.String(), field) {
						t.Fatal("private field in public catalog", field)
					}
				}
				f.call(a.plainChat, "POST", f.bot, string(mustJSON(map[string]any{"session_id": f.session, "message": "private-" + f.bot, "client_message_id": id()})), "", 202)
			}
			var wg sync.WaitGroup
			for user, f := range owners {
				job := a.foregroundDispatcher().claimAccount(ctx, user)
				if job == nil {
					t.Fatal("inherited chat not admitted")
				}
				wg.Add(1)
				go func() { defer wg.Done(); a.runForegroundJob(ctx, nil, job) }()
				wg.Add(1)
				go func() {
					defer wg.Done()
					callPlatformAs(t, a, f.p.Subject, "POST", "/api/v1/bots/"+f.bot+"/workers", "dispatchWorker", `{"task":"fixture","node_id":"cloud"}`, false, 202)
					j := readSharedDispatch(t, sockets[user]).Job
					if j.Engine != engine || j.UserID != user || j.Model != "shared" || j.Thinking != "high" {
						t.Error("wrong execution tenant or model")
					}
					req := httptest.NewRequest("POST", "/internal/cloud-node/workers/"+j.ID+"/admit", bytes.NewReader(mustJSON(map[string]string{"auth_kind": j.AuthKind, "model": j.Model, "thinking": j.Thinking})))
					req.Header.Set("Authorization", "Bearer "+tenantNodeToken(secret, user))
					rec := httptest.NewRecorder()
					a.handler().ServeHTTP(rec, req)
					if rec.Code != 200 || (engine == "pi") != strings.Contains(rec.Body.String(), "pool-only-material") {
						t.Error("wrong worker material", rec.Code)
					}
					ws := sockets[user]
					must(ws.WriteJSON(protocol.Message{Type: "running", WorkerID: j.ID}))
					must(ws.WriteJSON(protocol.Message{Type: "worker_usage", WorkerID: j.ID, Usage: &protocol.WorkerUsage{Seq: 1, Input: 11, Model: "shared", Final: true}}))
					must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
					var ack protocol.Message
					must(ws.ReadJSON(&ack))
				}()
			}
			wg.Wait()
			for user, f := range owners {
				if !exists(ctx, a.db, `SELECT FROM bot_sessions WHERE user_id=$1 AND id=$2 AND external_session_id=$3`, user, f.session, "native-"+f.bot) ||
					!exists(ctx, a.db, `SELECT FROM token_usage WHERE user_id=$1 AND model='shared' AND ((source='chat' AND subject_id=$2) OR (source='worker' AND subject_id='cloud')) HAVING count(*)=2 AND sum(input_tokens)=16`, user, f.bot) {
					t.Error("native history or usage crossed tenant boundary", f.p.Subject)
				}
			}
			first := a.initUser(ctx, "platform-owner")
			f := owners[first]
			prefs := "/api/v1/cloud/preferences"
			path := "/api/v1/bots/" + f.bot
			custom := chatChoice{googleID, "shared", "low"}
			callPlatform(t, a, "PATCH", prefs, "updateCloudPreferences", patch(custom), false, 204)
			callPlatform(t, a, "PATCH", path, "update_bots", patch(chatChoice{key, "missing", ""}), false, 400)
			check := func(want chatChoice) {
				t.Helper()
				got, err := a.resolveBackgroundChatTarget(ctx, a.db, first, f.bot, f.session)
				if err != nil || got.Engine != want.ID || got.Model != want.Model || got.Thinking != want.Thinking {
					t.Fatal("wrong effective Pai model", err)
				}
			}
			check(system)
			callPlatform(t, a, "PATCH", path, "update_bots", patch(custom), false, 200)
			check(custom)
			callPlatform(t, a, "PATCH", path, "update_bots", patch(nil), false, 200)
			check(system)
			callPlatform(t, a, "PATCH", prefs, "updateCloudPreferences", string(mustJSON(map[string]any{"chat": custom, "exec": chatChoice{other, "shared", "high"}})), false, 204)
			check(system)
			if p := readCLI(ctx, a.db, first); p.execInherited || a.publicChoice(p.Exec).ID != other {
				t.Fatal("execution override not saved")
			}
			callPlatform(t, a, "PATCH", prefs, "updateCloudPreferences", `{"exec":null}`, false, 204)
			if p, ok := a.cloudPreference(ctx, a.db, first); !ok || !p.execInherited || p.Exec.Engine != engine {
				t.Fatal("execution did not inherit")
			}
			callPlatform(t, a, "PATCH", prefs, "updateCloudPreferences", patch(nil), false, 204)
			check(system)
			callPlatform(t, a, "PATCH", path, "update_bots", patch(system), false, 200)
			for _, acc := range a.accounts(ctx, providerPool) {
				if acc.ID == account {
					callPlatform(t, a, "PATCH", providerRoot+"/"+account, "", string(mustJSON(map[string]any{"enabled": false, "revision": acc.Revision})), true, 204)
				}
			}
			if exists(ctx, a.db, `SELECT FROM workers WHERE node_id='cloud' AND status IN `+collaborationActive) || exists(ctx, a.db, "SELECT FROM bots WHERE chat_engine=$1", account) {
				t.Fatal("revoked provider remains active")
			}
			if _, ok := a.cloudPreference(ctx, a.db, first); ok {
				t.Fatal("revoked execution still usable")
			}
			if _, err := a.resolveBackgroundChatTarget(ctx, a.db, first, f.bot, f.session); err == nil {
				t.Error("revoked default fell back to legacy personal chat")
			}
			callPlatform(t, a, "PATCH", path, "update_bots", patch(system), false, 409)
		})
	}
}
