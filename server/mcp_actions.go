package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Search only the owner's cached metadata. One extra row lets the shared
// discovery pager stop at either its byte budget or its action count.
func (a *app) findMCPActions(ctx context.Context, user string, i input) json.RawMessage {
	query := strings.ToLower(i.str("query"))
	var offset int
	require(len(query) <= 192 && !strings.ContainsRune(query, 0) && json.Unmarshal(i["offset"], &offset) == nil && offset >= 0, 400, "invalid MCP query")
	terms := strings.Fields(query)
	if query == "list" || query == "列表" || query == "列出" {
		terms = nil
	}
	return many(ctx, a.db, `SELECT 'mcp.'||s.id||'.'||(t->>'name') AS action,s.version,s.name AS server,t->>'description' AS description,t->'input_schema' AS "inputSchema"
		FROM mcp_servers s CROSS JOIN LATERAL jsonb_array_elements(s.tools) t
		WHERE s.user_id=$1 AND s.enabled AND NOT EXISTS (
			SELECT FROM unnest($2::text[]) word WHERE strpos(lower(concat_ws(' ','mcp.'||s.id||'.'||(t->>'name'),s.name,t->>'description')),word)=0)
		ORDER BY (lower(t->>'name')=$3) DESC,s.name,s.id,t->>'name' LIMIT 5 OFFSET $4`, user, pq.Array(terms), query, offset)
}

func (a *app) mcpAction(ctx context.Context, user, action string) (mcpServer, string) {
	key, tool, ok := strings.Cut(strings.TrimPrefix(action, "mcp."), ".")
	require(ok && strings.HasPrefix(key, "mcp_") && validID.MatchString(key[4:]) && mcpToolName.MatchString(tool), 403, "action unavailable")
	return loadMCP(ctx, a.db, user, key, tool), tool
}

type mcpResult struct {
	server, body string
	version      int64
}

func (a *app) readMCPResult(ctx context.Context, c callContext, i input) map[string]any {
	key := i.str("report_id")
	require(c.mcpResults != nil, 404, "report unavailable")
	v, ok := c.mcpResults.Load(key)
	require(ok, 404, "report unavailable")
	r := v.(mcpResult)
	require(exists(ctx, a.db, `SELECT FROM mcp_servers WHERE user_id=$1 AND id=$2 AND enabled AND version=$3`, c.Actor.UserID, r.server, r.version), 404, "report unavailable")
	return textReportPage(i, r.body, "untrusted_mcp_output")
}

func (s mcpServer) destination() string { return s.ID + ":" + strconv.FormatInt(s.version, 10) }

func (a *app) useMCPAction(ctx context.Context, c callContext, token string, i input, approved string, version int64) map[string]any {
	s, tool := a.mcpAction(ctx, c.Actor.UserID, i.raw("action"))
	require(c.mcpResults != nil, 403, "conversation access expired")
	require((version == 0 || version == s.version) && (approved == "" || approved == s.destination()), 403, "MCP destination changed")
	ctx, cancel := context.WithDeadline(ctx, c.Until)
	defer cancel()
	return a.callTool(ctx, c, s, tool, i["input"], func() {
		// Initialization can outlive an approval, turn or resource version.
		if c.host != nil {
			require(c.Until.After(time.Now()) && c.host.live(ctx, a.db), 403, "conversation access expired")
		} else {
			a.callsMu.Lock()
			live, ok := a.calls[token]
			a.callsMu.Unlock()
			require(ok && live.Until.After(time.Now()) && live.Turn == c.Turn, 403, "conversation access expired")
		}
		requireWorkspaceTurn(ctx, a.db, c)
		require(exists(ctx, a.db, `SELECT FROM mcp_servers WHERE user_id=$1 AND id=$2 AND enabled AND version=$3`, s.Owner, s.ID, s.version), 403, "MCP destination changed")
	})
}
