package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/server/secrets"
)

const (
	mcpFields      = `id,name,url,enabled,header_names,tools,tools_synced_at,version,created_at,updated_at`
	mcpBadURL      = "MCP_INVALID_URL: Public HTTPS endpoint required"
	mcpInvalid     = "MCP_INVALID_SERVER: Invalid MCP server configuration"
	mcpBadHeaders  = "MCP_INVALID_HEADERS: Invalid MCP authentication headers"
	mcpChangeAuth  = "MCP_HEADERS_REQUIRED: Replace or clear headers for a new endpoint"
	mcpUnavailable = "MCP_AUTH_UNAVAILABLE: MCP authentication unavailable"
	mcpNotFound    = "MCP_NOT_FOUND: MCP server or tool not found"
)

var mcpHeaderName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

func parseMCPHeaders(raw json.RawMessage) (mcpHeaders, []string) {
	var values mcpHeaders
	require(json.Unmarshal(raw, &values) == nil && values != nil && len(values) <= 8, 400, mcpBadHeaders)
	h := mcpHeaders{}
	names := []string{}
	for name, value := range values {
		key := http.CanonicalHeaderKey(name)
		require(mcpHeaderName.MatchString(name) && h[key] == "" && value != "" && len(value) <= 4096 && value == strings.TrimSpace(value) && strings.IndexFunc(value, func(r rune) bool { return r < 32 || r > 126 }) < 0, 400, mcpBadHeaders)
		switch key {
		case "Host", "Content-Length", "Content-Type", "Content-Encoding", "Transfer-Encoding", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade", "Expect", "Accept", "Accept-Encoding", "Origin", "Referer", "User-Agent", "Cookie", "Forwarded", "Via", "X-Real-Ip", "Idempotency-Key", "X-Idempotency-Key":
			fail(400, mcpBadHeaders)
		}
		for _, prefix := range []string{"Proxy-", "Mcp-", "Sec-", "X-Forwarded-", "X-Http-Method-"} {
			require(!strings.HasPrefix(key, prefix), 400, mcpBadHeaders)
		}
		h[key] = value
		names = append(names, key)
	}
	slices.Sort(names)
	return h, names
}

// Only mcpFields crosses the API boundary. The vault envelope binds the
// account, resource namespace, ID and exact HTTPS endpoint, not its label.
type mcpServer struct {
	secrets.CloudModel
	name        string
	enabled     bool
	version     int64
	headerNames json.RawMessage
}

func loadMCP(ctx context.Context, q querier, user, key, tool string) mcpServer {
	s := mcpServer{CloudModel: secrets.CloudModel{Owner: user, ID: key, Provider: "mcp"}}
	err := q.QueryRowContext(ctx, `SELECT name,url,enabled,version,header_names,ciphertext,nonce,wrapped_dek FROM mcp_servers
		WHERE user_id=$1 AND id=$2 AND ($3::text='' OR enabled AND tools @> jsonb_build_array(jsonb_build_object('name',$3::text)))`, user, key, tool).Scan(&s.name, &s.URL, &s.enabled, &s.version, &s.headerNames, &s.Ciphertext, &s.Nonce, &s.Wrapped)
	require(err != sql.ErrNoRows, 404, mcpNotFound)
	must(err)
	return s
}

func mcpVault() *secrets.Store {
	store, err := secrets.Open()
	require(err == nil, 503, mcpUnavailable)
	return store
}

func (s mcpServer) headers() mcpHeaders {
	if s.Ciphertext == nil {
		return nil
	}
	data, err := s.Open(mcpVault())
	defer clear(data)
	var h mcpHeaders
	require(err == nil && json.Unmarshal(data, &h) == nil && len(h) > 0, 503, mcpUnavailable)
	return h
}

func (a *app) mcpServersHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	w.Header().Set("Cache-Control", "no-store")
	ctx, p, key := r.Context(), who(r), r.PathValue("id")
	switch r.Method {
	case "GET":
		jsonOut(w, 200, many(ctx, a.db, "SELECT "+mcpFields+" FROM mcp_servers WHERE user_id=$1 ORDER BY created_at,id", p.UserID))
		return
	case "DELETE":
		a.deleteMCP(ctx, p, key)
		w.WriteHeader(204)
		return
	}
	refresh := key != "" && r.Method == "POST"
	var i input
	if !refresh {
		i = readInputLimit(w, r, 16<<10)
	}
	status, result := a.saveMCP(ctx, p, key, i, refresh)
	jsonOut(w, status, result)
}

func invalidateMCP(ctx context.Context, t *sql.Tx, user, key string) {
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('mcp.updated',$1,'mcp',$2,'{}')`, user, key)
}

func (a *app) deleteMCP(ctx context.Context, p actor, key string) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(a.owner(ctx, t, p), 403, "user access denied")
		var deleted string
		err := t.QueryRowContext(ctx, "DELETE FROM mcp_servers WHERE user_id=$1 AND id=$2 RETURNING id", p.UserID, key).Scan(&deleted)
		require(err != sql.ErrNoRows, 404, mcpNotFound)
		must(err)
		invalidateMCP(ctx, t, p.UserID, key)
	})
}

func (a *app) mcpServerAction(ctx context.Context, c callContext, tool string, i input) (int, any) {
	p := c.Actor
	if tool == "list_mcp_servers" {
		return 200, map[string]any{"items": many(ctx, a.db, "SELECT id,name,url,enabled,version,header_names FROM mcp_servers WHERE user_id=$1 ORDER BY created_at,id", p.UserID)}
	}
	key := ""
	if tool != "create_mcp_server" {
		key = i.str("id")
		require(strings.HasPrefix(key, "mcp_") && validID.MatchString(key[4:]), 400, mcpInvalid)
		delete(i, "id")
	}
	if tool == "delete_mcp_server" {
		a.deleteMCP(ctx, p, key)
		return 200, map[string]string{"id": key, "status": "deleted"}
	}
	require(len(mustJSON(i)) <= 16<<10, 400, mcpInvalid)
	a.checkSourceText(ctx, a.db, p.UserID, i.str("name"), i.str("url"))
	if raw := i["headers"]; raw != nil {
		headers, _ := parseMCPHeaders(raw)
		for _, value := range headers {
			if scheme, token, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
				value = token
			}
			a.protectSecretSource(ctx, c, value, "", secretTag{})
		}
	}
	status, raw := a.saveMCP(ctx, p, key, i, false)
	var result input
	must(json.Unmarshal(raw, &result))
	return status, input{"id": result["id"], "version": result["version"], "enabled": result["enabled"]}
}

func (a *app) saveMCP(ctx context.Context, p actor, key string, i input, refresh bool) (int, json.RawMessage) {
	user, create := p.UserID, key == ""
	var s mcpServer
	if create {
		key = "mcp_" + id()
		s = mcpServer{CloudModel: secrets.CloudModel{Owner: user, ID: key, Provider: "mcp"}, enabled: true, headerNames: json.RawMessage(`[]`)}
	} else {
		s = loadMCP(ctx, a.db, user, key, "")
	}
	if !refresh {
		defer clear(i["headers"])
		require(len(i) > 0 && !(len(i) == 1 && i["expected_version"] != nil), 400, mcpInvalid)
		for k := range i {
			require(k == "url" || k == "name" || k == "headers" || k == "enabled" || !create && k == "expected_version", 400, mcpInvalid)
		}
		checkExpected(i, "expected_version", s.version)
		scheduleString(i, "name", &s.name)
		s.enabled = scheduleBool(i, "enabled", s.enabled)
	}
	require(s.name != "" && utf8.RuneCountInString(s.name) <= 80 && !strings.ContainsFunc(s.name, unicode.IsControl) && !credentialMarker.MatchString(s.name), 400, mcpInvalid)
	var old mcpHeaders
	if refresh || i["url"] != nil || i["name"] != nil || i["headers"] != nil {
		old = s.headers()
	}
	headers := old
	if raw := i["headers"]; raw != nil {
		var names []string
		headers, names = parseMCPHeaders(raw)
		s.headerNames = mustJSON(names)
	}
	public := s.name + " " + string(s.headerNames) + " " + i.str("url")
	require(!headers.contains(public) && !old.contains(public), 400, mcpInvalid)
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint := s.URL
	if create || i["url"] != nil {
		endpoint = checkedPublicBase(probe, i.str("url"), mcpBadURL)
	}
	require(!credentialMarker.MatchString(endpoint) && !headers.contains(endpoint) && !old.contains(endpoint), 400, mcpBadURL)
	changedURL := endpoint != s.URL
	if changedURL && len(old) > 0 {
		require(i["headers"] != nil, 400, mcpChangeAuth)
		for _, v := range headers {
			require(!old.contains(v), 400, mcpChangeAuth)
		}
	}
	s.URL = endpoint
	if i["headers"] != nil {
		s.Ciphertext, s.Nonce, s.Wrapped = nil, nil, nil
		if len(headers) > 0 {
			plain := mustJSON(headers)
			defer clear(plain)
			require(s.Seal(mcpVault(), plain) == nil, 503, mcpUnavailable)
		}
	}
	var tools []byte
	if refresh || changedURL || i["headers"] != nil {
		tools = mustJSON(a.discoverTools(probe, s.URL, headers))
		if i["headers"] != nil && len(old) > 0 {
			old.checkResponse(tools)
		}
	}
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		require(a.owner(ctx, t, p), 403, "user access denied")
		recheckWorkspaceTurn(ctx, t)
		if saved := toolIntent(ctx).lookup(ctx, t); saved != "" {
			result = one(ctx, t, "SELECT "+mcpFields+" FROM mcp_servers WHERE user_id=$1 AND id=$2", user, saved)
			return
		}
		if !create {
			var current int64
			err := t.QueryRowContext(ctx, "SELECT version FROM mcp_servers WHERE user_id=$1 AND id=$2 FOR UPDATE", user, key).Scan(&current)
			require(err != sql.ErrNoRows, 404, mcpNotFound)
			must(err)
			if current != s.version {
				panic(versionConflict{"version", current})
			}
		}
		require(!exists(ctx, t, "SELECT FROM mcp_servers WHERE user_id=$1 AND id<>$2 AND lower(btrim(name))=lower($3)", user, key, s.name), 409, "MCP_NAME_CONFLICT: MCP server name already exists")
		exec(ctx, t, `INSERT INTO mcp_servers(user_id,id,name,url,enabled,header_names,ciphertext,nonce,wrapped_dek,tools,tools_synced_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,coalesce($10::jsonb,'[]'),now())
			ON CONFLICT(user_id,id) DO UPDATE SET name=$3,url=$4,enabled=$5,header_names=$6,ciphertext=$7,nonce=$8,wrapped_dek=$9,
			tools=coalesce($10,mcp_servers.tools),tools_synced_at=CASE WHEN $10 IS NULL THEN mcp_servers.tools_synced_at ELSE now() END,
			version=mcp_servers.version+1,updated_at=now()`, user, key, s.name, s.URL, s.enabled, []byte(s.headerNames), s.Ciphertext, s.Nonce, s.Wrapped, tools)
		result = one(ctx, t, "SELECT "+mcpFields+" FROM mcp_servers WHERE user_id=$1 AND id=$2", user, key)
		invalidateMCP(ctx, t, user, key)
		toolIntent(ctx).save(ctx, t, key)
	})
	if create {
		return 201, result
	}
	return 200, result
}
