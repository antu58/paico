package main

import (
	"database/sql"
	"encoding/json"
	"testing"
)

func TestTaskHandoffs(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, user := f.ctx, f.a.db, f.p.UserID
	request := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	task := request["task_id"].(string)
	job, receiver := f.claim()
	f.tool(receiver, "reply_collaboration", map[string]any{"collaboration_id": request["id"], "status": "completed", "summary": "已校对"}, 200)
	if !f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "结果已返回"}, nil) {
		t.Fatal("reply")
	}
	var receipt, anchor string
	must(db.QueryRowContext(ctx, `SELECT id,origin_message_id FROM task_cards WHERE user_id=$1 AND task_id=$2 AND reply_to_card_id=$3 AND kind='receipt'`, user, task, request["id"]).Scan(&receipt, &anchor))
	activity := func(id string) map[string]any {
		t.Helper()
		var row struct{ Activities []map[string]any }
		must(json.Unmarshal(f.a.taskRow(ctx, db, user, task), &row))
		for _, a := range row.Activities {
			if a["id"] == id {
				return a
			}
		}
		t.Error("missing handoff activity")
		return nil
	}
	if a := activity(receipt); a["activity_type"] != "receipt" || a["status"] != "queued" || a["message_id"] != anchor || a["session_id"] != f.origin || a["bot_id"] != f.bots[0] || a["source_bot_id"] != f.bots[1] || a["source_bot_name"] != "B" || a["reply_to_card_id"] != request["id"] || a["task_epoch"] != float64(1) {
		t.Error("receipt must open in the receiving conversation with the actual sender")
	}
	if a := activity(request["id"].(string)); a["activity_type"] != "collaboration" || a["target_bot_id"] != f.bots[1] || a["status"] != "completed" || a["summary"] != "已校对" {
		t.Error("lost request or result")
	}
	key := id()
	tx(ctx, db, func(q *sql.Tx) {
		insertDecision(ctx, q, user, f.origin, "", task, key, "是否继续", map[string]any{"kind": "workspace-action"}, nil, nil)
	})
	if a := activity(key); a["status"] != "needs-you" || a["task_epoch"] != float64(1) {
		t.Error("missing active question or generation")
	}
	key = id()
	tx(ctx, db, func(q *sql.Tx) {
		insertDecision(ctx, q, user, f.origin, "", task, key, "过期确认", map[string]any{"kind": "workspace-action", "expires_at": "2020-01-01T00:00:00Z"}, nil, nil)
	})
	if a := activity(key); a["status"] != "expired" {
		t.Error("expired decision still actionable")
	}
}
