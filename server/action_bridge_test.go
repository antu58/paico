package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	osExec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the real loopback bridge and a disposable PG-backed Core, not a mock
// accepting any action. The child receives only the test lease on stdin.
func TestActionBridgeReplay(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	f, dir, mid := personalFixture(t)
	c := f.a.calls[f.sender]
	c.SourceMessageID = mid
	f.a.calls[f.sender] = c
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, f.bots[0])
	must(os.MkdirAll(filepath.Join(dir, "memory"), 0700))
	must(os.WriteFile(filepath.Join(dir, "memory", "notes.md"), []byte("fixture"), 0600))
	server := httptest.NewServer(f.a.handler())
	defer server.Close()
	node, err := osExec.LookPath("node")
	if err != nil {
		t.Skip("Node required for cross-runtime replay")
	}
	cmd := osExec.Command(node, "testdata/action-replay.mjs")
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(string(mustJSON(map[string]string{"callback": server.URL, "token": f.sender, "project": f.code})))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bridge: %v %s", err, out)
	}
	f.fact(`SELECT FROM task_cards WHERE user_id=$1 AND to_kind='pai'`, f.p.UserID)
}

func TestMemoryIndexBoundedPages(t *testing.T) {
	f, dir, _ := personalFixture(t)
	must(os.MkdirAll(filepath.Join(dir, "memory"), 0700))
	for n := 0; n < 43; n++ {
		must(os.WriteFile(filepath.Join(dir, "memory", fmt.Sprintf("notes-%d.md", n)), []byte(strings.Repeat("索引", 100)), 0600))
	}
	seen := map[string]bool{}
	for offset := 0; ; {
		result := f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": map[string]any{"op": "find", "offset": offset}}, 200)
		rows := result["topics"].([]any)
		if len(rows) > 20 || len(mustJSON(result)) > 32768 {
			t.Fatal("unbounded index")
		}
		for _, row := range rows {
			key := row.(map[string]any)["topic"].(string)
			if seen[key] {
				t.Fatal("duplicate topic")
			}
			seen[key] = true
		}
		if result["next_offset"] == nil {
			break
		}
		offset = int(result["next_offset"].(float64))
	}
	if len(seen) != 43 {
		t.Fatal("lost topics")
	}
	page := f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": map[string]any{"op": "find", "offset": 20}}, 200)
	if page["next_offset"] != float64(40) || len(page["topics"].([]any)) != 20 {
		t.Fatal("missing directory continuation")
	}
	managed := projectMemoryStart + strings.Repeat("受管资料", 15000) + "\n" + projectMemoryEnd
	must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(managed), 0600))
	var content strings.Builder
	for offset := 0; ; {
		result := f.tool(f.sender, "read_memory_index", map[string]any{"content_offset": offset, "offset": 43}, 200)
		body := result["content"].(string)
		if len([]rune(body)) > 32768 || len(result["topics"].([]any)) != 0 {
			t.Fatal("unbounded content or duplicate preview")
		}
		content.WriteString(body)
		if result["next_content_offset"] == nil {
			break
		}
		offset = int(result["next_content_offset"].(float64))
	}
	if content.Len() != 0 || memoryContents(t, filepath.Join(dir, "MEMORY.md")) != managed {
		t.Fatal("legacy block projected or rewritten")
	}
}

func TestCodexApprovalBoundOnce(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, f.bots[0])
	token := f.sender
	c := f.a.calls[token]
	c.ChatEngine = "codex"
	f.a.calls[token] = c
	const action = "projects.update"
	envelope := func(alias string) string {
		return string(mustJSON(map[string]any{"action": action, "input": map[string]string{"code": f.code, "context_note": alias}}))
	}
	item := digest("item")
	req := string(mustJSON(map[string]any{"operation": "tool", "target": "skiff", "action": action, "args_digest": digest(envelope("A & B")), "item_digest": item, "timeout_seconds": 5}))
	post := func(path, body, approval, item string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		if approval != "" {
			r.Header.Set("X-Skiff-Approval", approval)
			r.Header.Set("X-Skiff-Item", item)
		}
		w := httptest.NewRecorder()
		f.a.handler().ServeHTTP(w, r)
		return w
	}
	const route = "/internal/v1/approvals"
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post(route, req, "", "") }()
	reauditWait(t, f.a, "SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2", f.origin, item)
	var activity, task, approval string
	must(f.a.db.QueryRow(`SELECT id,question_card->>'task_id',question_card->>'approval_id' FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2 AND question_card::text NOT LIKE '%A & B%'`, f.origin, item).Scan(&activity, &task, &approval))
	if out := post(route, req, "", ""); out.Code != 409 {
		t.Fatal("repeated item", out.Code)
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"}))))
	r.SetPathValue("id", f.origin)
	r.SetPathValue("approval", approval)
	f.a.answerApproval(httptest.NewRecorder(), r.WithContext(context.WithValue(r.Context(), contextKey{}, f.p)))
	select {
	case out := <-done:
		var reply map[string]string
		must(json.Unmarshal(out.Body.Bytes(), &reply))
		if reply["status"] != "allowed" {
			t.Fatal(reply)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("no approval")
	}
	call := func(name, approval, item string, want int) {
		t.Helper()
		if out := post("/internal/tools/use_action", envelope(name), approval, item); out.Code != want {
			t.Fatal(out.Code, out.Body)
		}
	}
	call("A & B", "", "", 403)
	call("different", approval, item, 403)
	call("A & B", approval, digest("other"), 403)
	call("A & B", approval, item, 200)
	call("A & B", approval, item, 403)
	f.nextWorkspaceTurn()
	token = f.sender
	call("A & B", approval, item, 403)
}
