package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func TestAsyncDeviceReport(t *testing.T) {
	for _, kind := range []string{"short", "attachment", "inline", "failed"} {
		t.Run(kind, func(t *testing.T) {
			long := kind != "short"
			status := "succeeded"
			if kind == "failed" {
				status = "failed"
			}
			f, _, mid := personalFixture(t)
			ctx, a, user := f.ctx, f.a, f.p.UserID
			call := a.calls[f.sender]
			call.SourceMessageID = mid
			a.calls[f.sender] = call
			if a.nodes == nil {
				a.nodes = map[string]*nodeConn{}
			}
			connect, disconnect := reauditSocket(t, a, f.p, "codex")
			ws := connect("device")
			defer disconnect(ws, "device")
			exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='device'", user)
			exec(ctx, a.db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'device',$2,'codex','Codex',true,true)
   ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true`, user, id())
			ack := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:device", "description": "Check release"}}, 202)
			job := readSharedDispatch(t, ws).Job
			if ack["activity"] != job.ID || ack["accepted"] != true || ack["automatic_receipt"] != true || ack["status"] != "queued" || ack["task_code"] == nil || ack["device"] != "device" || !strings.Contains(ack["handoff"].(string), "new turn") {
				t.Fatal(ack)
			}
			send := func(m protocol.Message) { m.WorkerID = job.ID; must(ws.WriteJSON(m)) }
			send(protocol.Message{Type: protocol.WorkerRunning})
			reauditWait(t, a, "SELECT FROM workers WHERE id=$1 AND status='running'", job.ID)
			summary := strings.Repeat("a", 1399) + "\nshort conclusion"
			report := ""
			if long {
				summary = protocol.BoundWorkerSummary(strings.Repeat("A", 1800))
				// The second marker straddles the 32 KiB frame boundary at SECRET:|e.
				const mask = "[REDACTED_SECRET:e2e-demo-token]"
				report = strings.Repeat("A", 1800) + "\n" + mask + "\n"
				report += strings.Repeat("x", protocol.MaxReportChunkBytes-len(report)-len("[REDACTED_SECRET:"))
				report += mask + "\n" + strings.Repeat("Review ✓\n", 26000) + mask + "\nend of document"
				if kind == "inline" || kind == "failed" {
					report = "### Evidence\n" + strings.Repeat("| cell |\n", 300) + "middle evidence\n" + strings.Repeat("end", 300)
					summary = protocol.BoundWorkerSummary(report)
				}
				for pos := 0; pos < len(report); {
					end := min(pos+protocol.MaxReportChunkBytes, len(report))
					if kind == "attachment" {
						for _, split := range []int{len(report) - 12, len(report) - 8} {
							if pos < split {
								end = min(end, split)
							}
						}
					}
					for end < len(report) && !utf8.RuneStart(report[end]) {
						end--
					}
					send(protocol.Message{Type: protocol.WorkerReportChunk, ReportChunk: report[pos:end], ReportOffset: int64(pos), ReportBytes: int64(len(report))})
					pos = end
				}
			} else {
				// A Core restart retains the accepted job inside its reconciliation lease.
				a.recoverChatTurns(ctx)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='running'", job.ID)
			}
			send(protocol.Message{Type: protocol.WorkerResult, Status: status, Log: summary, ReportBytes: int64(len(report)), ReportDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(report)))})
			reauditWait(t, a, "SELECT FROM workers WHERE id=$1 AND status=$2", job.ID, status)
			if long {
				// A fast completion observed from tasks.list cannot consume this turn's handoff.
				f.tool(f.sender, "use_action", map[string]any{"action": "tasks.list", "input": map[string]string{"task_id": job.TaskID}}, 200)
				// Simulate the original Core exiting after the tool response but
				// before its model can commit any visible text.
				a.recoverChatTurns(ctx)
				a.recoverCollaborationTurns(ctx)
				drainDomainEvents(ctx, a)
			}
			// A settled dispatch already has its receipt on recovery. Only a
			// restart during execution needs the temporary handoff message.
			f.fact("SELECT FROM session_messages WHERE id=$1 AND status='sent' AND error='' AND EXISTS(SELECT FROM session_messages WHERE reply_to_message_id=$1 AND status='sent' AND content<>'' AND queue_input ? 'device_handoff')=$2", mid, !long)
			f.fact("SELECT FROM task_cards WHERE kind='receipt' AND reply_to_card_id=$1 AND status='pending' HAVING count(*)=1", job.ID)
			if len(report) > 0 {
				f.fact("SELECT FROM task_reports WHERE worker_id=$1 AND received_bytes=$2", job.ID, len(report))
			} else {
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_reports WHERE worker_id=$1)", job.ID)
			}
			wake, token := f.claim()
			if wake.WorkerID != job.ID || (status == "succeeded" && wake.Body != summary) || strings.Contains(wake.Prompt, "end of document") {
				t.Fatal("receipt lost summary or embedded complete report")
			}
			if !long {
				if strings.Contains(wake.Prompt, "report_id") {
					t.Fatal("short output repeated")
				}
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_reports WHERE worker_id=$1)", job.ID)
				return
			}
			var meta struct {
				ID        string `json:"report_id"`
				Task      string `json:"task"`
				Chars     int    `json:"report_chars"`
				Bytes     int    `json:"report_bytes"`
				Available bool   `json:"report_available"`
			}
			must(json.Unmarshal([]byte(strings.SplitN(wake.Prompt, "\n", 2)[0]), &meta))
			if !meta.Available || meta.ID == "" || meta.Bytes != len(report) || meta.Chars != utf8.RuneCountInString(report) {
				t.Fatalf("wrong metadata: %+v", meta)
			}
			f.fact("SELECT FROM ("+chatCardProjection+") c WHERE id=$1 AND description='' AND output_report_id=$2 AND result_summary IS NULL", wake.ID, meta.ID)
			if kind == "failed" {
				if !strings.Contains(wake.Prompt, `"code":"execution_failed"`) || strings.Contains(wake.Prompt, "middle evidence") || strings.Contains(wake.Body, "Evidence") {
					t.Fatal("failed report must stay addressable without replacing the concise failure receipt")
				}
				return
			}
			if kind == "inline" {
				var output map[string]string
				must(json.Unmarshal([]byte(strings.SplitN(wake.Prompt, "\n", 2)[1]), &output))
				if output["untrusted_device_output"] != report || strings.Contains(summary, "middle evidence") {
					t.Fatal("bounded report not delivered to the receiving Pai")
				}
				return
			}
			c := a.calls[token]
			c.Collaboration = true
			c.Scheduled = true
			tx(ctx, a.db, func(t *sql.Tx) { admitWorkspaceOrigin(ctx, t, &c) })
			c.issueTools(map[string]any{})
			a.calls[token] = c
			page := func(tok, task string, offset int, status int) map[string]any {
				return f.tool(tok, "use_action", map[string]any{"action": "tasks.read_report", "input": map[string]any{"task_code": task, "report_id": meta.ID, "offset": offset}}, status)
			}
			page(token, "T-9999999", 0, 404)
			page(token, meta.Task, -1, 400)
			page(token, meta.Task, meta.Chars+1, 400)
			hit := f.tool(token, "use_action", map[string]any{"action": "tasks.read_report", "input": map[string]any{"task_code": meta.Task, "report_id": meta.ID, "offset": meta.Chars - 30, "query": "end of document"}}, 200)
			if hit["match_offset"] == nil || int(hit["match_offset"].(float64)) != meta.Chars-len("end of document") {
				t.Fatal("lookup failed")
			}
			other := a.createChatSession(ctx, a.db, f.p, f.bots[0], "Other")
			turn := id()
			exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", other, turn)
			page(f.cap(f.p, f.bots[0], other, turn), meta.Task, 0, 404)
			// Explicit handoff only: the other Pai cannot borrow another
			// session's access, and loses the read when this claim ends.
			f.send(token, f.bots[1], map[string]any{"attachments": []string{meta.ID}, "expect_reply": false}, 202)
			receiving, reader := f.claim()
			page(reader, meta.Task, 0, 200)
			page(reader, "T-9999999", 0, 404)
			a.collaborationDispatcher().saveOutcome(receiving, chatModelReply{Text: "Read"}, nil)
			nextTurn := id()
			exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", receiving.Session, nextTurn)
			page(f.cap(f.p, receiving.Bot, receiving.Session, nextTurn), meta.Task, 0, 404)
			var read strings.Builder
			offset := 0
			for {
				out := page(token, meta.Task, offset, 200)
				data := out["untrusted_device_output"].(string)
				if len(data) > 16<<10 || len(data) == 0 {
					t.Fatal("unbounded or empty page")
				}
				read.WriteString(data)
				if out["next_offset"] == nil {
					break
				}
				next := int(out["next_offset"].(float64))
				if next != offset+utf8.RuneCountInString(data) {
					t.Fatal("invalid cursor")
				}
				offset = next
			}
			if read.String() != report {
				t.Fatal("paged report differs")
			}
			request := httptest.NewRequest("GET", "/api/v1/workspace", nil)
			response := httptest.NewRecorder()
			a.workspaceSnapshot(response, request.WithContext(context.WithValue(ctx, contextKey{}, f.p)))
			if response.Code != 200 || strings.Contains(response.Body.String(), "end of document") || !strings.Contains(response.Body.String(), meta.ID) {
				t.Fatal("snapshot must carry the report handle but not the body")
			}
			// Reporting commits exactly once. Device removal does not own the report.
			a.collaborationDispatcher().saveOutcome(wake, chatModelReply{Text: "Release checked."}, nil)
			f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
			drainDomainEvents(ctx, a)
			drainDomainEvents(ctx, a)
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='Release checked.' HAVING count(*)=1", f.origin)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1)", job.ID)
			exec(ctx, a.db, "DELETE FROM workers WHERE user_id=$1 AND id=$2", user, job.ID)
			f.fact("SELECT FROM task_reports WHERE report_id=$1 AND connection_id IS NULL", meta.ID)
			exec(ctx, a.db, "DELETE FROM items WHERE user_id=$1 AND id=$2", user, job.TaskID)
			f.fact("SELECT FROM task_report_releases WHERE report_id=$1 AND released_bytes=$2", meta.ID, len(report))
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_report_chunks WHERE report_id=$1)", meta.ID)
		})
	}
}

func TestReportRedactionMarkers(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user := f.a, f.ctx, f.p.UserID
	task := f.tool(f.sender, "create_task", map[string]any{"title": "Report markers"}, 201)["id"].(string)
	generation := id()
	exec(ctx, a.db, "UPDATE agent_nodes SET online=true,connection_id=$2 WHERE user_id=$1 AND id='desk'", user, generation)
	const mask = "[REDACTED_SECRET:e2e-demo-token]"
	for _, tc := range []struct {
		name, body string
		clean      bool
	}{
		{"original size", strings.Repeat("a", 10359-2*len(mask)) + mask + mask, true},
		{"max handle", "[REDACTED_SECRET:Z" + strings.Repeat("_.-", 21) + "]", true},
		{"before", "secret:realvalue123" + mask, false},
		{"after", mask + "secret:realvalue123", false},
		{"case insensitive", mask + "SECRET=xyz", false},
		{"token boundary", "text" + mask + "sk-" + strings.Repeat("a", 16), false},
		{"unclosed", mask + "[REDACTED_SECRET:foo", false},
		{"missing value", "[REDACTED_SECRET:", false},
		{"nested", "[REDACTED_SECRET:" + mask + "]", false},
		{"space", "[REDACTED_SECRET:bad value]", false},
		{"leading punctuation", "[REDACTED_SECRET:-bad]", false},
		{"too long", "[REDACTED_SECRET:" + strings.Repeat("a", 65) + "]", false},
		{"wrong case", "[redacted_secret:foo]", false},
		{"split secret", strings.Repeat("x", protocol.MaxReportChunkBytes-len(mask)-3) + mask + "secret:abc", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
			u := make(reportUploads)
			defer u.close()
			m := protocol.Message{WorkerID: worker, ReportBytes: int64(len(tc.body)), ReportDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(tc.body)))}
			for pos := 0; pos < len(tc.body); pos += protocol.MaxReportChunkBytes {
				m.ReportOffset = int64(pos)
				m.ReportChunk = tc.body[pos:min(pos+protocol.MaxReportChunkBytes, len(tc.body))]
				u.accept(ctx, a, user, "desk", generation, m)
			}
			if u[worker] == nil || u[worker].next != m.ReportBytes {
				t.Fatal("report did not reach verifier in full")
			}
			if u.finish(m) != tc.clean {
				t.Fatalf("expected clean=%t", tc.clean)
			}
		})
	}
}

func TestReportFencingAndReservation(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user := f.a, f.ctx, f.p.UserID
	task := f.tool(f.sender, "create_task", map[string]any{"title": "Report checks"}, 201)["id"].(string)
	worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	generation := id()
	exec(ctx, a.db, "UPDATE agent_nodes SET online=true,connection_id=$2 WHERE user_id=$1 AND id='desk'", user, generation)
	u := make(reportUploads)
	defer u.close()
	body := "pass" + "word=" + strings.Repeat("x", 80)
	first := protocol.Message{WorkerID: worker, ReportBytes: int64(len(body)), ReportChunk: body[:4]}
	u.accept(ctx, a, user, "desk", id(), first)
	if len(u) != 0 {
		t.Fatal("stale generation admitted")
	}
	stale := first
	stale.DecisionID = id()
	u.accept(ctx, a, user, "desk", generation, stale)
	if len(u) != 0 {
		t.Fatal("wrong attempt reserved report bytes")
	}
	u.accept(ctx, a, user, "desk", generation, first)
	u.accept(ctx, a, user, "desk", generation, first)
	f.fact("SELECT FROM task_reports WHERE worker_id=$1 AND reserved_bytes=$2 AND received_bytes=4", worker, len(body))
	last := first
	last.ReportOffset = 4
	last.ReportChunk = body[4:]
	u.accept(ctx, a, user, "desk", generation, last)
	last.ReportDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	if u.finish(last) {
		t.Fatal("split secret published")
	}
	f.fact("SELECT FROM task_reports WHERE worker_id=$1 AND received_bytes=reserved_bytes AND connection_id IS NOT NULL", worker)
	exec(ctx, a.db, "UPDATE workers SET status='canceled' WHERE id=$1", worker)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_reports WHERE worker_id=$1)", worker)
	other := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	exec(ctx, a.db, "UPDATE items SET status='done' WHERE user_id=$1 AND id=$2", user, task)
	exec(ctx, a.db, "UPDATE items SET status='doing',epoch=epoch+1 WHERE user_id=$1 AND id=$2", user, task)
	first.WorkerID = other
	u.accept(ctx, a, user, "desk", generation, first)
	if len(u) != 0 {
		t.Fatal("old epoch admitted")
	}
}

// New cards must stay short, but older stored requests still have to page
// through the original read-only report path.
func (f *collaborationFixture) legacyRequest(body string) {
	f.t.Helper()
	f.send(f.sender, f.bots[1], map[string]any{"body": body}, 400)
	ctx, user := f.ctx, f.p.UserID
	tx(ctx, f.a.db, func(t *sql.Tx) {
		key, message := id(), id()
		task := f.a.insertTask(ctx, t, user, f.bots[0], f.origin, "doing", input{"title": mustJSON("legacy")})
		target := f.a.collaborationTarget(ctx, t, f.a.calls[f.sender], f.bots[1])
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',''),($3,$4,'assistant','')", message, f.origin, key, target)
		exec(ctx, t, `INSERT INTO task_cards(user_id,id,root_id,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,task_id,description)
		 VALUES($1,$2,$2,$3,$4,$5,$6,$7,$8,$9)`, user, key, f.bots[0], f.origin, message, f.bots[1], target, task, body)
	})
}

func TestLongPaiReport(t *testing.T) {
	f := newCollaborationFixture(t)
	body := "HEAD\n" + strings.Repeat("界", 6000) + "\r\nMID\n" + strings.Repeat("😀", 5000) + "\nTAIL"
	f.legacyRequest(body)
	var previous string
	for _, expected := range []string{body, body + "-reply"} {
		j, token := f.claim()
		if strings.Contains(j.Prompt, "TAIL") || !strings.Contains(j.Prompt, "tasks.read_report") {
			t.Fatal("missing bounded report reference")
		}
		var ref struct {
			ID     string `json:"report_id"`
			Digest string `json:"digest"`
			Size   int    `json:"report_bytes"`
		}
		lines := strings.Split(j.Prompt, "\n")
		must(json.Unmarshal([]byte(lines[len(lines)-1]), &ref))
		if ref.ID == "" || ref.Digest != digest(expected) || ref.Size != len(expected) {
			t.Fatal("reference mismatch")
		}
		read := func(task, key string, offset, status int) map[string]any {
			return f.tool(token, "use_action", map[string]any{"action": "tasks.read_report", "input": map[string]any{"task_id": task, "report_id": key, "offset": offset}}, status)
		}
		read(id(), ref.ID, 0, 404)
		read(j.Task, ref.ID+"0", 0, 404)
		if previous != "" {
			read(j.Task, previous, 0, 404)
		}
		var assembled strings.Builder
		for offset := 0; ; {
			page := read(j.Task, ref.ID, offset, 200)
			part, _ := page["untrusted_pai_output"].(string)
			if len(part) == 0 || len(part) > 16<<10 {
				t.Fatal("invalid page")
			}
			assembled.WriteString(part)
			if page["next_offset"] == nil {
				break
			}
			offset += utf8.RuneCountInString(part)
			if int(page["next_offset"].(float64)) != offset {
				t.Fatal("invalid offset")
			}
		}
		if assembled.String() != expected {
			t.Fatal("lost report bytes")
		}
		previous = ref.ID
		if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: body + "-reply"}, nil) {
			t.Fatal("receipt not committed")
		}
		if j.Kind == "request" {
			f.a.finishPlainChat(f.p, f.origin, f.turn, "done", "", true)
		}
	}
}
