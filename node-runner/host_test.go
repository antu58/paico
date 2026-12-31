package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestServerEnableAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/nodes/E2/agents" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong enable request")
		}
		var body struct {
			Engine  string
			Enabled bool
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Engine != "claude" || !body.Enabled {
			t.Error("bad enable body")
		}
		w.WriteHeader(201)
	}))
	defer srv.Close()
	c := config{DeviceType: "server", Server: srv.URL, NodeID: "E2"}
	if err := c.localCLI(t.Context(), "enable", "claude", "fixture"); err != nil {
		t.Fatal(err)
	}
	if c.localCLI(t.Context(), "enable", "custom", "fixture") == nil || c.localCLI(t.Context(), "enable", "claude", "") == nil {
		t.Fatal("invalid enable")
	}
}
func TestHostRunner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node 24")
	}
	version, err := exec.Command(node, "--version").Output()
	if err != nil || !strings.HasPrefix(string(version), "v24.") {
		t.Skip("requires Node 24")
	}
	module, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"server", "desktop", "desktop-cancel", "desktop-title-cancel"} {
		t.Run(kind, func(t *testing.T) {
			title := kind == "desktop-title-cancel"
			interrupt := title || kind == "desktop-cancel"
			if interrupt {
				kind = "desktop"
			}
			home := isolatedAgentHome(t)
			if interrupt {
				if err := os.WriteFile(filepath.Join(home, "interrupt"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", filepath.Join(home, "bin"))
			b := newToolbox(home)
			writeManagedFixture(t, b, "claude", `#!/bin/sh
case "$1" in
 --version) echo 2.1.9;;
 --help) echo '`+chatHelpFixture("claude")+`';;
 auth) echo '{"loggedIn":true}';;
 --print)
 test -z "$SKIFF_TOKEN" || exit 41
 case "$*" in *"--tools  --disable-slash-commands --permission-mode dontAsk --strict-mcp-config"*"--no-session-persistence"*) ;; *) exit 42;; esac
 input=$(/bin/cat)
 case "$input" in
 *read-pasted-document*TAIL*) echo '{"result":"headless reply"}'; exit 0;;
 *read-pasted-document*) echo '{"result":"{\"tool\":\"context.read\",\"args\":{\"message_id\":\"upload-22222222222222222222222222222222\",\"offset\":5000}}"}'; exit 0;;
 *failure-auth*) echo '401 Unauthorized /private/never-return' >&2; exit 1;;
 *failure-timeout*) echo 'request timed out /private/never-return' >&2; exit 1;;
 *failure-native*) echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"never-return"}]}}'; exit 0;;
 *failure-empty*) echo '{"result":"  "}'; exit 0;;
 *failure-exit*) echo 'never-return' >&2; exit 7;;
 *memory_upkeep*friday*T-123*|*memory_upkeep*T-123*friday*)
 case "$input" in *'SOUL.md'*'MEMORY.md'*'"contracts":{"memory":'*'"memory.remember":'*'"memory.forget":'*) ;; *) exit 43;; esac
 case "$input" in
 *'"status":"staged"'*) echo '{"result":"done"}';;
 *) echo '{"result":"{\"tool\":\"memory.remember\",\"args\":{\"fact\":\"Friday digest\"}}"}';;
 esac
 exit 0;;
 esac
 if [ -f "$HOME/interrupt" ]; then echo $$ > "$HOME/pid"; exec /bin/sleep 20; fi
 echo '{"result":"headless reply"}';;
 *) exit 43;;
esac
`)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			sockets := make(chan *websocket.Conn, 1)
			up := websocket.Upgrader{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, e := up.Upgrade(w, r, nil)
				if e != nil {
					return
				}
				defer ws.Close()
				sockets <- ws
				<-ctx.Done()
			}))
			defer srv.Close()
			c := config{Server: srv.URL, UserID: strings.Repeat("a", 32), NodeID: "local", DeviceType: kind, ReceivedDir: t.TempDir(), StateDir: t.TempDir(), HostNode: node, HostModule: module, toolbox: b}
			done := make(chan error, 1)
			go func() {
				done <- connectWithTokens(ctx, c, newTokenSource("fixture"), &nodeTelemetry{}, idleLoad)
				close(done)
			}()
			defer func() { cancel(); <-done }()
			var ws *websocket.Conn
			select {
			case ws = <-sockets:
			case <-ctx.Done():
				t.Fatal("no registration")
			}
			defer ws.Close()
			ws.SetReadDeadline(time.Now().Add(10 * time.Second))
			read := func(kind string) protocol.Message {
				t.Helper()
				for {
					var m protocol.Message
					if err := ws.ReadJSON(&m); err != nil {
						t.Fatal(kind, err)
					}
					if m.Type == "heartbeat" && kind != "heartbeat" {
						continue
					}
					if m.Type != kind {
						t.Fatal("wanted", kind, "got", m.Type)
					}
					return m
				}
			}
			if m := read("register"); m.HostProtocol != 1 || m.Capabilities.DeviceType != kind {
				t.Fatal("host negotiation")
			}
			gen, bot := strings.Repeat("b", 32), strings.Repeat("c", 32)
			if err := ws.WriteJSON(protocol.Message{Type: "registered", ConnectionID: gen, UserID: c.UserID, NodeID: c.NodeID, NativeExecution: true, HostProtocol: 1}); err != nil {
				t.Fatal(err)
			}
			m := read("heartbeat")
			found := false
			for _, p := range *m.AgentProbes {
				if p.Engine == "claude" && p.SupportsChat && p.Runnable {
					found = true
				}
			}
			if !found {
				t.Fatal("managed probe not advertised")
			}
			frame := protocol.Message{ConnectionID: gen, RequestID: strings.Repeat("d", 32), BotID: bot, HostEpoch: 1}
			send := func(kind string, body any) {
				t.Helper()
				frame.Type = kind
				frame.Payload, _ = json.Marshal(body)
				if err := ws.WriteJSON(frame); err != nil {
					t.Fatal(err)
				}
			}
			send(protocol.PaiPrepare, struct{}{})
			if !strings.Contains(string(read(protocol.PaiPrepared).Payload), `"ok":true`) {
				t.Fatal("prepare")
			}
			frame.BotID = ""
			frame.HostEpoch = 0
			send(protocol.HostSync, protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 1}}, Timezone: "UTC", UpkeepEnabled: !interrupt})
			read(protocol.HostState)
			if !interrupt {
				req := read(protocol.UpkeepContext)
				req.Type = protocol.UpkeepResult
				req.Payload, _ = json.Marshal(protocol.UpkeepResultPayload{Chat: &protocol.TurnEngine{Engine: "claude", MessageID: req.RequestID}, Timezone: "UTC", Enabled: true, Next: json.RawMessage(`{}`), Messages: []json.RawMessage{json.RawMessage(`{"id":"11111111111111111111111111111111","content":"friday updates preferred"}`)}, Closures: []json.RawMessage{json.RawMessage(`["T-123","done","release","complete"]`)}})
				if err := ws.WriteJSON(req); err != nil {
					t.Fatal(err)
				}
				read(protocol.MemoryChanged)
				files, _ := filepath.Glob(filepath.Join(c.StateDir, "hosts", "*", bot, "MEMORY.md"))
				if len(files) != 1 {
					t.Fatal("missing primary")
				}
				if data, e := os.ReadFile(files[0]); e != nil || !strings.Contains(string(data), "Friday digest") {
					t.Fatal("missing model summary")
				}
			}
			frame.BotID = bot
			frame.HostEpoch = 1
			frame.SessionID = strings.Repeat("e", 32)
			frame.TurnID = strings.Repeat("f", 32)
			e := protocol.TurnEngine{MessageID: strings.Repeat("1", 32), Engine: "claude"}
			send(protocol.TurnOffer, protocol.TurnOfferPayload{TurnEngine: e, Mode: "direct", Deadline: time.Now().Add(3 * time.Second)})
			read(protocol.TurnReady)
			start := protocol.TurnStartPayload{TurnEngine: e, AllowedTools: []string{}, Input: json.RawMessage(`{"message":"hello"}`), MemoryMode: "read_only", ExpiresAt: time.Now().Add(6 * time.Second)}
			if title {
				start.Origin = protocol.SessionTitleOrigin
			}
			if !interrupt && kind == "server" {
				body := []byte(strings.Repeat("😀", 5000) + "TAIL")
				start.CacheID = strings.Repeat("3", 32)
				tr := protocol.Transfer{ChatBotID: bot, ChatCacheID: start.CacheID, ID: strings.Repeat("2", 32), TargetNodeID: c.NodeID, ChatSessionID: frame.SessionID, FileName: "Paste-00000000-0000-4000-a000-000000000000.txt", FileSize: int64(len(body)), SHA256: hash(body)}
				receiver, err := c.receiveFile(tr)
				if err != nil {
					t.Fatal(err)
				}
				defer receiver.Close()
				if err = receiver.WriteChunk(body); err != nil {
					t.Fatal(err)
				}
				if _, err = receiver.Publish(true); err != nil {
					t.Fatal(err)
				}
				start.AllowedTools = []string{"read_context"}
				start.Input = json.RawMessage(`{"message":"read-pasted-document"}`)
				send(protocol.TurnStart, start)
				var call protocol.ToolCallPayload
				if json.Unmarshal(read(protocol.HostToolCall).Payload, &call) != nil || call.Tool != "read_context" {
					t.Fatal("missing context grant")
				}
				receipt, _ := json.Marshal(map[string]any{"text_upload": tr.ID, "filename": tr.FileName, "sha256": tr.SHA256, "offset": 5000})
				send(protocol.HostToolResult, protocol.ToolResultPayload{OK: true, Result: receipt})
			} else {
				send(protocol.TurnStart, start)
			}
			if interrupt {
				var pid string
				for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
					b, _ := os.ReadFile(filepath.Join(home, "pid"))
					if pid = strings.TrimSpace(string(b)); pid != "" {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if pid == "" {
					t.Fatal("no running inference")
				}
				if title {
					send(protocol.TurnCancel, protocol.TurnCancelPayload{Reason: "request ended"})
					for until := time.Now().Add(2 * time.Second); time.Now().Before(until); {
						if exec.Command("/bin/kill", "-0", pid).Run() != nil {
							return
						}
						time.Sleep(20 * time.Millisecond)
					}
					t.Fatal("title process survived request cancellation")
				}
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("runner did not drain")
				}
				if exec.Command("/bin/kill", "-0", pid).Run() == nil {
					t.Fatal("inference survived logout")
				}
				return
			}
			read(protocol.TurnStream)
			if !strings.Contains(string(read(protocol.TurnFinish).Payload), "headless reply") {
				t.Fatal("stdio reply")
			}
			if kind != "desktop" {
				return
			}
			for i, tc := range []struct{ input, want string }{
				{"auth", "CLI_AUTH_REQUIRED"}, {"timeout", "MODEL_TIMEOUT"}, {"native", "CLI_ACTION_DENIED"},
				{"empty", "EMPTY_REPLY"}, {"exit", "CLI_EXIT"},
			} {
				input, want := tc.input, tc.want
				frame.TurnID = fmt.Sprintf("%032x", i+1)
				send(protocol.TurnOffer, protocol.TurnOfferPayload{TurnEngine: e, Mode: "direct", Deadline: time.Now().Add(3 * time.Second)})
				read(protocol.TurnReady)
				send(protocol.TurnStart, protocol.TurnStartPayload{TurnEngine: e, AllowedTools: []string{}, Input: json.RawMessage(`{"message":"failure-` + input + `"}`), MemoryMode: "read_only", ExpiresAt: time.Now().Add(6 * time.Second)})
				payload := read(protocol.TurnFinish).Payload
				var v protocol.TurnFinishPayload
				if json.Unmarshal(payload, &v) != nil || v.Status != "failed" || v.Code != want || v.Text != nil || v.Stage != "inference" || v.ElapsedMS <= 0 || strings.Contains(string(payload), "never-return") {
					t.Fatal("unsafe or incomplete finish", input, v.Code)
				}
				if input == "exit" && (v.ExitCode == nil || *v.ExitCode != 7) {
					t.Fatal("exit code lost")
				}
				files, _ := filepath.Glob(filepath.Join(c.StateDir, "hosts", "*", "turn-failures.jsonl"))
				if len(files) != 1 {
					t.Fatal("missing local summary")
				}
				data, err := os.ReadFile(files[0])
				if err != nil || !strings.Contains(string(data), frame.TurnID) || !strings.Contains(string(data), want) || strings.Contains(string(data), "never-return") || strings.Contains(string(data), "failure-") {
					t.Fatal("unsafe or missing summary")
				}
			}
		})
	}
}

func TestHostRestrictedChat(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		want          bool
	}{
		{"codex", "0.179.0", true}, {"gemini", "0.74.1", true}, {"claude", "2.1.9", true},
		{"codex", "0.180.0", true}, {"codex", "0.178.9", false}, {"codex", "0.179.0-rc", false}, {"gemini", "0.75.0", true}, {"gemini", "0.74.0", false},
		{"claude", "", false}, {"claude", "2.0.0", false}, {"agy", "1.6.2", false}, {"pi-agent", "1.11.0", true}, {"pi-agent", "1.11.1", true}, {"pi-agent", "1.10.9", false}, {"pi-agent", "1.12.0-beta", false},
		{"opencode", "2.6.7", false}, {"kimi", "2.10.2", false}, {"qwen", "0.31.0", false}, {"custom", "0.179.0", false},
	} {
		if restrictedChat(tc.name, tc.version) != tc.want {
			t.Errorf("%s %s: unexpected chat eligibility", tc.name, tc.version)
		}
	}
}
