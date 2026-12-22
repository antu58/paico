package main

import (
	"context"
	"database/sql"
	"log"
	"time"
)

func foregroundReplyID(session, turn string) string {
	return digest("foreground-reply|" + session + "|" + turn)[:32]
}

// Only foreground claims set a deadline. Other kinds of turn have their
// own durable queues and recovery protocols.
func (a *app) renewForegroundTurn(user, session, turn string) func() {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				beat, stop := context.WithTimeout(ctx, 5*time.Second)
				renewed, err := a.extendForegroundTurn(beat, user, session, turn)
				stop()
				if err != nil {
					log.Printf("foreground renewal failed session=%s turn=%s", session, turn)
					continue
				}
				if !renewed {
					return
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (a *app) extendForegroundTurn(ctx context.Context, user, session, turn string) (bool, error) {
	r, err := a.db.ExecContext(ctx, `UPDATE bot_sessions SET active_turn_expires_at=clock_timestamp()+interval '90 seconds'
 WHERE user_id=$1 AND id=$2 AND active_turn_id=$3 AND active_turn_expires_at>clock_timestamp()`, user, session, turn)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func (a *app) runForegroundRecovery(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.reapForegroundTurns(ctx)
			a.expireAdmissions(ctx)
		}
	}
}

type expiredForeground struct {
	p             actor
	session, turn string
}

func (a *app) reapForegroundTurns(ctx context.Context) {
	rows, err := a.db.QueryContext(ctx, `SELECT s.user_id,u.subject,s.id,s.active_turn_id FROM bot_sessions s JOIN users u ON u.id=s.user_id
 WHERE active_turn_id IS NOT NULL AND active_turn_expires_at<now() ORDER BY active_turn_expires_at LIMIT 32`)
	if err != nil {
		log.Print("foreground expiry scan failed")
		return
	}
	var batch []expiredForeground
	for rows.Next() {
		var j expiredForeground
		if err = rows.Scan(&j.p.UserID, &j.p.Subject, &j.session, &j.turn); err != nil {
			break
		}
		batch = append(batch, j)
	}
	if err != nil || rows.Err() != nil {
		log.Print("foreground expiry scan incomplete")
	}
	rows.Close()
	for _, j := range batch {
		if ctx.Err() != nil {
			return
		}
		a.recoverForegroundTurn(ctx, j)
	}
}

func (a *app) recoverForegroundTurn(parent context.Context, j expiredForeground) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("foreground expiry retry session=%s turn=%s error=%T", j.session, j.turn, v)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	generation := -1
	var replyID string
	var handoff bool
	tx(ctx, a.db, func(t *sql.Tx) {
		var locked bool
		must(t.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", j.p.UserID).Scan(&locked))
		if !locked {
			return
		}
		err := t.QueryRowContext(ctx, `SELECT coalesce(active_turn_generation,0) FROM bot_sessions
   WHERE user_id=$1 AND id=$2 AND active_turn_id=$3 AND active_turn_expires_at<clock_timestamp() FOR UPDATE SKIP LOCKED`, j.p.UserID, j.session, j.turn).Scan(&generation)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		expireApprovals(ctx, t, j.session, j.turn)
		if card := turnCollaboration(ctx, t, j.p.UserID, j.session, j.turn); card != "" {
			settleCard(ctx, t, j.p.UserID, card, "failed", "HOST_TIMEOUT", false)
		}
		err = t.QueryRowContext(ctx, `SELECT id FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(session_messages.session_id,session_messages.id)) AND NOT interrupted AND reply_to_message_id IS NOT NULL LIMIT 1`, j.session, j.turn).Scan(&replyID)
		if err == sql.ErrNoRows {
			handoff = exists(ctx, t, deviceHandoff, j.session, j.turn)
			finishPlainChatMessageTx(ctx, t, j.p, j.session, j.turn, "", chatModelReply{}, false, "回复超时未能保存，请检查任务进度后重试")
			return
		}
		must(err)
		exec(ctx, t, "UPDATE session_messages SET status='sent',error='' WHERE session_id=$1 AND turn_id=$2 AND status='sending'", j.session, j.turn)
		changed(ctx, t, `UPDATE bot_sessions SET status=`+sessionInactiveStatus+`,active_turn_id=NULL,active_turn_expires_at=NULL,updated_at=now() WHERE id=$1 AND active_turn_id=$2`, j.session, j.turn)
		finishWorkspaceClose(ctx, t, j.p.UserID, j.session, j.turn, true)
	})
	if generation < 0 {
		return
	}
	status := "failed"
	if replyID != "" || handoff {
		status = "completed"
	}
	a.chatStreams.finish(j.p.UserID, j.session, j.turn, status, replyID)
	a.revokeTurnCalls(j.p.UserID, j.session, j.turn)
	a.foregroundDispatcher().signal()
	a.collaborationDispatcher().signal()
	a.imDispatcher().signal()
	if replyID == "" {
		a.abortChatTurn(j.p, j.session, j.turn, generation)
	}
	log.Printf("foreground expiry session=%s turn=%s status=%s", j.session, j.turn, status)
}
