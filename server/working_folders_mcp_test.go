package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func raceFolderAnswers(f *collaborationFixture, body input, other string) {
	f.t.Helper()
	statuses := make(chan int, 2)
	for _, choice := range []string{body.str("choice"), other} {
		body["choice"] = mustJSON(choice)
		r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(body)))).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		r.SetPathValue("id", f.origin)
		go func() {
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.answerWorkspaceActionHTTP)).ServeHTTP(w, r)
			statuses <- w.Code
		}()
	}
	first, second := <-statuses, <-statuses
	if min(first, second) != 200 || max(first, second) != 409 {
		f.t.Fatalf("grant race: %d / %d", first, second)
	}
	f.fact(`SELECT count(*) FROM task_cards WHERE reply_to_card_id=$1 AND status='pending' HAVING count(*)=1`, body.str("activity_id"))
}

func TestWorkingFolderGrantMCP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	f := newCollaborationFixture(t)
	a, p, ctx := f.a, f.p, f.ctx
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	home, state := filepath.Join(base, "home"), filepath.Join(base, "state")
	paths := []string{filepath.Join(home, "Desktop", "Project"), filepath.Join(home, "Documents")}
	for _, dir := range append(paths, state) {
		must(os.MkdirAll(dir, 0700))
	}
	must(os.WriteFile(filepath.Join(paths[0], "seed"), []byte("fixture"), 0600))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	}))
	defer srv.Close()
	peer := process.Command("go", "test", "-race", "../node-runner", "-run", "^TestHostPeer$", "-count=1", "-timeout=90s")
	peer.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "GOPROXY=off", "PAICO_SYNTHETIC_HOST=" + string(mustJSON(map[string]string{"URL": srv.URL, "User": p.UserID, "Root": home, "State": state}))}
	peer.Stdout, peer.Stderr = os.Stdout, os.Stderr
	must(peer.Start())
	defer func() {
		if n := a.hosts(ctx, a.db, p)["desk"]; n != nil && n.conn != nil {
			n.conn.ws.Close()
		} else {
			peer.Process.Kill()
		}
		if err := peer.Wait(); err != nil {
			t.Error(err)
		}
	}()
	for end := time.Now().Add(time.Minute); ; {
		if n := a.hosts(ctx, a.db, p)["desk"]; n != nil && n.project().Ready {
			break
		}
		if time.Now().After(end) {
			t.Fatal("desktop unavailable")
		}
		time.Sleep(30 * time.Millisecond)
	}
	f.fact(`SELECT FROM agent_nodes WHERE id='desk' AND metrics->>'user_home'=$1`, home)
	callback := httptest.NewServer(a.toolTestHandler())
	defer callback.Close()
	const query = "往我桌面 Project 写个测试文件"
	bridge := func(token string, turn protocol.TurnStartPayload, mode string) []byte {
		t.Helper()
		cmd := process.Command("node", "testdata/folder-grant.mjs")
		cmd.Env = []string{}
		cmd.Stdin = strings.NewReader(string(mustJSON(map[string]any{
			"callback": callback.URL, "token": token, "allowed_tools": turn.AllowedTools,
			"workspace_write_mode": mode, "root_origin": turn.Origin, "query": query,
		})))
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, choice := range []string{"cancel", "confirm"} {
		frame, next := f.startOwnerBridge(query)
		var start protocol.TurnStartPayload
		must(json.Unmarshal(frame.Payload, &start))
		var body input
		must(json.Unmarshal(bridge(f.sender, start, "direct"), &body))
		var proposal string
		must(a.db.QueryRow(`SELECT payload_json#>>'{card,workspace_action,proposal_id}' FROM decisions WHERE id=$1 AND task_id=$2 AND status='pending' AND target_id='desk' AND payload_json#>'{card,workspace_action,paths}'=$3::jsonb`, body.str("activity_id"), body.str("task_id"), string(mustJSON(paths))).Scan(&proposal))
		body["proposal_id"], body["expected_version"], body["choice"] = mustJSON(proposal), mustJSON(1), mustJSON(choice)
		f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND needs_you AND NOT EXISTS(SELECT FROM workers)
			AND NOT EXISTS(SELECT FROM agent_nodes WHERE id='desk' AND metrics ? 'working_folders')`, f.origin)
		raceFolderAnswers(f, body, choice)
		f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND NOT needs_you`, f.origin, frame.TurnID)
		if a.collaborationDispatcher().claim(ctx) != nil {
			t.Fatal("grant receipt preempted the owner turn")
		}
		text := "Confirm?"
		must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
		next(protocol.TurnCommitted)
		if choice == "cancel" {
			f.folderReceipt(body, "declined")
			if files, err := filepath.Glob(filepath.Join(state, "working-folders", "*.json")); err != nil || len(files) != 0 {
				t.Fatal("refusal persisted a grant")
			}
			continue
		}
		f.fact(`SELECT FROM agent_nodes WHERE id='desk' AND metrics->'working_folders'=$1::jsonb`, string(mustJSON(paths)))
		j := a.collaborationDispatcher().claim(ctx)
		if j == nil || j.Kind != "receipt" || j.Collaboration != body.str("activity_id") || j.Task != body.str("task_id") || j.Session != f.origin {
			t.Fatal("missing grant handoff")
		}
		wake, token, finish := a.startTestCard(t, j)
		if slices.Contains(wake.AllowedTools, "request_folder_grant") || !slices.Contains(wake.AllowedTools, "dispatch_worker") ||
			!strings.Contains(string(wake.Input), query) || !strings.Contains(string(wake.Input), paths[0]) {
			t.Fatal("wrong receipt context or tools")
		}
		bridge(token, wake, "continuation")
		queueEventually(t, func() bool {
			return exists(ctx, a.db, `SELECT FROM workers WHERE status IN ('succeeded','failed')`)
		})
		finish("Still waiting for device")
		f.fact(`SELECT WHERE NOT EXISTS (SELECT FROM session_messages WHERE session_id=$1 AND content='Still waiting for device')`, f.origin)
		receipt, _ := f.claim()
		f.fact(`SELECT FROM items WHERE id=$1 AND status='done'`, j.Task)
		f.fact(`SELECT FROM items WHERE id=$1 AND status='doing' AND id<>$2`, receipt.Task, j.Task)
		if receipt.Parent != j.ID || receipt.From != "device" || !a.collaborationDispatcher().saveOutcome(receipt, chatModelReply{Text: "Verified on device"}, nil) {
			t.Fatal("nested device result was not settled")
		}
		f.fact(`SELECT count(*) FROM session_messages WHERE session_id=$1 AND content='Verified on device' HAVING count(*)=1`, f.origin)
		f.fact(`SELECT FROM items WHERE id=$1 AND status='done'`, receipt.Task)
		// The standalone decision task closes on confirmation. The new work
		// must still link to that decision's receipt on the original session.
		f.fact(`SELECT FROM workers WHERE session_id=$1 AND node_id='desk' AND local_path=$2 AND status='succeeded' AND collaboration_id=$3`, f.origin, paths[0], j.ID)
		if b, err := os.ReadFile(filepath.Join(paths[0], "test.txt")); err != nil || string(b) != "fixture" {
			t.Fatal("missing authorized result", err)
		}
		other := filepath.Join(home, "Desktop", "Other")
		must(os.Mkdir(other, 0700))
		nextCard := f.folderCard("desk", []string{other})
		f.nextWorkspaceTurn()
		raceFolderAnswers(f, nextCard, "cancel")
	}
}
