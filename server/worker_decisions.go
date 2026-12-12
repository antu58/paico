package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

// Only the node currently assigned to a running worker can suspend it. The
// question, card and worker transition share one transaction and one ID.
func (a *app) workerQuestion(ctx context.Context, user, node, generation, worker string, input *protocol.WorkerQuestionPayload, refs ...string) bool {
	if input == nil || !validID.MatchString(worker) {
		return false
	}
	q, ok := protocol.CleanWorkerQuestion(*input)
	if !ok {
		return false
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
		var session sql.NullString
		var rounds int
		var path string
		err := t.QueryRowContext(ctx, `SELECT w.session_id,COALESCE(NULLIF(n.alias, ''), n.name),jsonb_array_length(w.resume_history),w.local_path FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			WHERE w.user_id=$1 AND w.id=$2 AND w.node_id=$3 AND w.status IN ('queued','running')
			AND n.online AND n.connection_id=$4 AND $4<>'' FOR UPDATE OF w`, user, worker, node, generation).Scan(&session, &q.NodeName, &rounds, &path)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		markWorkerResumeStarted(ctx, t, user, node, worker, "", "")
		if !session.Valid || rounds >= 32 {
			summary := "任务需要用户确认，请从对话中重新提交。"
			if rounds >= 32 {
				summary = "交互确认次数已达上限，任务已自动结束"
			}
			changed(ctx, t, `UPDATE workers SET status='failed',log_summary=$3,pending_question=NULL,pending_question_id=NULL,session_ref=COALESCE(NULLIF($4,''),session_ref),updated_at=now() WHERE user_id=$1 AND id=$2`, user, worker, summary, sessionRef)
			{
				job := workerJob{Job: protocol.Job{ID: worker, UserID: user, NodeID: node, Path: path}}
				storeWorkerCommand(ctx, t, job, protocol.WorkerCancel, q.QuestionID, nil)
			}
			stored = true
			terminal = true
			return
		}
		card := map[string]any{
			"kind": "worker-decision", "title": q.Title, "description": q.Summary,
			"worker_decision": struct {
				WorkerID string `json:"worker_id"`
				protocol.WorkerQuestionPayload
			}{worker, q},
		}
		changed(ctx, t, `UPDATE workers SET status='waiting_user',pending_question=$3,pending_question_id=$4,session_ref=COALESCE(NULLIF($5,''),session_ref),updated_at=now() WHERE user_id=$1 AND id=$2`, user, worker, string(mustJSON(q)), q.QuestionID, sessionRef)
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,question_card,created_at) VALUES($1,$2,'assistant',$3,$4,clock_timestamp())`,
			id(), session.String, q.Summary, string(mustJSON(card)))
		stored = true
	})
	if terminal {
		a.pushWorkerCommands(context.WithoutCancel(ctx), user, node)
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), user)
	}
	return stored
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
	if worker == qid {
		require(note == "", 400, "custom input is not allowed")
		a.answerWorkspaceAction(w, r, p, session, qid, option)
		return
	}
	var job workerJob
	var cancel bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		var status, questionID string
		var question, history []byte
		job.ID, job.UserID = worker, p.UserID
		err := t.QueryRowContext(ctx, `SELECT bot_id,COALESCE(project_id,''),node_id,engine,local_path,task,model,thinking,status,COALESCE(pending_question_id,''),COALESCE(pending_question,'{}'),resume_history,session_ref,auth_kind
			FROM workers WHERE user_id=$1 AND id=$2 AND session_id=$3 FOR UPDATE`, p.UserID, worker, session).Scan(&job.BotID, &job.ProjectID, &job.NodeID, &job.Engine, &job.Path, &job.Task, &job.Model, &job.Thinking, &status, &questionID, &question, &history, &job.SessionRef, &job.AuthKind)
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
			chosen = protocol.WorkerOption{ID: "cancel", Label: "取消", Style: "danger"}
		}
		require(chosen.ID != "", 400, "invalid option")
		if chosen.ID == "choose_task_directory" {
			path, ok := deviceDirectoryPath(strings.TrimSpace(note))
			require(ok, 400, "请输入有效的绝对目录路径")
			note = path
		}
		cancel = isWorkerCancellation(chosen)
		require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, job.NodeID, p.Subject), 403, "device owner mismatch")
		cardStatus := "confirmed"
		if cancel {
			cardStatus = "canceled"
		}
		res, err := t.ExecContext(ctx, `UPDATE session_messages SET card_status=$3 WHERE session_id=$1 AND question_card->>'kind'='worker-decision'
			AND question_card->'worker_decision'->>'question_id'=$2 AND card_status IS NULL`, session, qid, cardStatus)
		must(err)
		count, err := res.RowsAffected()
		must(err)
		require(count == 1, 409, "question card is no longer pending")
		exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
			SELECT 'message.created',$1,'message',id,jsonb_build_object('operation','update','role','assistant','session_id',$2::text) FROM session_messages
			WHERE session_id=$2 AND question_card->'worker_decision'->>'question_id'=$3`, p.UserID, session, qid)
		decision := workerDecision{WorkerDecisionPayload: protocol.WorkerDecisionPayload{QuestionID: qid, OptionID: chosen.ID, OptionLabel: chosen.Label, CustomInput: note}, QuestionTitle: q.Title, QuestionSummary: q.Summary}
		if cancel {
			cancelWorkerTx(ctx, t, job, session, qid)
			return
		}
		if job.NodeID == "cloud" && a.cloudPolicy.Load() != nil {
			require((job.AuthKind == "cli_login") == a.userManaged(), 409, "cloud account changed")
			a.checkCLI(ctx, t, p.UserID)
		}
		require(len(job.ResumeHistory) < 32, 409, "too many task decisions")
		if job.Engine == "pi" {
			// Resolve against one immutable catalogue snapshot. The selected
			// model and thinking level must still be usable after suspension.
			proxy := a.llmSnapshot()
			require(proxy != nil && proxy.list.DefaultModel != "", 503, "托管模型暂不可用")
			model, ok := proxy.models[job.Model]
			if !ok {
				job.Model = proxy.list.DefaultModel
				model, ok = proxy.models[job.Model]
				require(ok, 503, "托管模型暂不可用")
			}
			if !slices.Contains(model.SupportedThinkingLevels, job.Thinking) {
				job.Thinking = model.DefaultThinking
			}
		}

		job.ResumeHistory = append(job.ResumeHistory, decision)
		job.Skills = []protocol.Skill{}
		rows, err := t.QueryContext(ctx, `SELECT ws.skill_id,ws.version,sv.content_hash,s.name,s.description,sv.references_manifest FROM worker_skills ws
			JOIN skill_versions sv ON (sv.user_id,sv.skill_id,sv.version)=(ws.user_id,ws.skill_id,ws.version)
			JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id)
			WHERE ws.user_id=$1 AND ws.worker_id=$2 AND NOT s.builtin ORDER BY ws.skill_id,ws.version`, p.UserID, worker)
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
		changed(ctx, t, `UPDATE workers SET status='running',pending_question=NULL,pending_question_id=NULL,resume_history=$3,model=$4,thinking=$5,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, worker, string(mustJSON(job.ResumeHistory)), job.Model, job.Thinking)
		storeWorkerCommand(ctx, t, job, protocol.WorkerResume, qid, &decision)
	})
	// No socket side effects may escape a transaction that has rolled back.
	a.pushWorkerCommands(context.WithoutCancel(ctx), p.UserID, job.NodeID)
	if cancel {
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
		a.collaborationDispatcher().signal()
	}
	status := "running"
	if cancel {
		status = "canceled"
	}
	jsonOut(w, 200, map[string]string{"worker_id": worker, "status": status, "session_id": session})
}

// Cancel using the worker's own ID, not a possibly already confirmed card.
// Both entry points commit terminal state, card updates and the outbox command
// before sending anything to the node.
func cancelWorkerTx(ctx context.Context, t *sql.Tx, job workerJob, session, decisionID string) {
	if session != "" {
		exec(ctx, t, `WITH canceled AS (
            UPDATE session_messages SET card_status='canceled'
            WHERE session_id=$2 AND question_card->>'kind'='worker-decision'
              AND question_card->'worker_decision'->>'worker_id'=$3 AND card_status IS NULL
            RETURNING id
        ) INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT 'message.created',$1,'message',id,jsonb_build_object('operation','update','role','assistant','session_id',$2::text) FROM canceled`, job.UserID, session, job.ID)
	}
	changed(ctx, t, `UPDATE workers SET status='canceled',pending_question=NULL,pending_question_id=NULL,log_summary='用户取消任务',updated_at=now()
        WHERE user_id=$1 AND id=$2 AND status IN ('queued','running','waiting_user')`, job.UserID, job.ID)
	// The terminal trigger enqueues cloud cleanup and drops stale resumes.
	// The session trigger recomputes status and needs_you after the cards.
	storeWorkerCommand(ctx, t, job, protocol.WorkerCancel, decisionID, nil)
}

func (a *app) cancelWorker(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	worker := safeID(r.PathValue("id"))
	jsonOut(w, 200, a.cancelMemberWorker(ctx, p, worker, nil))
}

func (a *app) cancelMemberWorker(ctx context.Context, p actor, worker string, call *callContext) map[string]string {
	defer logWorkerFailure("worker_cancel", worker, time.Now())
	job := workerJob{Job: protocol.Job{ID: worker, UserID: p.UserID}}
	var session, status, questionID string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if call != nil {
			collaborationCapability(ctx, t, *call)
			require(exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND bot_id=$2 AND id=$3", p.UserID, call.Bot, worker), 403, "task access denied")
		}
		err := t.QueryRowContext(ctx, `SELECT node_id,local_path,status,COALESCE(session_id,''),COALESCE(pending_question_id,'')
            FROM workers WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, worker).Scan(&job.NodeID, &job.Path, &status, &session, &questionID)
		require(err != sql.ErrNoRows, 404, "task not found")
		must(err)
		require(status == "queued" || status == "running" || status == "waiting_user", 409, "task is no longer active")
		require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, job.NodeID, p.Subject), 403, "device owner mismatch")
		cancelWorkerTx(ctx, t, job, session, firstConfigured(questionID, id()))
	})
	a.pushWorkerCommands(context.WithoutCancel(ctx), p.UserID, job.NodeID)
	a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
	a.collaborationDispatcher().signal()
	return map[string]string{"worker_id": worker, "status": "canceled", "session_id": session}
}
