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
	mu       sync.Mutex
	entries  map[string]modelCatalog
	pending  map[string]*modelFlight
	observed sync.Map // provider (preset) or binding; independent of token rotation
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
			if len(f.models) > 0 {
				c.put(key, f.models, oauth)
				c.mu.Unlock()
				source := r.Provider
				if oauth {
					source = r.Binding
				}
				a.observeModels(source, f.models, refresh)
				c.mu.Lock()
			}
			delete(c.pending, key)
			close(f.done)
			c.mu.Unlock()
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

// Compare successful observations only. An outage must not replace the last
// good fingerprint; reordered directory rows are not a configuration change.
func (a *app) observeModels(source string, models []modelOption, refresh bool) {
	rows := slices.Clone(models)
	slices.SortFunc(rows, func(a, b modelOption) int { return strings.Compare(a.ID, b.ID) })
	revision := digest(string(mustJSON(rows)))
	seen := &a.modelCatalogs.observed
	old, known := seen.Swap(source, revision)
	// Explicit refresh also invalidates clients that predate a cold Core.
	if !known && !refresh || old == revision {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := notifyCLI(ctx, a.db, providerPool); err != nil {
		seen.CompareAndDelete(source, revision)
	}
}

func (a *app) publicModelID(id string) bool {
	return protocol.ValidAgentModelID(id) && !strings.Contains(id, "@") && a.cloudPublicText(id, true) && !cloudKeyMarker.MatchString(id) && !privateMemoryContent.MatchString(id)
}

func (a *app) probeModels(r accountRecord, oauth bool) []modelOption {
	request := map[string]string{"provider": r.Provider}
	if oauth {
		ticket := a.issueModelLease(&modelLease{User: r.Owner, Account: r.ID, Binding: r.Binding})
		defer a.modelLeases.Delete(ticket)
		request["lease"] = ticket
	}
	var result struct {
		Models []struct {
			ID       string
			Thinking []string
			Auto     *string `json:"auto_thinking"`
		}
	}
	if a.cliCall(context.Background(), r.Owner, "POST", "/models", request, &result) != 200 {
		return nil
	}
	models := make([]modelOption, 0, len(result.Models))
	for _, row := range result.Models {
		if !a.publicModelID(row.ID) || oauth && strings.Contains(row.ID, request["lease"]) {
			continue
		}
		m := modelOption{ID: row.ID}
		m.Thinking = slices.DeleteFunc(row.Thinking, func(s string) bool {
			return !slices.Contains([]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, s)
		})
		chat := m.omitted(row.Auto)
		exec := chat
		if !oauth && len(m.Thinking) > 0 {
			exec = thinkingResolution{"auto", m.workerThinking()}
		}
		m.modelThinking = &modelThinking{chat, exec}
		models = append(models, m)
	}
	return models
}

func (a *app) models(ctx context.Context, r accountRecord, refresh bool) []modelOption {
	if r.protocol() != "" {
		models := []modelOption{{ID: r.Model}}
		if r.discovered() {
			models = a.connectionModels(ctx, r.Owner, r.ID, r.revision(), r.URL, "")
		} else {
			require(a.publicModelID(r.Model), 409, invalidSelection)
		}
		off := thinkingResolution{"auto", "off"}
		for i := range models {
			models[i].modelThinking = &modelThinking{off, off}
		}
		return models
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
