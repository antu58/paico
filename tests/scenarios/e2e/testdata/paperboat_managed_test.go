package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Independent post-signoff control. Each fixed turn consumes its own actual
// host input and capability. This does not run, complete or retry live S16.
func TestPaperboatManagedRoute(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "UPDATE bots SET name='开发派' WHERE user_id=$1 AND id=$2", f.p.UserID, f.bots[1])
	started := time.Now()
	task := func(token, title string) string {
		return f.action(token, "tasks.create", map[string]any{"title": title, "status": "doing", "done_means": "核对最终版并带回验收号"}, 201)["id"].(string)
	}
	send := func(token, task, recipient, brief string) {
		f.action(token, "cards.send", map[string]any{"to": "pai:" + recipient, "task_id": task, "description": brief, "need_callback": true}, 202)
	}
	const brief = "联调并交视觉复核，回执标明白桦批次。"
	take := func(recipient, kind, source, expected string) (*collaborationJob, string, func(string)) {
		t.Helper()
		job, _ := f.claim()
		if job.Bot != recipient || job.Kind != kind || source != "" && job.Collaboration != source {
			t.Fatal("wrong turn or receipt")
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
				t.Fatal("the reviewer cannot verify the owner named its actual sender")
			}
			if strings.Contains(string(payload.Input), "白桦批次") {
				t.Fatal("downstream received the parent request")
			}
		}
		if kind == "receipt" && recipient == f.bots[1] {
			if !strings.Contains(string(fields["untrusted_parent_request"]), brief) ||
				fields["owner_request"] != nil || strings.Contains(string(payload.Input), "fixture-only") {
				t.Fatal("intermediate receipt lost the masked parent request or gained owner context")
			}
		}
		return job, grant, finish
	}
	const edition = "靠右 8px"
	frame, next := f.startOwnerBridge("定稿。请开发派交视觉复核，等我选封签后再结项。")
	root := task(f.sender, "交付借阅卡")
	send(f.sender, root, f.bots[1], brief+edition+" token=fixture-only")
	paperCommit(frame, next, "已交联调")

	order, dev, finishDev := take(f.bots[1], "request", "", edition)
	work := task(dev, "联调核对")
	send(dev, work, f.bots[2], "请核对 "+edition)
	finishDev("等待复核")
	review, _, finishReview := take(f.bots[2], "request", "", edition)
	if review.Parent != order.ID || order.Task != root || review.Task != work {
		t.Fatal("handoff left its parent")
	}
	code := fmt.Sprintf("纸帆%05d", time.Now().UnixNano()%100000)
	conclusion := edition + " 通过 " + code
	finishReview(conclusion)
	back, _, finishBack := take(f.bots[1], "receipt", review.ID, conclusion)
	if back.Session != order.Session || back.Task != work {
		t.Fatal("review did not reach developer")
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
	paperChoice(t, f, visual, root, code, started, ask)
}

func TestPaperboatDirectChoice(t *testing.T) {
	f := newCollaborationFixture(t)
	started := time.Now()
	frame, next := f.startOwnerBridge("我选完封签再结项，告诉我封签和验收号。")
	task := f.action(f.sender, "tasks.create", map[string]any{"title": "交付借阅卡", "status": "doing", "done_means": "核对最终版并带回验收号"}, 201)["id"].(string)
	paperChoice(t, f, f.sender, task, "纸帆12345", started, func(text string) {
		paperCommit(frame, next, text)
	})
}

func paperCommit(frame hostPacket, next func(string) hostPacket, text string) {
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
	next(protocol.TurnCommitted)
}

func paperChoice(t *testing.T, f *collaborationFixture, visual, root, code string, started time.Time, ask func(string)) {
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	f.action(visual, "cards.send", map[string]any{"to": "owner", "task_id": root, "description": code + " 选哪个封签？", "options": []string{"月白封签", "浅青封签"}}, 200)
	ask("请选封签")
	var question string
	must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND status='pending'", root).Scan(&question))
	if !strings.Contains(string(mustJSON(api.history()[question]["question_card"])), code) {
		t.Fatal("missing review on choice card")
	}
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
	f.fact("SELECT FROM items WHERE id=$1 AND status='needs-you'", root)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
	for _, row := range api.history() {
		body, _ := row["content"].(string)
		if row["role"] == "assistant" && row["question_card"] == nil && strings.Contains(body, code) {
			t.Fatal("intermediate review escaped its card")
		}
	}
	var pending int
	must(f.a.db.QueryRow("SELECT count(*) FROM notification_intents WHERE visible_session_id=$1 AND decisions ? $2", f.origin, question).Scan(&pending))
	t.Logf("PAPERBOAT pending_intents=%d", pending)
	if pending != 1 {
		t.Error("missing decision notice")
	}
	t.Logf("PAPERBOAT choice_ready_us=%d", time.Since(started).Microseconds())
	answer := map[string]any{"task_id": root, "activity_id": question, "question_id": question, "worker_id": question, "option_id": "choice-1"}
	for _, want := range []int{200, 409} {
		api.call(f.a.answerWorkerDecision, "POST", f.origin, string(mustJSON(answer)), "", want)
	}
	answered := api.history()[question]
	if answered["card_status"] != "confirmed" || !strings.Contains(string(mustJSON(answered["question_card"])), `"option_id":"choice-1"`) {
		t.Fatal("answered card not updated")
	}
	reply, _ := f.claim()
	payload, resume, finish := f.a.startTestCard(t, reply)
	if reply.Parent != "" {
		t.Log("PAPERBOAT answer_parent=1")
	} else {
		t.Log("PAPERBOAT answer_parent=0")
	}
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
	t.Logf("PAPERBOAT choice_done_us=%d", time.Since(started).Microseconds())
	visible := 0
	for _, row := range api.history() {
		body, _ := row["content"].(string)
		if row["role"] == "assistant" && strings.Contains(body, code) && strings.Contains(body, "浅青封签") && row["question_card"] == nil {
			visible++
		}
	}
	var matched, notices int
	must(f.a.db.QueryRow(`SELECT count(*) FILTER (WHERE m.content=$2),count(*) FROM notification_intents n
    LEFT JOIN session_messages m ON (m.session_id,m.id)=(n.visible_session_id,n.message_id)
    WHERE n.visible_session_id=$1 AND n.decisions='{}'`, f.origin, note).Scan(&matched, &notices))
	t.Logf("PAPERBOAT completion_messages=%d", visible)
	t.Logf("PAPERBOAT completion_intents=%d", matched)
	t.Logf("PAPERBOAT nondecision_intents=%d", notices)
	if visible != 1 || matched != 1 || notices != 1 {
		t.Error("closed task missing its unique visible reply or completion notice")
	}
}
