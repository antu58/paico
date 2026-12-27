package main

import (
	"maps"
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
	preferences sync.Mutex
	box         *toolbox
	mu          sync.Mutex
	paths       map[string]engine
	seq         uint64

	// Keep the newest completed probe for heartbeats too; a slow background
	// scan must not overwrite a newer explicit scan.
	tools                  []protocol.DeviceTool
	toolStatus             string
	toolSeq, toolPublished uint64
	reportSeq              uint64
	revision               string
	detected               *[]string
	probes                 *[]protocol.AgentProbeStatus
}

// Only the target runner knows its package platform. A missing installation
// still has a catalog entry. A PATH hit never creates one on the desktop.
func (c config) agentCatalog() []string {
	if c.DeviceType != "desktop" {
		return externalEngines
	}
	names := []string{}
	if c.toolbox != nil && supportedPlatform() {
		for _, name := range externalEngines {
			if protocol.ManagedCLI(name) {
				names = append(names, name)
			}
		}
	}
	return names
}

func (d *agentDiscovery) prepare(c config, localOnly bool) (map[string]engine, uint64) {
	var resolved map[string]engine
	if c.DeviceType != "desktop" {
		resolved = discoverExternalAgents(c, localOnly)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.paths = maps.Clone(resolved)
	d.seq++
	return resolved, d.seq
}

func discoverExternalAgents(c config, localOnly bool) map[string]engine {
	configured := configuredAgents(c)
	resolved := make(map[string]engine, len(externalEngines))
	for _, name := range externalEngines {
		if c.toolbox != nil && protocol.ManagedCLI(name) {
			continue
		}
		if e, ok := discoverEngine(configured, name, localOnly); ok {
			resolved[name] = e
		}
	}
	return resolved
}

func (d *agentDiscovery) publish(seq uint64, detected *[]string, probes *[]protocol.AgentProbeStatus) {
	revision := protocol.CatalogRevision(*probes)
	d.mu.Lock()
	defer d.mu.Unlock()
	if seq >= d.reportSeq {
		d.revision = revision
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
		m.DetectedEngines, m.AgentProbes, m.CatalogRevision = d.detected, d.probes, d.revision
		if d.box != nil {
			d.box.applyProgress(m)
			if m.AgentProbes != d.probes {
				m.CatalogRevision = protocol.CatalogRevision(*m.AgentProbes)
			}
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
// settings on servers. Desktop uses only managed tools.
func resolveExecutionEngine(c config, name string) (engine, bool) {
	if !slices.Contains(c.agentCatalog(), name) {
		return engine{}, false
	}
	if c.toolbox != nil && protocol.ManagedCLI(name) {
		return c.toolbox.resolve(name)
	}
	configured := configuredAgents(c)
	if _, explicit := configured[name]; explicit {
		return resolveEngine(configured, name)
	}
	if c.discovery != nil {
		return c.discovery.resolveExternal(name)
	}
	return resolveEngine(nil, name)
}
