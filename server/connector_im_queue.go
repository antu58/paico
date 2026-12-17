package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/antu58/paico/server/internal/connector"
)

type imTurnContextKey struct{}

type imDispatcher struct {
	app       *app
	wakeReply chan struct{}
	send      func(context.Context, string, string, connector.Delivery) error
}

func (a *app) imDispatcher() *imDispatcher {
	a.imOnce.Do(func() {
		a.imQueue = &imDispatcher{app: a, wakeReply: make(chan struct{}, 1),
			send: func(ctx context.Context, user, key string, m connector.Delivery) error {
				return a.imManager().Send(ctx, user, key, m)
			},
		}
	})
	return a.imQueue
}
func (d *imDispatcher) signal() { signalWebhook(d.wakeReply) }

// The source row owns delivery only. Model work belongs to the grant queue.
func (d *imDispatcher) run(ctx context.Context) {
	var workers sync.WaitGroup
	pool := func(n int, wake chan struct{}, work func(context.Context) bool) {
		for range n {
			workers.Add(1)
			go func() {
				defer workers.Done()
				tick := time.NewTicker(2 * time.Second)
				defer tick.Stop()
				for ctx.Err() == nil {
					didWork := func() (ok bool) {
						defer func() {
							if v := recover(); v != nil && ctx.Err() == nil {
								log.Printf("IM queue: %T", v)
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
					case <-tick.C:
					}
				}
			}()
		}
	}
	pool(2, d.wakeReply, d.workReply)
	workers.Wait()
}

func (d *imDispatcher) workReply(ctx context.Context) bool {
	var seq int64
	var user, key, session string
	var delivery connector.Delivery
	// SKIP LOCKED allows independent sessions to deliver concurrently. The
	// earlier-row predicate keeps one conversation's replies in input order.
	err := d.app.db.QueryRowContext(ctx, `WITH next AS (
		SELECT i.seq FROM connector_inbox i JOIN connectors c ON (c.user_id,c.id)=(i.user_id,i.connector_id)
		JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
		WHERE i.state='reply' AND i.session_id IS NOT NULL AND i.available_at<=now() AND c.enabled AND c.app_id=i.source_app_id AND b.deleting_at IS NULL AND b.deleted_at IS NULL
		AND NOT EXISTS(SELECT 1 FROM connector_inbox prev WHERE prev.session_id=i.session_id AND prev.seq<i.seq AND prev.state IN ('reply','sending','queued','running'))
		ORDER BY i.seq LIMIT 1 FOR UPDATE OF i SKIP LOCKED)
		UPDATE connector_inbox i SET state='sending',attempts=attempts+1 FROM next WHERE i.seq=next.seq
		RETURNING i.seq,i.user_id,i.connector_id,i.session_id,i.external_chat_id,i.reply_id,i.reply_text,i.source_app_id`).Scan(&seq, &user, &key, &session, &delivery.ChatID, &delivery.ReplyID, &delivery.Text, &delivery.AppID)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	must(err)
	signalWebhook(d.wakeReply)
	delivery.DeliveryID = digest(fmt.Sprintf("im-reply|%s|%s|%d", user, key, seq))[:32]
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if !exists(ctx, d.app.db, `SELECT FROM connector_inbox m JOIN connectors c ON c.user_id=m.user_id AND c.id=m.connector_id
 WHERE m.seq=$1 AND c.enabled AND c.policy_revision=m.policy_revision AND (m.admission_id IS NULL AND m.body='' OR EXISTS(
 SELECT FROM bound_ingress r WHERE r.user_id=m.user_id AND r.id=m.admission_id AND r.finalized_at IS NOT NULL))`, seq) {
		exec(ctx, d.app.db, "UPDATE connector_inbox SET state='revoked' WHERE seq=$1", seq)
		return true
	}
	sendErr := d.send(sendCtx, user, key, delivery)
	// Transport retries reuse the delivery ID. A crash mid-send leaves
	// an uncertain result, which recovery marks failed rather than replaying.
	for {
		done := func() (ok bool) {
			defer func() {
				if v := recover(); v != nil {
					log.Printf("IM delivery persistence: %T", v)
				}
			}()
			commitCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			tx(commitCtx, d.app.db, func(t *sql.Tx) {
				if sendErr != nil {
					exec(commitCtx, t, `UPDATE connector_inbox SET state=CASE WHEN attempts>=4 THEN 'failed' ELSE 'reply' END,available_at=clock_timestamp()+ make_interval(secs=>least(300,power(2,least(attempts,9))::int)) WHERE seq=$1 AND state='sending'`, seq)
					return
				}
				exec(commitCtx, t, `UPDATE connector_inbox SET state='done' WHERE seq=$1 AND state='sending'`, seq)
				exec(commitCtx, t, `UPDATE connector_conversations SET last_activity_at=clock_timestamp() WHERE user_id=$1 AND session_id=$2`, user, session)
			})
			return true
		}()
		if done {
			return true
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After(2 * time.Second):
		}
	}
}

func (a *app) recoverIMTurns(ctx context.Context) {
	// Legacy unbound work and uncertain sends are not safe to replay.
	exec(ctx, a.db, "UPDATE connector_inbox SET state='revoked' WHERE state IN ('running','queued') OR (state='reply' AND policy_revision IS NULL)")
	exec(ctx, a.db, `UPDATE connector_inbox SET state='failed' WHERE state='sending'`)
}
