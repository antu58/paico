package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Only public options survive discovery. Presets are immutable per Runtime
// build; an OAuth revision includes the owner, account, binding and version.
type modelCatalogCache struct {
	mu      sync.Mutex
	entries map[string]modelCatalog
	pending map[string]*modelFlight
}

type modelCatalog struct {
	models []modelOption
	at     time.Time // zero for presets
}

type modelFlight struct {
	done   chan struct{}
	models []modelOption
}

func (a *app) modelCatalog(r accountRecord, refresh bool) ([]modelOption, *modelFlight) {
	key := r.Provider
	oauth := loginFor(r.ID).provider != ""
	if oauth {
		key = cloudRevision(r.Owner, r.ID, r.Binding, r.Version)
	}
	c := &a.modelCatalogs
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]modelCatalog)
		c.pending = make(map[string]*modelFlight)
	}
	entry := c.entries[key]
	age := time.Since(entry.at)
	hit := !refresh && len(entry.models) > 0 && (!oauth || age < 30*time.Minute)
	if hit && (!oauth || age < 8*time.Minute) {
		return entry.models, nil
	}
	f := c.pending[key]
	if f == nil {
		f = &modelFlight{done: make(chan struct{})}
		c.pending[key] = f
		// Login prewarm, SWR and explicit reads share one bounded Runtime call.
		go func() {
			f.models = a.probeModels(r, oauth)
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.pending, key)
			if len(f.models) > 0 {
				c.put(key, f.models, oauth)
			}
			close(f.done)
		}()
	}
	if hit {
		return entry.models, nil
	}
	return nil, f
}

func (c *modelCatalogCache) put(key string, models []modelOption, oauth bool) {
	entry := modelCatalog{models: models}
	if oauth {
		entry.at = time.Now()
	}
	c.entries[key] = entry
	if len(c.entries) > 512 {
		var oldest string
		for k, v := range c.entries {
			if !v.at.IsZero() && (oldest == "" || v.at.Before(c.entries[oldest].at)) {
				oldest = k
			}
		}
		delete(c.entries, oldest)
	}
}

func (a *app) probeModels(r accountRecord, oauth bool) []modelOption {
	request := map[string]string{"provider": r.Provider}
	if oauth {
		ticket := a.issueModelLease(&modelLease{User: r.Owner, Account: r.ID, Binding: r.Binding})
		defer a.modelLeases.Delete(ticket)
		request["lease"] = ticket
	}
	var result struct {
		Models []modelOption `json:"models"`
	}
	if a.cliCall(context.Background(), r.Owner, "POST", "/models", request, &result) != 200 {
		return nil
	}
	models := slices.DeleteFunc(result.Models, func(m modelOption) bool {
		return !protocol.ValidAgentModelID(m.ID) || !a.cloudPublicText(m.ID, true) || cloudKeyMarker.MatchString(m.ID) || oauth && strings.Contains(m.ID, request["lease"])
	})
	for i := range models {
		models[i].Thinking = slices.DeleteFunc(models[i].Thinking, func(s string) bool {
			return !slices.Contains([]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, s)
		})
	}
	return models
}

func (a *app) models(ctx context.Context, r accountRecord, refresh bool) []modelOption {
	if r.discovered() {
		return a.connectionModels(ctx, r.Owner, r.ID, r.revision(), r.URL, "")
	}
	if r.protocol() != "" {
		return []modelOption{{ID: r.Model}}
	}
	for attempt := 0; ; attempt++ {
		models, flight := a.modelCatalog(r, refresh)
		if flight == nil {
			return models
		}
		select {
		case <-ctx.Done():
			fail(503, cliUnavailable)
		case <-flight.done:
		}
		if loginFor(r.ID).provider != "" {
			// A material request can itself mark the grant reauth or rotate it.
			current, found := loadAccount(ctx, a.db, r.Owner, r.ID, false)
			require(found, 404, notFoundAccount)
			require(current.Enabled && current.Binding == r.Binding, 409, invalidSelection)
			if current.Version != r.Version {
				require(attempt == 0, 503, cliUnavailable)
				r = current
				continue
			}
		}
		require(len(flight.models) > 0, 503, cliUnavailable)
		return flight.models
	}
}
