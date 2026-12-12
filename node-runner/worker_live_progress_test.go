package main

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/skiff/packages/protocol"
)

func TestLiveProgressEngineEvents(t *testing.T) {
	for _, tc := range []struct{ engine, events, activity, tail, kind string }{
		{"codex", `{"type":"item.started","item":{"type":"reasoning","text":"private thinking"}}
{"type":"item.completed","item":{"type":"agent_message","text":"已定位问题"}}
{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"/work/project/main.go"}]}}
{"type":"item.started","item":{"type":"mcp_tool_call","server":"local","tool":"lookup"}}
{"type":"item.updated","item":{"type":"command_execution","command":"go test ./server","aggregated_output":"fixture tests running","status":"in_progress"}}`, "go test ./server", "fixture tests running", "command"},
		{"agy", `{"event":"step_update","step_update":{"step_index":1,"step_type":"CORTEX_STEP_TYPE_NOTIFY_USER","text_delta":"正在检查\n"}}
{"event":"step_update","step_update":{"step_index":2,"step_type":"CORTEX_STEP_TYPE_MCP_TOOL","text_delta":"hidden raw tool payload"}}
{"event":"step_update","step_update":{"step_index":3,"step_type":"CORTEX_STEP_TYPE_RUN_COMMAND","command":"go build"}}`, "go build", "正在检查", "command"},
		{"claude", `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"text","text":"找到实现"},{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}`, "Bash go test ./...", "找到实现", "tool"},
		{"pi", `{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"Check files"}]}}
{"type":"tool_execution_start","toolName":"read","toolCallId":"fixture","args":{"path":"/work/project/main.go"}}`, "read /work/project/main.go", "Check files", "tool"},
		{"builtin_pi", `{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"Check files"}]}}
{"type":"tool_execution_start","toolName":"read","toolCallId":"fixture","args":{"path":"/work/project/main.go"}}`, "read /work/project/main.go", "Check files", "tool"},
		{"zcode", "building /work/project\n\nchecking tests", "checking tests", "building /work/project", "output"},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			var store liveProgressStore
			id := strings.Repeat("a", 32)
			store.enqueue(id, tc.engine, 1)
			store.phase(id, "launch", "启动")
			s := newWorkerSummary(tc.engine, nil, "")
			s.live = &progressObserver{store: &store, id: id, redact: s.redact}
			for _, b := range []byte(tc.events + "\n") {
				_, _ = s.Write([]byte{b})
			}
			p := store.snapshot(id)
			if p.Phase != "running" || !strings.Contains(p.CurrentActivity, tc.activity) || !strings.Contains(p.OutputTail, tc.tail) || p.RecentEvents[len(p.RecentEvents)-1].Type != tc.kind || p.StartedAt == nil || p.LastActivityAt == nil {
				t.Fatalf("unexpected progress: %+v", p)
			}
			if strings.Contains(p.OutputTail, "hidden raw tool payload") || strings.Contains(p.OutputTail, "private thinking") {
				t.Fatal("raw tool/reasoning payload leaked")
			}
			if s.summary != "" {
				t.Fatalf("progress contaminated final summary: %q", s.summary)
			}
		})
	}
}

func TestLiveProgressBoundedAndRedacted(t *testing.T) {
	var store liveProgressStore
	id := strings.Repeat("a", 32)
	store.enqueue(id, "zcode", 1)
	s := newWorkerSummary("zcode", []string{"API_TOKEN=literal-credential"}, "login-secret")
	s.live = &progressObserver{store: &store, id: id, redact: s.redact}
	_, _ = s.Write([]byte("Bearer fixture-bearer\nsk-abcdefghijklmnop ghp_abcdefghijklmnop\nhttps://bob:fixture-password@example.test/path\n-----BEGIN PRIVATE KEY-----\nfixture-private-body\n-----END PRIVATE KEY-----\n/work/project/main.go literal-credential login-secret\n"))
	s.live.delta("Bearer ")
	s.live.delta("split-secret\n")
	before := store.snapshot(id)
	b, _ := json.Marshal(before)
	for _, secret := range []string{"fixture-bearer", "sk-abcdefghijklmnop", "ghp_abcdefghijklmnop", "fixture-password", "fixture-private-body", "literal-credential", "login-secret", "split-secret", "BEGIN PRIVATE KEY"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("credential leaked: %s", secret)
		}
	}
	if !strings.Contains(before.OutputTail, "/work/project/main.go") {
		t.Fatal("engineering path lost")
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 80 {
			s.live.event("output", "", strings.Repeat("测试<\t", 1000))
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 80 {
				p := store.snapshot(id)
				wire, err := json.Marshal(protocol.Message{RequestID: id, WorkerID: id, Type: protocol.WorkerProgressResult, LiveProgress: &p})
				if err != nil || len(wire) > protocol.MaxWorkerLiveProgressBytes || len(p.OutputTail) > protocol.MaxWorkerProgressTailBytes || len(p.RecentEvents) > protocol.MaxWorkerProgressEvents || !utf8.ValidString(p.OutputTail) {
					t.Errorf("snapshot budget violated: %d bytes", len(wire))
					return
				}
			}
		})
	}
	wg.Wait()
	store.mu.Lock()
	then := time.Now().Add(-5 * time.Second)
	store.workers[id].LastActivityAt = &then
	store.mu.Unlock()
	if store.snapshot(id).IdleSeconds < 4 {
		t.Fatal("idle time not measured")
	}
	store.remove(id)
	s.live.event("output", "", "late output")
	if store.snapshot(id).Phase != "not_found" {
		t.Fatal("late event recreated terminal record")
	}
}

func TestLiveProgressWaitingQuestion(t *testing.T) {
	conn, frames := workerSocket(t)
	id := strings.Repeat("a", 32)
	conn.liveProgress.enqueue(id, "pi", 1)
	conn.questionWorker(id, &protocol.WorkerQuestionPayload{Title: "需要确认", Summary: "请选择目录"})
	requireFrame(t, frames, protocol.WorkerQuestion, id)
	p := conn.liveProgress.snapshot(id)
	if p.Phase != "waiting_user" || !strings.Contains(p.CurrentActivity, "请选择目录") || p.QueuePosition != 0 {
		t.Fatal(p)
	}
	conn.finishWorker(id, "canceled", "取消")
	requireFrame(t, frames, protocol.WorkerResult, id)
	if conn.liveProgress.snapshot(id).Phase != "not_found" {
		t.Fatal("terminal record retained")
	}
}
