package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

// Only the node currently assigned to a running worker can suspend it. The
// question, card and worker transition share one transaction and one ID.
func (a *app) workerQuestion(ctx context.Context, user, node, generation, worker, attempt string, legacy bool, question *protocol.WorkerQuestionPayload, refs ...string) bool {
	if question == nil || !validID.MatchString(worker) {
		return false
	}
	q, ok := protocol.CleanWorkerQuestion(*question)
	if !ok {
		return false
	}
	q.Title = a.collaborationSummary(q.Title, 120)
	live := q.LiveRequest != ""
	if live {
		now := time.Now()
		if !validID.MatchString(q.LiveRequest) || q.Kind != "permission" || q.AllowCustomInput ||
			!q.ExpiresAt.After(now) || q.ExpiresAt.After(now.Add(protocol.LivePermissionTimeout)) ||
			len(q.Options) != 2 || q.Options[0].ID != "allow" || q.Options[1].ID != "deny" ||
			len(q.Summary) > 1200 || q.Summary != a.receiptSafeText(q.Summary) {
			return false
		}
	} else {
		q.ExpiresAt = time.Time{}
		q.Summary = a.collaborationSummary(q.Summary, 1200)
	}
	q.QuestionID = id()
	q.NodeID = node
	sessionRef := ""
	if len(refs) > 0 && len(refs[0]) <= 4096 && !strings.ContainsRune(refs[0], 0) {
		sessionRef = refs[0]
	}
	stored := false
	terminal := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		if !currentWorkerAttempt(ctx, t, user, node, generation, worker, attempt, legacy) {
			return
		}
		var session, turn sql.NullString
		var connectionExpiry sql.NullTime
		var rounds int
		var path, task, bot string
		err := t.QueryRowContext(ctx, `SELECT w.session_id,COALESCE(NULLIF(n.alias, ''), n.name),jsonb_array_length(w.resume_history),w.local_path,coalesce(w.task_id,''),w.bot_id,n.connection_expires_at,
			(SELECT queue_input->>'activity_turn_id' FROM session_messages WHERE session_id=w.session_id AND id=w.message_id)
			FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			WHERE w.user_id=$1 AND w.id=$2 AND w.node_id=$3 AND w.status IN ('queued','running')
			AND n.online AND n.connection_id=$4 AND $4<>'' AND (NOT $5 OR w.permission<>'' AND n.connection_expires_at>clock_timestamp()) FOR UPDATE OF w`, user, worker, node, generation, live).Scan(&session, &q.NodeName, &rounds, &path, &task, &bot, &connectionExpiry, &turn)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		if live && (!q.ExpiresAt.After(time.Now()) || !connectionExpiry.Valid) {
			return
		}
		markWorkerResumeStarted(ctx, t, user, node, worker, "", attempt)
		lang := userLanguage(ctx, t, user)
		if !session.Valid || rounds >= 32 || q.Kind == "permission" && !live {
			code := "confirmation_unavailable"
			summary := localized(lang, "任务需要用户确认，请从对话中重新提交。", "This task needs confirmation. Resubmit it in chat.")
			if rounds >= 32 {
				summary = localized(lang, "交互确认次数已达上限，任务已自动结束", "The confirmation limit was reached. The task has ended.")
			}
			if q.Kind == "permission" && !live {
				code = "approval_unavailable"
				summary = protocol.ExecutionFailure(code, 0, lang == region.English).Reason
			}
			changed(ctx, t, `UPDATE workers SET status='failed',log_summary=$3,failure=$5,pending_question_id=NULL,session_ref=COALESCE(NULLIF($4,''),session_ref),updated_at=now() WHERE user_id=$1 AND id=$2`, user, worker, summary, sessionRef, workerFailureJSON(code, summary, lang))
			syncWorker(ctx, t, user, worker)
			job := workerJob{Job: protocol.Job{ID: worker, UserID: user, NodeID: node, Path: path}}
			storeWorkerCommand(ctx, t, job, protocol.WorkerCancel, q.QuestionID, nil)
			stored = true
			terminal = true
			return
		}
		var receiver any
		var deadline time.Time
		if live {
			// The original connection and nonce are private. Older clients
			// need only a nonempty live_request to render a permission.
			receiver = map[string]string{"connection_id": generation, "request_id": q.LiveRequest}
			deadline = q.ExpiresAt
			if connectionExpiry.Time.Before(deadline) {
				deadline = connectionExpiry.Time
			}
			q.ExpiresAt = time.Time{}
			q.LiveRequest = "active"
			must(t.QueryRowContext(ctx, "SELECT name FROM bots WHERE user_id=$1 AND id=$2", user, bot).Scan(&q.Title))
			for i, o := range q.Options {
				if region.Language(lang) == region.English && protocol.PublicLabel(o.LabelEN) {
					q.Options[i].Label = o.LabelEN
				}
				q.Options[i].LabelEN = ""
			}
		} else {
			localizeDeviceQuestion(lang, &q)
		}
		if task == "" {
			task = a.insertTask(ctx, t, user, bot, session.String, "doing", input{"title": mustJSON(textPreview(q.Title, 120))})
			changed(ctx, t, "UPDATE workers SET task_id=$3 WHERE user_id=$1 AND id=$2 AND task_id IS NULL", user, worker, task)
		}
		card := map[string]any{
			"kind": "worker-decision", "title": q.Title, "description": q.Summary,
			"worker_decision": struct {
				WorkerID string `json:"worker_id"`
				protocol.WorkerQuestionPayload
			}{worker, q},
		}
		changed(ctx, t, `UPDATE workers SET status='waiting_user',pending_question_id=$3,session_ref=COALESCE(NULLIF($4,''),session_ref),updated_at=now() WHERE user_id=$1 AND id=$2`, user, worker, q.QuestionID, sessionRef)
		if live {
			card["expires_at"] = deadline.UTC()
		}
		insertDecision(ctx, t, user, session.String, "", task, id(), q.Summary, card, receiver, nil)
		syncWorker(ctx, t, user, worker)
		if turn.Valid {
			onTransactionCommit(t, func() { a.chatStreams.finish(user, session.String, turn.String, "completed", "") })
		}
		stored = true
	})
	if terminal {
		a.pushWorkerCommands(context.WithoutCancel(ctx), user, node)
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), user)
	}
	return stored
}

// A live permission RPC cannot be resumed or replayed on another connection.
func cancelLivePermissions(ctx context.Context, t *sql.Tx, user, node string) {
	var live []struct{ User, Session, Activity, Worker, Node string }
	must(json.Unmarshal(many(ctx, t, `SELECT w.user_id AS "User",w.session_id AS "Session",d.id AS "Activity",w.id AS "Worker",w.node_id AS "Node"
	FROM workers w JOIN decisions d ON `+pendingWorkerDecision+`
	WHERE w.status='waiting_user' AND d.payload_json#>>'{card,worker_decision,live_request}' IS NOT NULL AND ($1='' OR (w.user_id=$1 AND w.node_id=$2)) FOR UPDATE OF w,d`, user, node), &live))
	for _, v := range live {
		settleDecision(ctx, t, v.User, v.Session, v.Activity, "canceled", nil)
		f := protocol.ExecutionFailure("approval_unavailable", 0, userLanguage(ctx, t, v.User) == region.English).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "cancel"})
		changed(ctx, t, "UPDATE workers SET status='failed',pending_question_id=NULL,log_summary=$3,failure=$4,updated_at=now() WHERE user_id=$1 AND id=$2", v.User, v.Worker, f.Reason, storedFailure(f, "dispatch"))
		syncWorker(ctx, t, v.User, v.Worker)
		storeWorkerCommand(ctx, t, workerJob{Job: protocol.Job{ID: v.Worker, NodeID: v.Node, UserID: v.User}}, protocol.WorkerCancel, id(), nil)
	}
}

// Normally the adapter reports timeout itself. If that frame is lost but
// heartbeats continue, retire the exact request and stop its task generation.
func (a *app) expireWorkerPermissions(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("worker permission expiry deferred: %T", v)
		}
	}()
	var due []struct{ User, Activity string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS "User",id AS "Activity" FROM decisions
        WHERE kind='worker-decision' AND status='pending' AND expires_at<=now()
        ORDER BY expires_at LIMIT 32`), &due))
	for _, d := range due {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.User)
			a.expireWorkerPermission(ctx, t, d.User, d.Activity)
		})
	}
}

// Both the sweeper and task closure hold the account lock. Expire the
// exact live question and stop its generation once, in the same transaction.
func (a *app) expireWorkerPermission(ctx context.Context, t *sql.Tx, user, activity string) {
	var session, question string
	var j workerJob
	j.UserID = user
	err := t.QueryRowContext(ctx, `SELECT w.id,w.node_id,w.local_path,w.session_id,w.pending_question_id
                FROM workers w JOIN decisions d ON `+pendingWorkerDecision+`
                WHERE w.user_id=$1 AND d.id=$2 AND w.status='waiting_user' AND d.expires_at<=clock_timestamp()
                FOR UPDATE OF w,d`, user, activity).Scan(&j.ID, &j.NodeID, &j.Path, &session, &question)
	if err == sql.ErrNoRows {
		return
	}
	must(err)
	settleDecision(ctx, t, user, session, activity, "expired", nil)
	failure := protocol.ExecutionFailure("approval_expired", 0, userLanguage(ctx, t, user) == region.English).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "cancel"})
	changed(ctx, t, `UPDATE workers SET status='failed',pending_question_id=NULL,failure=$3,log_summary=$4,
                updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, j.ID, storedFailure(failure, "dispatch"), failure.Reason)
	syncWorker(ctx, t, user, j.ID)
	a.stopWorkers(ctx, t, user, "upstream_timeout", sameWorkerTask, j.ID)
	storeWorkerCommand(ctx, t, j, protocol.WorkerCancel, question, nil)
	onTransactionCommit(t, func() { a.workerCanceled(ctx, j.UserID, j.NodeID) })
}

// Only translate built-in device prompts. Model and owner text stays verbatim.
func localizeDeviceQuestion(lang string, q *protocol.WorkerQuestionPayload) {
	if region.Language(lang) != region.English {
		return
	}
	switch q.Title {
	case "确认本次工作目录":
		q.Title = "Confirm working directory"
		_, hint, _ := strings.Cut(q.Summary, " 建议目录：")
		q.Summary = "Choose a working directory for this task."
		if hint != "" {
			q.Summary += " Suggested: " + hint
		}
		q.Guide = "Enter an existing directory’s absolute path."
	case "需要本机目录访问权限":
		q.Title = "Folder access required"
		q.Summary = "The operating system blocked access to the selected folder."
		q.Guide = "Allow PaiCo to access the folder in system settings, then retry."
	case "云电脑访问受限":
		q.Title = cloudNameEN + " access restricted"
		q.Summary = "The destination is restricted or requires additional permission."
		q.Guide = "Check the destination in the working directory and retry."
	case "待执行任务过多":
		q.Title = "Task queue full"
		q.Summary = "This device has too many pending tasks. Try again later."
	default:
		return
	}
	for i, o := range q.Options {
		switch o.ID {
		case "cancel":
			q.Options[i].Label = "Cancel task"
		case "retry":
			q.Options[i].Label = "Retry"
		case "choose_task_directory":
			q.Options[i].Label = "Use this directory"
		}
	}
}
func isWorkerCancellation(o protocol.WorkerOption) bool {
	k := strings.ToLower(o.ID)
	return k == "cancel" || k == "reject" || (o.Style == "danger" && (strings.Contains(k, "cancel") || strings.Contains(k, "reject") || strings.Contains(k, "deny")))
}

func (a *app) answerWorkerDecision(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	a.requireOwner(r)
	session := safeID(r.PathValue("id"))
	i := readInput(w, r)
	worker := safeID(i.str("worker_id"))
	qid := safeID(i.str("question_id"))
	option := firstConfigured(i.str("option_id"), i.str("action"))
	note := firstConfigured(i.raw("custom_input"), i.raw("note"))
	require(len(note) <= 4096 && !strings.ContainsRune(note, 0), 400, "invalid custom input")
	activity := safeID(i.str("activity_id"))
	task := safeID(i.str("task_id"))
	status, summary := "running", ""
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		if worker == activity {
			require(qid == activity, 409, "question changed")
			a.answerTaskQuestion(ctx, t, p, session, activity, task, option, note)
		} else {
			status, summary = a.applyWorkerDecision(ctx, t, p, session, activity, task, worker, qid, option, note, "")
		}
	})
	jsonOut(w, 200, map[string]string{"worker_id": worker, "status": status, "session_id": session, "log_summary": summary})
}

func (a *app) applyWorkerDecision(ctx context.Context, t *sql.Tx, p actor, session, activity, task, worker, qid, option, note, answerMessage string) (string, string) {
	var job workerJob
	var status, questionID, generation, request string
	var question, history []byte
	job.ID, job.UserID, job.TaskID = worker, p.UserID, task
	err := t.QueryRowContext(ctx, `SELECT w.bot_id,node_id,engine,local_path,task,model,thinking,provider,speed,permission,w.status,COALESCE(pending_question_id,''),(d.payload_json#>'{card,worker_decision}')-'worker_id',resume_history,session_ref,
            coalesce(d.payload_json#>>'{proposal,connection_id}',''),coalesce(d.payload_json#>>'{proposal,request_id}','')
			FROM workers w JOIN decisions d ON `+pendingWorkerDecision+` WHERE w.user_id=$1 AND w.id=$2 AND w.session_id=$3 AND w.task_id=$4 AND d.id=$5 FOR UPDATE OF w,d`, p.UserID, worker, session, job.TaskID, activity).Scan(&job.BotID, &job.NodeID, &job.Engine, &job.Path, &job.Task, &job.Model, &job.Thinking, &job.Provider, &job.Speed, &job.Permission, &status, &questionID, &question, &history, &job.SessionRef, &generation, &request)
	require(err != sql.ErrNoRows, 409, "task does not belong to this conversation")
	must(err)
	require(status == "waiting_user" && questionID == qid, 409, "question is no longer pending")
	must(json.Unmarshal(history, &job.ResumeHistory))
	var q protocol.WorkerQuestionPayload
	must(json.Unmarshal(question, &q))
	require(option == "cancel" || note == "" || q.AllowCustomInput, 400, "custom input is not allowed")
	var chosen protocol.WorkerOption
	for _, o := range q.Options {
		if o.ID == option {
			chosen = o
			break
		}
	}
	if chosen.ID == "" && option == "cancel" {
		chosen = protocol.WorkerOption{ID: "cancel", Label: localized(userLanguage(ctx, t, p.UserID), "取消", "Cancel"), Style: "danger"}
	}
	// An empty option is a free-form decision, never an implicit approval.
	if option == "" && q.Kind == "decision" && q.AllowCustomInput && strings.TrimSpace(note) != "" {
		chosen = protocol.WorkerOption{ID: "custom", Label: localized(userLanguage(ctx, t, p.UserID), "自定义决定", "Custom decision")}
	}
	require(chosen.ID != "", 400, "invalid option")
	cancel := isWorkerCancellation(chosen)
	require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, job.NodeID, p.Subject), 403, "device owner mismatch")
	if !cancel {
		requireDeviceWork(ctx, t, p.UserID, job.NodeID)
		if reason := a.blockLegacyResume(ctx, t, job, session, qid); reason != "" {
			return "canceled", reason
		}
	}
	if chosen.ID == "choose_task_directory" {
		path, ok := deviceDirectoryPath(protocol.ExpandDeviceHome(strings.TrimSpace(note), deviceHome(ctx, t, p, job.NodeID)))
		require(ok, 400, "请输入有效的绝对目录路径")
		note, job.Path = path, path
	}
	cardStatus := "confirmed"
	if cancel {
		cardStatus = "canceled"
	}
	var answer any
	if !cancel {
		label := chosen.Label
		if option == "" {
			label = ""
		}
		answer = string(mustJSON(map[string]string{"option_label": label, "custom_input": note}))
	}
	settleDecision(ctx, t, p.UserID, session, activity, cardStatus, answer)
	decision := workerDecision{WorkerDecisionPayload: protocol.WorkerDecisionPayload{QuestionID: qid, OptionID: chosen.ID, OptionLabel: chosen.Label, CustomInput: note}, QuestionTitle: q.Title, QuestionSummary: q.Summary, AnswerMessage: answerMessage}
	if cancel {
		a.stopWorkers(ctx, t, p.UserID, "execution_canceled", sameWorkerTask, worker)
		return "canceled", ""
	}
	if q.Kind == "permission" {
		require(q.LiveRequest != "" && validID.MatchString(request), 409, "permission expired")
		a.nodesMu.Lock()
		node := a.nodes[nodeKey(p.UserID, job.NodeID)]
		a.nodesMu.Unlock()
		require(node != nil && node.workerPermissions && node.generation == generation && exists(ctx, t, `SELECT FROM agent_nodes
            WHERE user_id=$1 AND id=$2 AND online AND connection_id=$3 AND connection_expires_at>clock_timestamp()`, p.UserID, job.NodeID, generation), 409, "device disconnected")
		changed(ctx, t, "UPDATE workers SET status='running',pending_question_id=NULL,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, worker)
		syncWorker(ctx, t, p.UserID, worker)
		onTransactionCommit(t, func() {
			if err := node.send(protocol.Message{Type: protocol.WorkerPermissionResult, WorkerID: worker, RequestID: request, Status: chosen.ID}); err != nil && err != errDevicePaused {
				node.ws.Close()
			}
		})
		return "running", ""
	}
	require(len(job.ResumeHistory) < 32, 409, "too many task decisions")
	job.ResumeHistory = append(job.ResumeHistory, decision)
	changed(ctx, t, `UPDATE workers SET status='queued',pending_question_id=NULL,resume_history=$3,local_path=$4,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, worker, string(mustJSON(job.ResumeHistory)), job.Path)
	syncWorker(ctx, t, p.UserID, worker)
	a.resumeWorker(ctx, t, job, decision)
	return "queued", ""
}

func (a *app) blockLegacyResume(ctx context.Context, t *sql.Tx, job workerJob, session, qid string) string {
	if !exists(ctx, t, `SELECT FROM task_events WHERE user_id=$1 AND activity_id=$2 AND event_type='review.requested'`, job.UserID, job.ID) {
		return ""
	}
	reason := stopWorkerTx(ctx, t, job, session, qid, "execution_canceled", "旧版只审工作已停止，请重新发起。", "This legacy review-only job was stopped. Start a new request.")
	onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), job.UserID, job.NodeID) })
	return reason
}

func (a *app) resumeWorker(ctx context.Context, t *sql.Tx, job workerJob, decision workerDecision) {
	if job.Provider != "" {
		job.Speed = protocol.ModelSpeed(job.Speed)
	}
	job.Skills = []protocol.Skill{}
	rows, err := t.QueryContext(ctx, `SELECT ws.skill_id,ws.version,sv.content_hash,s.name,s.description,sv.references_manifest FROM worker_skills ws
			JOIN skill_versions sv ON (sv.user_id,sv.skill_id,sv.version)=(ws.user_id,ws.skill_id,ws.version)
			JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id)
			WHERE ws.user_id=$1 AND ws.worker_id=$2 AND NOT s.builtin ORDER BY ws.skill_id,ws.version`, job.UserID, job.ID)
	must(err)
	for rows.Next() {
		var skill protocol.Skill
		var refs []byte
		must(rows.Scan(&skill.ID, &skill.Version, &skill.Hash, &skill.Name, &skill.Description, &refs))
		must(json.Unmarshal(refs, &skill.References))
		job.Skills = append(job.Skills, skill)
	}
	err = rows.Err()
	rows.Close()
	must(err)
	var refs, inputs, documents []byte
	var session string
	must(t.QueryRowContext(ctx, `SELECT n.device_type IN ('desktop','server'),CASE WHEN c.grant_ref IS NULL THEN coalesce(c.origin_session_id,'') ELSE '' END,jsonb_path_query_array(c.attachments,'$[*] ? (@.kind == "file" && !exists(@.document)).ref'),(SELECT queue_input->'image_inputs' FROM session_messages WHERE id=w.message_id),(SELECT queue_input->'document_inputs' FROM session_messages WHERE id=w.message_id)
 FROM workers w JOIN task_cards c USING(user_id,id) JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
 WHERE w.user_id=$1 AND w.id=$2`, job.UserID, job.ID).Scan(&job.NativeExecution, &session, &refs, &inputs, &documents))
	if documents != nil {
		must(json.Unmarshal(documents, &job.Documents))
	}
	var images []string
	must(json.Unmarshal(refs, &images))
	if job.NativeExecution || len(images) > 0 {
		a.nodesMu.Lock()
		node := a.nodes[nodeKey(job.UserID, job.NodeID)]
		a.nodesMu.Unlock()
		require(!job.NativeExecution || node == nil || node.nativeExecution && (job.Permission == "" || node.workerPermissions), 409, "请更新设备后再恢复。 Update the device before resuming.")
		if session != "" && (node == nil || node.chatUploads) {
			job.SessionID = session
			job.CacheID = sessionDirectory(ctx, t, job.UserID, job.BotID, session, job.NodeID)
		}
		if len(images) > 0 {
			require(node != nil && node.workerImages, 409, "image_unavailable")
			if inputs == nil {
				bindWorkerImages(ctx, t, &job.Job, images)
			} else {
				var selected []turnImage
				must(json.Unmarshal(inputs, &selected))
				require(len(selected) == len(images), 409, "image_unavailable")
				for k, im := range selected {
					require(im.ID == images[k], 409, "image_unavailable")
				}
				job.Images = imageResources(ctx, t, job.UserID, job.BotID, job.SessionID, job.NodeID, job.CacheID, selected)
			}
		}
	}
	storeWorkerCommand(ctx, t, job, protocol.WorkerResume, decision.QuestionID, &decision)
	onTransactionCommit(t, func() { a.pushWorkerCommands(context.WithoutCancel(ctx), job.UserID, job.NodeID) })
}

// Cancel using the worker's own ID, not a possibly already confirmed card.
// Both entry points commit terminal state, card updates and the outbox command
// before sending anything to the node.
func cancelWorkerTx(ctx context.Context, t *sql.Tx, job workerJob, session, decisionID string) {
	stopWorkerTx(ctx, t, job, session, decisionID, "execution_canceled", "用户取消任务", "Task canceled by user")
}
func stopWorkerTx(ctx context.Context, t *sql.Tx, job workerJob, session, decisionID, code, zh, en string) string {
	lang := userLanguage(ctx, t, job.UserID)
	f := protocol.ExecutionFailure(code, 0, lang == region.English).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "cancel"})
	if zh != "" {
		f.Reason = localized(lang, zh, en)
	}
	if session != "" {
		var activity string
		err := t.QueryRowContext(ctx, `SELECT d.id FROM workers w JOIN decisions d ON `+pendingWorkerDecision+`
          WHERE w.user_id=$1 AND w.session_id=$2 AND w.id=$3 AND w.pending_question_id=$4 FOR UPDATE OF d`, job.UserID, session, job.ID, decisionID).Scan(&activity)
		if err != sql.ErrNoRows {
			must(err)
			settleDecision(ctx, t, job.UserID, session, activity, "canceled", nil)
		}
	}
	changed(ctx, t, `UPDATE workers SET status='canceled',pending_question_id=NULL,log_summary=$3,failure=$4,updated_at=now()
        WHERE user_id=$1 AND id=$2 AND status IN ('queued','running','waiting_user')`, job.UserID, job.ID, f.Reason, storedFailure(f, "dispatch"))
	syncWorker(ctx, t, job.UserID, job.ID)
	storeWorkerCommand(ctx, t, job, protocol.WorkerCancel, decisionID, nil)
	return f.Reason
}

func (a *app) cancelSessionWorkers(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	i := readInput(w, r)
	scheduleFields(i, "activities")
	jsonOut(w, 200, a.stopSelectedWorkers(r.Context(), who(r), safeID(r.PathValue("id")), i["activities"], nil))
}

func (a *app) cancelWorker(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	worker := safeID(r.PathValue("id"))
	jsonOut(w, 200, a.controlMemberWorker(ctx, p, worker, nil, ""))
}

// Capture exact activity IDs and attempts. A later turn may only lose entries.
// The receiving Pai never acquires general worker control.
const branchWork = ` FROM workers w JOIN items i
 ON (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(w.user_id,w.task_id,w.task_epoch,w.bot_id,w.session_id)
 JOIN task_cards d ON (d.user_id,d.id)=(w.user_id,w.id)
 WHERE w.user_id=$1 AND w.bot_id=$2 AND w.session_id=$3 AND i.status IN ` + taskActive + `
 AND w.status IN ('running','queued') AND d.origin='owner_workbench' AND d.grant_ref IS NULL AND d.to_kind='device'`

const branchAttempt = `coalesce(w.resume_history->-1->>'question_id','')`

func branchActivities(ctx context.Context, t *sql.Tx, user, bot, session, condition string, args ...any) map[string]string {
	var raw []byte
	must(t.QueryRowContext(ctx, "SELECT coalesce(jsonb_object_agg(w.id,"+branchAttempt+"),'{}')"+branchWork+condition,
		append([]any{user, bot, session}, args...)...).Scan(&raw))
	var allowed map[string]string
	must(json.Unmarshal(raw, &allowed))
	return allowed
}

// Serialize control, owner decisions and device outcomes under the same user lock.
// A blank instruction is cancellation, never a free-form owner decision.
func (a *app) controlMemberWorker(ctx context.Context, p actor, worker string, call *callContext, guidance string) map[string]any {
	defer logWorkerFailure("worker_control", worker, time.Now())
	job := workerJob{Job: protocol.Job{ID: worker, UserID: p.UserID}}
	result := map[string]any{"worker_id": worker}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if call != nil {
			requireWorkspaceTurn(ctx, t, *call)
			if !call.pass().direct {
				attempt, ok := call.cancelableActivities()[worker]
				require(ok && guidance == "" && exists(ctx, t, "SELECT"+branchWork+" AND w.id=$4 AND "+branchAttempt+"=$5",
					p.UserID, call.Bot, call.Session, worker, attempt), 403, "activity outside cancellation scope")
			}
		}
		var status, session, question, summary, generation, owner string
		var history, refs []byte
		err := t.QueryRowContext(ctx, `SELECT w.bot_id,w.node_id,w.engine,w.local_path,w.task,w.model,w.thinking,w.provider,w.speed,w.permission,coalesce(w.task_id,''),w.status,coalesce(w.session_id,''),coalesce(w.pending_question_id,''),w.log_summary,w.resume_history,w.session_ref,n.owner_subject,coalesce(n.connection_id,''),c.secret_refs
 FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
 JOIN task_cards c ON (c.user_id,c.id)=(w.user_id,w.id)
 WHERE w.user_id=$1 AND w.id=$2 FOR UPDATE OF w`, p.UserID, worker).Scan(&job.BotID, &job.NodeID, &job.Engine, &job.Path, &job.Task, &job.Model, &job.Thinking, &job.Provider, &job.Speed, &job.Permission, &job.TaskID, &status, &session, &question, &summary, &history, &job.SessionRef, &owner, &generation, &refs)
		if call != nil {
			require(err != sql.ErrNoRows && call.Bot == job.BotID && call.Session == session, 403, "task access denied")
			result["accepted"] = false
		}
		require(err != sql.ErrNoRows, 404, "task not found")
		must(err)
		result["session_id"], result["status"] = session, status
		if status != "queued" && status != "running" && status != "waiting_user" {
			require(call != nil, 409, "task is no longer active")
			result["log_summary"] = a.collaborationSummary(summary, 1600)
			return
		}
		require(owner == p.Subject, 403, "device owner mismatch")
		if call != nil && status == "waiting_user" {
			result["reason"] = "owner_decision_required"
			return
		}
		if guidance == "" {
			if call == nil {
				a.stopWorkers(ctx, t, p.UserID, "execution_canceled", sameWorkerTask, worker)
			} else {
				if call.pass().direct && string(history) != "[]" {
					result["reason"] = "use_current_stop_id"
					return
				}
				cancelWorkerTx(ctx, t, job, session, firstConfigured(question, id()))
				onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), p.UserID, job.NodeID) })
				result["accepted"] = true
			}
			result["status"] = "canceled"
			return
		}
		requireDeviceWork(ctx, t, p.UserID, job.NodeID)
		if reason := a.blockLegacyResume(ctx, t, job, session, firstConfigured(question, id())); reason != "" {
			result["status"], result["reason"] = "canceled", reason
			return
		}
		receipt := toolIntent(ctx)
		if receipt.lookup(ctx, t) != "" {
			result["accepted"] = true
			return
		}
		a.nodesMu.Lock()
		node := a.nodes[nodeKey(p.UserID, job.NodeID)]
		a.nodesMu.Unlock()
		if node == nil || node.generation != generation || !node.steerSupported {
			result["reason"] = "device_unavailable_or_update_required"
			return
		}
		must(json.Unmarshal(history, &job.ResumeHistory))
		if len(job.ResumeHistory) >= 32 {
			result["reason"] = "history_limit"
			return
		}
		must(json.Unmarshal(refs, &job.SecretRefs))
		d := workerDecision{WorkerDecisionPayload: protocol.WorkerDecisionPayload{QuestionID: id(), Guidance: guidance}}
		job.ResumeHistory = append(job.ResumeHistory, d)
		note := localized(userLanguage(ctx, t, p.UserID), "已追加引导", "Guidance added")
		exec(ctx, t, "DELETE FROM task_reports WHERE user_id=$1 AND worker_id=$2 AND connection_id IS NOT NULL", p.UserID, worker)
		changed(ctx, t, `UPDATE workers SET resume_history=$3,log_summary=$4,updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, p.UserID, worker, string(mustJSON(job.ResumeHistory)), note)
		receipt.save(ctx, t, worker)
		a.resumeWorker(ctx, t, job, d)
		result["accepted"] = true
	})
	return result
}

func (a *app) workerCanceled(ctx context.Context, user, node string) {
	a.pushWorkerCommands(ctx, user, node)
	a.flushImageCleanup(ctx, user)
	a.cleanupDeletedSkills(ctx, user)
	a.collaborationDispatcher().signal()
}
