package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/server/eventbus"
	pushsdk "github.com/antu58/paico/third_party/network-base-push-sdk"
)

const pushTTL = 3600

// PushClient selects exactly one credential (the SDK itself gives Bearer
// precedence over App Key if both options are supplied).
func PushClient(getenv func(string) string) (*pushsdk.Client, error) {
	value := func(k string) string { return strings.TrimSpace(getenv(k)) }
	base := value("PUSH_SERVICE_URL")
	if base == "" {
		return nil, nil
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid push URL")
	}
	app := value("PUSH_APP_ID")
	if app == "" {
		app = "skiff"
	}
	opts := []pushsdk.Option{
		pushsdk.WithDefaultAppID(app),
		pushsdk.WithHTTPClient(&http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}),
	}
	switch {
	case value("PUSH_K8S_TOKEN_FILE") != "":
		opts = append(opts, pushsdk.WithKubernetesTokenFile(value("PUSH_K8S_TOKEN_FILE")))
	case value("PUSH_APP_KEY") != "":
		opts = append(opts, pushsdk.WithAppKey(value("PUSH_APP_KEY")))
	case value("PUSH_SERVICE_TOKEN") != "":
		opts = append(opts, pushsdk.WithBearerToken(value("PUSH_SERVICE_TOKEN")))
	default:
		return nil, errors.New("push credential required")
	}
	return pushsdk.NewClient(base, opts...)
}

type pushSender interface {
	Send(context.Context, pushsdk.SendRequest) (pushsdk.MessageResponse, error)
}

type subjectEntry struct {
	subject string
	expires time.Time
}
type subjectCache struct {
	mu       sync.Mutex
	entries  map[string]subjectEntry
	ttl      time.Duration
	capacity int
	lookup   func(context.Context, string) (string, error)
}

func (c *subjectCache) subject(ctx context.Context, id string) (string, error) {
	now := time.Now()
	c.mu.Lock()
	if e, ok := c.entries[id]; ok && now.Before(e.expires) {
		c.mu.Unlock()
		return e.subject, nil
	}
	c.mu.Unlock()
	value, err := c.lookup(ctx, id)
	if err != nil || value == "" {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.capacity {
		for k, e := range c.entries {
			if !now.Before(e.expires) {
				delete(c.entries, k)
			}
		}
	}
	if len(c.entries) < c.capacity {
		c.entries[id] = subjectEntry{value, now.Add(c.ttl)}
	}
	return value, nil
}

type pushCandidate struct {
	eventType, id, user, resource, resourceID, kind, bot string
	occurred                                             time.Time
}

// Only committed business event types enter the queue. Never copy arbitrary
// user text or even the full event payload into the offline worker.
func candidate(e eventbus.Event) (pushCandidate, bool) {
	c := pushCandidate{eventType: e.Type, id: e.ID, user: e.UserID, resource: e.ResourceType, resourceID: e.ResourceID, occurred: e.OccurredAt}
	// Memory save progress is an ephemeral, same-account SSE hint. No state,
	// including a successful save, may become an offline notification.
	if strings.HasPrefix(e.Type, "memory.save.") {
		return c, false
	}
	if e.UserID == "" || e.ResourceID == "" || !eventID.MatchString(e.ID) {
		return c, false
	}
	switch e.Type {
	// Task and project invalidations are SSE-only; their worker/message/
	// collaboration events already cover actionable offline notifications.
	case "message.created", "question.updated", "worker.updated", "collaboration.updated", "notification.created", "toast", "connector.updated":
	default:
		return c, false
	}
	if len(e.Payload) > 64<<10 {
		return c, false
	}
	var p struct {
		Operation string `json:"operation"`
		Role      string `json:"role"`
		NeedsYou  bool   `json:"needs_you"`
		Kind      string `json:"kind"`
		Status    string `json:"status"`
		Bot       string `json:"bot_id"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || p.Operation == "delete" {
		return c, false
	}
	switch e.Type {
	case "message.created":
		if e.ResourceType != "message" || p.Operation != "insert" || p.Role != "assistant" {
			return c, false
		}
	case "question.updated":
		if e.ResourceType != "item" && !(e.ResourceType == "session" && p.NeedsYou) {
			return c, false
		}
	case "worker.updated":
		if e.ResourceType != "worker" {
			return c, false
		}
	case "collaboration.updated":
		if e.ResourceType != "collaboration" {
			return c, false
		}
	case "notification.created":
		if e.ResourceType != "notification" || p.Status != "pending" {
			return c, false
		}
	case "toast":
		if e.ResourceType != "schedule" || p.Kind != "schedule.failed" {
			return c, false
		}
	case "connector.updated":
		if e.ResourceType != "connector" || p.Status != "error" {
			return c, false
		}
		c.bot = p.Bot
	}
	c.kind = p.Kind
	return c, true
}

type pushNotice struct{ body, bot, session, dedup string }

// Resolve only status and opaque IDs, never content, titles, provider errors,
// connection configuration or credentials. Lock screen copy is fixed text.
func resolvePush(ctx context.Context, db *sql.DB, c pushCandidate) (n pushNotice, err error) {
	var status, detail string
	switch c.eventType {
	case "message.created":
		// A final assistant reply has a turn; an actionable card may also
		// be created outside a turn. Worker/collaboration cards have their own events.
		err = db.QueryRowContext(ctx, `SELECT s.bot_id,s.id,
            CASE WHEN m.question_card IS NOT NULL AND m.card_status IS NULL THEN 'question' ELSE 'reply' END
            FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
            WHERE s.user_id=$1 AND m.id=$2 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted
            AND (m.question_card IS NULL OR m.card_status IS NULL)
            AND (m.turn_id IS NOT NULL OR (m.question_card IS NOT NULL AND m.card_status IS NULL))
            AND COALESCE(m.question_card->>'kind','') NOT IN ('worker-decision','bot-collaboration')
            AND m.item_id IS NULL AND m.execution_route IS NULL AND m.worker_ids='[]'::jsonb`, c.user, c.resourceID).Scan(&n.bot, &n.session, &status)
		if status == "question" {
			n.body = "有一条消息需要你确认。"
			n.dedup = "session-question:" + n.session + ":" + c.resourceID
		} else {
			n.body = "收到一条新回复。"
		}
	case "question.updated":
		if c.resource == "item" {
			err = db.QueryRowContext(ctx, `SELECT status FROM items WHERE user_id=$1 AND id=$2 AND status='needs-you'`, c.user, c.resourceID).Scan(&status)
			n.body = "有一项待办需要你确认。"
		} else {
			// Pending message/worker/collaboration cards are handled by
			// their own more precise events.
			err = db.QueryRowContext(ctx, `SELECT bot_id,id FROM bot_sessions s WHERE user_id=$1 AND id=$2 AND needs_you
                AND NOT EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.question_card IS NOT NULL AND m.card_status IS NULL)
                AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id AND w.status='waiting_user')
                AND NOT EXISTS(SELECT 1 FROM bot_collaborations b WHERE b.user_id=s.user_id AND b.origin_session_id=s.id AND b.expect_reply AND b.status='waiting_user')`, c.user, c.resourceID).Scan(&n.bot, &n.session)
			n.body = "有一项会话操作需要你确认。"
		}
	case "worker.updated":
		err = db.QueryRowContext(ctx, `SELECT bot_id,COALESCE(session_id,''),status,COALESCE(pending_question_id,'') FROM workers
            WHERE user_id=$1 AND id=$2 AND status IN ('waiting_user','succeeded','failed')`, c.user, c.resourceID).Scan(&n.bot, &n.session, &status, &detail)
		n.body = map[string]string{"waiting_user": "设备任务需要你确认。", "succeeded": "设备任务已完成。", "failed": "设备任务执行失败。"}[status]
		// The trigger emits worker.updated on progress too, so use the
		// stable terminal state or pending question, not each update ID.
		n.dedup = "worker:" + c.resourceID + ":" + status + ":" + detail
	case "collaboration.updated":
		err = db.QueryRowContext(ctx, `SELECT CASE WHEN expect_reply THEN from_bot_id ELSE to_bot_id END,
            CASE WHEN expect_reply THEN origin_session_id ELSE target_session_id END,status FROM bot_collaborations
            WHERE user_id=$1 AND id=$2 AND status IN ('waiting_user','completed','failed')`, c.user, c.resourceID).Scan(&n.bot, &n.session, &status)
		n.body = map[string]string{"waiting_user": "协作任务需要你确认。", "completed": "协作任务已完成。", "failed": "协作任务执行失败。"}[status]
		n.dedup = "collaboration:" + c.resourceID + ":" + status
	case "notification.created":
		err = db.QueryRowContext(ctx, `SELECT kind FROM user_notifications WHERE user_id=$1 AND id=$2 AND status='pending'`, c.user, c.resourceID).Scan(&detail)
		n.body = map[string]string{"schedule.failed": "定时任务执行失败。", "webhook.failed": "入站连接器执行失败。"}[detail]
		if n.body == "" {
			n.body = "有一项操作需要你处理。"
		}
	case "toast":
		n.body = "定时任务执行成功。"
	case "connector.updated":
		n.body = "连接器需要检查。"
		n.bot = c.bot
	}
	return
}

func pushRequest(c pushCandidate, n pushNotice, subject string) pushsdk.SendRequest {
	link, collapse := "skiff://home", c.resource+":"+c.resourceID
	if browserSessionID.MatchString(n.bot) && browserSessionID.MatchString(n.session) {
		link = "skiff://bot/" + n.bot + "/session/" + n.session
		collapse = "session:" + n.session
	}
	key := c.eventType + ":" + c.id
	if n.dedup != "" {
		key = c.user + ":" + n.dedup
	}
	// No event payload is included. Fixed text is below 100 characters;
	// cap anyway to preserve the contract if copy is changed later.
	body := []rune(n.body)
	if len(body) > 100 {
		body = body[:100]
	}
	return pushsdk.SendRequest{UserIDs: []string{subject}, Title: "派派协作", Body: string(body),
		DeepLink: link, CollapseKey: collapse, IdempotencyKey: "skiff:" + key, TTLSeconds: pushTTL,
		SuppressIfActivePlatforms: []string{"desktop", "web"}}
}

// PushDispatcher is best effort and separate from the SSE stream. Its only
// caller-side work is classification and a nonblocking bounded channel send.
type PushDispatcher struct {
	queue     chan pushCandidate
	subjects  *subjectCache
	resolve   func(context.Context, pushCandidate) (pushNotice, error)
	sender    pushSender
	warnQueue sync.Once // avoid flooding logs during a sustained outage
}

func NewPushDispatcher(ctx context.Context, db *sql.DB, sender pushSender) *PushDispatcher {
	d := &PushDispatcher{queue: make(chan pushCandidate, 256), sender: sender,
		subjects: &subjectCache{entries: make(map[string]subjectEntry), capacity: 4096, ttl: 5 * time.Minute,
			lookup: func(ctx context.Context, id string) (subject string, err error) {
				err = db.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1", id).Scan(&subject)
				return
			}},
		resolve: func(ctx context.Context, c pushCandidate) (pushNotice, error) { return resolvePush(ctx, db, c) }}
	for range 2 {
		go d.run(ctx)
	}
	return d
}
func (d *PushDispatcher) Enqueue(e eventbus.Event) {
	if d == nil {
		return
	}
	c, ok := candidate(e)
	if !ok {
		return
	}
	select {
	case d.queue <- c:
	default:
		d.warnQueue.Do(func() { log.Print("offline push queue full; dropping candidates") })
	}
}

func (d *PushDispatcher) run(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case c := <-d.queue:
			d.dispatch(ctx, c)
		}
	}
}

func (d *PushDispatcher) dispatch(ctx context.Context, c pushCandidate) {
	if !c.occurred.IsZero() && time.Since(c.occurred) >= pushTTL*time.Second {
		return
	}
	started := time.Now()
	failure := func(category string) {
		request := ""
		if eventID.MatchString(c.id) {
			request = c.id
		}
		log.Printf("event=offline_push class=%s request_id=%s attempt=1 elapsed_ms=%d", category, request, time.Since(started).Milliseconds())
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	n, err := d.resolve(ctx, c)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		failure("event_lookup_failed")
		return
	}
	if n.body == "" {
		return
	}
	subject, err := d.subjects.subject(ctx, c.user)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil || subject == "" {
		failure("recipient_lookup_failed")
		return
	}
	req := pushRequest(c, n, subject)

	_, err = d.sender.Send(ctx, req)
	if err != nil {
		// Never log upstream error bodies or credentials.
		failure("delivery_failed")
	}
}
