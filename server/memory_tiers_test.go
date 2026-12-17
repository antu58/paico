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
	"time"
	"unicode/utf8"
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

func TestUpkeepTierGuardsAndVerbatimDemotion(t *testing.T) {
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
	for _, args := range []map[string]any{{"fact": "细节甲", "topic": "archive-old"}, {"facts": []string{}, "topic": "notes"}, {"facts": []string{"细节甲"}, "fact": "细节乙", "topic": "notes"}} {
		f.tool(token, "demote_fact", args, 400)
	}
	f.tool(token, "demote_fact", map[string]any{"facts": []string{"细节甲", managed}, "topic": "notes"}, 403)
	f.tool(token, "demote_fact", map[string]any{"facts": []string{"细节甲", "细节"}, "topic": "notes"}, 409)
	notesDir := filepath.Join(dir, "memory")
	must(os.MkdirAll(notesDir, 0700))
	must(os.WriteFile(filepath.Join(notesDir, "full.md"), []byte(strings.Repeat("x", memoryTopicBytes)), 0600))
	f.tool(token, "demote_fact", map[string]any{"fact": "细节甲", "topic": "full"}, 400)
	if got := memoryContents(t, path); got != core {
		t.Fatal("rejected demotion changed index")
	}
	f.tool(token, "forget_fact", map[string]any{"fact": "错别字", "replacement": "更正"}, 200)
	for _, fact := range []string{"退役甲", "退役乙"} {
		f.tool(token, "forget_fact", map[string]any{"fact": fact}, 200)
	}
	archivePath := filepath.Join(notesDir, "archive-"+time.Now().In(memoryZone).Format("2006-01")+".md")
	before := memoryContents(t, archivePath)
	for _, orig := range []string{"- 2001-01-04 错别字", "- 2001-01-05 退役甲", "- 2001-01-06 退役乙"} {
		if !strings.Contains(before, orig) {
			t.Fatal(before)
		}
	}
	if got := f.tool(token, "forget_fact", map[string]any{"fact": "规则"}, 409); got["code"] != "UPKEEP_REMOVAL_LIMIT" || memoryContents(t, archivePath) != before {
		t.Fatal(got)
	}
	f.tool(token, "demote_fact", map[string]any{"facts": []string{"细节甲", "- 2001-01-01 首项  保留空格"}, "topic": "notes"}, 200)
	f.tool(token, "demote_fact", map[string]any{"fact": "细节乙", "topic": "notes", "keep_pointer": true}, 200)
	if got := memoryContents(t, filepath.Join(dir, testTopicPath(f, "notes"))); got != "- 2001-01-01 首项  保留空格\n- 2001-01-02 细节甲\n- 2001-01-03 细节乙\n" {
		t.Fatal(got)
	}
	if got := memoryContents(t, path); strings.Contains(got, "细节") || strings.Count(got, "详见 "+testTopicPath(f, "notes")) != 1 || !strings.Contains(got, managed) {
		t.Fatal(got)
	}
	before = memoryContents(t, archivePath)
	if !strings.Contains(before, "首项  保留空格") {
		t.Fatal("demotion not archived")
	}
	// A real owner mutation between callbacks takes the writer/user locks
	// and changes the source. Even an append needs a fresh baseline.
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.memory, "POST", f.bots[0], `{"content":"主人新增"}`, "", 200)
	f.tool(token, "remember_fact", map[string]any{"fact": "其他"}, 409)
	fresh := memoryContents(t, path)
	for tool, args := range map[string]map[string]any{"demote_fact": {"fact": "决策", "topic": "notes"}, "forget_fact": {"fact": "规则", "replacement": "覆盖"}} {
		if got := f.tool(token, tool, args, 409); got["code"] != "UPKEEP_MEMORY_CHANGED" {
			t.Fatal(got)
		}
	}
	if !strings.Contains(fresh, "主人新增") || memoryContents(t, path) != fresh || memoryContents(t, archivePath) != before {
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
			f.a.handler().ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	a, b := <-codes, <-codes
	if !(a == 200 && b == 409 || a == 409 && b == 200) || len(parsePersonalIndex(memoryContents(t, path)).personal) != 2 {
		t.Fatalf("concurrent tiny-baseline removal: %d,%d", a, b)
	}
}

func TestMonthlyArchiveRolloverAndPrompt(t *testing.T) {
	f, dir, _ := personalFixture(t)
	base := filepath.Join(dir, "memory")
	must(os.MkdirAll(base, 0700))
	put := func(name, body string) { must(os.WriteFile(filepath.Join(base, name+".md"), []byte(body), 0600)) }
	month := "archive-" + time.Now().In(memoryZone).Format("2006-01")
	put("archive", "历史归档可检索")
	f.tool(f.sender, "read_memory_topic", map[string]any{"topic": "archive"}, 404)
	setupNightlyScheduleFixture(t, f)
	put(month, strings.Repeat("x", memoryTopicBytes))
	body := strings.Repeat("界", memoryTopicBytes/3) + "x"
	put("large", body)
	token := personalUpkeepToken(f, "")
	f.tool(token, "read_memory_topic", map[string]any{"topic": "large"}, 200)
	f.tool(token, "forget_fact", map[string]any{"topic": "large", "archive_to": "archive"}, 200)
	one := memoryContents(t, filepath.Join(base, month+"-2.md"))
	two := memoryContents(t, filepath.Join(base, month+"-3.md"))
	if len(one) > memoryTopicBytes || len(two) > memoryTopicBytes || !utf8.ValidString(one) || !utf8.ValidString(two) || !strings.Contains(one+two, body) {
		t.Fatal("full-size topic not archived losslessly across volumes")
	}
	for _, name := range []string{"archive", month, month + "-2"} {
		f.tool(token, "forget_fact", map[string]any{"topic": name, "delete_topic": true}, 400)
		f.tool(token, "remember_fact", map[string]any{"fact": "覆盖", "topic": name, "detail": "替换", "replace_topic": true}, 400)
	}
	for i := 0; i < 60; i++ {
		put(fmt.Sprintf("note-%d", i), "主题预览")
	}
	put(month+"-10", "绝不加载的旧归档头"+strings.Repeat("界", 3000)+"NEWEST_TAIL")
	put(month+"-9", "WRONG_VOLUME")
	var index strings.Builder
	for i := 0; i < memoryHotFactLimit+5; i++ {
		fmt.Fprintf(&index, "- 2026-10-04 细节-%03d\n", i)
	}
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index.String()), 0600))
	exec(f.ctx, f.a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2", f.p.UserID, f.bots[0])
	attempt, claim := f.a.claimMemoryUpkeep(f.ctx, memoryUpkeepConfig(), f.p.UserID, f.bots[0], nil)
	if claim != upkeepClaimed {
		t.Fatal(claim)
	}
	prompt := attempt.payload["message"].(string)
	for _, want := range []string{"主题预览", "36 other topics available", "Personal entries: 155."} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("missing %q", want)
		}
	}
	for _, not := range []string{"NEWEST_TAIL", "WRONG_VOLUME", "绝不加载的旧归档头"} {
		if strings.Contains(prompt, not) {
			t.Fatal(not)
		}
	}
	if !utf8.ValidString(prompt) || len(prompt) > 20<<10 || !strings.Contains(attempt.payload["memory"].(string), "细节-154") {
		t.Fatal("unbounded or incomplete tier context")
	}
}
