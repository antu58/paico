package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/antu58/paico/server/internal/region"
)

type scheduleLimits struct {
	MaxActive        int `json:"max_active"`
	MinIntervalHours int `json:"min_interval_hours"`
}

type scheduleConfig struct {
	scheduleLimits
	global, perUser, jitter int
}

func scheduleEnv(key string, fallback, minimum, maximum int) int {
	n, err := strconv.Atoi(env(key, strconv.Itoa(fallback)))
	if err != nil || n < minimum || n > maximum {
		panic("invalid " + key)
	}
	return n
}

func loadScheduleConfig() scheduleConfig {
	return scheduleConfig{
		scheduleLimits: scheduleLimits{
			MaxActive:        scheduleEnv("SKIFF_MAX_ACTIVE_SCHEDULES", 20, 1, 10000),
			MinIntervalHours: scheduleEnv("SKIFF_MIN_SCHEDULE_INTERVAL_HOURS", 12, 1, 8760),
		},
		global:  scheduleEnv("SKIFF_SCHEDULE_GLOBAL_CONCURRENCY", 4, 1, 100),
		perUser: scheduleEnv("SKIFF_SCHEDULE_USER_CONCURRENCY", 2, 1, 100),
		jitter:  scheduleEnv("SKIFF_SCHEDULE_JITTER_SECONDS", 30, 0, 3600),
	}
}

type scheduledTask struct {
	TaskID              string     `json:"task_id"`
	RuleRevision        int64      `json:"rule_revision"`
	UserID              string     `json:"user_id"`
	ID                  string     `json:"id"`
	CreatorBotID        *string    `json:"creator_bot_id"`
	CreatorBotName      string     `json:"creator_bot_name"`
	ExecutorBotID       string     `json:"executor_bot_id"`
	ExecutorBotName     string     `json:"executor_bot_name"`
	SessionID           *string    `json:"session_id"`
	Kind                string     `json:"schedule_kind"`
	Cron                string     `json:"cron_expr"`
	Interval            int64      `json:"interval_seconds"`
	Timezone            string     `json:"timezone"`
	RunAt               *time.Time `json:"run_at"`
	Content             string     `json:"content"`
	Enabled             bool       `json:"enabled"`
	Status              string     `json:"status"`
	NextRunAt           *time.Time `json:"next_run_at"`
	LastRunAt           *time.Time `json:"last_run_at"`
	LastRunStatus       string     `json:"last_run_status"`
	LastError           string     `json:"last_error"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	RunningAt           *time.Time `json:"running_at"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

const scheduleColumns = `s.task_id,s.rule_revision,s.id,s.user_id,s.creator_bot_id,
	COALESCE(cb.name,s.creator_bot_name) AS creator_bot_name,s.executor_bot_id,
	COALESCE(eb.name,s.executor_bot_name) AS executor_bot_name,s.session_id,s.schedule_kind,
	s.cron_expr,s.interval_seconds,s.timezone,s.run_at,s.content,s.enabled,s.status,s.next_run_at,
	s.last_run_at,s.last_run_status,s.last_error,s.consecutive_failures,s.running_at,s.created_at,s.updated_at`
const scheduleSelect = `SELECT ` + scheduleColumns + ` FROM scheduled_tasks s
	LEFT JOIN bots cb ON (cb.user_id,cb.id)=(s.user_id,s.creator_bot_id) AND cb.deleted_at IS NULL
	LEFT JOIN bots eb ON (eb.user_id,eb.id)=(s.user_id,s.executor_bot_id) AND eb.deleted_at IS NULL
	WHERE s.user_id=$1`

func schedulesFor(ctx context.Context, q querier, user, executor string, completed bool) json.RawMessage {
	return many(ctx, q, scheduleSelect+` AND ($2='' OR s.executor_bot_id=$2)
		AND ($3 OR s.status<>'completed') ORDER BY s.updated_at DESC,s.id`, user, executor, completed)
}

func scheduleFor(ctx context.Context, q querier, user, key string) scheduledTask {
	var s scheduledTask
	must(json.Unmarshal(one(ctx, q, scheduleSelect+" AND s.id=$2", user, key), &s))
	return s
}

func lockSchedule(ctx context.Context, t *sql.Tx, user, key string) scheduledTask {
	var s scheduledTask
	must(json.Unmarshal(one(ctx, t, `SELECT * FROM scheduled_tasks WHERE user_id=$1 AND id=$2 FOR UPDATE`, user, key), &s))
	return s
}

func scheduleString(i input, key string, target *string) {
	if raw, ok := i[key]; ok {
		require(string(raw) != "null" && json.Unmarshal(raw, target) == nil, 400, "invalid "+key)
		*target = strings.TrimSpace(*target)
	}
}

func scheduleBool(i input, key string, fallback bool) bool {
	if raw, ok := i[key]; ok {
		require(string(raw) != "null" && json.Unmarshal(raw, &fallback) == nil, 400, "invalid "+key)
	}
	return fallback
}

// Only relevant fields are retained when switching schedule type.
func applyScheduleInput(s *scheduledTask, i input) {
	oldKind := s.Kind
	scheduleString(i, "schedule_kind", &s.Kind)
	if oldKind != s.Kind {
		s.Cron, s.Interval, s.RunAt = "", 0, nil
	}
	scheduleString(i, "cron_expr", &s.Cron)
	scheduleString(i, "timezone", &s.Timezone)
	scheduleString(i, "content", &s.Content)
	if _, ok := i["interval_seconds"]; ok {
		s.Interval = i.integer("interval_seconds")
	}
	if raw, ok := i["run_at"]; ok {
		require(json.Unmarshal(raw, &s.RunAt) == nil, 400, "invalid run_at (expected RFC3339)")
	}
	switch s.Kind {
	case "cron":
		s.Interval, s.RunAt = 0, nil
	case "interval":
		s.Cron, s.RunAt = "", nil
	case "once":
		s.Cron, s.Interval = "", 0
	default:
		fail(400, "invalid schedule_kind")
	}
}

func validateSchedule(s scheduledTask, config scheduleConfig, now time.Time, validateOnce bool) {
	require(len([]rune(s.Content)) > 0 && len([]rune(s.Content)) <= 4000, 400, "content must contain 1–4000 characters")
	loc, ok := region.Zone(s.Timezone)
	require(ok, 400, "INVALID_TIMEZONE: invalid IANA timezone")
	minInterval := time.Duration(config.MinIntervalHours) * time.Hour
	intervalError := fmt.Sprintf("SCHEDULE_INTERVAL_TOO_SHORT: 重复定时任务相邻两次执行间隔不能少于 %d 小时", config.MinIntervalHours)
	switch s.Kind {
	case "interval":
		require(s.Interval >= int64(minInterval/time.Second), 400, intervalError)
		require(s.Interval <= int64((1<<63-1)/time.Second)-int64(config.jitter), 400, "interval_seconds too large")
	case "cron":
		cron, err := parseScheduleCron(s.Cron)
		require(err == nil, 400, "invalid five-field cron expression")
		prev, err := cron.next(now, loc)
		require(err == nil, 400, "cron has no future occurrence")
		for n := 0; n < 64 || prev.Before(now.AddDate(1, 0, 0)); n++ {
			next, err := cron.next(prev, loc)
			require(err == nil, 400, "cron has no future occurrence")
			require(next.Sub(prev) >= minInterval, 400, intervalError)
			prev = next
		}
	case "once":
		require(s.RunAt != nil, 400, "run_at required")
		if validateOnce {
			require(s.RunAt.After(now), 400, "SCHEDULE_TIME_IN_PAST: 单次定时任务的执行时间必须晚于当前时间")
		}
	}
}

func (c scheduleConfig) next(s scheduledTask, now time.Time) *time.Time {
	var next time.Time
	switch s.Kind {
	case "once":
		return s.RunAt
	case "interval":
		next = now.Add(time.Duration(s.Interval) * time.Second)
	case "cron":
		cron, err := parseScheduleCron(s.Cron)
		must(err)
		loc, err := time.LoadLocation(s.Timezone)
		must(err)
		next, err = cron.next(now, loc)
		must(err)
	}
	if c.jitter > 0 {
		next = next.Add(time.Duration(rand.IntN(c.jitter+1)) * time.Second)
	}
	return &next
}

func scheduleActiveLimit(ctx context.Context, t *sql.Tx, user string, limits scheduleLimits) {
	var count int
	must(t.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE user_id=$1 AND enabled AND status='active'`, user).Scan(&count))
	require(count < limits.MaxActive, 409, fmt.Sprintf("SCHEDULE_LIMIT_REACHED: 最多同时启用 %d 个活跃定时任务，请先停用或删除不需要的任务后再创建", limits.MaxActive))
}

func scheduleFields(i input, allowed ...string) {
	for k := range i {
		ok := false
		for _, key := range allowed {
			ok = ok || k == key
		}
		require(ok, 400, "unsupported schedule field: "+k)
	}
}

func (a *app) createSchedule(ctx context.Context, p actor, creator string, i input) scheduledTask {
	// The creator is always taken from the authenticated turn, never the tool arguments.
	scheduleFields(i, "executor_bot_id", "executor_bot_name", "schedule_kind", "cron_expr", "interval_seconds", "timezone", "run_at", "content")
	d := a.scheduler()
	s := scheduledTask{ID: id(), UserID: p.UserID, CreatorBotID: &creator, Enabled: true, Status: "active"}
	scheduleString(i, "executor_bot_id", &s.ExecutorBotID)
	applyScheduleInput(&s, i)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if i["timezone"] == nil {
			s.Timezone = userZone(ctx, t, p.UserID).String()
		}
		validateSchedule(s, d.config, d.now(), true)
		recheckWorkspaceTurn(ctx, t)
		require(a.owner(ctx, t, p), 403, "owner conversation required")
		must(t.QueryRowContext(ctx, `SELECT name FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, creator).Scan(&s.CreatorBotName))
		var name string
		scheduleString(i, "executor_bot_name", &name)
		if s.ExecutorBotID == "" && name != "" {
			var matches int
			must(t.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(id),'') FROM bots WHERE user_id=$1 AND name=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, name).Scan(&matches, &s.ExecutorBotID))
			require(matches == 1, 400, "executor_pai_name must identify exactly one Pai; use pais.list")
		}
		if s.ExecutorBotID == "" {
			s.ExecutorBotID = creator
		}
		safeID(s.ExecutorBotID)
		require(exists(ctx, t, `SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, s.ExecutorBotID), 403, "executor Pai access denied")
		must(t.QueryRowContext(ctx, `SELECT name FROM bots WHERE user_id=$1 AND id=$2`, p.UserID, s.ExecutorBotID).Scan(&s.ExecutorBotName))
		if call, ok := ctx.Value(workspaceCallContextKey{}).(callContext); ok && s.ExecutorBotID == creator && call.Session != "" &&
			exists(ctx, t, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND deleting_at IS NULL", p.UserID, creator, call.Session) {
			s.SessionID = &call.Session
		}
		scheduleActiveLimit(ctx, t, p.UserID, d.config.scheduleLimits)
		now := d.now()
		if s.Kind == "once" {
			validateSchedule(s, d.config, now, true)
		}
		s.NextRunAt = d.config.next(s, now)
		if s.SessionID == nil {
			session := a.createBackgroundChatSession(ctx, t, p, s.ExecutorBotID, textPreview(s.Content, 60))
			s.SessionID = &session
		}
		s.TaskID = a.insertTask(ctx, t, p.UserID, "", s.ExecutorBotID, *s.SessionID, "doing", input{"title": mustJSON(textPreview(s.Content, 120))})
		exec(ctx, t, `INSERT INTO scheduled_tasks(task_id,user_id,id,creator_bot_id,creator_bot_name,executor_bot_id,executor_bot_name,schedule_kind,cron_expr,interval_seconds,timezone,run_at,content,next_run_at,session_id)
			VALUES($15,$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, p.UserID, s.ID, creator, s.CreatorBotName, s.ExecutorBotID, s.ExecutorBotName, s.Kind, s.Cron, s.Interval, s.Timezone, s.RunAt, s.Content, s.NextRunAt, s.SessionID, s.TaskID)
		s = scheduleFor(ctx, t, p.UserID, s.ID)
	})
	d.signal()
	return s
}

func (a *app) updateSchedule(ctx context.Context, p actor, key string, i input) scheduledTask {
	scheduleFields(i, "enabled", "content", "schedule_kind", "cron_expr", "interval_seconds", "run_at", "timezone")
	require(len(i) > 0, 400, "no schedule fields")
	d := a.scheduler()
	var s scheduledTask
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(a.owner(ctx, t, p), 403, "owner required")
		s = lockSchedule(ctx, t, p.UserID, key)
		old := s
		applyScheduleInput(&s, i)
		enabled := scheduleBool(i, "enabled", s.Enabled)
		timingChanged := old.Kind != s.Kind || old.Cron != s.Cron || old.Interval != s.Interval || old.Timezone != s.Timezone || !sameScheduleTime(old.RunAt, s.RunAt)
		enabling := enabled && (!old.Enabled || old.Status != "active")
		if timingChanged || enabling {
			require(s.RunningAt == nil && !exists(ctx, t, `SELECT 1 FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, p.UserID, key), 409, "SCHEDULE_ALREADY_RUNNING: 定时任务正在执行或等待执行")
		}
		now := d.now()
		validateSchedule(s, d.config, now, timingChanged || enabling)
		if timingChanged || enabling {
			s.ConsecutiveFailures = 0
		}
		if enabling {
			requireScheduleTarget(ctx, t, s)
			scheduleActiveLimit(ctx, t, p.UserID, d.config.scheduleLimits)
			s.ConsecutiveFailures = 0
			s.LastError = ""
		}
		s.Enabled = enabled
		if enabled {
			s.Status = "active"
			if timingChanged || enabling {
				s.NextRunAt = d.config.next(s, now)
			}
		} else {
			s.NextRunAt = nil
			if old.Status != "completed" || timingChanged {
				s.Status = "paused"
			}
			// A manual occurrence already admitted to the card queue is independent.
			exec(ctx, t, `DELETE FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, p.UserID, key)
		}
		withdrawQueuedSchedules(ctx, t, p.UserID, "", key)
		exec(ctx, t, `UPDATE scheduled_tasks SET rule_revision=rule_revision+1,schedule_kind=$3,cron_expr=$4,interval_seconds=$5,timezone=$6,run_at=$7,content=$8,
			enabled=$9,status=$10,next_run_at=$11,consecutive_failures=$12,last_error=$13,updated_at=now() WHERE user_id=$1 AND id=$2`,
			p.UserID, key, s.Kind, s.Cron, s.Interval, s.Timezone, s.RunAt, s.Content, s.Enabled, s.Status, s.NextRunAt, s.ConsecutiveFailures, s.LastError)
		s = scheduleFor(ctx, t, p.UserID, key)
	})
	d.signal()
	return s
}

func sameScheduleTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

func resolveScheduleNotifications(ctx context.Context, t *sql.Tx, user, key string) {
	exec(ctx, t, `WITH resolved AS (
		UPDATE user_notifications SET status='resolved',resolved_at=now(),updated_at=now()
		WHERE user_id=$1 AND resource_type='schedule' AND resource_id=$2 AND kind='schedule.failed' AND status='pending' RETURNING *
	) INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
	SELECT 'notification.updated',user_id,'notification',id,to_jsonb(resolved) FROM resolved`, user, key)
}

func (a *app) deleteSchedule(ctx context.Context, p actor, key string) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		notificationLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "owner required")
		withdrawQueuedSchedules(ctx, t, p.UserID, "", key)
		changed(ctx, t, `DELETE FROM scheduled_tasks WHERE user_id=$1 AND id=$2`, p.UserID, key)
		resolveScheduleNotifications(ctx, t, p.UserID, key)
	})
}

func (a *app) listSchedules(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, map[string]any{"schedules": schedulesFor(r.Context(), a.db, who(r).UserID, "", true), "limits": a.scheduler().config.scheduleLimits})
}
func (a *app) patchScheduleHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.updateSchedule(r.Context(), who(r), safeID(r.PathValue("id")), readInput(w, r)))
}
func (a *app) deleteScheduleHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	a.deleteSchedule(r.Context(), who(r), safeID(r.PathValue("id")))
	w.WriteHeader(204)
}
func (a *app) runScheduleHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, key := r.Context(), who(r), safeID(r.PathValue("id"))
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.requestScheduleRun(ctx, t, p.UserID, key, false)
	})
	a.scheduler().signal()
	jsonOut(w, 202, map[string]string{"status": "accepted", "schedule_id": key})
}

func requireScheduleTarget(ctx context.Context, t *sql.Tx, s scheduledTask) {
	require(s.SessionID != nil && exists(ctx, t, `SELECT FROM items i JOIN bot_sessions b ON b.user_id=i.user_id AND b.id=$3 AND b.bot_id=i.bot_id
 WHERE i.user_id=$1 AND i.id=$2 AND i.status NOT IN ('canceled','done') AND b.deleting_at IS NULL`, s.UserID, s.TaskID, s.SessionID), 409, "schedule task unavailable")
}

// A retry reserves an active slot at acceptance, not after execution, so the
// quota cannot be exceeded by another creation during the retry.
func (a *app) requestScheduleRun(ctx context.Context, t *sql.Tx, user, key string, retry bool) {
	require(activeUser(ctx, t, user), 403, "user access revoked")
	s := lockSchedule(ctx, t, user, key)
	requireScheduleTarget(ctx, t, s)
	require(s.RunningAt == nil && !exists(ctx, t, `SELECT 1 FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, user, key), 409, "SCHEDULE_ALREADY_RUNNING: 定时任务正在执行或等待执行")
	retry = retry || s.ConsecutiveFailures >= 3
	if retry && s.Kind != "once" && !s.Enabled {
		scheduleActiveLimit(ctx, t, user, a.scheduler().config.scheduleLimits)
		exec(ctx, t, `UPDATE scheduled_tasks SET enabled=true,status='active',next_run_at=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, user, key, a.scheduler().config.next(s, a.scheduler().now()))
	}
	exec(ctx, t, `INSERT INTO schedule_run_requests(user_id,schedule_id,retry,requested_at) VALUES($1,$2,$3,$4)`, user, key, retry, a.scheduler().now())
}

// The card cancellation trigger releases running_at. Never touch a running
// turn, a parked parent, a device, or an admitted manual run on rule pause.
func withdrawQueuedSchedules(ctx context.Context, t *sql.Tx, user, task, rule string) {
	exec(ctx, t, `UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND from_kind='schedule' AND status='pending'
	AND (task_id=$2 OR (schedule_id=$3 AND scheduled_for_utc IS NOT NULL))`, user, task, rule)
}

// running_at is the occurrence identity, not a concurrency slot. Pre-upgrade
// rows used the statement timestamp immediately after the card insert.
const currentOccurrence = `(r.user_id,r.id,r.task_id,r.executor_bot_id,r.session_id)=(root.user_id,root.schedule_id,root.task_id,root.to_bot_id,root.target_session_id)
 AND r.running_at>=root.created_at AND NOT EXISTS(SELECT FROM task_cards newer WHERE newer.user_id=root.user_id AND newer.schedule_id=root.schedule_id AND newer.created_seq>root.created_seq)
 AND (root.scheduled_for_utc IS NOT NULL OR root.idempotency_key IS NOT NULL)`

const readyOccurrence = `(q.from_kind<>'schedule' OR EXISTS(SELECT FROM task_cards root
 JOIN scheduled_tasks r ON ` + currentOccurrence + `
 JOIN items i ON (i.user_id,i.id,i.epoch)=(root.user_id,root.task_id,root.task_epoch)
 WHERE root.user_id=q.user_id AND root.id=q.id AND i.status NOT IN ('done','canceled')
 AND (root.scheduled_for_utc IS NULL OR (r.enabled AND r.status='active' AND r.rule_revision=root.rule_revision))))`

// Schedules produce cards; they do not execute model turns.
type scheduleDispatcher struct {
	app    *app
	config scheduleConfig
	now    func() time.Time

	wake chan struct{}
}

func (a *app) scheduler() *scheduleDispatcher {
	a.scheduleOnce.Do(func() {
		d := &scheduleDispatcher{app: a, config: loadScheduleConfig(), now: time.Now, wake: make(chan struct{}, 1)}
		a.scheduleQueue = d
	})
	return a.scheduleQueue
}
func (d *scheduleDispatcher) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

type scheduleCandidate struct {
	UserID  string `json:"user_id"`
	ID      string `json:"id"`
	Running bool   `json:"running"`
}
type scheduleJob struct {
	task scheduledTask
	card string
}

func (d *scheduleDispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		func() {
			defer func() {
				if v := recover(); v != nil && ctx.Err() == nil {
					log.Printf("schedule scan failed: %T", v)
				}
			}()
			var candidates []scheduleCandidate
			must(json.Unmarshal(many(ctx, d.app.db, `SELECT s.user_id,s.id,s.running_at IS NOT NULL AS running
            FROM scheduled_tasks s JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
            LEFT JOIN schedule_run_requests q ON (q.user_id,q.schedule_id)=(s.user_id,s.id)
            WHERE (s.enabled AND s.status='active' AND s.next_run_at<=$1) OR q.requested_at<=$1
            ORDER BY coalesce(q.requested_at,s.next_run_at),s.id LIMIT 1000`, d.now()), &candidates))
			for _, c := range candidates {
				d.claim(ctx, c, true)
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-d.wake:
		}
	}
}

func (d *scheduleDispatcher) claim(ctx context.Context, c scheduleCandidate, capacity bool) *scheduleJob {
	var job *scheduleJob
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, c.UserID)
		if !activeUser(ctx, t, c.UserID) || !exists(ctx, t, `SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2`, c.UserID, c.ID) {
			return
		}
		s := lockSchedule(ctx, t, c.UserID, c.ID)
		now := d.now()
		due := s.Enabled && s.Status == "active" && s.NextRunAt != nil && !s.NextRunAt.After(now)
		if s.RunningAt != nil {
			if due {
				var next *time.Time
				if s.Kind != "once" {
					next = d.config.next(s, now)
				}
				exec(ctx, t, `UPDATE scheduled_tasks SET last_run_status='skipped_overlap',next_run_at=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, next)
			}
			return
		}
		if s.SessionID == nil || !exists(ctx, t, `SELECT FROM items i JOIN bot_sessions b ON b.id=$3 AND b.user_id=i.user_id AND b.bot_id=i.bot_id AND b.deleting_at IS NULL
          WHERE i.user_id=$1 AND i.id=$2 AND i.status NOT IN ('canceled','done')`, s.UserID, s.TaskID, s.SessionID) {
			exec(ctx, t, "UPDATE scheduled_tasks SET enabled=false,status='paused',next_run_at=NULL WHERE user_id=$1 AND id=$2", s.UserID, s.ID)
			exec(ctx, t, "DELETE FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2", s.UserID, s.ID)
			return
		}
		if !capacity {
			return
		}
		var request string
		var retry bool
		var requestedAt time.Time
		err := t.QueryRowContext(ctx, `SELECT request_id,retry,requested_at FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, s.UserID, s.ID).Scan(&request, &retry, &requestedAt)
		if err != sql.ErrNoRows {
			must(err)
		}
		if (err == sql.ErrNoRows && !due) || (err == nil && requestedAt.After(now)) {
			return
		}
		next := s.NextRunAt
		if due || (retry && s.Enabled && next == nil) {
			if s.Kind == "once" {
				next = nil
			} else {
				next = d.config.next(s, now)
			}
		}
		var occurrence *time.Time
		if request == "" {
			occurrence = s.NextRunAt
		}
		card := id()
		changed(ctx, t, `INSERT INTO task_cards(user_id,id,root_id,task_id,purpose,from_kind,origin,to_bot_id,target_session_id,description,need_callback,schedule_id,rule_revision,scheduled_for_utc,idempotency_key)
            VALUES($1,$2,$2,$3,'schedule','schedule','schedule',$4,$5,$6,false,$7,$8,$9,nullif($10,''))`, s.UserID, card, s.TaskID, s.ExecutorBotID, s.SessionID, s.Content, s.ID, s.RuleRevision, occurrence, request)
		changed(ctx, t, `UPDATE scheduled_tasks SET running_at=(SELECT created_at FROM task_cards WHERE user_id=$1 AND id=$4),last_run_at=statement_timestamp(),last_run_status='running',next_run_at=$3,updated_at=now()
            WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, next, card)
		exec(ctx, t, `DELETE FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, s.UserID, s.ID)
		job = &scheduleJob{task: s, card: card}
	})
	if job != nil {
		d.app.collaborationDispatcher().signal()
	}
	return job
}

func scheduleFailureOperation(s scheduledTask) asyncOperation {
	return asyncOperation{kind: "schedule.failed", resourceType: "schedule", resourceID: s.ID, resourceName: textPreview(s.Content, 60), retryAction: "schedule.run", retryPayload: map[string]string{"schedule_id": s.ID}}
}

func settleScheduledCard(ctx context.Context, t *sql.Tx, user, key, outcome, summary string, login bool) {
	if !exists(ctx, t, "SELECT FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND running_at IS NOT NULL", user, key) {
		return
	}
	notificationLock(ctx, t, user)
	s := lockSchedule(ctx, t, user, key)
	op := scheduleFailureOperation(s)
	last := "failed"
	switch outcome {
	case "done":
		last = "succeeded"
		summary = ""
		s.ConsecutiveFailures = 0
		if s.Kind == "once" {
			s.Status = "completed"
			s.Enabled = false
			s.NextRunAt = nil
		}
		if op.pendingID(ctx, t, user) != "" {
			op.complete(ctx, t, user)
		}
	case "canceled":
		if s.Kind == "once" {
			s.Enabled = false
			s.NextRunAt = nil
			s.Status = "paused"
		}
		summary = localized(userLanguage(ctx, t, user), "本次运行已停止", "Run stopped")
	default:
		s.ConsecutiveFailures++
		if login || s.Kind == "once" || s.ConsecutiveFailures >= 3 {
			s.Status = "paused"
			s.Enabled = false
			s.NextRunAt = nil
			op.recordFailure(ctx, t, user, asyncFailure{"SCHEDULE_RUN_FAILED", "定时任务执行失败：" + summary, "Scheduled task failed: " + systemMessage(region.English, summary)})
		}
	}
	exec(ctx, t, `UPDATE scheduled_tasks SET running_at=NULL,last_run_status=$3,last_error=$4,consecutive_failures=$5,status=$6,enabled=$7,next_run_at=$8,updated_at=now() WHERE user_id=$1 AND id=$2`, user, key, last, summary, s.ConsecutiveFailures, s.Status, s.Enabled, s.NextRunAt)
}
