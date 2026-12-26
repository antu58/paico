package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	mcpProtocol    = "2025-03-26"
	mcpRemoteError = "MCP_REMOTE_ERROR: Invalid or unavailable remote MCP response"
	mcpUnsafe      = "MCP_UNSAFE_RESPONSE: Remote MCP returned sensitive content"
)

var mcpToolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type mcpHeaders map[string]string

func (h mcpHeaders) contains(s string) bool {
	for _, value := range h {
		if strings.Contains(s, value) {
			return true
		}
		if scheme, token, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) && strings.Contains(s, strings.TrimSpace(token)) {
			return true
		}
	}
	return false
}

// Check decoded keys and values too: a JSON escape must not hide a credential.
func (h mcpHeaders) checkResponse(data []byte) {
	require(utf8.Valid(data) && !h.contains(string(data)), 502, mcpUnsafe)
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	depth := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			return
		}
		require(err == nil, 502, mcpRemoteError)
		switch v := token.(type) {
		case string:
			require(!strings.ContainsRune(v, 0) && !h.contains(v), 502, mcpUnsafe)
		case json.Delim:
			if v == '{' || v == '[' {
				depth++
			} else {
				depth--
			}
			require(depth <= 48, 502, mcpRemoteError)
		}
	}
}

// A Streamable HTTP server may keep the event stream open after its response.
func mcpFrame(resp *http.Response) []byte {
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	require(err == nil, 502, mcpRemoteError)
	body := &io.LimitedReader{R: resp.Body, N: 256<<10 + 1}
	if media == "application/json" {
		data, err := io.ReadAll(body)
		require(err == nil && body.N > 0, 502, mcpRemoteError)
		return data
	}
	require(media == "text/event-stream", 502, mcpRemoteError)
	r := bufio.NewReader(body)
	var data bytes.Buffer
	for {
		line, err := r.ReadString('\n')
		require((err == nil || err == io.EOF) && body.N > 0, 502, mcpRemoteError)
		line = strings.TrimRight(line, "\r\n")
		if s, ok := strings.CutPrefix(line, "data:"); ok {
			data.WriteString(s)
			data.WriteByte('\n')
		}
		if line == "" && data.Len() > 0 || err == io.EOF {
			return data.Bytes()
		}
	}
}

type mcpSession struct {
	client            http.Client
	endpoint, session string
	headers           mcpHeaders
	seq               int
}

func (s *mcpSession) send(ctx context.Context, method string, params, result any) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if result != nil {
		s.seq++
		msg["id"] = s.seq
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(mustJSON(msg)))
	require(err == nil && req.URL.Scheme == "https" && req.URL.User == nil, 502, mcpRemoteError)
	for name, value := range s.headers {
		req.Header.Set(name, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpProtocol)
	if s.session != "" {
		req.Header.Set("Mcp-Session-Id", s.session)
	}
	resp, err := s.client.Do(req)
	require(err == nil, 502, mcpRemoteError)
	defer resp.Body.Close()
	if result == nil {
		require(resp.StatusCode >= 200 && resp.StatusCode < 300, 502, mcpRemoteError)
		return
	}
	require(resp.StatusCode == 200, 502, mcpRemoteError)
	if method == "initialize" {
		s.session = resp.Header.Get("Mcp-Session-Id")
		require(len(s.session) <= 256 && strings.IndexFunc(s.session, func(r rune) bool { return r < 33 || r > 126 }) < 0, 502, mcpRemoteError)
	}
	data := mcpFrame(resp)
	s.headers.checkResponse(data)
	var reply struct {
		JSONRPC       string
		ID            int
		Result, Error json.RawMessage
	}
	require(json.Unmarshal(data, &reply) == nil && reply.JSONRPC == "2.0" && reply.ID == s.seq && reply.Error == nil && len(reply.Result) > 0 && reply.Result[0] == '{' && json.Unmarshal(reply.Result, result) == nil, 502, mcpRemoteError)
}

func (a *app) initMCP(ctx context.Context, endpoint string, headers mcpHeaders) *mcpSession {
	transport := publicTransport()
	if a.mcpTransport != nil {
		transport = a.mcpTransport.Clone()
	}
	// No proxy, redirect or automatic replay. Each connection pins a freshly
	// checked public address while net/http verifies TLS against the URL host.
	transport.DisableKeepAlives = true
	transport.MaxResponseHeaderBytes = 16 << 10
	s := &mcpSession{endpoint: endpoint, headers: headers, client: http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var init struct{ ProtocolVersion string }
	s.send(ctx, "initialize", map[string]any{"protocolVersion": mcpProtocol, "capabilities": struct{}{}, "clientInfo": map[string]string{"name": "PaiCo", "version": "1"}}, &init)
	require(init.ProtocolVersion == mcpProtocol, 502, mcpRemoteError)
	s.send(ctx, "notifications/initialized", struct{}{}, nil)
	return s
}

type mcpTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func (a *app) discoverTools(ctx context.Context, endpoint string, headers mcpHeaders) []mcpTool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s := a.initMCP(ctx, endpoint, headers)
	tools := []mcpTool{}
	seen := map[string]bool{}
	params := map[string]string{}
	for page := 0; page < 8; page++ {
		var list struct {
			Tools []struct {
				Name, Description string
				InputSchema       json.RawMessage
			}
			NextCursor string
		}
		s.send(ctx, "tools/list", params, &list)
		require(list.Tools != nil, 502, mcpRemoteError)
		for _, t := range list.Tools {
			var schema struct{ Type string }
			if seen[t.Name] || !mcpToolName.MatchString(t.Name) || len(t.InputSchema) > 4096 || json.Unmarshal(t.InputSchema, &schema) != nil || schema.Type != "object" {
				continue
			}
			seen[t.Name] = true
			tools = append(tools, mcpTool{t.Name, textPreview(t.Description, 300), t.InputSchema})
			if len(tools) == 64 {
				return tools
			}
		}
		if list.NextCursor == "" {
			break
		}
		params["cursor"] = list.NextCursor
	}
	return tools
}

func (a *app) callTool(ctx context.Context, c callContext, server mcpServer, tool string, args json.RawMessage, recheck func()) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	headers := server.headers()
	s := a.initMCP(ctx, server.URL, headers)
	var result struct {
		Content           []struct{ Type, Text string }
		StructuredContent json.RawMessage
		IsError           bool
	}
	recheck()
	var raw json.RawMessage
	s.send(ctx, "tools/call", map[string]any{"name": tool, "arguments": args}, &raw)
	require(json.Unmarshal(raw, &result) == nil && (result.Content != nil || result.StructuredContent != nil), 502, mcpRemoteError)
	out := map[string]any{"isError": result.IsError}
	var texts []string
	for _, block := range result.Content {
		if block.Type == "text" {
			texts = append(texts, block.Text)
		}
	}
	text := strings.Join(texts, "\n")
	require(!headers.contains(text), 502, mcpUnsafe)
	if utf8.RuneCountInString(text) > 4096 || len(result.StructuredContent) > 16<<10 {
		key, body := "mcp-"+id(), string(raw)
		c.mcpResults.Store(key, mcpResult{server.ID, body, server.version})
		return map[string]any{"isError": result.IsError, "read_action": "remote.read", "report_id": key, "filename": "result.json",
			"report_bytes": len(body), "report_chars": utf8.RuneCountInString(body), "digest": digest(body), "offset": 0, "untrusted": true}
	}
	if text != "" {
		out["text"] = text
	}
	if len(result.StructuredContent) > 0 {
		out["structuredContent"] = result.StructuredContent
	}
	return out
}
