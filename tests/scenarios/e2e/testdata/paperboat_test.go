package main

import (
	"strings"
	"testing"
	"time"
)

// Inject only a failed WS result. The actual dispatcher must deliver it to
// the original topic, preserve the open task and enqueue one important notice.
func TestPaperboatFailureNotice(t *testing.T) {
	f, _, _ := personalFixture(t)
	a := f.a
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	connect, closeSocket := reauditSocket(t, a, f.p, "codex")
	ws := connect("fixture")
	defer closeSocket(ws, "fixture")
	task := f.action(f.sender, "tasks.create", map[string]any{"title": "纸舟馆借阅核对", "status": "doing", "done_means": "确认借还状态"}, 201)["id"].(string)
	f.action(f.sender, "cards.send", map[string]any{"to": "device:fixture", "description": "核对借阅卡", "task_id": task, "need_callback": true}, 202)
	job := readSharedDispatch(t, ws).Job
	f.fact("SELECT FROM notification_intents HAVING count(*)=0")
	f.idle()
	must(ws.WriteJSON(map[string]any{"type": "worker_result", "worker_id": job.ID, "status": "failed", "failure": map[string]any{"code": "execution_timeout"}}))
	reauditHeartbeat(t, ws)
	receipt, _ := f.claim()
	if receipt.WorkerID != job.ID || receipt.Kind != "receipt" || receipt.Session != f.origin || !strings.Contains(receipt.Prompt, "execution_timeout") {
		t.Fatal("lost failure or receipt binding")
	}
	_, _, finish := a.startTestCard(t, receipt)
	const summary = "借阅核对超时，尚未完成。"
	finish(summary)
	a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
	f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
	f.fact("SELECT FROM task_cards WHERE task_id=$1 AND reply_to_card_id=$2 AND status='done' HAVING count(*)=1", task, job.ID)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content=$2 AND important HAVING count(*)=1", f.origin, summary)
	f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1", f.origin)
	f.fact("SELECT FROM notification_intents n JOIN session_messages m ON (m.session_id,m.id)=(n.visible_session_id,n.message_id) WHERE n.visible_session_id=$1 AND m.content=$2 AND n.decisions='{}' AND n.due_at IS NOT NULL", f.origin, summary)
}
