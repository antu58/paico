package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type stoppedChatTurn struct {
	turn, replyID   string
	generation      int
	canceledWorkers int
}

// Snapshot the visible prefix at the stop request. Storing it must not
// wait on the host while holding the account or attachment deletion lock.
type stopPrefix struct {
	turn, text string
	original   *fullText
}

func (prefix *stopPrefix) cleanup(a *app, p actor) {
	if prefix != nil && prefix.original != nil {
		a.retireUnclaimed(p, *prefix.original)
	}
}

func (a *app) prepareStop(ctx context.Context, p actor, session, turn string) *stopPrefix {
	stream := a.chatStreams.get(p.UserID, session, turn)
	if stream == nil {
		return nil
	}
	stream.mu.Lock()
	text := string(stream.current)
	stream.mu.Unlock()
	prefix := &stopPrefix{turn: turn, text: text}
	if !overlong(text) || strings.TrimSpace(text) == "" {
		return prefix
	}
	for _, n := range a.userHosts(p) {
		n.host.mu.Lock()
		x := n.host.turns[turn]
		n.host.mu.Unlock()
		if x != nil && x.frame.SessionID == session && x.call.Actor.Subject == p.Subject {
			src := a.stageFullText(ctx, p, x, text)
			prefix.original = &src
			prefix.text = textOpening(text)
			return prefix
		}
	}
	return nil // A racing finish removed the live turn.
}

// Caller holds the account and session locks. Fence only this turn and its work.
func (a *app) stopChatTurnTx(ctx context.Context, t *sql.Tx, p actor, session string, prefix *stopPrefix, target ...string) (stopped stoppedChatTurn) {
	must(t.QueryRowContext(ctx, `SELECT coalesce(active_turn_id,''),coalesce(active_turn_generation,0) FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, session).Scan(&stopped.turn, &stopped.generation))
	require(len(target) == 0 || stopped.turn == target[0], 409, "TURN_CHANGED: 当前轮次已变化")
	if stopped.turn == "" {
		return
	}
	ingressOutcome(ctx, t, session, stopped.turn, "", "stopped")
	var nodes []string
	nodes, stopped.canceledWorkers = cancelWorkers(ctx, t, p.UserID, "execution_canceled", turnWorkers, session, stopped.turn)
	for _, node := range nodes {
		onTransactionCommit(t, func() { a.pushWorkerCommands(context.WithoutCancel(ctx), p.UserID, node) })
	}
	partial := ""
	var thinkingMS *int64
	var original any
	if stream := a.chatStreams.get(p.UserID, session, stopped.turn); stream != nil {
		partial = stream.freeze()
		onTransactionRollback(t, stream.unfreeze)
		if prefix != nil && prefix.turn == stopped.turn && (prefix.original != nil || overlong(partial)) {
			partial = prefix.text
			if prefix.original != nil {
				original = string(mustJSON(prefix.original))
			}
		} else {
			require(!overlong(partial), 409, "TURN_CHANGED: 当前轮次已变化")
		}
		if strings.TrimSpace(partial) != "" {
			ms := stream.markBody()
			thinkingMS = &ms
		}
	}
	expireApprovals(ctx, t, session, stopped.turn)
	expireTopicSplit(ctx, t, p.UserID, session, stopped.turn)
	exec(ctx, t, `UPDATE session_messages SET status='sent',error='' WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sending'`, session, stopped.turn)
	if strings.TrimSpace(partial) != "" {
		stopped.replyID = id()
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id,interrupted,created_at,queue_input)
			VALUES($1,$2,'assistant',$3,$4,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$4 LIMIT 1),true,clock_timestamp(),jsonb_strip_nulls(jsonb_build_object('thinking_ms',$5::bigint,'full_text',$6::jsonb)))`, stopped.replyID, session, partial, stopped.turn, thinkingMS, original)
	}

	if card := turnCollaboration(ctx, t, p.UserID, session, stopped.turn); card != "" {
		var stops collaborationStops
		stops.cancelBranch(ctx, t, p, card, stopped.turn)
		onTransactionCommit(t, func() { a.finishCollaborationStops(ctx, p, stops) })
	}
	preview := textPreview(partial, 160)

	changed(ctx, t, `UPDATE bot_sessions SET active_turn_id=NULL,active_turn_expires_at=NULL,status=`+sessionInactiveStatus+`,updated_at=now(),
		needs_you=skiff_session_pending(id),
		last_message_at=CASE WHEN $4<>'' THEN now() ELSE last_message_at END,
		last_message_preview=CASE WHEN $4<>'' THEN $4 ELSE last_message_preview END,
		unread_count=unread_count+CASE WHEN $4<>'' THEN 1 ELSE 0 END WHERE user_id=$1 AND id=$2 AND active_turn_id=$3`, p.UserID, session, stopped.turn, preview)
	finishWorkspaceClose(ctx, t, p.UserID, session, stopped.turn, false)
	return
}

func (a *app) finishStoppedChat(p actor, session string, stopped stoppedChatTurn) {
	if stopped.turn == "" {
		return
	}
	a.chatStreams.finish(p.UserID, session, stopped.turn, "canceled", stopped.replyID)
	a.revokeTurnCalls(p.UserID, session, stopped.turn)
	if stopped.canceledWorkers > 0 {
		a.cleanupDeletedSkills(context.Background(), p.UserID)
	}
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

func (a *app) abortChatTurn(p actor, session, turn string, generation int) {
	if turn != "" {
		a.cancelHost(p, turn)
	}
}

// A restart invalidates all reservations and in-flight turns.
func (a *app) recoverChatTurns(ctx context.Context) {
	type abandoned struct {
		p             actor
		session, turn string
		generation    int
	}
	var turns []abandoned
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, `UPDATE session_messages SET status='failed',error='PAI_HOST_OFFLINE' WHERE status='queued' AND queue_input ? 'host_connection_id' AND NOT(queue_input ? 'canceling')`)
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
			if exists(ctx, t, "SELECT FROM "+deliveryCards+" c WHERE delivery_session_id=$1 AND turn_id=$2", old.session, old.turn) {
				continue
			}
			reason := localized(userLanguage(ctx, t, old.p.UserID), "回复中断，请重试", "Reply interrupted. Try again.")
			if note := recordReplyFailure(ctx, t, old.session, old.turn, reason); note != "" {
				exec(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=now(),last_message_preview=$2 WHERE id=$1", old.session, textPreview(note, 160))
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
	if all || cancelQueued {
		defer a.cleanupUploads(ctx, p.UserID, "")
	}
	a.requireWritableChat(ctx, a.db, p, session)
	turn := expectedTurn
	if turn == "" {
		must(a.db.QueryRowContext(ctx, "SELECT coalesce(active_turn_id,'') FROM bot_sessions WHERE user_id=$1 AND id=$2", p.UserID, session).Scan(&turn))
	}
	prefix := a.prepareStop(ctx, p, session, turn)
	defer prefix.cleanup(a, p)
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
		stopped = a.stopChatTurnTx(ctx, t, p, session, prefix)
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
	canceledWorkers += stopped.canceledWorkers
	stopped.canceledWorkers = 0 // release the attachment lock before the deferred cleanup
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
		"session":         one(ctx, conn, chatSessionSelect+`WHERE user_id=$1 AND id=$2`, p.UserID, session),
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
		retireFullText(cleanup, t, p.UserID, "", session, message)
		var files []byte
		must(t.QueryRowContext(cleanup, `DELETE FROM session_messages WHERE session_id=$1 AND id=$2 AND status='queued' RETURNING queue_input->'local_files'`, session, message).Scan(&files))
		if len(files) > 0 {
			exec(cleanup, t, `UPDATE chat_uploads u SET deleting=true WHERE u.user_id=$1 AND u.session_id=$2
 AND $3::jsonb @> jsonb_build_array(jsonb_build_object('node_id',u.node_id,'path',u.saved_path,'source','transferred'))
 AND `+draftUpload, p.UserID, session, string(files))
		}
		// The canceled message may have supplied the conversation's most
		// recent preview. Reproject it from remaining authoritative messages.
		exec(cleanup, t, `UPDATE bot_sessions SET updated_at=now(),
			last_message_at=coalesce((SELECT m.created_at FROM session_messages m WHERE m.session_id=$2 AND m.role IN ('user','assistant') ORDER BY m.position DESC LIMIT 1),created_at),
			last_message_preview=coalesce((SELECT left(coalesce(
				CASE WHEN m.role='assistant' AND m.status='failed' THEN nullif(btrim(m.error),'') END,nullif(btrim(m.content),''),
				(SELECT filename FROM session_attachments a WHERE a.session_id=$2 AND a.message_id=m.id AND NOT a.deleting ORDER BY a.created_at,a.id LIMIT 1),''),160)
				FROM session_messages m WHERE m.session_id=$2 AND m.role IN ('user','assistant') ORDER BY m.position DESC LIMIT 1),'')
			WHERE user_id=$1 AND id=$2`, p.UserID, session)
	})
}

func (a *app) cancelQueuedMessage(w http.ResponseWriter, r *http.Request) {
	p, ctx, session, message := who(r), r.Context(), safeID(r.PathValue("id")), safeID(r.PathValue("messageId"))
	defer a.foregroundDispatcher().signal()
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		tx(ctx, conn, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.requireWritableChat(ctx, t, p, session)
			markQueuedCancellation(ctx, t, session, message)
		})
		a.removeQueuedMessage(ctx, conn, p, session, message)
	})
	w.WriteHeader(204)
}

func (a *app) interruptWithQueuedMessage(w http.ResponseWriter, r *http.Request) {
	p, ctx, session, message := who(r), r.Context(), safeID(r.PathValue("id")), safeID(r.PathValue("messageId"))
	j := &foregroundJob{p: p, session: session, messageID: message, turn: id()}
	j.bot = a.requireWritableChat(ctx, a.db, p, session)
	var opts []byte
	var target string
	err := a.db.QueryRowContext(ctx, "SELECT content,attachment_count,queue_input,(SELECT coalesce(active_turn_id,'') FROM bot_sessions WHERE id=$1) FROM session_messages m WHERE session_id=$1 AND id=$2 AND role='user' AND "+foregroundRunnable, session, message).Scan(&j.message, &j.expectedAttachments, &opts, &target)
	require(err != sql.ErrNoRows, 404, "queued message not found")
	must(err)
	must(json.Unmarshal(opts, &j.options))
	if r.ContentLength != 0 {
		if observed := optionalSessionID(readInput(w, r), "turn_id"); observed != "" {
			target = observed
		}
	}
	require(a.claimHost(ctx, j, &target), 409, "message is no longer queued")
	go a.startHost(j)
	jsonOut(w, 202, a.chatAccepted(ctx, a.db, j))
}
