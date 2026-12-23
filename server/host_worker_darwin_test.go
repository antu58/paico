package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestHostConcurrentDesktopWorkers(t *testing.T) {
	if v, err := process.Command("node", "--version").Output(); err != nil || !strings.HasPrefix(string(v), "v24.") {
		t.Skip("requires Node 24")
	}
	t.Run("usage", func(t *testing.T) { concurrentDesktopWorkers(t, true) })
	t.Run("negotiated", func(t *testing.T) { concurrentDesktopWorkers(t, false) })
}

func concurrentDesktopWorkers(t *testing.T, legacy bool) {
	ctx := t.Context()
	a := platformTestApp(t)
	p := actor{Subject: "owner", UserID: a.initUser(ctx, "owner"), Expires: time.Now().Add(time.Hour)}
	bot := id()
	seedTestHost(ctx, a.db, p.UserID)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Test','seed','seed.webp')`, p.UserID, bot)
	done := make(chan struct{})
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	}))
	defer core.Close()
	// Observe the real runner's frames. Only the legacy case replays the old
	// registration flag; usage and receipts themselves are never synthesized.
	frames := make(chan protocol.Message, 2)
	registered := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		runner, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer runner.Close()
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(core.URL, "http", "ws", 1), nil)
		if err != nil {
			return
		}
		defer ws.Close()
		forward := func(dst, src *websocket.Conn) {
			defer dst.Close()
			for {
				kind, data, err := src.ReadMessage()
				if err != nil {
					return
				}
				var m protocol.Message
				must(json.Unmarshal(data, &m))
				switch m.Type {
				case "registered":
					close(registered)
					if legacy {
						m.SupportsWorkerUsage = true
						data = mustJSON(m)
					}
				case "worker_usage", protocol.WorkerResult:
					frames <- m
				}
				if dst.WriteMessage(kind, data) != nil {
					return
				}
			}
		}
		go forward(runner, ws)
		forward(ws, runner)
	}))
	defer proxy.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	state, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	cmd := process.Command("go", "test", "-race", "../node-runner", "-run", "^TestHostPeer$", "-count=1", "-timeout=90s")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GOPROXY=off", "PAICO_SYNTHETIC_HOST=" + string(mustJSON(map[string]string{"URL": proxy.URL, "User": p.UserID, "State": state}))}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	must(cmd.Start())
	var n *nodeConn
	defer func() {
		if n != nil {
			n.ws.Close()
			<-done
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-registered:
	case <-time.After(time.Minute):
		t.Fatal("desktop unavailable")
	}
	a.nodesMu.Lock()
	n = a.nodes[nodeKey(p.UserID, "desk")]
	a.nodesMu.Unlock()
	if n == nil || n.host == nil {
		t.Fatal("missing Host v1")
	}
	// Start with an empty local list and use the real owner turn and device
	// RPC. The following Workers must be able to use the new grant immediately.
	a.connectTestHost(t, p)
	f := &collaborationFixture{t: t, a: a, p: p, ctx: ctx, bots: []string{bot}, origin: a.createChatSession(ctx, a.db, p, bot, "Grant")}
	paths := []string{root}
	if legacy {
		for range 2 {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			paths = append(paths, dir)
		}
	}
	body := f.folderCard("desk", paths)
	f.fact("SELECT FROM agent_nodes WHERE id='desk' AND metrics->'working_folders' IS NULL")
	cursor := workspaceCursorAt(ctx, a.db, p.UserID).encode()
	f.answerFolderCard(body, 200)
	f.answerFolderCard(body, 409)
	f.folderReceipt(body, root)
	queueEventually(t, func() bool {
		r := httptest.NewRequest("GET", "/workspace/delta?since="+cursor, nil).WithContext(context.WithValue(ctx, contextKey{}, p))
		w := httptest.NewRecorder()
		a.workspaceDelta(w, r)
		var delta struct{ Nodes []protocol.NodeMetrics }
		must(json.Unmarshal(w.Body.Bytes(), &delta))
		return slices.ContainsFunc(delta.Nodes, func(row protocol.NodeMetrics) bool { return slices.Equal(row.WorkingFolders, paths) })
	})
	f.fact("SELECT FROM event_outbox WHERE type='node.updated' AND user_id=$1 AND resource_id='desk'", p.UserID)
	if legacy {
		missing := filepath.Join(root, "missing")
		body = f.folderCard("desk", []string{paths[0], missing})
		if !strings.Contains(f.answerFolderCard(body, 409), missing) {
			t.Fatal("missing failure detail")
		}
		f.answerFolderCard(body, 409)
		f.folderReceipt(body, missing)
	}
	for round, count := range []int{2, 4, 2} {
		workers := make([]string, count)
		for i := range workers {
			workers[i] = id()
			must(os.WriteFile(filepath.Join(root, workers[i]), []byte("base"), 0600))
		}
		for _, w := range workers {
			exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,local_path) VALUES($1,$2,$3,'desk','codex','fixture',$4)`, p.UserID, w, bot, root)
			must(n.send(protocol.Message{Type: "dispatch", Job: &protocol.Job{ID: w, UserID: p.UserID, BotID: bot, NodeID: "desk", Engine: "codex", Path: root, Task: "fixture"}}))
		}
		for _, w := range workers {
			queueEventually(t, func() bool {
				b, _ := os.ReadFile(filepath.Join(state, "worker-work", w, "merged", w))
				return string(b) == "updated\n"
			})
			if b, _ := os.ReadFile(filepath.Join(root, w)); string(b) != "base" {
				t.Fatal("published before release")
			}
		}
		for i, w := range workers {
			want := "succeeded"
			if round == 2 && i == 0 {
				want = "failed"
				must(os.WriteFile(filepath.Join(root, w), []byte("owner"), 0600))
			}
			before, err := os.Stat(filepath.Join(root, w))
			must(err)
			must(os.WriteFile(filepath.Join(state, "worker-work", w, "release"), nil, 0600))
			queueEventually(t, func() bool {
				return exists(ctx, a.db, `SELECT FROM workers WHERE id=$1 AND status IN ('succeeded','failed')`, w)
			})
			if !exists(ctx, a.db, `SELECT FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id) WHERE w.id=$1 AND w.status=$2 AND n.online AND n.connection_id=$3`, w, want, n.generation) {
				for _, worker := range workers {
					b, _ := os.ReadFile(filepath.Join(root, worker))
					t.Logf("granted file: %q", b)
				}
				for len(frames) > 0 {
					t.Log("observed", (<-frames).Type)
				}
				t.Fatalf("expected %s on original connection: %s", want, many(ctx, a.db, `SELECT status,log_summary FROM workers`))
			}
			if legacy {
				u := <-frames
				if u.Type != "worker_usage" || u.WorkerID != w || u.Usage == nil || u.Usage.Input != 30 || u.Usage.Output != 6 {
					t.Fatalf("usage: %+v", u)
				}
			}
			m := <-frames
			var receipt struct {
				Mode      string `json:"isolation_mode"`
				Conflicts []string
				Evidence  string
			}
			must(json.Unmarshal(m.Payload, &receipt))
			if m.Type != protocol.WorkerResult || m.WorkerID != w || m.Status != want || receipt.Mode != "apfs_cow" {
				t.Fatalf("result: %+v", m)
			}
			after, err := os.Stat(filepath.Join(root, w))
			must(err)
			b, err := os.ReadFile(filepath.Join(root, w))
			must(err)
			if want == "failed" {
				saved, err := os.ReadFile(filepath.Join(state, "worker-conflicts", receipt.Evidence, "files", w))
				must(err)
				if string(b) != "owner" || string(saved) != "updated\n" || !slices.Equal(receipt.Conflicts, []string{w}) {
					t.Fatal("lost conflict evidence")
				}
			} else if string(b) != "updated\n" || os.SameFile(before, after) || len(receipt.Conflicts) != 0 {
				t.Fatal("missing atomic replacement")
			}
			if i+1 < count {
				if progress, note := n.readWorkerProgress(ctx, workers[i+1]); progress == nil {
					t.Fatalf("sibling unavailable after %s: %s", want, note)
				}
			}
			t.Logf("%d workers, #%d: usage=%t, %s, %s", count, i+1, legacy, want, receipt.Mode)
		}
	}
}
