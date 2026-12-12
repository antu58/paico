package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func testCLIProbe() protocol.AgentProbeStatus {
	return protocol.AgentProbeStatus{Engine: "claude", Found: true, Runnable: true, Available: true, DefaultModel: "fixture/two", DefaultThinking: "off", Models: []protocol.AgentModelCapability{{ID: "fixture/one", DefaultThinking: "off", SupportedThinkingLevels: []string{"off"}}, {ID: "fixture/two", DefaultThinking: "off", SupportedThinkingLevels: []string{"off"}}}}
}
func configureTestCLI(a *app) {
	a.cloudAgentsMu.Lock()
	defer a.cloudAgentsMu.Unlock()
	a.cloudAgents = cloudAgentSnapshot{reachable: true, checkedAt: time.Now(), enabled: map[string]bool{"claude": true}, probes: map[string]protocol.AgentProbeStatus{"claude": testCLIProbe()}}
	a.chatDefaults = platformChatDefaults{Engine: "claude"}
}

func TestStorageBootstrap(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	t.Setenv("SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES", "1073741824")
	a.initCloudStorage(ctx)
	t.Setenv("SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES", "2147483648")
	a.initCloudStorage(ctx)
	if !exists(ctx, a.db, "SELECT 1 FROM platform_settings WHERE key='cloud_storage' AND default_cloud_storage_quota_bytes=1073741824") {
		t.Fatal("startup changed saved capacity")
	}
}
func TestStorageLeaseIsolation(t *testing.T) {
	var locks storageLeases
	ctx := context.Background()
	lease, err := locks.acquire(ctx, "one")
	if err != nil {
		t.Fatal(err)
	}
	locks.release("two", lease)
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := locks.acquire(wait, "one"); err != context.DeadlineExceeded {
		t.Fatal("wrong tenant released writer", err)
	}
	other, err := locks.acquire(ctx, "two")
	if err != nil {
		t.Fatal(err)
	}
	locks.release("one", lease)
	next, err := locks.acquire(ctx, "one")
	if err != nil || lease == next {
		t.Fatal("writer token reused", err)
	}
	locks.release("one", lease)
	locks.release("two", other)
	if len(locks.byToken) != 1 || locks.byUser["one"].token != next {
		t.Fatal("stale release lost active writer")
	}
	locks.release("one", next)
	if len(locks.byToken)+len(locks.byUser) != 0 {
		t.Fatal("writer not reclaimed")
	}
}

func TestAdminCloudStorage(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	t.Setenv("SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES", "")
	a.initCloudStorage(ctx)
	user, other := id(), id()
	exec(ctx, a.db, `INSERT INTO users(id,subject) VALUES($1,'Alice@example.test'),($2,'Bob')`, user, other)
	const base = "/api/v1/admin/cloud-storage"
	callPlatform(t, a, "GET", base, "", "", false, 403)
	call := func(path, body string, status int) map[string]any {
		t.Helper()
		method := "PATCH"
		if body == "" {
			method = "GET"
		}
		return platformObject(t, callPlatform(t, a, method, base+path, "", body, true, status))
	}
	current := call("?q=alice", "", 200)
	if current["default_quota_bytes"] != float64(5<<30) || len(current["users"].([]any)) != 1 {
		t.Fatal(current)
	}
	patch := func(v string, status int) map[string]any {
		return call("/users/"+user, `{"quota_bytes":`+v+`}`, status)
	}
	for _, v := range []string{"0", "-1", "1", "1.2", "10995116277761", `"1073741824"`} {
		patch(v, 400)
	}
	call("/users/"+user, "{}", 400)
	patch("1073741824", 200)
	must(a.storeReport(ctx, user, "worker", 1, 64<<20))
	must(a.storeReport(ctx, user, "worker", 1, 64<<20))
	if a.storeReport(ctx, user, "worker", 1, 0) != errStaleReport {
		t.Fatal("conflicting report accepted")
	}
	must(os.MkdirAll(filepath.Join(a.root, user), 0700))
	must(os.WriteFile(filepath.Join(a.root, user, "content"), []byte("a"), 0600))
	call("/default", `{"default_quota_bytes":67108864}`, 200)
	t.Setenv("SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES", "1073741824")
	a.initCloudStorage(ctx)
	for _, v := range []string{"1", "67108864", "67108865", "null"} {
		if got := patch(v, 400); got["code"] != "QUOTA_BELOW_USED" {
			t.Fatal(got)
		}
	}
	if got := storageSnapshot(ctx, a.db, user); got.QuotaBytes != 1<<30 || got.UsedBytes != 67108865 {
		t.Fatal(got)
	}
	if !exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE type='cloud_storage.updated' AND user_id=$1 HAVING count(*)=1`, other) {
		t.Fatal("missing default event")
	}
	patch("67108866", 200)
	if got := storageSnapshot(ctx, a.db, user); !allowsStorage(got, 1) || allowsStorage(got, 2) {
		t.Fatal(got)
	}
	call("/default", fmt.Sprintf(`{"default_quota_bytes":%d}`, 2<<30), 200)
	patch("null", 200)
	if got := storageSnapshot(ctx, a.db, user); got.QuotaBytes != 2<<30 {
		t.Fatal(got)
	}
	call("/default", `{"default_quota_bytes":67108864}`, 200)
	if got := storageSnapshot(ctx, a.db, user); got.FreeBytes != 0 || allowsStorage(got, 1) || !allowsStorage(got, -1) {
		t.Fatal(got)
	}
}
