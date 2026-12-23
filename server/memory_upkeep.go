package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
	_ "time/tzdata"
	"unicode/utf8"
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

func clipMemoryBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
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
		line := mustJSON([]string{code, status, clipMemoryBytes(a.upkeepText(a.receiptSafeText(mask.text(title))), 192), clipMemoryBytes(a.upkeepText(a.receiptSafeText(mask.text(summary))), 512)})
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
