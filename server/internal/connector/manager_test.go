package connector

import (
	"context"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type testHost struct {
	mu      sync.Mutex
	configs []Config
	states  chan string
	inbox   chan Inbound
}

func hostFor(c Config) *testHost {
	return &testHost{configs: []Config{c}, states: make(chan string, 64), inbox: make(chan Inbound, 32)}
}
func (h *testHost) LoadIMConfigs(context.Context) ([]Config, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Config(nil), h.configs...), nil
}
func (h *testHost) change(m *Manager, configs ...Config) {
	h.mu.Lock()
	h.configs = configs
	h.mu.Unlock()
	m.Wake()
}
func (h *testHost) ReportIMState(_ context.Context, _ Config, s string) { h.states <- s }
func (h *testHost) SubmitIM(_ context.Context, in Inbound) error        { h.inbox <- in; return nil }

func next[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for mock transport")
	}
	var zero T
	return zero
}
func expectState(t *testing.T, h *testHost, state string) {
	t.Helper()
	for {
		if got := next(t, h.states); got == state {
			return
		} else if got == "error" {
			t.Fatalf("expected %s, got error", state)
		}
	}
}
func startManager(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); next(t, done) })
}

func TestTransportPackageBoundary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range src.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "database/sql" || path == "github.com/lib/pq" || strings.HasPrefix(path, "github.com/antu58/paico/server") && !strings.HasPrefix(path, "github.com/antu58/paico/server/internal/connector/") {
				t.Errorf("transport in %s depends on host implementation %s", file, path)
			}
		}
	}
}
