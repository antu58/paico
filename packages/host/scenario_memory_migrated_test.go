package host

import (
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

// TestScenarioUncommittedMemoryDraftIsolation preserves the unique S24 host
// memory boundary migrated from legacy tests/scenarios/: an abandoned
// uncommitted remember_fact draft must never leak into subsequent turns,
// read-only turns must leave persisted memory files byte-identical, and
// preferences stay isolated across Pais.
func TestScenarioUncommittedMemoryDraftIsolation(t *testing.T) {
	p := memoryFixture(t, 0)
	common, once := "晨舟"+nonce()[:6], "星帆"+nonce()[:6]
	remember := func(a *memoryTurn, name string) {
		t.Helper()
		result := a.tool(protocol.ToolCallPayload{
			Tool: "remember_fact",
			Args: marshal(map[string]string{"fact": "每份简报首行写" + name}),
		})
		if !result.OK {
			t.Fatal(result.Code)
		}
	}

	a := testMemoryTurn(t, p)
	remember(a, common)
	if change, err := p.commit(t.Context(), a.operation, a.changes, nil); err != nil || change == nil {
		t.Fatal("preference was not committed", err)
	}

	snapshot := func() string {
		t.Helper()
		var raw strings.Builder
		for _, name := range []string{hot, cold, tomb, stateFile} {
			data, err := p.load(name)
			if err != nil {
				t.Fatal(err)
			}
			raw.WriteString(data)
			raw.WriteByte(0)
		}
		return raw.String()
	}
	before := snapshot()

	// Abandoned turn with an uncommitted edit must remain isolated.
	remember(testMemoryTurn(t, p), once)

	for _, turn := range []string{"temporary edit", "new project"} {
		a, page, err := p.beginMemory(nonce(), nonce(), nil)
		if err != nil || strings.Count(page, common) != 1 || strings.Contains(page, once) {
			t.Fatal(turn, "wrong preference", err)
		}
		if change, err := p.commit(t.Context(), a.operation, a.changes, nil); err != nil || change != nil || snapshot() != before {
			t.Fatal(turn, "read-only turn changed committed memory", err)
		}
	}

	other := memoryFixture(t, 0)
	if _, page, err := other.beginMemory(nonce(), nonce(), nil); err != nil || strings.Contains(page, common) || strings.Contains(page, once) {
		t.Fatal("preference crossed Pai boundary", err)
	}
}
