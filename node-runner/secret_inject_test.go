package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestSealedWorkerRules(t *testing.T) {
	if workerFailureClass(t.Context(), approvalFailure) != failureApproval {
		t.Fatal("engine approval classification")
	}
	for _, cloud := range []bool{false, true} {
		rules := executionRules(cloud, true)
		if !strings.Contains(rules, "cannot suspend") || strings.Contains(rules, "device_question") || !strings.Contains(rules, "Only assigned bindings") || !strings.Contains(rules, "Stop for permission gaps") || strings.Contains(rules, "Never read or expose credentials") {
			t.Fatal("contradictory rules")
		}
	}
}

func TestSecretInjectionAndBurn(t *testing.T) {
	for _, mode := range []string{"normal", "report", "crash", "cancel", "timeout", "suspend", "question", "exit", "codex-ok", "codex-approval", "codex-permission", "codex-question"} {
		t.Run(mode, func(t *testing.T) {
			const preflight = `set -eu
test -f "$M4_FILE"
test "$(cat "$M4_FILE")" = "$M4_EXPECT"
printf '%s' "$M4_FILE" > file-location
printf '%s\n' "$M4_ENV" >&2
`
			script := preflight + `printf '{"type":"worker_result","summary":"complete %s %s"}\n' "$M4_ENV" "$(cat "$M4_FILE")"
`
			switch mode {
			case "report":
				// Put the first three bytes before the transport boundary.
				script += `printf '{"type":"worker_result","summary":"%0*d%s %s"}\n' ` +
					strconv.Itoa(protocol.MaxReportChunkBytes-3) + ` 0 "$M4_ENV" "$(cat "$M4_FILE")"`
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
					"codex-ok":         `printf '{"type":"item.completed","item":{"type":"agent_message","text":"done %s %s"}}\n' "$M4_ENV" "$(cat "$M4_FILE")"`,
					"codex-approval":   `printf '%s\n' '{"type":"item.completed","item":{"type":"mcp_tool_call","status":"denied"}}'`,
					"codex-permission": `printf '%s\n' '{"type":"turn.failed","error":{"message":"Permission denied"}}'`,
					"codex-question":   `printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"type\":\"device_question\",\"kind\":\"decision\",\"title\":\"test\",\"summary\":\"confirm\",\"options\":[{\"id\":\"retry\",\"label\":\"yes\"}]}"}}'`,
				}
				script = preflight + events[mode]
			}
			marker := filepath.Join(t.TempDir(), "file-location")
			c, j, _ := localFixture(t, engine, strings.Replace(script, "> file-location", "> '"+marker+"'", 1))
			conn, frames := workerSocket(t)
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			conn.secretKey = key
			conn.liveProgress.enqueue(j.ID, j.Engine, 1)
			items := []protocol.Credential{
				{Handle: "deploy", Kind: "env", TargetName: "M4_ENV", EnvVarName: "M4_ENV", Value: []byte("test-env+/seven")},
				{Handle: "sign", Kind: "file", TargetName: "test.pem", EnvVarName: "M4_FILE", Value: []byte("test-file-nine")},
				{Handle: "expected", Kind: "env", TargetName: "M4_EXPECT", EnvVarName: "M4_EXPECT", Value: []byte("test-file-nine")},
			}
			sealed, err := protocol.SealCredentials(key.PublicKey().Bytes(), j, items)
			if err != nil {
				t.Fatal(err)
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
			go func() { defer close(done); runJobStarted(ctx, c, &cache{}, conn, j, false, sealed) }()
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)

			if mode == "cancel" || mode == "timeout" {
				var b []byte
				for len(b) == 0 && ctx.Err() == nil {
					b, _ = os.ReadFile(marker)
					time.Sleep(5 * time.Millisecond)
				}
				stat, e := os.Stat(string(b))
				if e != nil || stat.Mode().Perm() != 0600 {
					t.Fatal("private file mode")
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
			if _, e = os.Stat(filepath.Dir(string(path))); !os.IsNotExist(e) {
				t.Fatal("credential directory survived")
			}
			if mode == "report" {
				first := requireFrame(t, frames, protocol.WorkerReportChunk, j.ID)
				second := requireFrame(t, frames, protocol.WorkerReportChunk, j.ID)
				want := strings.Repeat("0", protocol.MaxReportChunkBytes-3) + "[REDACTED_SECRET:deploy] [REDACTED_SECRET:sign]"
				if first.ReportChunk+second.ReportChunk != want || second.ReportOffset != protocol.MaxReportChunkBytes {
					t.Fatal("unmasked or truncated wire report")
				}
			}
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if mode == "normal" || mode == "report" || mode == "codex-ok" {
				if result.Status != "succeeded" || !strings.Contains(result.Log, "[REDACTED_SECRET:deploy]") || !strings.Contains(result.Log, "[REDACTED_SECRET:sign]") {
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
			if mode == "exit" && (result.Failure == nil || result.Failure.ExitCode != 7 || strings.Contains(result.Log, "deploy")) {
				t.Fatal("missing exit code or leaked secret handle")
			}
			if mode == "codex-approval" && (result.Log != approvalFailure || !strings.Contains(diagnostics.String(), "class="+failureApproval+" ")) {
				t.Fatal("incorrect engine approval outcome")
			}
			if class := map[string]string{"suspend": failurePermission, "question": failureModelQuestion, "codex-permission": failurePermission, "codex-question": failureModelQuestion}[mode]; class != "" && (!strings.Contains(diagnostics.String(), "class="+class+" ") || result.Log != retryWithCredentials) {
				t.Fatal("wrong sealed failure classification", mode)
			}
			live, _ := json.Marshal(conn.liveProgress.snapshot(j.ID))
			wire, _ := json.Marshal(result)
			for _, item := range items {
				if bytes.Contains(diagnostics.Bytes(), item.Value) || bytes.Contains(live, item.Value) || bytes.Contains(wire, item.Value) || os.Getenv(item.EnvVarName) != "" {
					t.Fatal("credential escaped child")
				}
			}
		})
	}
}

func TestSecretZeroesOpenFileAndMemory(t *testing.T) {
	raw := []byte("fixture-original")
	inject := secretInjection{items: []protocol.Credential{{Value: raw, Handle: "x", Kind: "file", EnvVarName: "M4_PATH", TargetName: "test.key"}}}
	if _, err := inject.prepare(nil); err != nil {
		t.Fatal(err)
	}
	defer inject.close()
	f, err := os.Open(inject.files[0].f.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = inject.destroy(); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(f)
	if err != nil || len(body) != len(raw) || !bytes.Equal(body, make([]byte, len(body))) || !bytes.Equal(raw, body) {
		t.Fatal("destruction did not overwrite bytes")
	}
}

func TestSecretEncodedVariants(t *testing.T) {
	value := strings.Repeat("demo/+(x)! ", 12) + "end"
	m := newSecretMatcher([]protocol.Credential{{Handle: "demo", Value: []byte(value)}})
	defer m.clear()
	const tag = "[REDACTED_SECRET:demo]"
	base := base64.StdEncoding.EncodeToString([]byte(value))
	for _, form := range []string{
		strings.Repeat("demo%2F%2B(x)!%20", 12) + "end",
		strings.Repeat("demo%2f%2b%28x%29%21+", 12) + "end",
		base[:76] + "\n" + base[76:152] + "\n" + base[152:],
	} {
		if m.redact(form) != tag {
			t.Fatal("encoded value escaped masking")
		}
	}
}

func TestSecretReportAcrossWritesAndDecodedDeltas(t *testing.T) {
	v := "demo/+ with spaces\nnext-line"
	m := newSecretMatcher([]protocol.Credential{{Handle: "key", Value: []byte(v)}})
	defer m.clear()
	const tag = "[REDACTED_SECRET:key]"
	for _, form := range []string{v, strings.ReplaceAll(v, "\n", "\r\n"), strings.ReplaceAll(v, "\n", "\\n"), url.QueryEscape(v), url.PathEscape(v), base64.RawURLEncoding.EncodeToString([]byte(v)), base64.StdEncoding.EncodeToString([]byte(v))} {
		var out bytes.Buffer
		stream := secretStream{matcher: m, dst: &out}
		for _, b := range []byte("prefix " + form + " suffix") {
			if _, err := stream.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := stream.finish(); err != nil || out.String() != "prefix "+tag+" suffix" {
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
