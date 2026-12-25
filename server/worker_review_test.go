package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestAudit866ApplyCASOwner(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "lost-ack"}[lost], func(t *testing.T) {
			f, _, token := overviewFixture(t)
			a, p, ctx := f.a, f.p, f.ctx
			ws, n := connectProgressFixture(t, f, "reviews", true)
			connectProgressFixture(t, f, "old-reviews", false)
			exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex',metrics=coalesce(metrics,'{}')||'{"working_folders":["/fixture"]}' WHERE user_id=$1 AND id IN ('reviews','old-reviews')`, p.UserID)
			args := map[string]any{"node_id": "old-reviews", "task": "change", "local_path": "/fixture", "delivery_mode": "review_only"}
			f.tool(token, "run_on_node", args, 409)
			args["node_id"] = "reviews"
			f.tool(token, "run_on_node", args, 202)
			job := readSharedDispatch(t, ws).Job
			if job.DeliveryMode != "review_only" || job.TaskEpoch != 1 {
				t.Fatal("missing delivery fence")
			}
			pin := protocol.WorkspaceReview{ID: job.ID, Epoch: 1, Version: digest("package"), Baseline: digest("base"), ExpiresAt: time.Now().Add(time.Hour).Unix(), Changes: []protocol.WorkspaceChange{{Path: "out", After: &protocol.WorkspaceEntry{Mode: 0644, SHA256: digest("file")}}}}
			must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: job.ID, Status: "succeeded", Log: "ready", Payload: mustJSON(map[string]any{"isolation_mode": "apfs_cow", "review": pin})}))
			reauditWait(t, a, "SELECT FROM task_events WHERE activity_id=$1 AND event_type='review.ready'", job.ID)
			request := func(action, version string, epoch int64, expected int) {
				t.Helper()
				body := mustJSON(map[string]any{"action": action, "version": version, "epoch": epoch})
				req := httptest.NewRequest("POST", "/", bytes.NewReader(body))
				req.SetPathValue("id", job.ID)
				w := httptest.NewRecorder()
				recoverHTTP(http.HandlerFunc(a.workerReview)).ServeHTTP(w, req.WithContext(context.WithValue(ctx, contextKey{}, p)))
				if w.Code != expected || action == "inspect" && expected == 200 && !strings.Contains(w.Body.String(), pin.Version) {
					t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
				}
			}
			request("apply", digest("wrong"), 1, 409)
			request("apply", pin.Version, 2, 409)
			done := make(chan error, 1)
			go func() {
				for _, action := range []string{"inspect", "apply"} {
					var m protocol.Message
					if err := ws.ReadJSON(&m); err != nil {
						done <- err
						return
					}
					var got protocol.WorkspaceReview
					if m.Type != protocol.ReviewRequest || m.ConnectionID != n.generation || m.Status != action || m.UserID != p.UserID || m.WorkerID != job.ID || json.Unmarshal(m.Payload, &got) != nil || got.Version != pin.Version {
						done <- http.ErrNotSupported
						return
					}
					reply := protocol.Message{Type: protocol.ReviewResult, WorkerID: job.ID, RequestID: m.RequestID, Status: action, Payload: mustJSON(pin)}
					if lost && action == "apply" {
						reply.Error = "already_applied"
						reply.Payload = nil
						reply.Status = ""
					}
					if err := ws.WriteJSON(reply); err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			request("inspect", "", 0, 200)
			request("apply", pin.Version, 1, map[bool]int{true: 409, false: 200}[lost])
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			request("apply", pin.Version, 1, 409)
			if r := f.tool(token, "list_tasks", map[string]any{"overview": true}, 200); r["reviews"] != float64(0) {
				t.Fatal(r)
			}
		})
	}
}
