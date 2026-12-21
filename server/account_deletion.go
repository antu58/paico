package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventrouter"
	"github.com/nats-io/nats.go"
)

// Only the Identity publisher can write this subject. Its payload is not a
// Core CloudEvent; sub (not the provider's internal user_id) identifies users.
const identityEventSubject = "skiff.events.identity.lifecycle"

func activeUser(ctx context.Context, q querier, user string) bool {
	return exists(ctx, q, "SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NULL", user)
}

func (a *app) consumeIdentityEvent(ctx context.Context, msg *nats.Msg) (err error) {
	var e struct {
		Schema   int       `json:"schema_version"`
		ID       string    `json:"event_id"`
		Kind     string    `json:"event_type"`
		Issuer   string    `json:"issuer"`
		Subject  string    `json:"sub"`
		Occurred time.Time `json:"occurred_at"`
	}
	if json.Unmarshal(msg.Data, &e) != nil || e.Schema != 1 || e.ID == "" || e.Subject == "" || e.Issuer == "" || e.Issuer != a.issuer || e.Occurred.IsZero() || len(msg.Header.Values(nats.MsgIdHdr)) != 1 || msg.Header.Get(nats.MsgIdHdr) != e.ID {
		return eventrouter.ErrInvalid
	}
	switch e.Kind {
	case "user.created", "user.updated", "user.disabled", "user.enabled":
		return nil
	case "user.deleted":
	default:
		return eventrouter.ErrInvalid
	}
	defer func() {
		if recover() != nil {
			err = errors.New("identity event not committed")
		}
	}()
	var user string
	tx(ctx, a.db, func(t *sql.Tx) {
		// Close the first-login race too: a late gateway request must not
		// bootstrap an account after its deletion was already acknowledged.
		exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", e.Subject)
		exec(ctx, t, `INSERT INTO users(id,subject,deleted_at,memory_upkeep_enabled)
            VALUES($1,$2,$3,false) ON CONFLICT(subject) DO NOTHING`, id(), e.Subject, e.Occurred)
		must(t.QueryRowContext(ctx, "SELECT id FROM users WHERE subject=$1", e.Subject).Scan(&user))
		userLock(ctx, t, user)
		exec(ctx, t, `UPDATE users SET deleted_at=$2,memory_upkeep_enabled=false WHERE id=$1 AND deleted_at IS NULL`, user, e.Occurred)
		exec(ctx, t, `UPDATE scheduled_tasks SET enabled=false,status='paused',next_run_at=NULL,running_at=NULL,updated_at=now()
            WHERE user_id=$1 AND (enabled OR status='active' OR running_at IS NOT NULL)`, user)
		exec(ctx, t, `DELETE FROM token_usage WHERE user_id=$1`, user)
		exec(ctx, t, `DELETE FROM user_secrets WHERE user_id=$1`, user)
		exec(ctx, t, `DELETE FROM cloud_model_accounts WHERE user_id=$1`, user)
		exec(ctx, t, `UPDATE scheduled_tasks SET request_id=NULL,retry=NULL,requested_at=NULL WHERE user_id=$1 AND request_id IS NOT NULL`, user)
		exec(ctx, t, `UPDATE connectors SET enabled=false,updated_at=now() WHERE user_id=$1 AND enabled`, user)
		exec(ctx, t, `UPDATE bot_webhook_deliveries SET status='failed',completed_at=now(),error_message='account unavailable'
            WHERE user_id=$1 AND status IN ('accepted','running')`, user)
		exec(ctx, t, `UPDATE bot_webhook_deliveries SET callback_status='' WHERE user_id=$1 AND callback_status IN ('pending','sending')`, user)
		exec(ctx, t, `UPDATE admissions SET status='revoked',revoked_at=now() WHERE user_id=$1 AND status IN ('active','pending')`, user)
		// Clearing connection_id intentionally fences the ordinary disconnect
		// handler. Terminate even durable or waiting jobs before doing so.
		var jobs []struct{ ID, Node, Path, Session, Decision string }
		must(json.Unmarshal(many(ctx, t, `SELECT id,node_id AS node,local_path AS path,coalesce(session_id,'') AS session,coalesce(pending_question_id,'') AS decision
            FROM workers WHERE user_id=$1 AND status IN `+collaborationActive+` FOR UPDATE`, user), &jobs))
		for _, row := range jobs {
			job := workerJob{Job: protocol.Job{ID: row.ID, NodeID: row.Node, Path: row.Path, UserID: user}}
			cancelWorkerTx(ctx, t, job, row.Session, firstConfigured(row.Decision, id()))
		}
		exec(ctx, t, `UPDATE node_agents SET ready=false WHERE user_id=$1 AND ready`, user)
		exec(ctx, t, `UPDATE bot_sessions SET status='idle',active_turn_id=NULL,active_turn_expires_at=NULL WHERE user_id=$1 AND active_turn_id IS NOT NULL`, user)
		exec(ctx, t, `UPDATE notification_intents SET due_at=NULL WHERE user_id=$1 AND due_at IS NOT NULL`, user)
		exec(ctx, t, `UPDATE agent_nodes SET online=false,connection_id='' WHERE user_id=$1 AND online`, user)
	})
	// A replay also retries post-commit teardown. Synchronize with the gap
	// between a successful registration transaction and socket publication.
	a.registerMu.Lock()
	a.nodesMu.Lock()
	sockets := make(map[string]*nodeConn)
	for key, n := range a.nodes {
		if strings.HasPrefix(key, nodeKey(user, "")) {
			sockets[strings.TrimPrefix(key, nodeKey(user, ""))] = n
		}
	}
	a.nodesMu.Unlock()
	a.registerMu.Unlock()
	a.runtimeRequests.Range(func(k, v any) bool {
		if v == user {
			k.(*runtimeRequestHandle).cancel()
		}
		return true
	})
	a.callsMu.Lock()
	for key, call := range a.calls {
		if call.Actor.UserID == user {
			delete(a.calls, key)
		}
	}
	a.callsMu.Unlock()
	a.imManager().Wake()
	for node, n := range sockets {
		// Only cancellations may pass the post-revocation command filter.
		a.deliverWorkerCommands(ctx, user, node, n)
		n.closeSessions()
		_ = n.ws.Close()
		a.failNodeTransfers(user, node)
	}
	return nil
}

type runtimeRequestHandle struct{ cancel context.CancelFunc }
