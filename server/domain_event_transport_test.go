package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestDomainEventWireContract(t *testing.T) {
	e := DomainEvent{MessageID: "evt-123", Source: domainEventSource, Type: "device.joined", Subject: "skiff.events.device.joined", OccurredAt: time.Now().UTC(), UserID: "user-123", Data: json.RawMessage(`{"device_type":"desktop","node_id":"desktop-123"}`)}
	body, err := wireEvent(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*eventEnvelope, *nats.Msg)
	}{
		{"round trip", nil},
		{"topic binding", func(w *eventEnvelope, m *nats.Msg) { m.Subject = "skiff.events.worker.succeeded" }},
		{"version", func(w *eventEnvelope, m *nats.Msg) { w.Version = "0.3" }},
		{"schema", func(w *eventEnvelope, m *nats.Msg) { w.Type = "device.joined.v2" }},
		{"topic scope", func(w *eventEnvelope, m *nats.Msg) { w.Type = "worker.succeeded.v1" }},
		{"content", func(w *eventEnvelope, m *nats.Msg) { w.ContentType = "text/plain" }},
		{"source", func(w *eventEnvelope, m *nats.Msg) { w.Source = "urn:other" }},
		{"missing user", func(w *eventEnvelope, m *nats.Msg) { w.Data.UserID = "" }},
		{"missing node", func(w *eventEnvelope, m *nats.Msg) { w.Data.Fact = json.RawMessage(`{}`) }},
		{"time", func(w *eventEnvelope, m *nats.Msg) { w.Time = time.Time{} }},
		{"dedup binding", func(w *eventEnvelope, m *nats.Msg) { m.Header.Set(nats.MsgIdHdr, "different") }},
		{"duplicate ID header", func(w *eventEnvelope, m *nats.Msg) { m.Header.Add(nats.MsgIdHdr, w.ID) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := nats.NewMsg(e.Subject)
			m.Header.Set(nats.MsgIdHdr, e.MessageID)
			var w eventEnvelope
			if err := json.Unmarshal(body, &w); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				tc.change(&w, m)
			}
			m.Data, _ = json.Marshal(w)
			got, err := readWireEvent(m)
			if tc.change == nil {
				if err != nil || got.MessageID != e.MessageID || got.Type != e.Type || got.UserID != e.UserID || !got.OccurredAt.Equal(e.OccurredAt) {
					t.Fatalf("round trip: %+v, %v", got, err)
				}
			} else if err == nil {
				t.Fatal("accepted invalid envelope")
			}
		})
	}
}
func TestEventPlatformRejectsMissingRouterCredentials(t *testing.T) {
	if _, _, err := connectEvents("nats://127.0.0.1:1", "skiff-event-router", "skiff-server", "only-producer"); err == nil {
		t.Fatal("using publisher identity for consumer")
	}
}
