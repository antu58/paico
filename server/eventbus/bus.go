// Package eventbus transports committed workspace invalidations and ephemeral
// account-scoped live events. Only the former are persisted in the outbox.
package eventbus

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

type Event struct {
	ID           string          `json:"event_id"`
	Type         string          `json:"type"`
	UserID       string          `json:"user_id"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	OccurredAt   time.Time       `json:"occurred_at"`
	Payload      json.RawMessage `json:"payload"`
}

// MemorySaveStatus is the entire public payload. Do not forward free text,
// including summaries from producers running an older release.
type MemorySaveStatus struct {
	BotID     string `json:"bot_id"`
	SessionID string `json:"session_id"`
	Status    string `json:"status"`
	Changed   bool   `json:"changed"`
	Count     int    `json:"count"`
	Operation string `json:"operation,omitempty"`
}

// Bus delivers best-effort live facts. A closed subscription means the caller
// must resubscribe and reload authoritative state; it never silently drops an
// event from a full local queue.
type Bus interface {
	Publish(context.Context, Event) error
	Subscribe(context.Context) (<-chan Event, error)
}

type Memory struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func (m *Memory) Subscribe(ctx context.Context) (<-chan Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ch := make(chan Event, 128)
	m.mu.Lock()
	if m.subs == nil {
		m.subs = make(map[chan Event]struct{})
	}
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.subs[ch]; ok {
			delete(m.subs, ch)
			close(ch)
		}
	}()
	return ch, nil
}

func (m *Memory) Publish(ctx context.Context, event Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- event:
		default:
			delete(m.subs, ch)
			close(ch)
		}
	}
	return nil
}
