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
	"sync"
	"time"

	"github.com/antu58/paico/server/internal/region"
	"github.com/lib/pq"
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
	taskCode            string     // execution-only; never persisted on the recurring rule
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

const scheduleColumns = `s.id,s.user_id,s.creator_bot_id,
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
		exec(ctx, t, `INSERT INTO scheduled_tasks(user_id,id,creator_bot_id,creator_bot_name,executor_bot_id,executor_bot_name,schedule_kind,cron_expr,interval_seconds,timezone,run_at,content,next_run_at,session_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, p.UserID, s.ID, creator, s.CreatorBotName, s.ExecutorBotID, s.ExecutorBotName, s.Kind, s.Cron, s.Interval, s.Timezone, s.RunAt, s.Content, s.NextRunAt, s.SessionID)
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
			// A pause cancels queued manual work, but not an executing turn.
			exec(ctx, t, `DELETE FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, p.UserID, key)
		}
		exec(ctx, t, `UPDATE scheduled_tasks SET schedule_kind=$3,cron_expr=$4,interval_seconds=$5,timezone=$6,run_at=$7,content=$8,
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

// A retry reserves an active slot at acceptance, not after execution, so the
// quota cannot be exceeded by another creation during the retry.
func (a *app) requestScheduleRun(ctx context.Context, t *sql.Tx, user, key string, retry bool) {
	require(activeUser(ctx, t, user), 403, "user access revoked")
	s := lockSchedule(ctx, t, user, key)
	require(s.RunningAt == nil && !exists(ctx, t, `SELECT 1 FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, user, key), 409, "SCHEDULE_ALREADY_RUNNING: 定时任务正在执行或等待执行")
	retry = retry || s.ConsecutiveFailures >= 3
	if retry && s.Kind != "once" && !s.Enabled {
		scheduleActiveLimit(ctx, t, user, a.scheduler().config.scheduleLimits)
		exec(ctx, t, `UPDATE scheduled_tasks SET enabled=true,status='active',next_run_at=NULL,updated_at=now() WHERE user_id=$1 AND id=$2`, user, key)
	}
	exec(ctx, t, `INSERT INTO schedule_run_requests(user_id,schedule_id,retry,requested_at) VALUES($1,$2,$3,$4)`, user, key, retry, a.scheduler().now())
}

// The queue owns its own slots, never a foreground chat admission channel.
// The database stores manual requests and the running marker; no unbounded
// goroutines wait for capacity.
type scheduleDispatcher struct {
	app     *app
	config  scheduleConfig
	now     func() time.Time
	execute func(context.Context, scheduledTask, actor, string, string, string, string, string, cloudChatTarget, string) (chatModelReply, error)
	wake    chan struct{}
}

func (a *app) scheduler() *scheduleDispatcher {
	a.scheduleOnce.Do(func() {
		d := &scheduleDispatcher{app: a, config: loadScheduleConfig(), now: time.Now, wake: make(chan struct{}, 1)}
		d.execute = a.executeScheduledModel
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
	task     scheduledTask
	retry    bool
	previous scheduleOccurrence
}

func scheduleTurn(s scheduledTask) string {
	return digest(s.UserID + ":" + s.ID + ":" + s.RunningAt.UTC().Format(time.RFC3339Nano))[:32]
}

// Only touch the task recorded for this occurrence, not other work in the same session.
func interruptedSchedule(ctx context.Context, t *sql.Tx, user, turn string) {
	exec(ctx, t, `UPDATE items i SET status='needs-you' FROM session_messages m
	WHERE i.user_id=$1 AND i.status='doing' AND i.session_id=m.session_id AND m.turn_id=$2 AND m.role='user'
	AND m.queue_input->'source'->>'kind'='schedule' AND i.id=m.queue_input->'source'->>'task_id'`, user, turn)
}

func (a *app) recoverRunningSchedules(ctx context.Context) {
	d := a.scheduler()
	var candidates []scheduleCandidate
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id,id FROM scheduled_tasks WHERE running_at IS NOT NULL`), &candidates))
	for _, c := range candidates {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, c.UserID)
			s := lockSchedule(ctx, t, c.UserID, c.ID)
			if s.RunningAt == nil {
				return
			}
			interruptedSchedule(ctx, t, s.UserID, scheduleTurn(s))
			if s.Kind == "once" {
				if _, safe := retryOccurrence(ctx, t, s, s.RunningAt); !safe || s.ConsecutiveFailures >= 2 {
					pauseOccurrence(ctx, t, s)
					return
				}
				exec(ctx, t, "UPDATE scheduled_tasks SET consecutive_failures=consecutive_failures+1,last_run_at=running_at WHERE user_id=$1 AND id=$2", s.UserID, s.ID)
			}
			next := s.NextRunAt
			if s.Enabled && next == nil {
				if s.Kind == "once" {
					n := d.now()
					next = &n
				} else {
					next = d.config.next(s, d.now())
				}
			}
			exec(ctx, t, `UPDATE scheduled_tasks SET running_at=NULL,last_run_status='failed',last_error=$4,
				next_run_at=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, c.UserID, c.ID, next, localized(userLanguage(ctx, t, c.UserID), "执行中断，请重试", "Execution interrupted. Try again."))
		})
	}
}

func (d *scheduleDispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	finished := make(chan string, d.config.global)
	users := map[string]int{}
	total := 0
	var workers sync.WaitGroup
	defer workers.Wait()
	for ctx.Err() == nil {
		// A transient SQL error must not kill the scheduler.
		func() {
			defer func() {
				if v := recover(); v != nil {
					log.Printf("schedule scan failed: %T", v)
				}
			}()
			saturated := []string{}
			for user, n := range users {
				if n >= d.config.perUser {
					saturated = append(saturated, user)
				}
			}
			var candidates []scheduleCandidate
			must(json.Unmarshal(many(ctx, d.app.db, `SELECT s.user_id,s.id,s.running_at IS NOT NULL AS running FROM scheduled_tasks s JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL LEFT JOIN schedule_run_requests q
				ON (q.user_id,q.schedule_id)=(s.user_id,s.id)
				WHERE (s.enabled AND s.status='active' AND s.next_run_at<=$1 AND s.running_at IS NOT NULL)
				OR ($2 AND s.running_at IS NULL AND NOT(s.user_id=ANY($3::text[]))
					AND (q.schedule_id IS NOT NULL OR (s.enabled AND s.status='active' AND s.next_run_at<=$1))
					AND (q.requested_at IS NULL OR q.requested_at<=$1)
					AND NOT EXISTS (SELECT 1 FROM bot_sessions bs WHERE bs.id=s.session_id AND bs.user_id=s.user_id
					AND bs.bot_id=s.executor_bot_id AND bs.deleting_at IS NULL AND (`+scheduleSessionBusy+`)))
				ORDER BY (s.running_at IS NOT NULL) DESC,COALESCE(q.requested_at,s.next_run_at),s.id LIMIT 1000`, d.now(), total < d.config.global, pq.Array(saturated)), &candidates))
			launched := false
			for _, c := range candidates {
				capacity := total < d.config.global && users[c.UserID] < d.config.perUser
				if !capacity && !c.Running {
					continue
				}
				job := d.claim(ctx, c, capacity)
				if job == nil {
					continue
				}
				total++
				users[c.UserID]++
				launched = true
				workers.Add(1)
				go func(j scheduleJob) {
					defer workers.Done()
					defer func() { finished <- j.task.UserID }()
					d.runJob(ctx, j)
				}(*job)
			}
			// A batch may contain many requests from an account that has
			// just filled its slots. Rescan excluding that account if another
			// global slot remains, rather than waiting for the scan timer.
			if launched && total < d.config.global {
				d.signal()
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-d.wake:
		case user := <-finished:
			total--
			users[user]--
			if users[user] == 0 {
				delete(users, user)
			}
		}
	}
}

const scheduleSessionBusy = `bs.status<>'idle' OR bs.active_turn_id IS NOT NULL OR skiff_session_pending(bs.id)
	OR EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=bs.id AND m.status='queued')`

func scheduleBoundSessionBusy(ctx context.Context, q querier, s scheduledTask) bool {
	return s.SessionID != nil && exists(ctx, q, `SELECT 1 FROM bot_sessions bs WHERE bs.id=$1 AND bs.user_id=$2
		AND bs.bot_id=$3 AND bs.deleting_at IS NULL AND (`+scheduleSessionBusy+`)`, *s.SessionID, s.UserID, s.ExecutorBotID)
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
		if !capacity || scheduleBoundSessionBusy(ctx, t, s) {
			return
		}
		var retry bool
		var requestedAt time.Time
		err := t.QueryRowContext(ctx, `SELECT retry,requested_at FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, s.UserID, s.ID).Scan(&retry, &requestedAt)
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
		var previous scheduleOccurrence
		if s.Kind == "once" && err == sql.ErrNoRows && s.LastRunStatus == "failed" && s.ConsecutiveFailures > 0 {
			var safe bool
			if previous, safe = retryOccurrence(ctx, t, s, s.LastRunAt); !safe {
				pauseOccurrence(ctx, t, s)
				return
			}
		}
		var marker time.Time
		must(t.QueryRowContext(ctx, `UPDATE scheduled_tasks SET running_at=statement_timestamp(),last_run_at=statement_timestamp(),last_run_status='running',next_run_at=$3,updated_at=now()
			WHERE user_id=$1 AND id=$2 RETURNING running_at`, s.UserID, s.ID, next).Scan(&marker))
		if previous.message != "" {
			changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('retry_claim',$2::timestamptz::text) WHERE id=$1`, previous.message, marker)
		}
		exec(ctx, t, `DELETE FROM schedule_run_requests WHERE user_id=$1 AND schedule_id=$2`, s.UserID, s.ID)
		s.RunningAt = &marker
		job = &scheduleJob{task: s, retry: retry, previous: previous}
	})
	return job
}

func (d *scheduleDispatcher) runJob(parent context.Context, j scheduleJob) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	s := j.task
	var p actor
	var session, turn string
	var reason string
	var category modelFailure
	var reply chatModelReply
	succeeded := false
	var deferred bool
	defer func() {
		if deferred {
			return
		}
		if v := recover(); v != nil {
			log.Printf("scheduled turn %s failed: %T", s.ID, v)
			if e, ok := v.(apiError); ok {
				reason = e.message
			} else if e, ok := v.(sessionEngineUnavailable); ok {
				reason = e.Error()
			} else if e, ok := v.(quotaExceeded); ok {
				reason = e.Error()
			} else {
				reason = "Execution could not be completed"
			}
		}
		// The outcome and notification use a new context even after a timeout.
		for {
			if d.persistOutcome(j, p, session, turn, reply, succeeded, reason, category) {
				break
			}
			// Do not release the slot while a durable running marker is
			// stranded by a transient database outage. On shutdown startup
			// recovery handles any remaining claims.
			select {
			case <-parent.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	var name, persona, messageID string
	var target cloudChatTarget
	var externalID string
	var targetErr error
	d.app.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, s.UserID)
		// The account lock and stable message key fence both concurrent and late replays.
		claimTurn := scheduleTurn(s)
		messageID = digest("schedule:" + claimTurn)[:32]
		if !activeUser(ctx, t, s.UserID) || !exists(ctx, t, `SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND running_at=$3`, s.UserID, s.ID, s.RunningAt) ||
			exists(ctx, t, "SELECT FROM session_messages WHERE id=$1", messageID) {
			onTransactionCommit(t, func() { deferred = true })
			return
		}
		if j.previous.id != "" {
			previous, safe := retryOccurrence(ctx, t, s, s.LastRunAt)
			if !safe || previous != j.previous {
				pauseOccurrence(ctx, t, s)
				onTransactionCommit(t, func() { deferred = true })
				return
			}
		}
		must(t.QueryRowContext(ctx, `SELECT subject FROM users WHERE id=$1`, s.UserID).Scan(&p.Subject))
		p.UserID, p.Expires = s.UserID, time.Now().Add(11*time.Minute)
		must(t.QueryRowContext(ctx, `SELECT name,persona FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, s.UserID, s.ExecutorBotID).Scan(&name, &persona))
		if s.SessionID != nil && exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND deleting_at IS NULL`, s.UserID, s.ExecutorBotID, *s.SessionID) {
			session = *s.SessionID
		}
		if session != "" && scheduleBoundSessionBusy(ctx, t, s) {
			// A foreground turn won the gap between claim and execution.
			// Restore the pending delivery durably and release the slot now.
			current := lockSchedule(ctx, t, s.UserID, s.ID)
			exec(ctx, t, `UPDATE scheduled_tasks SET running_at=NULL,last_run_at=$3,last_run_status=$4,updated_at=now()
				WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, s.LastRunAt, s.LastRunStatus)
			if j.previous.id != "" {
				if current.Enabled {
					exec(ctx, t, "UPDATE scheduled_tasks SET next_run_at=$3 WHERE user_id=$1 AND id=$2", s.UserID, s.ID, d.now().Add(2*time.Second))
				}
			} else if current.Enabled || !s.Enabled {
				exec(ctx, t, `INSERT INTO schedule_run_requests(user_id,schedule_id,retry,requested_at) VALUES($1,$2,$3,$4)
					ON CONFLICT(user_id,schedule_id) DO UPDATE SET retry=excluded.retry,requested_at=excluded.requested_at`, s.UserID, s.ID, j.retry, d.now().Add(2*time.Second))
			}
			onTransactionCommit(t, func() { deferred = true })
			return
		}
		if session == "" {
			session = d.app.createBackgroundChatSession(ctx, t, p, s.ExecutorBotID, localized(userLanguage(ctx, t, s.UserID), "定时任务 · ", "Scheduled task · ")+textPreview(s.Content, 24))
			exec(ctx, t, `UPDATE scheduled_tasks SET session_id=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, session)
		}
		state := lockCloudChatSession(ctx, t, p, session)
		require(state.Status == "idle", 409, "Session busy or awaiting confirmation")
		// Even engine admission failures need a visible task and a retryable result.
		target, targetErr = d.app.resolveCloudChatTarget(ctx, t, p.UserID, session, true)
		externalID = target.ExternalSessionID
		turn = claimTurn
		res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET status='running',chat_engine=COALESCE(chat_engine,$4),active_turn_id=$2,last_message_at=now(),last_message_preview=$3,updated_at=now()
			WHERE id=$1 AND status='idle' AND deleting_at IS NULL AND NOT skiff_session_pending(id)`, session, turn, textPreview(s.Content, 160), target.Engine)
		must(err)
		n, err := res.RowsAffected()
		must(err)
		require(n == 1, 409, "Session busy or awaiting confirmation")
		task, occurrence := j.previous.task, firstConfigured(j.previous.id, messageID)
		if task != "" {
			changed(ctx, t, "UPDATE items SET status='doing',source_turn_id=$3 WHERE user_id=$1 AND id=$2 AND status='needs-you'", s.UserID, task, turn)
		} else {
			task = d.app.insertTask(ctx, t, s.UserID, "", s.ExecutorBotID, session, "doing", input{
				"title": mustJSON(localized(userLanguage(ctx, t, s.UserID), "定时 · ", "Schedule · ") + textPreview(s.Content, 100)), "description": mustJSON(s.Content),
			})
		}
		must(t.QueryRowContext(ctx, "SELECT code FROM items WHERE user_id=$1 AND id=$2", s.UserID, task).Scan(&s.taskCode))
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input,created_at)
   VALUES($1,$2,'user',$3,'sending',$4,jsonb_build_object('source',jsonb_build_object('kind','schedule','root_origin','schedule',
   'schedule_id',$5::text,'task_id',$6::text,'claim',$7::timestamptz::text,'occurrence_id',$8::text,'instruction_hash',$9::text)),clock_timestamp())`, messageID, session, s.Content, turn, s.ID, task, s.RunningAt, occurrence, digest(s.Content))
	})
	if deferred {
		return
	}
	if targetErr != nil {
		category = failureClass(targetErr)
		reason = chatFailureReason(targetErr, truncate(targetErr.Error(), 500))
		return
	}
	var err error
	if !d.app.startChatStream(ctx, p, s.ExecutorBotID, session, turn) {
		reason = "Session was deleted or reset"
		return
	}
	reply, err = d.execute(ctx, s, p, session, turn, messageID, name, persona, target, externalID)
	if err != nil {
		category = failureClass(err)
		reason = chatFailureReason(err, truncate(err.Error(), 500))
		return
	}
	if strings.TrimSpace(reply.Text) == "" {
		reason = "Model returned no text"
		return
	}
	succeeded = true
}

func scheduleFailureOperation(s scheduledTask) asyncOperation {
	return asyncOperation{kind: "schedule.failed", resourceType: "schedule", resourceID: s.ID, resourceName: textPreview(s.Content, 60), retryAction: "schedule.run", retryPayload: map[string]string{"schedule_id": s.ID}}
}

func (d *scheduleDispatcher) persistOutcome(j scheduleJob, p actor, session, turn string, reply chatModelReply, success bool, reason string, category modelFailure) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("schedule outcome persistence failed: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	streamStatus, replyID := "failed", id()
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, j.task.UserID)
		notificationLock(ctx, t, j.task.UserID)
		if session != "" && turn != "" {
			stored := finishPlainChatMessageTx(ctx, t, p, session, turn, replyID, reply, success, chatFailureReason(category, ""))
			if stored {
				streamStatus = "completed"
			} else if success {
				streamStatus = "canceled"
			}
			if success && !stored {
				success = false
				reason = "Session was deleted or reset"
			}
			if !success {
				interruptedSchedule(ctx, t, p.UserID, turn)
			}
		}
		if !exists(ctx, t, `SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2 AND running_at=$3`, j.task.UserID, j.task.ID, j.task.RunningAt) {
			return
		}
		s := lockSchedule(ctx, t, j.task.UserID, j.task.ID)
		op := scheduleFailureOperation(s)
		status := s.Status
		enabled := s.Enabled
		next := s.NextRunAt
		failures := s.ConsecutiveFailures
		lastStatus := "failed"
		stopped := exists(ctx, t, `SELECT FROM session_messages m JOIN items i ON i.user_id=$1 AND i.id=m.queue_input->'source'->>'task_id'
    WHERE m.session_id=$2 AND m.turn_id=$3 AND m.role='user' AND i.status='canceled'`, s.UserID, session, turn)
		if stopped {
			reason = localized(userLanguage(ctx, t, s.UserID), "本次定时任务已取消", "Scheduled run canceled.")
			if s.Kind == "once" {
				status = "paused"
				enabled = false
				next = nil
			}
		} else if success {
			failures = 0
			reason = ""
			lastStatus = "succeeded"
			if s.Kind == "once" {
				status = "completed"
				enabled = false
				next = nil
			}
			if enabled && next == nil {
				next = d.config.next(s, d.now())
			}
			if op.pendingID(ctx, t, s.UserID) != "" || j.retry {
				op.complete(ctx, t, s.UserID)
			}
		} else {
			failures++
			if reason == "" {
				reason = "Execution failed"
			}
			// A one-off retry cannot renew the login. Preserve the manual
			// retry action; recurring tasks keep their regular cadence.
			safe := true
			if s.Kind == "once" {
				_, safe = retryOccurrence(ctx, t, s, s.RunningAt)
			}
			if failures >= 3 || !safe || s.Kind == "once" && category.cliCode() != "" {
				status = "paused"
				enabled = false
				next = nil
				op.recordFailure(ctx, t, s.UserID, asyncFailure{"SCHEDULE_RUN_FAILED", "定时任务执行失败：" + reason, "Scheduled task failed: " + systemMessage(region.English, reason)})
			} else if enabled && s.Kind == "once" {
				// Bounded retry on failed one-off delivery, not another schedule.
				n := d.now().Add(time.Duration(failures) * time.Minute)
				next = &n
			}
		}
		exec(ctx, t, `UPDATE scheduled_tasks SET status=$3,enabled=$4,next_run_at=$5,last_run_status=$6,last_error=$7,consecutive_failures=$8,running_at=NULL,updated_at=now()
			WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, status, enabled, next, lastStatus, systemMessage(userLanguage(ctx, t, s.UserID), reason), failures)
	})
	if streamStatus != "completed" {
		replyID = ""
	}
	d.app.chatStreams.finish(p.UserID, session, turn, streamStatus, replyID)
	return true
}

func (a *app) executeScheduledModel(ctx context.Context, s scheduledTask, p actor, session, turn, messageID, name, persona string, target cloudChatTarget, externalID string) (chatModelReply, error) {
	a.checkQuota(ctx, a.db, s.UserID, int64(len(s.Content)))
	return a.invokePlainChatModel(ctx, p, s.ExecutorBotID, session, turn, messageID, name, persona, string(mustJSON(map[string]string{"event": "scheduled_task", "task": s.taskCode, "status": "doing"}))+"\n"+s.Content, target, externalID, nil, true)
}
