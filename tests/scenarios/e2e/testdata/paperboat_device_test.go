package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

type paperFrame struct {
	kind, worker, command, status string
	at                            time.Time
}

type paperDesk struct {
	*collaborationFixture
	api         foregroundTestAPI
	root, state string
	mu          sync.Mutex
	frames      []paperFrame
	upMu        sync.Mutex
	upstream    *websocket.Conn
}

// Forward bytes unchanged. Only in-memory control types, correlation keys and
// timestamps are retained; the socket reader never blocks on an observer.
func (d *paperDesk) pipe(dst, src *websocket.Conn, upstream bool) {
	defer dst.Close()
	for {
		kind, raw, err := src.ReadMessage()
		if err != nil {
			return
		}
		at := time.Now()
		var m protocol.Message
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		switch m.Type {
		case protocol.WorkerRunning, protocol.WorkerCancel, protocol.WorkerResume, protocol.WorkerCommandAck, protocol.WorkerResult:
			d.mu.Lock()
			d.frames = append(d.frames, paperFrame{m.Type, m.WorkerID, m.CommandID, m.Status, at})
			d.mu.Unlock()
		}
		if upstream {
			d.upMu.Lock()
		}
		err = dst.WriteMessage(kind, raw)
		if upstream {
			d.upMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func newPaperDesk(t *testing.T) *paperDesk {
	t.Helper()
	peer := os.Getenv("PAPERBOAT_PEER")
	if !filepath.IsAbs(peer) || filepath.Dir(peer) != os.Getenv("HOME") {
		t.Skip("requires isolated runner")
	}
	f, _, _ := personalFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	d := &paperDesk{collaborationFixture: f, root: root, state: filepath.Join(root, "state"),
		api: foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}}
	must(os.Mkdir(d.state, 0700))
	done := make(chan struct{})
	core := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		f.a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, f.p)))
	})))
	t.Cleanup(core.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/node" || r.Header.Get("Authorization") != "Bearer synthetic" {
			http.NotFound(w, r)
			return
		}
		runner, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer runner.Close()
		server, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(core.URL, "http")+"/ws/node", nil)
		if e != nil {
			return
		}
		defer server.Close()
		d.upMu.Lock()
		d.upstream = server
		d.upMu.Unlock()
		go d.pipe(runner, server, false)
		d.pipe(server, runner, true)
	}))
	t.Cleanup(proxy.Close)
	cmd := process.Command(peer, "-test.run=^TestPaperboatPeer$", "-test.timeout=75s")
	cmd.Dir = "../node-runner"
	cmd.Env = []string{"HOME=" + d.root, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + d.root,
		"PAPERBOAT_PEER_CONFIG=" + string(mustJSON(map[string]string{"URL": proxy.URL, "User": f.p.UserID, "State": d.state}))}
	must(cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		f.a.nodesMu.Lock()
		conn := f.a.nodes[nodeKey(f.p.UserID, "paper")]
		f.a.nodesMu.Unlock()
		if conn != nil {
			conn.ws.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("socket did not close")
			}
		}
		select {
		case err := <-exited:
			if err != nil {
				t.Error("isolated peer failed")
			}
		case <-time.After(8 * time.Second):
			cmd.Process.Kill()
			<-exited
			t.Error("peer did not exit")
		}
		// Check every observed root and child, including on the red paths. Only
		// probe PID existence here. Cleanup cannot count towards a successful stop.
		logs, err := filepath.Glob(filepath.Join(d.root, "*", "*.starts"))
		must(err)
		pairs := 0
		for _, log := range logs {
			b, err := os.ReadFile(log)
			must(err)
			pids := strings.Fields(string(b))
			if len(pids) == 0 || len(pids)%2 != 0 {
				t.Fatal("incomplete process records")
			}
			for _, value := range pids {
				pid, err := strconv.Atoi(value)
				if err != nil || pid <= 1 {
					t.Fatal("invalid fixture process")
				}
				queueEventually(t, func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
			}
			pairs += len(pids) / 2
		}
		d.measure("clean_process_pairs", int64(pairs))
	})
	queueEventually(t, func() bool {
		select {
		case <-exited:
			t.Fatal("isolated peer exited before registration")
		default:
		}
		host := f.a.hosts(f.ctx, f.a.db, f.p)["paper"]
		return host != nil && host.project().Ready && f.a.routeExecution(f.ctx, f.a.db, f.p, f.bots[0], "paper").Status == "ready"
	})
	return d
}

func (d *paperDesk) frame(worker, kind, command string) (paperFrame, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.matchFrame(worker, kind, command)
}

func (d *paperDesk) matchFrame(worker, kind, command string) (paperFrame, int) {
	var first paperFrame
	count := 0
	for _, m := range d.frames {
		if m.kind == kind && m.worker == worker && (command == "" || m.command == command) {
			if count == 0 {
				first = m
			}
			count++
		}
	}
	return first, count
}

func (d *paperDesk) measure(name string, n int64) { d.t.Logf("PAPERBOAT %s=%d", name, n) }
func (d *paperDesk) elapsed(name string, trigger, at time.Time) {
	d.measure(name+"_us", at.Sub(trigger).Microseconds())
}

type paperJob struct{ path, worker, task string }

func (j paperJob) file(name string) string { return filepath.Join(j.path, name) }
func (j paperJob) read(name string) string {
	b, err := os.ReadFile(j.file(name))
	if !os.IsNotExist(err) {
		must(err)
	}
	return strings.TrimSpace(string(b))
}

func (j paperJob) stamp(name string) time.Time {
	info, err := os.Stat(j.file(name))
	must(err)
	return info.ModTime()
}
func (j paperJob) mark(name string) { must(os.WriteFile(j.file(name), nil, 0600)) }
func (j paperJob) count(edition string) int {
	return len(strings.Fields(j.read(edition+".starts"))) / 2
}
func (j paperJob) stopped(edition string) bool {
	var pid, child int
	n, _ := fmt.Sscan(j.read(edition+".starts"), &pid, &child)
	return n == 2 && pid > 1 && child > 1 && syscall.Kill(pid, 0) == syscall.ESRCH && syscall.Kill(child, 0) == syscall.ESRCH
}

// Poll the actual two processes independently of controller and queue latency.
func (d *paperDesk) watchExit(j paperJob) <-chan time.Time {
	exited := make(chan time.Time, 1)
	ctx := d.t.Context()
	go func() {
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if j.stopped("one") {
					exited <- time.Now()
					return
				}
			}
		}
	}()
	return exited
}

func (d *paperDesk) confirmExit(exited <-chan time.Time, start time.Time) {
	d.t.Helper()
	select {
	case gone := <-exited:
		d.elapsed("gone", start, gone)
	case <-time.After(5 * time.Second):
		d.t.Fatal("no process exit observed")
	}
}

func (d *paperDesk) task(token, title string) string {
	return d.action(token, "tasks.create", map[string]any{"title": title, "status": "doing", "done_means": "核对纸舟编号与版本"}, 201)["id"].(string)
}

func (d *paperDesk) work(token, task, name, edition string) paperJob {
	d.t.Helper()
	return d.dispatch(token, task, name, name, edition)
}

func (d *paperDesk) dispatch(token, task, name, brief, edition string) paperJob {
	d.t.Helper()
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		d.t.Fatal("job path escaped fixture")
	}
	j := paperJob{path: filepath.Join(d.root, name), task: task}
	if _, err := os.Stat(j.path); os.IsNotExist(err) {
		must(os.Mkdir(j.path, 0700))
		j.mark(".paperboat")
	}
	data := d.action(token, "cards.send", map[string]any{"to": "device:paper", "description": "纸舟馆 " + brief + " edition-" + edition,
		"local_path": j.path, "task_id": task, "need_callback": true}, 202)
	j.worker = data["activity"].(string)
	d.fact("SELECT FROM workers WHERE id=$1 AND task_id=$2 AND node_id='paper'", j.worker, task)
	return j
}

func (d *paperDesk) moving(j paperJob, edition string) {
	d.t.Helper()
	before := len(j.read(edition + ".actions"))
	queueEventually(d.t, func() bool { return len(j.read(edition+".actions")) >= before+2 })
	if j.count(edition) != 1 || j.stopped(edition) {
		d.t.Fatal("unexpected process restart")
	}
}

func (d *paperDesk) finish(j paperJob, edition string) {
	d.t.Helper()
	j.mark(edition + ".release")
	queueEventually(d.t, func() bool {
		_, n := d.frame(j.worker, protocol.WorkerResult, "")
		return n > 0 && exists(d.ctx, d.a.db, "SELECT FROM workers WHERE id=$1 AND status='succeeded'", j.worker)
	})
	result, n := d.frame(j.worker, protocol.WorkerResult, "")
	line := j.read("checkpoint") + " " + edition
	lines := strings.Split(j.read("output"), "\n")
	if n != 1 || result.status != "succeeded" || j.count(edition) != 1 || lines[len(lines)-1] != line ||
		strings.Count(j.read("output"), line) != 1 {
		d.t.Fatal("wrong output, terminal status or duplicate execution")
	}
	drainDomainEvents(d.ctx, d.a)
	d.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND task_id=$2 AND kind='receipt' HAVING count(*)=1", j.worker, j.task)
	if !exists(d.ctx, d.a.db, "SELECT FROM workers WHERE id=$1 AND log_summary LIKE $2", j.worker, "%"+line+"%") {
		d.t.Error("published result diverged from device output")
	}
}

func TestPaperboatInspectSteer(t *testing.T) {
	d := newPaperDesk(t)
	job := d.work(d.sender, d.task(d.sender, "单卡校对"), "proof", "one")
	d.moving(job, "one")
	original := job.read("checkpoint")
	if original == "" {
		t.Fatal("missing real progress")
	}
	query := time.Now()
	info := d.action(d.sender, "executions.inspect", map[string]any{"activity": job.worker}, 200)
	d.elapsed("inspect", query, time.Now())
	if info["live_source"] != "node_live" || info["worker_id"] != job.worker || !strings.Contains(string(mustJSON(info["live_progress"])), original) {
		t.Fatal("missing independent progress")
	}
	d.moving(job, "one")
	for _, kind := range []string{protocol.WorkerResume, protocol.WorkerCancel, protocol.WorkerResult} {
		if _, n := d.frame(job.worker, kind, ""); n != 0 {
			t.Fatal("inspection interfered with execution")
		}
	}
	exited := d.watchExit(job)
	start := time.Now()
	d.measure("trigger_us", 0)
	steer := d.action(d.sender, "executions.steer", map[string]any{"activity": job.worker, "guidance": "保留编号，改成 edition-two"}, 200)
	if steer["accepted"] != true {
		t.Fatal("guidance rejected")
	}
	d.confirmExit(exited, start)
	old, err := os.Stat(job.file("one.actions"))
	must(err)
	d.elapsed("last_write", start, old.ModTime())
	d.moving(job, "two")
	d.elapsed("new_progress", start, job.stamp("two.first"))
	d.finish(job, "two")
	d.control(job, "active", protocol.WorkerResume, start)
	if original != job.read("checkpoint") || int64(len(job.read("one.actions"))) != old.Size() || job.count("one") != 1 {
		t.Fatal("lost progress or stale writes after guidance")
	}
	d.fact("SELECT FROM workers WHERE task_id=$1 AND log_summary LIKE $2 HAVING count(*)=1", job.task, "%"+original+" two%")
}

func (d *paperDesk) handoff(token, task, to, brief string) (*collaborationJob, string, func(string)) {
	d.t.Helper()
	d.action(token, "cards.send", map[string]any{"to": "pai:" + to, "description": brief, "task_id": task, "need_callback": true}, 202)
	job, _ := d.claim()
	if job.Bot != to || job.Kind != "request" || job.Task != task || !strings.Contains(job.Prompt, brief) {
		d.t.Fatal("wrong recipient or milestone")
	}
	_, grant, finish := d.a.startTestCard(d.t, job)
	return job, grant, finish
}

func TestPaperboatMilestone(t *testing.T) {
	d := newPaperDesk(t)
	order, visual, finishVisual := d.handoff(d.sender, d.task(d.sender, "借阅卡"), d.bots[1], "封面先交，说明继续")
	cover := d.work(visual, d.task(visual, "封面"), "cover", "one")
	notes := d.work(visual, d.task(visual, "说明"), "notes", "one")
	inventory := d.work(d.sender, d.task(d.sender, "库存"), "stock", "one")
	for _, j := range []paperJob{cover, notes, inventory} {
		d.moving(j, "one")
	}
	finishVisual("等待封面")
	d.finish(cover, "one")
	delivered, _ := d.frame(cover.worker, protocol.WorkerResult, "")
	begin := delivered.at
	receipt, _ := d.claim()
	proof := cover.read("checkpoint")
	if proof == "" || receipt.Session != order.Session || receipt.WorkerID != cover.worker || !strings.Contains(receipt.Prompt, proof) {
		t.Fatal("missing early deliverable")
	}
	payload, grant, finish := d.a.startTestCard(t, receipt)
	handed := regexp.MustCompile(`proof-[0-9]+`).FindString(string(payload.Input))
	if handed != proof {
		t.Fatal("milestone absent from visual input")
	}
	d.elapsed("milestone_received", begin, time.Now())
	d.action(grant, "cards.send", map[string]any{"to": "pai:" + d.bots[2], "description": "核对封面 " + handed,
		"task_id": cover.task, "need_callback": true}, 202)
	next, _ := d.claim()
	input, dev, finishDev := d.a.startTestCard(t, next)
	received := regexp.MustCompile(`proof-[0-9]+`).FindString(string(input.Input))
	if next.Bot != d.bots[2] || next.Task != cover.task || received != proof {
		t.Fatal("milestone absent from developer input")
	}
	d.elapsed("developer_received", begin, time.Now())
	build := d.dispatch(dev, d.task(dev, "联调"), "build", "build-"+received, "one")
	d.moving(build, "one")
	if build.read("milestone") != "build-"+proof {
		t.Fatal("downstream used a different cover")
	}
	d.elapsed("milestone_to_progress", begin, build.stamp("one.first"))
	d.fact("SELECT FROM task_cards WHERE id=$1 AND status='running'", order.ID)
	d.fact("SELECT FROM workers WHERE id IN ($1,$2,$3) AND status='running' HAVING count(*)=3 AND count(DISTINCT bot_id)=3", notes.worker, inventory.worker, build.worker)
	for _, j := range []paperJob{notes, inventory} {
		d.moving(j, "one")
	}
	d.measure("concurrent_pais", 3)
	finishDev("已收到封面")
	finish("已交接")
	for _, j := range []paperJob{build, inventory, notes} {
		d.finish(j, "one")
	}
}

func TestPaperboatDecision(t *testing.T) {
	paperDecision(t, "choice-0")
}

func TestPaperboatKeep(t *testing.T) {
	paperDecision(t, "choice-1")
}

func paperDecision(t *testing.T, choice string) {
	d := newPaperDesk(t)
	pending := d.task(d.sender, "旧稿拍板")
	draft := paperJob{path: filepath.Join(d.root, "drafts")}
	must(os.Mkdir(draft.path, 0700))
	draft.mark(".paperboat")
	must(os.WriteFile(draft.file("draft"), []byte("paperboat draft"), 0600))
	stock := d.work(d.sender, d.task(d.sender, "库存"), "stock", "one")
	d.moving(stock, "one")
	start := time.Now()
	d.action(d.sender, "cards.send", map[string]any{"to": "owner", "task_id": pending, "description": "旧稿收起还是保留？", "options": []string{"收起", "保留"}}, 200)
	var question string
	must(d.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND status='pending'", pending).Scan(&question))
	d.elapsed("pending", start, time.Now())
	d.moving(stock, "one")
	d.finish(stock, "one")
	d.elapsed("independent_done", start, time.Now())
	d.fact("SELECT FROM decisions WHERE id=$1 AND status='pending'", question)
	d.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE task_id=$1)", pending)
	d.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", d.origin)
	if draft.read("draft") != "paperboat draft" || draft.read("archived") != "" {
		t.Fatal("unapproved change to draft")
	}
	d.idle()
	answer := map[string]any{"activity_id": question, "worker_id": question, "question_id": question,
		"task_id": pending, "option_id": choice}
	d.elapsed("owner_decided", start, time.Now())
	for _, want := range []int{200, 409} {
		d.api.call(d.a.answerWorkerDecision, "POST", d.origin, string(mustJSON(answer)), "", want)
	}
	for range 2 {
		job, _ := d.claim()
		if job.Session != d.origin || job.Kind != "receipt" {
			t.Fatal("decision or stock receipt misrouted")
		}
		payload, grant, finish := d.a.startTestCard(t, job)
		switch job.Task {
		case stock.task:
			if job.WorkerID != stock.worker || !strings.Contains(job.Prompt, stock.read("checkpoint")) {
				t.Fatal("lost stock result")
			}
			finish("库存已核")
		case pending:
			_, body, found := strings.Cut(job.Prompt, "\n")
			var selected map[string]string
			if !found || json.Unmarshal([]byte(body), &selected) != nil || selected["option_id"] != choice ||
				!strings.Contains(string(payload.Input), strings.Trim(string(mustJSON(body)), "\"")) {
				t.Fatal("decision lost")
			}
			d.elapsed("decision_received", start, time.Now())
			if selected["option_label"] == "保留" && choice == "choice-1" {
				finish("保留原稿")
				continue
			}
			if selected["option_label"] != "收起" || choice != "choice-0" {
				t.Fatal("wrong decision routed")
			}
			work := d.dispatch(grant, pending, "drafts", "archive-approved", "one")
			d.moving(work, "one")
			finish("正在执行已批准事项")
			d.finish(work, "one")
			if _, err := os.Stat(draft.file("draft")); !os.IsNotExist(err) || draft.read("archived") != "paperboat draft" {
				t.Fatal("approved change did not take effect")
			}
			d.elapsed("archive_observed", start, work.stamp("one.first"))
		default:
			t.Fatal("unrelated receipt")
		}
	}
	d.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 HAVING count(*)=1", question)
	if choice == "choice-0" {
		d.fact("SELECT FROM workers WHERE task_id=$1 AND status='succeeded' HAVING count(*)=1", pending)
	} else {
		d.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE task_id=$1)", pending)
		if draft.read("draft") != "paperboat draft" || draft.read("archived") != "" {
			t.Fatal("ignored choice to keep draft")
		}
	}
	d.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you", d.origin)
	d.elapsed("authorized_done", start, time.Now())
}
