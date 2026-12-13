package loginrecovery

import (
	"context"
	"errors"
	"github.com/alicebob/miniredis/v2"
	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
	"testing"
	"time"
)

func TestNavigationBindingIsolationExpiryAndSingleConsumption(t *testing.T) {
	redis := miniredis.RunT(t)
	store, err := sharedstate.NewRedisLimiter(sharedstate.Config{Addr: redis.Addr(), KeyPrefix: "navigation-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	manager := New(store, []byte("a-test-key-that-is-not-a-real-secret"))
	ctx := context.Background()
	key := Key("app-a", "state-a")
	target := "https://app.test/deep?q=中文#details"
	if err := manager.Save(ctx, key, "browser-a", target, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.Read(ctx, key, "browser-b"); !errors.Is(err, ErrBinding) {
		t.Fatalf("wrong browser: %v", err)
	}
	if _, _, err := manager.Read(ctx, Key("app-b", "state-a"), "browser-a"); !errors.Is(err, ErrExpired) {
		t.Fatalf("wrong app: %v", err)
	}
	raw, _ := store.WebGet(ctx, key)
	if ok, err := store.WebCreate(ctx, Key("app-b", "state-a"), raw, TTL); err != nil || !ok {
		t.Fatal(err)
	}
	if _, _, err := manager.Read(ctx, Key("app-b", "state-a"), "browser-a"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("encrypted navigation was transplantable across apps")
	}
	record, err := manager.Recover(ctx, key, "browser-a")
	if err != nil || record.Target != target {
		t.Fatalf("recover: %+v %v", record, err)
	}
	if _, err := manager.Recover(ctx, key, "browser-a"); !errors.Is(err, ErrExpired) {
		t.Fatal("navigation record was reusable")
	}
	if err := manager.Save(ctx, key, "browser-a", target, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Recover(ctx, key, "browser-a"); !errors.Is(err, ErrRetry) {
		t.Fatalf("retry loop guard: %v", err)
	}
	redis.FastForward(TTL + time.Second)
	if _, _, err := manager.Read(ctx, key, "browser-a"); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired navigation: %v", err)
	}
	_ = store.Close()
	if _, _, err := manager.Read(ctx, key, "browser-a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("storage failure treated as expiry: %v", err)
	}

}
