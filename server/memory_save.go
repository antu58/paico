package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/lib/pq"
)

type memorySavePoint struct {
	Entry, Section, OldText                            string
	Revision                                           int64
	SaveID, SourceMessageID, Status, Previous, Summary string
	Attempts                                           int
	SessionID, TurnID, Action, Note, Topic             string
	OwnerExcerpt, AssistantExcerpt                     string
	WorkerReceipt, RequiresSuccess, deviceDenied       bool
	dispatchTurn                                       string // Exact activity parent; never taken from device output.
	directOwner                                        bool   // set only by ownerMemoryEvidence after revalidating the active owner message
	WorkerStatus                                       string
	DispatchOwnerExcerpt, DeviceExcerpt                string
	DeviceStates                                       map[string]string
}

type memorySaveEvidence struct {
	Owner           string            `json:"owner"`
	Assistant       string            `json:"assistant,omitempty"`
	DispatchOwner   string            `json:"dispatch_owner,omitempty"`
	Device          string            `json:"untrusted_device_excerpt,omitempty"`
	WorkerReceipt   bool              `json:"worker_receipt,omitempty"`
	WorkerStatus    string            `json:"worker_status,omitempty"`
	RequiresSuccess bool              `json:"requires_success,omitempty"`
	DeviceStates    map[string]string `json:"device_states,omitempty"`
}

// Only an explicit, standalone instruction tied to this dispatch may opt in.
// Never infer permission from absence of a success phrase, a retry shortcut,
// a later owner message, or device output.
var negativeLesson = regexp.MustCompile(`(?i)不|禁止|别|勿|莫|拒绝|无需|\b(?:don['’]t|do\s+not|never|not|no)\b`)
var failureLesson = regexp.MustCompile(`^(?:即使失败也请记住(?:核对清单的)?故障教训|请记录失败教训|(?i:save failure lessons))[。.!！]?$`)

func explicitFailureLesson(s string) bool {
	return !negativeLesson.MatchString(s) && failureLesson.MatchString(strings.TrimSpace(s))
}

// Freeze the opt-in in the server-owned activity at dispatch. A changed
// transcript, an ambiguous source or an old activity cannot add permission.
func allowFailureLesson(ctx context.Context, q querier, origin dispatchOrigin) bool {
	var instruction string
	must(q.QueryRowContext(ctx, `SELECT CASE WHEN count(*)=1 THEN min(content) ELSE '' END FROM session_messages
	WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status IN ('sending','sent')
	AND NOT webhook_origin AND queue_input @> '{"owner_workbench":true}' AND NOT queue_input ? 'source'`, origin.Session, origin.Turn).Scan(&instruction))
	return explicitFailureLesson(instruction)
}

func (p memorySavePoint) receiptAllowed() bool {
	if p.deviceDenied {
		return false
	}
	if !p.WorkerReceipt || p.WorkerStatus == "succeeded" {
		return true
	}
	return p.WorkerStatus == "failed" && !p.RequiresSuccess && explicitFailureLesson(p.DispatchOwnerExcerpt)
}

// Direct, scheduled and collaboration request turns have a real user input.
// Receipt turns (even batched ones) have just one claimed queue row. Use the
// same selector for both binding and verification; fail closed on ambiguity.
const memoryTurnInputs = `inputs AS (
	SELECT id,false AS receipt,queue_input FROM session_messages
	WHERE session_id=$1 AND turn_id=$2 AND role='user' AND NOT webhook_origin AND status IN ('sending','sent')
	UNION ALL
	SELECT id,true,coalesce(` + receiptInput + `,jsonb_build_object('body',body)) FROM bot_collaboration_turns
	WHERE session_id=$1 AND turn_id=$2 AND kind IN ('receipt','worker_receipt')
), turn_input AS (
	SELECT id,receipt,queue_input,coalesce(queue_input->'memory_devices','{}') AS devices
	FROM inputs WHERE (SELECT count(*) FROM inputs)=1 AND jsonb_typeof(queue_input)='object'
	AND jsonb_typeof(coalesce(queue_input->'memory_devices','{}'))='object'
)`

// Dispatch (including replay) and observation run under the same account
// lock as a direct memory save. A receipt has no user message; its claimed queue row
// is the input. Never commit a dispatch or consume a wake without one binding.
func bindTurnDevices(ctx context.Context, t *sql.Tx, session, turn string, ids []string) {
	if len(ids) == 0 {
		return
	}
	var bound int
	must(t.QueryRowContext(ctx, `WITH `+memoryTurnInputs+`, bound AS (
		SELECT id,receipt,jsonb_set(queue_input,'{memory_devices}',devices ||
			(SELECT jsonb_object_agg(k,true) FROM unnest($3::text[]) k)) AS updated FROM turn_input
	), messages AS (
		UPDATE session_messages m SET queue_input=b.updated FROM bound b WHERE NOT b.receipt AND m.id=b.id RETURNING 1
	), receipts AS (
		UPDATE bot_collaboration_turns q SET body=q.turn_id||':'||b.updated::text FROM bound b WHERE b.receipt AND q.id=b.id RETURNING 1
	) SELECT (SELECT count(*) FROM messages)+(SELECT count(*) FROM receipts)`, session, turn, pq.Array(ids)).Scan(&bound))
	require(turn != "" && bound == 1, 409, "无法确认本轮设备活动归属")
}

// Evaluate the complete server-owned instruction before clipping evidence.
// A rule need not be a verbatim preference or have an empty topic. Conditions
// apply to the whole turn; the model cannot drop them by shortening its note.
const (
	memoryVerb = `(?:保存|记住|记下|记录|记入|写入记忆|存入记忆|记忆|归档|记(?:一下)?(?:[，。！？；\s]|$))`
	completion = `(?:成功|完成|通过|核准|验收|回执|做成)`
	nearby     = `[^。！？；;!?]{0,40}`
	noSave     = `(?:不要|禁止|别|勿|不得|不能|不可|不准|无需|不必|不)(?:再|去|继续|进行)?` + memoryVerb
	noSaveEN   = `\b(?:don['’]t|do not|never|not)\s+(?:save|record|remember)\b`
)

var (
	memoryGate = regexp.MustCompile(`(?i)` + completion + `(?:之后|以后|后|时|了|方可|才|再|就|的情况下|为前提|[，, ])` + nearby + memoryVerb +
		`|(?:仅在|只有|如果|若|须待|等到)` + nearby + completion + nearby + memoryVerb +
		`|` + memoryVerb + nearby + `(?:前提是|须待|仅在|只有|如果|若)` + nearby + completion +
		`|待验收|\b(?:if|after|once|when|until|unless|upon|only on)\b.{0,60}\b(?:success(?:ful(?:ly)?)?|succeeds?|succeeded|passes?|passed|verified|approved|completed?)\b`)
	// "失败不要保存" is conditional, unlike an outright "禁止记录".
	failureCondition = regexp.MustCompile(`(?i)(?:失败|未通过|不成功|没成功|未成功|未完成|取消)(?:时|后|了|的话|的情况下)?[，, ]*(?:也|则|就|都|绝对|千万|请|务必|一定)*` + noSave +
		`|` + noSaveEN + `[^.!?;]{0,32}\b(?:if|on|when|in case of)\b[^.!?;]{0,32}\b(?:failed|fails?|failure|unsuccessful)\b`)
	memoryProhibition = regexp.MustCompile(`(?i)` + noSave + `|不要执行下一句|` + noSaveEN)
)

func memoryRestrictions(owner string) (conditional, forbidden bool) {
	owner = strings.Join(strings.Fields(owner), " ")
	rest := failureCondition.ReplaceAllString(owner, "")
	return rest != owner || memoryGate.MatchString(owner), memoryProhibition.MatchString(rest)
}

// The claimed receipt's own decision and this turn's additional devices are
// conjunctive. Never replace the receipt's status or infer scope from a batch
// message ID: only the live session and turn identify the actual input.
func (p *memorySavePoint) checkTurnDevices(ctx context.Context, t *sql.Tx, user, bot string) {
	rows, err := t.QueryContext(ctx, `WITH `+memoryTurnInputs+`
	SELECT coalesce(ref.id,''),coalesce(w.status,'missing'),
		coalesce(activity.queue_input @> '{"allow_failure_lesson":true}' AND activity.queue_input->>'activity_turn_id'=$2,false)
		FROM turn_input LEFT JOIN LATERAL jsonb_object_keys(devices) ref(id) ON true
		LEFT JOIN workers w ON (w.user_id,w.bot_id,w.session_id,w.id)=($3,$4,$1,ref.id) AND w.root_origin='owner_workbench'
		LEFT JOIN session_messages activity ON activity.id=w.message_id AND activity.session_id=w.session_id AND activity.role='assistant'`,
		p.SessionID, p.TurnID, user, bot)
	must(err)
	defer rows.Close()
	owner := p.OwnerExcerpt
	if p.WorkerReceipt {
		owner = p.DispatchOwnerExcerpt
	}
	direct := p.directOwner
	conditional, forbidden := memoryRestrictions(owner)
	lesson := direct && p.Action == "remember" && explicitFailureLesson(owner)
	independent := direct && !conditional && !lesson && !forbidden
	if forbidden {
		p.deviceDenied = true
	}
	if direct && (conditional || lesson) {
		p.RequiresSuccess = !lesson
	}
	var found bool
	for rows.Next() {
		var worker, status string
		var optedIn bool
		must(rows.Scan(&worker, &status, &optedIn))
		found = true
		if worker == "" { // A direct conditional save needs an actual dispatch.
			if direct && (conditional || lesson) {
				p.deviceDenied = true
			}
			continue
		}
		if p.DeviceStates == nil {
			p.DeviceStates = make(map[string]string)
		}
		p.DeviceStates[worker] = status
		if independent || status == "succeeded" || status == "failed" && optedIn && lesson {
			continue
		}
		p.deviceDenied, p.RequiresSuccess = true, true
	}
	must(rows.Err())
	require(found, 409, "无法确认本轮设备活动归属")
}

// Admission and authorization share the account lock and commit. A replay
// preserves the original evidence and never applies the same edit twice.
func persistMemorySave(ctx context.Context, t *sql.Tx, user, bot string, p *memorySavePoint) bool {
	request := id()
	evidence := memorySaveEvidence{
		Owner: p.OwnerExcerpt, Assistant: p.AssistantExcerpt, DispatchOwner: p.DispatchOwnerExcerpt,
		Device: p.DeviceExcerpt, WorkerReceipt: p.WorkerReceipt, WorkerStatus: p.WorkerStatus, RequiresSuccess: p.RequiresSuccess, DeviceStates: p.DeviceStates,
	}
	// No pending state: the edit and its final disposition share this transaction.
	status, summary := "noop", ""
	if !p.receiptAllowed() {
		status, summary = "insufficient_evidence", "设备任务未满足主人指定的保存条件"
	}
	note := strings.TrimRight(strings.Join(strings.Fields(p.Note), " "), " 。.！!；;")
	identity := []string{note, p.Topic}
	if p.Topic != "" {
		identity[0] = p.Note
	}
	if p.Entry != "" || p.Section != "" {
		identity = append(identity, p.Entry, p.Section, fmt.Sprint(p.Revision))
	}
	if p.OldText != "" {
		identity = append(identity, "patch", p.OldText)
	}
	if p.Previous != "" {
		identity = append(identity, p.Previous)
	}
	key := digest(string(mustJSON(identity)))
	if status == "insufficient_evidence" {
		// An early attempt while a device is running must not consume the
		// key for the same fact once success is actually verified.
		key = digest("device-rejected:" + key + string(mustJSON(p.DeviceStates)))
	}
	must(t.QueryRowContext(ctx, `INSERT INTO bot_memory_save_requests
		(id,user_id,bot_id,session_id,turn_id,source_message_id,action,note,topic,dedupe_key,evidence_json,status,result_summary)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT (user_id,bot_id,source_message_id,action,dedupe_key)
		DO UPDATE SET dedupe_key=excluded.dedupe_key RETURNING id,status,result_summary`,
		request, user, bot, p.SessionID, p.TurnID, p.SourceMessageID, p.Action, p.Note, p.Topic, key, string(mustJSON(evidence)), status, systemMessage(userLanguage(ctx, t, user), summary)).Scan(&p.SaveID, &p.Status, &p.Summary))
	return p.SaveID == request
}

type memorySaveResult struct {
	points []memorySavePoint
	// A rejected edit needs a retry even if the model then returns text.
	attempted sync.Map
}

// Never infer attribution from the edit text, ordering or model's reply.
func (r *memorySaveResult) bind(i input) memorySavePoint {
	if r == nil || len(r.points) == 0 {
		return memorySavePoint{}
	}
	var saveID string
	scheduleString(i, "save_id", &saveID)
	delete(i, "save_id")
	for _, p := range r.points {
		if p.SaveID == saveID || len(r.points) == 1 && saveID == "" {
			r.attempted.Store(p.SaveID, true)
			return p
		}
	}
	r.attempted.Store("", true)
	fail(400, "请指定本批次对应要点的 save_id")
	return memorySavePoint{}
}

// The request, the memory event and the file handoff share one commit. A
// failed model invocation can only requeue items still marked processing.
func (p memorySavePoint) finish(ctx context.Context, t *sql.Tx, status, summary string) {
	if p.SaveID == "" {
		return
	}
	res, err := t.ExecContext(ctx, `UPDATE bot_memory_save_requests SET status=$3,result_summary=$4,lease_until=NULL,updated_at=clock_timestamp()
		WHERE id=$1 AND attempts=$2 AND status='processing' AND lease_until>clock_timestamp()`, p.SaveID, p.Attempts, status, summary)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	require(n == 1, 409, "保存请求已完成或租约已过期")
}

// Called only under the exclusive Core startup lock. Live workers rely on
// lease expiry instead and cannot reset another consumer's requests.
func (a *app) recoverMemorySaves(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, `UPDATE bot_memory_save_requests SET status='queued',next_retry_at=clock_timestamp(),lease_until=NULL,updated_at=clock_timestamp()
			WHERE status='processing'`)
		// The last edit may have committed just before a crash. Clear that
		// turn's remaining lease too, preserving idle nightly cooldowns.
		exec(ctx, t, "DELETE FROM bot_memory_upkeep_leases WHERE turn_id<>''")
	})
}

type memorySaveKey struct{ user, bot string }

type memorySaveQueue struct {
	once  sync.Once
	ready chan struct{}
}

func (q *memorySaveQueue) signals() chan struct{} {
	q.once.Do(func() { q.ready = make(chan struct{}, 1) })
	return q.ready
}

func (q *memorySaveQueue) wake() { signalWebhook(q.signals()) }

func (a *app) startMemorySaves(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	wake := a.memorySaves.signals()
	ticker := time.NewTicker(time.Second)
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				case <-wake:
					// Coalesce successive tool calls. Admission never waits here.
					select {
					case <-ctx.Done():
						return
					case <-time.After(100 * time.Millisecond):
					}
				}
				for ctx.Err() == nil && a.runMemorySaveBatch(ctx) {
				}
			}
		}()
	}
	a.memorySaves.wake()
	return func() { cancel(); ticker.Stop(); workers.Wait() }
}

// Only a member's first unfinished row can lead a batch. SKIP LOCKED
// distributes work among members without jumping over a lease or backoff.
func (a *app) claimMemorySaves(ctx context.Context) (key memorySaveKey, points []memorySavePoint) {
	tx(ctx, a.db, func(t *sql.Tx) {
		err := t.QueryRowContext(ctx, `SELECT user_id,bot_id FROM bot_memory_save_requests r
			WHERE EXISTS (SELECT FROM users u WHERE u.id=r.user_id AND u.deleted_at IS NULL)
            AND r.status IN ('queued','processing') AND coalesce(r.lease_until,r.next_retry_at)<=now()
			AND NOT EXISTS (SELECT 1 FROM bot_memory_save_requests p WHERE (p.user_id,p.bot_id)=(r.user_id,r.bot_id)
				AND p.status IN ('queued','processing') AND (p.created_at,p.id)<(r.created_at,r.id))
			ORDER BY coalesce(r.lease_until,r.next_retry_at),r.created_at,r.id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&key.user, &key.bot)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		rows, err := t.QueryContext(ctx, `SELECT id,session_id,turn_id,action,note,topic,evidence_json,attempts+1,coalesce(lease_until,next_retry_at)<=now()
			FROM bot_memory_save_requests WHERE user_id=$1 AND bot_id=$2 AND status IN ('queued','processing')
			ORDER BY created_at,id LIMIT 8 FOR UPDATE`, key.user, key.bot)
		must(err)
		defer rows.Close()
		for rows.Next() {
			var p memorySavePoint
			var raw []byte
			var due bool
			must(rows.Scan(&p.SaveID, &p.SessionID, &p.TurnID, &p.Action, &p.Note, &p.Topic, &raw, &p.Attempts, &due))
			if !due {
				break
			}
			var e memorySaveEvidence
			must(json.Unmarshal(raw, &e))
			p.OwnerExcerpt, p.AssistantExcerpt, p.DispatchOwnerExcerpt, p.DeviceExcerpt, p.WorkerReceipt = e.Owner, e.Assistant, e.DispatchOwner, e.Device, e.WorkerReceipt
			p.WorkerStatus, p.RequiresSuccess = e.WorkerStatus, e.RequiresSuccess
			points = append(points, p)
		}
		must(rows.Err())
		must(rows.Close())
		if len(points) == 0 {
			return
		}
		n := memorySaveBatchSize(points, memorySaveBudget)
		if n == 0 {
			// Legacy receipts without a trusted terminal status cannot grant a write.
			exec(ctx, t, `UPDATE bot_memory_save_requests SET status='insufficient_evidence',lease_until=NULL,
				result_summary=$2,updated_at=clock_timestamp() WHERE id=$1`, points[0].SaveID, systemMessage(userLanguage(ctx, t, key.user), "缺少可核实的主人原话或设备终态"))
			points = nil
			return
		}
		points = points[:n]
		var ids []string
		for _, p := range points {
			ids = append(ids, p.SaveID)
		}
		exec(ctx, t, `UPDATE bot_memory_save_requests SET status='processing',attempts=attempts+1,
			lease_until=clock_timestamp()+interval '11 minutes',updated_at=clock_timestamp() WHERE id=ANY($1)`, pq.Array(ids))
	})
	return
}

func memorySaveSessions(points []memorySavePoint) map[string]bool {
	sessions := make(map[string]bool)
	for _, point := range points {
		sessions[point.SessionID] = true
	}
	return sessions
}

func (a *app) publishMemorySaveStatus(ctx context.Context, key memorySaveKey, session, status string, count int, summary string) {
	if a.liveBus == nil {
		return
	}
	payload := map[string]any{"bot_id": key.bot, "session_id": session, "status": status, "changed": status == "saved"}
	payload["count"] = count
	if summary != "" {
		lang := userLanguage(ctx, a.db, key.user)
		if status == "saved" && containsHan(summary) {
			summary = localized(lang, summary, "Memory saved.")
		} else {
			summary = systemMessage(lang, summary)
		}
	}
	payload["summary"] = summary
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = a.liveBus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: "memory.save.status", UserID: key.user,
		ResourceType: "session", ResourceID: session, OccurredAt: time.Now().UTC(), Payload: raw})
}

func (a *app) tryMemorySaveClaim(ctx context.Context, key memorySaveKey, c upkeepConfig, points []memorySavePoint) (attempt upkeepAttempt, claim upkeepClaim) {
	defer func() {
		if v := recover(); v != nil && ctx.Err() == nil {
			log.Printf("member memory save skipped: %T", v)
		}
	}()
	return a.claimMemoryUpkeep(ctx, c, key.user, key.bot, points)
}

func (a *app) tryMemorySaveModel(ctx context.Context, c upkeepConfig, attempt upkeepAttempt) (success bool) {
	defer func() {
		if v := recover(); v != nil {
			success = false
			if ctx.Err() == nil {
				log.Printf("member memory save failed: %T", v)
			}
		}
	}()
	return a.executeMemoryUpkeep(ctx, c, attempt)
}

func (a *app) runMemorySaveBatch(parent context.Context) (worked bool) {
	started := time.Now()
	defer func() {
		if v := recover(); v != nil && parent.Err() == nil {
			log.Printf("memory save queue: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	acquire, release := context.WithTimeout(ctx, 10*time.Second)
	defer release()
	key, points := a.claimMemorySaves(acquire)
	if key.user == "" {
		return false
	}
	a.memorySaves.wake()
	if len(points) == 0 {
		return true
	}
	c := memoryUpkeepConfig()
	attempt, claim := a.tryMemorySaveClaim(acquire, key, c, points)
	release()
	success := false
	if claim == upkeepClaimed {
		for session := range memorySaveSessions(points) {
			a.publishMemorySaveStatus(ctx, key, session, "saving", 0, "")
		}
		success = a.tryMemorySaveModel(ctx, c, attempt)
	}
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	a.settleMemorySaves(finish, key, points, attempt.call.MemorySaveResult, success, claim == upkeepBusy || parent.Err() != nil, claim == upkeepClaimed, started)
	return true
}

const maxMemorySaveAttempts = 4

func (a *app) settleMemorySaves(ctx context.Context, key memorySaveKey, points []memorySavePoint, result *memorySaveResult, success, deferBatch, announced bool, started time.Time) {
	saved := make(map[string][]string)
	tx(ctx, a.db, func(t *sql.Tx) {
		for _, p := range points {
			status, summary := "queued", ""
			delay, attempts := 1<<min(p.Attempts-1, 6), p.Attempts
			if deferBatch {
				delay, attempts = 1, p.Attempts-1
			} else if success {
				_, tried := result.attempted.Load(p.SaveID)
				_, unbound := result.attempted.Load("")
				if !tried && !unbound {
					status, summary = "insufficient_evidence", "未核实为长期记忆"
				}
			}
			if status == "queued" && attempts >= maxMemorySaveAttempts {
				status, summary = "failed", "后台整理失败，已达到重试上限"
			}
			updated, err := t.ExecContext(ctx, `UPDATE bot_memory_save_requests SET status=$3,result_summary=$4,attempts=$5,lease_until=NULL,
				next_retry_at=now()+$6*interval '1 second',updated_at=clock_timestamp()
				WHERE id=$1 AND attempts=$2 AND status='processing'`, p.SaveID, p.Attempts, status, systemMessage(userLanguage(ctx, t, key.user), summary), attempts, delay)
			must(err)
			n, err := updated.RowsAffected()
			must(err)
			if n == 1 && !deferBatch && (status == "queued" || status == "failed") {
				category := "model_failed"
				if success {
					category = "edit_rejected"
				}
				log.Printf("event=memory_save status=%s class=%s request_id=%s session_id=%s attempt=%d elapsed_ms=%d", status, category, p.SaveID, p.SessionID, attempts, time.Since(started).Milliseconds())
			}
			var committed string
			err = t.QueryRowContext(ctx, `SELECT result_summary FROM bot_memory_save_requests WHERE id=$1 AND attempts=$2 AND status='saved'`, p.SaveID, p.Attempts).Scan(&committed)
			if err == nil {
				saved[p.SessionID] = append(saved[p.SessionID], committed)
			} else if err != sql.ErrNoRows {
				must(err)
			}
		}
	})
	if !announced {
		return
	}
	for session := range memorySaveSessions(points) {
		summaries := saved[session]
		status := "idle"
		if len(summaries) > 0 {
			status = "saved"
		}
		a.publishMemorySaveStatus(ctx, key, session, status, len(summaries), textPreview(strings.Join(summaries, "；"), 300))
	}
}
