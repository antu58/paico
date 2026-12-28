package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// The model outputs are fixed. Inspect what the real Core delivers to each host.
func TestPaperboatTopic(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	const noise = "海鸥退票"
	const background = "展厅灯光 3200K，预算上限 5000 元"
	const title = "展厅灯光"
	main := f.main()
	commit := func(frame hostPacket, next func(string) hostPacket, text string) {
		must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
		next(protocol.TurnCommitted)
	}
	for _, text := range []string{"色温 3200K", noise, "预算上限 5000 元"} {
		frame, next := f.startOwnerTurn(text)
		commit(frame, next, "收到")
	}
	frame, next := f.startOwnerBridge("提炼灯光话题")
	card := f.tool(f.sender, "suggest_topic_split", map[string]any{"title": title, "context_summary": background}, 200)
	commit(frame, next, "请确认")
	result := f.request("POST", "sessions/"+main+"/topic-split", map[string]any{"proposal_id": card["proposal_id"], "decision": "accept"}, 200)
	f.origin = result["session_id"].(string)
	page := f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)
	topics := page["items"].([]any)
	if main == f.origin || page["main_session"].(map[string]any)["id"] != main || len(topics) != 1 ||
		topics[0].(map[string]any)["id"] != f.origin || topics[0].(map[string]any)["title"] != title {
		t.Fatal("wrong topic after accepting the original title")
	}
	original := foregroundTestAPI{t, f.a, f.p, f.bots[0], main}
	before := string(mustJSON(original.history()))
	if !strings.Contains(before, noise) {
		t.Fatal("missing mixed source")
	}
	follow := func(prompt string) (hostPacket, func(string) hostPacket) {
		frame, next := f.startOwnerBridge(prompt)
		var grant protocol.TurnStartPayload
		must(json.Unmarshal(frame.Payload, &grant))
		history := string(mustJSON(grant.History))
		if !strings.Contains(history, background) || strings.Contains(history, noise) {
			t.Fatal("extracted topic history lost or contaminated")
		}
		return frame, next
	}
	frame, next = follow("色温和上限是多少")
	commit(frame, next, background)
	frame, next = follow("灯具报价 3600 元，请复核")
	task := f.action("tasks.create", map[string]any{"title": title, "status": "doing"}, 201)["id"]
	f.action("cards.send", map[string]any{"to": "pai:" + f.bots[1], "task_id": task, "description": background + "，报价 3600 元", "need_callback": true}, 202)
	commit(frame, next, "已交复核")
	job, _ := f.claim()
	input, _, done := f.a.startTestCard(t, job)
	if job.Bot != f.bots[1] || job.Task != task || !strings.Contains(string(input.Input), background) || strings.Contains(string(mustJSON(input)), noise) {
		t.Fatal("wrong recipient or leaked context")
	}
	const resultText = "青灯复核，余额 1400 元"
	done(resultText)
	back, _ := f.claim()
	payload, _, finish := f.a.startTestCard(t, back)
	if back.Kind != "receipt" || back.Collaboration != job.ID || back.Session != f.origin || back.Task != task ||
		!strings.Contains(string(payload.Input), resultText) || strings.Contains(string(mustJSON(payload)), noise) {
		t.Fatal("misdirected or contaminated receipt")
	}
	finish(resultText)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content=$2 HAVING count(*)=1", f.origin, resultText)
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND target_session_id=$2 AND status='done' HAVING count(*)=1", job.ID, f.origin)
	if string(mustJSON(original.history())) != before {
		t.Fatal("main transcript changed")
	}
}
