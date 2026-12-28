package host

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func memoryFixture(t testing.TB, n int) *primary {
	t.Helper()
	p, err := openPrimary(t.TempDir(), nonce(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	m, err := p.meta()
	if err != nil {
		t.Fatal(err)
	}
	facts := make([]fact, n)
	for i := range facts {
		id := fmt.Sprintf("m_%08x", i)
		body := fmt.Sprintf("协作约定 %d / weekly plan", i)
		if i%10 == 0 {
			body += "\n归档校对 " + strings.Repeat("款", 2500)
		}
		facts[i] = fact{id, "2026-01-01", body}
		m.Entries[id] = version{Revision: 1, Locked: i == n-1, Hashes: []string{fingerprint(body)}}
	}
	page, archive := pages(facts)
	if err = p.save(map[string]string{hot: page, cold: archive}, m); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMemorySummaryBudget(t *testing.T) {
	for _, n := range []int{100, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			p := memoryFixture(t, n)
			a, page, err := p.beginMemory(nonce(), nonce(), nil)
			if err != nil {
				t.Fatal(err)
			}
			facts, err := parseFacts(page)
			locked := fmt.Sprintf("m_%08x", n-1)
			t.Logf("index covers %d of %d facts in %d bytes", len(facts), n, len(page))
			if err != nil || len(page) > hotLimit || strings.Contains(page, "归档校对") || len(facts) < min(n, 500) || !strings.Contains(page, locked) {
				t.Fatalf("index has %d of %d, %d bytes, locked visible=%v, err=%v", len(facts), n, len(page), strings.Contains(page, locked), err)
			}
			result := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: json.RawMessage(`{}`)})
			var index struct{ Content string }
			if !result.OK || json.Unmarshal(result.Result, &index) != nil || index.Content != page {
				t.Fatal("the memory tool and the turn saw different indexes")
			}
			target := "m_0000005a"
			r := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"entry_id": target})})
			if !r.OK || !strings.Contains(string(r.Result), cold) || !strings.Contains(string(r.Result), strings.Repeat("款", 2500)) {
				t.Fatal("lost cold body")
			}
			if _, err = p.commit(t.Context(), nonce(), []Change{{Entry: target, Revision: 1, Forget: true, Evidence: nonce()}}, nil); err != nil {
				t.Fatal(err)
			}
			if _, next, err := p.beginMemory(nonce(), nonce(), nil); err != nil || strings.Contains(next, target) {
				t.Fatal("stale derived summary", err)
			}
			requireForgotten(t, p, target)
		})
	}
}

func TestMemoryDraft(t *testing.T) {
	p := memoryFixture(t, 10)
	a := testMemoryTurn(t, p)
	call := func(tool string, args map[string]string) protocol.ToolResultPayload {
		return a.tool(protocol.ToolCallPayload{Tool: tool, Args: marshal(args)})
	}
	const id = "m_00000001"
	edit := map[string]string{"entry_id": id, "replacement": "周五下午"}
	if !call("forget_fact", edit).OK {
		t.Fatal("stage")
	}
	if result := call("forget_fact", map[string]string{"entry_id": id, "replacement": strings.Repeat("字", 3000)}); result.Code != "INVALID_ARGUMENT" {
		t.Fatal(result.Code)
	}
	if result := call("read_memory_index", map[string]string{"entry_id": id}); !result.OK || !strings.Contains(string(result.Result), "周五下午") {
		t.Fatal("rejected edit destroyed draft")
	}
	if _, err := p.commit(t.Context(), nonce(), []Change{{Entry: id, Revision: 1, Forget: true, Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]string{{"entry_id": id}, {"query": "周五"}, {}} {
		if result := call("read_memory_index", args); result.Code != "MEMORY_CONFLICT" || strings.Contains(string(result.Result), "周五") {
			t.Errorf("stale draft escaped: %v %s", args, result.Code)
		}
	}
	if _, err := p.commit(t.Context(), a.operation, a.changes, nil); err != errConflict {
		t.Fatal("stale write", err)
	}
}

func TestMemoryJournalHistory(t *testing.T) {
	p := memoryFixture(t, 1)
	if err := p.atomic("memory/journal/2026-01.md", "2026-01-01 | 周报 | 改用周五\n2026-01-02 | 周报 | 改用周日\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.commit(t.Context(), nonce(), []Change{{Body: "改用周五", Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	_, idx, err := p.beginMemory(nonce(), nonce(), nil)
	if err != nil {
		t.Fatal(err)
	}
	facts, err := parseFacts(idx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.commit(t.Context(), nonce(), []Change{{Entry: facts[0].id, Revision: 1, Forget: true, Evidence: nonce()}}, nil); err != nil {
		t.Fatal(err)
	}
	a := testMemoryTurn(t, p)
	for _, args := range []map[string]string{{"query": "周报"}, {"path": "memory/journal/2026-01.md"}} {
		r := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(args)})
		if !r.OK || strings.Contains(string(r.Result), "周五") || !strings.Contains(string(r.Result), "周日") || !strings.Contains(string(r.Result), `"historical":true`) {
			t.Errorf("journal replay after withdrawal: %v", args)
		}
	}
}

func BenchmarkMemory(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			p := memoryFixture(b, n)
			a, _, err := p.beginMemory(nonce(), nonce(), nil)
			if err != nil {
				b.Fatal(err)
			}
			b.Run("open", func(b *testing.B) {
				for b.Loop() {
					if _, _, err := p.beginMemory(nonce(), nonce(), nil); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("search", func(b *testing.B) {
				call := protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"query": "未命中 Missing"})}
				var elapsed []time.Duration
				for b.Loop() {
					start := time.Now()
					if _, err := a.apply(call); err != nil {
						b.Fatal(err)
					}
					elapsed = append(elapsed, time.Since(start))
				}
				slices.Sort(elapsed)
				b.ReportMetric(float64(elapsed[(95*len(elapsed)-1)/100].Microseconds()), "p95-µs")
			})
			b.Run("stage16", func(b *testing.B) {
				for b.Loop() {
					d, _, err := p.beginMemory(nonce(), nonce(), nil)
					if err != nil {
						b.Fatal(err)
					}
					for i := range protocol.MaxMemoryChanges {
						if _, err := d.apply(protocol.ToolCallPayload{Tool: "remember_fact", Args: marshal(map[string]string{"fact": fmt.Sprintf("新增 %d", i)})}); err != nil {
							b.Fatal(err)
						}
					}
				}
			})
		})
	}
}

func TestMemoryViewFences(t *testing.T) {
	t.Run("linked file", func(t *testing.T) {
		p := memoryFixture(t, 5)
		testMemoryTurn(t, p)
		if err := p.root.Link(hot, "other.md"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.beginMemory(nonce(), nonce(), nil); err == nil {
			t.Fatal("served linked primary from cache")
		}
	})
	t.Run("credential rotation", func(t *testing.T) {
		p := memoryFixture(t, 5)
		testMemoryTurn(t, p)
		p.unsafe = func(body string) bool { return strings.Contains(body, "约定") }
		if _, _, err := p.beginMemory(nonce(), nonce(), nil); err == nil {
			t.Fatal("cached credential authorization")
		}
	})
	t.Run("replaced file", func(t *testing.T) {
		p := memoryFixture(t, 5)
		page, err := p.load(hot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = p.commit(t.Context(), nonce(), []Change{{Entry: "m_00000002", Revision: 1, Forget: true, Evidence: nonce()}}, nil); err != nil {
			t.Fatal(err)
		}
		testMemoryTurn(t, p)
		if err = p.atomic(hot, page); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.beginMemory(nonce(), nonce(), nil); err == nil {
			t.Fatal("restored snapshot overrode withdrawal")
		}
	})
}

func TestMemoryQueryTerms(t *testing.T) {
	p := memoryFixture(t, 0)
	if _, err := p.commit(t.Context(), nonce(), []Change{
		{Body: "借阅简报的第一行只写「风桅」", Evidence: nonce()},
		{Body: "每周归档安排在周五", Evidence: nonce()},
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.atomic("memory/journal/2026-01.md", "2026-01-01 | Weekly notes | 周五归档\n2026-01-02 | 借阅简报 | 发送\n"); err != nil {
		t.Fatal(err)
	}
	a := testMemoryTurn(t, p)
	for q, want := range map[string]string{"第一行 借阅简报": "风桅", "weekly\t归档": "Weekly notes", "借阅简报 周五": "", "风桅 缺词": ""} {
		r := a.tool(protocol.ToolCallPayload{Tool: "read_memory_index", Args: marshal(map[string]string{"query": q})})
		var hits []struct{ Text string }
		if !r.OK || json.Unmarshal(r.Result, &hits) != nil ||
			want == "" && len(hits) != 0 || want != "" && (len(hits) != 1 || !strings.Contains(hits[0].Text, want)) {
			t.Errorf("unexpected result for %q: %s", q, r.Result)
		}
	}
}
