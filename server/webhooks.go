package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

type webhookConfig struct {
	TrustMode          string  `json:"trust_mode"`
	PolicyRevision     int64   `json:"policy_revision"`
	LegacyInboundToken bool    `json:"legacy_inbound_token"`
	ID                 string  `json:"id"`
	UserID             string  `json:"user_id"`
	BotID              string  `json:"bot_id"`
	PublicID           string  `json:"public_id"`
	Name               string  `json:"name"`
	Adapter            string  `json:"adapter"`
	Permission         string  `json:"permission"`
	SessionMode        string  `json:"session_mode"`
	CallbackURL        string  `json:"callback_url"`
	RateLimit          int     `json:"rate_limit_per_hour"`
	Enabled            bool    `json:"enabled"`
	SecretCiphertext   string  `json:"secret_ciphertext"`
	SecretHint         string  `json:"secret_hint"`
	DefaultSessionID   *string `json:"default_session_id"`
}

const webhookSource = `(SELECT id,user_id,bot_id,public_id,name,config->>'adapter' AS adapter,'analyze_only'::text AS permission,
       config @> '{"legacy_inbound_token":true}' AS legacy_inbound_token,
       config->>'session_mode' AS session_mode,(config->>'rate_limit_per_hour')::integer AS rate_limit_per_hour,
       CASE WHEN enabled AND config @> '{"outbound_enabled":true,"reply_callback":true}'
            THEN config->>'target_url' ELSE '' END AS callback_url,
       enabled AND config @> '{"inbound_enabled":true}' AS enabled,
       inbound_secret_ciphertext AS secret_ciphertext,inbound_secret_hint AS secret_hint,
       default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,total_calls,created_at,updated_at,trust_mode,policy_revision
FROM connectors WHERE kind='webhook' AND public_id IS NOT NULL) w`
const webhookConfigSelect = `SELECT w.user_id,w.id,w.bot_id,w.trust_mode,w.policy_revision,w.public_id,w.name,w.adapter,w.permission,
 w.session_mode,w.callback_url,w.rate_limit_per_hour,w.enabled,w.secret_hint,w.secret_ciphertext,w.default_session_id,w.legacy_inbound_token
 FROM ` + webhookSource + ` JOIN bots b ON (b.user_id,b.id)=(w.user_id,w.bot_id) WHERE b.deleted_at IS NULL AND b.deleting_at IS NULL`

func (a *app) webhookURL(publicID string) string {
	// The issuer is the configured external gateway origin in both deployments,
	// never a Host or forwarded header supplied by the client.
	return strings.TrimRight(a.issuer, "/") + "/api/v1/webhooks/inbound/" + publicID
}

func webhookByID(ctx context.Context, q querier, user, bot, key string) webhookConfig {
	var c webhookConfig
	must(json.Unmarshal(one(ctx, q, webhookConfigSelect+" AND w.user_id=$1 AND w.bot_id=$2 AND w.id=$3", user, bot, key), &c))
	return c
}

func webhookByPublicID(ctx context.Context, q querier, publicID string) webhookConfig {
	var c webhookConfig
	must(json.Unmarshal(one(ctx, q, webhookConfigSelect+" AND w.public_id=$1", publicID), &c))
	return c
}

func requireWebhookBot(ctx context.Context, q querier, user, bot string) {
	require(exists(ctx, q, `SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL AND EXISTS(SELECT FROM users WHERE id=$1 AND deleted_at IS NULL)`, user, bot), 404, "Pai not found")
}
func webhookFields(i input, allowed ...string) {
	for k := range i {
		ok := false
		for _, field := range allowed {
			ok = ok || k == field
		}
		require(ok, 400, "unsupported webhook field: "+k)
	}
}

func applyWebhookInput(ctx context.Context, c *webhookConfig, i input) {
	scheduleString(i, "name", &c.Name)
	scheduleString(i, "adapter", &c.Adapter)
	c.TrustMode = trustInput(i, c.TrustMode)
	require(c.TrustMode != fullTrust, 400, "private chat verification required")
	c.Permission = "analyze_only"
	scheduleString(i, "session_mode", &c.SessionMode)
	scheduleString(i, "callback_url", &c.CallbackURL)
	c.Enabled = scheduleBool(i, "enabled", c.Enabled)
	if value, ok := i["rate_limit_per_hour"]; ok {
		require(string(value) != "null" && json.Unmarshal(value, &c.RateLimit) == nil, 400, "invalid rate_limit_per_hour")
	}
	require(c.Name != "" && utf8.RuneCountInString(c.Name) <= 120 && !strings.ContainsRune(c.Name, 0), 400, "name must contain 1–120 characters")
	switch c.Adapter {
	case "standard", "github", "gitlab", "sentry", "linear", "pagerduty", "stripe":
	default:
		fail(400, "invalid adapter")
	}
	require(c.Permission == "analyze_only" || c.Permission == "auto_dispatch", 400, "invalid permission")
	require(c.SessionMode == "reuse" || c.SessionMode == "new_each", 400, "invalid session_mode")
	require(c.RateLimit >= 1 && c.RateLimit <= 300, 400, "rate_limit_per_hour must be 1–300")
	// Validation can involve DNS; handlers perform it before the account lock.
	if _, ok := i["callback_url"]; ok {
		require(validateWebhookCallback(ctx, c.CallbackURL) == nil, 400, "callback_url must be a public HTTPS URL")
	}
}

func webhookSecret(i input, generate bool) string {
	raw, ok := i["secret"]
	if !ok {
		if generate {
			return "whsec_" + id()
		}
		return ""
	}
	var secret string
	require(string(raw) != "null" && json.Unmarshal(raw, &secret) == nil, 400, "invalid secret")
	if secret == "" && generate {
		return "whsec_" + id()
	}
	require(utf8.RuneCountInString(secret) >= 8 && utf8.RuneCountInString(secret) <= 512 && strings.TrimSpace(secret) == secret && strings.IndexFunc(secret, unicode.IsControl) < 0, 400, "secret must contain 8–512 non-control characters")
	return secret
}

func (a *app) setWebhookSecret(c *webhookConfig, secret string) {
	c.SecretCiphertext = a.encrypt(secret)
	runes := []rune(secret)
	c.SecretHint = "••••" + string(runes[len(runes)-4:])
}

type webhookAdmission struct {
	result     protocol.BotWebhookAccepted
	status     int
	message    string
	retryAfter int
}

const inboundWebhook = `user_id=$1 AND bot_id=$2 AND id=$3 AND kind='webhook' AND public_id IS NOT NULL`

func updateWebhookCall(ctx context.Context, t *sql.Tx, c webhookConfig, task, status string, valid any, session any, now time.Time) {
	changed(ctx, t, `UPDATE connectors SET last_called_at=$4,last_signature_valid=$5,last_status=$6,last_session_id=COALESCE($7::text,last_session_id),last_delivery_id=$8,total_calls=total_calls+1,updated_at=$4 WHERE `+inboundWebhook, c.UserID, c.BotID, c.ID, now, valid, status, session, task)
}

func webhookRateLimit(ctx context.Context, t *sql.Tx, c webhookConfig, now time.Time) int {
	cutoff := now.Add(-time.Hour)
	exec(ctx, t, `DELETE FROM bot_webhook_admissions WHERE user_id=$1 AND called_at<=$2`, c.UserID, cutoff)
	var account, entry int
	var oldestAccount, oldestEntry sql.NullTime
	// If a limit is lowered, wait until enough admissions (not just the
	// oldest) expire. OFFSET uses the current count and limit.
	must(t.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE webhook_id=$2) FROM bot_webhook_admissions WHERE user_id=$1`, c.UserID, c.ID).Scan(&account, &entry))
	if account >= 300 {
		must(t.QueryRowContext(ctx, `SELECT called_at FROM bot_webhook_admissions WHERE user_id=$1 ORDER BY called_at OFFSET $2 LIMIT 1`, c.UserID, account-300).Scan(&oldestAccount))
	}
	if entry >= c.RateLimit {
		must(t.QueryRowContext(ctx, `SELECT called_at FROM bot_webhook_admissions WHERE user_id=$1 AND webhook_id=$2 ORDER BY called_at OFFSET $3 LIMIT 1`, c.UserID, c.ID, entry-c.RateLimit).Scan(&oldestEntry))
	}
	retryAt := oldestAccount.Time
	if oldestEntry.Valid && oldestEntry.Time.After(retryAt) {
		retryAt = oldestEntry.Time
	}
	if !retryAt.IsZero() {
		return max(1, int(math.Ceil(retryAt.Add(time.Hour).Sub(now).Seconds())))
	}
	exec(ctx, t, `INSERT INTO bot_webhook_admissions(user_id,webhook_id,called_at) VALUES($1,$2,$3)`, c.UserID, c.ID, now)
	return 0
}

func (a *app) webhookSession(ctx context.Context, t *sql.Tx, c webhookConfig, event string) string {
	var session string
	if event != "" {
		err := t.QueryRowContext(ctx, `SELECT session_id FROM bot_webhook_deliveries WHERE event_bound_at IS NOT NULL AND webhook_id=$1 AND event_key=$2`, c.ID, event).Scan(&session)
		if err != sql.ErrNoRows {
			must(err)
		}
	} else if c.SessionMode == "reuse" && c.DefaultSessionID != nil {
		session = *c.DefaultSessionID
	}
	if session != "" && exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND deleting_at IS NULL AND closed_at IS NULL`, c.UserID, c.BotID, session) {
		return session
	}
	var p actor
	p.UserID = c.UserID
	must(t.QueryRowContext(ctx, `SELECT subject FROM users WHERE id=$1`, c.UserID).Scan(&p.Subject))
	session = a.createChatSession(ctx, t, p, c.BotID, "Webhook · "+textPreview(c.Name, 80))
	exec(ctx, t, `UPDATE bot_sessions SET connector_id=$2,connector_kind='webhook' WHERE id=$1`, session, c.ID)
	if event != "" {
		exec(ctx, t, `UPDATE bot_webhook_deliveries SET event_bound_at=NULL WHERE webhook_id=$1 AND event_key=$2 AND event_bound_at IS NOT NULL`, c.ID, event)
	} else if c.SessionMode == "reuse" {
		changed(ctx, t, `UPDATE connectors SET default_session_id=$4 WHERE `+inboundWebhook, c.UserID, c.BotID, c.ID, session)
	}
	return session
}

// All authenticated and owner-generated samples use this exact admission
// transaction. Account locking makes deduplication, quota and session mapping
// atomic with concurrent deliveries, credential changes and member deletion.
func (a *app) admitWebhook(ctx context.Context, t *sql.Tx, c webhookConfig, headers http.Header, body []byte, sample bool, now time.Time) webhookAdmission {
	task := "task_" + id()[:24]
	if !activeUser(ctx, t, c.UserID) {
		return webhookAdmission{status: 403, message: "webhook disabled"}
	}
	if !c.Enabled {
		updateWebhookCall(ctx, t, c, "", "disabled", nil, nil, now)
		return webhookAdmission{status: 403, message: "webhook disabled"}
	}
	secret := a.decrypt(c.SecretCiphertext)
	if sample {
		headers = webhookdriver.SampleHeaders(c.Adapter, secret, task, body, now)
	}
	recordRejected := func(status string, valid bool, errorMessage string) {
		exec(ctx, t, `INSERT INTO bot_webhook_deliveries(id,webhook_id,user_id,bot_id,status,signature_valid,is_sample,error_message,created_at,completed_at)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`, task, c.ID, c.UserID, c.BotID, status, valid, sample, errorMessage, now)
		updateWebhookCall(ctx, t, c, task, status, valid, nil, now)
	}
	verify := webhookdriver.Verify
	if c.LegacyInboundToken {
		verify = webhookdriver.VerifyLegacy
	}
	if !verify(c.Adapter, secret, headers, body, now) {
		recordRejected("rejected_signature", false, "Invalid webhook signature")
		return webhookAdmission{status: 401, message: "invalid webhook signature"}
	}
	obj := webhookdriver.DecodeObject(body)
	delivery, event := webhookdriver.IDs(c.Adapter, headers, obj)
	delivery, event = webhookSafeKey(delivery, secret), webhookSafeKey(event, secret)
	if delivery != "" {
		var existing, status, prior string
		var session sql.NullString
		err := t.QueryRowContext(ctx, `SELECT id,COALESCE(session_id,''),status,request_digest FROM bot_webhook_deliveries WHERE webhook_id=$1 AND delivery_id=$2`, c.ID, delivery).Scan(&existing, &session, &status, &prior)
		if err == nil {
			if prior != "" && prior != digest(string(body)) {
				return webhookAdmission{status: 409, message: "delivery id already used"}
			}
			updateWebhookCall(ctx, t, c, existing, status, true, session, now)
			return webhookAdmission{status: 202, result: protocol.BotWebhookAccepted{TaskID: existing, WebhookID: c.ID, SessionID: session.String, Status: "accepted", Deduplicated: true}}
		}
		mustUnlessNoRows(err)
	}
	if retry := webhookRateLimit(ctx, t, c, now); retry > 0 {
		recordRejected("rate_limited", true, "Webhook rate limit exceeded")
		return webhookAdmission{status: 429, message: "webhook rate limit exceeded", retryAfter: retry}
	}
	diagnostic := sample || headers.Get("X-GitHub-Event") == "ping" || headers.Get("X-Gitlab-Event") == "System Hook" || obj["type"] == "url_verification"
	goal, ok := webhookGoal(obj, body, secret)
	if !diagnostic && !ok {
		recordRejected("rejected_payload", true, "Incomplete or oversized request")
		return webhookAdmission{status: 400, message: "invalid request body"}
	}
	session := a.webhookSession(ctx, t, c, event)
	status := "waiting"
	if diagnostic {
		status = "succeeded"
	}
	exec(ctx, t, `INSERT INTO bot_webhook_deliveries(id,webhook_id,user_id,bot_id,delivery_id,event_key,session_id,status,signature_valid,is_sample,payload_preview,created_at,request_digest,completed_at,event_bound_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,$9,$10,$11,$12,CASE WHEN $9 THEN $11::timestamptz END,CASE WHEN $6<>'' AND NOT EXISTS(SELECT FROM bot_webhook_deliveries WHERE webhook_id=$2 AND event_key=$6 AND event_bound_at IS NOT NULL) THEN $11 END)`, task, c.ID, c.UserID, c.BotID, delivery, event, session, status, diagnostic, webhookPreview(obj, body, secret), now, digest(string(body)))
	updateWebhookCall(ctx, t, c, task, status, true, session, now)
	if !diagnostic {
		mode := requireApproval
		if c.TrustMode == botJudged && delivery != "" && c.Adapter == "standard" && headers.Get("webhook-signature") != "" && headers.Get("webhook-id") == delivery {
			mode = botJudged
		}
		a.intake(ctx, t, c.UserID, c.BotID, "webhook", c.ID, task, session, mode, c.Adapter, a.connectorText(goal, ""))
	}
	return webhookAdmission{status: 202, result: protocol.BotWebhookAccepted{TaskID: task, WebhookID: c.ID, SessionID: session, Status: "accepted"}}
}

func mustUnlessNoRows(err error) {
	if err != sql.ErrNoRows {
		must(err)
	}
}

func (a *app) writeWebhookAdmission(w http.ResponseWriter, admission webhookAdmission) {
	if admission.status == 202 {
		a.webhookDispatcher().signal()
		jsonOut(w, 202, admission.result)
		return
	}
	if admission.retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(admission.retryAfter))
	}
	jsonOut(w, admission.status, map[string]string{"error": admission.message})
}

func (a *app) receiveBotWebhook(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	require(err == nil && net.ParseIP(host) != nil && net.ParseIP(host).Equal(net.ParseIP(a.gatewayIP)), 401, "trusted gateway required")
	ctx, publicID := r.Context(), r.PathValue("publicId")
	// Resolve existence before reading untrusted body data. The locked lookup
	// below is authoritative if deletion races this request.
	c := webhookByPublicID(ctx, a.db, publicID)
	if !c.Enabled {
		var disabled webhookAdmission
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, c.UserID)
			c = webhookByPublicID(ctx, t, publicID)
			if !c.Enabled {
				disabled = a.admitWebhook(ctx, t, c, nil, nil, false, time.Now())
			}
		})
		if disabled.status != 0 {
			a.writeWebhookAdmission(w, disabled)
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			fail(413, "webhook body exceeds 1 MiB")
		}
		fail(400, "invalid webhook body")
	}
	var admission webhookAdmission
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.UserID)
		c = webhookByPublicID(ctx, t, publicID)
		admission = a.admitWebhook(ctx, t, c, r.Header, body, false, time.Now())
	})
	a.writeWebhookAdmission(w, admission)
}

func (a *app) testInboundSample(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot, key := who(r), r.Context(), safeID(r.PathValue("id")), safeID(r.PathValue("connectorId"))
	var admission webhookAdmission
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		c := webhookByID(ctx, t, p.UserID, bot, key)
		admission = a.admitWebhook(ctx, t, c, nil, []byte(webhookSampleBody), true, time.Now())
	})
	a.writeWebhookAdmission(w, admission)
}
