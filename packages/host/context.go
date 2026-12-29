package host

import (
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

type contextBody struct {
	engine  protocol.TurnEngine
	origin  string
	expires time.Time
	total   int
	raw     []byte
}

func (k *Kernel) contextLimit() int {
	return max(0, min(k.runtime.MaxContextBytes, protocol.MaxContextBytes))
}

// Charge received bytes, not the sender's declared size. Keep the charge
// through inference so completed assemblies cannot evade the process limit.
func (k *Kernel) hasContextRoom(t *localTurn, extra int) bool {
	active, used := 1, extra+t.contextSize
	for _, other := range k.turns {
		if other != t && (other.body != nil || other.contextSize > 0) {
			active++
			used += other.contextSize
		}
	}
	return active <= 4 && used <= 2*protocol.MaxContextBytes
}

func (k *Kernel) rejectBody(t *localTurn, code string) {
	delete(k.turns, t.frame.TurnID)
	t.cancel()
	t.body = nil
	k.finish(t.frame, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: code, Stage: "setup"}, "")
}

func (k *Kernel) acceptContext(t *localTurn, p *primary, m protocol.Message) {
	raw := m.Payload
	b := t.body
	if b == nil {
		return
	}
	var part protocol.TurnContextPayload
	if !utf8.Valid(raw) || json.Unmarshal(raw, &part) != nil || part.Offset != len(b.raw) || part.Text == "" || part.Total <= 0 || b.total != 0 && part.Total != b.total || len(part.Text) > part.Total-part.Offset {
		k.rejectBody(t, "RUNTIME_FAILED")
		return
	}
	last := part.Offset+len(part.Text) == part.Total
	if last && !workerID.MatchString(m.ContextReceipt) || !last && m.ContextReceipt != "" {
		k.rejectBody(t, "RUNTIME_FAILED")
		return
	}
	t.frame.ContextReceipt = m.ContextReceipt
	if part.Total > k.contextLimit() || !k.hasContextRoom(t, len(part.Text)) {
		k.rejectBody(t, protocol.CodeHostContextCapacity)
		return
	}
	b.total = part.Total
	b.raw = append(b.raw, part.Text...)
	t.contextSize = len(b.raw)
	if !last {
		return
	}
	var data protocol.TurnStartPayload
	if json.Unmarshal(b.raw, &data) != nil || data.BodyFollows || data.TurnEngine != b.engine || data.Origin != b.origin || !data.ExpiresAt.Equal(b.expires) || !validCanvasInput(data) || !k.runtime.Ready(data.TurnEngine) || t.ctx.Err() != nil {
		k.rejectBody(t, "RUNTIME_FAILED")
		return
	}
	t.body = nil
	k.startRuntime(t, p, data)
}
