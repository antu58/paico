package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	webhookdriver "github.com/antu58/skiff/server/internal/connector/webhook"
)

// Test seams are per application instance, never configurable by a request.
// Production webhook delivery always uses the shared SSRF-safe transport.
type connectorHTTPOptions struct {
	webhookClient  *http.Client
	validateTarget func(context.Context, string) error
}

func (a *app) validateConnectorTarget(ctx context.Context, target string) error {
	if a.connectorHTTP.validateTarget != nil {
		return a.connectorHTTP.validateTarget(ctx, target)
	}
	return validateWebhookCallback(ctx, target)
}

type connectorTestResult struct {
	OK         bool      `json:"ok"`
	Status     string    `json:"status"`
	HTTPStatus int       `json:"http_status,omitempty"`
	Message    string    `json:"message"`
	TestedAt   time.Time `json:"tested_at"`
}

func connectorHTTPFailure(code int) connectorTestResult {
	return connectorTestResult{HTTPStatus: code, Message: fmt.Sprintf("连接测试失败：HTTP %d", code)}
}

func (a *app) deliverConnectorWebhook(ctx context.Context, c connectorRow, body []byte) connectorTestResult {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if !c.Enabled || !c.Settings.OutboundEnabled {
		return connectorTestResult{Message: "出站推送已关闭"}
	}
	secret, valid := a.webhookOutboundSecret(c)
	if !valid || !validConnectorHeader(c.Settings.SigningHeader) || c.Settings.TargetURL == "" {
		return connectorTestResult{Message: "Webhook 配置无效"}
	}
	if a.validateConnectorTarget(ctx, c.Settings.TargetURL) != nil {
		return connectorTestResult{Message: "Webhook 目标必须是公网 HTTPS 地址"}
	}
	client := a.connectorHTTP.webhookClient
	if client == nil {
		var closeClient func()
		client, closeClient = webhookdriver.Client()
		defer closeClient()
	}
	status, err := webhookdriver.Deliver(ctx, client, c.Settings.HTTPMethod, c.Settings.TargetURL, c.Settings.SigningHeader, secret, body)
	if err != nil {
		return connectorTestResult{Message: "Webhook 请求失败或超时"}
	}
	if status < 200 || status >= 300 {
		return connectorHTTPFailure(status)
	}
	return connectorTestResult{OK: true, HTTPStatus: status, Message: "Webhook 连接成功"}
}

func (a *app) testConnectorRemote(ctx context.Context, c connectorRow) connectorTestResult {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if !a.publicConnector(c).Configured {
		return connectorTestResult{Message: "连接器配置不完整"}
	}
	if c.Kind == "webhook" {
		if !c.Settings.OutboundEnabled {
			secret, ok := a.connectorClear(c.InboundCiphertext)
			sample := []byte(webhookSampleBody)
			now := time.Now()
			ok = ok && c.PublicID != "" && c.Settings.InboundEnabled && webhookdriver.Verify(c.Settings.Adapter, secret, webhookdriver.SampleHeaders(c.Settings.Adapter, secret, "self-check", sample, now), sample, now)
			if ok {
				return connectorTestResult{OK: true, Message: "入站地址与样例签名校验通过"}
			}
			return connectorTestResult{Message: "入站配置或签名无效"}
		}
		return a.deliverConnectorWebhook(ctx, c, mustJSON(map[string]any{"event": "connector.test", "connector_id": c.ID, "occurred_at": time.Now().UTC()}))
	}
	return a.testIM(ctx, c)
}

func (a *app) testConnector(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	c := a.requestConnector(ctx, a.db, r)
	key := c.ID
	result := a.testConnectorRemote(ctx, c)
	result.TestedAt = time.Now().UTC().Truncate(time.Microsecond)
	errMessage := ""
	if !result.OK {
		errMessage = result.Message
	}
	// Do not hold a transaction/account lock across remote I/O. A concurrent
	// credential/config edit cannot inherit the result of an older test.
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		res, err := t.ExecContext(ctx, `UPDATE connectors SET last_tested_at=$3,last_test_ok=$4,last_test_error=$5,updated_at=now()
		 WHERE user_id=$1 AND id=$2 AND app_id=$6 AND secret_ciphertext=$7 AND config=$8::jsonb AND kind=$9 AND enabled=$10 AND inbound_secret_ciphertext=$11`,
			p.UserID, key, result.TestedAt, result.OK, errMessage, c.AppID, c.Encrypted, string(c.StoredConfig), c.Kind, c.Enabled, c.InboundCiphertext)
		must(err)
		count, err := res.RowsAffected()
		must(err)
		require(count == 1, 409, "connector configuration changed during test")
		current := a.connectorFor(ctx, t, p.UserID, key)
		result.Status = current.Status
	})
	jsonOut(w, 200, result)
}

// The database enqueues a small, credential-free event in the same transaction
// as the originating fact. A separate consumer claims one row at a time and
// delivers outside the transaction. Recheck enabled/subscription at claim.
func (a *app) workConnectorWebhook(ctx context.Context) bool {
	var c connectorRow
	var payload []byte
	var event string
	worked := false
	tx(ctx, a.db, func(t *sql.Tx) {
		var queueID int64
		var user, connector string
		err := t.QueryRowContext(ctx, `SELECT id,user_id,connector_id,event,payload FROM connector_webhook_queue ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).
			Scan(&queueID, &user, &connector, &event, &payload)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		worked = true
		// No user lock is required here: the queue FK handles deletion and
		// we never acquire an account lock while holding the queue row.
		var settings []byte
		err = t.QueryRowContext(ctx, `SELECT user_id,id,kind,config,secret_ciphertext,callback_secret_ciphertext,enabled FROM connectors
		 WHERE user_id=$1 AND id=$2 AND kind='webhook' AND enabled AND config @> '{"outbound_enabled":true}' AND config->'events' ? $3
             AND EXISTS (SELECT 1 FROM bots b WHERE (b.user_id,b.id)=(connectors.user_id,connectors.bot_id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, user, connector, event).
			Scan(&c.UserID, &c.ID, &c.Kind, &settings, &c.Encrypted, &c.CallbackCiphertext, &c.Enabled)
		if err != sql.ErrNoRows {
			must(err)
			must(json.Unmarshal(settings, &c.Settings))
		}
		exec(ctx, t, `DELETE FROM connector_webhook_queue WHERE id=$1`, queueID)
	})
	if c.ID != "" {
		if result := a.deliverConnectorWebhook(ctx, c, payload); !result.OK {
			log.Print("connector webhook delivery failed")
		}
	}
	return worked
}

func (a *app) runConnectorWebhooks(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		worked := func() (worked bool) {
			defer func() {
				if recover() != nil {
					log.Print("connector webhook queue processing failed")
				}
			}()
			return a.workConnectorWebhook(ctx)
		}()
		if !worked {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}
}
