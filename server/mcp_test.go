package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/antu58/paico/packages/protocol"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const mcpTestURL = "https://8.8.8.8"

func expectMCPError(t *testing.T, status int, fn func()) {
	t.Helper()
	defer func() {
		if e, ok := recover().(apiError); !ok || e.status != status {
			t.Fatalf("expected MCP failure %d, got %d", status, e.status)
		}
	}()
	fn()
}

func TestHostMCP(t *testing.T) {
	f := newCollaborationFixture(t)
	key := "mcp_" + id()
	exec(f.ctx, f.a.db, `INSERT INTO mcp_servers(user_id,id,name,url,enabled,tools) VALUES($1,$2,'Weather','https://8.8.8.8/old',true,'[{"name":"forecast","input_schema":{"type":"object"}}]')`, f.p.UserID, key)
	var calls, requests atomic.Int32
	fixtureMCP(t, f.a, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var req struct {
			Method string
			ID     int
			Params input
		}
		must(json.NewDecoder(r.Body).Decode(&req))
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/call":
			if req.Params.str("name") != "forecast" {
				t.Error("wrong target")
			}
			calls.Add(1)
			exec(f.ctx, f.a.db, "UPDATE mcp_servers SET enabled=false,version=version+1 WHERE id=$1", key)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"content":[{"type":"text","text":"clear"}]}}`, req.ID)
		default:
			t.Error("unexpected remote request")
		}
	})
	m, next := f.startOwnerTurn("weather")
	auditHost(t, m, next, `
      if(!results.length)return call("remote.find",{query:"weather",offset:0});
      const {action,version}=results[0].result[0];
      if(results.length===2&&results[1].result.text!=="clear") throw Error("receipt")
      if(results.length<=2) return call("remote.call",{action,version,input:{}})
    `, "", "", "permission_denied")
	if calls.Load() != 1 || requests.Load() != 3 {
		t.Fatal("unexpected remote IO", calls.Load(), requests.Load())
	}
}

func TestMCPPublicOnly(t *testing.T) {
	ctx := t.Context()
	for _, u := range []string{"stdio:command", "http://8.8.8.8", "https://localhost", "https://127.0.0.1", "https://10.0.0.1", "https://[::ffff:127.0.0.1]", "https://169.254.169.254/latest", "https://[fd00::1]", "https://user@8.8.8.8", "https://8.8.8.8:9000", "https://8.8.8.8/?key=private"} {
		expectMCPError(t, 400, func() { checkedPublicBase(ctx, u, mcpBadURL) })
	}
	// A previously stored public host cannot resolve to loopback at dial time.
	expectMCPError(t, 502, func() { (&app{}).discoverTools(ctx, "https://127.0.0.1", nil) })
	for _, name := range []string{"host", "CONTENT-Length", "Transfer-Encoding", "Connection", "proxy-authorization", "mcp-session-id", "Content-Type", "X-Forwarded-Host", "X-API\nKey"} {
		expectMCPError(t, 400, func() { parseMCPHeaders(mustJSON(mcpHeaders{name: "test"})) })
	}
	for _, raw := range []string{`null`, `{"a":""}`, `{"a":"x\r\nInjected: 1"}`, `{"X-Test":"x","x-test":"b"}`, `{"a":"x","b":"x","c":"x","d":"x","e":"x","f":"x","g":"x","h":"x","i":"x"}`} {
		expectMCPError(t, 400, func() { parseMCPHeaders([]byte(raw)) })
	}
}

// Only the test transport changes the peer. TLS still verifies the fixture.
func fixtureMCP(t *testing.T, a *app, handler http.HandlerFunc) {
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	a.mcpTransport = srv.Client().Transport.(*http.Transport).Clone()
	a.mcpTransport.TLSClientConfig.ServerName = "127.0.0.1"
	a.mcpTransport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "8.8.8.8:443" {
			t.Errorf("unexpected MCP destination")
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
}

func TestMCPProtocolFailsClosed(t *testing.T) {
	a := &app{}
	fixtureMCP(t, a, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/unexpected", 307)
		case "/huge":
			fmt.Fprint(w, strings.Repeat(" ", 256<<10))
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+strings.Repeat(" ", 256<<10))
		case "/wrong":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":2,"result":{"protocolVersion":"2025-03-26"}}`)
		case "/echo":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","serverInfo":{"\u0068idden-value":"echo"}}}`)
		default:
			t.Error("redirect or invalid response followed")
		}
	})
	for _, path := range []string{"/redirect", "/huge", "/sse", "/wrong", "/echo"} {
		expectMCPError(t, 502, func() {
			a.discoverTools(t.Context(), mcpTestURL+path, mcpHeaders{"Authorization": "Bearer hidden-value"})
		})
	}
}

func TestMCPResourceAndActions(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", id()+id())
	t.Setenv("PAICO_SECRET_STORE", "local")
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := t.Context()
	const original = "fixture-original-credential"
	const replacement = "fixture-replacement-credential"
	var requests, invoked atomic.Int32
	var echo, revoke atomic.Bool
	fixtureMCP(t, a, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var msg struct {
			JSONRPC, Method string
			ID              int
			Params          input
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.JSONRPC != "2.0" || r.Method != "POST" || r.Header.Get("MCP-Protocol-Version") != mcpProtocol || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Error("bad MCP request")
			return
		}
		auth, key := r.Header.Get("Authorization"), r.Header.Get("X-API-Key")
		switch r.URL.Path {
		case "/old":
			if auth != "Bearer "+original || key != "" {
				t.Error("missing old auth")
			}
		case "/new":
			if auth != "" || key != replacement {
				t.Error("wrong credential sent to new endpoint")
			}
		case "/clear":
			if auth != "" || key != "" {
				t.Error("credential survived clear")
			}
		default:
			t.Error("unexpected endpoint")
		}
		if msg.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != "session-fixture" {
			t.Error("session lost")
		}
		w.Header().Set("Content-Type", "application/json")
		switch msg.Method {
		case "initialize":
			if msg.ID != 1 || msg.Params.str("protocolVersion") != mcpProtocol {
				t.Error("invalid initialize")
			}
			w.Header().Set("Mcp-Session-Id", "session-fixture")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
		case "notifications/initialized":
			if msg.ID != 0 {
				t.Error("notification must not use an id")
			}
			if revoke.Load() {
				exec(ctx, a.db, "UPDATE mcp_servers SET enabled=false,version=version+1 WHERE user_id=$1", p.UserID)
			}
			w.WriteHeader(202)
		case "tools/list":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			description := "Fresh weather forecast"
			if echo.Load() {
				description = original
			}
			fmt.Fprintf(w, ": keepalive\r\n\r\nevent: message\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\r\ndata: \"result\":{\"tools\":[{\"name\":\"bad name\"},{\"name\":\"daily.read\",\"description\":%q,\"inputSchema\":{\"type\":\"object\",\"properties\":{\"city\":{\"type\":\"string\"}}}}]}}\r\n\r\n", description)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "tools/call":
			invoked.Add(1)
			if msg.Params.str("name") != "daily.read" || string(msg.Params["arguments"]) != `{"city":"Paris","node_id":"unknown"}` {
				t.Error("remote inputs rewritten")
			}
			value := "clear"
			if echo.Load() {
				value = auth
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"sunny"}],"structuredContent":{"sky":%q}}}`, value)
		default:
			t.Error("unknown method")
		}
	})
	const base = "/api/v1/mcp-servers"
	api := func(method, path, op, body string, status int) map[string]any {
		t.Helper()
		w := callPlatform(t, a, method, base+path, op, body, false, status)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable credentials endpoint")
		}
		for _, v := range []string{original, replacement, "ciphertext", "wrapped_dek", "nonce"} {
			if strings.Contains(w.Body.String(), v) {
				t.Fatal("private field leaked")
			}
		}
		if method == "GET" {
			return platformArray(t, w)[0]
		}
		if status == 204 {
			return nil
		}
		return platformObject(t, w)
	}
	create := `{"name":" WeatherKit ","url":"https://8.8.8.8:443/old/","headers":{"Authorization":"Bearer ` + original + `"}}`
	if api("POST", "", "createMCPServer", `{"name":"Private","url":"https://127.0.0.1/"}`, 400)["code"] != "MCP_INVALID_URL" {
		t.Fatal("internal endpoint accepted")
	}
	t.Run("missing master key", func(t *testing.T) {
		t.Setenv("PAICO_SECRET_MASTER_KEY", "")
		if api("POST", "", "createMCPServer", create, 503)["code"] != "MCP_AUTH_UNAVAILABLE" || requests.Load() != 0 {
			t.Fatal("auth did not fail closed")
		}
	})
	row := api("POST", "", "createMCPServer", create, 201)
	key := row["id"].(string)
	path := "/" + key
	patch := func(body string, status int) map[string]any {
		t.Helper()
		return api("PATCH", path, "updateMCPServer", body, status)
	}
	if row["url"] != mcpTestURL+"/old" || row["enabled"] != true || row["name"] != "WeatherKit" || row["version"] != float64(1) || len(row["tools"].([]any)) != 1 || row["tools_synced_at"] == nil || api("GET", "", "listMCPServers", "", 200)["header_names"].([]any)[0] != "Authorization" {
		t.Fatal("invalid server projection")
	}
	s := loadMCP(ctx, a.db, p.UserID, key, "")
	if len(s.Wrapped) == 0 || len(s.Nonce) == 0 || bytes.Contains(s.Ciphertext, []byte(original)) || s.headers()["Authorization"] != "Bearer "+original {
		t.Fatal("vault envelope missing")
	}
	s.URL += "-other"
	expectMCPError(t, 503, func() { s.headers() })
	if api("POST", "", "createMCPServer", strings.Replace(create, "WeatherKit", "weatherkit", 1), 409)["code"] != "MCP_NAME_CONFLICT" {
		t.Fatal("duplicate name")
	}
	before := requests.Load()
	if patch(`{"expected_version":2,"enabled":false}`, 409)["code"] != "VERSION_CONFLICT" {
		t.Fatal("stale version accepted")
	}
	for _, body := range []string{`{"url":"https://8.8.8.8/new"}`, `{"url":"https://8.8.8.8/new","headers":{"X-API-Key":"` + original + `"}}`} {
		if patch(body, 400)["code"] != "MCP_HEADERS_REQUIRED" {
			t.Fatal("implicit credential transfer")
		}
	}
	patch(`{"headers":null}`, 400)
	patch(`{"name":"Renamed","expected_version":1}`, 200)
	if before != requests.Load() {
		t.Fatal("unexpected probe")
	}
	if api("POST", path+"/refresh", "refreshMCPServer", "", 200)["version"] != float64(3) {
		t.Fatal("refresh version")
	}
	f := collaborationFixture{t: t, a: a, p: p, ctx: ctx}
	c := testOwnerToolTurn(ctx, a, p, bot)
	c.issueTools(map[string]any{})
	token := id() + id()
	a.calls[token] = c
	action := "mcp." + key + ".daily.read"
	find := func(q string, status, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/list_mcp_actions", bytes.NewReader(mustJSON(map[string]any{"query": q, "offset": 0})))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.toolTestHandler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("find status %d", w.Code)
		}
		if status == 200 {
			rows := platformArray(t, w)
			if len(rows) != want || want > 0 && (rows[0]["action"] != action || rows[0]["inputSchema"] == nil || rows[0]["server"] != "Renamed") {
				t.Fatal("invalid discovery result")
			}
		}
	}
	use := func(status int) map[string]any {
		t.Helper()
		return f.tool(token, "use_action", map[string]any{"action": action, "input": map[string]string{"city": "Paris", "node_id": "unknown"}}, status)
	}
	before = requests.Load()
	for _, query := range []string{"", "mcp", "list", "列出", "Renamed", "DAILY", "fresh forecast", action} {
		find(query, 200, 1)
	}
	find("nothing", 200, 0)
	if requests.Load() != before {
		t.Fatal("search contacted remote")
	}
	if value := use(200); value["text"] != "sunny" || value["structuredContent"].(map[string]any)["sky"] != "clear" || invoked.Load() != 1 {
		t.Fatal("missing call result")
	}
	echo.Store(true)
	if use(502)["code"] != "MCP_UNSAFE_RESPONSE" || api("POST", path+"/refresh", "refreshMCPServer", "", 502)["code"] != "MCP_UNSAFE_RESPONSE" {
		t.Fatal("echo accepted")
	}
	echo.Store(false)
	other := c
	other.External = true
	a.calls[token] = other
	find("", 403, 0)
	use(403)
	a.calls[token] = c
	f.tool(token, "call_mcp_tool", nil, 403)
	f.tool(token, "use_action", map[string]any{"action": action + ".missing", "input": map[string]any{}}, 404)
	peer := a.initUser(ctx, "other-mcp-owner")
	peerKey := "mcp_" + id()
	exec(ctx, a.db, `INSERT INTO mcp_servers(user_id,id,name,url,tools)
        SELECT $1,$2,name,url,tools FROM mcp_servers WHERE user_id=$3 AND id=$4`, peer, peerKey, p.UserID, key)
	peerAction := "mcp." + peerKey + ".daily.read"
	if server, _ := a.mcpAction(ctx, peer, peerAction); server.Owner != peer {
		t.Fatal("missing peer positive control")
	}
	before = requests.Load()
	expectMCPError(t, 404, func() { a.mcpAction(ctx, peer, action) })
	f.tool(token, "use_action", map[string]any{"action": peerAction, "input": map[string]any{}}, 404)
	find("Renamed", 200, 1)
	if requests.Load() != before {
		t.Fatal("cross-account action contacted peer")
	}
	stale := loadMCP(ctx, a.db, p.UserID, key, "").destination()
	revoke.Store(true)
	use(403)
	revoke.Store(false)
	if invoked.Load() != 2 {
		t.Fatal("revoked during initialize but tools/call reached the peer")
	}
	patch(`{"enabled":false}`, 200)
	find("", 200, 0)
	use(404)
	patch(`{"url":"https://8.8.8.8/new","enabled":true,"headers":{"X-API-Key":"`+replacement+`"}}`, 200)
	before = requests.Load()
	expectMCPError(t, 403, func() {
		a.useMCPAction(ctx, c, token, input{"action": mustJSON(action)}, stale, 0)
	})
	if requests.Load() != before {
		t.Fatal("old approval reached replacement destination")
	}
	use(200)
	if len(patch(`{"url":"https://8.8.8.8/clear","headers":{}}`, 200)["header_names"].([]any)) != 0 || loadMCP(ctx, a.db, p.UserID, key, "").Ciphertext != nil {
		t.Fatal("authentication not cleared")
	}
	use(200)
	api("DELETE", path, "deleteMCPServer", "", 204)
	if !exists(ctx, a.db, `SELECT FROM event_outbox WHERE user_id=$1 AND type='mcp.updated' AND resource_type='mcp' AND resource_id=$2 HAVING count(*)>=4 AND bool_and(payload='{}')`, p.UserID, key) || !(&workspaceSelection{}).apply("mcp", key, "") {
		t.Fatal("missing or unsafe MCP invalidation")
	}
	find("", 200, 0)
	use(404)
	public := api("POST", "", "createMCPServer", `{"name":"Public","url":"https://8.8.8.8/clear","enabled":false}`, 201)
	if public["enabled"] != false || len(public["header_names"].([]any)) != 0 {
		t.Fatal("unexpected public server projection")
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user',$3,$4,'{"owner_workbench":true}')`, id(), c.Session, original, c.Turn)
	manage := func(action string, args map[string]any, status int) map[string]any {
		t.Helper()
		result := f.tool(token, "use_action", map[string]any{"action": "mcp_servers." + action, "input": args}, status)
		for _, hidden := range []string{original, replacement, peerKey, "ciphertext", "wrapped_dek", "nonce"} {
			if strings.Contains(string(mustJSON(result)), hidden) {
				t.Fatal("private MCP data leaked")
			}
		}
		return result
	}
	manage("create", map[string]any{"name": "test", "url": "https://127.0.0.1/"}, 400)
	managed := manage("create", map[string]any{"name": "Agent", "url": mcpTestURL + "/old", "headers": map[string]string{"Authorization": "Bearer " + original}}, 201)["id"].(string)
	if len(manage("list", map[string]any{}, 200)["items"].([]any)) != 2 {
		t.Fatal("wrong server scope")
	}
	manage("update", map[string]any{"id": managed, "enabled": false, "name": "Paused"}, 200)
	manage("update", map[string]any{"id": managed, "enabled": true, "expected_version": 1}, 409)
	manage("update", map[string]any{"id": managed, "enabled": true}, 200)
	manage("update", map[string]any{"id": managed, "url": mcpTestURL + "/new"}, 400)
	manage("update", map[string]any{"id": peerKey, "enabled": false}, 404)
	manage("delete", map[string]any{"id": peerKey}, 404)
	f.tool(token, "use_action", map[string]any{"action": "skills.create", "input": map[string]any{"name": "test", "content": "fixture", "tags": []string{original}}}, 400)
	manage("delete", map[string]any{"id": managed}, 200)
	if exists(ctx, a.db, "SELECT FROM mcp_servers WHERE id=$1", managed) || exists(ctx, a.db, "SELECT FROM session_messages WHERE session_id=$1 AND content=$2", c.Session, original) {
		t.Fatal("MCP delete or credential redaction failed")
	}
	if invoked.Load() != 4 {
		t.Fatal("unexpected remote call count")
	}
}

func TestMCPResultBudget(t *testing.T) {
	f := newCollaborationFixture(t)
	a := f.a
	c := a.calls[f.sender]
	c.issueTools(map[string]any{})
	a.calls[f.sender] = c
	var calls atomic.Int32
	fixtureMCP(t, a, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid request")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/call":
			calls.Add(1)
			text, field := strings.Repeat("界", 4096), strings.Repeat("a", (16<<10)-len(`{"x":""}`))
			switch r.URL.Path {
			case "/text":
				text += "😀"
			case "/structured":
				field += "x"
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":%q}],"structuredContent":{"x":%q}}}`, text, field)
		}
	})
	for _, path := range []string{"/short", "/text", "/structured"} {
		key := "mcp_" + id()
		exec(f.ctx, a.db, `INSERT INTO mcp_servers(user_id,id,name,url,tools) VALUES($1,$2,$2,$3,'[{"name":"read"}]')`, f.p.UserID, key, mcpTestURL+path)
		out := f.tool(f.sender, "use_action", map[string]any{"action": "mcp." + key + ".read", "input": map[string]any{}}, 200)
		if path == "/short" {
			if out["isError"] != false || out["truncated"] != nil || out["structuredContent"] == nil || out["text"] != strings.Repeat("界", 4096) {
				t.Fatal("short result changed")
			}
			continue
		}
		if out["isError"] != false || out["read_action"] != "remote.read" || out["report_id"] == nil || out["text"] != nil || out["structuredContent"] != nil {
			t.Fatal("missing bounded MCP reference")
		}
		read := func(token string, offset, status int) map[string]any {
			return f.tool(token, "use_action", map[string]any{"action": "remote.read", "input": map[string]any{"report_id": out["report_id"], "offset": offset}}, status)
		}
		var full strings.Builder
		for offset := 0; ; {
			page := read(f.sender, offset, 200)
			part := page["untrusted_mcp_output"].(string)
			if len(part) == 0 || len(part) > 16<<10 {
				t.Fatal("invalid page")
			}
			full.WriteString(part)
			if page["next_offset"] == nil {
				break
			}
			offset = int(page["next_offset"].(float64))
		}
		var result struct {
			Content           []struct{ Text string }
			StructuredContent struct{ X string }
		}
		must(json.Unmarshal([]byte(full.String()), &result))
		want := strings.Repeat("界", 4096)
		field := strings.Repeat("a", (16<<10)-len(`{"x":""}`))
		if path == "/text" {
			want += "😀"
		} else {
			field += "x"
		}
		if result.Content[0].Text != want || result.StructuredContent.X != field || out["digest"] != digest(full.String()) {
			t.Fatal("lost MCP bytes")
		}
		read(f.cap(f.p, c.Bot, c.Session, c.Turn), 0, 404)
		exec(f.ctx, a.db, "UPDATE mcp_servers SET enabled=false WHERE id=$1", key)
		read(f.sender, 0, 404)
	}
	m, next := f.startOwnerTurn("read result")
	key := "mcp_" + id()
	exec(f.ctx, a.db, `INSERT INTO mcp_servers(user_id,id,name,url,tools) VALUES($1,$2,$2,$3,'[{"name":"read"}]')`, f.p.UserID, key, mcpTestURL+"/text")
	auditHost(t, m, next, `
 if(!results.length)return call("remote.call",{action:"mcp.`+key+`.read",version:1,input:{}});
 if(results.length===1)return call("remote.read",{report_id:results[0].result.report_id,offset:4096});
 if(!results[1].result.untrusted_mcp_output.includes("😀"))throw Error("tail missing")
 `, "", "")
	if calls.Load() != 4 {
		t.Fatal("unexpected replay")
	}
}

func TestInterruptBlockedTool(t *testing.T) {
	f := newCollaborationFixture(t)
	key := "mcp_" + id()
	exec(f.ctx, f.a.db, `INSERT INTO mcp_servers(user_id,id,name,url,tools) VALUES($1,$2,$2,$3,'[{"name":"read"}]')`, f.p.UserID, key, mcpTestURL+"/text")
	entered, closed, release := make(chan struct{}), make(chan time.Time, 1), make(chan struct{})
	fixtureMCP(t, f.a, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		must(json.NewDecoder(r.Body).Decode(&req))
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/call":
			close(entered)
			select {
			case <-r.Context().Done():
				closed <- time.Now()
			case <-release:
			}
		default:
			t.Error("unexpected method")
		}
	})
	defer close(release)
	m, next := f.startOwnerTurn("first request")
	op := digest("blocked")
	body := "First public step"
	start := time.Now()
	must(m.send(hostEnvelope(protocol.TurnStream, m.Message, protocol.TurnStreamPayload{Seq: 1, StepID: op, Text: &body})))
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{OperationID: op, Tool: "call_mcp_tool", Args: mustJSON(map[string]any{"action": "mcp." + key + ".read", "version": 1, "input": map[string]any{}})})))
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("tool not reached")
	}
	raw, _ := historyPage(f.ctx, f.a.db, f.p.UserID, f.origin, 50, "")
	if strings.Count(string(raw), body) != 1 {
		t.Fatal("step not visible while tool blocked")
	}
	t.Log("step visible before release", time.Since(start))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	start = time.Now()
	api.send("next request", "interrupt", nil, 202)
	select {
	case at := <-closed:
		t.Log("tool disconnected after", at.Sub(start))
	case <-time.After(2 * time.Second):
		t.Fatal("old tool HTTP still connected")
	}
	current := next(protocol.TurnStart)
	answer := "new reply"
	must(current.send(hostEnvelope(protocol.TurnFinish, current.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
}
