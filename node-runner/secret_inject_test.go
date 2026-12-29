package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

func TestSealedWorkerRules(t *testing.T) {
	if environmentFailure("approval denied") != "approval_required" {
		t.Fatal("engine approval classification")
	}
	rules := executionRules(true)
	if !strings.Contains(rules, "$PAICO_WORKSPACES_DIR/<repo>/<name>") || !strings.Contains(rules, "cannot suspend") || strings.Contains(rules, "device_question") || !strings.Contains(rules, "device_blocked") || !strings.Contains(rules, "runtime config or internal state") || !strings.Contains(rules, "Only assigned secrets") || !strings.Contains(rules, "Never inspect, print, persist or forward credential values") {
		t.Fatal("contradictory rules")
	}
}

func TestSecretInjectionAndBurn(t *testing.T) {
	for _, mode := range []string{"normal", "report", "crash", "cancel", "timeout", "suspend", "question", "exit", "codex-ok", "codex-approval", "codex-permission", "codex-question"} {
		t.Run(mode, func(t *testing.T) {
			const preflight = `set -eu
test "$M4_ENV" = 'test-env+/seven'
test "$M4_OTHER" = 'test-file-nine'
printf 'ok' > file-location
printf '%s\n' "$M4_ENV" >&2
`
			script := preflight + `printf '{"type":"worker_result","summary":"complete %s %s"}\n' "$M4_ENV" "$M4_OTHER"
`
			switch mode {
			case "report":
				// Put the first three bytes before the transport boundary.
				script += `printf '{"type":"worker_result","summary":"%0*d%s %s"}\n' ` +
					strconv.Itoa(protocol.MaxReportChunkBytes-3) + ` 0 "$M4_ENV" "$M4_OTHER"`
			case "exit":
				script += `printf '{"type":"worker_result","exit_code":7,"summary":"**结果**：执行失败，%s"}\n' "$M4_ENV"`
			case "question":
				script += `printf '%s\n' '{"type":"worker_result","summary":"{\"type\":\"device_question\",\"kind\":\"decision\",\"title\":\"test\",\"summary\":\"confirm\",\"options\":[{\"id\":\"retry\",\"label\":\"yes\"}]}"}'`
			case "suspend":
				script += `printf '%s\n' '{"type":"worker_result","failed":true,"summary":"Permission denied"}'`
			case "crash":
				script += "kill -KILL $$"
			case "cancel", "timeout":
				script += "exec sleep 10"
			}
			engine := "zcode"
			if strings.HasPrefix(mode, "codex-") {
				engine = "codex"
				// Exercise native envelopes with a real sealed job, not just
				// the standalone event parser. No vendor CLI or login is used.
				events := map[string]string{
					"codex-ok":         `printf '{"type":"item.completed","item":{"type":"agent_message","text":"done %s %s"}}\n' "$M4_ENV" "$M4_OTHER"`,
					"codex-approval":   `printf '%s\n' '{"type":"item.completed","item":{"type":"mcp_tool_call","status":"denied"}}'`,
					"codex-permission": `printf '%s\n' '{"type":"turn.failed","error":{"message":"Permission denied"}}'`,
					"codex-question":   `printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"type\":\"device_question\",\"kind\":\"decision\",\"title\":\"test\",\"summary\":\"confirm\",\"options\":[{\"id\":\"retry\",\"label\":\"yes\"}]}"}}'`,
				}
				script = preflight + events[mode]
				if mode == "codex-ok" || mode == "codex-question" {
					script += "\n" + `echo '{"type":"turn.completed"}'`
				}
			}
			marker := filepath.Join(t.TempDir(), "file-location")
			c, j, _ := localFixture(t, engine, strings.Replace(script, "> file-location", "> '"+marker+"'", 1))
			conn, frames := workerSocket(t)
			store, err := devicesecrets.New(c.StateDir, c.Server, c.UserID, c.NodeID)
			if err != nil {
				t.Fatal(err)
			}
			conn.secrets = store
			conn.liveProgress.enqueue(j.ID, j.Engine, 1)
			items := []protocol.Credential{{Name: "M4_ENV", Value: []byte("test-env+/seven")}, {Name: "M4_OTHER", Value: []byte("test-file-nine")}}
			for _, item := range items {
				r := protocol.SecretRequest{Method: "PUT", Name: item.Name}
				if r.Seal(store.PublicKey(), item.Value) != nil || store.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &r}).Error != "" {
					t.Fatal("local secret write")
				}
				j.SecretRefs = append(j.SecretRefs, item.Name)
			}
			deadline := time.Second * 5
			if mode == "timeout" {
				deadline = time.Second * 2
			}
			ctx, cancel := context.WithTimeout(t.Context(), deadline)
			defer cancel()
			var diagnostics bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&diagnostics)
			done := make(chan struct{})
			go func() { defer close(done); runJobStarted(ctx, c, &cache{}, conn, j, nil) }()
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)

			if mode == "cancel" || mode == "timeout" {
				var b []byte
				for len(b) == 0 && ctx.Err() == nil {
					b, _ = os.ReadFile(marker)
					time.Sleep(5 * time.Millisecond)
				}

				if mode == "cancel" {
					cancel()
				}
			}
			<-done
			path, e := os.ReadFile(marker)
			if e != nil || len(path) == 0 {
				t.Fatal("child did not read its credentials")
			}
			if mode == "report" {
				first := requireFrame(t, frames, protocol.WorkerReportChunk, j.ID)
				second := requireFrame(t, frames, protocol.WorkerReportChunk, j.ID)
				want := strings.Repeat("0", protocol.MaxReportChunkBytes-3) + "[REDACTED_SECRET:M4_ENV] [REDACTED_SECRET:M4_OTHER]"
				if first.ReportChunk+second.ReportChunk != want || second.ReportOffset != protocol.MaxReportChunkBytes {
					t.Fatal("unmasked or truncated wire report")
				}
			}
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if mode == "normal" || mode == "report" || mode == "codex-ok" {
				if result.Status != "succeeded" || !strings.Contains(result.Log, "[REDACTED_SECRET:M4_ENV]") || !strings.Contains(result.Log, "[REDACTED_SECRET:M4_OTHER]") {
					t.Fatal("missing masked summary")
				}
			} else if mode == "cancel" {
				if result.Status != "canceled" || result.Failure == nil || result.Failure.Code != "execution_canceled" {
					t.Fatal("canceled child not identified")
				}
			} else if result.Status != "failed" {
				t.Fatal("failed child reported success")
			}
			if mode == "timeout" && (result.Failure == nil || result.Failure.Code != "execution_timeout") {
				t.Fatal("deadline not identified")
			}
			if mode == "exit" && (result.Failure == nil || result.Failure.ExitCode != 7 || result.Failure.Diagnostics == nil || result.Failure.Diagnostics.ProcessExitCode == nil || *result.Failure.Diagnostics.ProcessExitCode != 0 || strings.Contains(result.Log, "M4_ENV")) {
				t.Fatal("missing exit code or leaked secret handle")
			}
			if mode == "codex-approval" && (result.Failure == nil || result.Log != result.Failure.Reason || result.Failure.Code != "approval_required" || !strings.Contains(diagnostics.String(), "class="+approvalFailure+" ")) {
				t.Fatal("incorrect engine approval outcome")
			}
			if (mode == "suspend" || mode == "codex-permission") && (result.Failure == nil || result.Failure.Code != "access_denied" || result.Failure.SuggestedAction == "") {
				t.Fatal("missing terminal access denial")
			}
			if class := map[string]string{"suspend": "access_denied", "question": "confirmation_unavailable", "codex-permission": "access_denied", "codex-question": "confirmation_unavailable"}[mode]; class != "" && (!strings.Contains(diagnostics.String(), "class="+class+" ") || result.Log != retryWithCredentials) {
				t.Fatal("wrong sealed failure classification", mode)
			}
			live, _ := json.Marshal(conn.liveProgress.snapshot(j.ID))
			wire, _ := json.Marshal(result)
			for _, item := range items {
				if bytes.Contains(diagnostics.Bytes(), item.Value) || bytes.Contains(live, item.Value) || bytes.Contains(wire, item.Value) || os.Getenv(item.Name) != "" {
					t.Fatal("credential escaped child")
				}
			}
		})
	}
}

func TestSecretEncodedVariants(t *testing.T) {
	value := strings.Repeat("demo/+(x)! ", 12) + "end"
	m := devicesecrets.NewMatcher([]protocol.Credential{{Name: "demo", Value: []byte(value)}})
	defer m.Clear()
	const tag = "[REDACTED_SECRET:demo]"
	base := base64.StdEncoding.EncodeToString([]byte(value))
	for _, form := range []string{
		strings.Repeat("demo%2F%2B(x)!%20", 12) + "end",
		strings.Repeat("demo%2f%2b%28x%29%21+", 12) + "end",
		base[:76] + "\n" + base[76:152] + "\n" + base[152:],
	} {
		if m.Redact(form) != tag {
			t.Fatal("encoded value escaped masking")
		}
	}
}

func TestSecretReportAcrossWritesAndDecodedDeltas(t *testing.T) {
	v := "demo/+ with spaces\nnext-line"
	m := devicesecrets.NewMatcher([]protocol.Credential{{Name: "key", Value: []byte(v)}})
	defer m.Clear()
	const tag = "[REDACTED_SECRET:key]"
	for _, form := range []string{v, strings.ReplaceAll(v, "\n", "\r\n"), strings.ReplaceAll(v, "\n", "\\n"), url.QueryEscape(v), url.PathEscape(v), base64.RawURLEncoding.EncodeToString([]byte(v)), base64.StdEncoding.EncodeToString([]byte(v))} {
		var out bytes.Buffer
		stream := m.Stream(&out)
		for _, b := range []byte("prefix " + form + " suffix") {
			if _, err := stream.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := stream.Finish(); err != nil || out.String() != "prefix "+tag+" suffix" {
			t.Fatal("split value not masked")
		}
	}
	s := newWorkerSummary("gemini", nil, "")
	defer s.closeReports()
	s.injected = m
	live := &liveProgressStore{}
	live.enqueue("run", "gemini", 1)
	s.live = &progressObserver{store: live, id: "run", injected: m, redact: s.redactCredentials}
	s.live.delta(v[:19])
	s.live.delta(v[19:])
	s.live.finishDelta()
	snapshot, _ := json.Marshal(live.snapshot("run"))
	if !bytes.Contains(snapshot, []byte(tag)) || bytes.Contains(snapshot, []byte("next-line")) {
		t.Fatal("unmasked live output")
	}
	prefix := strings.Repeat("z", reportBuffer-4)
	for _, chunk := range []string{prefix + v[:6], v[6:18], v[18:] + " end"} {
		event, _ := json.Marshal(map[string]any{"type": "message", "role": "assistant", "delta": true, "content": chunk})
		s.event(event)
	}
	if s.geminiText.file == nil {
		t.Fatal("expected a large candidate")
	}
	raw := make([]byte, len(v))
	if _, err := s.geminiText.file.ReadAt(raw, int64(len(prefix))); err != nil || string(raw) == v {
		t.Fatal("unredacted candidate spilled in clear")
	}
	s.event([]byte(`{"type":"result","status":"success"}`))
	if reportText(t, s.report) != prefix+tag+" end" || !strings.HasSuffix(s.summary, tag+" end") {
		t.Fatal("multi-frame raw report or summary")
	}
}
