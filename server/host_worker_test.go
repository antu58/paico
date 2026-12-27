package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHostWorkerNative(t *testing.T) {
	for _, engine := range []string{"claude", "codex", "gemini", "agy"} {
		t.Run(engine, func(t *testing.T) { hostWorkerNative(t, engine, false) })
	}
	t.Run("permissions", func(t *testing.T) { hostWorkerNative(t, "permissions", false) })
	t.Run("blocked", func(t *testing.T) { hostWorkerNative(t, "codex", true) })
}
func hostWorkerNative(t *testing.T, engine string, blocked bool) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	v, e := process.Command("node", "--version").Output()
	if e != nil || !strings.HasPrefix(string(v), "v24.") {
		t.Skip("requires Node 24")
	}
	ctx := t.Context()
	a := platformTestApp(t)

	p := actor{Subject: "owner", UserID: a.initUser(ctx, "owner"), Expires: time.Now().Add(time.Hour)}
	api := foregroundTestAPI{t: t, a: a, p: p}
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/node" || r.Header.Get("Authorization") != "Bearer synthetic" {
			http.NotFound(w, r)
			return
		}
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer srv.Close()
	root := ""
	if !blocked {
		root, e = filepath.EvalSymlinks(t.TempDir())
		must(e)
	}
	cmd := process.Command("go", "test", "-race", "../node-runner", "-run", "^TestHostPeer$", "-count=1", "-timeout=90s")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GOPROXY=off", "PAICO_SYNTHETIC_HOST=" + string(mustJSON(map[string]string{"URL": srv.URL, "User": p.UserID, "Root": root, "Engine": engine}))}
	if engine == "permissions" && os.Getenv("PAICO_TEST_CLAUDE") != "" {
		cmd.Env = append(cmd.Env, "PAICO_TEST_CLAUDE="+os.Getenv("PAICO_TEST_CLAUDE"))
	}
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	must(cmd.Start())
	defer func() {
		a.nodesMu.Lock()
		for _, n := range a.nodes {
			n.ws.Close()
		}
		a.nodesMu.Unlock()
		if e := cmd.Wait(); e != nil {
			t.Error(e)
		}
	}()
	deadline := time.Now().Add(time.Minute)
	for {
		hosts := a.hosts(ctx, a.db, p)
		if h := hosts["H1"]; h != nil && hosts["E2"] != nil && hosts["E2"].project().Ready {
			if engine == "agy" && h.RuntimeReady {
				for _, probe := range h.Probes {
					if probe.Engine != "agy" || !probe.Managed || !probe.Runnable {
						continue
					}
					if probe.SupportsChat || h.project().Ready {
						t.Fatal("Agy was granted chat")
					}
					result := api.call(a.firstPai, "POST", "", `{"name":"小禾","host_node_id":"H1"}`, "", 409)
					if result["code"] != "HOST_AGENT_UNAVAILABLE" || exists(ctx, a.db, "SELECT FROM bots WHERE user_id=$1", p.UserID) {
						t.Fatal("unrestricted CLI accepted or rerouted")
					}
					return
				}
			} else if h.project().Ready {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("host peers unavailable")
		}
		time.Sleep(30 * time.Millisecond)
	}
	interactive := engine == "permissions"
	if interactive {
		engine = "claude"
	}
	if view := a.hosts(ctx, a.db, p)["H1"].project(); view.DefaultChatEngine == nil || *view.DefaultChatEngine != engine {
		t.Fatalf("unexpected chat route %v", view)
	}
	setting := `{"default_worker_engine":"claude"}`
	if interactive {
		h := a.hosts(ctx, a.db, p)["E2"]
		v := h.DefaultWorkerModel
		if v == nil {
			t.Fatal("no model")
		}
		v.Permission = "default"
		setting = string(mustJSON(map[string]any{"default_worker_model": v}))
	}
	r := httptest.NewRequest("PATCH", "/", strings.NewReader(setting)).WithContext(context.WithValue(ctx, contextKey{}, p))
	r.SetPathValue("nodeId", "E2")
	a.updateNode(httptest.NewRecorder(), r)
	b := api.call(a.firstPai, "POST", "", `{"name":"小禾","host_node_id":"H1"}`, "", 201)
	bot := b["bot"].(map[string]any)["id"].(string)
	session := b["session_id"].(string)
	queueEventually(t, func() bool { return a.hostBot(ctx, a.db, p, bot)["online"] == true })
	api.call(a.plainChat, "POST", bot, string(mustJSON(map[string]string{"message": "dispatch", "session_id": session, "client_message_id": "dispatch"})), "", 202)
	if interactive {
		for _, choice := range []string{"allow", "deny"} {
			var worker, qid string
			queueEventually(t, func() bool {
				return a.db.QueryRowContext(ctx, `SELECT w.id,pending_question_id FROM workers w JOIN decisions d ON `+pendingWorkerDecision+`
				WHERE w.session_id=$1 AND w.permission='default' AND w.status='waiting_user' AND d.payload_json#>>'{card,description}' LIKE $2`, session, "%touch "+choice+"%").Scan(&worker, &qid) == nil
			})
			if !exists(ctx, a.db, `SELECT FROM notification_intents WHERE visible_session_id=$1 AND decisions<>'{}'`, session) {
				t.Fatal("missing pending-card reminder")
			}
			if _, err := os.Stat(filepath.Join(root, choice)); !os.IsNotExist(err) {
				t.Fatal("command executed before consent")
			}
			body := decisionInput(a.db, session, string(mustJSON(map[string]string{"worker_id": worker, "question_id": qid, "option_id": choice})))
			api.call(a.answerWorkerDecision, "POST", session, body, "", 200)
		}
	}
	want := "succeeded"
	if blocked || interactive {
		want = "failed"
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		if exists(ctx, a.db, `SELECT FROM workers WHERE node_id='E2' AND bot_id=$1 AND local_path=$2 AND status=$3`, bot, root, want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("native dispatch failed: %s", many(ctx, a.db, `SELECT node_id,status,left(log_summary,100) FROM workers`))
		}
		time.Sleep(30 * time.Millisecond)
	}
	if interactive {
		if _, err := os.Stat(filepath.Join(root, "allow")); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(root, "deny")); !os.IsNotExist(err) {
			t.Fatal("denied command executed")
		}
		return
	}
	queueEventually(t, func() bool {
		return exists(ctx, a.db, `SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='accepted by Core'`, session)
	})
	if blocked {
		// The CLI may finish before the dispatching turn commits.
		a.recoverDispatchTasks(ctx)
		if !exists(ctx, a.db, `SELECT FROM workers w JOIN items i ON i.id=w.task_id
			WHERE w.bot_id=$1 AND w.log_summary LIKE '%[execution_failed]%' AND i.status='blocked'
			AND NOT EXISTS (SELECT FROM task_events e WHERE e.task_id=i.id AND e.event_type='task.done')`, bot) {
			t.Fatal("blocked result did not settle correctly")
		}
	} else if _, e := os.Stat(filepath.Join(root, "started")); e != nil {
		t.Fatal(e)
	}
}
