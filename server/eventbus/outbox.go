package eventbus

import (
	"context"
	"database/sql"
	"log"
	"time"
)

// DispatchBatch publishes only committed outbox rows. Deletion follows the
// publish acknowledgement; a crash between those steps may duplicate an ID.
func DispatchBatch(ctx context.Context, db *sql.DB, bus Bus) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT event_id::text,type,user_id,resource_type,resource_id,occurred_at,
		CASE WHEN type='session.updated' THEN payload-'has_unread' || coalesce((
			SELECT jsonb_build_object('runtime_activity',live.runtime_activity,'status',`+SessionStatusSQL+`,
                'revision',revision,'turn_revision',turn_revision,'active_turn_id',active_turn_id,
                'unread_count',unread_count,'needs_you',needs_you)
            `+SessionFromSQL+`WHERE user_id=event_outbox.user_id AND id=event_outbox.resource_id
		),'{}'::jsonb) ELSE payload END
		FROM event_outbox WHERE payload IS NOT NULL ORDER BY event_id LIMIT 100 FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return 0, err
	}
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Type, &e.UserID, &e.ResourceType, &e.ResourceID, &e.OccurredAt, &e.Payload); err != nil {
			rows.Close()
			return 0, err
		}
		events = append(events, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	for _, e := range events {
		if err := bus.Publish(ctx, e); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `WITH ack AS (UPDATE event_outbox SET payload=NULL WHERE event_id=$1 AND transaction_id IS NOT NULL)
            DELETE FROM event_outbox WHERE event_id=$1 AND transaction_id IS NULL`, e.ID); err != nil {
			return 0, err
		}
	}
	return len(events), tx.Commit()
}

func RunOutbox(ctx context.Context, db *sql.DB, bus Bus) {
	for ctx.Err() == nil {
		work, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := DispatchBatch(work, db, bus)
		cancel()
		delay := 50 * time.Millisecond
		if err != nil {
			if ctx.Err() == nil {
				log.Print("workspace event publication deferred")
			}
			delay = time.Second
		} else if n == 100 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
