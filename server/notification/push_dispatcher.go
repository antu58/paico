package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/internal/region"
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
	eventType, id, user, resource, resourceID, decision string
	revision                                            int64
	occurred                                            time.Time
	lease                                               *time.Time
}

// Redis and the durable catch-up path carry references only, not lock-screen text.
func candidate(e eventbus.Event) (pushCandidate, bool) {
	c := pushCandidate{eventType: e.Type, id: e.ID, user: e.UserID, resource: e.ResourceType, resourceID: e.ResourceID, occurred: e.OccurredAt}
	if e.Type != "question.updated" || e.ResourceType != "session" || e.UserID == "" || e.ResourceID == "" || !eventID.MatchString(e.ID) || len(e.Payload) > 4096 {
		return c, false
	}
	var p struct {
		Decision string `json:"decision_id"`
		Status   string `json:"decision_status"`
		Revision int64  `json:"revision"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || p.Status != "pending" || p.Decision == "" || p.Revision <= 0 {
		return c, false
	}
	c.decision, c.revision = p.Decision, p.Revision
	return c, true
}

type pushNotice struct {
	title, body, bot, session, dedup, id, name string
	summary, kind                              string
	count                                      int
	message                                    bool
	deviceLocale                               bool
}

const noticeFields = `m.id IS NOT NULL,coalesce(m.content,''),
 coalesce((SELECT min(a.kind) FROM session_attachments a WHERE m.attachment_count>0
 AND a.user_id=n.user_id AND a.session_id=s.id AND a.message_id=m.id AND NOT a.deleting),'')`
const noticeMessageJoin = ` LEFT JOIN session_messages m ON m.id=n.message_id AND m.session_id=s.id
 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted AND NOT m.webhook_origin `

// The event is a wake-up only. Lock before checking the current revision,
// audience and view; the independent desktop outbox commits with this verdict.
func resolvePush(ctx context.Context, db *sql.DB, c pushCandidate) (n pushNotice, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return n, err
	}
	defer tx.Rollback()
	var preferred, name, content string
	var visible, fallback, desktop, message bool
	err = tx.QueryRowContext(ctx, `SELECT n.notice_id,s.bot_id,s.id,coalesce(u.preferred_locale,''),b.name,
    EXISTS (SELECT FROM notification_views v WHERE v.user_id=n.user_id AND v.visible_session_id=s.id
       AND least(v.valid_until,v.connected_until)>clock_timestamp()),
    n.suppressed_at IS NOT NULL,n.desktop_at IS NOT NULL,
    (SELECT count(*) FROM decisions d WHERE d.user_id=n.user_id AND d.session_id=s.id
       AND d.status='pending' AND n.decisions->>d.id=d.revision::text AND (d.expires_at IS NULL OR d.expires_at>clock_timestamp())),
    `+noticeFields+`,
    'notice:'||n.notice_id
   FROM notification_intents n JOIN bot_sessions s ON (s.user_id,s.id)=(n.user_id,n.visible_session_id)
   `+noticeMessageJoin+` JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
   JOIN users u ON u.id=s.user_id
   WHERE n.user_id=$1 AND s.id=$2 AND (($3='' AND n.notice_id=$4) OR n.decisions->>$3=$5)
    AND (($6::timestamptz IS NULL AND n.due_at<=clock_timestamp()) OR n.due_at=$6) AND n.created_at>now()-interval '1 hour'
    AND n.pushed_at IS NULL AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND u.deleted_at IS NULL
   FOR UPDATE OF n SKIP LOCKED`, c.user, c.resourceID, c.decision, c.id, fmt.Sprint(c.revision), c.lease).Scan(&n.id, &n.bot, &n.session, &preferred, &name, &visible, &fallback, &desktop, &n.count, &message, &content, &n.kind, &n.dedup)
	if err != nil {
		return n, err
	}
	suppress := visible && !fallback && !desktop
	invalid := n.count == 0 && (!message || fallback)
	if invalid || suppress {
		_, err = tx.ExecContext(ctx, `UPDATE notification_intents SET suppressed_at=now(),
     due_at=CASE WHEN $2 THEN greatest(created_at+interval '2 minutes',now()) END WHERE notice_id=$1`, n.id, !invalid && n.count > 0)
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			return n, err
		}
		return n, sql.ErrNoRows
	}
	n.prepare(name, content, preferred)
	var eventID *int64
	if !fallback && !desktop {
		err = tx.QueryRowContext(ctx, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
      VALUES('notice.ready',$1,'session',$2,$3) RETURNING event_id`, c.user, n.session, string(n.desktopPayload())).Scan(&eventID)
		if err != nil {
			return n, err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE notification_intents SET attempts=attempts+1,
    desktop_event_id=coalesce(desktop_event_id,$2),desktop_at=CASE WHEN suppressed_at IS NULL THEN coalesce(desktop_at,now()) END,
    due_at=clock_timestamp()+interval '15 seconds'*least(20,attempts+1) WHERE notice_id=$1`, n.id, eventID)
	if err == nil {
		err = tx.Commit()
	}
	return
}

var safeName = regexp.MustCompile(`^[\p{Han}a-zA-Z]{1,16}$`)

func (n *pushNotice) prepare(name, content, preferred string) {
	n.message = n.count == 0
	if n.message {
		n.summary = notificationSummary(content)
	}
	if safeName.MatchString(name) {
		n.name = name
	}
	n.title, n.body = n.copy(preferred)
	n.deviceLocale = preferred == ""
}

func (n pushNotice) copy(lang string) (string, string) {
	title, body := decisionCopy(lang)
	if n.name != "" {
		title = n.name
	}
	if n.message {
		zh := region.Language(lang) == region.Chinese
		switch {
		case n.summary != "":
			body = n.summary
		case n.kind == "image" && zh:
			body = "[图片]"
		case n.kind == "image":
			body = "[Image]"
		case n.kind == "file" && zh:
			body = "[文件]"
		case n.kind == "file":
			body = "[File]"
		case zh:
			body = "收到一条新消息。"
		default:
			body = "You have a new message."
		}
	} else if n.count > 1 {
		if region.Language(lang) == region.Chinese {
			body = fmt.Sprintf("有 %d 项决定需要你确认。", n.count)
		} else {
			body = fmt.Sprintf("%d decisions need your attention.", n.count)
		}
	}
	return title, body
}

// Redis fanout is best effort. Reconnect can recover only a recent, still
// actionable desktop verdict. Reuse the original event and notice identifiers.
func recentNotices(ctx context.Context, db *sql.DB, user string) []eventbus.Event {
	rows, err := db.QueryContext(ctx, `SELECT n.desktop_event_id::text,n.visible_session_id,n.desktop_at,n.notice_id,s.bot_id,
   coalesce(u.preferred_locale,''),b.name,
   (SELECT count(*) FROM decisions d WHERE d.user_id=n.user_id AND d.session_id=s.id AND d.status='pending'
       AND n.decisions->>d.id=d.revision::text AND (d.expires_at IS NULL OR d.expires_at>now())),
   `+noticeFields+`
 FROM notification_intents n JOIN bot_sessions s ON (s.user_id,s.id)=(n.user_id,n.visible_session_id)
 `+noticeMessageJoin+` JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id) JOIN users u ON u.id=s.user_id
 WHERE n.user_id=$1 AND n.desktop_event_id IS NOT NULL AND n.desktop_at>now()-interval '30 seconds'
 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
 ORDER BY n.desktop_at DESC LIMIT 32`, user)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var result []eventbus.Event
	for rows.Next() {
		e := eventbus.Event{UserID: user, ResourceType: "session", Type: "notice.ready"}
		var n pushNotice
		var lang, name, content string
		var message bool
		if rows.Scan(&e.ID, &e.ResourceID, &e.OccurredAt, &n.id, &n.bot, &lang, &name, &n.count, &message, &content, &n.kind) != nil {
			continue
		}
		if n.count == 0 && !message {
			continue
		}
		n.session = e.ResourceID
		n.prepare(name, content, lang)
		e.Payload = n.desktopPayload()
		result = append(result, e)
	}
	return result
}

func (n pushNotice) desktopPayload() json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"notice_id": n.id, "session_id": n.session, "bot_id": n.bot, "title": n.title, "body": n.body, "needs_you": n.count > 0})
	return raw
}

func decisionCopy(preferred string) (string, string) {
	if region.Language(preferred) == region.Chinese {
		return "派派协作", "有一项决定需要你确认。"
	}
	return "PaiCo", "A decision needs your attention."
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
		collapse = n.dedup
	}
	// Keep the push service limit for all notification types.
	if n.title == "" {
		n.title, _ = decisionCopy("")
	}
	body := []rune(n.body)
	if len(body) > 100 {
		body = body[:100]
	}
	// No account override: each delivery may select the registered device's
	// language. Older push servers still have a complete deployment fallback.
	var variants map[string]string
	if n.deviceLocale {
		zhTitle, zhBody := n.copy(region.Chinese)
		enTitle, enBody := n.copy(region.English)
		variants = map[string]string{"locale.zh.title": zhTitle, "locale.zh.body": zhBody, "locale.en.title": enTitle, "locale.en.body": enBody}
	}
	return pushsdk.SendRequest{UserIDs: []string{subject}, Title: n.title, Body: string(body), TemplateVars: variants,
		DeepLink: link, CollapseKey: collapse, IdempotencyKey: "skiff:" + key, TTLSeconds: pushTTL,
		Data: map[string]any{"notice_id": n.id}}
}

// PushDispatcher is independent of SSE. Its only
// caller-side work is classification and a nonblocking bounded channel send.
type PushDispatcher struct {
	db        *sql.DB
	queue     chan pushCandidate
	subjects  *subjectCache
	resolve   func(context.Context, pushCandidate) (pushNotice, error)
	sender    pushSender
	warnQueue sync.Once // avoid flooding logs during a sustained outage
}

func NewPushDispatcher(ctx context.Context, db *sql.DB, sender pushSender) *PushDispatcher {
	d := &PushDispatcher{db: db, queue: make(chan pushCandidate, 256), sender: sender,
		subjects: &subjectCache{entries: make(map[string]subjectEntry), capacity: 4096, ttl: 5 * time.Minute,
			lookup: func(ctx context.Context, id string) (subject string, err error) {
				err = db.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1 AND deleted_at IS NULL", id).Scan(&subject)
				return
			}},
		resolve: func(ctx context.Context, c pushCandidate) (pushNotice, error) { return resolvePush(ctx, db, c) }}
	for range 2 {
		go d.run(ctx)
	}
	go d.catchUp(ctx)
	return d
}

func (d *PushDispatcher) catchUp(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		d.sweep(ctx)
	}
}

// Claim before queueing, not after a potentially slow subject lookup. due_at
// doubles as a fencing token: a settled/replaced notice invalidates this wake.
func (d *PushDispatcher) sweep(ctx context.Context) {
	limit := min(128, cap(d.queue)-len(d.queue))
	if limit == 0 {
		return
	}
	rows, err := d.db.QueryContext(ctx, `WITH invalid AS (
 SELECT n.notice_id FROM notification_intents n
 WHERE n.due_at<=now() AND (n.created_at<=now()-interval '1 hour' OR n.pushed_at IS NOT NULL
 OR NOT EXISTS(SELECT FROM bot_sessions s JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE (s.user_id,s.id)=(n.user_id,n.visible_session_id) AND u.deleted_at IS NULL AND b.deleted_at IS NULL))
 ORDER BY n.due_at LIMIT 128 FOR UPDATE OF n SKIP LOCKED
), retired AS (
 UPDATE notification_intents SET due_at=NULL FROM invalid WHERE notification_intents.notice_id=invalid.notice_id
), ready AS (
 SELECT n.notice_id FROM notification_intents n JOIN bot_sessions s ON (s.user_id,s.id)=(n.user_id,n.visible_session_id)
 JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE n.due_at<=now() AND n.created_at>now()-interval '1 hour' AND n.pushed_at IS NULL
 AND u.deleted_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND s.deleting_at IS NULL
 ORDER BY n.due_at,n.notice_id LIMIT $1 FOR UPDATE OF n SKIP LOCKED
)
 UPDATE notification_intents n SET due_at=clock_timestamp()+interval '15 seconds' FROM ready
 WHERE n.notice_id=ready.notice_id RETURNING n.user_id,n.notice_id,n.visible_session_id,n.created_at,n.due_at`, limit)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		c := pushCandidate{eventType: "question.updated", resource: "session"}
		if rows.Scan(&c.user, &c.id, &c.resourceID, &c.occurred, &c.lease) == nil {
			select {
			case d.queue <- c:
			default:
			}
		}
	}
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
	// resolve committed the desktop verdict and retry backoff independently.
	subject, err := d.subjects.subject(ctx, c.user)
	if errors.Is(err, sql.ErrNoRows) {
		if d.db != nil {
			_, _ = d.db.ExecContext(ctx, `UPDATE notification_intents SET due_at=NULL WHERE user_id=$1 AND notice_id=$2 AND NOT EXISTS(SELECT FROM users WHERE id=$1 AND deleted_at IS NULL)`, c.user, n.id)
		}
		return
	}
	if err != nil || subject == "" {
		failure("recipient_lookup_failed")
		return
	}
	req := pushRequest(c, n, subject)

	if d.sender == nil {
		_, _ = d.db.ExecContext(ctx, "UPDATE notification_intents SET due_at=NULL WHERE notice_id=$1", n.id)
		return
	}
	_, err = d.sender.Send(ctx, req)
	if err != nil {
		// Never log upstream error bodies or credentials.
		failure("delivery_failed")
		return
	}
	if d.db != nil {
		_, err = d.db.ExecContext(ctx, `UPDATE notification_intents SET pushed_at=now(),due_at=NULL WHERE user_id=$1 AND notice_id=$2`, c.user, n.id)
		if err != nil {
			failure("receipt_failed")
		}
	}
}
