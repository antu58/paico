package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelCatalogFlights(t *testing.T) {
	answers := make(chan int, 8)
	var probes atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		var in map[string]string
		must(json.NewDecoder(r.Body).Decode(&in))
		select {
		case code := <-answers:
			jsonOut(w, code, map[string]any{"models": []modelOption{{ID: "public", Thinking: []string{"high", "private"}}, {ID: "provider/" + in["lease"]}, {ID: "../bad"}}})
		case <-time.After(3 * time.Second):
			t.Error("unexpected blocked request")
		}
	}))
	defer rt.Close()
	a := &app{runtimeURL: rt.URL, runtimeSecret: strings.Repeat("r", 32)}
	var r accountRecord
	r.Owner, r.ID, r.Provider, r.Binding, r.Version = id(), "oauth_anthropic", "anthropic", id(), 1
	key := cloudRevision(r.Owner, r.ID, r.Binding, r.Version)
	finish := func(f *modelFlight, code int) {
		t.Helper()
		answers <- code
		<-f.done
		a.modelLeases.Range(func(_, _ any) bool { t.Fatal("catalog kept a lease"); return false })
	}
	_, first := a.modelCatalog(r, false)
	for range 10 {
		if _, f := a.modelCatalog(r, true); f != first {
			t.Fatal("parallel cold probes")
		}
	}
	finish(first, 200)
	age := func(duration time.Duration) {
		c := &a.modelCatalogs
		c.mu.Lock()
		defer c.mu.Unlock()
		entry := c.entries[key]
		entry.at = time.Now().Add(-duration)
		c.entries[key] = entry
	}
	age(9 * time.Minute)
	for range 2 {
		models, f := a.modelCatalog(r, false)
		if f != nil || string(mustJSON(models)) != `[{"id":"public","thinking":["high"],"chat_thinking":{"state":"unknown"},"exec_thinking":{"state":"unknown"}}]` {
			t.Fatal("SWR blocked or cached private fields")
		}
	}
	_, background := a.modelCatalog(r, true)
	finish(background, 503)
	if len(a.modelCatalogs.entries[key].models) != 1 {
		t.Fatal("failed background probe replaced a valid catalog")
	}
	age(30 * time.Minute)
	if models, f := a.modelCatalog(r, false); models != nil || f == nil {
		t.Fatal("served expired models")
	} else {
		finish(f, 200)
	}
	if probes.Load() != 3 {
		t.Fatal("unexpected probe count", probes.Load())
	}
	r.ID, r.Provider = "key_"+id(), "openai"
	answers <- 200
	a.models(t.Context(), r, false)
	r.Owner, r.ID = id(), "key_"+id()
	a.models(t.Context(), r, false)
	if probes.Load() != 4 {
		t.Fatal("preset catalog not shared by provider")
	}
}
