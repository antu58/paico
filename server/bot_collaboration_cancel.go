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
			collaborationCapability(ctx, t, *call)
		}
		var from, origin, targetBot, targetSession, status string
		err := t.QueryRowContext(ctx, `SELECT from_bot_id,origin_session_id,to_bot_id,target_session_id,status FROM bot_collaborations WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, key).Scan(&from, &origin, &targetBot, &targetSession, &status)
		require(err != sql.ErrNoRows, 403, "collaboration access denied")
		must(err)
		require(call == nil || (call.Bot == from && (call.IM || call.Session == origin)) || (call.Bot == targetBot && (call.IM || call.Session == targetSession)), 403, "collaboration access denied")
		if status == "canceled" {
			result = collaborationRow(ctx, t, p.UserID, key)
			return
		}
		require(status == "running" || status == "queued" || status == "waiting_user", 409, "collaboration already ended")
		stops.cancelTree(ctx, t, p, key)
		result = collaborationRow(ctx, t, p.UserID, key)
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
	var tree []struct {
		ID      string
		Session string
	}
	must(json.Unmarshal(many(ctx, t, `WITH RECURSIVE branch AS (
			SELECT id,target_session_id FROM bot_collaborations WHERE user_id=$1 AND id=$2 UNION ALL
			SELECT c.id,c.target_session_id FROM branch b JOIN bot_collaborations c ON c.user_id=$1 AND c.parent_id=b.id)
			SELECT c.id,c.target_session_id AS session FROM branch b JOIN bot_collaborations c ON c.user_id=$1 AND c.id=b.id WHERE c.status IN `+collaborationActive, p.UserID, key), &tree))
	for _, c := range tree {
		// Fence all model tools and collect the exact in-flight runtime
		// request before terminating the associated execution Workers.
		var s stoppedSession
		var dedicated bool
		s.ID = c.Session
		must(t.QueryRowContext(ctx, `SELECT bot_id,coalesce(active_turn_id,''),collaboration_id IS NOT DISTINCT FROM $3,coalesce(active_turn_generation,0) FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, s.ID, c.ID).Scan(&s.Bot, &s.Turn, &dedicated, &s.Generation))
		ownsTurn := s.Turn != "" && turnCollaboration(ctx, t, p.UserID, s.ID, s.Turn) == c.ID
		if ownsTurn {
			stops.sessions = append(stops.sessions, s)
		}
		exec(ctx, t, `UPDATE bot_collaborations SET status='canceled',fallback_summary=NULL,completed_at=now(),updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, c.ID)
		syncCollaboration(ctx, t, p.UserID, c.ID, orderCanceled)
		exec(ctx, t, `WITH removed AS (DELETE FROM bot_collaboration_turns q USING bot_sessions s
				WHERE (s.user_id,s.id)=(q.user_id,q.session_id) AND q.user_id=$1 AND q.session_id=$2 AND `+queueCollaborationOwner+`=$3 RETURNING q.id)
				UPDATE session_messages SET status='failed',error=$4 WHERE session_id=$2 AND id IN (SELECT id FROM removed) AND status IN ('sending','queued')`, p.UserID, s.ID, c.ID, localized(userLanguage(ctx, t, p.UserID), "协作已取消", "Collaboration canceled."))
		if ownsTurn {
			exec(ctx, t, `UPDATE session_messages SET status='failed',error=$3 WHERE session_id=$1 AND turn_id=$2 AND status='sending'`, s.ID, s.Turn, localized(userLanguage(ctx, t, p.UserID), "协作已取消", "Collaboration canceled."))
			changed(ctx, t, `UPDATE bot_sessions SET active_turn_id=NULL,active_turn_expires_at=NULL,status=`+sessionInactiveStatus+`,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3`, p.UserID, s.ID, s.Turn)
		}
		if ownsTurn {
			expireApprovals(ctx, t, s.ID, s.Turn)
			var cards []struct{ ID string }
			must(json.Unmarshal(many(ctx, t, `SELECT id FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND decision_payload IS NOT NULL AND card_status IS NULL FOR UPDATE`, s.ID, s.Turn), &cards))
			for _, card := range cards {
				settleDecision(ctx, t, p.UserID, s.ID, card.ID, "canceled")
			}
		}
		var jobs []struct{ ID, Node, Path, Decision string }
		must(json.Unmarshal(many(ctx, t, `SELECT id,node_id AS node,local_path AS path,coalesce(pending_question_id,'') AS decision FROM workers WHERE user_id=$1 AND session_id=$2 AND (collaboration_id=$3 OR ($4 AND collaboration_id IS NULL)) AND status IN `+collaborationActive+` FOR UPDATE`, p.UserID, s.ID, c.ID, dedicated), &jobs))
		for _, row := range jobs {
			j := workerJob{Job: protocol.Job{ID: row.ID, NodeID: row.Node, Path: row.Path, UserID: p.UserID}}
			cancelWorkerTx(ctx, t, j, s.ID, firstConfigured(row.Decision, id()))
			stops.workers = append(stops.workers, j)
			exec(ctx, t, "DELETE FROM worker_completion_listeners WHERE user_id=$1 AND worker_id=$2", p.UserID, row.ID)
		}
		refreshSessionNeedsYou(ctx, t, p.UserID, s.ID)
	}
}

func (a *app) finishCollaborationStops(ctx context.Context, p actor, stops collaborationStops) {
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
