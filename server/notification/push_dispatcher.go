package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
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
	title, body, bot, session, dedup string
	deviceLocale                     bool
}

func resolvePush(ctx context.Context, db *sql.DB, c pushCandidate) (n pushNotice, err error) {
	// Claim only the still-current revision. A failed or uncertain delivery
	// becomes eligible again with the same upstream idempotency key.
	var preferred string
	err = db.QueryRowContext(ctx, `UPDATE decisions d SET push_attempts=push_attempts+1,
       push_due_at=clock_timestamp()+interval '15 seconds' * least(20,push_attempts+1)
       FROM bot_sessions s JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL LEFT JOIN user_profiles p ON p.user_id=u.id WHERE (d.user_id,d.id,d.revision,d.session_id)=($1,$2,$3,$4)
       AND (s.user_id,s.id)=(d.user_id,d.session_id) AND s.deleting_at IS NULL
       AND d.status='pending' AND d.push_due_at<=clock_timestamp()
       AND (d.expires_at IS NULL OR d.expires_at>clock_timestamp()) AND d.created_at>clock_timestamp()-interval '1 hour'
       RETURNING s.bot_id,d.session_id,coalesce(p.preferred_locale,'')`, c.user, c.decision, c.revision, c.resourceID).Scan(&n.bot, &n.session, &preferred)
	n.title, n.body = decisionCopy(preferred)
	n.deviceLocale = preferred == ""
	n.dedup = "decision:" + c.decision + ":" + strconv.FormatInt(c.revision, 10)
	return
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
	// No event payload is included. Fixed text is below 100 characters;
	// cap anyway to preserve the contract if copy is changed later.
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
		zhTitle, zhBody := decisionCopy(region.Chinese)
		enTitle, enBody := decisionCopy(region.English)
		variants = map[string]string{"locale.zh.title": zhTitle, "locale.zh.body": zhBody, "locale.en.title": enTitle, "locale.en.body": enBody}
	}
	return pushsdk.SendRequest{UserIDs: []string{subject}, Title: n.title, Body: string(body), TemplateVars: variants,
		DeepLink: link, CollapseKey: collapse, IdempotencyKey: "skiff:" + key, TTLSeconds: pushTTL,
		SuppressIfActivePlatforms: []string{"desktop", "web"}}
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
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		rows, err := d.db.QueryContext(ctx, `SELECT user_id,id,revision,session_id,created_at FROM decisions
        WHERE status='pending' AND push_due_at<=now() AND (expires_at IS NULL OR expires_at>now())
        AND created_at>now()-interval '1 hour' ORDER BY push_due_at LIMIT 64`)
		if err != nil {
			continue
		}
		for rows.Next() {
			c := pushCandidate{eventType: "question.updated", resource: "session"}
			if rows.Scan(&c.user, &c.decision, &c.revision, &c.resourceID, &c.occurred) == nil {
				select {
				case d.queue <- c:
				default:
				}
			}
		}
		rows.Close()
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
	subject, err := d.subjects.subject(ctx, c.user)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil || subject == "" {
		failure("recipient_lookup_failed")
		return
	}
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
	req := pushRequest(c, n, subject)

	_, err = d.sender.Send(ctx, req)
	if err != nil {
		// Never log upstream error bodies or credentials.
		failure("delivery_failed")
		return
	}
	if d.db != nil {
		_, err = d.db.ExecContext(ctx, `UPDATE decisions SET pushed_at=now(),push_due_at=NULL WHERE user_id=$1 AND id=$2 AND revision=$3`, c.user, c.decision, c.revision)
		if err != nil {
			failure("receipt_failed")
		}
	}
}
