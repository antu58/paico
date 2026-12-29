package protocol

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func hostSample(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("testdata/host-v1/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, v); err != nil {
		t.Fatal(name, err)
	}
}

func roundTripHost(t *testing.T, raw []byte, v any) {
	t.Helper()
	var before, after any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		t.Fatalf("%T: %v", v, err)
	}
	data, err := json.Marshal(v)
	if err != nil || json.Unmarshal(data, &after) != nil || json.Unmarshal(raw, &before) != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("%T: %s -> %s", v, raw, data)
	}
}

func TestHostV1Frames(t *testing.T) {
	payloads := map[string]any{
		HostSync: HostSyncPayload{}, HostState: HostStatePayload{}, PaiPrepare: PaiPreparePayload{}, PaiPrepared: PaiPreparedPayload{},
		TurnOffer: TurnOfferPayload{}, TurnReady: TurnReadyPayload{}, TurnStart: TurnStartPayload{}, TurnContext: TurnContextPayload{}, TurnCancel: TurnCancelPayload{}, TurnStream: TurnStreamPayload{}, TurnFinish: TurnFinishPayload{}, TurnCommitted: TurnCommittedPayload{},
		HostToolCall: ToolCallPayload{}, HostToolResult: ToolResultPayload{}, MemoryChanged: MemoryChangedPayload{}, UpkeepContext: UpkeepContextPayload{}, UpkeepResult: UpkeepResultPayload{},
	}
	var frames []json.RawMessage
	hostSample(t, "frames", &frames)
	seen := map[string]bool{}
	for _, raw := range frames {
		var m Message
		roundTripHost(t, raw, &m)
		if len(raw) > MaxHostFrameBytes {
			t.Fatal("oversize", m.Type)
		}
		switch m.Type {
		case "register", "registered":
			if m.HostProtocol != HostProtocol || m.Type == "register" && !(*m.AgentProbes)[0].SupportsChat {
				t.Fatal("missing negotiation")
			}
		case "heartbeat":
			if m.Engines == nil {
				seen["unchanged"] = true
			} else if len(m.Engines) == 0 {
				seen["cleared"] = true
			}
		default:
			p, ok := payloads[m.Type]
			if !ok || len(m.RequestID) != 32 || len(m.ConnectionID) != 32 || m.UserID != "" {
				t.Fatalf("bad frame %s", m.Type)
			}
			if strings.HasPrefix(m.Type, "host.") != (m.BotID == "" && m.HostEpoch == 0) || m.BotID != "" && (len(m.BotID) != 32 || m.HostEpoch < 1) {
				t.Fatal("bad scope", m.Type)
			}
			if (strings.HasPrefix(m.Type, "turn.") || strings.HasPrefix(m.Type, "tool.")) && (len(m.TurnID) != 32 || len(m.SessionID) != 32) {
				t.Fatal("missing turn", m.Type)
			}
			roundTripHost(t, m.Payload, reflect.New(reflect.TypeOf(p)).Interface())
		}
		seen[m.Type] = true
	}
	for name := range payloads {
		if !seen[name] {
			t.Fatal("missing", name)
		}
	}
	for _, name := range []string{"register", "registered", "unchanged", "cleared"} {
		if !seen[name] {
			t.Fatal("missing", name)
		}
	}
}

func TestHostV1Errors(t *testing.T) {
	codes := map[int][]string{
		400: {CodeInvalidInput, CodeInvalidClientMessageID}, 404: {CodeHostNotFound}, 504: {CodeHostTimeout},
		409: {CodePaiHostOffline, CodeHostInitializing, CodeHostStorageUnavailable, CodeHostAgentUnavailable, CodeHostModelUnavailable, CodeHostMoving, CodeHostChanged, CodeHostInUse, CodeHostUnsupported, CodeHostManaged, CodeHostMoveRequired, CodeFirstPaiExists, CodeFirstPaiRequired, CodeActiveTurnsExist, CodeActiveWorkersExist, CodeVersionConflict, CodeIntentConflict, CodeIntentCanceled, CodeSessionIDConflict},
	}
	var cases []struct {
		Status int
		Body   map[string]any
	}
	hostSample(t, "errors", &cases)
	expected := map[string]int{}
	for status, group := range codes {
		for _, code := range group {
			expected[code] = status
		}
	}
	for _, c := range cases {
		code := c.Body["code"].(string)
		if expected[code] != c.Status || c.Body["error"] == nil {
			t.Fatal(code)
		}
		switch code {
		case CodePaiHostOffline, CodeHostInitializing, CodeHostStorageUnavailable, CodeHostAgentUnavailable, CodeHostModelUnavailable, CodeHostMoving, CodeHostTimeout:
			if c.Body["accepted"] != false || c.Body["message_id"] != nil || c.Body["queued"] != nil {
				t.Fatal(code)
			}
		}
		delete(expected, code)
	}
	if len(expected) != 0 {
		t.Fatal(expected)
	}
}

func TestHostV1HTTP(t *testing.T) {
	var cases map[string]struct {
		Method, Path  string
		Status        int
		Headers       map[string]string
		Request, Body json.RawMessage
	}
	hostSample(t, "http", &cases)
	for _, name := range strings.Fields("zero attached first offline managed complete zero_agents disabled unknown_extension removed unchanged resync create_first replay_first create_pai bots bot sessions nodes hosts node agents enable disable remove_agent set_default probe cli install choose_chat follow update chat queue exact miss history retry streams stop remove_queued interrupt execution worker_decision workspace_action approval task identity") {
		c := cases[name]
		if !strings.HasPrefix(c.Path, "/api/") || c.Status < 200 || c.Status >= 300 || (c.Status == 204) != (c.Body == nil) || (c.Method == "GET" && c.Request != nil) {
			t.Fatal(name)
		}
		if strings.Contains(c.Path, "/memory") || bytes.Contains(c.Body, []byte(`"memory"`)) || bytes.Contains(c.Body, []byte(`"memory_change"`)) || bytes.Contains(c.Body, []byte(`"last_memory_upkeep_at"`)) {
			t.Fatal(name)
		}
		if name == "choose_chat" || name == "follow" {
			if c.Headers["X-Pai-Host-Epoch"] != "1" || c.Headers["X-Pai-Host-Revision"] == "" {
				t.Fatal(name)
			}
		}
		if strings.Contains(c.Path, "/workspace?") || name == "removed" {
			var view struct {
				Version     int `json:"host_schema_version"`
				Cursor      string
				Onboarding  map[string]any
				Nodes, Bots []any
			}
			if json.Unmarshal(c.Body, &view) != nil || view.Version != 1 || view.Cursor == "" || view.Nodes == nil || view.Bots == nil || len(view.Onboarding) != 9 {
				t.Fatal(name)
			}
		}
	}
	if !bytes.Contains(cases["managed"].Body, []byte(`"engine":"`+ManagedEngine+`"`)) || !bytes.Equal(cases["miss"].Body, []byte(`{"items":[],"has_more":false}`)) {
		t.Fatal("invalid host/message sample")
	}
}

func TestHostV1SSE(t *testing.T) {
	var s struct {
		Path    string
		Headers map[string]string
		Events  []struct {
			ID, Event string
			Data      map[string]any
		}
	}
	hostSample(t, "sse", &s)
	if s.Path != "/notifications/stream" || s.Headers["Accept"] != "text/event-stream" || s.Headers["X-Skiff-Notification-Features"] != "chat-stream-v1" {
		t.Fatal("bad stream request")
	}
	seen := map[string]bool{}
	for i, e := range s.Events {
		seen[e.Event] = true
		if i == 0 {
			if e.Event != "ready" || e.Data["requires_snapshot"] != true || e.Data["protocol_version"] != float64(1) {
				t.Fatal(e)
			}
			continue
		}
		if e.ID == "" || e.Data["type"] != e.Event || e.Data["event_id"] != e.ID || e.Data["resource_id"] == nil {
			t.Fatal(e)
		}
		if e.Event == "bot.memory.changed" {
			t.Fatal("obsolete standalone memory event")
		}
	}
	for _, event := range strings.Fields("node.registered node.updated node.deleted node.agent.updated bot.created bot.updated bot.deleted profile.updated chat.stream.start chat.stream.delta chat.stream.snapshot chat.stream.end message.created") {
		if !seen[event] {
			t.Fatal(event)
		}
	}
}

func TestContextParts(t *testing.T) {
	for _, text := range []string{strings.Repeat("\"\\", 80000), strings.Repeat("甲🙂<>&", 30000)} {
		body, err := json.Marshal(TurnStartPayload{History: []json.RawMessage{}, Soul: text})
		if err != nil {
			t.Fatal(err)
		}
		var joined bytes.Buffer
		for part := range ContextParts(body) {
			encoded, err := json.Marshal(part)
			if err != nil {
				t.Fatal(err)
			}
			m := Message{Type: TurnContext, ConnectionID: strings.Repeat("a", 32), RequestID: strings.Repeat("b", 32), BotID: strings.Repeat("c", 32), HostEpoch: 1, SessionID: strings.Repeat("d", 32), TurnID: strings.Repeat("e", 32), Payload: encoded}
			wire, err := json.Marshal(m)
			var decoded TurnContextPayload
			if err != nil || len(wire)+1 > MaxHostFrameBytes || json.Unmarshal(encoded, &decoded) != nil || decoded.Offset != joined.Len() || decoded.Total != len(body) {
				t.Fatal("invalid wire size or offset")
			}
			joined.WriteString(decoded.Text)
		}
		if !bytes.Equal(joined.Bytes(), body) {
			t.Fatal("split code point or lost data")
		}
	}
}
