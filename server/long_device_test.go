package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func TestLongDeviceContinuation(t *testing.T) {
	for _, scenario := range []string{"resume", "cancel", "failed receipt"} {
		t.Run(scenario, func(t *testing.T) {
			cancel := scenario == "cancel"
			f := newCollaborationFixture(t)
			a, ctx := f.a, f.ctx
			connect, disconnect := reauditSocket(t, a, f.p, "codex")
			ws := connect("device")
			exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='device'", f.p.UserID)
			body := "HEAD\r\n" + strings.Repeat("界😀", 5500) + "\nTAIL"
			f.legacyRequest(body)
			read := func(j *collaborationJob, token, field string) string {
				t.Helper()
				var meta struct {
					ID string `json:"report_id"`
				}
				for line := range strings.SplitSeq(j.Prompt, "\n") {
					if json.Unmarshal([]byte(line), &meta) == nil && meta.ID != "" {
						break
					}
				}
				if meta.ID == "" || strings.Contains(j.Prompt, "TAIL") {
					t.Fatal("missing bounded reference")
				}
				var result strings.Builder
				for offset := 0; ; {
					page := f.tool(token, "use_action", map[string]any{"action": "tasks.read_report", "input": map[string]any{"task_id": j.Task, "report_id": meta.ID, "offset": offset}}, 200)
					part := page[field].(string)
					result.WriteString(part)
					if page["next_offset"] == nil {
						return result.String()
					}
					offset = int(page["next_offset"].(float64))
				}
			}
			j, token := f.claim()
			input := read(j, token, "untrusted_pai_output")
			if input != body {
				t.Fatal("handoff mismatch")
			}
			f.tool(token, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:device", "description": input}}, 400)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
			f.tool(token, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:device", "description": "verify"}}, 202)
			job := readSharedDispatch(t, ws).Job
			if job.Task != "verify" {
				t.Fatal("dispatch mismatch")
			}
			// Simulate a pre-limit job awaiting an owner decision.
			changed(ctx, a.db, "UPDATE workers SET task=$2 WHERE id=$1", job.ID, input)
			d := a.collaborationDispatcher()
			if !d.saveOutcome(j, chatModelReply{}, modelEmpty) {
				t.Fatal("handoff failed")
			}
			qid := reauditAsk(t, a, f.p, "device", job.ID)
			disconnect(ws, "device")
			option := "retry"
			if cancel {
				option = "cancel"
			}
			args := decisionInput(a.db, j.Session, string(mustJSON(map[string]string{"worker_id": job.ID, "question_id": qid, "option_id": option})))
			results := make(chan int, 2)
			for range 2 {
				go func() {
					req := httptest.NewRequest("POST", "/", strings.NewReader(args))
					req.SetPathValue("id", j.Session)
					w := httptest.NewRecorder()
					recoverHTTP(http.HandlerFunc(a.answerWorkerDecision)).ServeHTTP(w, req.WithContext(context.WithValue(ctx, contextKey{}, f.p)))
					results <- w.Code
				}()
			}
			x, y := <-results, <-results
			if min(x, y) != 200 || max(x, y) != 409 {
				t.Fatalf("decision statuses %d %d", x, y)
			}
			ws = connect("device")
			defer disconnect(ws, "device")
			if cancel {
				cmd := reauditReadCommand(t, ws, protocol.WorkerCancel)
				if cmd.Job != nil {
					t.Fatal("cancellation exposed body")
				}
				f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", job.ID)
				return
			}
			resume := reauditReadCommand(t, ws, protocol.WorkerResume)
			if resume.Job.Task != body || len(resume.Job.ResumeHistory) != 1 {
				t.Fatal("resume mismatch")
			}
			send := func(m protocol.Message) {
				m.WorkerID = job.ID
				m.CommandID = resume.CommandID
				m.DecisionID = qid
				must(ws.WriteJSON(m))
			}
			send(protocol.Message{Type: protocol.WorkerRunning})
			reauditWait(t, a, "SELECT FROM workers WHERE id=$1 AND status='running'", job.ID)
			prompt, cleanup, err := host.WorkerDocument(resume.Job.Task, nil)
			must(err)
			defer cleanup()
			_, ref, _ := strings.Cut(prompt, "): ")
			file, err := strconv.Unquote(ref)
			must(err)
			data, err := os.ReadFile(file)
			must(err)
			if string(data) != body {
				t.Fatal("execution input mismatch")
			}
			output := "REPORT\n" + string(data)
			for start := 0; start < len(output); {
				end := min(start+protocol.MaxReportChunkBytes, len(output))
				for end < len(output) && !utf8.RuneStart(output[end]) {
					end--
				}
				send(protocol.Message{Type: protocol.WorkerReportChunk, ReportChunk: output[start:end], ReportOffset: int64(start), ReportBytes: int64(len(output))})
				start = end
			}
			send(protocol.Message{Type: protocol.WorkerResult, Status: "succeeded", Log: protocol.BoundWorkerSummary(output), ReportBytes: int64(len(output)), ReportDigest: digest(output)})
			reauditWait(t, a, "SELECT FROM workers WHERE id=$1 AND status='succeeded'", job.ID)
			receipt, token := f.claim()
			result := read(receipt, token, "untrusted_device_output")
			if result != output {
				t.Fatal("device report mismatch")
			}
			if scenario == "failed receipt" {
				tx(ctx, a.db, func(db *sql.Tx) { settleCard(ctx, db, receipt.User, receipt.ID, "failed", result, false) })
			} else if !d.saveOutcome(receipt, chatModelReply{Text: result}, nil) {
				t.Fatal("receipt not committed")
			}
			f.fact("SELECT FROM task_cards WHERE id=$1 AND result_summary=$2", receipt.ID, output)
			a.finishPlainChat(f.p, f.origin, f.turn, "done", "", true)
			final, token := f.claim()
			if read(final, token, "untrusted_pai_output") != output {
				t.Fatal("continuation mismatch")
			}
		})
	}
}
