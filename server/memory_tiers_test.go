package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHotMemoryTurnProjection(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	managed := projectMemoryStart + "- [P-001] 管理区\n\n" + projectMemoryEnd + "\n" + nodePreferencePrefix + devicePreferencePrefix + "桌面设备\n- 2026-12-12 暂不关联的项目位置：工作目录\n"
	payloads := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Memory string }
		must(json.NewDecoder(r.Body).Decode(&body))
		payloads <- body.Memory
		jsonOut(w, 200, map[string]string{"text": "完成"})
	}))
	defer model.Close()
	f.a.runtimeURL = model.URL
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	for _, tc := range []struct {
		total, loaded int
		suffix        string
	}{
		{memoryHotFactLimit + 3, memoryHotFactLimit + 3, ""},
		{100, memoryHotIndexBytes / (len("- 2000-01-01 row-000 \n") + len(strings.Repeat("界", 300))), strings.Repeat("界", 300)},
	} {
		var source strings.Builder
		source.WriteString("# Memory\n")
		for i := 0; i < tc.total; i++ {
			fmt.Fprintf(&source, "- 2000-01-01 row-%03d %s\n", i, tc.suffix)
		}
		source.WriteString(managed)
		must(os.WriteFile(path, []byte(source.String()), 0600))
		api.send("加载记忆", "queue", nil, 200)
		got := <-payloads
		if strings.Contains(got, "管理区") || !strings.Contains(got, "桌面设备") || !strings.Contains(got, "row-000") || !strings.Contains(got, fmt.Sprintf("row-%03d", tc.loaded-1)) || strings.Contains(got, fmt.Sprintf("row-%03d", tc.loaded)) || tc.total > tc.loaded && !strings.Contains(got, fmt.Sprintf("%d older entries omitted", tc.total-tc.loaded)) {
			t.Fatal("incorrect bounded turn projection")
		}
		if source.String() != memoryContents(t, path) {
			t.Fatal("loading a projection changed the authoritative file")
		}
	}
}

func TestUpkeepGuardsAndRetirement(t *testing.T) {
	f, dir, _ := personalFixture(t)
	setupNightlyScheduleFixture(t, f)
	path := filepath.Join(dir, "MEMORY.md")
	const managed = "- 2026-01-01 暂不关联的项目位置：目录"
	core := "# Memory\n- 2001-01-01 首项  保留空格\n- 2001-01-02 细节甲\n- 2001-01-03 细节乙\n- 2001-01-04 错别字\n- 2001-01-05 退役甲\n- 2001-01-06 退役乙\n- 2001-01-07 规则\n- 2001-01-08 决策\n" + managed + "\n"
	must(os.WriteFile(path, []byte(core), 0600))
	attempt, claim := f.a.claimMemoryUpkeep(f.ctx, memoryUpkeepConfig(), f.p.UserID, f.bots[0], nil)
	if claim != upkeepClaimed || attempt.call.UpkeepBaselineFacts != 8 {
		t.Fatal("missing baseline")
	}
	token := attempt.payload["token"].(string)
	f.a.calls[token] = attempt.call
	f.tool(token, "forget_fact", map[string]any{"fact": "错别字", "replacement": "更正"}, 200)
	for _, fact := range []string{"退役甲", "退役乙"} {
		f.tool(token, "forget_fact", map[string]any{"fact": fact}, 200)
	}
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	before := memoryContents(t, path)
	f.fact("SELECT FROM memory_revisions WHERE status='retracted' AND body LIKE '%退役%' HAVING count(*)=2")
	if got := f.tool(token, "forget_fact", map[string]any{"fact": "规则"}, 409); got["code"] != "UPKEEP_REMOVAL_LIMIT" || memoryContents(t, path) != before {
		t.Fatal(got)
	}
	api.call(f.a.memory, "POST", f.bots[0], `{"content":"主人新增"}`, "", 200)
	f.tool(token, "remember_fact", map[string]any{"fact": "其他"}, 409)
	fresh := memoryContents(t, path)
	for tool, args := range map[string]map[string]any{"forget_fact": {"fact": "规则", "replacement": "覆盖"}} {
		if got := f.tool(token, tool, args, 409); got["code"] != "UPKEEP_MEMORY_CHANGED" {
			t.Fatal(got)
		}
	}
	if !strings.Contains(fresh, "主人新增") || memoryContents(t, path) != fresh {
		t.Fatal("nightly sorter overwrote concurrent edit")
	}
}

func TestSmallTurnRetirementFenceUnderConcurrentCallbacks(t *testing.T) {
	f, dir, _ := personalFixture(t)
	path := filepath.Join(dir, "MEMORY.md")
	must(os.WriteFile(path, []byte("甲\n乙\n丙\n"), 0600))
	token := personalUpkeepToken(f, "")
	codes := make(chan int, 2)
	for _, fact := range []string{"甲", "乙"} {
		go func() {
			r := httptest.NewRequest("POST", "/internal/tools/forget_fact", strings.NewReader(string(mustJSON(map[string]string{"fact": fact}))))
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			f.a.toolTestHandler().ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) || len(parsePersonalIndex(memoryContents(t, path)).personal) != 2 {
		t.Fatalf("concurrent tiny-baseline removal: %d,%d", a, b)
	}
}
