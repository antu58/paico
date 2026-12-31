package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestHostEncodedAnswer(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("synthetic")
	text := strings.Repeat("<br>", 20000)
	end := hostEnvelope(protocol.TurnFinish, m.Message, nil)
	payload, err := protocol.MarshalHost(protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})
	must(err)
	end.Payload = payload
	must(m.send(end))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content=$2 AND queue_input#>>'{full_text,length}'='80000'", m.TurnID, text[:500])
	f.a.gatewayIP = "127.0.0.1"
	path := "/api/v1/sessions/" + f.origin + "/messages/" + foregroundReplyID(f.origin, m.TurnID) + "/full-text"
	w := callPlatformAs(t, f.a, f.p.Subject, "GET", path, "readMessageFullText", "", false, 200)
	var out struct{ Content string }
	must(json.Unmarshal(w.Body.Bytes(), &out))
	if out.Content != text {
		t.Fatal("encoded answer was not restored across chunks")
	}
}

func TestHostTurnFailure(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("synthetic")
	renewed := f.p
	renewed.Expires = time.Now().Add(2 * time.Hour)
	f.a.extendConnection(httptest.NewRecorder(), f.ctx, renewed, "fixture-host", m.ConnectionID, false)
	finish := func(frame protocol.Message, code string) {
		must(m.send(hostEnvelope(protocol.TurnFinish, frame, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: code, Stage: "inference", ElapsedMS: 120, ExitCode: new(1),
			Diagnostics: &protocol.CLIDiagnostics{Reason: "rpc_error", Terminal: "never-return", Frames: 3, StreamBytes: 640, ToolBytes: []uint32{48}}})))
	}
	stale := m.Message
	stale.ConnectionID = id()
	finish(stale, "EMPTY_REPLY")
	finish(m.Message, "CLI_AUTH_REQUIRED")
	next(protocol.TurnCommitted)
	finish(m.Message, "MODEL_TIMEOUT")
	f.fact(`SELECT FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
 WHERE m.turn_id=$1 AND m.role='assistant' AND m.content='' AND m.status='failed'
 AND m.error=s.last_message_preview AND m.error LIKE '%重新登录%' AND s.active_turn_id IS NULL
 AND m.queue_input->>'retryable'='true' HAVING count(*)=1`, m.TurnID)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' HAVING count(*)=1", m.TurnID)

	// A failed closing response cannot grant permission to repeat a side effect.
	m, next = f.startOwnerTurn("already attempted")
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE turn_id=$1 AND role='user'`, m.TurnID)
	finish(m.Message, "never-return")
	next(protocol.TurnCommitted)
	var attempt string
	must(f.a.db.QueryRowContext(f.ctx, `SELECT id FROM session_messages WHERE turn_id=$1 AND role='assistant' AND status='failed' AND content='' AND error='回复失败，请重试' AND queue_input->>'retryable'='false'`, m.TurnID).Scan(&attempt))
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.retryChatSession, "POST", f.origin, string(mustJSON(map[string]string{"message_id": attempt})), "", 409)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", f.origin)
}

func TestHostFailureReasons(t *testing.T) {
	turnFailureReason := func(code string, cloud bool) string {
		v := protocol.TurnFinishPayload{Code: code, Stage: "never-return", ExitCode: new(999), ElapsedMS: -4, Text: new("never-return")}
		v.SanitizeFailure()
		if v.Text != nil || v.Stage != "runtime" || v.ElapsedMS != 0 || v.ExitCode != nil || strings.Contains(v.Code, "never-return") {
			t.Fatal("unsafe diagnostics")
		}
		return chatFailureReason(turnFailure{modelFailure(strings.ToLower(v.Code)), cloud}, "")
	}
	for code, want := range map[string]string{"CLI_AUTH_REQUIRED": "重新登录", "CLI_ACTION_DENIED": "本地操作", "CLI_QUOTA_EXHAUSTED": "额度", "CLI_MODEL_UNAVAILABLE": "模型", "CLI_EXIT": "异常退出", "MODEL_TIMEOUT": "超时", "MODEL_NETWORK": "网络", "EMPTY_REPLY": "未返回", "never-return": "回复失败"} {
		if reason := turnFailureReason(code, false); !strings.Contains(reason, want) {
			t.Errorf("%s: %s", code, reason)
		}
	}
	if turnFailureReason("CLI_AUTH_REQUIRED", true) != cliAuthRequired.reason() {
		t.Fatal("cloud authorization")
	}
	if cliInputTooLarge.cliCode() != "CLI_INPUT_TOO_LARGE" || cliInputTooLarge.reason() != "单次输入过长，请分段发送" {
		t.Fatal(cliInputTooLarge)
	}
	for _, code := range []modelFailure{cliActionDenied, cliIncomplete} {
		if !strings.Contains(chatFailureReason(code, ""), "已提交的任务") {
			t.Fatal("native failure lost", code)
		}
	}
	if chatFailureReason(fmt.Errorf("turn: %w", cliAuthRequired), "") != "云端模型不可用，请选择其他模型或联系管理员" {
		t.Fatal("unexpected auth failure classification")
	}
}
