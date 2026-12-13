package platform

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func liveJS(t *testing.T, key, name string) nats.JetStreamContext {
	t.Helper()
	url := os.Getenv(key)
	if url == "" {
		t.Skip("isolated Docker fixture required")
	}
	nc, e := nats.Connect(url, nats.CustomInboxPrefix("_INBOX."+name), nats.ErrorHandler(func(*nats.Conn, *nats.Subscription, error) {}))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(nc.Close)
	js, e := nc.JetStream(nats.MaxWait(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	return js
}

func TestIntegrationConfigurationOnlyService(t *testing.T) {
	admin := liveJS(t, "EVENT_TEST_ADMIN_URL", "event-admin")
	m, e := Load(os.Getenv("EVENT_TEST_MANIFEST"))
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	before, e := admin.ConsumerInfo("BASE_EVENTS", "event-demo-user-deleted")
	if e != nil {
		t.Fatal(e)
	}
	ops, e := Apply(ctx, admin, m, false)
	if e != nil || len(ops) != 0 {
		t.Fatalf("non-idempotent apply: %v %v", ops, e)
	}
	after, e := admin.ConsumerInfo("BASE_EVENTS", "event-demo-user-deleted")
	if e != nil {
		t.Fatal(e)
	}
	if !after.Created.Equal(before.Created) || after.AckFloor.Consumer != before.AckFloor.Consumer || after.AckFloor.Stream != before.AckFloor.Stream {
		t.Fatal("apply reset existing progress")
	}
	producer := liveJS(t, "EVENT_TEST_PRODUCER_URL", "acceptance-producer")
	raw, _ := json.Marshal(map[string]string{"message_id": os.Getenv("EVENT_TEST_RUN"), "arbitrary_business_field": "outside-base-contract"})
	if _, e = producer.Publish("nb.acceptance.created.v1", raw); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"a", "b"} {
		js := liveJS(t, "EVENT_TEST_READER_"+name+"_URL", "acceptance-reader-"+name)
		sub, e := js.PullSubscribe("nb.acceptance.created.v1", "acceptance-reader-"+name, nats.Bind("BASE_EVENTS", "acceptance-reader-"+name))
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for i := 0; i < 100; i++ {
			messages, e := sub.Fetch(1, nats.MaxWait(time.Second))
			if e != nil {
				t.Fatal(e)
			}
			msg := messages[0]
			var body map[string]string
			if e = json.Unmarshal(msg.Data, &body); e != nil {
				t.Fatal(e)
			}
			if e = msg.AckSync(); e != nil {
				t.Fatal(e)
			}
			if body["message_id"] == os.Getenv("EVENT_TEST_RUN") {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("independent durable did not receive fact")
		}
	}
	// A changed delivery filter is rejected even with --update; its cursor stays.
	m.Services[0].Consume[0].FilterSubject = "nb.acceptance.created.v1"
	if _, e = Apply(ctx, admin, m, true); e == nil {
		t.Fatal("incompatible filter silently changed")
	}
	actual, e := admin.ConsumerInfo("BASE_EVENTS", "event-demo-user-deleted")
	if e != nil || actual.Config.FilterSubject != "nb.identity.user.deleted.v1" {
		t.Fatal("failed preflight mutated consumer")
	}
}
