package host

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type upkeep struct {
	request, day string
	deadline     time.Time
	cancel       context.CancelFunc
}

func (k *Kernel) stopNight(bot string) {
	if pending := k.nightly[bot]; pending != nil && pending.cancel != nil {
		pending.cancel()
	}
	delete(k.nightly, bot)
}
func (k *Kernel) idle(bot string) bool {
	for _, t := range k.turns {
		if t.frame.BotID == bot {
			return false
		}
	}
	for _, o := range k.offers {
		if o.frame.BotID == bot && time.Now().Before(o.offer.Deadline) {
			return false
		}
	}
	return true
}

func (k *Kernel) night(now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.nightLocked(now)
}

func (k *Kernel) nightLocked(now time.Time) {
	loc, e := time.LoadLocation(k.config.Timezone)
	if k.draining || e != nil || !k.config.UpkeepEnabled || now.In(loc).Hour() < k.config.NightlyHour || k.ctx.Err() != nil || k.runtime.Run == nil {
		return
	}
	day := now.In(loc).Format(time.DateOnly)
	for bot, p := range k.stores {
		if pending := k.nightly[bot]; pending != nil {
			if time.Now().Before(pending.deadline) {
				continue
			}
			k.stopNight(bot)
		}
		if !k.idle(bot) || !p.available() {
			continue
		}
		meta, err := p.checkedMeta(bot)
		if err != nil || day <= meta.Last {
			continue
		}
		req := meta.Cursor
		req.Limit = 64
		m := protocol.Message{BotID: bot, HostEpoch: p.epoch, RequestID: nonce()}
		if k.reply(m, protocol.UpkeepContext, req) == nil {
			k.nightly[bot] = &upkeep{request: m.RequestID, day: day, deadline: time.Now().Add(time.Minute)}
		}
	}
}

func (k *Kernel) applyNight(m protocol.Message, p *primary) {
	pending := k.nightly[m.BotID]
	if pending == nil || pending.request != m.RequestID || pending.cancel != nil {
		return
	}
	var out protocol.UpkeepResultPayload
	if json.Unmarshal(m.Payload, &out) != nil || !out.Enabled || out.Timezone != k.config.Timezone || !k.config.UpkeepEnabled || !k.idle(m.BotID) || out.Chat == nil || !k.runtime.Ready(*out.Chat) || !json.Valid(out.Next) {
		k.stopNight(m.BotID)
		return
	}
	var messages, closures []json.RawMessage
	for _, raw := range out.Messages {
		var v struct{ ID, Content string }
		if json.Unmarshal(raw, &v) == nil && workerID.MatchString(v.ID) && p.safe(v.Content) {
			messages = append(messages, raw)
		}
	}
	for _, raw := range out.Closures {
		var row []string
		if json.Unmarshal(raw, &row) == nil && len(row) == 4 && p.safe(strings.Join(row, "\n")) {
			closures = append(closures, raw)
		}
	}
	if len(messages)+len(closures) == 0 {
		// Advance over filtered evidence without consuming today's run.
		meta, e := p.checkedMeta(m.BotID)
		var cursor protocol.UpkeepContextPayload
		if e == nil && json.Unmarshal(out.Next, &cursor) == nil && cursor != meta.Cursor {
			meta.Cursor = cursor
			if err := p.atomic(stateFile, string(marshal(meta))); err != nil {
				memoryFailure(err, 0, true)
			}
		}
		k.stopNight(m.BotID)
		return
	}
	night := &checkpoint{pending.day, out.Next}
	a, page, e := p.beginMemory(m.RequestID, m.RequestID, night)
	if e != nil {
		memoryOpenFailure(m.BotID, m.RequestID, e)
		k.stopNight(m.BotID)
		return
	}
	pending.deadline = time.Now().Add(10 * time.Minute)
	ctx, cancel := context.WithDeadline(k.ctx, pending.deadline)
	pending.cancel = cancel
	d := protocol.TurnStartPayload{TurnEngine: *out.Chat, Origin: "memory_upkeep", MemoryMode: "read_write", AllowedTools: []string{"read_memory_index", "remember_fact", "forget_fact"}, ExpiresAt: pending.deadline, Input: marshal(map[string]any{"date": pending.day, "messages": messages, "closures": closures})}
	memoryTools(&d)
	d.MemoryRules += nightRules
	k.wg.Go(func() {
		text, err := k.runtime.Run(ctx, d, page, nil, func(string) {}, func(v protocol.ToolCallPayload) (protocol.ToolResultPayload, error) {
			if ctx.Err() != nil || !protocol.IsMemoryTool(v.Tool) {
				return protocol.ToolResultPayload{}, os.ErrPermission
			}
			return a.tool(v), nil
		})
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.nightly[m.BotID] != pending {
			return
		}
		defer k.stopNight(m.BotID)
		if err != nil || ctx.Err() != nil || !k.idle(m.BotID) || strings.TrimSpace(text) == "" {
			return
		}
		if changed, err := p.commit(ctx, m.RequestID, a.changes, night); err != nil {
			a.failed(err)
		} else if changed != nil {
			k.reply(m, protocol.MemoryChanged, struct{}{})
		}
	})
}
