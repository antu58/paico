package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

// Update the unified row in memory. The caller stores it under the owning
// account lock, together with the newly minted credential and public ID.
func (a *app) applyWebhookConnector(ctx context.Context, c *connectorRow, i input, create bool) string {
	s := &c.Settings
	if create || s.Adapter == "" {
		s.Adapter = "standard"
		s.Permission = "analyze_only"
		s.SessionMode = "reuse"
		s.RateLimit = 60
	}
	s.Permission = "analyze_only"
	if s.HTTPMethod == "" {
		s.HTTPMethod = "POST"
	}
	if s.SigningHeader == "" {
		s.SigningHeader = "X-Skiff-Signature-256"
	}
	s.InboundEnabled = scheduleBool(i, "inbound_enabled", s.InboundEnabled)
	s.OutboundEnabled = scheduleBool(i, "outbound_enabled", s.OutboundEnabled)
	s.ReplyCallback = scheduleBool(i, "reply_callback", s.ReplyCallback)
	require(s.InboundEnabled || s.OutboundEnabled, 400, "at least one webhook direction is required")
	inbound := webhookConfig{Name: c.Name, Adapter: s.Adapter, Permission: s.Permission, SessionMode: s.SessionMode, RateLimit: s.RateLimit}
	applyWebhookInput(ctx, &inbound, i)
	s.Adapter, s.Permission, s.SessionMode, s.RateLimit = inbound.Adapter, inbound.Permission, inbound.SessionMode, inbound.RateLimit
	oldURL := s.TargetURL
	scheduleString(i, "target_url", &s.TargetURL)
	scheduleString(i, "http_method", &s.HTTPMethod)
	scheduleString(i, "signing_header", &s.SigningHeader)
	if s.OutboundEnabled {
		require(s.TargetURL != "", 400, "target_url is required")
	}
	if s.TargetURL != "" && (s.TargetURL != oldURL || s.OutboundEnabled) {
		require(a.validateConnectorTarget(ctx, s.TargetURL) == nil, 400, "target_url must be a public HTTPS URL")
	}
	require(s.HTTPMethod == "POST" || s.HTTPMethod == "PUT", 400, "invalid http_method")
	require(validConnectorHeader(s.SigningHeader), 400, "invalid signing_header")
	if raw, ok := i["events"]; ok {
		var events []string
		require(json.Unmarshal(raw, &events) == nil && events != nil, 400, "invalid events")
		seen := map[string]bool{}
		for _, event := range events {
			require(validConnectorEvent(event) && !seen[event], 400, "invalid or duplicate event")
			seen[event] = true
		}
		s.Events = events
	}
	key := "outbound_secret"
	if _, ok := i[key]; !ok {
		key = "signing_secret"
	}
	if _, ok := i[key]; ok {
		var secret string
		require(json.Unmarshal(i[key], &secret) == nil && len(secret) <= 4096, 400, "invalid outbound_secret")
		c.Encrypted = ""
		c.CallbackCiphertext = ""
		if secret != "" {
			c.Encrypted = a.encrypt(string(mustJSON(connectorSecrets{SigningSecret: secret})))
		}
	}
	if s.InboundEnabled && c.PublicID == "" {
		c.PublicID = "wh_" + id()
		secret := webhookSecret(nil, true)
		a.setWebhookSecret(&inbound, secret)
		c.InboundCiphertext, c.InboundHint = inbound.SecretCiphertext, inbound.SecretHint
		return secret
	}
	return ""
}

func (a *app) webhookOutboundSecret(c connectorRow) (string, bool) {
	if c.CallbackCiphertext != "" {
		return a.connectorClear(c.CallbackCiphertext)
	}
	s, ok := a.connectorSecrets(c)
	return s.SigningSecret, ok
}

func (a *app) rotateWebhookConnector(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx := r.Context()
	var values input
	if r.ContentLength != 0 && r.Body != http.NoBody {
		values = readInputLimit(w, r, 8<<10)
		webhookFields(values, "inbound_secret")
	}
	secretInput := input{}
	if raw, ok := values["inbound_secret"]; ok {
		secretInput["secret"] = raw
	}
	secret := webhookSecret(secretInput, true)
	var v connectorView
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, who(r).UserID)
		c := a.requestConnector(ctx, t, r)
		require(c.Kind == "webhook" && c.Settings.InboundEnabled && c.PublicID != "", 400, "inbound webhook required")
		in := webhookConfig{}
		a.setWebhookSecret(&in, secret)
		exec(ctx, t, `UPDATE connectors SET inbound_secret_ciphertext=$3,inbound_secret_hint=$4,updated_at=now() WHERE user_id=$1 AND id=$2`, c.UserID, c.ID, in.SecretCiphertext, in.SecretHint)
		v = a.connectorFor(ctx, t, c.UserID, c.ID)
		v.InboundSecret = secret
	})
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, 200, v)
}
