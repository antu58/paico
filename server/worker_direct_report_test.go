//go:build !windows

package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// This file also runs as a test overlay on the pre-ACK Core. Only the
// Runner checkout changes, so both peers negotiate their real capabilities.
func TestWorkerRuntimeDirectReport(t *testing.T) {
	if v, err := process.Command("node", "--version").Output(); err != nil || !strings.HasPrefix(string(v), "v24.") {
		t.Skip("requires Node 24")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer srv.Close()
	state, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	peer := mustJSON(map[string]string{"URL": srv.URL, "User": p.UserID, "State": state})
	cmd := process.CommandContext(ctx, "go", "test", "-race", "-count=1", "-run", "^TestHostPeer$", "./node-runner")
	cmd.Dir = cmp.Or(os.Getenv("PAICO_TEST_RUNNER_ROOT"), "..")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GOPROXY=off", "PAICO_SYNTHETIC_HOST=" + string(peer)}
	must(cmd.Start())
	var n *nodeConn
	defer func() {
		if n != nil {
			n.ws.Close()
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	for n == nil {
		if ctx.Err() != nil {
			t.Fatal("Runner did not connect")
		}
		time.Sleep(20 * time.Millisecond)
		a.nodesMu.Lock()
		n = a.nodes[nodeKey(p.UserID, "desk")]
		a.nodesMu.Unlock()
	}
	select {
	case <-n.registrationDone:
	case <-ctx.Done():
		t.Fatal("Runner did not register")
	}
	body := strings.Repeat("跨版本报告 review OK. ", 2100) + "end"
	work := t.TempDir()
	reply := `{"type":"item.completed","item":{"type":"agent_message","text":"` + body + `"}}
{"type":"turn.completed"}
`
	must(os.WriteFile(filepath.Join(work, "reply.jsonl"), []byte(reply), 0600))
	w := reauditInsertWorker(a, p, bot, "desk", "codex", "queued", "")
	task := id()
	exec(ctx, a.db, "INSERT INTO items(user_id,id,title,status) VALUES($1,$2,'Report','doing')", p.UserID, task)
	exec(ctx, a.db, "UPDATE workers SET task_id=$2,task_epoch=1 WHERE id=$1", w, task)
	job := protocol.Job{ID: w, TaskID: task, UserID: p.UserID, NodeID: "desk", Engine: "codex", Task: "fixture", Path: work, NativeExecution: true}
	must(n.send(protocol.Message{Type: "dispatch", Job: &job}))
	reauditWait(t, a, "SELECT FROM workers WHERE id=$1 AND status='succeeded'", w)
	if !exists(ctx, a.db, `SELECT FROM task_reports r JOIN task_report_chunks c USING(user_id,report_id)
		JOIN workers w ON w.id=r.worker_id WHERE r.worker_id=$1 AND r.connection_id IS NULL
		AND r.received_bytes=$2 AND r.digest=$3 AND w.log_summary NOT LIKE '%完整报告未保存%'
		AND w.log_summary NOT LIKE '%Full report not saved%' HAVING string_agg(c.body,'' ORDER BY c.char_offset)=$4`,
		w, len(body), fmt.Sprintf("%x", sha256.Sum256([]byte(body))), body) {
		t.Fatal("Core did not publish the complete report")
	}
}
