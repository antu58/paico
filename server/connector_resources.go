package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"
)

// Internal storage and the public projection are intentionally separate.
// In particular, a stored JSON object is never copied into an API response.
type connectorSettings struct {
	LegacyWeChatCredential bool     `json:"legacy_wechat_credential,omitempty"`
	LegacyInboundToken     bool     `json:"legacy_inbound_token,omitempty"`
	AllowedSenders         []string `json:"allowed_senders,omitempty"`
	InboundEnabled         bool     `json:"inbound_enabled,omitempty"`
	OutboundEnabled        bool     `json:"outbound_enabled,omitempty"`
	ReplyCallback          bool     `json:"reply_callback,omitempty"`
	Adapter                string   `json:"adapter,omitempty"`
	Permission             string   `json:"permission,omitempty"`
	SessionMode            string   `json:"session_mode,omitempty"`
	RateLimit              int      `json:"rate_limit_per_hour,omitempty"`
	TargetURL              string   `json:"target_url,omitempty"`
	HTTPMethod             string   `json:"http_method,omitempty"`
	SigningHeader          string   `json:"signing_header,omitempty"`
	Events                 []string `json:"events,omitempty"`
}

type connectorSecrets struct {
	SigningSecret string `json:"signing_secret,omitempty"`
}

type connectorRow struct {
	DefaultTopicID     *string           `json:"default_topic_id"`
	TrustMode          string            `json:"trust_mode"`
	PolicyRevision     int64             `json:"policy_revision"`
	BoundSender        string            `json:"bound_sender"`
	BoundChat          string            `json:"bound_chat"`
	BotID              string            `json:"bot_id"`
	PublicID           string            `json:"public_id"`
	InboundCiphertext  string            `json:"inbound_secret_ciphertext"`
	InboundHint        string            `json:"inbound_secret_hint"`
	CallbackCiphertext string            `json:"callback_secret_ciphertext"`
	StoredConfig       json.RawMessage   `json:"stored_config"`
	Deliveries         json.RawMessage   `json:"deliveries"`
	UserID             string            `json:"user_id"`
	ID                 string            `json:"id"`
	Kind               string            `json:"kind"`
	Name               string            `json:"name"`
	AppID              string            `json:"app_id"`
	Encrypted          string            `json:"secret_ciphertext"`
	Enabled            bool              `json:"enabled"`
	Settings           connectorSettings `json:"config"`
	LastTestedAt       *time.Time        `json:"last_tested_at"`
	LastTestOK         *bool             `json:"last_test_ok"`
	LastTestError      string            `json:"last_test_error"`
}

type connectorView struct {
	DefaultTopicID   string          `json:"default_topic_id"`
	TopicUnavailable bool            `json:"topic_unavailable,omitempty"`
	TrustMode        string          `json:"trust_mode"`
	PolicyRevision   int64           `json:"policy_revision"`
	BoundSender      string          `json:"bound_sender,omitempty"`
	BotID            string          `json:"bot_id"`
	InboundSecret    string          `json:"inbound_secret,omitempty"`
	Deliveries       json.RawMessage `json:"deliveries,omitempty"`
	UserID           string          `json:"user_id"`
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	Name             string          `json:"name"`
	AppID            string          `json:"app_id"`
	Enabled          bool            `json:"enabled"`
	Configured       bool            `json:"configured"`
	Status           string          `json:"status"`
	Config           map[string]any  `json:"config"`
	LastTestedAt     *time.Time      `json:"last_tested_at"`
	LastTestOK       *bool           `json:"last_test_ok"`
	LastTestError    string          `json:"last_test_error"`
}

const connectorSelect = `SELECT c.default_topic_id,c.trust_mode,c.policy_revision,c.bound_sender,c.bound_chat,c.user_id,c.bot_id,c.id,c.kind,c.name,c.app_id,c.secret_ciphertext,c.enabled,c.config,c.config AS stored_config,c.last_tested_at,c.last_test_ok,c.last_test_error,
 c.public_id,c.inbound_secret_ciphertext,c.inbound_secret_hint,c.callback_secret_ciphertext,
 CASE WHEN c.kind='webhook' THEN coalesce((SELECT json_agg(d) FROM (
 SELECT id,delivery_id,event_key,(SELECT a.session_id FROM admissions a WHERE a.user_id=d.user_id AND a.id=d.admission_id) AS session_id,status,signature_valid,is_sample,payload_preview,error_message,callback_status,created_at,completed_at FROM bot_webhook_deliveries d
 WHERE webhook_id=c.id AND user_id=c.user_id ORDER BY created_at DESC,id DESC LIMIT 10)d),'[]'::json) END AS deliveries
 FROM connectors c WHERE c.user_id=$1`

func connectorStored(ctx context.Context, q querier, user, key string) connectorRow {
	var c connectorRow
	must(json.Unmarshal(one(ctx, q, connectorSelect+" AND c.id=$2", user, key), &c))
	return c
}

// A failed decryption (for example after an encryption key rotation) must
// not expose credentials or prevent the rest of the workspace from loading.
func (a *app) connectorClear(encrypted string) (clear string, ok bool) {
	defer func() {
		if recover() != nil {
			clear, ok = "", false
		}
	}()
	if encrypted == "" {
		return "", true
	}
	return a.decrypt(encrypted), true
}

func (a *app) connectorSecrets(c connectorRow) (secrets connectorSecrets, ok bool) {
	clear, ok := a.connectorClear(c.Encrypted)
	if !ok || clear == "" {
		return secrets, ok
	}
	ok = json.Unmarshal([]byte(clear), &secrets) == nil
	if !ok {
		secrets = connectorSecrets{}
	}
	return
}

func connectorTestStatus(enabled, configured bool, tested *bool, fallback string) string {
	switch {
	case !enabled:
		return "disabled"
	case !configured:
		return "unconfigured"
	case tested != nil && !*tested:
		return "error"
	case tested != nil && *tested:
		return "connected"
	default:
		return fallback
	}
}

func (a *app) publicConnector(c connectorRow) connectorView {
	v := connectorView{TrustMode: c.TrustMode, PolicyRevision: c.PolicyRevision, BoundSender: c.BoundSender,
		UserID: c.UserID, BotID: c.BotID, ID: c.ID, Kind: c.Kind, Name: c.Name, AppID: c.AppID,
		Enabled: c.Enabled, Config: map[string]any{},
		LastTestOK: c.LastTestOK, LastTestedAt: c.LastTestedAt, LastTestError: c.LastTestError,
	}
	if c.DefaultTopicID == nil {
		v.TopicUnavailable = true
	} else {
		v.DefaultTopicID = *c.DefaultTopicID
	}
	if c.Kind == "webhook" {
		v.AppID = ""
		secret, ok := a.webhookOutboundSecret(c)
		events := c.Settings.Events
		if events == nil {
			events = []string{}
		}
		v.Configured = ok && (c.Settings.InboundEnabled || c.Settings.OutboundEnabled) &&
			(!c.Settings.InboundEnabled || c.PublicID != "" && c.InboundCiphertext != "") &&
			(!c.Settings.OutboundEnabled || c.Settings.TargetURL != "")
		v.Config = map[string]any{"inbound_enabled": c.Settings.InboundEnabled, "outbound_enabled": c.Settings.OutboundEnabled, "reply_callback": c.Settings.ReplyCallback,
			"adapter": c.Settings.Adapter, "permission": "analyze_only", "session_mode": c.Settings.SessionMode, "rate_limit_per_hour": c.Settings.RateLimit,
			"target_url": c.Settings.TargetURL, "http_method": c.Settings.HTTPMethod, "signing_header": c.Settings.SigningHeader, "events": events,
			"has_outbound_secret": secret != ""}
		if c.PublicID != "" {
			v.Config["public_id"] = c.PublicID
			v.Config["inbound_url"] = a.webhookURL(c.PublicID)
			v.Config["inbound_secret_hint"] = c.InboundHint
		}
		v.Deliveries = c.Deliveries
		v.Status = connectorTestStatus(c.Enabled, v.Configured, c.LastTestOK, "configured")
	} else {
		senders := c.Settings.AllowedSenders
		if senders == nil {
			senders = []string{}
		}
		v.Config["allowed_senders"] = senders
		if c.Kind == "wechat" {
			v.AppID = ""
			v.Config["bot_id"] = c.AppID
			v.Config["has_secret"] = c.Encrypted != "" && !c.Settings.LegacyWeChatCredential
		} else {
			v.Config["app_id"] = c.AppID
			v.Config["has_app_secret"] = c.Encrypted != ""
		}
		v.Configured = c.AppID != "" && c.Encrypted != "" && !c.Settings.LegacyWeChatCredential
		switch {
		case !c.Enabled:
			v.Status = "disabled"
		case !v.Configured:
			v.Status = "error"
		default:
			v.Status = a.imManager().State(c.UserID, c.ID)
			if v.Status == "" || v.Status == "disabled" {
				v.Status = "connecting"
			}
		}
	}
	return v
}

func (a *app) connectorFor(ctx context.Context, q querier, user, key string) connectorView {
	return a.publicConnector(connectorStored(ctx, q, user, key))
}

func (a *app) connectorsFor(ctx context.Context, q querier, user, key string) []connectorView {
	query, args := connectorSelect, []any{user}
	if key != "" {
		query += " AND c.bot_id=$2"
		args = append(args, key)
	}
	var rows []connectorRow
	must(json.Unmarshal(many(ctx, q, query+" ORDER BY c.name,c.id", args...), &rows))
	result := make([]connectorView, 0, len(rows))
	for _, c := range rows {
		result = append(result, a.publicConnector(c))
	}
	return result
}

func connectorKind(kind string) bool {
	return kind == "feishu" || kind == "wechat" || kind == "webhook"
}

func connectorSecretInput(i input, key, old string) string {
	raw, present := i[key]
	if !present || string(raw) == "null" {
		return old
	}
	var value string
	require(json.Unmarshal(raw, &value) == nil && len(value) <= 4096 && !strings.ContainsRune(value, 0), 400, "invalid "+key)
	if strings.TrimSpace(value) == "" {
		return old
	}
	return value
}

func validConnectorEvent(event string) bool {
	switch event {
	case "worker.completed", "worker.failed", "schedule.failed", "bot.send":
		return true
	default:
		return false
	}
}

var connectorHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func validConnectorHeader(name string) bool {
	if !connectorHeaderName.MatchString(name) {
		return false
	}
	// Hop-by-hop and HTTP framing headers cannot carry a signature.
	switch strings.ToLower(name) {
	case "host", "content-type", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "te", "proxy-authorization", "proxy-authenticate":
		return false
	}
	return true
}

func (a *app) saveConnector(w http.ResponseWriter, r *http.Request, create bool) {
	a.requireOwner(r)
	p, ctx, i := who(r), r.Context(), readInput(w, r)
	// The owning member comes from the URL. config.bot_id (WeCom only)
	// identifies an account at the provider and is independent of ownership.
	member := safeID(r.PathValue("id"))
	if raw, ok := i["config"]; ok {
		var settings input
		require(json.Unmarshal(raw, &settings) == nil && settings != nil, 400, "invalid config")
		for field, value := range settings {
			if i[field] == nil {
				i[field] = value
			}
			if field == "bot_id" {
				i["wechat_bot_id"] = value
			}
		}
	}
	key := id()
	if !create {
		key = safeID(r.PathValue("connectorId"))
	}
	var view connectorView
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		c := connectorRow{UserID: p.UserID, ID: key, Kind: "feishu", BotID: member, DefaultTopicID: new(string)}
		if !create {
			c = connectorStored(ctx, t, p.UserID, key)
			require(c.BotID == member, 404, "connector not found")
		}
		requireWebhookBot(ctx, t, p.UserID, c.BotID)
		before := c
		if i["default_topic_id"] != nil {
			var topic string
			scheduleString(i, "default_topic_id", &topic)
			require(topic == "" || exists(ctx, t, `SELECT FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3
				AND NOT s.is_main AND s.closed_at IS NULL AND `+internalTopic, p.UserID, member, topic), 400, "default_topic_id: active topic required")
			c.DefaultTopicID = &topic
		}
		if _, ok := i["kind"]; ok {
			kind := configString(i, "kind")
			require(connectorKind(kind) && (create || kind == c.Kind), 400, "invalid connector kind")
			c.Kind = kind
		}
		scheduleString(i, "name", &c.Name)
		require(c.Name != "" && len([]rune(c.Name)) <= 120, 400, "invalid connector name")
		c.Enabled = scheduleBool(i, "enabled", c.Enabled)
		var secret string
		if c.Kind == "webhook" {
			secret = a.applyWebhookConnector(ctx, &c, i, create)
		} else {
			providerField, secretField := "app_id", "app_secret"
			if c.Kind == "wechat" {
				providerField, secretField = "bot_id", "secret"
				if i["wechat_bot_id"] != nil {
					providerField = "wechat_bot_id"
				}
			}
			scheduleString(i, providerField, &c.AppID)
			require(len(c.AppID) <= 256, 400, "invalid provider account")
			if secret := connectorSecretInput(i, secretField, ""); secret != "" {
				c.Encrypted = a.encrypt(secret)
				c.Settings.LegacyWeChatCredential = false
			}
			if raw, ok := i["allowed_senders"]; ok {
				var senders []string
				require(json.Unmarshal(raw, &senders) == nil && senders != nil && len(senders) <= 1000, 400, "invalid allowed_senders")
				seen := map[string]bool{}
				for _, s := range senders {
					require(s != "" && strings.TrimSpace(s) == s && len(s) <= 256 && !strings.ContainsRune(s, 0) && !seen[s], 400, "invalid sender")
					seen[s] = true
				}
				c.Settings.AllowedSenders = senders
			}
			require(!c.Enabled || c.AppID != "" && c.Encrypted != "" && !c.Settings.LegacyWeChatCredential, 400, "provider credentials required")
			require(!c.Enabled || !exists(ctx, t, `SELECT 1 FROM connectors WHERE kind=$1 AND app_id=$2 AND enabled AND (user_id,id)<>($3,$4)`, c.Kind, c.AppID, c.UserID, key), 409, "provider account already connected")
		}
		c.Settings.Permission = ""
		c.TrustMode = trustInput(i, c.TrustMode)
		if c.TrustMode == fullTrust && !create && (!c.Enabled || c.AppID != before.AppID || c.Encrypted != before.Encrypted) {
			// Rotation or disable is always allowed and burns the old proof.
			c.TrustMode = requireApproval
		}
		if c.TrustMode == fullTrust {
			require(!create && c.Kind != "webhook" && c.Enabled && c.AppID == before.AppID && c.Encrypted == before.Encrypted, 400, "verify your private chat first")
			if proof := i.str("binding_code"); proof != "" {
				err := t.QueryRowContext(ctx, `UPDATE connector_inbox SET binding_digest=NULL WHERE user_id=$1 AND connector_id=$2 AND source_app_id=$3
       AND chat_type='p2p' AND binding_digest=$4 AND received_at>clock_timestamp()-interval '5 minutes'
       AND policy_revision=$5 AND sender_id<>'' RETURNING sender_id,external_chat_id`, c.UserID, c.ID, c.AppID, digest(proof), before.PolicyRevision).Scan(&c.BoundSender, &c.BoundChat)
				require(err != sql.ErrNoRows, 400, "invalid or expired private chat verification")
				must(err)
			}
			require(c.BoundSender != "" && c.BoundChat != "", 400, "private chat verification required")
		} else {
			c.BoundSender, c.BoundChat = "", ""
		}
		reset := c.AppID != before.AppID || c.Encrypted != before.Encrypted || c.InboundCiphertext != before.InboundCiphertext || !reflect.DeepEqual(c.Settings, before.Settings)
		args := []any{p.UserID, key, c.Kind, c.Name, c.AppID, c.Enabled, c.Encrypted, string(mustJSON(c.Settings)), c.BotID, c.PublicID, c.InboundCiphertext, c.InboundHint, c.CallbackCiphertext}
		if !create && c.Kind != "webhook" && c.AppID != before.AppID {
			exec(ctx, t, "UPDATE bot_sessions SET im_chat_type=NULL,im_last_activity_at=NULL WHERE im_last_activity_at IS NOT NULL AND user_id=$1 AND connector_id=$2", c.UserID, c.ID)
		}
		if create {
			exec(ctx, t, `INSERT INTO connectors(user_id,id,kind,name,app_id,enabled,secret_ciphertext,config,bot_id,public_id,inbound_secret_ciphertext,inbound_secret_hint,callback_secret_ciphertext,trust_mode,default_topic_id)
       VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12,$13,$14,$15)`, append(args, c.TrustMode, c.DefaultTopicID)...)
		} else {
			exec(ctx, t, `UPDATE connectors SET trust_mode=$15,bound_sender=$16,bound_chat=$17,default_topic_id=$18,name=$4,app_id=$5,enabled=$6,secret_ciphertext=$7,config=$8,
      public_id=NULLIF($10,''),inbound_secret_ciphertext=$11,inbound_secret_hint=$12,callback_secret_ciphertext=$13,updated_at=now(),
      last_tested_at=CASE WHEN $14 THEN NULL ELSE last_tested_at END,last_test_ok=CASE WHEN $14 THEN NULL ELSE last_test_ok END,
      last_test_error=CASE WHEN $14 THEN '' ELSE last_test_error END WHERE user_id=$1 AND id=$2 AND kind=$3 AND bot_id=$9`, append(args, reset, c.TrustMode, c.BoundSender, c.BoundChat, c.DefaultTopicID)...)
		}
		view = a.connectorFor(ctx, t, p.UserID, key)
		view.InboundSecret = secret
	})
	a.imManager().Wake()
	a.webhookDispatcher().signal()
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	if view.InboundSecret != "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	jsonOut(w, status, view)
}

func (a *app) requestConnector(ctx context.Context, q querier, r *http.Request) connectorRow {
	row := connectorStored(ctx, q, who(r).UserID, safeID(r.PathValue("connectorId")))
	require(row.BotID == safeID(r.PathValue("id")), 404, "connector not found")
	return row
}

func (a *app) listBotConnectors(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, user, bot := r.Context(), who(r).UserID, safeID(r.PathValue("id"))
	requireWebhookBot(ctx, a.db, user, bot)
	jsonOut(w, 200, a.connectorsFor(ctx, a.db, user, bot))
}

func (a *app) deleteBotConnector(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, user := r.Context(), who(r).UserID
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		c := a.requestConnector(ctx, t, r)
		changed(ctx, t, "DELETE FROM connectors WHERE user_id=$1 AND bot_id=$2 AND id=$3", user, c.BotID, c.ID)
	})
	a.imManager().Wake()
	w.WriteHeader(204)
}

func (a *app) connectorStatus(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	c := a.publicConnector(a.requestConnector(r.Context(), a.db, r))
	jsonOut(w, 200, map[string]any{"enabled": c.Enabled, "configured": c.Configured, "status": c.Status, "last_test_ok": c.LastTestOK, "last_tested_at": c.LastTestedAt, "last_test_error": c.LastTestError})
}
