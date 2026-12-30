package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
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

const visibleMessages = `(SELECT * FROM session_messages WHERE NOT queue_input ?| ARRAY['step_source','inline_resource'])`

var projectedMessages = "SELECT " + publicSessionMessageColumns + "," + messageAttachments + " FROM " + visibleMessages + " m" + messageDecision + topicAttachmentSource

// Keep pending decisions, the current input and queued messages actionable
// beyond the initial page. Earlier pages only contain the requested range.
func historyPage(ctx context.Context, q querier, user, session string, limit int) (json.RawMessage, string) {
	var items []byte
	var next string
	must(q.QueryRowContext(ctx, `WITH recent AS MATERIALIZED (
        SELECT position FROM `+visibleMessages+` v WHERE session_id=$2 ORDER BY position DESC LIMIT $3+1
    ), page AS (
        SELECT position FROM recent ORDER BY position DESC LIMIT $3
    )
    SELECT COALESCE(json_agg(row ORDER BY row.position),'[]'),
        CASE WHEN (SELECT count(*) FROM recent)>$3 THEN (SELECT 'p'||min(position) FROM page) ELSE '' END
    FROM (`+projectedMessages+` JOIN bot_sessions s ON s.id=m.session_id
    WHERE s.user_id=$1 AND s.id=$2 AND (m.position IN (SELECT position FROM page) OR
        m.status='queued' OR d.status='pending' OR `+pendingTopicSplit+` OR m.turn_id=s.active_turn_id)) row`,
		user, session, limit).Scan(&items, &next))
	return items, next
}

type messageWindow struct {
	Items  json.RawMessage `json:"items"`
	Before string          `json:"next_before_cursor"`
	After  string          `json:"next_after_cursor"`
	More   bool            `json:"has_more"`
}

// Seek twice on (session_id,position). The anchor and both sides are read in
// one authorized snapshot. A cursor retains its boundary if that row vanishes.
func readMessageWindow(ctx context.Context, q querier, p actor, session string, limit int, query url.Values) messageWindow {
	var anchor string
	var boundary int64
	var legacyTime any
	var legacyID string
	left, right := 0, 0
	if query.Has("message_id") {
		anchor = safeID(query.Get("message_id"))
		left, right = limit/2, limit-limit/2
	} else {
		cursor := query.Get("after_cursor")
		if query.Has("before_cursor") {
			cursor = query.Get("before_cursor")
			left = limit
		} else {
			right = limit
		}
		if raw, ok := strings.CutPrefix(cursor, "p"); ok {
			n, err := strconv.ParseInt(raw, 10, 64)
			require(err == nil && n > 0 && raw == strconv.FormatInt(n, 10), 400, "invalid message cursor")
			boundary = n
		} else {
			// A previous client may still carry a timestamp/id cursor.
			stamp, key, ok := strings.Cut(cursor, "/")
			at, err := time.Parse(time.RFC3339Nano, stamp)
			require(left > 0 && ok && err == nil, 400, "invalid message cursor")
			legacyTime, legacyID = at, safeID(key)
		}
	}
	var page messageWindow
	must(q.QueryRowContext(ctx, `WITH pivot AS MATERIALIZED (
        SELECT CASE WHEN $4<>'' THEN anchor.position
            WHEN $6::timestamptz IS NOT NULL THEN coalesce((SELECT position FROM session_messages
                WHERE session_id=$3 AND (created_at,id)>=($6,$7) ORDER BY created_at,id LIMIT 1),s.revision+1)
            ELSE $5::bigint END AS pos
        FROM bot_sessions s LEFT JOIN session_messages anchor ON (anchor.session_id,anchor.id)=(s.id,$4)
        WHERE `+chatSessionOwner+` AND s.id=$3 AND s.activated_at IS NOT NULL AND s.deleting_at IS NULL
        AND EXISTS(SELECT FROM bots b WHERE (b.user_id,b.id)=($1,s.bot_id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL)
        AND ($4='' OR anchor.id IS NOT NULL AND anchor.engine_switch IS NULL AND NOT (anchor.queue_input ? 'canceling'))
    ), page AS MATERIALIZED (
        (SELECT position FROM `+visibleMessages+` v WHERE session_id=$3 AND position<(SELECT pos FROM pivot)
            ORDER BY position DESC LIMIT $8)
        UNION ALL
        (SELECT position FROM `+visibleMessages+` v WHERE session_id=$3 AND position>=(SELECT pos FROM pivot)
            AND ($4<>'' OR position>$5) ORDER BY position LIMIT $9)
    ), edges AS (SELECT min(position) lo,max(position) hi FROM page)
    SELECT (SELECT coalesce(json_agg(item ORDER BY item.position),'[]') FROM (
        `+projectedMessages+` WHERE m.session_id=$3 AND m.position IN (SELECT position FROM page)) item),
        CASE WHEN EXISTS(SELECT FROM `+visibleMessages+` v WHERE session_id=$3 AND position<lo) THEN 'p'||lo ELSE '' END,
        CASE WHEN EXISTS(SELECT FROM `+visibleMessages+` v WHERE session_id=$3 AND position>hi) THEN 'p'||hi ELSE '' END
    FROM pivot,edges`, p.UserID, p.Subject, session, anchor, boundary, legacyTime, legacyID, left, right).Scan(&page.Items, &page.Before, &page.After))
	page.More = page.Before != ""
	return page
}

func (s workspaceSelection) windowSessions(ctx context.Context, q querier, user string, raw json.RawMessage) json.RawMessage {
	var rows []map[string]json.RawMessage
	must(json.Unmarshal(raw, &rows))
	pending := make(map[string]map[string]json.RawMessage)
	var sessions, messages []string
	for index, row := range rows {
		var session string
		must(json.Unmarshal(row["id"], &session))
		switch {
		case session == s.historyID || s.snapshot && s.historyID == "" && index == 0:
			items, next := historyPage(ctx, q, user, session, s.limit)
			row["messages"], row["next_before_cursor"], row["has_more"] = items, mustJSON(next), mustJSON(next != "")
		case s.snapshot:
			row["history_pending"] = mustJSON(true)
		default:
			ids := s.messageIDs[session]
			row["changed_message_ids"] = json.RawMessage("[]")
			if len(ids) == 0 {
				continue
			}
			// Missing members of this exact replacement set are tombstones.
			row["changed_message_ids"] = mustJSON(ids)
			row["messages"] = json.RawMessage("[]")
			pending[session] = row
			for _, mid := range ids {
				sessions = append(sessions, session)
				messages = append(messages, mid)
			}
		}
	}
	if len(messages) > 0 {
		changed, err := q.QueryContext(ctx, `SELECT item.session_id,json_agg(item ORDER BY item.position) FROM (
            `+projectedMessages+` JOIN bot_sessions s ON s.id=m.session_id AND s.user_id=$1
            WHERE (m.session_id,m.id) IN (SELECT * FROM unnest($2::text[],$3::text[]))) item GROUP BY item.session_id`,
			user, pq.Array(sessions), pq.Array(messages))
		must(err)
		defer changed.Close()
		for changed.Next() {
			var session string
			var items json.RawMessage
			must(changed.Scan(&session, &items))
			pending[session]["messages"] = items
		}
		must(changed.Err())
	}
	return mustJSON(rows)
}
