package main

import (
	"context"
	"strings"
	"testing"

	"github.com/antu58/skiff/packages/protocol"
)

// Uses the same source-built runtime and fuel endpoint as TestPiProjectToolsRPC.
// Only the upstream LLM and the remote device are deterministic test doubles.
func testProjectActiveTaskRoutingRPC(t *testing.T, ctx context.Context, a *app, p actor, bot, reviewer string) {
	const node = "glossary-device"
	connect, disconnect := reauditSocket(t, a, p, "pi")
	ws := connect(node)
	defer disconnect(ws, node)
	exec(ctx, a.db, `INSERT INTO project_bots(user_id,project_id,bot_id)
		SELECT user_id,id,$2 FROM projects WHERE user_id=$1 AND code='P-001' ON CONFLICT DO NOTHING`, p.UserID, reviewer)
	original := a.createChatSession(ctx, a.db, p, bot, "Glossary editing")
	api := foregroundTestAPI{t, a, p, bot, original}
	create := map[string]any{"name": "project_tasks", "args": map[string]string{"action": "create", "project_code": "P-001", "title": "Glossary review", "description": "Original glossary evidence"}}
	if reply := api.send("SKIFF_TEST_TOOL "+string(mustJSON(create)), "queue", nil, 200); !strings.Contains(reply["text"].(string), "HTTP 201") {
		t.Fatalf("create through Pi: %v", reply)
	}
	var task string
	must(a.db.QueryRow("SELECT id FROM items WHERE user_id=$1 AND session_id=$2 AND title='Glossary review'", p.UserID, original).Scan(&task))
	request := map[string]any{"name": "device_tasks", "args": map[string]string{"action": "dispatch",
		"task": "Original glossary evidence: check terminology", "project_code": "P-001", "node_id": node,
		"task_title": "Glossary review", "task_description": "Check terminology and examples", "task_id": task,
	}}
	reply := api.send("SKIFF_TEST_TOOL "+string(mustJSON(request)), "queue", nil, 200)
	if !strings.Contains(reply["text"].(string), "HTTP 202") {
		t.Fatalf("device dispatch through Pi failed: %v", reply["text"])
	}
	dispatch := readSharedDispatch(t, ws)
	if dispatch.Job == nil || dispatch.Job.ProjectID == "" || dispatch.Job.NodeID != node || dispatch.Job.TaskID != task {
		t.Fatalf("missing project-bound device delivery: %+v", dispatch)
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: dispatch.Job.ID}))
	reauditWait(t, a, "SELECT 1 FROM workers WHERE id=$1 AND status='running'", dispatch.Job.ID)
	exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", dispatch.Job.ID)
	// Advance the actual receipt turn, then target the still-active task in the gap.
	drainDomainEvents(ctx, a)
	receiptJob := a.collaborationDispatcher().claim(ctx)
	if receiptJob == nil || receiptJob.Kind != "worker_receipt" || receiptJob.Session != original {
		t.Fatalf("missing worker receipt: %+v", receiptJob)
	}
	a.collaborationDispatcher().runJob(ctx, receiptJob)
	if !exists(ctx, a.db, "SELECT 1 FROM items WHERE id=$1 AND status='doing'", task) {
		t.Fatal("worker closed parent task")
	}

	im := &imFixture{a: a, p: p, bot: bot, ctx: ctx, t: t}
	event, source := im.submit(im.external("feishu", "p2p"), "RPC forward the glossary correction")
	if !a.imDispatcher().workModel(ctx) || !exists(ctx, a.db, `SELECT 1 FROM connector_inbox
		WHERE session_id=$1 AND external_message_id=$2 AND state='reply' AND reply_text=$3`, source, event.MessageID, "已同步至 P-001 的术语表任务会话。") {
		t.Fatalf("Feishu received no confirmation after Pi called the forwarding tool: %s", many(ctx, a.db,
			"SELECT state,reply_text FROM connector_inbox WHERE session_id=$1", source))
	}
	fwd := a.foregroundDispatcher().claim(ctx)
	if fwd == nil || fwd.session != original || !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE id=$1
		AND queue_input->'source'->>'channel'='feishu' AND queue_input->'source'->>'session_id'=$2`, fwd.messageID, source) {
		t.Fatal("Feishu update did not reach the original task conversation")
	}
	a.runBackgroundForeground(ctx, fwd)
	if !exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND content=$3", original, fwd.turn, "已把术语更正加入本轮校对。") {
		t.Fatalf("original Pi session did not process the forwarded request: %s", many(ctx, a.db,
			"SELECT role,status,content FROM session_messages WHERE session_id=$1 AND turn_id=$2", original, fwd.turn))
	}
	reviewSession := a.createChatSession(ctx, a.db, p, reviewer, "Request review")
	fromReviewer := foregroundTestAPI{t, a, p, reviewer, reviewSession}
	reviewReply := fromReviewer.send("RPC ask the glossary editor for a review", "queue", nil, 200)
	if reviewReply["text"] != "已同步至 P-001 的术语表任务会话。" {
		t.Fatalf("reviewer did not submit targeted collaboration: %v", reviewReply["text"])
	}
	dispatcher := a.collaborationDispatcher()
	work := dispatcher.claim(ctx)
	if work == nil || work.Kind != "request" || work.Session != original {
		t.Fatalf("collaboration dispatched to unexpected conversation: %+v", work)
	}
	dispatcher.runJob(ctx, work)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_collaborations WHERE id=$1 AND target_session_id=$2 AND status='completed' AND result_summary=$3", work.Collaboration, original, "已核对术语表例句。") {
		t.Fatalf("target Pi session did not finish the review: %s", many(ctx, a.db,
			"SELECT status,result_summary,error_message FROM bot_collaborations WHERE id=$1", work.Collaboration))
	}
	receipt := dispatcher.claim(ctx)
	if receipt == nil || receipt.Kind != "receipt" || receipt.Session != reviewSession || receipt.Collaboration != work.Collaboration {
		t.Fatalf("reviewer did not receive the completion: %+v", receipt)
	}
	dispatcher.runJob(ctx, receipt)
	if !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent'`, reviewSession, receipt.Turn) {
		t.Fatal("reviewer did not handle the receipt")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND status='succeeded'", dispatch.Job.ID, original) {
		t.Fatal("collaboration completion affected the original device activity")
	}
	// The real Pi MCP must discover a closed task from this conversation and
	// explicitly reopen the same ID on a later owner turn, not create a duplicate.
	callTask := func(api foregroundTestAPI, name string, args map[string]any) string {
		t.Helper()
		result := api.send("SKIFF_TEST_TOOL "+string(mustJSON(map[string]any{"name": name, "args": args})), "queue", nil, 200)
		return result["text"].(string)
	}
	for _, status := range []string{"done", "canceled"} {
		closed := callTask(api, "project_tasks", map[string]any{"action": "update", "task_id": task, "status": status})
		if !strings.Contains(closed, "HTTP 200") || !exists(ctx, a.db, "SELECT 1 FROM items WHERE id=$1 AND status=$2 AND closed_at IS NOT NULL", task, status) {
			t.Fatalf("Pi failed to close task: %s", closed)
		}
		listed := callTask(api, "project_tasks", map[string]any{"action": "list", "status": "all", "current_session_only": true})
		if !strings.Contains(listed, "HTTP 200") || !strings.Contains(listed, task) {
			t.Fatalf("Pi could not find closed task in its own conversation: %s", listed)
		}
		denied := callTask(fromReviewer, "project_tasks", map[string]any{"action": "update", "task_id": task, "status": "doing"})
		if !strings.Contains(denied, "HTTP 403") {
			t.Fatalf("non-responsible member reopened task: %s", denied)
		}
		reopened := callTask(api, "project_tasks", map[string]any{"action": "update", "task_id": task, "status": "doing", "summary": "Owner's glossary follow-up"})
		if !strings.Contains(reopened, "HTTP 200") || !exists(ctx, a.db, "SELECT 1 FROM items WHERE id=$1 AND session_id=$2 AND status='doing' AND closed_at IS NULL", task, original) {
			t.Fatalf("Pi failed to reopen the original task: %s", reopened)
		}
	}
}
