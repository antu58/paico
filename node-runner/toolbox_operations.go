package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Private desktop IPC. Check only the catalog's current slots, without
// launching tools, reading credentials or replacing full heartbeat results.
func (c config) toolboxStatus() []protocol.AgentProbeStatus {
	rows := probeResolvedAgents(context.Background(), c.agentCatalog(), nil, false, true, nil, c.toolbox)
	m := protocol.Message{AgentProbes: &rows}
	c.toolbox.applyProgress(&m)
	return *m.AgentProbes
}

func (b *toolbox) applyProgress(m *protocol.Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.operations) == 0 {
		return
	}
	rows := slices.Clone(*m.AgentProbes)
	for i, p := range rows {
		if op := b.operations[p.Engine]; op != nil {
			progress := op.progress
			rows[i].Progress = &progress
		}
	}
	m.AgentProbes = &rows
}

func (b *toolbox) begin(ctx context.Context, name, action string) (context.Context, string) {
	if b == nil || !protocol.ManagedCLI(name) || !protocol.CLIAction(action) {
		return nil, "unsupported"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	op := b.operations[name]
	if action == "cancel" {
		if op != nil && op.cancel != nil && op.progress.Action != "uninstall" && op.progress.Action != "logout" {
			op.cancel()
		}
		return nil, ""
	}
	if op != nil && op.cancel != nil {
		return nil, "busy"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	b.operations[name] = &cliOperation{cancel: cancel, progress: protocol.CLIProgress{Action: action}}
	return ctx, ""
}

func (d *deviceOperations) manageCLI(m protocol.Message) {
	b := d.config.toolbox
	ctx, code := b.begin(d.ctx, m.Tool, m.Status)
	_ = d.conn.Send(protocol.Message{Type: protocol.ManageCLIResult, RequestID: m.RequestID, Error: code})
	if ctx == nil {
		return
	}
	d.wg.Go(func() {
		publish := func() {
			if d.ctx.Err() == nil {
				_ = d.conn.heartbeat(protocol.Message{})
			}
		}
		publish()
		var err error
		if m.Status == "logout" {
			err = b.logout(ctx, m.Tool)
		} else if m.Status == "uninstall" {
			err = b.uninstall(m.Tool)
		} else {
			var last time.Time
			err = b.install(ctx, m.Tool, m.Status, func(bytes, total int64) {
				if time.Since(last) < time.Second && bytes != total {
					return
				}
				last = time.Now()
				b.mu.Lock()
				op := b.operations[m.Tool]
				op.progress.Bytes, op.progress.Total = bytes, max(total, 0)
				b.mu.Unlock()
				publish()
			})
		}
		if err == nil || m.Status == "logout" {
			_, probes := reportAgentProbesWithCache(d.ctx, d.config, false, d.config.agyModels)
			if err == nil && m.Status == "logout" && !slices.ContainsFunc(*probes, func(p protocol.AgentProbeStatus) bool { return p.Engine == m.Tool && p.Status == "needs_login" }) {
				err = errors.New("auth_check")
			}
		}
		b.mu.Lock()
		op := b.operations[m.Tool]
		delete(b.operations, m.Tool)
		if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			reason := "storage"
			switch err.Error() {
			case "network", "integrity", "unsupported", "package", "busy", "auth_check":
				reason = err.Error()
			default:
				if protocol.CLISelfTestFailure(err.Error()) {
					reason = err.Error()
				}
			}
			if ctx.Err() != nil {
				reason = "network"
			}
			b.operations[m.Tool] = &cliOperation{progress: protocol.CLIProgress{Action: m.Status, Error: reason}}
		}
		op.cancel()
		b.mu.Unlock()
		publish()
	})
}
