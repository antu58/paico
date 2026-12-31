package main

import (
	"context"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerUsage(t *testing.T) {
	for _, tc := range []struct {
		engine, event string
		input, output int64
	}{
		{"qwen", `{"type":"result","usage":{"input_tokens":13,"cache_read_input_tokens":6,"output_tokens":2,"total_tokens":17}}`, 13, 4},
		{"kimi", `{"role":"meta","type":"usage","usage":{"input_other":3,"input_cache_read":5,"input_cache_creation":2,"output":4}}`, 10, 4},
		{"kimi", `{"role":"tool","usage":{"input_tokens":30,"output_tokens":7}}`, 0, 0},
		{"pi", `{"type":"worker_usage","usage":{"input_tokens":14,"output_tokens":1,"seq":2,"final":true}}`, 14, 1},
		{"codex", `{"type":"turn.completed","usage":{"input_tokens":30,"cached_input_tokens":11,"output_tokens":6,"reasoning_output_tokens":4}}`, 30, 6},
		{"claude", `{"type":"result","usage":{"input_tokens":3,"cache_read_input_tokens":10,"cache_creation_input_tokens":5,"output_tokens":4},"modelUsage":{"other":{"inputTokens":50}}}`, 18, 4},
		{"gemini", `{"type":"result","stats":{"input_tokens":25,"cached":7,"output_tokens":1,"total_tokens":32}}`, 25, 7},
		{"agy", `{"event":"result","result":{"usage":{"input_tokens":10,"cached_input_tokens":5,"output_tokens":1}}}`, 10, 1},
		{"agy", `{"event":"result","result":{"usage":{"inputTokens":3,"outputTokens":1}}}`, 3, 1},
		{"agy", `{"event":"result","result":{}}`, 0, 0},
		{"claude", `{"type":"assistant","message":{"usage":{"input_tokens":5,"output_tokens":3}}}`, 0, 0},
		{"codex", `{"type":"turn.completed","usage":{"input_tokens":0,"output_tokens":0}}`, 0, 0},
		{"gemini", `{"type":"result","stats":{"input_tokens":2}}`, 0, 0},
	} {
		s := newWorkerSummary(tc.engine, nil, "")
		s.event([]byte(tc.event))
		got := s.usage.snapshot(workerSession{}, 0)
		if tc.input == 0 && got == nil {
			continue
		}
		if got == nil || got.Input != tc.input || got.Output != tc.output {
			t.Errorf("%s: %+v", tc.event, got)
		}
	}
}

func TestAgyWorkerUsage(t *testing.T) {
	for _, tc := range []struct {
		usage                 string
		input, cached, output int64
	}{
		{`{"input_tokens":100,"output_tokens":20,"thinking_tokens":15,"cache_read_tokens":40,"total_tokens":135}`, 140, 40, 35},
		{`{"input_tokens":662,"cache_read_tokens":1400,"output_tokens":42,"thinking_tokens":30,"total_tokens":704}`, 2062, 1400, 42},
		{`{"input_tokens":10,"cache_read_tokens":null,"cached_input_tokens":5,"output_tokens":1}`, 10, 5, 1},
	} {
		s := newWorkerSummary("agy", nil, "")
		s.event([]byte(`{"event":"result","result":{"usage":` + tc.usage + `}}`))
		if got := s.usage.snapshot(workerSession{}, 0); got == nil || got.Input != tc.input || got.Cached != tc.cached || got.Output != tc.output {
			t.Errorf("Agy usage: %+v", got)
		}
	}
}

func TestWorkerUsageSteps(t *testing.T) {
	for name, rows := range map[string][]string{
		"pi-agent": {
			`{"type":"message_update","message":{"role":"assistant","usage":{"input":200,"output":10}}}`,
			`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","usage":{"input":3,"cacheRead":5,"cacheWrite":2,"output":4}}}`,
			`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"input":10,"output":3}}}`,
			`{"type":"turn_end","message":{"role":"assistant","usage":{"input":10,"output":3}}}`},
		"kimi": {
			`{"type":"usage.record","model":"kimi-test","usage":{"inputOther":3,"inputCacheRead":5,"inputCacheCreation":2,"output":4}}`,
			`{"type":"usage.record","model":"kimi-test","usage":{"inputOther":10,"output":3}}`},
		"opencode": {
			`{"type":"step_finish","part":{"reason":"tool-calls","tokens":{"input":3,"cache":{"read":5,"write":2},"output":3,"reasoning":1}}}`,
			`{"type":"step_finish","part":{"reason":"stop","tokens":{"input":10,"output":3}}}`},
	} {
		s := newWorkerSummary(name, nil, "")
		for _, row := range rows {
			s.event([]byte(row))
		}
		got := s.usage.snapshot(workerSession{}, 0)
		if got == nil || got.Input != 20 || got.Output != 7 || got.Cached != 5 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWorkerUsageResume(t *testing.T) {
	var u workerUsage
	u.read("codex", []byte(`{"input_tokens":20,"output_tokens":7}`))
	prev := workerSession{Ref: "thread", Usage: u.baseline()}
	if u.snapshot(prev, 1) != nil {
		t.Fatal("replayed total")
	}
	u.read("codex", []byte(`{"input_tokens":30,"cached_input_tokens":10,"output_tokens":10}`))
	if s := u.snapshot(prev, 1); s == nil || s.Input != 10 || s.Output != 3 || s.ResumeIndex != 1 {
		t.Fatal(s)
	}
	u.read("claude", []byte(`{"input_tokens":30,"output_tokens":10}`))
	if s := u.snapshot(prev, 2); s == nil || s.Input != 30 || s.Output != 10 || s.ResumeIndex != 2 {
		t.Fatal(s)
	}
}

func TestWorkerUsageBeforeCancellation(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		c, j, _ := localFixture(t, "codex", `printf '%s\n' '{"type":"turn.completed","usage":{"input_tokens":9,"output_tokens":2}}'
sleep 10`)
		conn, frames := workerSocket(t)
		conn.workerUsage = enabled
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		runJob(ctx, c, &cache{}, conn, j)
		cancel()
		requireFrame(t, frames, protocol.WorkerRunning, j.ID)
		if enabled {
			m := requireFrame(t, frames, "worker_usage", j.ID)
			if m.Usage == nil || m.Usage.Input != 9 || m.Usage.Output != 2 {
				t.Fatal(m)
			}
		}
		requireFrame(t, frames, protocol.WorkerResult, j.ID)
	}
}
