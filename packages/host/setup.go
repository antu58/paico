package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Setup uses the chat sandbox, not a general-purpose shell or a memory turn.
func (k *Kernel) startSetup(m protocol.Message, p *primary) {
	var d protocol.TurnStartPayload
	if p == nil || p.epoch != m.HostEpoch || !k.assignedSetup(m) || json.Unmarshal(m.Payload, &d) != nil || !k.runtime.Ready(d.TurnEngine) || d.ExpiresAt.After(time.Now().Add(4*time.Minute)) {
		k.reply(m, protocol.PaiSetupResult, protocol.PaiSetupOutput{})
		return
	}
	if stop := k.setups[m.BotID]; stop != nil {
		stop()
	}
	ctx, cancel := context.WithDeadline(k.ctx, d.ExpiresAt)
	k.setups[m.BotID] = cancel
	d.AllowedTools = []string{}
	d.MemoryMode = "none"
	k.wg.Go(func() {
		defer cancel()
		text, _, err := k.runtime.Run(ctx, d, "", func(string) {}, func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error) {
			return protocol.ToolResultPayload{}, os.ErrPermission
		})
		k.mu.Lock()
		defer k.mu.Unlock()
		if ctx.Err() != nil || k.stores[m.BotID] != p || !k.assignedSetup(m) {
			return
		}
		delete(k.setups, m.BotID)
		var out protocol.PaiSetupOutput
		if err != nil || len(text) > 32768 || json.Unmarshal([]byte(text), &out) != nil || !out.Valid() || !saveSoul(p.dir, out.Soul) {
			out = protocol.PaiSetupOutput{}
		}
		k.reply(m, protocol.PaiSetupResult, out)
	})
}
func (k *Kernel) assignedSetup(m protocol.Message) bool {
	return slices.ContainsFunc(k.config.Bots, func(b protocol.HostAssignment) bool { return b.ID == m.BotID && b.SetupAttempt == m.RequestID })
}
func saveSoul(dir, soul string) bool {
	f, err := os.CreateTemp(dir, ".soul-")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.TrimSpace(soul) + "\n")
	return f.Close() == nil && err == nil && os.Rename(f.Name(), filepath.Join(dir, "SOUL.md")) == nil
}
