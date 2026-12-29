package host

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestContextFrames(t *testing.T) {
	for _, mode := range []string{"complete", "cancel", "duplicate", "gap", "over", "total", "selection", "generation", "epoch", "invalidate", "timeout", "revoke", "disconnect", "isolated", "shrink", "afterOutput", "earlyReceipt", "missingReceipt", "invalidReceipt"} {
		t.Run(mode, func(t *testing.T) {
			bot, gen := nonce(), nonce()
			var calls atomic.Int32
			sent := make(chan protocol.Message, 8)
			rt := Runtime{MaxContextBytes: protocol.MaxContextBytes, Ready: func(protocol.TurnEngine) bool { return true }, Run: func(ctx context.Context, d protocol.TurnStartPayload, page string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
				calls.Add(1)
				if len(d.History) != 1 || !strings.Contains(string(d.History[0]), "尾部") {
					t.Error("incomplete input")
				}
				if mode == "isolated" {
					if d.Soul != "" || d.MemoryMode != "" || page != "" || len(d.AllowedTools) != 0 {
						t.Error("isolated context inherited foreground grants")
					}
					stream("not public")
					if _, e := tool(protocol.ToolCallPayload{Tool: "read_memory_index"}); e == nil {
						t.Error("isolated tool")
					}
				}
				if mode == "shrink" || mode == "afterOutput" {
					if mode == "afterOutput" {
						stream("partial")
					}
					return "", RuntimeFailure{Code: "CLI_INPUT_TOO_LARGE", Stage: "inference", HistoryTokens: 3000}
				}
				return "done", nil
			}}
			k, e := NewKernel(t.Context(), t.TempDir(), "service", nonce(), "desk", gen, rt, func(m protocol.Message) error { sent <- m; return nil })
			if e != nil {
				t.Fatal(e)
			}
			defer k.Close()
			p, e := openPrimary(k.root, bot, 1, true)
			if e != nil {
				t.Fatal(e)
			}
			k.stores[bot] = p
			m := protocol.Message{ConnectionID: gen, BotID: bot, HostEpoch: 1, RequestID: nonce(), SessionID: nonce(), TurnID: nonce()}
			push := func(kind string, v any) {
				t.Helper()
				m.Type, m.Payload = kind, marshal(v)
				if len(marshal(m))+1 > protocol.MaxHostFrameBytes || !k.Handle(m) {
					t.Fatalf("bad frame %s", kind)
				}
			}
			engine := protocol.TurnEngine{MessageID: nonce(), Engine: "pi-agent", Provider: "a", Model: "same"}
			push(protocol.TurnOffer, protocol.TurnOfferPayload{TurnEngine: engine, Mode: "direct", Deadline: time.Now().Add(time.Second)})
			var ready protocol.TurnReadyPayload
			if json.Unmarshal((<-sent).Payload, &ready) != nil || ready.MaxContextBytes != protocol.MaxContextBytes {
				t.Fatal("capacity missing")
			}
			start := protocol.TurnStartPayload{TurnEngine: engine, ExpiresAt: time.Now().Add(time.Minute), BodyFollows: true, Origin: "owner_workbench"}
			if mode == "timeout" {
				start.ExpiresAt = time.Now().Add(120 * time.Millisecond)
			}
			if mode == "isolated" {
				start.Origin = protocol.ContextSelectOrigin
			}
			push(protocol.TurnStart, start)
			if k.ActiveTurns(false) != 1 || calls.Load() != 0 {
				t.Fatal("start ran before body")
			}
			start.BodyFollows = false
			start.History = []json.RawMessage{marshal(map[string]string{"content": strings.Repeat("哈🙂\"\\<&", 30000) + "尾部"})}
			start.Input = marshal(map[string]string{"message": "probe"})
			start.AllowedTools = []string{"read_memory_index"}
			start.MemoryMode = "read_write"
			if mode == "selection" {
				start.Provider = "b"
			}
			for part := range protocol.ContextParts(marshal(start)) {
				if part.Offset == 0 {
					push(protocol.TurnContext, part)
					if calls.Load() != 0 || k.ActiveTurns(false) != 1 {
						t.Fatal("half packet")
					}
					switch mode {
					case "earlyReceipt":
						m.ContextReceipt = nonce()
					case "duplicate":
						push(protocol.TurnContext, part)
					case "cancel":
						push(protocol.TurnCancel, protocol.TurnCancelPayload{})
					case "epoch":
						push(protocol.HostSync, protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: bot, HostEpoch: 2}}})
					case "invalidate":
						push(protocol.HostInvalidate, struct{}{})
					case "revoke":
						push(protocol.HostSync, protocol.HostSyncPayload{Bots: []protocol.HostAssignment{}})
					case "timeout":
						select {
						case <-time.After(time.Second):
							t.Fatal("did not settle missing fragment")
						case <-sent:
						}
					case "disconnect":
						k.Close()
					case "generation":
						m.ConnectionID = nonce()
					}
					continue
				}
				switch mode {
				case "over":
					part.Total = protocol.MaxContextBytes + 1
				case "gap":
					part.Offset++
				case "total":
					part.Total++
				}
				if part.Offset+len(part.Text) == part.Total && mode != "missingReceipt" {
					m.ContextReceipt = nonce()
					if mode == "invalidReceipt" {
						m.ContextReceipt = "invalid"
					}
				}
				push(protocol.TurnContext, part)
			}
			if mode == "shrink" || mode == "afterOutput" {
				if mode == "afterOutput" {
					if stream := <-sent; stream.Type != protocol.TurnStream || stream.ContextReceipt != m.ContextReceipt {
						t.Fatal("invalid stream receipt")
					}
				}
				var result protocol.TurnFinishPayload
				if finish := <-sent; finish.ContextReceipt != m.ContextReceipt || json.Unmarshal(finish.Payload, &result) != nil || result.Code != "CLI_INPUT_TOO_LARGE" || (result.HistoryTokens == 3000) != (mode == "shrink") {
					t.Fatal("unsafe retry")
				}
				push(protocol.TurnCommitted, protocol.TurnCommittedPayload{Status: "failed"})
			} else if mode == "complete" || mode == "isolated" {
				select {
				case out := <-sent:
					if m.ContextReceipt == "" || out.ContextReceipt != m.ContextReceipt || out.Type != protocol.TurnFinish || !strings.Contains(string(out.Payload), "succeeded") {
						t.Fatal(string(out.Payload))
					}
				case <-time.After(3 * time.Second):
					t.Fatal("not run")
				}
				push(protocol.TurnContext, protocol.TurnContextPayload{Text: "x", Total: 1})
				push(protocol.TurnCommitted, protocol.TurnCommittedPayload{Status: "succeeded"})
				if calls.Load() != 1 {
					t.Fatal("replayed")
				}
			} else if calls.Load() != 0 {
				t.Fatal("partial input executed")
			}
			if mode == "generation" {
				m.ConnectionID = gen
				push(protocol.TurnCancel, protocol.TurnCancelPayload{})
			}
			if k.ActiveTurns(false) != 0 {
				t.Fatal("retained fragment")
			}
		})
	}
}

func TestContextCapacity(t *testing.T) {
	k := Kernel{turns: map[string]*localTurn{}}
	for i := range 4 {
		v := &localTurn{body: &contextBody{total: protocol.MaxContextBytes}}
		k.turns[string(rune('a'+i))] = v
		if !k.hasContextRoom(v, 1) {
			t.Fatal("charged unreceived data")
		}
	}
	if k.hasContextRoom(&localTurn{}, 1) {
		t.Fatal("accepted a fifth assembly")
	}
	k.turns["a"].contextSize = protocol.MaxContextBytes
	k.turns["a"].body = nil // Retain the charge for a running inference.
	k.turns["b"].contextSize = protocol.MaxContextBytes - 1
	if !k.hasContextRoom(k.turns["c"], 1) || k.hasContextRoom(k.turns["c"], 2) {
		t.Fatal("aggregate byte cap")
	}
	delete(k.turns, "a")
	if !k.hasContextRoom(k.turns["c"], 2) {
		t.Fatal("charge not released")
	}
}
