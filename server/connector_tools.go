package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/antu58/paico/server/internal/connector"
)

// A target is a live member session learned from an authenticated provider
// message. Applications and model tools never supply provider chat IDs.
const activeConnectorTarget = `FROM connector_conversations v JOIN bot_sessions s
 ON (s.user_id,s.bot_id,s.id)=(v.user_id,v.bot_id,v.session_id)
 WHERE v.user_id=c.user_id AND v.bot_id=c.bot_id AND v.connector_id=c.id
 AND v.last_activity_at>now()-interval '12 hours' AND s.closed_at IS NULL AND s.deleting_at IS NULL`

// Approval, admission and the delivery worker must fingerprint the same
// snapshot. Bind ciphertext (including the legacy callback override), never
// place credentials or a URL in the card or the outbox.
const connectorDeliveryFields = `c.user_id,c.bot_id,c.id,c.kind,c.name,c.app_id,c.enabled,c.config,c.secret_ciphertext,c.callback_secret_ciphertext`

func (c connectorRow) destinationFingerprint(session, chat, title string) string {
	s := c.Settings
	return digest(string(mustJSON([]string{c.UserID, c.BotID, c.ID, c.Kind, c.Name, c.AppID, session, chat, title,
		s.TargetURL, s.HTTPMethod, s.SigningHeader, c.Encrypted, c.CallbackCiphertext})))
}

// Encoding a string map in key order makes this stable across JSONB round trips.
func approvedWebhookDigest(destination string, payload map[string]string) string {
	return digest(destination + ":" + string(mustJSON(payload)))
}

// Resolve both the owner-visible label and a server-only fingerprint. Verify
// it again under userLock before queueing or capturing the IM destination.
func connectorDestination(ctx context.Context, q querier, c callContext, i input) (string, string) {
	key, session := safeID(i.str("connector_id")), i.str("session_id")
	var row connectorRow
	var chat, title string
	err := q.QueryRowContext(ctx, `SELECT `+connectorDeliveryFields+`,
	coalesce(d.external_chat_id,''),coalesce(d.title,'') FROM connectors c
	LEFT JOIN LATERAL (SELECT v.external_chat_id,s.title `+activeConnectorTarget+` AND v.session_id=$4) d ON true
	WHERE c.user_id=$1 AND c.bot_id=$2 AND c.id=$3 AND c.enabled AND
	((c.kind='webhook' AND $4='' AND c.config @> '{"outbound_enabled":true}' AND c.config->'events' ? 'bot.send')
	OR (c.kind<>'webhook' AND d.external_chat_id IS NOT NULL))`, c.Actor.UserID, c.Bot, key, session).Scan(
		&row.UserID, &row.BotID, &row.ID, &row.Kind, &row.Name, &row.AppID, &row.Enabled, &row.StoredConfig, &row.Encrypted, &row.CallbackCiphertext, &chat, &title)
	require(err != sql.ErrNoRows, 403, "active connector destination required")
	must(err)
	must(json.Unmarshal(row.StoredConfig, &row.Settings))
	name := strings.Join(strings.Fields(row.Name), " ")
	label := textPreview(name, 96)
	if title != "" {
		label = textPreview(name, 40) + " / " + textPreview(strings.Join(strings.Fields(title), " "), 53)
	}
	return label, row.destinationFingerprint(session, chat, title)
}

func (a *app) connectorTool(ctx context.Context, w http.ResponseWriter, tool string, call callContext, i input, token, approvedDestination string) {
	user, bot := call.Actor.UserID, call.Bot
	if tool == "list_connectors" {
		collaborationCapability(ctx, a.db, call)
		jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, `SELECT c.id,c.name,c.kind,
   (c.kind='webhook' AND c.config @> '{"outbound_enabled":true}' AND c.config->'events' ? 'bot.send') AS outbound_webhook,
   COALESCE((SELECT json_agg(dest) FROM (SELECT v.session_id,s.title,v.chat_type,v.last_activity_at `+activeConnectorTarget+` ORDER BY v.last_activity_at DESC) dest),'[]') AS conversations
   FROM connectors c WHERE c.user_id=$1 AND c.bot_id=$2 AND c.enabled ORDER BY c.name,c.id`, user, bot)})
		return
	}
	key := safeID(i.str("connector_id"))
	body := i.str("text")
	require(body != "" && len([]rune(body)) <= 8000, 400, "text must contain 1–8000 characters")
	body = a.connectorText(body, token)
	var delivery connector.Delivery
	var webhook bool
	session := i.str("session_id")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		collaborationCapability(ctx, t, call)
		_, actual := connectorDestination(ctx, t, call, i)
		require(approvedDestination == actual, 403, "destination approval required")
		var kind, appID string
		err := t.QueryRowContext(ctx, "SELECT kind,app_id FROM connectors WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND enabled", user, bot, key).Scan(&kind, &appID)
		require(err != sql.ErrNoRows, 403, "connector access denied")
		must(err)
		if kind == "webhook" {
			webhook = true
			require(session == "", 400, "webhook target does not take a session")
			require(exists(ctx, t, `SELECT 1 FROM connectors WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND enabled AND config @> '{"outbound_enabled":true}' AND config->'events' ? 'bot.send'`, user, bot, key), 403, "webhook does not subscribe to bot.send")
			payload := map[string]string{"event": "bot.send", "connector_id": key, "bot_id": bot, "text": body, "occurred_at": time.Now().UTC().Format(time.RFC3339Nano)}
			payload["_skiff_approval"] = approvedWebhookDigest(approvedDestination, payload)
			exec(ctx, t, "INSERT INTO connector_webhook_queue(user_id,connector_id,event,payload) VALUES($1,$2,'bot.send',$3)", user, key, string(mustJSON(payload)))
			return
		}
		safeID(session)
		err = t.QueryRowContext(ctx, `SELECT v.external_chat_id FROM connectors c
    JOIN LATERAL (SELECT v.external_chat_id `+activeConnectorTarget+` AND v.session_id=$4) v ON true
    WHERE c.user_id=$1 AND c.bot_id=$2 AND c.id=$3`, user, bot, key, session).Scan(&delivery.ChatID)
		require(err != sql.ErrNoRows, 403, "active conversation required")
		must(err)
		delivery.AppID, delivery.Text, delivery.DeliveryID = appID, body, id()
	})
	if webhook {
		jsonOut(w, http.StatusAccepted, map[string]string{"status": "queued"})
		return
	}
	require(a.imManager().Send(ctx, user, key, delivery) == nil, 502, "IM delivery failed")
	// A successful push is activity in this window. A close during remote I/O
	// can remove the mapping; updating it never reopens or recreates the session.
	exec(ctx, a.db, "UPDATE connector_conversations SET last_activity_at=clock_timestamp() WHERE user_id=$1 AND bot_id=$2 AND connector_id=$3 AND session_id=$4", user, bot, key, session)
	jsonOut(w, 200, map[string]string{"status": "sent"})
}

var connectorURLCredentials = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s/@]+:[^\s/@]+@`)

// Preserve message formatting while removing recognizable secrets and the
// exact turn capability before releasing text to an external service.
func (a *app) connectorText(body, token string) string {
	body = strings.ReplaceAll(redactWebhookText(body, a.runtimeSecret), "\x00", "")
	if token != "" {
		body = strings.ReplaceAll(body, token, "[redacted]")
	}
	for _, env := range os.Environ() {
		key, value, _ := strings.Cut(env, "=")
		if len(value) >= 8 && (strings.HasSuffix(key, "_TOKEN") || strings.HasSuffix(key, "_SECRET") || strings.HasSuffix(key, "_KEY") || strings.HasSuffix(key, "_PASSWORD")) {
			body = strings.ReplaceAll(body, value, "[redacted]")
		}
	}
	body = connectorURLCredentials.ReplaceAllString(body, "[redacted]@")
	body = collabCredentialField.ReplaceAllString(body, "${1}[redacted]")
	return collabSecretPattern.ReplaceAllString(body, "[redacted]")
}
