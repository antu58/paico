package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Omitting message_limit retains the original complete transcript contract.
func messageLimit(r *http.Request) int {
	if !r.URL.Query().Has("message_limit") {
		return 0
	}
	n, err := strconv.Atoi(r.URL.Query().Get("message_limit"))
	require(err == nil && n > 0 && n <= 100, 400, "invalid message_limit")
	return n
}

const projectedMessages = "SELECT " + publicSessionMessageColumns + "," + messageAttachments + " FROM session_messages m" + messageDecision

// The cursor survives deletion of the boundary row. Keep outstanding decisions,
// the active user and queued inputs actionable even beyond the initial window.
func historyPage(ctx context.Context, q querier, user, session string, limit int, before string) (json.RawMessage, string) {
	var at any
	var key string
	if before != "" {
		stamp, id, ok := strings.Cut(before, "/")
		t, err := time.Parse(time.RFC3339Nano, stamp)
		require(ok && err == nil, 400, "invalid before_cursor")
		at, key = t, safeID(id)
	}
	var items []byte
	var next string
	must(q.QueryRowContext(ctx, `WITH recent AS MATERIALIZED (
		SELECT created_at,id FROM session_messages WHERE session_id=$2
		AND ($3::timestamptz IS NULL OR (created_at,id)<($3,$4))
		ORDER BY created_at DESC,id DESC LIMIT $5+1
	), page AS (
		SELECT * FROM recent ORDER BY created_at DESC,id DESC LIMIT $5
	)
	SELECT COALESCE(json_agg(row ORDER BY row.created_at,row.id),'[]'),
		CASE WHEN (SELECT count(*) FROM recent)>$5 THEN
			(SELECT to_json(created_at)#>>'{}' || '/' || id FROM page ORDER BY created_at,id LIMIT 1) ELSE '' END
	FROM (`+projectedMessages+` JOIN bot_sessions s ON s.id=m.session_id
	WHERE s.user_id=$1 AND s.id=$2 AND (m.id IN (SELECT id FROM page) OR
		($3 IS NULL AND (m.status='queued' OR d.status='pending' OR m.queue_input#>>'{topic_split,status}'='pending' OR m.turn_id=s.active_turn_id)))) row`,
		user, session, at, key, limit).Scan(&items, &next))
	return items, next
}

func (s workspaceSelection) windowSessions(ctx context.Context, q querier, user string, raw json.RawMessage) json.RawMessage {
	var rows []map[string]json.RawMessage
	must(json.Unmarshal(raw, &rows))
	for index, row := range rows {
		var session string
		must(json.Unmarshal(row["id"], &session))
		switch {
		case session == s.historyID || s.snapshot && s.historyID == "" && index == 0:
			items, next := historyPage(ctx, q, user, session, s.limit, "")
			row["messages"], row["next_before_cursor"], row["has_more"] = items, mustJSON(next), mustJSON(next != "")
		case s.snapshot:
			row["history_pending"] = mustJSON(true)
		default:
			// Missing IDs in the replacement set are tombstones, not a
			// reason to reload the other messages or discard older pages.
			ids := s.messageIDs[session]
			row["changed_message_ids"] = json.RawMessage("[]")
			if len(ids) > 0 {
				row["changed_message_ids"] = mustJSON(ids)
				row["messages"] = many(ctx, q, projectedMessages+` WHERE m.session_id=$2 AND m.id=ANY($3::text[]) ORDER BY m.created_at,m.id`, user, session, pq.Array(ids))
			}
		}
	}
	return mustJSON(rows)
}
