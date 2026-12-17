package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

type stoppedChatTurn struct {
	turn, replyID string
	generation    int
}

// Caller holds the account and session locks. Fence the exact model turn;
// workers, collaboration relations and confirmation state are independent.
func (a *app) stopChatTurnTx(ctx context.Context, t *sql.Tx, p actor, session string) (stopped stoppedChatTurn) {
	must(t.QueryRowContext(ctx, `SELECT coalesce(active_turn_id,''),coalesce(active_turn_generation,0) FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, session).Scan(&stopped.turn, &stopped.generation))
	if stopped.turn == "" {
		return
	}
	ingressOutcome(ctx, t, session, stopped.turn, "", "stopped")
	partial := ""
	if stream := a.chatStreams.get(p.UserID, session, stopped.turn); stream != nil {
		partial = stream.freeze()
		onTransactionRollback(t, stream.unfreeze)
	}
	expireApprovals(ctx, t, session, stopped.turn)
	exec(ctx, t, `UPDATE session_messages SET status='sent',error='' WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sending'`, session, stopped.turn)
	if strings.TrimSpace(partial) != "" {
		stopped.replyID = id()
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id,interrupted,created_at)
			VALUES($1,$2,'assistant',$3,$4,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$4 LIMIT 1),true,clock_timestamp())`, stopped.replyID, session, partial, stopped.turn)
	}

	// A stopped collaboration model round cannot settle its surrounding
	// collaboration. Keep the request/receipt for a fresh turn; a new
	// request ID preserves any interrupted assistant's reply reference.
	exec(ctx, t, `DELETE FROM bot_collaboration_turns q USING bot_collaborations c WHERE (c.user_id,c.id)=(q.user_id,q.collaboration_id)
		AND q.user_id=$1 AND q.session_id=$2 AND q.turn_id=$3
		AND ((q.kind='request' AND c.status IN ('completed','failed','canceled')) OR (q.kind='receipt' AND NOT c.expect_reply))`, p.UserID, session, stopped.turn)
	a.settleHandedOffReceipts(ctx, t, session, stopped.turn)
	retryID := id()
	res, err := t.ExecContext(ctx, `UPDATE bot_collaboration_turns SET `+releaseCollaborationTurn+`,id=CASE WHEN kind='request' THEN $4 ELSE id END,
		available_at=now()+interval '2 seconds' WHERE user_id=$1 AND session_id=$2 AND turn_id=$3`, p.UserID, session, stopped.turn, retryID)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n > 0 {
		storeTargetedRequest(ctx, t, retryID, "", stopped.turn)
	}
	// Fence IM delivery as well, so a late outcome cannot manufacture an
	// external reply for the explicitly stopped turn.
	exec(ctx, t, `UPDATE connector_inbox SET state='done' WHERE user_id=$1 AND session_id=$2 AND turn_id=$3 AND state IN ('running','merged')`, p.UserID, session, stopped.turn)
	preview := textPreview(partial, 160)

	changed(ctx, t, `UPDATE bot_sessions SET active_turn_id=NULL,active_turn_expires_at=NULL,status=`+sessionInactiveStatus+`,updated_at=now(),
		needs_you=skiff_session_pending(id),
		last_message_at=CASE WHEN $4<>'' THEN now() ELSE last_message_at END,
		last_message_preview=CASE WHEN $4<>'' THEN $4 ELSE last_message_preview END,
		unread_count=unread_count+CASE WHEN $4<>'' THEN 1 ELSE 0 END,
		has_unread=has_unread OR $4<>'' WHERE user_id=$1 AND id=$2 AND active_turn_id=$3`, p.UserID, session, stopped.turn, preview)
	finishWorkspaceClose(ctx, t, p.UserID, session, stopped.turn, false)
	return
}

func (a *app) finishStoppedChat(p actor, session string, stopped stoppedChatTurn) {
	if stopped.turn == "" {
		return
	}
	a.chatStreams.finish(p.UserID, session, stopped.turn, "canceled", stopped.replyID)
	a.revokeTurnCalls(p.UserID, session, stopped.turn)
}
func (a *app) revokeTurnCalls(user, session, turn string) {
	a.callsMu.Lock()
	for token, call := range a.calls {
		if call.Actor.UserID == user && call.Session == session && call.Turn == turn {
			delete(a.calls, token)
		}
	}
	a.callsMu.Unlock()
}

// Transfer the account gate to the asynchronous replacement launcher only
// after the commit. A successor is admitted immediately, but its runtime
// request is not issued until the old exact turn has acknowledged abort.
func (a *app) admitInterrupt(ctx context.Context, j *foregroundJob, stopped *stoppedChatTurn, admit func(*sql.Tx)) {
	a.cloudAgentSyncMu.RLock()
	defer a.cloudAgentSyncMu.RUnlock()
	conn, release := a.attachmentDeletionConn(ctx, j.p.UserID)
	transferred := false
	defer func() {
		if !transferred {
			release()
		}
	}()
	tx(ctx, conn, admit)
	// A replay acquired no replacement lease and must not abort the active turn.
	if j.replay {
		return
	}
	a.finishStoppedChat(j.p, j.session, *stopped)
	transferred = true
	go func() {
		func() {
			defer release()
			a.abortChatTurn(j.p, j.session, stopped.turn, stopped.generation)
		}()
		a.runBackgroundForeground(context.Background(), j)
	}()
}

func (a *app) abortChatTurn(p actor, session, turn string, generation int) {
	if turn == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.runtimeRequest(ctx, "/chat/abort", map[string]any{"user_id": p.UserID, "session_key": chatRuntimeKey(p, session, generation), "turn_id": turn}); err != nil && a.runtimeURL != "" {
		log.Printf("runtime abort unavailable for fenced turn: %T", err)
	}
}

// Restart fences abandoned leases before starting any dispatchers. The
// runtime is a separate process and may still be generating: abort the old
// exact turn IDs before replaying durable queued foreground messages.
func (a *app) recoverChatTurns(ctx context.Context) {
	type abandoned struct {
		p             actor
		session, turn string
		generation    int
	}
	var turns []abandoned
	tx(ctx, a.db, func(t *sql.Tx) {
		rows, err := t.QueryContext(ctx, `SELECT s.user_id,u.subject,s.id,s.active_turn_id,coalesce(s.active_turn_generation,0) FROM bot_sessions s JOIN users u ON u.id=s.user_id WHERE s.active_turn_id IS NOT NULL`)
		must(err)
		for rows.Next() {
			var old abandoned
			must(rows.Scan(&old.p.UserID, &old.p.Subject, &old.session, &old.turn, &old.generation))
			turns = append(turns, old)
		}
		err = rows.Err()
		rows.Close()
		must(err)
		for _, old := range turns {
			if exists(ctx, t, "SELECT FROM bot_collaboration_turns WHERE session_id=$1 AND turn_id=$2", old.session, old.turn) {
				continue
			}
			reason := localized(userLanguage(ctx, t, old.p.UserID), "回复中断，请重试", "Reply interrupted. Try again.")
			if note := recordReplyFailure(ctx, t, old.session, old.turn, reason); note != "" {
				exec(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$2 WHERE id=$1", old.session, textPreview(note, 160))
			}
		}
		exec(ctx, t, `UPDATE bot_sessions SET status=`+sessionInactiveStatus+`,active_turn_id=NULL,active_turn_expires_at=NULL,close_after_turn_id=NULL,updated_at=now()
			WHERE active_turn_id IS NOT NULL OR (status='running' AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.session_id=bot_sessions.id AND w.status IN ('queued','running')));
			UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE needs_you IS DISTINCT FROM skiff_session_pending(id)`)
	})
	for _, old := range turns {
		a.abortChatTurn(old.p, old.session, old.turn, old.generation)
	}
}

func (a *app) stopChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, session := who(r), r.Context(), safeID(r.PathValue("id"))
	cancelQueued, all := false, false
	var expectedTurn string
	if r.ContentLength != 0 {
		i := readInput(w, r)
		if raw, ok := i["scope"]; ok {
			var scope string
			require(json.Unmarshal(raw, &scope) == nil && (scope == "turn" || scope == "all"), 400, "invalid scope")
			all = scope == "all"
		}
		if raw, ok := i["cancel_queued"]; ok {
			require(json.Unmarshal(raw, &cancelQueued) == nil, 400, "invalid cancel_queued")
		}
		if raw, ok := i["turn_id"]; ok {
			require(json.Unmarshal(raw, &expectedTurn) == nil && expectedTurn != "", 400, "invalid turn_id")
			safeID(expectedTurn)
		}
	}
	defer a.foregroundDispatcher().signal()
	defer a.imDispatcher().signal()
	defer a.collaborationDispatcher().signal()
	var canceledWorkers int
	var stops collaborationStops
	// Skill cleanup takes the same advisory lock on another connection.
	defer func() {
		if canceledWorkers > 0 || len(stops.workers) > 0 {
			a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
		}
	}()
	conn, release := a.attachmentDeletionConn(ctx, p.UserID)
	defer release()
	var stopped stoppedChatTurn
	var ids, nodes []string
	tx(ctx, conn, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.requireWritableChat(ctx, t, p, session)
		// An observed turn ID makes retries safe even if the default drain
		// has already started the next queued message.
		if expectedTurn != "" && !exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id=$3`, p.UserID, session, expectedTurn) {
			return
		}
		if all {
			require(a.owner(ctx, t, p), 403, "owner required")
			nodes, canceledWorkers = stopSessionWork(ctx, t, p, session, &stops)
		}
		stopped = a.stopChatTurnTx(ctx, t, p, session)
		if all || cancelQueued {
			rows, err := t.QueryContext(ctx, `SELECT id FROM session_messages m WHERE session_id=$1 AND role='user' AND status='queued' AND `+foregroundOwned+` ORDER BY created_at,id FOR UPDATE`, session)
			must(err)
			for rows.Next() {
				var key string
				must(rows.Scan(&key))
				ids = append(ids, key)
			}
			err = rows.Err()
			rows.Close()
			must(err)
			for _, key := range ids {
				markQueuedCancellation(ctx, t, session, key)
			}
		}
	})
	a.finishStoppedChat(p, session, stopped)
	a.finishCollaborationStops(ctx, p, stops)
	for _, node := range nodes {
		a.pushWorkerCommands(context.WithoutCancel(ctx), p.UserID, node)
	}
	a.abortChatTurn(p, session, stopped.turn, stopped.generation)
	for _, key := range ids {
		a.removeQueuedMessage(ctx, conn, p, session, key)
	}
	jsonOut(w, 200, map[string]any{
		"session":         a.chatPreferenceRow(one(ctx, conn, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE user_id=$1 AND id=$2`, p.UserID, session)),
		"stopped_turn_id": stopped.turn, "interrupted_message_id": stopped.replyID, "canceled_queued": len(ids), "canceled_workers": canceledWorkers,
	})
}

// Durable cancellation intent prevents a claim after partially successful
// remote deletion (or a lost HTTP response). The same DELETE may be retried
// to finish releasing objects. Never roll back a completed remote DELETE.
func markQueuedCancellation(ctx context.Context, t *sql.Tx, session, message string) {
	exec(ctx, t, `UPDATE admissions SET outcome='stopped' WHERE session_id=$1 AND id=(SELECT queue_input#>>'{source,grant}' FROM session_messages WHERE id=$2 AND session_id=$1)`, session, message)
	var status string
	must(t.QueryRowContext(ctx, `SELECT CASE WHEN `+foregroundOwned+` THEN status ELSE 'collaboration' END FROM session_messages m WHERE session_id=$1 AND id=$2 AND role='user' FOR UPDATE`, session, message).Scan(&status))
	require(status == "queued", 409, "message is no longer queued")
	exec(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"canceling":true}'::jsonb WHERE session_id=$1 AND id=$2`, session, message)
}

func (a *app) removeQueuedMessage(ctx context.Context, conn *sql.Conn, p actor, session, message string) {
	rows, err := conn.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM session_attachments WHERE user_id=$1 AND session_id=$2 AND message_id=$3 ORDER BY id`, p.UserID, session, message)
	must(err)
	var selected []chatAttachment
	func() {
		defer rows.Close()
		for rows.Next() {
			meta, err := scanAttachment(rows)
			must(err)
			selected = append(selected, meta)
		}
		must(rows.Err())
	}()
	for _, meta := range selected {
		a.deleteAttachmentObjectRow(ctx, conn, p.UserID, meta)
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	tx(cleanup, conn, func(t *sql.Tx) {
		userLock(cleanup, t, p.UserID)
		changed(cleanup, t, `DELETE FROM session_messages WHERE session_id=$1 AND id=$2 AND status='queued'`, session, message)
		// The canceled message may have supplied the conversation's most
		// recent preview. Reproject it from remaining authoritative messages.
		exec(cleanup, t, `UPDATE bot_sessions SET updated_at=now(),
			last_message_at=coalesce((SELECT m.created_at FROM session_messages m WHERE m.session_id=$2 AND m.role IN ('user','assistant') ORDER BY m.created_at DESC,m.id DESC LIMIT 1),created_at),
			last_message_preview=coalesce((SELECT left(coalesce(nullif(btrim(m.content),''),
				(SELECT filename FROM session_attachments a WHERE a.session_id=$2 AND a.message_id=m.id AND NOT a.deleting ORDER BY a.created_at,a.id LIMIT 1),''),160)
				FROM session_messages m WHERE m.session_id=$2 AND m.role IN ('user','assistant') ORDER BY m.created_at DESC,m.id DESC LIMIT 1),'')
			WHERE user_id=$1 AND id=$2`, p.UserID, session)
	})
}

func (a *app) cancelQueuedMessage(w http.ResponseWriter, r *http.Request) {
	p, ctx, session, message := who(r), r.Context(), safeID(r.PathValue("id")), safeID(r.PathValue("messageId"))
	defer a.foregroundDispatcher().signal()
	conn, release := a.attachmentDeletionConn(ctx, p.UserID)
	defer release()
	tx(ctx, conn, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.requireWritableChat(ctx, t, p, session)
		markQueuedCancellation(ctx, t, session, message)
	})
	a.removeQueuedMessage(ctx, conn, p, session, message)
	w.WriteHeader(204)
}

func (a *app) interruptWithQueuedMessage(w http.ResponseWriter, r *http.Request) {
	p, ctx, session, message := who(r), r.Context(), safeID(r.PathValue("id")), safeID(r.PathValue("messageId"))
	j := &foregroundJob{p: p, session: session, messageID: message, turn: id(), readBound: true}
	var stopped stoppedChatTurn
	var accepted map[string]any
	a.admitInterrupt(ctx, j, &stopped, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		j.bot = a.requireWritableChat(ctx, t, p, session)
		var status string
		var options []byte
		must(t.QueryRowContext(ctx, `SELECT CASE WHEN `+foregroundOwned+` THEN status ELSE 'collaboration' END,content,attachment_count,queue_input FROM session_messages m WHERE session_id=$1 AND id=$2 AND role='user' FOR UPDATE`, session, message).Scan(&status, &j.message, &j.expectedAttachments, &options))
		require(status == "queued", 409, "message is no longer queued")
		must(json.Unmarshal(options, &j.options))
		require(j.options["canceling"] == nil, 409, "message is being canceled")
		stopped = a.stopChatTurnTx(ctx, t, p, session)
		j.loadTarget(ctx, t, a)
		must(j.engineErr)
		j.claim(ctx, t)
		accepted = a.chatAccepted(ctx, t, j)
	})
	jsonOut(w, 202, accepted)
}
