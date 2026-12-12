package main

import (
	"context"
	"errors"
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

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

const mockCodexAppServer = `#!/usr/bin/env python3
import json,os,sys,time
assert sys.argv[1:] == ["app-server", "--listen", "stdio://"]
assert os.environ["CODEX_HOME"] == os.environ["MOCK_CODEX_HOME"]
assert os.environ["HTTPS_PROXY"] == "http://fixture.invalid:1234"
with open(os.environ["MOCK_PID"],"w") as f: f.write(str(os.getpid()))
def receive(method):
    value=json.loads(sys.stdin.readline())
    assert value["jsonrpc"]=="2.0" and value["method"]==method, value
    return value
def reply(req,result):
    print(json.dumps({"jsonrpc":"2.0","id":req["id"],"result":result}),flush=True)
init=receive("initialize")
assert init["params"]=={"clientInfo":{"name":"skiff","version":"0.1.0"},"capabilities":{"experimentalApi":True}}
if os.getenv("MOCK_OUTCOME")=="hang":
    time.sleep(60)
reply(init,{"serverInfo":{"name":"mock"}})
ready=receive("initialized")
assert "id" not in ready and ready["params"]=={}
outcome=os.environ["MOCK_OUTCOME"]
if outcome!="read":
    request=receive("account/rateLimitResetCredit/consume")
    assert request["params"]=={"idempotencyKey":"fixture-uuid","creditId": "card-1" if outcome!="noCredit" else None}
    reply(request,{"outcome":outcome})
request=receive("account/rateLimits/read")
assert request["params"]=={"excludeResetCreditDetails":False}
# Notifications can precede a response and must not be mistaken for it.
print(json.dumps({"method":"account/rateLimits/updated","params":{}}),flush=True)
reply(request,{"accountId":"must-not-leave-node","rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300}},
    "rateLimitsByLimitId":{"codex":{"primary":{"usedPercent":0 if outcome=="reset" else 80,"windowDurationMins":300,"resetsAt":int(time.time())+3600},"secondary":{"usedPercent":0 if outcome=="reset" else 60,"windowDurationMins":10080,"resetsAt":int(time.time())+604800}}},
    "rateLimitResetCredits":{"availableCount": 0 if outcome=="reset" else 1,
    "credits":None if outcome=="noCredit" else [{"id":"card-1","title":None,"description":"fixture","status":"redeemed" if outcome=="reset" else "available","resetType":"codexRateLimits","grantedAt":1700000000,"expiresAt":None}]}})
assert sys.stdin.read()==""
with open(os.environ["MOCK_EXIT"],"w") as f: f.write("graceful")
`

func mockCodexConfig(t *testing.T, outcome string) (config, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	dir := t.TempDir()
	bin, pid, exited := filepath.Join(dir, "codex"), filepath.Join(dir, "pid"), filepath.Join(dir, "exited")
	if err := os.WriteFile(bin, []byte(mockCodexAppServer), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("MOCK_CODEX_HOME", dir)
	t.Setenv("HTTPS_PROXY", "http://fixture.invalid:1234")
	t.Setenv("MOCK_OUTCOME", outcome)
	t.Setenv("MOCK_PID", pid)
	t.Setenv("MOCK_EXIT", exited)
	return config{DeviceType: "desktop", StateDir: dir, Engines: map[string]engine{"codex": {Executable: bin}}}, pid, exited
}
func assertMockExited(t *testing.T, pid string) {
	t.Helper()
	b, err := os.ReadFile(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err = exec.Command("kill", "-0", strings.TrimSpace(string(b))).Run(); err == nil {
		t.Fatal("app-server was not reaped")
	}
}
func TestCodexResetCreditProtocolAndCleanup(t *testing.T) {
	for _, outcome := range []string{"read", "reset", "nothingToReset", "noCredit", "alreadyRedeemed"} {
		t.Run(outcome, func(t *testing.T) {
			c, pid, exited := mockCodexConfig(t, outcome)
			var request *protocol.CodexResetCreditRequest
			if outcome != "read" {
				request = &protocol.CodexResetCreditRequest{IdempotencyKey: "fixture-uuid"}
				if outcome != "noCredit" {
					id := "card-1"
					request.CreditID = &id
				}
			}
			result, err := codexResetCredits(context.Background(), c, request)
			if err != nil {
				t.Fatal(err)
			}
			if result.Quota == nil || len(result.Quota.Windows) != 2 || result.Quota.Windows[0].Name != "5小时窗口" || result.Quota.Windows[1].Name != "7天窗口" {
				t.Fatalf("bad quota: %+v", result.Quota)
			}
			if outcome == "reset" {
				if result.AvailableCount != 0 || *result.Quota.Windows[0].UsedPercent != 0 || result.Credits[0].Status != "redeemed" {
					t.Fatalf("bad reset: %+v", result)
				}
			} else if result.AvailableCount != 1 || *result.Quota.Windows[0].UsedPercent != 80 {
				t.Fatalf("bad query: %+v", result)
			}
			if outcome == "noCredit" && result.Credits != nil {
				t.Fatal("lost nullable details")
			}
			if outcome != "read" && result.Outcome != outcome {
				t.Fatal("outcome mismatch")
			}
			if b, e := os.ReadFile(exited); e != nil || string(b) != "graceful" {
				t.Fatalf("graceful shutdown missing: %v", e)
			}
			assertMockExited(t, pid)
		})
	}
}
func TestCodexResetCreditTimeoutReapsChild(t *testing.T) {
	c, pid, _ := mockCodexConfig(t, "hang")
	start := time.Now()
	_, err := codexResetCreditsWithTimeout(context.Background(), c, nil, 500*time.Millisecond)
	if !errors.Is(err, errCodexResetTimeout) || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout failed: %v, %v", err, time.Since(start))
	}
	assertMockExited(t, pid)
}
func TestCodexResetCreditQuotaOutranksOldSessions(t *testing.T) {
	c, _, _ := mockCodexConfig(t, "reset")
	dir := filepath.Join(c.StateDir, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	event := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"window_minutes":300}}}}`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(dir, "old.jsonl"), []byte(event+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	samples := &nodeTelemetry{}
	before := samples.snapshot(context.Background(), c, true, true)
	if q := before.AgentQuotas["codex"]; q == nil || *q.Windows[0].UsedPercent != 100 {
		t.Fatal("fixture did not sample old quota")
	}
	card := "card-1"
	// Exercise the actual device RPC dispatcher with a real WS connection.
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		accepted <- ws
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	peer := <-accepted
	defer peer.Close()
	_ = peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	conn := &connection{ws: ws}
	ops := newDeviceOperations(context.Background(), c, "", conn)
	ops.telemetry = samples
	requestID := strings.Repeat("a", 32)
	if !ops.handle(protocol.Message{Type: protocol.CodexResetCreditsConsume, RequestID: requestID, ResetCreditRequest: &protocol.CodexResetCreditRequest{CreditID: &card, IdempotencyKey: "fixture-uuid"}}) {
		t.Fatal("device operation did not claim reset request")
	}
	var reply protocol.Message
	if err = peer.ReadJSON(&reply); err != nil || reply.Type != protocol.CodexResetCreditsResult || reply.RequestID != requestID || reply.ResetCreditResult == nil || reply.ResetCreditResult.Outcome != "reset" {
		t.Fatalf("bad device response: %+v %v", reply, err)
	}
	ops.wg.Wait()
	samples.quotas["codex"] = cachedQuota{} // force a fresh session scan, not just a cache hit
	after := samples.snapshot(context.Background(), c, true, true)
	if q := after.AgentQuotas["codex"]; q == nil || *q.Windows[0].UsedPercent != 0 {
		t.Fatal("old session resurrected exhausted quota")
	}
	// An already prepared heartbeat must also use the official watermark.
	if q := samples.codexQuotaLocked(before.AgentQuotas["codex"]); *q.Windows[0].UsedPercent != 0 {
		t.Fatal("stale heartbeat could overwrite reset")
	}
	if err = samples.heartbeat(conn, before); err != nil {
		t.Fatal(err)
	}
	var heartbeat protocol.Message
	if err = peer.ReadJSON(&heartbeat); err != nil || heartbeat.Type != "heartbeat" || heartbeat.AgentQuotas["codex"] == nil || *heartbeat.AgentQuotas["codex"].Windows[0].UsedPercent != 0 {
		t.Fatalf("stale heartbeat sent after reset: %+v %v", heartbeat, err)
	}
}
