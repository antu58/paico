package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/skiff/server/internal/connector"
	"github.com/lib/pq"
)

type imTurnContextKey struct{}

type imJob struct {
	seq                                 int64
	user, bot, session, turn, messageID string
	name, persona, body, externalID     string
	actor                               actor
	target                              cloudChatTarget
	engineErr                           error
}

type imDispatcher struct {
	app                  *app
	wakeModel, wakeReply chan struct{}
	execute              func(context.Context, *imJob) (chatModelReply, error)
	send                 func(context.Context, string, string, connector.Delivery) error
}

const imAttentionText = "需要你在派派协作工作台确认，请打开此会话处理。"
const legacyIMAttentionText = "需要你在轻舟工作台确认，请打开此会话处理。"

// The immutable initial migration still enqueues the old system notice.
// Only translate standalone notices produced by that trigger, never a
// model's reply or a user's ordinary message (even verbatim matches).
func imReplyText(eventID string, systemGenerated bool, text string) string {
	if systemGenerated && strings.HasPrefix(eventID, "skiff.attention.") && text == legacyIMAttentionText {
		return imAttentionText
	}
	return text
}

func (a *app) imDispatcher() *imDispatcher {
	a.imOnce.Do(func() {
		a.imQueue = &imDispatcher{app: a, wakeModel: make(chan struct{}, 1), wakeReply: make(chan struct{}, 1), execute: a.executeIM,
			send: func(ctx context.Context, user, key string, m connector.Delivery) error {
				return a.imManager().Send(ctx, user, key, m)
			},
		}
	})
	return a.imQueue
}
func (d *imDispatcher) signal() { signalWebhook(d.wakeModel); signalWebhook(d.wakeReply) }

// Only committed admissions enter the queues. Model and network work have
// separate bounded pools, so a disconnected IM never occupies a model slot.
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
	pool(4, d.wakeModel, d.workModel)
	pool(2, d.wakeReply, d.workReply)
	workers.Wait()
}

const imReady = ` FROM connector_inbox i JOIN bot_sessions s ON s.id=i.session_id
	JOIN connectors c ON (c.user_id,c.id,c.bot_id)=(i.user_id,i.connector_id,i.bot_id)
	JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id) JOIN users u ON u.id=i.user_id
	WHERE i.state='queued' AND c.enabled AND c.app_id=i.source_app_id AND s.active_turn_id IS NULL AND s.deleting_at IS NULL
	AND b.deleting_at IS NULL AND b.deleted_at IS NULL` + noForegroundQueue

func (d *imDispatcher) claim(ctx context.Context) *imJob {
	var candidate int64
	var user string
	err := d.app.db.QueryRowContext(ctx, "SELECT i.seq,i.user_id"+imReady+" ORDER BY i.seq LIMIT 1").Scan(&candidate, &user)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	must(err)
	var job *imJob
	d.app.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, user)
		j := &imJob{seq: candidate, user: user, turn: id(), messageID: id(), actor: actor{UserID: user, Expires: time.Now().Add(11 * time.Minute)}}
		err := t.QueryRowContext(ctx, "SELECT s.id,s.bot_id,b.name,b.persona,u.subject"+imReady+" AND i.seq=$1 FOR UPDATE OF s,i", candidate).
			Scan(&j.session, &j.bot, &j.name, &j.persona, &j.actor.Subject)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		// Preserve ordered messages as one visible user turn. Cap both rows and
		// bytes; any remainder is still queued for the next free turn.
		type part struct {
			Seq    int64
			Sender string
			Body   string
			SentAt time.Time
		}
		var arrived []part
		must(json.Unmarshal(many(ctx, t, `SELECT seq,sender_id AS sender,body,sent_at AS "SentAt" FROM connector_inbox
			WHERE session_id=$1 AND source_app_id=(SELECT source_app_id FROM connector_inbox WHERE seq=$2) AND state='queued' ORDER BY seq LIMIT 32`, j.session, candidate), &arrived))
		batch := arrived[:0]
		size := 0
		var seqs []int64
		var multipleSenders bool
		for _, m := range arrived {
			size += len(m.Body) + len(m.Sender) + 8
			if len(batch) > 0 && size > 32<<10 {
				break
			}
			multipleSenders = multipleSenders || m.Sender != arrived[0].Sender
			batch = append(batch, m)
			seqs = append(seqs, m.Seq)
		}
		// The provider's SDK may dispatch callbacks on different goroutines.
		// Within this admitted batch its timestamp orders messages, with the
		// database sequence (stable input order) resolving ties.
		slices.SortStableFunc(batch, func(l, r part) int { return l.SentAt.Compare(r.SentAt) })
		var texts []string
		for _, m := range batch {
			text := m.Body
			if multipleSenders {
				text = "[" + m.Sender + "] " + text
			}
			texts = append(texts, text)
		}
		j.body = strings.Join(texts, "\n")
		j.target, j.engineErr = d.app.resolveCloudChatTarget(ctx, t, user, j.session)
		j.externalID = j.target.ExternalSessionID
		exec(ctx, t, `UPDATE bot_sessions SET status='running',active_turn_id=$2,chat_engine=coalesce(chat_engine,$3),last_message_preview=$4,last_message_at=now(),updated_at=now() WHERE id=$1`, j.session, j.turn, j.target.Engine, textPreview(j.body, 160))
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user',$3,'sending',$4)`, j.messageID, j.session, j.body, j.turn)
		exec(ctx, t, `UPDATE connector_inbox SET state=CASE WHEN seq=$1 THEN 'running' ELSE 'merged' END,turn_id=$2 WHERE seq=ANY($3)`, candidate, j.turn, pq.Array(seqs))
		job = j
	})
	return job
}

func (a *app) executeIM(ctx context.Context, j *imJob) (chatModelReply, error) {
	if j.engineErr != nil {
		return chatModelReply{}, j.engineErr
	}
	a.checkQuota(ctx, a.db, j.user, int64(len(j.body)))
	if !a.startChatStream(ctx, j.actor, j.bot, j.session, j.turn) {
		return chatModelReply{}, errors.New("turn ended")
	}
	return a.invokePlainChatModel(context.WithValue(ctx, imTurnContextKey{}, true), j.actor, j.bot, j.session, j.turn, j.messageID, j.name, j.persona, j.body, j.target, j.externalID, nil, true)
}

func (d *imDispatcher) workModel(parent context.Context) bool {
	j := d.claim(parent)
	if j == nil {
		return false
	}
	signalWebhook(d.wakeModel)
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	var reply chatModelReply
	var runErr error
	func() {
		defer func() {
			if v := recover(); v != nil {
				runErr = fmt.Errorf("IM inference: %T", v)
			}
		}()
		reply, runErr = d.execute(ctx, j)
	}()
	for {
		if d.persistOutcome(j, reply, runErr) {
			break
		}
		select {
		case <-parent.Done():
			return true
		case <-time.After(2 * time.Second):
		}
	}
	d.signal()
	return true
}

func (d *imDispatcher) persistOutcome(j *imJob, r chatModelReply, runErr error) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("IM outcome persistence: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	replyID, streamStatus := id(), "failed"
	tx(ctx, d.app.db, func(t *sql.Tx) {
		userLock(ctx, t, j.user)
		valid := exists(ctx, t, `SELECT 1 FROM connector_inbox i JOIN connectors c ON (c.user_id,c.id)=(i.user_id,i.connector_id)
			WHERE i.seq=$1 AND i.state='running' AND i.turn_id=$2 AND c.enabled AND c.app_id=i.source_app_id AND i.session_id=$3`, j.seq, j.turn, j.session)
		stored := finishPlainChatMessageTx(ctx, t, j.actor, j.session, j.turn, replyID, r, valid && runErr == nil && strings.TrimSpace(r.Text) != "", chatFailureReason(runErr, ""))
		if !valid {
			exec(ctx, t, `UPDATE connector_inbox SET state='done' WHERE seq=$1 AND state='running' AND turn_id=$2`, j.seq, j.turn)
			return
		}
		text := chatFailureReason(runErr, "这条消息处理失败，请到派派协作工作台查看会话后重试。")
		if stored {
			streamStatus = "completed"
			text = r.Text
		}
		if exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you`, j.session) {
			text += "\n" + imAttentionText
		}
		exec(ctx, t, `UPDATE connector_inbox SET state='reply',reply_text=$2 WHERE seq=$1 AND turn_id=$3`, j.seq, text, j.turn)
	})
	d.app.chatStreams.finish(j.user, j.session, j.turn, streamStatus, replyID)
	d.app.collaborationDispatcher().signal()
	d.app.foregroundDispatcher().signal()
	return true
}

func (d *imDispatcher) workReply(ctx context.Context) bool {
	var seq int64
	var user, key, session, eventID string
	var systemGenerated bool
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
		RETURNING i.seq,i.user_id,i.connector_id,i.session_id,i.external_chat_id,i.reply_id,i.reply_text,i.source_app_id,
			i.external_message_id,(i.turn_id IS NULL AND i.sender_id='' AND i.body='' AND i.reply_id='')`).Scan(&seq, &user, &key, &session, &delivery.ChatID, &delivery.ReplyID, &delivery.Text, &delivery.AppID, &eventID, &systemGenerated)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	must(err)
	signalWebhook(d.wakeReply)
	delivery.Text = imReplyText(eventID, systemGenerated, delivery.Text)
	delivery.DeliveryID = digest(fmt.Sprintf("im-reply|%s|%s|%d", user, key, seq))[:32]
	sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	sendErr := d.send(sendCtx, user, key, delivery)
	// On process loss the next boot retries the same delivery ID. No retry
	// of a network failure enters model inference again.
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
					exec(commitCtx, t, `UPDATE connector_inbox SET state='reply',available_at=clock_timestamp()+ make_interval(secs=>least(300,power(2,least(attempts,9))::int)) WHERE seq=$1 AND state='sending'`, seq)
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
	// An interrupted model might already have dispatched a task. Keep history
	// and tell the sender to inspect it, while replaying only safe queued work.
	exec(ctx, a.db, `UPDATE connector_inbox SET state='reply',reply_text='处理消息时服务已重启，请到派派协作工作台查看已有任务后重试。' WHERE state='running'`)
	exec(ctx, a.db, `UPDATE connector_inbox SET state='reply' WHERE state='sending'`)
}
