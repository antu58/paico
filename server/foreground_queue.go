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
const noForegroundQueue = ` AND NOT EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND ` + foregroundRunnable + `)`
const sessionInactiveStatus = `CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ` + collaborationActive + `)
	OR EXISTS(SELECT 1 FROM task_cards c WHERE c.to_kind='pai' AND c.user_id=bot_sessions.user_id AND ((c.origin_session_id=bot_sessions.id AND c.need_callback) OR c.target_session_id=bot_sessions.id) AND c.status IN ('pending','running'))
	THEN 'running' ELSE 'idle' END`

type foregroundJob struct {
	host                                                                      *hostTurn
	p                                                                         actor
	bot, session, turn, messageID, name, persona, message, prompt, externalID string
	target                                                                    cloudChatTarget
	engineErr                                                                 error
	options                                                                   input
	pendingProposal, replay                                                   bool
	images                                                                    []chatImage
	attachments                                                               []attachmentMetadata
	// Bound attachments are read again after the claim, not copied into the
	// queue payload. Only object metadata is durable in PostgreSQL.
	readBound           bool
	expectedAttachments int
}

func foregroundOptions(i input) input {
	// Persist only supported execution-form fields; never store arbitrary
	// client JSON or permit it to inject internal queue controls.
	o := input{}
	if i.yes("execute") {
		o["execute"] = mustJSON(true)
		if account := i.executionAccount(); account != "" {
			o["account_id"] = jsonString(account)
		}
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
	require(exists(ctx, q, `SELECT 1 FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id)
		WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL`, p.UserID, session), 409, deletionInProgress)
	return bot
}

func (a *app) chatAccepted(ctx context.Context, q querier, j *foregroundJob) map[string]any {
	message := one(ctx, q, `SELECT `+publicSessionMessageColumns+`,`+messageAttachments+` FROM session_messages m`+messageDecision+`WHERE m.session_id=$2 AND m.id=$3`, j.p.UserID, j.session, j.messageID)
	var row struct{ Status string }
	must(json.Unmarshal(message, &row))
	return map[string]any{
		"session_id": j.session, "message_id": j.messageID, "queued": row.Status == "queued",
		"session": one(ctx, q, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE user_id=$1 AND id=$2`, j.p.UserID, j.session),
		"message": message,
	}
}

func (a *app) plainChat(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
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
	require((strings.TrimSpace(message) != "" || len(attachmentIDs) > 0 || len(localFiles) > 0) && len(message) <= 32<<10, 400, "invalid message")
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
	if explicitQueue {
		require(delivery == "queue" && clientMessageID != "", 400, "invalid queue intent")
		intent = "enqueue"
	}
	receipt := intentReceipt{user: p.UserID, bot: bot, scope: "chat", key: clientMessageID, fingerprint: chatIntentHash(message, intent, attachmentIDs, j.options, localFiles)}
	if len(localFiles) > 0 {
		j.options["local_files"] = mustJSON(localFiles)
	}
	if newSessionID != "" {
		var existing string
		raw, ok := i["session_id"]
		require((!ok || json.Unmarshal(raw, &existing) == nil) && existing == "", 400, "INVALID_SESSION_ID: session_id and new_session_id are mutually exclusive")
	}
	var stopped stoppedChatTurn
	var accepted map[string]any
	var queued, launch bool
	hosted := a.hosted(ctx, a.db, p.UserID, bot)
	var preflight hostError
	if hosted {
		a.requireOwner(r)
		if clientMessageID == "" {
			panic(hostError{"INVALID_CLIENT_MESSAGE_ID", "", true})
		}
		if newSessionID != "" {
			j.session = newSessionID
		}
		receipt.session = j.session
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			if newSessionID == "" {
				require(a.requireWritableChat(ctx, t, p, j.session) == bot, 404, "session not found")
			}
			if mid := receipt.lookup(ctx, t); mid != "" {
				require(exists(ctx, t, "SELECT FROM session_messages WHERE session_id=$1 AND id=$2 AND NOT (queue_input ? 'canceling')", j.session, mid), 409, "INTENT_CANCELED: message was removed")
				j.messageID = mid
				accepted = a.chatAccepted(ctx, t, j)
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
		preflight = a.offerHost(ctx, j, mode)
	} else {
		a.reportBotFiles(ctx, p.UserID)
	}
	admit := func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if newSessionID != "" {
			j.session = newSessionID
			receipt.session = j.session
			if !a.insertChatSession(ctx, t, p, bot, j.session, "") {
				a.lockRequestedChatSession(ctx, t, p, bot, j.session)
				// Only the original server-marked first admission may be
				// replayed. Never admit a second message into a collided ID,
				// including empty shells or sessions created by system flows.
				require(clientMessageID != "", 409, sessionIDConflict)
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
			if clientMessageID != "" {
				j.options["lazy_first_client_message_id"] = jsonString(clientMessageID)
			}
		} else if j.session == "" {
			j.session = a.createChatSession(ctx, t, p, bot, "")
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
		if hosted {
			if preflight.code != "" {
				panic(preflight)
			}
			if e := a.recheckHost(ctx, t, j); e.code != "" {
				panic(e)
			}
			j.options["host_connection_id"] = jsonString(j.host.frame.ConnectionID)
			j.options["host_epoch"] = mustJSON(j.host.frame.HostEpoch)
		}
		if clientMessageID != "" {
			j.options["client_message_id"] = jsonString(clientMessageID)
		}
		if j.options["quoted_message_id"] != nil && a.answerQuote(ctx, t, j, delivery, len(attachmentIDs)+len(localFiles)) {
			receipt.save(ctx, t, j.messageID)
			accepted = a.chatAccepted(ctx, t, j)
			return
		}
		if !hosted {
			_, targetErr := a.resolveBackgroundChatTarget(ctx, t, p.UserID, bot, j.session)
			require(targetErr == nil, 409, setupRequired)
		}
		active, workbench := lockCloudChatSession(ctx, t, p, j.session)
		if workbench {
			j.options["owner_workbench"] = mustJSON(true)
		} else {
			require(!i.yes("execute"), 403, "owner workbench conversation required")
		}
		if hosted {
			queued = delivery == "queue" && (active || explicitQueue || exists(ctx, t, "SELECT FROM session_messages m WHERE session_id=$1 AND "+foregroundRunnable, j.session))
		} else if newSessionID != "" || clientMessageID != "" && delivery == "queue" {
			// Preserve atomic initial defaults on lazy creation. Existing
			// conversations resolve and switch only when claimed.
			if newSessionID != "" {
				j.loadTarget(ctx, t, a)
				must(j.engineErr)
			}
			queued = true
			// Freeze the admission fact before inserting this row. A temporarily
			// unavailable dispatcher slot is not an earlier turn.
			if !explicitQueue && !active && !exists(ctx, t,
				"SELECT 1"+a.foregroundReady()+" AND s.user_id=$1 UNION ALL SELECT 1"+
					runnableCollaborationTurns+a.scheduleSlots()+" AND q.target_session_id=$2", p.UserID, j.session) &&
				exists(ctx, t, "SELECT 1 FROM bot_sessions s WHERE s.id=$1"+foregroundAccountFree, j.session) {
				j.options["awaiting_claim"] = mustJSON(true)
			}
		} else if delivery == "queue" {
			queued = active || exists(ctx, t, `SELECT 1 FROM session_messages m WHERE m.session_id=$1 AND `+foregroundRunnable+` UNION ALL SELECT 1`+runnableCollaborationTurns+a.scheduleSlots()+` AND q.target_session_id=$1`, j.session)
		}
		// Check quota while the account is serialized. Attachments
		// were charged on upload and are merely bound here.
		a.checkQuota(ctx, t, p.UserID, int64(len(message)))
		selected := a.bindChatAttachments(ctx, t, p, bot, j.session, j.messageID, attachmentIDs)
		if hosted || queued || delivery == "interrupt" {
			for _, meta := range selected {
				j.attachments = append(j.attachments, meta.attachmentMetadata)
			}
			j.readBound = true
			j.expectedAttachments = len(selected)
		} else {
			j.prompt, j.images, j.attachments = a.materializeChatAttachments(ctx, message, selected)
		}
		preview := message
		if strings.TrimSpace(preview) == "" {
			if len(j.attachments) > 0 {
				preview = j.attachments[0].Filename
			} else if len(localFiles) > 0 {
				preview = localFiles[0].Name
			}
		}
		if !queued {
			if active {
				stopped = a.stopChatTurnTx(ctx, t, p, j.session)
			}
			if hosted {
				a.activateHost(ctx, t, j)
				launch = true
			} else {
				j.loadTarget(ctx, t, a)
				must(j.engineErr)
				changed(ctx, t, `UPDATE bot_sessions SET status='running',chat_engine=COALESCE(chat_engine,$3),active_turn_id=$4,active_turn_expires_at=clock_timestamp()+interval '90 seconds',
				needs_you=skiff_session_pending(id),updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id IS NULL`, p.UserID, j.session, j.target.Engine, j.turn)
			}
		}
		exec(ctx, t, `UPDATE bot_sessions SET title=CASE WHEN NOT title_customized AND title IN ('新会话','New chat') AND NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=$2 AND role IN ('user','assistant')) THEN $3 ELSE title END,
			last_message_at=now(),last_message_preview=$4,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, j.session, textPreview(preview, 24), textPreview(preview, 160))
		status, turn := "sent", any(j.turn)
		if queued {
			status, turn = "queued", nil
		}
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,attachment_count,queue_input,created_at)
			VALUES($1,$2,'user',$3,$4,$5,$6,$7,clock_timestamp())`, j.messageID, j.session, message, status, turn, len(j.attachments), string(mustJSON(j.options)))
		receipt.save(ctx, t, j.messageID)
		if hosted || queued || delivery == "interrupt" {
			accepted = a.chatAccepted(ctx, t, j)
		}
	}
	if hosted {
		tx(ctx, a.db, admit)
		if launch {
			a.finishStoppedChat(p, j.session, stopped)
			if stopped.turn != "" {
				a.cancelHost(p, stopped.turn)
			}
			go a.startHost(j)
		}
	} else if delivery == "interrupt" && newSessionID == "" {
		// Keep the per-account admission gate through runtime abort. The
		// replacement already owns its new turn before this gate opens.
		a.admitInterrupt(ctx, j, &stopped, admit)
	} else {
		a.cloudAgentTx(ctx, admit)
	}
	if accepted != nil {
		a.foregroundDispatcher().signal()
		jsonOut(w, http.StatusAccepted, accepted)
		return
	}
	a.runForegroundJob(ctx, w, j)
}

func (j *foregroundJob) loadTarget(ctx context.Context, t *sql.Tx, a *app) {
	j.target, j.engineErr = a.resolveCloudChatTarget(ctx, t, j.p.UserID, j.session)
	j.externalID = j.target.ExternalSessionID
	must(t.QueryRowContext(ctx, `SELECT name,persona,EXISTS(SELECT FROM decisions WHERE user_id=$1 AND session_id=$3 AND status='pending' AND payload_json->'proposal'<>'null'::jsonb) FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, j.p.UserID, j.bot, j.session).Scan(&j.name, &j.persona, &j.pendingProposal))
}

func (a *app) runForegroundJob(ctx context.Context, w http.ResponseWriter, j *foregroundJob) {
	defer a.renewForegroundTurn(j.p.UserID, j.session, j.turn)()
	defer a.foregroundDispatcher().signal()
	defer a.collaborationDispatcher().signal()
	defer a.imDispatcher().signal()
	completed := false
	defer func() {
		if !completed {
			a.finishPlainChat(j.p, j.session, j.turn, "", "", false, chatFailureReason(j.engineErr, ""))
		}
	}()
	if j.readBound && a.runLegacyDeviceAdmission(ctx, j) {
		completed = true
		return
	}
	must(j.engineErr)
	if j.readBound {
		selected := a.boundChatAttachments(ctx, a.db, j.p.UserID, j.session, j.messageID)
		require(len(selected) == j.expectedAttachments, 409, "原附件正在删除，请完成排队消息删除")
		j.prompt, j.images, j.attachments = a.materializeChatAttachments(ctx, j.message, selected)
	}
	localFiles := parseLocalFiles(j.options)
	j.prompt = appendLocalFilesPrompt(j.prompt, localFiles)
	if source := j.options["source"]; source != nil {
		j.prompt = a.forwardedTaskPrompt(ctx, j.p.UserID, j.bot, j.session, j.prompt, source)
	} else if len(j.attachments)+len(localFiles) == 0 && !j.pendingProposal {
		if handled, result := a.executionTurn(ctx, j.p, j.bot, j.session, j.turn, j.message, j.options); handled {
			completed = true
			if w != nil {
				jsonOut(w, 200, result)
			}
			return
		}
	}
	completed = true
	a.runPlainChatModel(w, ctx, j.p, j.bot, j.session, j.turn, j.messageID, j.name, j.persona, j.prompt, j.target, j.externalID, j.images, j.attachments)
}

func (a *app) runBackgroundForeground(parent context.Context, j *foregroundJob) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("foreground turn: %T", v)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	// Admission was authenticated when it was persisted. This is now a
	// service-owned job scoped to that account, like IM/collaboration jobs.
	j.p.Expires = time.Now().Add(11 * time.Minute)
	if j.host != nil {
		a.startHost(j)
		return
	}
	a.runForegroundJob(ctx, nil, j)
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
	WHERE ` + foregroundRunnable + ` AND s.active_turn_id IS NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL AND NOT EXISTS(SELECT 1` + runnableCollaborationTurns + a.scheduleSlots() + ` AND q.target_session_id=m.session_id AND (q.created_at,q.id)<(m.created_at,m.id))`
}

// Runtime serves ordinary foreground turns serially per account. Only one
// such turn should take a dispatcher slot. Background dispatchers have their
// own pools and do not set a foreground expiry.
const foregroundAccountFree = ` AND NOT EXISTS (SELECT 1 FROM bot_sessions busy
	WHERE busy.user_id=s.user_id AND busy.active_turn_id IS NOT NULL AND busy.active_turn_expires_at IS NOT NULL)`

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
	d.app.cloudAgentTx(ctx, func(t *sql.Tx) {
		var locked bool
		must(t.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", user).Scan(&locked))
		if !locked {
			return
		}
		j := &foregroundJob{p: actor{UserID: user}, turn: id(), readBound: true}
		var options []byte
		err := t.QueryRowContext(ctx, `SELECT s.id,s.bot_id,u.subject,m.id,m.content,m.attachment_count,m.queue_input`+d.app.foregroundReady()+foregroundAccountFree+
			` AND s.user_id=$1 ORDER BY m.created_at,m.id LIMIT 1 FOR UPDATE OF s,m`, user).
			Scan(&j.session, &j.bot, &j.p.Subject, &j.messageID, &j.message, &j.expectedAttachments, &options)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		must(json.Unmarshal(options, &j.options))
		if j.options["host_connection_id"] != nil {
			job = j
			return
		}
		j.loadTarget(ctx, t, d.app)
		j.claim(ctx, t)
		job = j
	})
	if job != nil && job.options["host_connection_id"] != nil && !d.app.claimHost(ctx, job, false) {
		return nil
	}
	return
}

func (j *foregroundJob) claim(ctx context.Context, t *sql.Tx) {
	changed(ctx, t, `UPDATE bot_sessions SET status='running',active_turn_id=$3,active_turn_expires_at=clock_timestamp()+interval '90 seconds',chat_engine=COALESCE(chat_engine,$4),updated_at=now()
		WHERE user_id=$1 AND id=$2 AND active_turn_id IS NULL`, j.p.UserID, j.session, j.turn, j.target.Engine)
	changed(ctx, t, `UPDATE session_messages SET status='sent',turn_id=$3,error='' WHERE session_id=$1 AND id=$2 AND status='queued'`, j.session, j.messageID, j.turn)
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

func (a *app) boundChatAttachments(ctx context.Context, q *sql.DB, user, session, messageID string) []chatAttachment {
	rows, err := q.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM session_attachments WHERE user_id=$1 AND session_id=$2 AND message_id=$3 ORDER BY created_at,id`, user, session, messageID)
	must(err)
	defer rows.Close()
	var selected []chatAttachment
	for rows.Next() {
		meta, err := scanAttachment(rows)
		must(err)
		require(!meta.Deleting, 409, "附件正在删除")
		selected = append(selected, meta)
	}
	must(rows.Err())
	return selected
}
