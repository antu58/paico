package push

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestPGStore_Migrations_CoreFlow_And_SkipLockedConcurrency(t *testing.T) {
	dsn := os.Getenv("PUSH_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("PUSH_TEST_DATABASE_URL not set; skipping PostgreSQL 16 integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Verify idempotent migrate up -> migrate down -> migrate up cycle.
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp #1: %v", err)
	}
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp idempotent #2: %v", err)
	}
	if err := MigrateDown(ctx, dsn); err != nil {
		t.Fatalf("MigrateDown: %v", err)
	}
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp #3 after down: %v", err)
	}

	store, err := OpenPGStore(ctx, dsn, true)
	if err != nil {
		t.Fatalf("OpenPGStore: %v", err)
	}
	defer store.Close()

	// 2. Run the full end-to-end HTTP + auth + idempotency + suppression + retry + invalid-token suite on PG16.
	runCoreFlowSuite(t, store)

	// 3. Verify FOR UPDATE SKIP LOCKED concurrent multi-worker claiming yields zero duplicates.
	now := time.Now().UTC()
	appID := "skip-locked-app"
	_, err = store.CreateApp(ctx, App{
		AppID:     appID,
		Name:      "Concurrency Test App",
		Enabled:   true,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateApp concurrency: %v", err)
	}

	const totalDeliveries = 40
	deliveries := make([]Delivery, 0, totalDeliveries)
	msgID := NewID("msg")
	for i := 0; i < totalDeliveries; i++ {
		deliveries = append(deliveries, Delivery{
			DeliveryID:  NewID("dlv"),
			MessageID:   msgID,
			AppID:       appID,
			UserID:      fmt.Sprintf("u-%d", i),
			DeviceID:    fmt.Sprintf("d-%d", i),
			Platform:    PlatformIOS,
			Vendor:      VendorApple,
			Channel:     ChannelAPNs,
			PushToken:   fmt.Sprintf("tok-%d", i),
			Status:      DeliveryQueued,
			MaxAttempts: 3,
			NextRetryAt: now.Add(-time.Second),
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	}
	_, _, err = store.CreateMessageWithDeliveries(ctx, Message{
		MessageID:   msgID,
		AppID:       appID,
		Title:       "Concurrent",
		Body:        "SKIP LOCKED",
		Priority:    PriorityNormal,
		TTLSeconds:  3600,
		ExpiresAt:   now.Add(time.Hour),
		CreatedAt:   now,
	}, deliveries)
	if err != nil {
		t.Fatalf("CreateMessageWithDeliveries: %v", err)
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	const workers = 8
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				claimed, claimErr := store.ClaimPendingDeliveries(ctx, now, 3)
				if claimErr != nil {
					t.Errorf("ClaimPendingDeliveries: %v", claimErr)
					return
				}
				if len(claimed) == 0 {
					return
				}
				mu.Lock()
				for _, d := range claimed {
					seen[d.DeliveryID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(seen) != totalDeliveries {
		t.Fatalf("expected %d unique deliveries claimed, got %d", totalDeliveries, len(seen))
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("delivery %s was double-claimed %d times!", id, count)
		}
	}
}
