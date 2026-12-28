package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func TestChatSkillPull(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, p := f.a, f.ctx, f.p
	add := func(name, scope, body, bot string) string {
		key := a.createSkill(ctx, p, id(), input{"name": jsonString(name), "description": jsonString("匹配" + name + "\n长描述不入索引"), "content": jsonString(body), "scope": jsonString(scope)})
		a.setBotSkill(ctx, p, bot, key, true)
		return key
	}
	body := "正文标记" + strings.Repeat("样", 12000)
	key := add("资料", "bot", body, f.bots[0])
	second := add("校对", "both", "未命中正文", f.bots[0])
	add("排版", "bot", "未命中正文", f.bots[0])
	other := add("别的派派", "both", "未命中正文", f.bots[1])
	device := add("设备", "worker", "未命中正文", f.bots[0])
	dir := skillDirectory(a.root, p.UserID, "skill-files", key, "2")
	const ref = "guide.md"
	files := map[string][]byte{ref: []byte("参考标记")}
	must(os.WriteFile(filepath.Join(dir, ref), files[ref], 0600))
	exec(ctx, a.db, `INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,source_ref,content,references_manifest) SELECT user_id,skill_id,2,content_hash,source_type,source_ref,content,$2 FROM skill_versions WHERE skill_id=$1`, key, mustJSON(skillFileManifest(files)))
	exec(ctx, a.db, "UPDATE bots SET persona='人设正文',summary='人设正文' WHERE id=$1", f.bots[0])
	m, next := f.startOwnerTurn("整理资料")
	var data protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &data))
	if strings.Contains(string(data.Profile), "persona") || strings.Contains(string(data.Profile), "人设正文") {
		t.Error("duplicate persona")
	}
	for _, s := range []string{"正文", "参考标记", ref, "长描述", other, device} {
		if strings.Contains(string(data.Input), s) {
			t.Errorf("unexpected skill data: %s", s)
		}
	}
	if !slices.Contains(data.AllowedTools, "read_skill") || !strings.Contains(string(data.Input), digest(body)) || !strings.Contains(string(data.Input), "匹配资料") || strings.Count(string(data.Input), "skills.read") != 3 {
		t.Fatal("expected three mounted, versioned skill pointers")
	}
	read := func(idKey string, more map[string]any, want bool) map[string]any {
		t.Helper()
		args := map[string]any{"skill_id": idKey, "version": 1}
		if idKey == key {
			args["version"] = 2
		}
		for k, v := range more {
			args[k] = v
		}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "read_skill", OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		if out.OK != want || len(out.Result) > 40<<10 {
			t.Fatalf("read: code=%s ok=%v bytes=%d", out.Code, out.OK, len(out.Result))
		}
		var page map[string]any
		if want {
			must(json.Unmarshal(out.Result, &page))
		}
		return page
	}
	page := read(key, map[string]any{"offset": 0}, true)
	if !strings.Contains(string(mustJSON(page["references"])), ref) {
		t.Fatal("missing reference manifest")
	}
	all := page["content"].(string)
	for page["next_offset"] != nil {
		if utf8.RuneCountInString(all) != int(page["next_offset"].(float64)) || len(all) > len(body) {
			t.Fatal("bad offset")
		}
		page = read(key, map[string]any{"offset": page["next_offset"]}, true)
		all += page["content"].(string)
	}
	if all != body || read(key, map[string]any{"path": ref}, true)["content"] != "参考标记" {
		t.Fatal("incomplete skill")
	}
	read(key, map[string]any{"path": "../guide.md"}, false)
	read(key, map[string]any{"version": 1}, false)
	read(device, nil, false)
	read(other, nil, false)
	a.setBotSkill(ctx, p, f.bots[0], other, true)
	read(other, nil, false)
	a.setBotSkill(ctx, p, f.bots[0], key, false)
	read(key, nil, false)
	a.updateSkill(ctx, p, second, input{"content": jsonString("新版本")})
	read(second, nil, false)
	read(second, map[string]any{"version": 2}, false)
	answer := "done"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
}

func TestMountedSkillPages(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, p, bot := f.a, f.ctx, f.p, f.bots[0]
	add := func(n int) string {
		key := a.createSkill(ctx, p, fmt.Sprintf("%032x", n), input{"name": jsonString(fmt.Sprint("资料", n)), "scope": jsonString("bot"), "content": jsonString("仅按需读取")})
		a.setBotSkill(ctx, p, bot, key, true)
		return key
	}
	key := add(1)
	for n := 2; n <= 34; n++ {
		add(n)
	}
	files := map[string][]byte{}
	for n := 0; n < maxSkillFiles; n++ {
		files[fmt.Sprintf("%s/%s-%03d", strings.Repeat("&", 240), strings.Repeat("&", 240), n)] = nil
	}
	exec(ctx, a.db, `INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,source_ref,content,references_manifest) SELECT user_id,skill_id,2,content_hash,source_type,source_ref,content,$1 FROM skill_versions WHERE skill_id=$2`, mustJSON(skillFileManifest(files)), key)
	m, next := f.startOwnerTurn("查阅资料")
	var start protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &start))
	var page struct {
		Skills []struct {
			ID string `json:"skill_id"`
		}
		Next       int `json:"next_list_offset"`
		References []string
	}
	must(json.Unmarshal(start.Input, &page))
	if len(page.Skills) != 32 || page.Next != 32 || strings.Contains(string(start.Input), "仅按需读取") {
		t.Error("unbounded initial skill directory")
	}
	read := func(args map[string]any) {
		t.Helper()
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "read_skill", OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		if !out.OK || len(out.Result) > 128<<10 {
			t.Fatalf("directory size=%d code=%s", len(out.Result), out.Code)
		}
		page.Next = 0
		must(json.Unmarshal(out.Result, &page))
	}
	read(map[string]any{"skill_id": key, "version": 2})
	if len(page.References) != 32 || page.Next != 32 {
		t.Fatal("unbounded references")
	}
	seen := slices.Clone(page.References)
	for page.Next != 0 && len(seen) <= maxSkillFiles {
		read(map[string]any{"skill_id": key, "version": 2, "list_offset": page.Next})
		seen = append(seen, page.References...)
	}
	if len(seen) != maxSkillFiles || !slices.IsSorted(seen) || len(slices.Compact(seen)) != maxSkillFiles {
		t.Fatal("lost reference paths")
	}
	a.setBotSkill(ctx, p, bot, fmt.Sprintf("%032x", 33), false)
	add(35)
	read(map[string]any{"list_offset": 32})
	if len(page.Skills) != 1 || page.Skills[0].ID != fmt.Sprintf("%032x", 34) || page.Next != 0 {
		t.Fatal("directory grants changed mid-turn")
	}
	answer := "done"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
}

func TestDispatchReceiptState(t *testing.T) {
	f, _, mid := personalFixture(t)
	memoryDeviceDispatcher(t, f, mid)
	created := f.action(f.sender, "tasks.create", map[string]any{"title": "核对资料"}, 201)
	if created["task_code"] == nil || created["task_code"] != created["code"] || created["status"] != "doing" {
		t.Error("missing task creation state or code")
	}
	op := digest(id())
	dispatch := func() map[string]any {
		return f.action(f.sender, "cards.send", map[string]any{"to": "device:My laptop", "description": "核对资料", "task_code": created["code"]}, 202, op)
	}
	first := dispatch()
	var code, state string
	must(f.a.db.QueryRow("SELECT i.code,w.status FROM workers w JOIN items i ON i.id=w.task_id WHERE w.id=$1", first["activity"]).Scan(&code, &state))
	if code != created["code"] || first["task_code"] != code || first["status"] != state || strings.Contains(first["handoff"].(string), "does not establish") {
		t.Error("missing observed dispatch status and task code", first)
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='running' WHERE id=$1", first["activity"])
	again := dispatch()
	if again["activity"] != first["activity"] || again["task_code"] != code || again["status"] != "running" || again["replayed"] != true {
		t.Error("stale dispatch receipt", again)
	}
	f.a.finishPlainChat(f.p, f.origin, f.turn, "已派发", "", true, "")
	m, next := f.startOwnerTurn("执行到哪了")
	var data protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &data))
	var input struct {
		Active []struct {
			Status string
			Code   string `json:"task_code"`
		} `json:"active_device_executions"`
	}
	must(json.Unmarshal(data.Input, &input))
	if len(input.Active) != 1 || input.Active[0].Code != code || input.Active[0].Status != "running" {
		t.Error("incomplete execution context", input)
	}
	reply := "运行中"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
	next(protocol.TurnCommitted)
}

func TestTaskPreviewBoundaries(t *testing.T) {
	f, _, mid := personalFixture(t)
	dispatch := memoryDeviceDispatcher(t, f, mid)
	for _, n := range []int{360, 1600} {
		near := strings.Repeat("字", n-26)
		for _, example := range []struct{ body, want string }{
			{near + "。" + strings.Repeat("补充", 20), near + "。…"},
			{near + "\n" + strings.Repeat("下段", 20), near + "…"},
			{near + " End. Some words " + strings.Repeat("x", 30), near + " End.…"},
			{near + " word " + strings.Repeat("x", 30), near + " word…"},
			{near + strings.Repeat("w", 20) + " word end", near + strings.Repeat("w", 20) + " word…"},
			{near + strings.Repeat("w", 19) + " word. end", near + strings.Repeat("w", 19) + " word.…"},
			{strings.Repeat("词", n), strings.Repeat("词", n)},
			{strings.Repeat("词", n+1), strings.Repeat("词", n-1) + "…"},
		} {
			var got string
			if n == 1600 && protocol.BoundWorkerSummary(example.body) != example.want {
				t.Error("ungraceful worker summary")
			}
			if n == 360 {
				_, got = f.a.taskCardText("标题", "", example.body)
			} else {
				worker := dispatch(example.body)
				f.fact("SELECT FROM workers WHERE id=$1 AND task=$2", worker, example.body)
				exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary=$2 WHERE id=$1", worker, example.body)
				must(f.a.db.QueryRow("SELECT description FROM ("+chatCardProjection+" WHERE c.id=$1) card", worker).Scan(&got))
				var summary string
				must(f.a.db.QueryRow("SELECT summary FROM ("+taskActivities+" AND c.id=$2) activity", f.p.UserID, worker).Scan(&summary))
				if summary != example.want {
					t.Errorf("summary cut incorrectly, length=%d", utf8.RuneCountInString(summary))
				}
			}
			if got != example.want {
				t.Errorf("limit=%d got=%q want=%q", n, string([]rune(got)[max(0, utf8.RuneCountInString(got)-30):]), string([]rune(example.want)[len([]rune(example.want))-30:]))
			}
		}
	}
}
