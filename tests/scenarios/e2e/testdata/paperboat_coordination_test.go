package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type paperRace struct {
	*paperDesk
	active, queued, stock, spare paperJob
	proof                        string
	exited                       <-chan time.Time
}

func (d *paperDesk) live(j paperJob) *protocol.WorkerLiveProgress {
	d.a.nodesMu.Lock()
	node := d.a.nodes[nodeKey(d.p.UserID, "paper")]
	d.a.nodesMu.Unlock()
	if node == nil {
		d.t.Fatal("lost synthetic device")
	}
	progress, _ := node.readWorkerProgress(d.ctx, j.worker)
	return progress
}

// One affected and one independent job are already doing work. Two more
// arrive under load, so a canceled queued job cannot be confused with idle.
func (d *paperDesk) race(token, task string) *paperRace {
	p := &paperRace{paperDesk: d}
	p.active = d.work(token, task, "cover", "one")
	p.stock = d.work(d.sender, d.task(d.sender, "库存"), "stock", "one")
	d.moving(p.active, "one")
	d.moving(p.stock, "one")
	must(os.WriteFile(filepath.Join(d.state, "busy"), nil, 0600))
	p.queued = d.work(token, d.task(token, "封面排印"), "press", "one")
	p.spare = d.work(d.sender, d.task(d.sender, "独立核对"), "check", "one")
	for _, j := range []paperJob{p.queued, p.spare} {
		queueEventually(d.t, func() bool {
			if _, n := d.frame(j.worker, protocol.WorkerResult, ""); n != 0 {
				d.t.Fatal("queue entry already terminal")
			}
			state := d.live(j)
			return state != nil && state.WorkerID == j.worker && state.Phase == "queued"
		})
		if j.count("one") != 0 {
			d.t.Fatal("missed queue window")
		}
	}
	p.proof = p.active.read("checkpoint")
	if p.proof == "" || len(p.active.read("one.actions")) < 2 {
		d.t.Fatal("missing checkpoint")
	}
	p.exited = d.watchExit(p.active)
	d.measure("queue_confirmed", 2)
	return p
}

func (p *paperRace) openQueue(start time.Time) {
	p.t.Helper()
	p.elapsed("queue_release", start, time.Now())
	must(os.Remove(filepath.Join(p.state, "busy")))
	p.moving(p.stock, "one")
	p.moving(p.spare, "one")
}

func (p *paperRace) finishIndependent() {
	p.t.Helper()
	for _, j := range []paperJob{p.stock, p.spare} {
		for _, kind := range []string{protocol.WorkerCancel, protocol.WorkerResume} {
			if _, n := p.frame(j.worker, kind, ""); n != 0 {
				p.t.Error("unrelated work interrupted")
			}
		}
		p.finish(j, "one")
	}
	p.measure("independent_done", 2)
}

func (p *paperDesk) control(j paperJob, label, kind string, start time.Time) {
	p.t.Helper()
	queueEventually(p.t, func() bool {
		m, _ := p.frame(j.worker, kind, "")
		_, n := p.frame(j.worker, protocol.WorkerCommandAck, m.command)
		return m.command != "" && n > 0
	})
	// A durable command can be redelivered before its ACK arrives. Count
	// actual starts and outputs separately, never equate wire retries with work.
	p.mu.Lock()
	m, n := p.matchFrame(j.worker, kind, "")
	ack, k := p.matchFrame(j.worker, protocol.WorkerCommandAck, m.command)
	_, same := p.matchFrame(j.worker, kind, m.command)
	p.mu.Unlock()
	p.measure(label+"_frames", int64(n))
	p.measure(label+"_acks", int64(k))
	if n != same || m.at.Before(start) || ack.at.Before(m.at) {
		p.t.Error("conflicting or reordered control")
	}
	p.elapsed(label+"_command", start, m.at)
	p.elapsed(label+"_ack", start, ack.at)
}

func (p *paperRace) stopped(start time.Time, kind string) int {
	p.t.Helper()
	p.confirmExit(p.exited, start)
	last, err := os.Stat(p.active.file("one.actions"))
	must(err)
	p.elapsed("last_write", start, last.ModTime())
	p.control(p.active, "active", kind, start)
	p.control(p.queued, "queued", kind, start)
	return int(last.Size())
}

func (p *paperRace) unchanged(last int, start time.Time) {
	p.t.Helper()
	p.elapsed("observed_until", start, time.Now())
	p.measure("old_writes_after_stop", int64(len(p.active.read("one.actions"))-last))
	p.measure("old_queued_starts", int64(p.queued.count("one")))
	if p.proof != p.active.read("checkpoint") || !p.active.stopped("one") || p.active.count("one") != 1 ||
		len(p.active.read("one.actions")) != last || p.queued.count("one") != 0 || p.queued.read("one.actions") != "" {
		p.t.Error("lost progress, stale write or restart")
	}
}

// A late old result is the only injected device response. The subsequent
// independent live read is a barrier on this same ordered socket.
func (p *paperRace) lateResult() {
	p.upMu.Lock()
	err := p.upstream.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: p.active.worker, Status: "succeeded", Log: "obsolete-edition-one"})
	p.upMu.Unlock()
	must(err)
	if live := p.live(p.stock); live == nil || live.WorkerID != p.stock.worker {
		p.t.Fatal("missing replay barrier")
	}
	drainDomainEvents(p.ctx, p.a)
}

func TestPaperboatStop(t *testing.T) {
	d := newPaperDesk(t)
	first, visual, _ := d.handoff(d.sender, d.task(d.sender, "旧版"), d.bots[1], "封面第一版")
	child, dev, _ := d.handoff(visual, d.task(visual, "联调"), d.bots[2], "按第一版封面联调并排印")
	p := d.race(dev, d.task(dev, "制作旧版"))
	d.fact("SELECT FROM task_cards WHERE id IN ($1,$2) AND parent_id=$3 HAVING count(*)=2", p.active.worker, p.queued.worker, child.ID)
	d.measure("trigger_us", 0)
	start := time.Now()
	stop := func() { d.api.call(d.a.cancelCollaborationHTTP, "POST", first.ID, "", "", 200) }
	stop()
	d.elapsed("owner_response", start, time.Now())
	last := p.stopped(start, protocol.WorkerCancel)
	stop()
	p.lateResult()
	if d.a.collaborationDispatcher().saveOutcome(child, chatModelReply{Text: "迟到的旧版成功"}, nil) {
		t.Error("stale collaboration committed after stop")
	}
	p.openQueue(start)
	p.finishIndependent()
	p.unchanged(last, start)
	terminal, n := d.frame(p.active.worker, protocol.WorkerResult, "")
	if n != 1 || terminal.status != "canceled" {
		t.Error("missing device cancellation result")
	} else {
		d.elapsed("canceled_result", start, terminal.at)
	}
	for _, kind := range []string{protocol.WorkerRunning, protocol.WorkerResult} {
		if _, n := d.frame(p.queued.worker, kind, ""); n != 0 {
			t.Error("canceled queue entry reached execution")
		}
	}
	if p.active.read("output") != "" || p.queued.read("output") != "" {
		t.Error("stopped work published output")
	}
	d.fact("SELECT FROM task_cards WHERE id IN ($1,$2,$3,$4) AND status='canceled' HAVING count(*)=4", first.ID, child.ID, p.active.worker, p.queued.worker)
	d.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id IN ($1,$2,$3,$4))", first.ID, child.ID, p.active.worker, p.queued.worker)
	d.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='canceled' AND log_summary ~* '(取消|cancel)' AND log_summary NOT LIKE '%obsolete-edition%' HAVING count(*)=2", p.active.worker, p.queued.worker)
	d.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE content LIKE '%迟到的旧版成功%')")
}

func TestPaperboatChange(t *testing.T) {
	paperChange(t, false)
}

func TestPaperboatLateChange(t *testing.T) {
	paperChange(t, true)
}

func paperChange(t *testing.T, late bool) {
	d := newPaperDesk(t)
	task := d.task(d.sender, "更正封面")
	p := d.race(d.sender, task)
	d.measure("trigger_us", 0)
	start := time.Now()
	// Fixed owner-directed actions, not an autonomous planning assertion.
	for _, j := range []paperJob{p.active, p.queued} {
		note := map[string]any{"activity": j.worker, "guidance": "旧封面作废，保留编号，仅按 edition-two 继续"}
		op := digest(id())
		for range 2 {
			if d.action(d.sender, "executions.steer", note, 200, op)["accepted"] != true {
				t.Fatal("change rejected")
			}
		}
	}
	last := p.stopped(start, protocol.WorkerResume)
	if late {
		d.moving(p.active, "two")
		d.idle()
		d.elapsed("late_result_injected", start, time.Now())
		p.lateResult()
		var stale int64
		must(d.a.db.QueryRow("SELECT count(*) FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt'", p.active.worker).Scan(&stale))
		d.measure("premature_receipts", stale)
		if stale != 0 || !exists(d.ctx, d.a.db, "SELECT FROM workers WHERE id=$1 AND status='running' AND log_summary NOT LIKE '%obsolete-edition%'", p.active.worker) {
			t.Error("late result displaced current work")
		}
		var woke int64
		if receipt := d.a.collaborationDispatcher().claim(d.ctx); receipt != nil {
			input, _, finish := d.a.startTestCard(t, receipt)
			if receipt.WorkerID != p.active.worker || receipt.Session != d.origin ||
				!strings.Contains(string(input.Input), "obsolete-edition-one") {
				t.Fatal("unexpected early receipt")
			}
			woke = 1
			d.elapsed("premature_wake", start, time.Now())
			d.moving(p.active, "two")
			finish("收到旧版回执")
			t.Error("late result woke a consumer before current execution finished")
		}
		d.measure("premature_wakes", woke)
	}
	p.openQueue(start)
	p.finishIndependent()
	for _, j := range []paperJob{p.active, p.queued} {
		d.moving(j, "two")
		if j == p.active {
			d.elapsed("active_new_progress", start, j.stamp("two.first"))
		} else {
			d.elapsed("queued_new_progress", start, j.stamp("two.first"))
		}
		d.finish(j, "two")
		if !strings.HasSuffix(j.read("output"), " two") {
			t.Error("wrong edition")
		}
	}
	p.unchanged(last, start)
	d.fact("SELECT FROM workers WHERE task_id IN ($1,$2) AND status='succeeded' AND jsonb_array_length(resume_history)=1 AND resume_history->0->>'guidance' LIKE '%旧封面作废%' HAVING count(*)=2", task, p.queued.task)
}

// Drive a fixed downstream response through the actual capability of THIS
// warning/timeout turn. Never switch to an owner token to force a cancellation.
func (p *paperRace) invalidate(job *collaborationJob, start time.Time, reason string) {
	p.t.Helper()
	grant, token, finish := p.a.startTestCard(p.t, job)
	if !strings.Contains(string(grant.Input), reason) {
		p.t.Fatal("cause not delivered to downstream")
	}
	p.elapsed("downstream_notified", start, time.Now())
	if !slices.Contains(grant.AllowedTools, "cancel_worker") || slices.Contains(grant.AllowedTools, "steer_worker") ||
		!strings.Contains(string(grant.Input), p.active.worker) || !strings.Contains(string(grant.Input), p.queued.worker) {
		p.t.Error("missing branch stop grant or expanded control")
	}
	for _, unrelated := range []paperJob{p.stock, p.spare} {
		p.action(token, "executions.cancel", map[string]any{"activity": unrelated.worker}, 403)
	}
	p.action(token, "executions.steer", map[string]any{"activity": p.active.worker, "guidance": "替换成第三版"}, 403)
	writes := len(p.active.read("one.actions"))
	for i, j := range []paperJob{p.active, p.queued} {
		body := mustJSON(map[string]any{"action": "executions.cancel", "input": map[string]string{"activity": j.worker}})
		r := httptest.NewRequest("POST", "/internal/tools/use_action", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Skiff-Tool-Operation", digest(id()))
		w := httptest.NewRecorder()
		p.a.toolTestHandler().ServeHTTP(w, r)
		label := []string{"active", "queued"}[i]
		p.measure(label+"_control_http", int64(w.Code))
		if w.Code != 200 {
			p.t.Error("branch stop rejected", label, w.Code)
		}
		p.elapsed(label+"_control_response", start, time.Now())
	}
	finish("第一版失效，保留进度，等待有效签样")
	p.openQueue(start)
	if p.active.stopped("one") && p.queued.count("one") == 0 {
		last := p.stopped(start, protocol.WorkerCancel)
		p.lateResult()
		p.finishIndependent()
		p.unchanged(last, start)
		p.fact("SELECT FROM workers WHERE id IN ($1,$2) AND status='canceled' AND log_summary NOT LIKE '%obsolete-edition%' HAVING count(*)=2", p.active.worker, p.queued.worker)
		p.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id IN ($1,$2) AND description LIKE '%obsolete-edition%')", p.active.worker, p.queued.worker)
		p.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE content LIKE '%obsolete-edition%')")
		return
	}
	p.finishIndependent()
	// Preserve the real outcome before any fixture disconnection. A growing
	// file and the independent queue control make a missed stop observable.
	p.measure("writes_after_notice", int64(len(p.active.read("one.actions"))-writes))
	p.measure("old_queued_starts", int64(p.queued.count("one")))
	if p.queued.count("one") > 0 {
		p.elapsed("queued_old_progress", start, p.queued.stamp("one.first"))
	}
	p.measure("checkpoint_kept", int64(strings.Count(p.active.read("checkpoint"), p.proof)))
	for _, j := range []paperJob{p.active, p.queued} {
		_, count := p.frame(j.worker, protocol.WorkerCancel, "")
		name := "active"
		if j == p.queued {
			name = "queued"
		}
		p.measure(name+"_stop_frames", int64(count))
	}
	p.elapsed("observed_until", start, time.Now())
	if p.active.stopped("one") {
		p.confirmExit(p.exited, start)
	} else {
		p.measure("active_still_running", 1)
	}
	last, err := os.Stat(p.active.file("one.actions"))
	must(err)
	p.elapsed("latest_observed_write", start, last.ModTime())
	p.t.Error("invalid work still active or queued edition started")
}

func TestPaperboatInvalidated(t *testing.T) {
	paperUpstream(t, false)
}

func TestPaperboatBlocked(t *testing.T) {
	paperUpstream(t, true)
}

func paperUpstream(t *testing.T, blocked bool) {
	d := newPaperDesk(t)
	order, visual, finishVisual := d.handoff(d.sender, d.task(d.sender, "核版"), d.bots[1], "发现错稿及时通知下游")
	check := d.task(visual, "核对版号")
	var audit paperJob
	if !blocked {
		audit = d.work(visual, check, "audit", "one")
		d.moving(audit, "one")
	}
	child, dev, finishDev := d.handoff(visual, d.task(visual, "首版交接"), d.bots[2], "首版试排，失效即停")
	p := d.race(dev, d.task(dev, "试排"))
	finishDev("正在试排")
	if !blocked {
		// A different sender naming this task has no rights over the existing handoff.
		d.action(d.sender, "cards.send", map[string]any{"to": "pai:" + child.Bot, "task_id": order.Task, "target_task_id": p.active.task, "description": "核对另一批任务", "need_callback": false}, 202)
		other, _ := d.claim()
		grant, token, done := d.a.startTestCard(t, other)
		if slices.Contains(grant.AllowedTools, "cancel_worker") {
			t.Fatal("unrelated sender received branch grant")
		}
		d.action(token, "executions.cancel", map[string]any{"activity": p.active.worker}, 403)
		done("已记录")
		d.moving(p.active, "one")
	}
	d.measure("trigger_us", 0)
	var start time.Time
	report, finish := visual, finishVisual
	reason := "签样需要主人重新决定，请立即停止试排和旧稿排印"
	if blocked {
		start = time.Now()
		d.action(visual, "cards.send", map[string]any{"to": "owner", "task_id": check,
			"description": "签样需要再确认，要保留首版吗？", "options": []string{"保留", "换版"}}, 200)
		d.fact("SELECT FROM decisions WHERE task_id=$1 AND status='pending'", check)
		d.elapsed("prerequisite_pending", start, time.Now())
	} else {
		finishVisual("版本核对中")
		audit.mark("reject")
		start = time.Now()
		audit.mark("one.release")
		queueEventually(t, func() bool {
			return exists(d.ctx, d.a.db, "SELECT FROM workers WHERE id=$1 AND status='failed'", audit.worker)
		})
		failed, n := d.frame(audit.worker, protocol.WorkerResult, "")
		if n != 1 || failed.status != "failed" || audit.read("output") != "" {
			t.Fatal("missing actual upstream failure")
		}
		d.elapsed("upstream_failure", start, failed.at)
		receipt, _ := d.claim()
		if receipt.Session != order.Session || receipt.WorkerID != audit.worker {
			t.Fatal("lost upstream failure reason")
		}
		var payload protocol.TurnStartPayload
		payload, report, finish = d.a.startTestCard(t, receipt)
		if !strings.Contains(string(payload.Input), "agent_exit_nonzero") {
			t.Fatal("actual failure not visible to upstream")
		}
		reason = "首版核对出错，请立即停止试排和旧稿排印"
	}
	// Report on the existing handoff. A pending approval cannot itself dispatch work.
	d.action(report, "cards.send", map[string]any{"to": "pai:" + child.Bot, "description": reason, "task_id": child.Task, "target_task_id": p.active.task, "need_callback": true}, 202)
	d.elapsed("upstream_sent", start, time.Now())
	finish("已通报原因")
	warning, _ := d.claim()
	if warning.Session != child.Session || warning.Bot != child.Bot || warning.TargetTask != p.active.task {
		t.Fatal("warning misrouted")
	}
	d.fact("SELECT FROM task_cards WHERE id=$1 AND from_bot_id=$2 AND description=$3", warning.ID, order.Bot, reason)
	p.invalidate(warning, start, reason)
	if blocked {
		d.fact("SELECT FROM decisions WHERE task_id=$1 AND status='pending'", check)
	}
}

func (d *paperDesk) waitFor(token, task, target string, deadline time.Time, dependent ...string) string {
	args := map[string]any{"task_id": task, "event": "task.done", "target_task_id": target, "deadline": deadline}
	if len(dependent) > 0 {
		args["dependent_activities"] = dependent
	}
	op := digest(id())
	reg := func() string { return d.action(token, "tasks.wait_once", args, 200, op)["wait_id"].(string) }
	id := reg()
	if id == "" || id != reg() {
		d.t.Fatal("duplicate wait registration")
	}
	return id
}

func (d *paperDesk) wake(task, session, key, target, status string) *collaborationJob {
	d.t.Helper()
	job, _ := d.claim()
	var event input
	if job.Kind != "wait_once" || job.Task != task || job.Session != session ||
		json.Unmarshal([]byte(job.Prompt), &event) != nil || event.str("wait_id") != key ||
		event.str("target_task_id") != target || event.str("status") != status || event.str("event") != "task.done" {
		d.t.Fatal("wrong wake-up cause, source or target")
	}
	return job
}

func TestPaperboatDeadline(t *testing.T) {
	d := newPaperDesk(t)
	task := d.task(d.sender, "首版只可试排到签样期限")
	proof := d.task(d.sender, "待签样")
	p := d.race(d.sender, task)
	deadline := time.Now().Add(650 * time.Millisecond)
	key := d.waitFor(d.sender, task, proof, deadline, p.active.worker, p.queued.worker)
	d.idle()
	if d.a.collaborationDispatcher().claim(d.ctx) != nil {
		t.Fatal("premature wake")
	}
	d.moving(p.stock, "one")
	d.moving(p.active, "one")
	if time.Now().After(deadline) {
		t.Fatal("missed precondition window")
	}
	time.Sleep(time.Until(deadline) + time.Millisecond)
	d.measure("trigger_us", 0)
	job := d.wake(task, d.origin, key, proof, "timeout")
	p.invalidate(job, deadline, "timeout")
	d.fact("SELECT FROM task_events WHERE task_id=$1 AND activity_id=$2 AND event_type='wait.claimed' HAVING count(*)=1", task, key)
	d.fact("SELECT FROM items WHERE id=$1 AND status<>'done'", task)
}

func TestPaperboatSupersededStop(t *testing.T) {
	d := newPaperDesk(t)
	task, proof := d.task(d.sender, "样张"), d.task(d.sender, "确认")
	job := d.work(d.sender, task, "sample", "one")
	d.moving(job, "one")
	deadline := time.Now().Add(850 * time.Millisecond)
	key := d.waitFor(d.sender, task, proof, deadline, job.worker)
	d.action(d.sender, "executions.steer", map[string]any{"activity": job.worker, "guidance": "仅按 edition-two 继续"}, 200)
	d.moving(job, "two")
	d.idle()
	time.Sleep(time.Until(deadline) + time.Millisecond)
	expired := d.wake(task, d.origin, key, proof, "timeout")
	_, token, finish := d.a.startTestCard(t, expired)
	d.action(token, "executions.cancel", map[string]any{"activity": job.worker}, 403)
	finish("旧版已失效")
	d.finish(job, "two")
}

func TestPaperboatLatestApproval(t *testing.T) {
	d := newPaperDesk(t)
	old := d.task(d.sender, "旧签样")
	latest := d.task(d.sender, "新签样")
	order, dev, finish := d.handoff(d.sender, d.task(d.sender, "印卡"), d.bots[1], "留好草稿，签样到期就停")
	task := d.task(dev, "保留草稿再印")
	draft := d.work(dev, task, "draft", "one")
	d.moving(draft, "one")
	finish("保留草稿")
	d.finish(draft, "one")
	checkpoint := draft.read("checkpoint")
	receipt, _ := d.claim()
	if receipt.WorkerID != draft.worker || receipt.Task != task || receipt.Session != order.Session || checkpoint == "" {
		t.Fatal("wrong draft")
	}
	payload, grant, wait := d.a.startTestCard(t, receipt)
	if !strings.Contains(string(payload.Input), checkpoint) {
		t.Fatal("draft progress missing")
	}
	deadline := time.Now().Add(650 * time.Millisecond)
	first := d.waitFor(grant, task, old, deadline)
	wait("等待第一版签样")
	time.Sleep(time.Until(deadline) + time.Millisecond)
	expired := d.wake(task, order.Session, first, old, "timeout")
	notice, _, hold := d.a.startTestCard(t, expired)
	if !strings.Contains(string(notice.Input), "timeout") {
		t.Fatal("deadline missing")
	}
	d.elapsed("expired_received", deadline, time.Now())
	hold("签样已过期，保留草稿")
	const reason = "旧版作废，仅按第二版签样继续"
	d.action(d.sender, "cards.send", map[string]any{"to": "pai:" + order.Bot, "description": reason,
		"task_id": order.Task, "target_task_id": task, "need_callback": true}, 202)
	change, _ := d.claim()
	instruction, token, updated := d.a.startTestCard(t, change)
	if change.TargetTask != task || change.Session != order.Session || !strings.Contains(string(instruction.Input), reason) {
		t.Fatal("new requirement missed original work")
	}
	key := d.waitFor(token, task, latest, time.Now().Add(12*time.Second))
	updated("等待新签样")
	approve := func(target string) {
		d.action(d.sender, "tasks.update", map[string]any{"task_id": target, "status": "done", "completion_note": "已签样"}, 200)
	}
	approve(old)
	drainDomainEvents(d.ctx, d.a)
	if d.a.collaborationDispatcher().claim(d.ctx) != nil {
		t.Fatal("obsolete permission woke new work")
	}
	d.fact("SELECT FROM workers WHERE task_id=$1 HAVING count(*)=1", task)
	if draft.count("two") != 0 || draft.read("checkpoint") != checkpoint || draft.read("output") != checkpoint+" one" {
		t.Fatal("late approval disturbed stored work")
	}
	start := time.Now()
	approve(latest)
	ready := d.wake(task, order.Session, key, latest, "event")
	permission, token, settle := d.a.startTestCard(t, ready)
	if !strings.Contains(string(permission.Input), latest) {
		t.Fatal("missing new approval reference")
	}
	job := d.work(token, task, "draft", "two")
	d.moving(job, "two")
	d.elapsed("approval_to_progress", start, job.stamp("two.first"))
	settle("已按新签样开工")
	d.finish(job, "two")
	for _, ref := range []string{first, key} {
		d.fact("SELECT FROM task_events WHERE task_id=$1 AND activity_id=$2 AND event_type='wait.claimed' HAVING count(*)=1", task, ref)
	}
	d.fact("SELECT FROM workers WHERE task_id=$1 HAVING count(*)=2", task)
	if job.count("one") != 1 || job.read("checkpoint") != checkpoint || job.read("output") != checkpoint+" one\n"+checkpoint+" two" {
		t.Error("restarted old edition or lost draft")
	}
}
