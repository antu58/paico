package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"github.com/antu58/paico/server/internal/region"
)

type upkeepConfig struct {
	enabled            bool
	catchUp            bool
	interval, cooldown time.Duration
	pressure           float64
	hour               int
	zone               *time.Location
	now                func() time.Time
}

func memoryUpkeepConfig() upkeepConfig {
	duration := func(raw string, fallback time.Duration) time.Duration {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return fallback
		}
		return d
	}
	pressure, err := strconv.ParseFloat(env("MEMORY_UPKEEP_PRESSURE_RATIO", "0.85"), 64)
	if err != nil || !(pressure > 0 && pressure <= 1) {
		pressure = 0.85
	}
	hour, err := strconv.Atoi(env("MEMORY_UPKEEP_HOUR", "3"))
	if err != nil || hour < 0 || hour > 23 {
		hour = 3
	}
	zone := region.DefaultZone()
	enabled, err := strconv.ParseBool(env("MEMORY_UPKEEP_ENABLED", "true"))
	return upkeepConfig{
		enabled:  enabled && err == nil,
		interval: duration(env("MEMORY_UPKEEP_CHECK_INTERVAL", env("MEMORY_UPKEEP_INTERVAL", "15m")), 15*time.Minute),
		cooldown: duration(env("MEMORY_UPKEEP_COOLDOWN", "6h"), 6*time.Hour),
		pressure: pressure, hour: hour, zone: zone, now: time.Now,
	}
}

func (c upkeepConfig) windowStart(now time.Time) time.Time {
	local := now.In(c.zone)
	start := time.Date(local.Year(), local.Month(), local.Day(), c.hour, 0, 0, 0, c.zone)
	if start.After(local) {
		start = start.AddDate(0, 0, -1)
	}
	return start
}
func (a *app) memoryUpkeepSettings(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, user := r.Context(), who(r).UserID
	c := memoryUpkeepConfig()
	c.zone = userZone(ctx, a.db, user)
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
	jsonOut(w, 200, map[string]any{"enabled": enabled && c.enabled, "interval_minutes": c.interval.Minutes(), "active_bots_eligible": bots, "schedule_mode": "nightly", "nightly_hour": c.hour, "timezone": c.zone.String()})
}
func (a *app) validMemoryUpkeep(ctx context.Context, q querier, call callContext) bool {
	return call.Permission == "memory_upkeep" && call.Turn != "" && memoryUpkeepConfig().enabled && exists(ctx, q, `SELECT 1 FROM memory_upkeep_state l
		JOIN users u ON u.id=l.user_id JOIN bots b ON (b.user_id,b.id)=(l.user_id,l.bot_id)
		WHERE l.user_id=$1 AND l.bot_id=$2 AND l.turn_id=$3 AND l.expires_at>clock_timestamp()
		AND u.subject=$4 AND u.memory_upkeep_enabled AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, call.Actor.UserID, call.Bot, call.Turn, call.Actor.Subject)
}

// Only input admitted by the workbench handler can be a source. Pair assistant
// replies with that input: a background reply in a mixed session stays excluded.
const upkeepSource = ` FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
	JOIN session_messages origin ON origin.session_id=s.id AND origin.id=CASE WHEN m.role='user' THEN m.id ELSE m.reply_to_message_id END
	WHERE s.user_id=$1 AND s.bot_id=$2 AND ` + workbenchSession + ` AND s.deleting_at IS NULL
	AND NOT EXISTS(SELECT FROM session_messages a WHERE a.session_id=s.id AND a.turn_id=origin.turn_id AND (a.status='failed' OR a.queue_input ? 'device_handoff'))
	AND (s.active_turn_id IS NULL OR origin.turn_id IS DISTINCT FROM s.active_turn_id)
	AND NOT (origin.queue_input ? 'sensitive') AND NOT (m.queue_input ? 'upkeep_consumed')
	AND ` + ownerInput + ` AND origin.status='sent' AND origin.history_audience='' AND m.history_audience='' AND m.role IN ('user','assistant') AND m.status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(m.session_id,m.id)) AND NOT m.interrupted
	AND NOT m.webhook_origin AND m.created_at>coalesce($3::timestamptz,'-infinity')`

func clipMemoryBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
func (a *app) upkeepText(s string) string {
	return a.memoryRuntimeText(s, "")
}
func (a *app) upkeepExcerpt(ctx context.Context, q querier, user, bot string, after *time.Time, budget int) (string, *time.Time) {
	page := a.upkeepExcerptSources(ctx, q, user, bot, after, budget, a.sourceMask(ctx, q, user))
	return page.text, page.mark
}

type upkeepPage struct {
	text, session string
	sessions      map[string]bool
	mark          *time.Time
	more          bool
	// Only a split timestamp group needs a finer cursor. Negative offsets
	// denote fully consumed rows in that group, zero starts a fresh row.
	offsets map[string]int
}

func (a *app) upkeepExcerptSources(ctx context.Context, q querier, user, bot string, after *time.Time, budget int, mask sourceMask) upkeepPage {
	var messages []struct {
		ID, Role, Content string
		SessionID         string    `json:"session_id"`
		OwnerAt           time.Time `json:"owner_at"`
		At                time.Time
		Consumed          int
	}
	must(json.Unmarshal(many(ctx, q, `SELECT m.id,m.role,m.content,m.session_id,origin.created_at AS owner_at,m.created_at AS at,
 coalesce((m.queue_input->>'upkeep_offset')::integer,0) AS consumed`+upkeepSource+`
 ORDER BY m.created_at,m.id LIMIT 97`, user, bot, after), &messages))
	page := upkeepPage{sessions: map[string]bool{}, mark: after}
	var b strings.Builder
	var latestOwner time.Time
	group := map[string]int{}
	for i, m := range messages {
		if i == 96 {
			page.more = true
			break
		}
		prefix := m.SessionID + " · " + m.Role + " · "
		content := a.upkeepText(mask.text(m.Content))
		offset := m.Consumed
		if offset > 0 && (offset >= len(content) || !utf8.RuneStart(content[offset])) {
			offset = 0
		}
		remaining := budget - b.Len() - len(prefix) - 1
		// Prefer whole messages. Split only an oversized first row, always
		// on a UTF-8 boundary and only commit its offset after model success.
		if remaining < 4 || i > 0 && len(content)-offset > remaining {
			page.more = true
			break
		}
		part := clipMemoryBytes(content[offset:], remaining)
		b.WriteString(prefix + part + "\n")
		page.sessions[m.SessionID] = true
		if !m.OwnerAt.Before(latestOwner) {
			latestOwner, page.session = m.OwnerAt, m.SessionID
		}
		if end := offset + len(part); end < len(content) {
			group[m.ID] = end
			page.more = true
			break
		}
		if i+1 < len(messages) && messages[i+1].At.Equal(m.At) {
			group[m.ID] = -1
		} else {
			page.mark = &messages[i].At
			clear(group)
		}
	}
	page.text, page.offsets = b.String(), group
	return page
}

// Task events supply a stable close cursor. The current item owns the text;
// an older epoch, an external intake or a reopened task cannot supply evidence.
func (a *app) upkeepClosures(ctx context.Context, q *sql.Tx, user, bot string, after int64, mask sourceMask) (string, int64) {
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
	var b strings.Builder
	for rows.Next() {
		var seq int64
		var code, status, title, summary string
		must(rows.Scan(&seq, &code, &status, &title, &summary))
		line := string(mustJSON([]string{code, status, clipMemoryBytes(a.upkeepText(a.receiptSafeText(mask.text(title))), 192), clipMemoryBytes(a.upkeepText(a.receiptSafeText(mask.text(summary))), 512)})) + "\n"
		if b.Len()+len(line) > 4096 {
			break
		}
		b.WriteString(line)
		after = seq
	}
	must(rows.Err())
	return b.String(), after
}
