package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/antu58/paico/packages/protocol"
)

type upkeepConfig struct {
	enabled  bool
	interval time.Duration
	hour     int
}

func memoryUpkeepConfig() upkeepConfig {
	interval, err := time.ParseDuration(env("MEMORY_UPKEEP_CHECK_INTERVAL", env("MEMORY_UPKEEP_INTERVAL", "15m")))
	if err != nil || interval <= 0 {
		interval = 15 * time.Minute
	}
	hour, err := strconv.Atoi(env("MEMORY_UPKEEP_HOUR", "3"))
	if err != nil || hour < 0 || hour > 23 {
		hour = 3
	}
	enabled, _ := strconv.ParseBool(env("MEMORY_UPKEEP_ENABLED", "true"))
	return upkeepConfig{enabled: enabled, interval: interval, hour: hour}
}

func (a *app) memoryUpkeepSettings(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, user := r.Context(), who(r).UserID
	c := memoryUpkeepConfig()
	zone := userZone(ctx, a.db, user)
	var enabled bool
	var bots int
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		if r.Method == "PATCH" {
			i := readInput(w, r)
			scheduleFields(i, "enabled")
			require(i["enabled"] != nil, 400, "需要 enabled 布尔值")
			exec(ctx, t, "UPDATE users SET memory_upkeep_enabled=$2 WHERE id=$1", user, scheduleBool(i, "enabled", false))
		}
		must(t.QueryRowContext(ctx, `SELECT memory_upkeep_enabled,(SELECT count(*) FROM bots WHERE user_id=$1 AND deleted_at IS NULL AND deleting_at IS NULL)
			FROM users WHERE id=$1`, user).Scan(&enabled, &bots))
	})
	if r.Method == "PATCH" {
		a.syncHosts(who(r))
	}
	if !enabled || !c.enabled {
		bots = 0
	}
	jsonOut(w, 200, map[string]any{"enabled": enabled && c.enabled, "interval_minutes": c.interval.Minutes(), "active_bots_eligible": bots, "schedule_mode": "nightly", "nightly_hour": c.hour, "timezone": zone.String()})
}

// Check the whole source before either end is clipped. A credential may span the cut.
func (a *app) upkeepEvidence(mask sourceMask, body string) string {
	body = a.upkeepText(a.receiptSafeText(mask.text(body)))
	if !protocol.SafeEvidence(body) {
		return ""
	}
	return strings.TrimSpace(body)
}

// persistReply and upkeep hold the same account lock. Only newly settled
// inputs acquire a new key: re-dating historical replies would replay them
// across existing creation-time cursors. The evidence date stays unchanged.
const upkeepAt = `coalesce((origin.queue_input->>'upkeep_at')::timestamptz,origin.created_at)`

const upkeepSourceReady = `src.owner_subject=(SELECT subject FROM users WHERE id=$1) AND src.accepting_work AND src.online AND src.connection_expires_at>clock_timestamp()`

// Only the device instance and connection are needed at the writer, not the originals.
type upkeepSources []json.RawMessage

func (sources upkeepSources) current(ctx context.Context, q querier, user string) bool {
	return len(sources) == 0 || !exists(ctx, q, `SELECT FROM jsonb_to_recordset($2::jsonb) expected(id text,stamp text,conn text)
 WHERE NOT EXISTS (SELECT FROM agent_nodes src WHERE src.user_id=$1 AND src.id=expected.id
 AND extract(epoch FROM src.created_at)::text=expected.stamp AND src.connection_id=expected.conn AND `+upkeepSourceReady+`)`, user, string(mustJSON(sources)))
}

func (a *app) upkeepMessages(ctx context.Context, t *sql.Tx, reads *textReads, user, bot string, req *protocol.UpkeepContextPayload, out *protocol.UpkeepResultPayload, mask sourceMask) (sources upkeepSources) {
	// Upgrade a v1 ID-only cursor even when no new evidence is available.
	if req.AfterMessage != "" && req.AfterMessageAt.IsZero() {
		err := t.QueryRowContext(ctx, `SELECT `+upkeepAt+` FROM session_messages origin JOIN bot_sessions s ON s.id=origin.session_id
 WHERE s.user_id=$1 AND s.bot_id=$2 AND origin.id=$3`, user, bot, req.AfterMessage).Scan(&req.AfterMessageAt)
		if err == sql.ErrNoRows {
			// No timestamp can be recovered. Re-anchor once, never replay the entire bot.
			req.AfterMessage = ""
			mustUnlessNoRows(t.QueryRowContext(ctx, `SELECT origin.id,`+upkeepAt+` FROM session_messages origin JOIN bot_sessions s ON s.id=origin.session_id
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.deleting_at IS NULL AND `+workbenchSession+` AND `+ownerHistorySource+`
 ORDER BY 2 DESC,origin.id DESC LIMIT 1`, user, bot).Scan(&req.AfterMessage, &req.AfterMessageAt))
			log.Print("event=memory_upkeep_skip reason=missing_legacy_anchor")
			return
		}
		must(err)
	}
	// Recheck each source on both sides of the RPC under the account lock.
	// A deleted or replaced instance is gone for good; a paused/offline one
	// must keep its place, even if its body was already read.
	rows, err := t.QueryContext(ctx, `SELECT origin.id,`+upkeepAt+`,origin.content,origin.queue_input->'full_text',
 coalesce((origin.queue_input#>>'{full_text,length}')::int,0),to_char(origin.created_at AT TIME ZONE $6,'YYYY-MM-DD'),
 CASE WHEN `+upkeepSourceReady+` THEN jsonb_build_object('id',src.id,'stamp',extract(epoch FROM src.created_at)::text,'conn',src.connection_id) END
 FROM session_messages origin JOIN bot_sessions s ON s.id=origin.session_id
 LEFT JOIN agent_nodes src ON src.user_id=s.user_id AND src.id=origin.queue_input#>>'{full_text,node_id}'
 AND extract(epoch FROM src.created_at)::text=origin.queue_input#>>'{full_text,stamp}'
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.deleting_at IS NULL AND `+workbenchSession+` AND `+ownerHistorySource+` AND `+ownerExchangeComplete+`
 AND (NOT (origin.queue_input ? 'full_text') OR src.id IS NOT NULL AND (origin.queue_input#>>'{full_text,bot_id}',origin.queue_input#>>'{full_text,session_id}')=(s.bot_id,s.id))
 AND NOT (origin.queue_input ? 'failed_source') AND (`+upkeepAt+`,origin.id)>($3,$4)
 ORDER BY 2,origin.id LIMIT $5`, user, bot, req.AfterMessageAt, req.AfterMessage, req.Limit, out.Timezone)
	must(err)
	defer rows.Close()
	// Bound originals before RPC, independently of the escaped output budget.
	runesLeft := 2 << 20
	left, filtered, clipped := 128<<10, 0, 0
	for rows.Next() {
		var id, body, day string
		var at time.Time
		var original, source []byte
		var length int
		must(rows.Scan(&id, &at, &body, &original, &length, &day, &source))
		runesLeft -= length
		if runesLeft < 0 {
			break
		}
		require(len(original) == 0 || len(source) > 0, 409, "ACCESS_REVOKED: device unavailable")
		body = reads.resolve(body, original)
		if len(reads.pending) != 0 {
			// Collect one bounded batch; recheck the whole page after RPC.
			continue
		}
		body = a.upkeepEvidence(mask, body)
		if body == "" {
			filtered++
		} else {
			const limit, gap = 8192, "\n…\n"
			msg := map[string]any{"id": id, "date": day}
			if len(body) > limit {
				const half = (limit - len(gap)) / 2
				body = protocol.BoundProgressText(body, half, false) + gap + protocol.BoundProgressText(body, half, true)
				msg["truncated"] = true
			}
			msg["content"] = body
			raw := mustJSON(msg)
			left -= len(raw) + 1
			if left < 0 {
				break // Leave this row for the next request, including after JSON escaping.
			}
			if msg["truncated"] != nil {
				clipped++
			}
			out.Messages = append(out.Messages, raw)
		}
		if len(source) > 0 {
			sources = append(sources, source)
		}
		req.AfterMessage, req.AfterMessageAt = id, at.UTC()
	}
	must(rows.Err())
	if filtered+clipped > 0 {
		log.Printf("event=memory_upkeep_evidence filtered=%d clipped=%d", filtered, clipped)
	}
	return sources
}

// Task events supply a stable close cursor. The current item owns the text;
// an older epoch, an external intake or a reopened task cannot supply evidence.
func (a *app) upkeepClosures(ctx context.Context, q *sql.Tx, user, bot string, after int64, mask sourceMask) ([]json.RawMessage, int64) {
	rows, err := q.QueryContext(ctx, `SELECT e.seq,i.code,i.status,i.title,
 CASE WHEN i.status='done' THEN coalesce(nullif(i.completion_note,''),i.summary) ELSE coalesce(nullif(i.cancel_reason,''),i.summary) END
 FROM task_events e JOIN items i ON (i.user_id,i.id,i.epoch)=(e.user_id,e.task_id,e.epoch)
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
 WHERE i.user_id=$1 AND i.bot_id=$2 AND e.seq>$3 AND i.status IN ('done','canceled')
 AND (e.event_type='task.'||i.status OR e.event_type='task.created' AND e.summary=i.status)
 AND e.created_at>=clock_timestamp()-interval '30 days' AND `+workbenchSession+` AND s.deleting_at IS NULL
 AND NOT EXISTS(SELECT FROM admissions a WHERE (a.user_id,a.task_id)=(i.user_id,i.id))
 AND NOT EXISTS(SELECT FROM task_cards c WHERE c.user_id=i.user_id AND c.task_id=i.id AND (c.grant_ref IS NOT NULL OR c.origin IN ('external_im','external_webhook')))
 AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=s.id AND m.turn_id=i.source_turn_id
     AND (m.webhook_origin OR m.queue_input ? 'sensitive' OR m.queue_input ? 'source' AND coalesce(m.queue_input->'source'->>'kind','') NOT IN ('schedule','collaboration')))
 ORDER BY e.seq LIMIT 16`, user, bot, after)
	must(err)
	defer rows.Close()
	closures := []json.RawMessage{}
	bytesLeft := 4096
	for rows.Next() {
		var seq int64
		var code, status, title, summary string
		must(rows.Scan(&seq, &code, &status, &title, &summary))
		line := mustJSON([]string{code, status, protocol.BoundProgressText(a.upkeepEvidence(mask, title), 192, false), protocol.BoundProgressText(a.upkeepEvidence(mask, summary), 512, false)})
		bytesLeft -= len(line) + 1
		if bytesLeft < 0 {
			break
		}
		closures = append(closures, line)
		after = seq
	}
	must(rows.Err())
	return closures, after
}
