package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// TestScenarioManagedRelayBoundary preserves the unique #1024 / S16 multi-hop
// collaboration isolation, owner-mention provenance, masked untrusted parent
// request, choice-card idempotency, and unique pending/completion notice
// guarantees (both multi-hop relay and direct owner choice) migrated from
// legacy tests/scenarios/.
func TestScenarioManagedRelayBoundary(t *testing.T) {
	commit := func(frame hostPacket, next func(string) hostPacket, text string) {
		must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{
			Seq:    1,
			Status: "succeeded",
			Text:   &text,
		})))
		next(protocol.TurnCommitted)
	}

	assertChoiceAndCompletion := func(t *testing.T, f *collaborationFixture, visual, root, code string, ask func(string)) {
		t.Helper()
		api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
		f.action(visual, "cards.send", map[string]any{
			"to":          "owner",
			"task_id":     root,
			"description": code + " 选哪个封签？",
			"options":     []string{"月白封签", "浅青封签"},
		}, 200)
		ask("请选封签")

		var question string
		must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND status='pending'", root).Scan(&question))
		if !strings.Contains(string(mustJSON(api.history()[question]["question_card"])), code) {
			t.Fatal("missing review code on choice card")
		}
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
		f.fact("SELECT FROM items WHERE id=$1 AND status='needs-you'", root)
		f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
		for _, row := range api.history() {
			body, _ := row["content"].(string)
			if row["role"] == "assistant" && row["question_card"] == nil && strings.Contains(body, code) {
				t.Fatal("intermediate review escaped its question card")
			}
		}
		// Decision notice must be unique and no stray non-decision notices exist before answer.
		f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 AND decisions ? $2 HAVING count(*)=1", f.origin, question)
		f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1", f.origin)

		answer := map[string]any{
			"task_id":     root,
			"activity_id": question,
			"question_id": question,
			"worker_id":   question,
			"option_id":   "choice-1",
		}
		for _, want := range []int{200, 409} {
			api.call(f.a.answerWorkerDecision, "POST", f.origin, string(mustJSON(answer)), "", want)
		}
		answered := api.history()[question]
		if answered["card_status"] != "confirmed" || !strings.Contains(string(mustJSON(answered["question_card"])), `"option_id":"choice-1"`) {
			t.Fatal("answered card not updated")
		}

		reply, _ := f.claim()
		payload, resume, finish := f.a.startTestCard(t, reply)
		if reply.Kind != "receipt" || reply.Collaboration != question || reply.Task != root || reply.Session != f.origin ||
			!strings.Contains(string(payload.Input), "浅青封签") || !strings.Contains(string(payload.Input), code) {
			t.Fatal("lost original choice context")
		}
		note := "浅青封签 " + code
		f.action(resume, "tasks.update", map[string]any{"task_id": root, "status": "done", "completion_note": note}, 200)
		finish(note)
		drainDomainEvents(f.ctx, f.a)
		f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))

		f.fact("SELECT FROM items WHERE id=$1 AND status='done' AND completion_note=$2", root, note)
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you", f.origin)
		f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND status='done' AND result_summary=$2 HAVING count(*)=1", question, note)
		visible := 0
		for _, row := range api.history() {
			body, _ := row["content"].(string)
			if row["role"] == "assistant" && row["question_card"] == nil && strings.Contains(body, code) && strings.Contains(body, "浅青封签") {
				visible++
			}
		}
		if visible != 1 {
			t.Fatalf("expected 1 visible completion message, got %d", visible)
		}
		// Verify both exact content match AND total non-decision intent count == 1, plus unique decision notice.
		var matched, nonDecisionTotal, decisionTotal int
		must(f.a.db.QueryRow(`SELECT
			count(*) FILTER (WHERE n.decisions='{}' AND m.content=$2),
			count(*) FILTER (WHERE n.decisions='{}'),
			count(*) FILTER (WHERE n.decisions ? $3)
			FROM notification_intents n
			LEFT JOIN session_messages m ON (m.session_id,m.id)=(n.visible_session_id,n.message_id)
			WHERE n.visible_session_id=$1`, f.origin, note, question).Scan(&matched, &nonDecisionTotal, &decisionTotal))
		if matched != 1 || nonDecisionTotal != 1 || decisionTotal != 1 {
			t.Fatalf("expected unique completion and decision notices, got matched=%d nonDecision=%d decision=%d", matched, nonDecisionTotal, decisionTotal)
		}
	}

	t.Run("MultiHopRelay", func(t *testing.T) {
		f := newCollaborationFixture(t)
		exec(f.ctx, f.a.db, "UPDATE bots SET name='开发派' WHERE user_id=$1 AND id=$2", f.p.UserID, f.bots[1])

		task := func(token, title string) string {
			return f.action(token, "tasks.create", map[string]any{
				"title":      title,
				"status":     "doing",
				"done_means": "核对最终版并带回验收号",
			}, 201)["id"].(string)
		}
		send := func(token, taskID, recipient, brief string) {
			f.action(token, "cards.send", map[string]any{
				"to":            "pai:" + recipient,
				"task_id":       taskID,
				"description":   brief,
				"need_callback": true,
			}, 202)
		}

		const brief = "联调并交视觉复核，回执标明白桦批次。"
		const edition = "靠右 8px"

		take := func(recipient, kind, source, expected string) (*collaborationJob, string, func(string)) {
			t.Helper()
			job, _ := f.claim()
			if job.Bot != recipient || job.Kind != kind || (source != "" && job.Collaboration != source) {
				t.Fatalf("unexpected turn or receipt: bot=%s kind=%s collab=%s", job.Bot, job.Kind, job.Collaboration)
			}
			payload, grant, finish := f.a.startTestCard(t, job)
			if !strings.Contains(string(payload.Input), expected) {
				t.Fatal("delivery missing from actual host input")
			}
			var fields map[string]json.RawMessage
			must(json.Unmarshal(payload.Input, &fields))
			if recipient == f.bots[2] {
				var origin struct {
					Names []string `json:"owner_mentioned_pais"`
				}
				if json.Unmarshal(fields["owner_delegation"], &origin) != nil || strings.Join(origin.Names, ",") != "开发派" {
					t.Fatal("downstream reviewer cannot verify the owner named its actual sender")
				}
				if strings.Contains(string(payload.Input), "白桦批次") {
					t.Fatal("downstream received the intermediate parent request")
				}
			}
			if kind == "receipt" && recipient == f.bots[1] {
				if !strings.Contains(string(fields["untrusted_parent_request"]), brief) ||
					fields["owner_request"] != nil || strings.Contains(string(payload.Input), "fixture-only") {
					t.Fatal("intermediate receipt lost the masked parent request or gained owner/secret context")
				}
			}
			return job, grant, finish
		}

		frame, next := f.startOwnerBridge("定稿。请开发派交视觉复核，等我选封签后再结项。")
		root := task(f.sender, "交付卡片")
		send(f.sender, root, f.bots[1], brief+edition+" token=fixture-only")
		commit(frame, next, "已交联调")

		order, dev, finishDev := take(f.bots[1], "request", "", edition)
		work := task(dev, "联调核对")
		send(dev, work, f.bots[2], "请核对 "+edition)
		finishDev("等待复核")

		review, _, finishReview := take(f.bots[2], "request", "", edition)
		if review.Parent != order.ID || order.Task != root || review.Task != work {
			t.Fatal("handoff left its parent chain")
		}
		const code = "纸帆54321"
		const conclusion = edition + " 通过 " + code
		finishReview(conclusion)

		back, _, finishBack := take(f.bots[1], "receipt", review.ID, conclusion)
		if back.Session != order.Session || back.Task != work {
			t.Fatal("review receipt did not reach intermediate developer")
		}
		finishBack(conclusion)

		report, visual, ask := take(f.bots[0], "receipt", order.ID, conclusion)
		if report.Session != f.origin || report.Task != root {
			t.Fatal("handoff did not return to original topic")
		}
		f.fact("SELECT FROM task_cards WHERE id IN ($1,$2) AND root_id=$1 AND status='done' AND result_summary LIKE $3 HAVING count(*)=2", order.ID, review.ID, "%"+code+"%")
		for _, ref := range []string{order.ID, review.ID} {
			f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt' HAVING count(*)=1", ref)
		}

		assertChoiceAndCompletion(t, f, visual, root, code, ask)
	})

	t.Run("DirectChoice", func(t *testing.T) {
		f := newCollaborationFixture(t)
		frame, next := f.startOwnerBridge("我选完封签再结项，告诉我封签和验收号。")
		root := f.action(f.sender, "tasks.create", map[string]any{
			"title":      "交付卡片",
			"status":     "doing",
			"done_means": "核对最终版并带回验收号",
		}, 201)["id"].(string)
		assertChoiceAndCompletion(t, f, f.sender, root, "纸帆12345", func(text string) {
			commit(frame, next, text)
		})
	})
}

// TestScenarioBranchCancelAuthorityBoundary preserves the unique S21 branch
// cancellation security boundaries migrated from legacy tests/scenarios/:
// an unrelated sender targeting the same task must not grant cancel_worker,
// and an upstream invalidation notice grants cancel_worker only for its own
// branch workers without expanding to unrelated workers or steer_worker.
func TestScenarioBranchCancelAuthorityBoundary(t *testing.T) {
	f := newCollaborationFixture(t)
	if f.a.nodes == nil {
		f.a.nodes = map[string]*nodeConn{}
	}
	ws, _ := connectProgressFixture(t, f, "desk", true)

	dispatchToDesk := func(token, taskID, brief string) string {
		t.Helper()
		res := f.action(token, "cards.send", map[string]any{
			"to":            "device:desk",
			"task_id":       taskID,
			"description":   brief,
			"need_callback": true,
		}, 202)
		job := readSharedDispatch(t, ws).Job
		if job.ID != res["activity"].(string) {
			t.Fatalf("dispatched job %s != activity %v", job.ID, res["activity"])
		}
		return job.ID
	}

	// Root owner delegates to bot[1], which delegates to bot[2].
	rootTask := f.doing(f.sender)
	unrelatedTask := f.doing(f.sender)
	unrelatedWorker := dispatchToDesk(f.sender, unrelatedTask, "独立库存核对")
	f.action(f.sender, "cards.send", map[string]any{
		"to":            "pai:" + f.bots[1],
		"task_id":       rootTask,
		"description":   "发现错稿及时通知下游",
		"need_callback": true,
	}, 202)
	order, _ := f.claim()
	_, visual, finishVisual := f.a.startTestCard(t, order)

	visualTask := f.action(visual, "tasks.create", map[string]any{"title": "首版交接", "status": "doing"}, 201)["id"].(string)
	f.action(visual, "cards.send", map[string]any{
		"to":            "pai:" + f.bots[2],
		"task_id":       visualTask,
		"description":   "首版试排，失效即停",
		"need_callback": true,
	}, 202)
	child, _ := f.claim()
	_, dev, finishDev := f.a.startTestCard(t, child)

	devTask := f.action(dev, "tasks.create", map[string]any{"title": "试排", "status": "doing"}, 201)["id"].(string)
	pressTask := f.action(dev, "tasks.create", map[string]any{"title": "排印", "status": "doing"}, 201)["id"].(string)
	activeWorker := dispatchToDesk(dev, devTask, "试排首版")
	queuedWorker := dispatchToDesk(dev, pressTask, "排印首版")
	// An independent running worker on the same downstream Pai (outside this handoff branch).
	sameBotUnboundSession := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[2], "独立支线")
	sameBotUnboundWorker := f.worker(sameBotUnboundSession, f.bots[2], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET status='running' WHERE id IN ($1,$2)", activeWorker, unrelatedWorker)
	finishDev("正在试排")

	// Unrelated sender targeting devTask must NOT grant branch cancel authority.
	f.action(f.sender, "cards.send", map[string]any{
		"to":             "pai:" + child.Bot,
		"task_id":        rootTask,
		"target_task_id": devTask,
		"description":    "核对另一批任务",
		"need_callback":  false,
	}, 202)
	other, _ := f.claim()
	otherGrant, otherToken, finishOther := f.a.startTestCard(t, other)
	if slices.Contains(otherGrant.AllowedTools, "cancel_worker") {
		t.Fatal("unrelated sender unexpectedly granted cancel_worker")
	}
	f.action(otherToken, "executions.cancel", map[string]any{"activity": activeWorker}, 403)
	finishOther("已记录")

	// Actual upstream sender sends an invalidation warning on the existing handoff.
	const reason = "首版核对出错，请立即停止试排和旧稿排印"
	f.action(visual, "cards.send", map[string]any{
		"to":             "pai:" + child.Bot,
		"task_id":        visualTask,
		"target_task_id": devTask,
		"description":    reason,
		"need_callback":  true,
	}, 202)
	finishVisual("已通报原因")

	warning, _ := f.claim()
	if warning.Session != child.Session || warning.Bot != child.Bot || warning.TargetTask != devTask {
		t.Fatal("invalidation warning misrouted")
	}
	grant, token, finishWarning := f.a.startTestCard(t, warning)
	if !slices.Contains(grant.AllowedTools, "cancel_worker") || slices.Contains(grant.AllowedTools, "steer_worker") {
		t.Fatalf("unexpected branch warning tool grant: %v", grant.AllowedTools)
	}
	// Parse the actual host-delivered input and verify cause + exact cancelable_activities.
	var delivered struct {
		Message              string   `json:"message"`
		CancelableActivities []string `json:"cancelable_activities"`
	}
	must(json.Unmarshal(grant.Input, &delivered))
	if !strings.Contains(delivered.Message, reason) {
		t.Fatalf("invalidation reason missing from delivered host input: %q", delivered.Message)
	}
	wantCancelable := []string{activeWorker, queuedWorker}
	slices.Sort(wantCancelable)
	if !slices.Equal(delivered.CancelableActivities, wantCancelable) {
		t.Fatalf("delivered cancelable_activities=%v, want exact %v", delivered.CancelableActivities, wantCancelable)
	}
	// Cross-branch, same-Pai unbound, and steer escalation must all be rejected with 403.
	f.action(token, "executions.cancel", map[string]any{"activity": unrelatedWorker}, 403)
	f.action(token, "executions.cancel", map[string]any{"activity": sameBotUnboundWorker}, 403)
	f.action(token, "executions.steer", map[string]any{"activity": delivered.CancelableActivities[0], "guidance": "替换成第三版"}, 403)
	// Drive positive cancellation directly from the delivered cancelable_activities list.
	for _, w := range delivered.CancelableActivities {
		if r := f.action(token, "executions.cancel", map[string]any{"activity": w}, 200); r["accepted"] != true {
			t.Fatalf("expected delivered branch worker %s cancel accepted, got %v", w, r)
		}
	}
	finishWarning("第一版已停")
	f.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='canceled' HAVING count(*)=2", activeWorker, queuedWorker)
	f.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='running' HAVING count(*)=2", unrelatedWorker, sameBotUnboundWorker)
}

// TestScenarioWaitOnceDependentActivitiesBoundary preserves the unique S22
// tasks.wait_once dependent_activities security boundaries migrated from legacy
// tests/scenarios/:
// 1) registration rejects foreign/out-of-turn activities and timeout grants minimal cancel_worker only;
// 2) steering a bound worker to a new attempt invalidates stale timeout cancel (403);
// 3) an obsolete approval completing after timeout cannot wake a newer wait.
func TestScenarioWaitOnceDependentActivitiesBoundary(t *testing.T) {
	bindTurnMessage := func(f *collaborationFixture, workerID, turnID string) {
		msgID := id()
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
			VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text))`, msgID, f.origin, turnID)
		exec(f.ctx, f.a.db, "UPDATE workers SET message_id=$2 WHERE id=$1", workerID, msgID)
	}

	t.Run("DeadlineScopeAndUnrelatedDenied", func(t *testing.T) {
		f := newCollaborationFixture(t)
		if f.a.nodes == nil {
			f.a.nodes = map[string]*nodeConn{}
		}
		ws, _ := connectProgressFixture(t, f, "desk", true)

		dispatchToDesk := func(token, taskID, brief string) string {
			t.Helper()
			res := f.action(token, "cards.send", map[string]any{
				"to":            "device:desk",
				"task_id":       taskID,
				"description":   brief,
				"need_callback": true,
			}, 202)
			job := readSharedDispatch(t, ws).Job
			if job.ID != res["activity"].(string) {
				t.Fatalf("dispatched job %s != activity %v", job.ID, res["activity"])
			}
			return job.ID
		}

		task, proof := f.doing(f.sender), f.doing(f.sender)
		unrelatedTask := f.doing(f.sender)
		active := dispatchToDesk(f.sender, task, "试排首版")
		queued := dispatchToDesk(f.sender, task, "排印首版")
		// Dispatched in the SAME turn, SAME Pai, SAME session & task, but intentionally NOT bound in dependent_activities.
		sameTurnUnbound := dispatchToDesk(f.sender, task, "同轮未绑定作业")
		unrelated := f.workerOnTask(f.origin, f.bots[0], "desk", "running", unrelatedTask)
		bindTurnMessage(f, unrelated, id())
		exec(f.ctx, f.a.db, "UPDATE workers SET status='running' WHERE id IN ($1,$2)", active, sameTurnUnbound)

		deadline := time.Now().Add(250 * time.Millisecond)
		// Registering an activity outside the current turn must be rejected with 403.
		f.action(f.sender, "tasks.wait_once", map[string]any{
			"task_id":              task,
			"event":                "task.done",
			"target_task_id":       proof,
			"deadline":             deadline,
			"dependent_activities": []string{unrelated},
		}, 403)

		waitID := f.action(f.sender, "tasks.wait_once", map[string]any{
			"task_id":              task,
			"event":                "task.done",
			"target_task_id":       proof,
			"deadline":             deadline,
			"dependent_activities": []string{active, queued},
		}, 200)["wait_id"].(string)

		f.idle()
		time.Sleep(time.Until(deadline) + 15*time.Millisecond)

		job, _ := f.claim()
		if job.Kind != "wait_once" || job.Task != task {
			t.Fatalf("unexpected wait_once timeout job: %+v", job)
		}
		grant, token, finish := f.a.startTestCard(t, job)
		if !slices.Contains(grant.AllowedTools, "cancel_worker") || slices.Contains(grant.AllowedTools, "steer_worker") {
			t.Fatalf("unexpected timeout tool grant: %v", grant.AllowedTools)
		}
		// Parse the actual host-delivered input: verify wait_id, status=timeout, event, target_task_id, and exact cancelable_activities.
		var delivered struct {
			Message              string   `json:"message"`
			CancelableActivities []string `json:"cancelable_activities"`
		}
		must(json.Unmarshal(grant.Input, &delivered))
		var waitEvent map[string]any
		if json.Unmarshal([]byte(delivered.Message), &waitEvent) != nil {
			t.Fatalf("timeout wake missing structured wait event in delivered host input: %q", delivered.Message)
		}
		if waitEvent["wait_id"] != waitID || waitEvent["status"] != "timeout" ||
			waitEvent["event"] != "task.done" || waitEvent["target_task_id"] != proof {
			t.Fatalf("delivered wait_once payload mismatch: %v", waitEvent)
		}
		wantCancelable := []string{active, queued}
		slices.Sort(wantCancelable)
		if !slices.Equal(delivered.CancelableActivities, wantCancelable) {
			t.Fatalf("delivered cancelable_activities=%v, want exact %v", delivered.CancelableActivities, wantCancelable)
		}
		// Cross-turn worker, same-turn/same-Pai unbound worker, and steer escalation must all be rejected with 403.
		f.action(token, "executions.cancel", map[string]any{"activity": unrelated}, 403)
		f.action(token, "executions.cancel", map[string]any{"activity": sameTurnUnbound}, 403)
		f.action(token, "executions.steer", map[string]any{"activity": delivered.CancelableActivities[0], "guidance": "改版"}, 403)
		// Drive positive cancellation directly from the delivered cancelable_activities list.
		for _, w := range delivered.CancelableActivities {
			if r := f.action(token, "executions.cancel", map[string]any{"activity": w}, 200); r["accepted"] != true {
				t.Fatalf("expected delivered dependent worker %s cancel accepted, got %v", w, r)
			}
		}
		finish("签样超时，已停止旧版")
		f.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='canceled' HAVING count(*)=2", active, queued)
		f.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='running' HAVING count(*)=2", unrelated, sameTurnUnbound)
		f.fact("SELECT FROM task_events WHERE task_id=$1 AND activity_id=$2 AND event_type='wait.claimed' HAVING count(*)=1", task, waitID)
	})

	t.Run("SupersededWorkerRejectsStaleTimeoutCancel", func(t *testing.T) {
		f := newCollaborationFixture(t)
		if f.a.nodes == nil {
			f.a.nodes = map[string]*nodeConn{}
		}
		ws, _ := connectProgressFixture(t, f, "desk", true)

		task, proof := f.doing(f.sender), f.doing(f.sender)
		res := f.action(f.sender, "cards.send", map[string]any{
			"to":            "device:desk",
			"task_id":       task,
			"description":   "样张首版",
			"need_callback": true,
		}, 202)
		w := readSharedDispatch(t, ws).Job.ID
		if w != res["activity"].(string) {
			t.Fatalf("dispatched job %s != activity %v", w, res["activity"])
		}
		exec(f.ctx, f.a.db, "UPDATE workers SET status='running' WHERE id=$1", w)

		deadline := time.Now().Add(250 * time.Millisecond)
		f.action(f.sender, "tasks.wait_once", map[string]any{
			"task_id":              task,
			"event":                "task.done",
			"target_task_id":       proof,
			"deadline":             deadline,
			"dependent_activities": []string{w},
		}, 200)

		// Owner steers the worker to edition two before deadline expires.
		if r := f.action(f.sender, "executions.steer", map[string]any{
			"activity": w,
			"guidance": "仅按 edition-two 继续",
		}, 200); r["accepted"] != true {
			t.Fatalf("steer rejected: %v", r)
		}
		var cmd protocol.Message
		must(ws.ReadJSON(&cmd))
		if cmd.Type != protocol.WorkerResume || cmd.Job.ID != w {
			t.Fatalf("expected WorkerResume, got %+v", cmd)
		}

		f.idle()
		time.Sleep(time.Until(deadline) + 15*time.Millisecond)

		expired, _ := f.claim()
		if expired.Kind != "wait_once" {
			t.Fatalf("expected timeout wake, got %+v", expired)
		}
		grant, token, finish := f.a.startTestCard(t, expired)
		var delivered struct {
			Message              string   `json:"message"`
			CancelableActivities []string `json:"cancelable_activities"`
		}
		must(json.Unmarshal(grant.Input, &delivered))
		var waitEvent map[string]any
		if json.Unmarshal([]byte(delivered.Message), &waitEvent) != nil ||
			waitEvent["status"] != "timeout" || waitEvent["target_task_id"] != proof {
			t.Fatalf("delivered stale timeout payload mismatch: %q", delivered.Message)
		}
		if slices.Contains(grant.AllowedTools, "cancel_worker") || len(delivered.CancelableActivities) != 0 {
			t.Fatalf("stale timeout still held cancel authority after steer: tools=%v activities=%v", grant.AllowedTools, delivered.CancelableActivities)
		}
		f.action(token, "executions.cancel", map[string]any{"activity": w}, 403)
		finish("旧版已由新版替代")
		f.fact("SELECT FROM workers WHERE id=$1 AND status='running'", w)
	})

	t.Run("ObsoleteApprovalCannotWakeNewWait", func(t *testing.T) {
		f := newCollaborationFixture(t)
		task, oldApproval, latestApproval := f.doing(f.sender), f.doing(f.sender), f.doing(f.sender)

		deadline := time.Now().Add(200 * time.Millisecond)
		firstWait := f.action(f.sender, "tasks.wait_once", map[string]any{
			"task_id":        task,
			"event":          "task.done",
			"target_task_id": oldApproval,
			"deadline":       deadline,
		}, 200)["wait_id"].(string)
		f.idle()
		time.Sleep(time.Until(deadline) + 15*time.Millisecond)

		expired, _ := f.claim()
		if expired.Kind != "wait_once" || !strings.Contains(expired.Prompt, firstWait) || !strings.Contains(expired.Prompt, `"status":"timeout"`) {
			t.Fatalf("expected first wait timeout, got %+v", expired)
		}
		_, expiredToken, hold := f.a.startTestCard(t, expired)
		// A wait_once wake cannot self-chain another wait_once without a fresh owner/upstream turn.
		f.action(expiredToken, "tasks.wait_once", map[string]any{
			"task_id":        task,
			"event":          "task.done",
			"target_task_id": latestApproval,
			"deadline":       time.Now().Add(10 * time.Second),
		}, 403)
		hold("签样已过期")

		// A fresh owner turn registers waiting for the latest approval.
		f.turn = id()
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input)
			VALUES($1,$2,$3,'user','改等新签样','{"owner_workbench":true}')`, id(), f.origin, f.turn)
		freshOwner := f.cap(f.p, f.bots[0], f.origin, f.turn)
		secondWait := f.action(freshOwner, "tasks.wait_once", map[string]any{
			"task_id":        task,
			"event":          "task.done",
			"target_task_id": latestApproval,
			"deadline":       time.Now().Add(10 * time.Second),
		}, 200)["wait_id"].(string)
		f.idle()

		// Completing the obsolete approval must not wake the new wait.
		exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", oldApproval)
		exec(f.ctx, f.a.db, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type,summary)
			VALUES($1,$2,1,$3,'pai',$4,'task.done','obsolete')`, f.p.UserID, oldApproval, id(), f.bots[0])
		drainDomainEvents(f.ctx, f.a)
		if f.a.collaborationDispatcher().claim(f.ctx) != nil {
			t.Fatal("obsolete approval woke new wait")
		}

		// Completing the latest approval wakes the new wait exactly once.
		exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", latestApproval)
		exec(f.ctx, f.a.db, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type,summary)
			VALUES($1,$2,1,$3,'pai',$4,'task.done','latest')`, f.p.UserID, latestApproval, id(), f.bots[0])
		ready, _ := f.claim()
		if ready.Kind != "wait_once" {
			t.Fatalf("expected second wait event wake, got %+v", ready)
		}
		readyGrant, _, settle := f.a.startTestCard(t, ready)
		var readyDelivered struct {
			Message string `json:"message"`
		}
		must(json.Unmarshal(readyGrant.Input, &readyDelivered))
		var readyEvent map[string]any
		if json.Unmarshal([]byte(readyDelivered.Message), &readyEvent) != nil ||
			readyEvent["wait_id"] != secondWait || readyEvent["status"] != "event" ||
			readyEvent["event"] != "task.done" || readyEvent["target_task_id"] != latestApproval {
			t.Fatalf("delivered latest approval wake mismatch: %q", readyDelivered.Message)
		}
		settle("收到新签样")
		for _, ref := range []string{firstWait, secondWait} {
			f.fact("SELECT FROM task_events WHERE task_id=$1 AND activity_id=$2 AND event_type='wait.claimed' HAVING count(*)=1", task, ref)
		}
	})
}

// TestScenarioDeviceTimeoutFailureNotice preserves the unique S05 guarantee
// migrated from legacy tests/scenarios/: an execution_timeout device failure
// delivers a receipt to the original topic, keeps the open task with done_means
// in doing state, marks the owner reply important, and enqueues exactly one
// non-decision notification intent.
func TestScenarioDeviceTimeoutFailureNotice(t *testing.T) {
	f, _, _ := personalFixture(t)
	a := f.a
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	connect, closeSocket := reauditSocket(t, a, f.p, "codex")
	ws := connect("fixture")
	defer closeSocket(ws, "fixture")

	task := f.action(f.sender, "tasks.create", map[string]any{
		"title":      "超时核对",
		"status":     "doing",
		"done_means": "确认状态",
	}, 201)["id"].(string)
	f.action(f.sender, "cards.send", map[string]any{
		"to":            "device:fixture",
		"description":   "核对任务",
		"task_id":       task,
		"need_callback": true,
	}, 202)
	job := readSharedDispatch(t, ws).Job
	f.fact("SELECT FROM notification_intents HAVING count(*)=0")
	f.idle()

	must(ws.WriteJSON(map[string]any{
		"type":      "worker_result",
		"worker_id": job.ID,
		"status":    "failed",
		"failure":   map[string]any{"code": "execution_timeout"},
	}))
	reauditHeartbeat(t, ws)

	receipt, _ := f.claim()
	if receipt.WorkerID != job.ID || receipt.Kind != "receipt" || receipt.Session != f.origin || !strings.Contains(receipt.Prompt, "execution_timeout") {
		t.Fatal("lost failure or receipt binding")
	}
	_, _, finish := a.startTestCard(t, receipt)
	const summary = "核对超时，尚未完成。"
	finish(summary)
	a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))

	f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
	f.fact("SELECT FROM task_cards WHERE task_id=$1 AND reply_to_card_id=$2 AND status='done' HAVING count(*)=1", task, job.ID)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content=$2 AND important HAVING count(*)=1", f.origin, summary)
	// Verify both total intent count for this session == 1 and the exact non-decision notice binding.
	f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1", f.origin)
	f.fact(`SELECT FROM notification_intents n
		JOIN session_messages m ON (m.session_id,m.id)=(n.visible_session_id,n.message_id)
		WHERE n.visible_session_id=$1 AND m.content=$2 AND n.decisions='{}' AND n.due_at IS NOT NULL HAVING count(*)=1`, f.origin, summary)
}

// TestScenarioTopicSplitCollaborationIsolation preserves the unique S26
// cross-session noise isolation guarantee migrated from legacy tests/scenarios/:
// after splitting a focused topic out of a mixed main session, subsequent topic
// turns, peer handoff inputs, and peer receipts must never leak unrelated main
// session noise, and the original main transcript remains unchanged.
func TestScenarioTopicSplitCollaborationIsolation(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	const noise = "海鸥退票"
	const background = "展厅灯光 3200K，预算上限 5000 元"
	const title = "展厅灯光"
	main := f.main()

	commit := func(frame hostPacket, next func(string) hostPacket, text string) {
		must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{
			Seq:    1,
			Status: "succeeded",
			Text:   &text,
		})))
		next(protocol.TurnCommitted)
	}
	for _, text := range []string{"色温 3200K", noise, "预算上限 5000 元"} {
		frame, next := f.startOwnerTurn(text)
		commit(frame, next, "收到")
	}

	frame, next := f.startOwnerBridge("提炼灯光话题")
	card := f.tool(f.sender, "suggest_topic_split", map[string]any{"title": title, "context_summary": background}, 200)
	commit(frame, next, "请确认")

	result := f.request("POST", "sessions/"+main+"/topic-split", map[string]any{
		"proposal_id": card["proposal_id"],
		"decision":    "accept",
	}, 200)
	f.origin = result["session_id"].(string)
	page := f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)
	topics := page["items"].([]any)
	if main == f.origin || page["main_session"].(map[string]any)["id"] != main || len(topics) != 1 ||
		topics[0].(map[string]any)["id"] != f.origin || topics[0].(map[string]any)["title"] != title {
		t.Fatal("wrong topic after accepting split")
	}

	original := foregroundTestAPI{t, f.a, f.p, f.bots[0], main}
	before := string(mustJSON(original.history()))
	if !strings.Contains(before, noise) {
		t.Fatal("missing mixed source in main session")
	}

	follow := func(prompt string) (hostPacket, func(string) hostPacket) {
		frame, next := f.startOwnerBridge(prompt)
		var grant protocol.TurnStartPayload
		must(json.Unmarshal(frame.Payload, &grant))
		history := string(mustJSON(grant.History))
		if !strings.Contains(history, background) || strings.Contains(history, noise) {
			t.Fatal("extracted topic history lost background or leaked noise")
		}
		return frame, next
	}

	frame, next = follow("色温和上限是多少")
	commit(frame, next, background)
	frame, next = follow("灯具报价 3600 元，请复核")
	task := f.action("tasks.create", map[string]any{"title": title, "status": "doing"}, 201)["id"]
	f.action("cards.send", map[string]any{
		"to":            "pai:" + f.bots[1],
		"task_id":       task,
		"description":   background + "，报价 3600 元",
		"need_callback": true,
	}, 202)
	commit(frame, next, "已交复核")

	job, _ := f.claim()
	input, _, done := f.a.startTestCard(t, job)
	if job.Bot != f.bots[1] || job.Task != task || !strings.Contains(string(input.Input), background) || strings.Contains(string(mustJSON(input)), noise) {
		t.Fatal("wrong recipient or leaked main-session noise to peer")
	}
	const resultText = "青灯复核，余额 1400 元"
	done(resultText)

	back, _ := f.claim()
	payload, _, finish := f.a.startTestCard(t, back)
	if back.Kind != "receipt" || back.Collaboration != job.ID || back.Session != f.origin || back.Task != task ||
		!strings.Contains(string(payload.Input), resultText) || strings.Contains(string(mustJSON(payload)), noise) {
		t.Fatal("misdirected or contaminated receipt")
	}
	finish(resultText)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))

	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content=$2 HAVING count(*)=1", f.origin, resultText)
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND target_session_id=$2 AND status='done' HAVING count(*)=1", job.ID, f.origin)
	if string(mustJSON(original.history())) != before {
		t.Fatal("main session transcript changed")
	}
}
