package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type webhookDispatcher struct {
	app          *app
	callbackWake chan struct{}
}

func (a *app) webhookDispatcher() *webhookDispatcher {
	a.webhookOnce.Do(func() {
		a.webhookQueue = &webhookDispatcher{app: a, callbackWake: make(chan struct{}, 1)}
	})
	return a.webhookQueue
}

func signalWebhook(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (d *webhookDispatcher) signal() {
	signalWebhook(d.callbackWake)
	d.app.foregroundDispatcher().signal()
}

func (d *webhookDispatcher) run(ctx context.Context) {
	var wg sync.WaitGroup
	start := func(n int, wake chan struct{}, work func(context.Context) bool) {
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ticker := time.NewTicker(2 * time.Second)
				defer ticker.Stop()
				for ctx.Err() == nil {
					didWork := func() (done bool) {
						defer func() {
							if v := recover(); v != nil {
								log.Printf("webhook queue error: %T", v)
							}
						}()
						return work(ctx)
					}()
					if didWork {
						continue
					}
					select {
					case <-ctx.Done():
						return
					case <-wake:
					case <-ticker.C:
					}
				}
			}()
		}
	}
	start(2, d.callbackWake, d.workCallback)
	wg.Wait()
}

type callbackJob struct {
	UserID    string
	Connector connectorRow
	Result    protocol.BotWebhookCallback
}

func (d *webhookDispatcher) claimCallback(ctx context.Context) (job *callbackJob, worked bool) {
	var candidate struct{ ID, UserID string }
	err := d.app.db.QueryRowContext(ctx, `SELECT d.id,d.user_id FROM bot_webhook_deliveries d JOIN bots b ON (b.user_id,b.id)=(d.user_id,d.bot_id) JOIN users u ON u.id=d.user_id AND u.deleted_at IS NULL WHERE b.deleted_at IS NULL AND b.deleting_at IS NULL AND d.callback_status='pending' ORDER BY d.completed_at,d.id LIMIT 1`).Scan(&candidate.ID, &candidate.UserID)
	if err == sql.ErrNoRows {
		return
	}
	must(err)
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, candidate.UserID)
		if !activeUser(ctx, t, candidate.UserID) {
			return
		}
		j := callbackJob{UserID: candidate.UserID}
		var url string
		err := t.QueryRowContext(ctx, `SELECT d.id,d.webhook_id,d.event_key,COALESCE(d.session_id,''),d.status,d.summary,d.completed_at,w.callback_url,d.final_reply
		 FROM bot_webhook_deliveries d JOIN bot_webhooks w ON w.id=d.webhook_id
          WHERE d.id=$1 AND d.callback_status='pending'
         AND EXISTS (SELECT 1 FROM bots b WHERE (b.user_id,b.id)=(w.user_id,w.bot_id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, candidate.ID).Scan(&j.Result.TaskID, &j.Result.WebhookID, &j.Result.EventKey, &j.Result.SessionID, &j.Result.Status, &j.Result.Summary, &j.Result.CompletedAt, &url, &j.Result.Reply)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		if url == "" {
			exec(ctx, t, `UPDATE bot_webhook_deliveries SET callback_status='' WHERE id=$1`, candidate.ID)
		} else {
			j.Connector = connectorStored(ctx, t, candidate.UserID, j.Result.WebhookID)
			exec(ctx, t, `UPDATE bot_webhook_deliveries SET callback_status='sending' WHERE id=$1`, candidate.ID)
			job = &j
		}
		worked = true
	})
	return
}
func (d *webhookDispatcher) workCallback(ctx context.Context) bool {
	j, worked := d.claimCallback(ctx)
	if !worked {
		return false
	}
	signalWebhook(d.callbackWake)
	if j == nil {
		return true
	}
	status := "failed"
	func() {
		defer func() {
			if v := recover(); v != nil {
				log.Printf("webhook callback failed: %T", v)
			}
		}()
		if !exists(ctx, d.app.db, `SELECT FROM bot_webhook_deliveries d JOIN bound_ingress r ON r.user_id=d.user_id AND r.id=d.admission_id
 WHERE d.id=$1 AND d.callback_status='sending' AND d.final_reply<>'' AND r.finalized_at IS NOT NULL AND r.policy_revision=$2`, j.Result.TaskID, j.Connector.PolicyRevision) {
			return
		}
		if d.app.deliverConnectorWebhook(ctx, j.Connector, mustJSON(j.Result)).OK {
			status = "succeeded"
		}
	}()
	for {
		updated := func() (ok bool) {
			defer func() {
				if v := recover(); v != nil {
					log.Printf("webhook callback status persistence: %T", v)
				}
			}()
			finalCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			exec(finalCtx, d.app.db, `UPDATE bot_webhook_deliveries SET callback_status=$2 WHERE id=$1 AND callback_status='sending'`, j.Result.TaskID, status)
			return true
		}()
		if updated {
			break
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(3 * time.Second):
		}
	}
	return true
}

// Accepted work is durable. A model/callback interrupted by process loss
// cannot be replayed safely: it might already have created a worker or sent
// a POST. Mark and surface the uncertain result rather than double-executing.
func (a *app) recoverWebhooks(ctx context.Context) {
	exec(ctx, a.db, "UPDATE bot_webhook_deliveries SET status='revoked',completed_at=now() WHERE status IN ('accepted','running') AND admission_id IS NULL")
	exec(ctx, a.db, `UPDATE bot_webhook_deliveries SET callback_status='failed' WHERE callback_status='sending'`)
	exec(ctx, a.db, `DELETE FROM bot_webhook_admissions WHERE called_at<=now()-interval '1 hour'`)
}

// A server-owned scope, not a prompt instruction or caller-supplied field.
type webhookTurn struct{ ID, DeliveryID, Permission string }
type webhookTurnContextKey struct{}

func webhookTurnValid(ctx context.Context, q querier, scope webhookTurn, p actor, bot, session, turn string, dispatch bool) bool {
	// Neither persisted mode authorizes execution, including pre-upgrade deliveries.
	if dispatch || scope.ID == "" {
		return false
	}
	return exists(ctx, q, `SELECT 1 FROM bot_webhook_deliveries d JOIN bot_webhooks w ON w.id=d.webhook_id
	 JOIN bots b ON (b.user_id,b.id)=(w.user_id,w.bot_id) JOIN bot_sessions s ON s.id=d.session_id AND (s.user_id,s.bot_id)=(d.user_id,d.bot_id)
	 WHERE w.id=$1 AND d.id=$2 AND w.user_id=$3 AND w.bot_id=$4 AND d.status='running' AND w.enabled
	 AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND s.id=$5 AND s.active_turn_id=$6 AND s.deleting_at IS NULL`,
		scope.ID, scope.DeliveryID, p.UserID, bot, session, turn)
}

func (a *app) checkWebhookLease(ctx context.Context, call callContext, tool string) {
	scope := call.Webhook
	require(webhookTurnValid(ctx, a.db, scope, call.Actor, call.Bot, call.Session, call.Turn, false), 403, "webhook turn ended")
	switch tool {

	case "lookup_nodes":
		require(webhookTurnValid(ctx, a.db, scope, call.Actor, call.Bot, call.Session, call.Turn, true), 403, "入站 Webhook 仅分析，无需查询执行设备")
		return
	case "dispatch_worker", "run_on_node", "route_to_active_task_session", "forward_to_session", "send_to_bot":
		// Persist the attempted dispatch as a human-attention signal; the
		// normal finish helper derives other pending cards independently.
		exec(ctx, a.db, `UPDATE bot_webhook_deliveries SET needs_attention=true WHERE id=$1 AND status='running'`, scope.DeliveryID)
		fail(http.StatusForbidden, "入站 Webhook 仅分析；如需执行，请在原会话中由用户明确确认")

	}
}
