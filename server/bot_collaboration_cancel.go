package main

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/antu58/paico/packages/protocol"
)

type collaborationStops struct {
	sessions []stoppedSession
	workers  []workerJob
}
type stoppedSession struct {
	ID, Bot, Turn string
	Generation    int
}

func (a *app) cancelCollaboration(ctx context.Context, p actor, call *callContext, key string) json.RawMessage {
	var stops collaborationStops
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if call != nil {
			requireWorkspaceTurn(ctx, t, *call)
		}
		var from, origin, targetBot, targetSession, status string
		err := t.QueryRowContext(ctx, `SELECT coalesce(from_bot_id,''),coalesce(origin_session_id,''),to_bot_id,coalesce(target_session_id,''),status FROM task_cards WHERE user_id=$1 AND id=$2 AND to_kind='pai' AND kind='request' FOR UPDATE`, p.UserID, key).Scan(&from, &origin, &targetBot, &targetSession, &status)
		require(err != sql.ErrNoRows, 403, "collaboration access denied")
		must(err)
		require(call == nil || (call.Bot == from && call.Session == origin) || (call.Bot == targetBot && call.Session == targetSession), 403, "collaboration access denied")
		if status == "canceled" {
			result = one(ctx, t, "SELECT id,status FROM task_cards WHERE user_id=$1 AND id=$2", p.UserID, key)
			return
		}
		require(status == "running" || status == "pending", 409, "collaboration already ended")
		stops.cancelTree(ctx, t, p, key)
		result = one(ctx, t, "SELECT id,status FROM task_cards WHERE user_id=$1 AND id=$2", p.UserID, key)
	})
	a.finishCollaborationStops(ctx, p, stops)
	if len(stops.workers) > 0 {
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
	}
	a.foregroundDispatcher().signal()
	a.imDispatcher().signal()
	a.collaborationDispatcher().signal()
	return result
}

// Fence the full branch under the account lock. Runtime and device I/O must
// happen only after commit, never while holding the transaction open.
func (stops *collaborationStops) cancelTree(ctx context.Context, t *sql.Tx, p actor, key string) {
	stops.cancelBranch(ctx, t, p, key, "")
}

func (stops *collaborationStops) cancelBranch(ctx context.Context, t *sql.Tx, p actor, key, skipTurn string) {
	var tree []struct{ ID, Session, Target, Turn, Schedule string }
	must(json.Unmarshal(many(ctx, t, `WITH RECURSIVE branch(id) AS (
        SELECT $2::text UNION SELECT c.id FROM branch b JOIN task_cards c ON c.user_id=$1 AND (c.parent_id=b.id OR c.reply_to_card_id=b.id))
        SELECT c.id,coalesce(c.delivery_session_id,c.origin_session_id,'') AS session,c.to_kind AS target,coalesce(c.turn_id,'') AS turn,coalesce(c.schedule_id,'') AS schedule
        FROM `+deliveryCards+` c JOIN branch b ON c.id=b.id WHERE c.user_id=$1 AND c.status IN ('pending','running') ORDER BY c.created_seq FOR UPDATE OF c`, p.UserID, key), &tree))
	for _, c := range tree {
		switch c.Target {
		case "pai":
			exec(ctx, t, `UPDATE task_cards SET status='canceled' WHERE user_id=$1 AND id=$2 AND status IN ('pending','running')`, p.UserID, c.ID)
			refreshEndedCards(ctx, t, p.UserID, "id=$2", c.ID)
			if c.Schedule != "" {
				settleScheduledCard(ctx, t, p.UserID, c.Schedule, "canceled", "", false)
			}
			if c.Turn != "" && c.Turn != skipTurn {
				s := stoppedSession{ID: c.Session, Turn: c.Turn}
				err := t.QueryRowContext(ctx, `UPDATE bot_sessions SET active_turn_id=NULL,active_turn_expires_at=NULL,status=`+sessionInactiveStatus+`,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3 RETURNING bot_id,coalesce(active_turn_generation,0)`, p.UserID, c.Session, c.Turn).Scan(&s.Bot, &s.Generation)
				mustUnlessNoRows(err)
				if err == nil {
					stops.sessions = append(stops.sessions, s)
					expireApprovals(ctx, t, c.Session, c.Turn)
				}
			}
		case "device":
			j := workerJob{Job: protocol.Job{ID: c.ID, UserID: p.UserID}}
			var question string
			err := t.QueryRowContext(ctx, `SELECT node_id,local_path,coalesce(pending_question_id,'') FROM workers WHERE user_id=$1 AND id=$2 AND status IN `+collaborationActive+` FOR UPDATE`, p.UserID, c.ID).Scan(&j.NodeID, &j.Path, &question)
			mustUnlessNoRows(err)
			if err == nil {
				cancelWorkerTx(ctx, t, j, c.Session, firstConfigured(question, id()))
				stops.workers = append(stops.workers, j)
			}
		case "owner":
			if exists(ctx, t, "SELECT FROM decisions WHERE user_id=$1 AND id=$2 AND status='pending'", p.UserID, c.ID) {
				settleDecision(ctx, t, p.UserID, c.Session, c.ID, "revoked", nil)
			}
		}
		refreshSessionNeedsYou(ctx, t, p.UserID, c.Session)
		releaseOrderSession(ctx, t, p.UserID, c.Session)
	}
	if len(tree) > 0 {
		retireImages(ctx, t, p.UserID)
	}
}

func (a *app) finishCollaborationStops(ctx context.Context, p actor, stops collaborationStops) {
	a.flushImageCleanup(ctx, p.UserID)
	sessions, workers := stops.sessions, stops.workers
	if len(sessions)+len(workers) == 0 {
		return
	}
	a.callsMu.Lock()
	for token, capability := range a.calls {
		for _, s := range sessions {
			if capability.Actor.UserID == p.UserID && capability.Session == s.ID && capability.Turn == s.Turn {
				delete(a.calls, token)
				break
			}
		}
	}
	a.callsMu.Unlock()
	for _, s := range sessions {
		a.chatStreams.finish(p.UserID, s.ID, s.Turn, "canceled", "")
		a.abortChatTurn(p, s.ID, s.Turn, s.Generation)
	}
	for _, j := range workers {
		a.pushWorkerCommands(context.WithoutCancel(ctx), p.UserID, j.NodeID)
	}
}
