package main

import (
	"os/exec"
	"path/filepath"
	"slices"
	"sync"

	"github.com/antu58/paico/packages/protocol"
)

// One cache per device connection. Only paths resolved from trusted local
// configuration or standard CLI names on PATH enter this cache. No network
// queries or child processes run under its mutex.
type agentDiscovery struct {
	box   *toolbox
	mu    sync.Mutex
	paths map[string]engine
	seq   uint64

	// Keep the newest completed probe for heartbeats too; a slow background
	// scan must not overwrite a newer explicit scan.
	tools                  []protocol.DeviceTool
	toolSeq, toolPublished uint64
	reportSeq              uint64
	detected               *[]string
	probes                 *[]protocol.AgentProbeStatus
}

func (d *agentDiscovery) scan(c config, localOnly bool) (map[string]engine, uint64) {
	configured := configuredAgents(c)
	resolved := make(map[string]engine, len(externalEngines))
	for _, name := range externalEngines {
		if c.toolbox != nil && protocol.ManagedCLI(name) {
			continue
		}
		if _, explicit := configured[name]; c.shared != nil && !explicit {
			continue
		}
		if e, ok := discoverEngine(configured, name, localOnly); ok {
			resolved[name] = e
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Replace the entire cache, including removals. The returned map is
	// immutable; dispatch updates its own cached entries separately.
	d.paths = make(map[string]engine, len(resolved))
	for name, e := range resolved {
		d.paths[name] = e
	}
	d.seq++
	return resolved, d.seq
}

func (d *agentDiscovery) publish(seq uint64, detected *[]string, probes *[]protocol.AgentProbeStatus) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if seq >= d.reportSeq {
		d.reportSeq, d.detected, d.probes = seq, detected, probes
	}
}

func (d *agentDiscovery) applyLatest(m *protocol.Message) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tools != nil {
		m.Tools = d.tools
	}
	if d.probes != nil {
		m.DetectedEngines, m.AgentProbes = d.detected, d.probes
		if d.box != nil {
			d.box.applyProgress(m)
		}
	}
}

func (d *agentDiscovery) resolveExternal(name string) (engine, bool) {
	d.mu.Lock()
	cached, found := d.paths[name]
	d.mu.Unlock()
	if found && name != "cursor" {
		if path, err := exec.LookPath(cached.Executable); err == nil && filepath.IsAbs(path) {
			return cached, true
		}
	}
	// Installations and removals may happen between background scans. A
	// missing or no-longer-executable cache entry gets a fresh local lookup.
	e, ok := resolveEngine(nil, name)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.paths == nil {
		d.paths = make(map[string]engine)
	}
	if ok {
		d.paths[name] = e
	} else {
		delete(d.paths, name)
	}
	return e, ok
}

// Dispatch is authorized by the server. Preserve explicit local adapter
// settings, but no longer require a local enable-list entry for external
// desktop/server engines. Shared cloud tenants still require
// explicit configuration.
func resolveExecutionEngine(c config, name string) (engine, bool) {
	if !slices.Contains(externalEngines, name) {
		return engine{}, false
	}
	if c.toolbox != nil && protocol.ManagedCLI(name) {
		return c.toolbox.resolve(name)
	}
	configured := configuredAgents(c)
	if _, explicit := configured[name]; explicit {
		return resolveEngine(configured, name)
	}
	if c.shared != nil {
		return engine{}, false
	}
	if c.discovery != nil {
		return c.discovery.resolveExternal(name)
	}
	return resolveEngine(nil, name)
}
