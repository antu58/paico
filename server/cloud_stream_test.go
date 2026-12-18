package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/antu58/paico/server/secrets"
)

func TestModelStream(t *testing.T) {
	const secret = "fixture-sensitive"
	for _, anthropic := range []bool{false, true} {
		t.Run(fmt.Sprintf("anthropic=%t", anthropic), func(t *testing.T) {
			stream := func(kind string, parts ...string) string {
				var b strings.Builder
				emit := func(raw string) { b.WriteString("data: " + raw + "\r\n\r\n") }
				if anthropic {
					emit(`{"type":"message_start","message":{"id":"fixture","usage":{}}}`)
					emit(`{"type":"content_block_start","index":0,"content_block":{"type":"` + kind + `"}}`)
				}
				for _, part := range parts {
					v := string(mustJSON(part))
					if anthropic {
						field, delta := kind, kind+"_delta"
						if kind == "tool_use" {
							field, delta = "partial_json", "input_json_delta"
						}
						emit(`{"type":"content_block_delta","index":0,"delta":{"type":"` + delta + `","` + field + `":` + v + `}}`)
					} else {
						field := `"content":` + v
						if kind == "thinking" {
							field = `"reasoning_content":` + v
						}
						if kind == "tool_use" {
							field = `"tool_calls":[{"index":0,"function":{"arguments":` + v + `}}]`
						}
						emit(`{"choices":[{"index":0,"delta":{` + field + `}}]}`)
					}
				}
				if anthropic {
					emit(`{"type":"content_block_stop","index":0}`)
					emit(`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`)
					emit(`{"type":"message_stop"}`)
				} else {
					emit(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
					emit("[DONE]")
				}
				return b.String()
			}
			check := func(name string, src io.Reader, limit int64, ok bool) {
				t.Helper()
				w := httptest.NewRecorder()
				forwardStream(w, src, []byte(secret), anthropic, limit)
				wire := w.Body.String()
				complete := strings.Contains(wire, "message_stop") || strings.Contains(wire, "[DONE]")
				failed := w.Code == 503 || strings.Contains(wire, "event: error")
				// These are the bytes available to *any* downstream consumer,
				// including live projection, tool dispatch and Pi native history.
				if complete != ok || failed == ok || strings.Contains(wire, "fixture-") || strings.Contains(wire, "sensitive") || strings.Contains(wire, `\u0073`) || ok && !strings.Contains(wire, "safe") {
					t.Errorf("%s: unsafe or incorrect stream, status %d complete %v", name, w.Code, complete)
				}
			}
			for _, kind := range []string{"text", "thinking", "tool_use"} {
				before, after := "", ""
				if kind == "tool_use" {
					before, after = `{"arg":"`, `"}`
				}
				valid := stream(kind, before+"safe", " reply"+after)
				check(kind, iotest.OneByteReader(strings.NewReader(valid)), int64(len(valid)), true)
				for split := 1; split < len(secret); split++ {
					raw := stream(kind, before+secret[:split], secret[split:]+after)
					check(kind+" split", strings.NewReader(raw), 32<<20, false)
				}
				escaped := strings.Replace(stream(kind, before+secret+after), "sensitive", `\u0073ensitive`, 1)
				check(kind+" escaped", strings.NewReader(escaped), 32<<20, false)
			}
			check("nested escapes", strings.NewReader(stream("tool_use", `{"arg":"fixture-\u00`, `73ensitive"}`)), 32<<20, false)
			check("overwritten argument", strings.NewReader(stream("tool_use", `{"arg":"fixture-\u0073ensitive","arg":"safe"}`)), 32<<20, false)
			valid := stream("text", "safe")
			for name, broken := range map[string]string{
				"error":         "event: error\ndata: {\"error\":\"" + secret + "\"}\n\n",
				"error payload": `data: {"error":{"message":"fixture-\u0073ensitive"}}` + "\n\n",
				"truncated":     valid[:len(valid)-4], "malformed": "data: {\n\n", "overlong": "data: " + strings.Repeat("x", 2<<20) + "\n\n",
				"missing finish": "data: [DONE]\n\n", "after stop": valid + "data: {}\n\n", "invalid tool": stream("tool_use", "{"),
			} {
				check(name, strings.NewReader(broken), 32<<20, false)
			}
			check("limit", strings.NewReader(valid), int64(len(valid)-1), false)
			check("scanner error", io.MultiReader(strings.NewReader(valid), iotest.ErrReader(io.ErrUnexpectedEOF)), 32<<20, false)
		})
	}
}

// SKIFF_TEST_PI_RPC=1 also replays Core's exact output through the installed
// pinned RPC child. The Go assertions run even on machines without Node.
func TestModelStreamAnthropicPi(t *testing.T) {
	const secret = "canary-592-end"
	const begin = `{"type":"message_start","message":{"id":"msg","model":"fixture","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`
	const stop = `{"type":"content_block_stop","index":0}`
	const stop1 = `{"type":"content_block_stop","index":1}`
	const text = `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`
	const reply = `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"safe"}}`
	const thought = `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"thought","signature":"canary-"}}`
	const signature = `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"592-end"}}`
	cases := map[string][]string{
		"signature": {thought, signature, stop, text, reply, stop1},
		"reuse":     {thought, stop, thought, stop},
		"normal":    {strings.Replace(thought, "canary-", "ok-", 1), signature, stop, text, reply, stop1},
	}
	for _, kind := range []string{"text", "thinking"} {
		block := func(i int) string {
			return fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"%s","%s":""}}`, i, kind, kind)
		}
		delta := func(i int, s string) string {
			return fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"%s_delta","%s":"%s"}}`, i, kind, kind, s)
		}
		cases[kind] = []string{block(0), delta(0, "canary-"), block(1), delta(1, "other"), delta(0, "592-end"), stop, stop1}
	}
	a := new(app)
	streams := map[string]string{}
	for name, events := range cases {
		var src strings.Builder
		for _, event := range append(append([]string{begin}, events...), `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`, `{"type":"message_stop"}`) {
			var e struct{ Type string }
			must(json.Unmarshal([]byte(event), &e))
			fmt.Fprintf(&src, "event: %s\ndata: %s\n\n", e.Type, event)
		}
		ticket := a.issueModelLease(&modelLease{})
		w := httptest.NewRecorder()
		a.proxyStream(w, ticket, strings.NewReader(src.String()), []byte(secret), true)
		wire := w.Body.String()
		_, alive := a.modelLeases.Load(ticket)
		if alive != (name == "normal") || strings.Contains(wire, "canary-") || strings.Contains(wire, "message_stop") != alive || strings.Contains(wire, "event: error") == alive {
			t.Fatalf("%s: bad stream or lease", name)
		}
		streams[name] = wire
	}
	t.Run("RPC", func(t *testing.T) {
		if os.Getenv("SKIFF_TEST_PI_RPC") != "1" {
			t.Skip("requires the offline Pi 1.10.0 installation")
		}
		var received sync.Map
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := r.Header.Get("X-Api-Key")
			received.Store(name, true)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, streams[name])
		}))
		defer server.Close()
		cmd := osexec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `
import assert from "node:assert/strict";
import {readdir,readFile,rm} from "node:fs/promises";
import {piHome} from "./pi-models.mjs";
import {piRPC} from "./pi-rpc.mjs";
const user="f".repeat(32);
for(const name of process.argv.slice(1)){
  const home=await piHome(user,"key_"+user),frames=[];
  try{
    const run=piRPC({home,model:"fixture",prompt:"Hi",images:[],control:new AbortController(),
      account:{provider:"paico",protocol:"anthropic-messages",apiKey:name,thinking:"off"},
      ctx:{timeout:8000,mcpToolNames:[],connectionTest:true},project:text=>frames.push(text)});
    const final=name==="normal"?await run:await assert.rejects(run);
    const files=await readdir(home+"/sessions");
    const history=await Promise.all(files.map(f=>readFile(home+"/sessions/"+f,"utf8")));
    assert.ok(history.length>0,name);
    if(final){
      assert.equal(final.text,"safe");
      assert.equal(final.thinking,"thought");
      assert.ok(frames.includes("safe"));
    }
    assert.ok(!JSON.stringify([frames,final,history]).includes("canary-592-end"),name);
  }finally{await rm(home,{recursive:true,force:true})}
}`)
		for name := range streams {
			cmd.Args = append(cmd.Args, name)
		}
		cmd.Dir = "../runtime/bot-runtime"
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir(), "SKIFF_CALLBACK_URL=" + server.URL}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Pi RPC: %v: %s", err, out)
		}
		for name := range streams {
			if _, ok := received.Load(name); !ok {
				t.Errorf("Pi missed %s", name)
			}
		}
	})
}

func TestCloudProxyTestTicket(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("f", 64))
	// The real transport rejects this literal before any network I/O. Only
	// one racing test request may reach that check, even after a failure.
	for _, provider := range []string{"openai-completions", "anthropic-messages"} {
		r := accountRecord{CloudModel: secrets.CloudModel{Owner: user, ID: "key_" + id(), Binding: id(), Provider: provider, URL: "https://127.0.0.1"}, Enabled: true, Model: "fixture"}
		tx(ctx, a.db, func(t *sql.Tx) { r.save(ctx, t, []byte("fixture-only")) })
		for _, test := range []bool{true, false} {
			l := &modelLease{User: user, Account: r.ID, Binding: r.Binding, Model: r.Model, Test: test}
			l.version.Store(r.Version)
			ticket := a.issueModelLease(l)
			path, header, value := "/chat/completions", "Authorization", "Bearer "+ticket
			if provider == "anthropic-messages" {
				path, header, value = "/v1/messages", "x-api-key", ticket
			}
			h := a.handler()
			var wg sync.WaitGroup
			var attempts atomic.Int32
			for range 8 {
				wg.Go(func() {
					req := httptest.NewRequest("POST", "/internal/v1/cloud-proxy"+path, strings.NewReader(`{"model":"fixture","stream":true}`))
					req.Header.Set(header, value)
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if w.Code == 503 {
						attempts.Add(1)
					} else if w.Code != 409 {
						t.Error(w.Code)
					}
				})
			}
			wg.Wait()
			if test && attempts.Load() != 1 || !test && attempts.Load() != 8 {
				t.Fatal(provider, test, attempts.Load())
			}
		}
	}
}
