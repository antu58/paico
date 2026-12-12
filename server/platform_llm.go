package main

import (
	"context"
	"database/sql"
	"strings"

	"github.com/antu58/skiff/packages/protocol"
)

type modelCatalog struct {
	version string
	list    protocol.LLMModelList
	models  map[string]protocol.LLMModel
}

func newCatalog(c protocol.FuelCatalog) *modelCatalog {
	s := &modelCatalog{version: c.Version, list: c.LLMModelList, models: map[string]protocol.LLMModel{}}
	for _, m := range c.Data {
		s.models[m.ID] = m
	}
	return s
}
func (a *app) llmSnapshot() *modelCatalog { a.llmMu.RLock(); defer a.llmMu.RUnlock(); return a.llm }
func (a *app) llmReady() bool             { p := a.llmSnapshot(); return p != nil && len(p.models) > 0 }
func (a *app) llmManagedModel(id string) bool {
	p := a.llmSnapshot()
	if p == nil {
		return false
	}
	_, ok := p.models[id]
	return ok
}

func (a *app) refreshResourceCatalog(ctx context.Context) error {
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	var c protocol.FuelCatalog
	err := a.resource.call(ctx, "GET", "/internal/catalog", nil, &c)
	if err != nil {
		c = protocol.FuelCatalog{}
	}
	snapshot := newCatalog(c)
	a.llmMu.Lock()
	if a.llm != nil && a.llm.version == snapshot.version {
		a.llmMu.Unlock()
		return err
	}
	a.llm = snapshot
	a.llmMu.Unlock()
	ready := len(snapshot.models) > 0
	type device struct {
		user, node, generation string
		capable                bool
	}
	var devices []device
	a.nodesMu.Lock()
	for key, n := range a.nodes {
		user, node, ok := strings.Cut(key, "/")
		if ok {
			devices = append(devices, device{user, node, n.generation, n.engines["pi"]})
		}
	}
	a.nodesMu.Unlock()
	// Re-check generations in SQL so a late disconnect cannot be overwritten.
	// Per-user transactions avoid racing a heartbeat or a device configuration.
	for _, d := range devices {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.user)
			if exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online AND connection_id=$3", d.user, d.node, d.generation) {
				updateManagedAgent(ctx, t, d.user, d.node, "pi", ready && d.capable)
			}
		})
	}
	return err
}
func updateManagedAgent(ctx context.Context, q querier, user, node, engine string, available bool) {
	exec(ctx, q, `UPDATE node_agents SET ready=enabled AND $4,auth_status=CASE WHEN $4 THEN 'authenticated' ELSE 'unauthenticated' END
        WHERE user_id=$1 AND node_id=$2 AND engine=$3
        AND (ready IS DISTINCT FROM (enabled AND $4) OR auth_status IS DISTINCT FROM CASE WHEN $4 THEN 'authenticated' ELSE 'unauthenticated' END)`, user, node, engine, available)
}
