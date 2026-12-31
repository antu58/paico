package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Collaboration messages share the visible history but retain their own claim
// and dependency rules. Only the foreground dispatcher consumes other inputs.
const foregroundOwned = "coalesce(m.queue_input->'source'->>'kind','') NOT IN ('collaboration','business_event','schedule')"
const foregroundRunnable = foregroundOwned + " AND m.status='queued' AND NOT (m.queue_input ? 'canceling')"
const sessionInactiveStatus = `CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running'))
	OR EXISTS(SELECT 1 FROM ` + deliveryCards + ` c WHERE c.to_kind='pai' AND c.user_id=bot_sessions.user_id AND ((c.origin_session_id=bot_sessions.id AND c.need_callback) OR c.delivery_session_id=bot_sessions.id) AND c.status IN ('pending','running'))
	THEN 'running' ELSE 'idle' END`

type foregroundJob struct {
	host                                   *hostTurn
	p                                      actor
	bot, session, turn, messageID, message string
	options                                input
	replay                                 bool
	attachments                            []attachmentMetadata
	// Bound attachments are read again after the claim, not copied into the
	// queue payload. Only object metadata is durable in PostgreSQL.
	expectedAttachments int
}

func foregroundOptions(i input) input {
	// Persist only supported execution-form fields; never store arbitrary
	// client JSON or permit it to inject internal queue controls.
	o := input{}
	if i.yes("execute") {
		o["execute"] = mustJSON(true)
		require(i["account_id"] == nil, 400, "invalid execution account")
		for _, key := range []string{"node_id", "engine", "model", "thinking"} {
			if v := configString(i, key); v != "" {
				o[key] = jsonString(v)
			}
		}
	}
	return o
}

func (a *app) requireWritableChat(ctx context.Context, q querier, p actor, session string) string {
	bot := a.chatSessionBot(ctx, q, p, session)
	var archived bool
	err := q.QueryRowContext(ctx, `SELECT s.closed_at IS NOT NULL FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id)
		WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL`, p.UserID, session).Scan(&archived)
	require(err != sql.ErrNoRows, 409, deletionInProgress)
	must(err)
	require(!archived, 409, "TOPIC_ARCHIVED: 请先恢复话题")
	return bot
}

func (a *app) chatAccepted(ctx context.Context, q querier, j *foregroundJob) map[string]any {
	message := one(ctx, q, projectedMessages+`WHERE m.session_id=$2 AND m.id=$3`, j.p.UserID, j.session, j.messageID)
	var row struct{ Status string }
	must(json.Unmarshal(message, &row))
	return map[string]any{
		"session_id": j.session, "message_id": j.messageID, "queued": row.Status == "queued",
		"session": one(ctx, q, chatSessionSelect+`WHERE user_id=$1 AND id=$2`, j.p.UserID, j.session),
		"message": message,
	}
}

func (a *app) plainChat(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	i := chatBody(w, r)
	var message, delivery string
	if raw, ok := i["message"]; ok {
		require(json.Unmarshal(raw, &message) == nil, 400, "invalid message")
	}
	delivery = "queue"
	if raw, ok := i["delivery"]; ok {
		require(json.Unmarshal(raw, &delivery) == nil && (delivery == "queue" || delivery == "interrupt"), 400, "invalid delivery")
	}
	attachmentIDs := parseAttachmentIDs(i)
	localFiles := parseLocalFiles(i)
	require(strings.TrimSpace(message) != "" || len(attachmentIDs) > 0 || len(localFiles) > 0, 400, "invalid message")
	require(len(attachmentIDs)+len(localFiles) == 0 || !i.yes("execute"), 400, "attachments are supported for conversation messages, not task submission")
	require(a.botAccess(ctx, a.db, p, bot), 403, "Pai access denied")
	j := &foregroundJob{p: p, bot: bot, session: i.str("session_id"), turn: id(), messageID: id(), message: message, options: foregroundOptions(i)}
	if j.session != "" {
		safeID(j.session)
	}
	newSessionID := optionalSessionID(i, "new_session_id")
	clientMessageID := optionalClientMessageID(i)
	if _, quoted := i["quoted_message_id"]; quoted {
		mid := safeID(i.raw("quoted_message_id"))
		require(j.session != "" && clientMessageID != "" && !i.yes("execute"), 400, "invalid message reply")
		j.options["quoted_message_id"] = jsonString(mid)
		if raw, ok := i["expected_version"]; ok {
			var version int64
			require(json.Unmarshal(raw, &version) == nil && version > 0, 400, "invalid expected_version")
			j.options["expected_version"] = mustJSON(version)
		}
	}
	if newSessionID == "" && j.session == "" && clientMessageID != "" {
		newSessionID = digest(string(mustJSON([]string{"keyed-chat", p.UserID, bot, clientMessageID})))[:32]
	}
	explicitQueue := i.yes("explicit_queue")
	intent := delivery
	target := optionalSessionID(i, "turn_id")
	if target != "" {
		require(delivery == "interrupt" && j.session != "", 400, "invalid interrupt target")
		intent += "/" + target
	}
	if explicitQueue {
		require(delivery == "queue" && clientMessageID != "", 400, "invalid queue intent")
		intent = "enqueue"
	}
	var edits []canvasEdit
	if raw := i["canvas_states"]; raw != nil {
		require(j.session != "" && newSessionID == "" && clientMessageID != "" && !i.yes("execute") && i["quoted_message_id"] == nil && strings.TrimSpace(message) != "", 422, "ordinary chat required")
		edits = parseCanvasBatch(raw)
		j.options["canvas_states"] = mustJSON(edits)
	}
	receipt := intentReceipt{user: p.UserID, bot: bot, scope: "chat", key: clientMessageID, fingerprint: chatIntentHash(message, intent, attachmentIDs, j.options, localFiles)}
	if newSessionID != "" {
		var existing string
		raw, ok := i["session_id"]
		require((!ok || json.Unmarshal(raw, &existing) == nil) && existing == "", 400, "INVALID_SESSION_ID: session_id and new_session_id are mutually exclusive")
	}
	var stopped stoppedChatTurn
	var accepted map[string]any
	var queued, launch bool
	a.requireOwner(r)
	if clientMessageID == "" {
		panic(hostError{"INVALID_CLIENT_MESSAGE_ID", "", true})
	}
	if newSessionID != "" {
		j.session = newSessionID
	}
	overflow := !i.yes("execute") && overlong(message)
	receipt.session = j.session
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if newSessionID == "" {
			require(a.requireWritableChat(ctx, t, p, j.session) == bot, 404, "session not found")
			overflow = overflow && lookupConversationBot(ctx, t, p, j.session, internalConversation) == bot
		}
		require(overflow || len(message) <= 32<<10, 400, "invalid message")
		if mid := receipt.lookup(ctx, t); mid != "" {
			require(exists(ctx, t, "SELECT FROM session_messages WHERE session_id=$1 AND id=$2 AND NOT (queue_input ? 'canceling')", j.session, mid), 409, "INTENT_CANCELED: message was removed")
			j.messageID = mid
			accepted = a.chatAccepted(ctx, t, j)
		} else if delivery == "interrupt" && newSessionID == "" && target == "" {
			// Older clients omit the observed turn. Freeze the pre-offer baseline across retries.
			must(t.QueryRowContext(ctx, "SELECT coalesce(active_turn_id,'') FROM bot_sessions WHERE id=$1", j.session).Scan(&target))
		}
	})
	if accepted != nil {
		jsonOut(w, 202, accepted)
		return
	}
	mode := delivery
	if delivery == "queue" && !explicitQueue && !exists(ctx, a.db, "SELECT FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id IS NOT NULL", p.UserID, j.session) {
		mode = "direct"
	}
	preflight := a.offerHost(ctx, j, mode)
	storedBody := message
	if preflight.code == "" && overflow {
		src := a.stageFullText(ctx, p, j.host, message)
		defer func() {
			if accepted == nil || j.replay {
				a.retireUnclaimed(p, src)
			}
		}()
		storedBody = textOpening(message)
		j.options["full_text"] = mustJSON(src)
	}
	var prefix *stopPrefix
	if delivery == "interrupt" && preflight.code == "" {
		prefix = a.prepareStop(ctx, p, j.session, target)
		defer prefix.cleanup(a, p)
	}
	refresh := false
	admit := func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		// Recheck before creating even an empty session. If preferences
		// changed in flight, release the lock before a single fresh offer.
		if preflight.code == "" {
			preflight = a.recheckHost(ctx, t, j)
			if preflight.code == "HOST_CHANGED" && !refresh {
				refresh = true
				return
			}
		}
		if newSessionID != "" {
			j.session = newSessionID
			receipt.session = j.session
			if !a.insertChatSession(ctx, t, p, bot, j.session, "") {
				a.lockRequestedChatSession(ctx, t, p, bot, j.session)
				// Only the original server-marked first admission may be
				// replayed. Never admit a second message into a collided ID,
				// including empty shells or sessions created by system flows.
				saved := receipt.lookup(ctx, t)
				err := t.QueryRowContext(ctx, `SELECT id FROM session_messages WHERE session_id=$1 AND role='user'
					AND queue_input->>'lazy_first_client_message_id'=$2 AND NOT (queue_input ? 'canceling')`, j.session, clientMessageID).Scan(&j.messageID)
				require(err != sql.ErrNoRows, 409, sessionIDConflict)
				must(err)
				require(saved == "" || saved == j.messageID, 409, sessionIDConflict)
				accepted = a.chatAccepted(ctx, t, j)
				j.replay = true
				return
			}
			j.options["lazy_first_client_message_id"] = jsonString(clientMessageID)
		} else {
			require(a.requireWritableChat(ctx, t, p, j.session) == bot, 404, "session not found")
		}
		receipt.session = j.session
		if mid := receipt.lookup(ctx, t); mid != "" {
			require(exists(ctx, t, "SELECT 1 FROM session_messages WHERE session_id=$1 AND id=$2 AND NOT (queue_input ? 'canceling')", j.session, mid), 409, "INTENT_CANCELED: message was removed")
			j.messageID = mid
			j.replay = true
			accepted = a.chatAccepted(ctx, t, j)
			return
		}
		if preflight.code != "" {
			panic(preflight)
		}
		for idx, file := range localFiles {
			require(file.NodeID == j.host.n.host.node && !j.host.n.TrustedCloud, 409, "HOST_CHANGED: file does not belong to this computer")
			var same bool
			err := t.QueryRowContext(ctx, `SELECT session_id=$4 AND size_bytes=$5 AND filename=$6 AND NOT deleting AND NOT EXISTS(SELECT FROM session_intent_receipts d WHERE `+imageCopy+`) FROM chat_uploads u
				WHERE user_id=$1 AND node_id=$2 AND saved_path=$3`, p.UserID, file.NodeID, file.Path, j.session, file.SizeBytes, file.Name).Scan(&same)
			mustUnlessNoRows(err)
			if err == sql.ErrNoRows {
				localFiles[idx].Source = "reference"
			} else {
				require(same && !file.IsDirectory, 409, "attachment belongs to another conversation")
				localFiles[idx].Source = "transferred"
			}
		}
		if len(localFiles) > 0 {
			j.options["local_files"] = mustJSON(localFiles)
		}
		j.options["host_connection_id"] = jsonString(j.host.frame.ConnectionID)
		j.options["host_epoch"] = mustJSON(j.host.frame.HostEpoch)
		j.options["client_message_id"] = jsonString(clientMessageID)
		if j.options["quoted_message_id"] != nil && a.answerQuote(ctx, t, j, delivery, len(attachmentIDs)+len(localFiles), storedBody) {
			receipt.save(ctx, t, j.messageID)
			accepted = a.chatAccepted(ctx, t, j)
			return
		}
		active, workbench := lockChatSession(ctx, t, p, j.session)
		if workbench {
			expireTopicSplit(ctx, t, p.UserID, j.session, "")
			j.options["owner_workbench"] = mustJSON(true)
		} else {
			require(!i.yes("execute"), 403, "owner workbench conversation required")
		}
		if len(edits) != 0 {
			require(workbench, 403, "owner workbench conversation required")
			acks := make([]canvasAck, len(edits))
			states := make([]input, len(edits))
			for n, edit := range edits {
				acks[n] = a.applyCanvas(ctx, t, p, j.session, edit)
				states[n] = input{"message_id": jsonString(edit.Message), "version": mustJSON(edit.Version), "state": edit.State}
			}
			j.options["canvas_ack"] = mustJSON(acks)
			j.options["canvas_states"] = mustJSON(states)
		}
		queued = delivery == "queue" && (active || explicitQueue || exists(ctx, t, "SELECT FROM session_messages m WHERE session_id=$1 AND "+foregroundRunnable, j.session))
		selected := a.bindChatAttachments(ctx, t, p, bot, j.session, j.messageID, attachmentIDs, localFiles)
		for _, meta := range selected {
			j.attachments = append(j.attachments, meta.attachmentMetadata)
		}
		j.expectedAttachments = len(selected)
		preview := message
		if strings.TrimSpace(preview) == "" {
			if len(j.attachments) > 0 {
				preview = j.attachments[0].Filename
			} else if len(localFiles) > 0 {
				preview = localFiles[0].Name
			}
		}
		if !queued {
			if delivery == "interrupt" {
				stopped = a.stopChatTurnTx(ctx, t, p, j.session, prefix, target)
			}
			a.activateHost(ctx, t, j)
			launch = true
		}
		exec(ctx, t, `UPDATE bot_sessions SET title=CASE WHEN NOT title_customized AND title IN ('新会话','New chat') AND NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=$2 AND role IN ('user','assistant')) THEN $3 ELSE title END,
			last_message_at=now(),last_message_preview=$4,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, j.session, textPreview(preview, 24), textPreview(preview, 160))
		status, turn := "sent", any(j.turn)
		if queued {
			status, turn = "queued", nil
		}
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,attachment_count,queue_input,created_at)
			VALUES($1,$2,'user',$3,$4,$5,$6,$7,clock_timestamp())`, j.messageID, j.session, storedBody, status, turn, len(j.attachments), string(mustJSON(j.options)))
		receipt.save(ctx, t, j.messageID)
		accepted = a.chatAccepted(ctx, t, j)
	}
	tx(ctx, a.db, admit)
	if refresh {
		preflight = a.offerHost(ctx, j, mode)
		tx(ctx, a.db, admit)
	}
	if launch {
		a.finishStoppedChat(p, j.session, stopped)
		if stopped.turn != "" {
			a.cancelHost(p, stopped.turn)
		}
		go a.startHost(j)
	}
	a.foregroundDispatcher().signal()
	jsonOut(w, http.StatusAccepted, accepted)
}

func (a *app) runBackgroundForeground(ctx context.Context, j *foregroundJob) {
	j.p.Expires = time.Now().Add(11 * time.Minute)
	a.startHost(j)
}

type foregroundDispatcher struct {
	app         *app
	wake        chan struct{}
	cursorMu    sync.Mutex
	lastAccount string
}

func (a *app) foregroundDispatcher() *foregroundDispatcher {
	a.foregroundOnce.Do(func() { a.foregroundQueue = &foregroundDispatcher{app: a, wake: make(chan struct{}, 1)} })
	return a.foregroundQueue
}

func (d *foregroundDispatcher) signal() { signalWebhook(d.wake) }

func (a *app) foregroundReady() string {
	return ` FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
	JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id) JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
	WHERE ` + foregroundRunnable + ` AND s.active_turn_id IS NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL AND NOT EXISTS(SELECT 1` + runnableCollaborationTurns + a.scheduleSlots() + ` AND q.delivery_session_id=m.session_id AND (q.created_at,q.id)<(m.created_at,m.id))`
}

// Limit queued foreground claims per account, not unrelated hosted card turns.
const foregroundAccountFree = ` AND NOT EXISTS (SELECT 1 FROM bot_sessions busy
	WHERE busy.user_id=s.user_id AND busy.active_turn_id IS NOT NULL AND busy.active_turn_expires_at IS NOT NULL
 AND NOT EXISTS(SELECT FROM ` + deliveryCards + ` card WHERE card.delivery_session_id=busy.id AND card.turn_id=busy.active_turn_id AND card.status='running'))`

func (d *foregroundDispatcher) claim(ctx context.Context) *foregroundJob {
	// Rotate by account, including past a busy account lock. Do not hold
	// cursorMu across SQL. The cursor is only a fairness hint; the transaction
	// below owns the concurrency limit and the FIFO decision.
	d.cursorMu.Lock()
	after := d.lastAccount
	d.cursorMu.Unlock()
	rows, err := d.app.db.QueryContext(ctx, `SELECT s.user_id`+d.app.foregroundReady()+foregroundAccountFree+
		` GROUP BY s.user_id ORDER BY (s.user_id<=$1),s.user_id LIMIT 16`, after)
	must(err)
	defer rows.Close()
	var users []string
	for rows.Next() {
		var user string
		must(rows.Scan(&user))
		users = append(users, user)
	}
	must(rows.Err())
	for _, user := range users {
		job := d.claimAccount(ctx, user)
		d.cursorMu.Lock()
		d.lastAccount = user
		d.cursorMu.Unlock()
		if job != nil {
			return job
		}
	}
	return nil
}

func (d *foregroundDispatcher) claimAccount(ctx context.Context, user string) (job *foregroundJob) {
	tx(ctx, d.app.db, func(t *sql.Tx) {
		var locked bool
		must(t.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", user).Scan(&locked))
		if !locked {
			return
		}
		j := &foregroundJob{p: actor{UserID: user}, turn: id()}
		var options []byte
		err := t.QueryRowContext(ctx, `SELECT s.id,s.bot_id,u.subject,m.id,m.content,m.attachment_count,m.queue_input`+d.app.foregroundReady()+foregroundAccountFree+
			` AND s.user_id=$1 ORDER BY m.created_at,m.id LIMIT 1 FOR UPDATE OF s,m`, user).
			Scan(&j.session, &j.bot, &j.p.Subject, &j.messageID, &j.message, &j.expectedAttachments, &options)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		must(json.Unmarshal(options, &j.options))
		job = j
	})
	if job != nil && !d.app.claimHost(ctx, job, nil) {
		return nil
	}
	return
}

func (d *foregroundDispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for ctx.Err() == nil {
				didWork := func() (worked bool) {
					defer func() {
						if v := recover(); v != nil && ctx.Err() == nil {
							log.Printf("foreground queue: %T", v)
						}
					}()
					j := d.claim(ctx)
					if j == nil {
						return false
					}
					d.signal()
					d.app.runBackgroundForeground(ctx, j)
					return true
				}()
				if didWork {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-d.wake:
				case <-ticker.C:
				}
			}
		}()
	}
	<-ctx.Done()
}
