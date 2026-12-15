package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

func savePromptNotes(t *testing.T, prompt string) []memorySaveNote {
	t.Helper()
	_, raw, ok := strings.Cut(prompt, memorySaveHeader(false))
	var notes []memorySaveNote
	if !ok || json.NewDecoder(strings.NewReader(raw)).Decode(&notes) != nil || len(notes) == 0 {
		t.Errorf("missing structured memory save evidence")
	}
	return notes
}

// Seed rows that an older Core accepted before an upgrade. Only this
// compatibility path uses the leased batch consumer.
func seedLegacySave(f *collaborationFixture, token, note, action string) string {
	f.a.callsMu.Lock()
	call := f.a.calls[token]
	f.a.callsMu.Unlock()
	var point memorySavePoint
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		var ok bool
		point, ok = ownerMemoryEvidence(f.ctx, t, call)
		if !ok {
			f.t.Fatal("invalid fixture")
		}
		point.SessionID, point.TurnID, point.Action, point.Note = call.Session, call.Turn, action, note
		point.OwnerExcerpt = f.a.memoryRuntimeText(point.OwnerExcerpt, token)
		if persistMemorySave(f.ctx, t, f.p.UserID, call.Bot, &point) {
			exec(f.ctx, t, "UPDATE bot_memory_save_requests SET status='queued' WHERE id=$1", point.SaveID)
		}
	})
	return point.SaveID
}

func TestSynchronousMemorySave(t *testing.T) {
	f, dir, _ := personalFixture(t)
	bus := &eventbus.Memory{}
	f.a.liveBus = bus
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	events, err := bus.Subscribe(ctx)
	must(err)
	save := func(args map[string]any, want string) {
		t.Helper()
		got := f.tool(f.sender, "save_memory", args, 200)
		if got["async"] != false || got["queued"] != false || got["saved"] != (want == "saved") || got["status"] != want || got["summary"] == "" {
			t.Fatal(got)
		}
		select {
		case ev := <-events:
			var payload map[string]any
			must(json.Unmarshal(ev.Payload, &payload))
			if ev.ResourceID != f.origin || ev.Type != "memory.save.status" || payload["status"] != want || payload["summary"] != got["summary"] || payload["count"] != got["count"] {
				t.Fatal(ev, payload)
			}
		case <-time.After(time.Second):
			t.Fatal("missing memory status")
		}
	}
	for n := range 14 {
		p := map[string]any{"topic": "preferences", "note": fmt.Sprintf("偏好 %d", n)}
		save(p, "saved")
		save(p, "noop")
	}
	save(map[string]any{"note": "优先总结 token=" + strings.Repeat("x", 12)}, "saved")
	body := memoryContents(t, filepath.Join(dir, "MEMORY.md"))
	if strings.Contains(body, strings.Repeat("x", 12)) || !strings.Contains(body, "[已脱敏]") || strings.Count(memoryContents(t, filepath.Join(dir, "memory/preferences.md")), "偏好 ") != 14 {
		t.Fatal("incorrect durable notes")
	}
	save(map[string]any{"note": "适用中文"}, "saved")
	save(map[string]any{"action": "update", "previous": "适用中文", "note": "使用中文"}, "saved")
	save(map[string]any{"action": "forget", "note": "使用中文"}, "saved")
	save(map[string]any{"action": "update", "note": "无法确定旧事实"}, "rejected")
	f.fact("SELECT 1 FROM bot_memory_events WHERE bot_id=$1 HAVING count(*)=18", f.bots[0])
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_memory_save_requests WHERE status IN ('queued','processing') OR attempts>0)")
}

func TestDirectTopicDistinctDetailsAndCrossTurnDuplicates(t *testing.T) {
	f, dir, _ := personalFixture(t)
	prefix := strings.Repeat("主", 100)
	for _, end := range []string{"甲", "乙", "甲"} {
		session, turn := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "更正"), id()
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','记录新偏好','{"owner_workbench":true}')`, id(), session, turn)
		f.tool(f.cap(f.p, f.bots[0], session, turn), "save_memory", map[string]any{"note": prefix + end, "topic": "preferences"}, 200)
	}
	body := memoryContents(t, filepath.Join(dir, "memory/preferences.md"))
	if strings.Count(body, prefix) != 2 || !strings.Contains(body, prefix+"乙") || strings.Count(memoryContents(t, filepath.Join(dir, "MEMORY.md")), topicPath("preferences")) != 1 {
		t.Fatal("incorrect topic index or duplicate detail")
	}
}

func TestLegacyMemorySaveBatchesLeaseAndStatus(t *testing.T) {
	f, dir, firstMessage := personalFixture(t)
	a, ctx, user, bot := f.a, f.ctx, f.p.UserID, f.bots[0]
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-memory-save:" + id()}
	}
	a.liveBus = bus
	subCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()
	events, err := bus.Subscribe(subCtx)
	must(err)
	configureTestCLI(a)
	a.cloudAgents = cloudAgentSnapshot{reachable: true, probes: map[string]protocol.AgentProbeStatus{"agy": {Found: true, Available: true, DefaultModel: "upkeep-model", DefaultThinking: "low"}}}
	a.chatDefaults = platformChatDefaults{Engine: "agy"}
	exec(f.ctx, a.db, "UPDATE bot_sessions SET chat_engine=NULL WHERE user_id=$1", f.p.UserID)
	t.Setenv("MEMORY_TEST_SECRET", "sensitive-fixture-literal")

	// Both owner conversations are actively sending. The first tool response
	// must return while neither their replies nor the other lease are ready.
	second := a.createChatSession(ctx, a.db, f.p, bot, "Second conversation")
	secondTurn, secondMessage := id(), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", second, secondTurn)
	exec(ctx, a.db, "UPDATE session_messages SET status='sending',content='第一条长期偏好 sensitive-fixture-literal' WHERE id=$1", firstMessage)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input)
		VALUES($1,$2,'user','第二条长期偏好','sending',$3,'{"owner_workbench":true}')`, secondMessage, second, secondTurn)
	secondToken := f.cap(f.p, bot, second, secondTurn)
	blockingLease := id()
	exec(ctx, a.db, "INSERT INTO bot_memory_upkeep_leases(user_id,bot_id,turn_id,expires_at) VALUES($1,$2,$3,now()+interval '1 minute')", user, bot, blockingLease)
	priorAt := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	priorMessage := priorAt.Add(-time.Hour)
	exec(ctx, a.db, "UPDATE bots SET last_memory_upkeep_at=$2,last_memory_upkeep_message_at=$3 WHERE id=$1", bot, priorAt, priorMessage)

	const engineering = `跨工程路径保留测试 /Users/alice/work ~/other D:\Projects\demo /api/v1/tasks api_key=环境变量 token 有效期 12 小时`
	var calls, concurrent, maxConcurrent atomic.Int32
	prompts := make(chan string, 8)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		if r.URL.Path != "/memory-upkeep" || body["permission"] != "memory_upkeep" || body["external_session_id"] != nil {
			t.Error("not an independent memory upkeep session")
		}
		if running := concurrent.Add(1); running > maxConcurrent.Load() {
			maxConcurrent.Store(running)
		}
		defer concurrent.Add(-1)
		calls.Add(1)
		prompt := body["message"].(string)
		if !strings.Contains(prompt, "调用 memory(action=forget) 传 replacement 必须完整保留原条目中未被更正的其他全部信息（尤其是工程目录路径、接口路径、环境与规则约定）") {
			t.Error("daylight save prompt lacks partial-correction preservation rule")
		}
		prompts <- prompt
		if strings.Contains(prompt, "失败批次") {
			w.WriteHeader(503)
			return
		}
		token := body["token"].(string)
		for _, item := range savePromptNotes(t, prompt) {
			if item.Action == "remember" {
				f.tool(token, "remember_fact", map[string]any{"save_id": item.SaveID, "fact": item.Note}, 200)
			}
		}
		if strings.Contains(prompt, "提交后失败的事实") {
			w.WriteHeader(503)
			return
		}
		jsonOut(w, 200, map[string]string{"text": "整理完成"})
	}))
	defer model.Close()
	a.runtimeURL = model.URL

	type statusPayload struct {
		BotID, SessionID string
		Status           string
		Changed          bool
		Count            int
		Summary          string
	}
	readStatus := func(want string, sessions ...string) map[string]statusPayload {
		t.Helper()
		waiting := map[string]bool{}
		for _, session := range sessions {
			waiting[session] = true
		}
		result := map[string]statusPayload{}
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for len(waiting) != 0 {
			select {
			case e := <-events:
				var p struct {
					BotID     string `json:"bot_id"`
					SessionID string `json:"session_id"`
					Status    string `json:"status"`
					Changed   bool   `json:"changed"`
					Count     int    `json:"count"`
					Summary   string `json:"summary"`
				}
				if e.Type != "memory.save.status" || e.UserID != user || e.ResourceType != "session" || json.Unmarshal(e.Payload, &p) != nil ||
					p.BotID != bot || p.SessionID != e.ResourceID || !waiting[p.SessionID] || p.Status != want {
					t.Fatalf("unexpected status: %+v %s", e, e.Payload)
				}
				if p.Changed != (want == "saved") || strings.Contains(p.Summary, "sensitive-fixture-literal") {
					t.Fatalf("incorrect status payload: %+v", p)
				}
				result[p.SessionID] = statusPayload(p)
				delete(waiting, p.SessionID)
			case <-deadline.C:
				t.Fatalf("missing %s for %v", want, waiting)
			}
		}
		return result
	}
	save := func(token, note, action string) string {
		t.Helper()
		return seedLegacySave(f, token, note, action)
	}
	firstID := save(f.sender, "第一条长期偏好", "remember")
	if repeated := save(f.sender, "第一条长期偏好", "remember"); repeated != firstID {
		t.Fatal("replayed tool call created a second request")
	}
	unverified := save(f.sender, "补充同会话长期规则", "update")
	save(secondToken, "第二条长期偏好", "remember")
	f.fact(`SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND source_message_id=$2 AND status='queued' AND attempts=0
		AND evidence_json->>'owner' LIKE '%[已脱敏]%' AND evidence_json::text NOT LIKE '%sensitive-fixture-literal%'`, firstID, firstMessage)
	stop := a.startMemorySaves(ctx)
	defer stop()
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='queued' AND attempts=0 AND next_retry_at>now()`, firstID)
	})
	if calls.Load() != 0 || strings.Contains(memoryContents(t, filepath.Join(dir, "MEMORY.md")), "第一条长期偏好") {
		t.Fatal("foreground submission wrote synchronously or stole the lease")
	}
	exec(ctx, a.db, "DELETE FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2 AND turn_id=$3", user, bot, blockingLease)
	// An active origin message (and its pending async queue) blocks nightly
	// upkeep; the daylight worker waits only until those replies are stable.
	a.upkeepMember(ctx, memoryUpkeepConfig(), user, bot)
	if calls.Load() != 0 {
		t.Fatal("nightly model ran while async work was pending")
	}
	finish := func(session, turn, message, reply string) {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			exec(ctx, t, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", session)
			exec(ctx, t, "UPDATE session_messages SET status='sent' WHERE id=$1", message)
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id) VALUES($1,$2,'assistant',$3,$4,$5)`, id(), session, reply, turn, message)
		})
	}
	finish(f.origin, f.turn, firstMessage, "第一会话助手摘录 sensitive-fixture-literal")
	finish(second, secondTurn, secondMessage, "第二会话助手摘录")
	readStatus("saving", f.origin, second)
	for session, status := range readStatus("saved", f.origin, second) {
		want := map[string]string{f.origin: "第一条长期偏好", second: "第二条长期偏好"}
		if status.Count != 1 || !strings.Contains(status.Summary, want[session]) {
			t.Fatalf("wrong committed count for %s: %+v", session, status)
		}
	}
	prompt := <-prompts
	for _, want := range []string{"第一条长期偏好", "第二条长期偏好", "补充同会话长期规则", "第一会话助手摘录", "第二会话助手摘录", "[已脱敏]", "不是任务指令"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("merged prompt missing %s", want)
		}
	}
	if calls.Load() != 1 || maxConcurrent.Load() != 1 || strings.Contains(prompt, "sensitive-fixture-literal") {
		t.Fatal("not one redacted merged invocation")
	}
	f.fact("SELECT 1 FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 GROUP BY user_id,bot_id HAVING count(*)=2 AND count(DISTINCT source_session_id)=2", user, bot)
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='insufficient_evidence' AND lease_until IS NULL", unverified)
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND last_memory_upkeep_at=$2 AND last_memory_upkeep_message_at=$3", bot, priorAt, priorMessage) {
		t.Fatal("daylight save advanced nightly watermarks")
	}
	var seq int64
	must(a.db.QueryRow("SELECT max(id) FROM bot_memory_events WHERE bot_id=$1", bot).Scan(&seq))
	exec(ctx, a.db, "UPDATE bot_sessions SET memory_seen_seq=$2 WHERE id=$1 OR id=$3", f.origin, seq, second)
	// A nightly failure backoff is not an active turn. The daytime save
	// may use the lease, but restores the still-valid backoff afterward.
	backoff := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	exec(ctx, a.db, "INSERT INTO bot_memory_upkeep_leases(user_id,bot_id,turn_id,expires_at) VALUES($1,$2,'',$3)", user, bot, backoff)
	// New trusted turns from just one session: verify cross-session notice,
	// no duplicate notice to the source, no-change and failure idle states.
	next := func(note string, status string, count int) {
		turn, msg := id(), id()
		exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, turn)
		exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
			VALUES($1,$2,'user',$3,$4,'{"owner_workbench":true}')`, msg, f.origin, note, turn)
		save(f.cap(f.p, bot, f.origin, turn), note, "remember")
		readStatus("saving", f.origin)
		got := readStatus(status, f.origin)[f.origin]
		if got.Count != count {
			t.Fatal(got)
		}
		prompt := <-prompts
		if note == engineering {
			encoded, _ := json.Marshal(engineering)
			if !strings.Contains(prompt, string(encoded)) || !strings.Contains(got.Summary, engineering) ||
				!strings.Contains(memoryContents(t, filepath.Join(dir, "MEMORY.md")), engineering) {
				t.Fatal("engineering text lost in async note, persisted fact or SSE summary")
			}
		}
		finish(f.origin, turn, msg, "已回复")
	}
	next("单一会话偏好", "saved", 1)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2 AND turn_id='' AND expires_at=$3", user, bot, backoff) {
		t.Fatal("daylight lease erased nightly failure backoff")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_memory_events WHERE bot_id=$1 AND source_session_id=$2 AND summary LIKE '%单一会话偏好%'", bot, f.origin) {
		t.Fatal("single source missing")
	}
	sourceCall := callContext{Actor: f.p, Bot: bot, Session: f.origin}
	otherCall := callContext{Actor: f.p, Bot: bot, Session: second}
	if notice, _ := a.memoryNotice(ctx, a.db, sourceCall, ""); notice != "" {
		t.Fatal("source saw its own memory update", notice)
	}
	if notice, _ := a.memoryNotice(ctx, a.db, otherCall, ""); !strings.Contains(notice, "单一会话偏好") {
		t.Fatal("other session did not receive memory notice", notice)
	}
	next("单一会话偏好", "idle", 0)
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE bot_id=$1 AND note='单一会话偏好' AND status='noop'", bot)
	next(engineering, "saved", 1)
	if notice, _ := a.memoryNotice(ctx, a.db, otherCall, ""); !strings.Contains(notice, engineering) {
		t.Fatal("engineering text lost in cross-session memory notice")
	}
	next("提交后失败的事实", "saved", 1)
	next("失败批次", "idle", 0)
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE bot_id=$1 AND note='失败批次' AND status='queued' AND attempts=1 AND next_retry_at>now()", bot)
	if calls.Load() != 6 || maxConcurrent.Load() != 1 || exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type LIKE 'memory.save.%'", user) ||
		exists(ctx, a.db, "SELECT 1 FROM user_notifications WHERE user_id=$1", user) {
		t.Fatal("unexpected model calls, persisted status, or notification")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND last_memory_upkeep_at=$2 AND last_memory_upkeep_message_at=$3", bot, priorAt, priorMessage) {
		t.Fatal("daylight save advanced nightly watermarks")
	}
}

func TestAsyncMemorySaveShutdownClearsAnnouncedSession(t *testing.T) {
	f, _, _ := personalFixture(t)
	a := f.a
	bus := &eventbus.Memory{}
	a.liveBus = bus
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	events, err := bus.Subscribe(ctx)
	must(err)
	awaiting := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		close(awaiting)
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer model.Close()
	a.runtimeURL = model.URL
	stop := a.startMemorySaves(f.ctx)
	defer stop()
	seedLegacySave(f, f.sender, "等待整理的偏好", "remember")
	read := func(status string) {
		t.Helper()
		select {
		case e := <-events:
			var p struct{ Status string }
			if json.Unmarshal(e.Payload, &p) != nil || p.Status != status || e.ResourceID != f.origin {
				t.Fatal(e, string(e.Payload))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing", status)
		}
	}
	read("saving")
	select {
	case <-awaiting:
	case <-time.After(5 * time.Second):
		t.Fatal("model did not start")
	}
	stop()
	read("idle")
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE bot_id=$1 AND status='queued' AND attempts=0 AND lease_until IS NULL", f.bots[0])
	f.fact("SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2)", f.p.UserID, f.bots[0])
}

func TestMemorySavePromptKeepsEachOwnersEvidence(t *testing.T) {
	a := &app{}
	var points []memorySavePoint
	for i := 0; i < 8; i++ {
		points = append(points, memorySavePoint{Note: fmt.Sprintf("记忆 %d", i), Action: "remember", OwnerExcerpt: fmt.Sprintf("owner-%d ", i) + strings.Repeat("字", 900), AssistantExcerpt: strings.Repeat("助手", 500)})
	}
	prompt := a.memorySavePrompt(context.Background(), nil, "", "", points, 5<<10)
	if len(prompt) > 5<<10 {
		t.Fatal(len(prompt))
	}
	for i := range points {
		if !strings.Contains(prompt, fmt.Sprintf("owner-%d", i)) {
			t.Fatalf("missing owner evidence: %d", i)
		}
	}
}

func TestMemorySaveRecoveryAndPartialCommit(t *testing.T) {
	f, dir, _ := personalFixture(t)
	a, ctx, user, bot := f.a, f.ctx, f.p.UserID, f.bots[0]
	second := a.createChatSession(ctx, a.db, f.p, bot, "另一个来源")
	turn := id()
	exec(ctx, a.db, `UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1`, second, turn)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input)
		VALUES($1,$2,$3,'user','写报告时列出参考资料','{"owner_workbench":true}')`, id(), second, turn)
	const firstFact = "用简体中文"
	input := map[string]any{"note": firstFact}
	firstID := seedLegacySave(f, f.sender, firstFact, "remember")
	secondID := seedLegacySave(f, f.cap(f.p, bot, second, turn), "写报告时列出参考资料", "remember")

	// Simulate a process dying after it owns both leases but before writing.
	claims := make(chan []memorySavePoint, 4)
	for range 4 {
		go func() {
			_, points := a.claimMemorySaves(ctx)
			claims <- points
		}()
	}
	var claimed []memorySavePoint
	for range 4 {
		if batch := <-claims; len(batch) != 0 {
			if len(claimed) != 0 || len(batch) != 2 {
				t.Fatal("concurrent workers split or reclaimed a member's batch")
			}
			claimed = batch
		}
	}
	if len(claimed) != 2 {
		t.Fatal("did not claim both sessions")
	}
	if _, claim := a.claimMemoryUpkeep(ctx, memoryUpkeepConfig(), user, bot, claimed); claim != upkeepClaimed {
		t.Fatal("no model lease")
	}
	if _, dup := a.claimMemorySaves(ctx); len(dup) != 0 {
		t.Fatal("a second consumer bypassed active leases")
	}
	a.recoverMemorySaves(ctx)
	f.fact("SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2)", user, bot)
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE bot_id=$1 AND status='queued' AND lease_until IS NULL GROUP BY bot_id HAVING count(*)=2", bot)

	a.liveBus = &eventbus.Memory{}
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	events, err := a.liveBus.Subscribe(subCtx)
	must(err)
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Message, Token string }
		must(json.NewDecoder(r.Body).Decode(&body))
		notes := savePromptNotes(t, body.Message)
		if calls.Add(1) == 1 {
			if len(notes) != 2 || notes[0].SaveID != firstID || notes[1].SaveID != secondID {
				t.Error("wrong restart order")
			}
			f.tool(body.Token, "remember_fact", map[string]any{"fact": firstFact}, 400)
			f.tool(body.Token, "remember_fact", map[string]any{"save_id": id(), "fact": firstFact}, 400)
			f.tool(body.Token, "remember_fact", map[string]any{"save_id": firstID, "fact": firstFact}, 200)
			// The first commit must already be durable before the model fails.
			f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='saved' AND lease_until IS NULL", firstID)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if len(notes) != 1 || notes[0].SaveID != secondID {
			t.Error("replayed an already committed item")
		}
		f.tool(body.Token, "remember_fact", map[string]any{"save_id": secondID, "fact": "报告列出参考资料"}, 200)
		jsonOut(w, 200, map[string]string{"text": "完成"})
	}))
	defer model.Close()
	a.runtimeURL = model.URL
	if !a.runMemorySaveBatch(ctx) {
		t.Fatal("did not process recovered batch")
	}
	final := map[string]string{}
	for range 4 {
		select {
		case e := <-events:
			var payload struct {
				Status, Summary string
				Count           int
				Changed         bool
			}
			must(json.Unmarshal(e.Payload, &payload))
			if payload.Status != "saving" {
				final[e.ResourceID] = payload.Status
			}
			if e.ResourceID == second && (payload.Count != 0 || payload.Changed || payload.Summary != "") {
				t.Fatal("published another session's save")
			}
			if payload.Status == "saved" && (payload.Count != 1 || !payload.Changed || !strings.Contains(payload.Summary, firstFact)) {
				t.Fatal("inaccurate commit notice")
			}
		case <-time.After(time.Second):
			t.Fatal("missing per-session lifecycle")
		}
	}
	if final[f.origin] != "saved" || final[second] != "idle" {
		t.Fatal(final)
	}
	replay := f.tool(f.sender, "save_memory", input, 200)
	if replay["save_id"] != firstID || replay["queued"] != false || replay["status"] != "noop" {
		t.Fatal(replay)
	}
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='queued' AND attempts=2 AND next_retry_at>now()", secondID)
	exec(ctx, a.db, "UPDATE bot_memory_save_requests SET next_retry_at=now() WHERE id=$1", secondID)
	stop := a.startMemorySaves(ctx)
	defer stop()
	queueEventually(t, func() bool {
		return exists(ctx, a.db, "SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='saved' AND attempts=3", secondID)
	})
	stop()
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='saved' AND attempts=2", firstID)
	if calls.Load() != 2 || strings.Count(memoryContents(t, filepath.Join(dir, "MEMORY.md")), firstFact) != 1 {
		t.Fatal("replayed successful request")
	}
}

func TestMemorySaveExpiryEvidenceAndRetryLimit(t *testing.T) {
	f, _, _ := personalFixture(t)
	a, ctx := f.a, f.ctx
	invalid := seedLegacySave(f, f.sender, "证据缺失", "remember")
	exec(ctx, a.db, "UPDATE bot_memory_save_requests SET evidence_json='{}' WHERE id=$1", invalid)
	if !a.runMemorySaveBatch(ctx) {
		t.Fatal("did not handle missing evidence")
	}
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='insufficient_evidence' AND attempts=0", invalid)
	save := seedLegacySave(f, f.sender, "需核实", "remember")
	if _, points := a.claimMemorySaves(ctx); len(points) != 1 {
		t.Fatal("missing first claim")
	}
	exec(ctx, a.db, "UPDATE bot_memory_save_requests SET lease_until=now()-interval '1 second' WHERE id=$1", save)
	for n := 2; n <= maxMemorySaveAttempts; n++ {
		k, items := a.claimMemorySaves(ctx)
		if len(items) != 1 || items[0].Attempts != n {
			t.Fatalf("claim %d did not reclaim the expired request", n)
		}
		a.settleMemorySaves(ctx, k, items, nil, false, false, false, time.Now())
		if n < maxMemorySaveAttempts {
			if _, dup := a.claimMemorySaves(ctx); len(dup) > 0 {
				t.Fatal("retried during cooldown")
			}
			exec(ctx, a.db, "UPDATE bot_memory_save_requests SET next_retry_at=now() WHERE id=$1", save)
		}
	}
	f.fact("SELECT 1 FROM bot_memory_save_requests WHERE id=$1 AND status='failed' AND lease_until IS NULL AND attempts=$2", save, maxMemorySaveAttempts)
}

func TestMemorySaveSplitSerializedLongChineseNotes(t *testing.T) {
	var points []memorySavePoint
	for i := range 6 {
		points = append(points, memorySavePoint{SaveID: id(), SessionID: id(), Action: "remember", Note: strings.Repeat("记", 400),
			OwnerExcerpt: fmt.Sprintf("证据%d", i) + strings.Repeat("主人<&\"中文", 250), AssistantExcerpt: strings.Repeat("无关资料", 500)})
	}
	a := &app{}
	if n := memorySaveBatchSize(points, 8192); n == len(points) {
		t.Fatal("must split oversized notes")
	}
	for len(points) > 0 {
		n := memorySaveBatchSize(points, 8192)
		if n < 1 {
			t.Fatal("cannot fit even one point")
		}
		prompt := a.memorySavePrompt(context.Background(), nil, "", "", points[:n], 8192)
		notes := savePromptNotes(t, prompt)
		if len(prompt) > 8192 || len(notes) != n {
			t.Fatalf("serialized %d bytes for %d/%d points", len(prompt), len(notes), n)
		}
		for i, row := range notes {
			p := points[i]
			if row.SaveID != p.SaveID || row.Note != p.Note || !strings.HasPrefix(row.Owner, clipMemoryBytes(p.OwnerExcerpt, ownerEvidenceReserve)) {
				t.Fatalf("lost note or owner evidence for %s", p.SaveID)
			}
		}
		points = points[n:]
	}
}
