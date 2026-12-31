package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func historySize(history []json.RawMessage) int {
	n := 0
	for _, row := range history {
		n += historyCost(row)
	}
	return n
}

func TestContextSweetSpot(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}.replay(200000)
	const rule = "禁止发送名单。"
	original := rule + strings.Repeat("甲", 2500) + "原文结尾"
	m, d, _ := f.start(original)
	if !strings.Contains(string(d.Input), "原文结尾") {
		t.Fatal("current overlong input truncated")
	}
	f.finish(m, "收到")
	first := d.MessageID
	f.longExchanges()
	f.longExchanges()
	m, d, x := f.start("large analysis")
	before := historySize(d.History)
	if before < 26<<10 || x.compaction != nil {
		t.Fatal("early cut", before)
	}
	// Exercise the projection with a burst larger than the entire daily limit.
	burst := protocol.TurnStartPayload{Input: mustJSON(map[string]string{"message": strings.Repeat("字", 50000)})}
	y := &hostTurn{n: x.n, call: x.call, offer: x.offer, frame: x.frame, contextWindow: d.ContextWindow, maxContextBytes: protocol.MaxContextBytes}
	j := &foregroundJob{p: f.p, session: f.origin, bot: f.bots[0], host: y}
	_, err := f.a.projectContext(f.ctx, j, &burst, map[string]any{}, nil, contextSources(f.ctx, f.a.db, f.p.UserID), 0, 0)
	if err != nil || y.compaction != nil || historySize(burst.History) != before || len(burst.Input) < 150000 {
		t.Fatal("burst changed the history budget", err)
	}
	f.finish(m, "done")
	f.longExchanges()
	m, d, _ = f.start("resume")
	size := historySize(d.History)
	t.Logf("before=%d next=%d rows=%d", before, size, len(d.History))
	if len(d.History) < 3 || size > 12<<10 || historySize(d.History[1:]) > 8<<10 || !bytes.Contains(d.History[0], []byte(rule)) || !bytes.Contains(d.History[1], []byte(`"role":"user"`)) || !bytes.Contains(d.History[len(d.History)-1], []byte("A19-")) {
		t.Fatal("missing low-water cut, constraint or complete recent exchange")
	}
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "read_context", OperationID: digest("old"), Args: mustJSON(map[string]string{"message_id": first})})))
	if !bytes.Contains(f.next(protocol.HostToolResult).Payload, []byte("原文结尾")) {
		t.Fatal("lost access to overflow original")
	}
	f.finish(m, "done")
	for range 4 {
		m, next, _ := f.start("more")
		if len(next.History) != len(d.History)+2 || !bytes.Equal(mustJSON(next.History[:len(d.History)]), mustJSON(d.History)) {
			t.Fatal("compacted prefix changed on append")
		}
		f.finish(m, "done")
		d = next
	}
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=1`, f.origin)
}

func TestContextIdle(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}.replay(300000)
	f.longExchanges()
	f.longExchanges()
	age := func(hours int) {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET created_at=now()-$2*interval '1 hour' WHERE session_id=$1", f.origin, hours)
	}
	age(3)
	m, d, _ := f.start("afternoon")
	if len(d.History) != 80 {
		t.Fatal("short pause broke the prefix")
	}
	f.finish(m, "afternoon reply")
	age(4)
	m, d, _ = f.start("evening")
	t.Logf("after idle=%d", historySize(d.History))
	if historySize(d.History) > 12<<10 || !bytes.Contains(d.History[0], []byte(`"role":"summary"`)) || !bytes.Contains(d.History[len(d.History)-1], []byte("afternoon reply")) {
		t.Fatal("idle history was not reduced")
	}
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Status: "failed", Seq: 1, Code: "MODEL_TIMEOUT"})))
	f.next(protocol.TurnCommitted)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=0`, f.origin)
	age(8)
	m, d, _ = f.start("morning")
	if historySize(d.History) < 26<<10 || !bytes.Contains(d.History[len(d.History)-1], []byte("evening")) {
		t.Fatal("unanswered input lost its temporary history")
	}
	f.finish(m, "ok")
	age(8)
	m, d, _ = f.start("evening again")
	if historySize(d.History) > 12<<10 {
		t.Fatal("completed history stayed heavy after idle")
	}
	f.finish(m, "ok")
	age(8)
	m, again, _ := f.start("short yesterday")
	if len(again.History) != len(d.History)+2 || !bytes.Equal(again.History[0], d.History[0]) {
		t.Fatal("short history was rewritten overnight")
	}
	f.finish(m, "ok")
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=1`, f.origin)
}
