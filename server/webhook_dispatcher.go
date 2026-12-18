package main

import (
	"context"
	"database/sql"
	"log"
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
		err := t.QueryRowContext(ctx, `SELECT d.id,d.webhook_id,d.event_key,COALESCE(d.session_id,''),d.status,d.final_reply,d.completed_at,w.callback_url
		 FROM bot_webhook_deliveries d JOIN `+webhookSource+` ON (w.user_id,w.bot_id,w.id)=(d.user_id,d.bot_id,d.webhook_id)
          WHERE d.id=$1 AND d.callback_status='pending'
         AND EXISTS (SELECT 1 FROM bots b WHERE (b.user_id,b.id)=(w.user_id,w.bot_id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, candidate.ID).Scan(&j.Result.TaskID, &j.Result.WebhookID, &j.Result.EventKey, &j.Result.SessionID, &j.Result.Status, &j.Result.Summary, &j.Result.CompletedAt, &url)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		j.Result.Reply = j.Result.Summary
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
