package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func overviewFixture(t *testing.T) (*collaborationFixture, callContext, string) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := t.Context()
	call := testOwnerToolTurn(ctx, a, p, bot)
	f := &collaborationFixture{t: t, a: a, p: p, ctx: ctx}
	deviceTurnInput(ctx, a.db, call.Session, call.Turn, id())
	return f, call, f.cap(p, bot, call.Session, call.Turn)
}

func TestAudit866OverviewScale(t *testing.T) {
	f, call, token := overviewFixture(t)
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,description) SELECT $1,md5(n::text),$2,$3,'Long',repeat('x',4000) FROM generate_series(1,200) n`, f.p.UserID, call.Bot, call.Session)
	full := len(mustJSON(f.a.listTasksTool(f.ctx, call, input{})))
	if full <= protocol.MaxHostFrameBytes {
		t.Fatal(full)
	}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; ; page++ {
		got := f.tool(token, "list_tasks", map[string]any{"overview": true, "cursor": cursor, "limit": 100}, 200)
		frame := hostEnvelope(protocol.HostToolResult, protocol.Message{RequestID: id(), ConnectionID: id(), BotID: call.Bot, HostEpoch: 1, SessionID: call.Session, TurnID: call.Turn}, protocol.ToolResultPayload{OK: true, Result: mustJSON(got)})
		size := len(mustJSON(frame))
		t.Logf("full=%d page=%d bytes=%d", full, page, size)
		if size > 64<<10 || got["total"] != float64(200) || len(got["tasks"].([]any)) == 0 || page > 200 {
			t.Fatal("invalid page")
		}
		for _, v := range got["tasks"].([]any) {
			key := v.(map[string]any)["id"].(string)
			if seen[key] {
				t.Fatal("duplicate", key)
			}
			seen[key] = true
		}
		cursor, _ = got["next_cursor"].(string)
		if cursor == "" {
			if page == 0 || len(seen) != 200 {
				t.Fatal(len(seen))
			}
			break
		}
	}
}

func TestAudit866Overview(t *testing.T) {
	f, call, token := overviewFixture(t)
	ctx, a, p := f.ctx, f.a, f.p
	peer := id()
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Peer','seed','seed.webp')`, p.UserID, peer)
	other := a.testOwner(t, "overview-other")
	exec(ctx, a.db, `INSERT INTO items(user_id,id,bot_id,title) SELECT user_id,$2,id,'hidden' FROM bots WHERE user_id=$1`, other, id())
	for i, status := range []string{"planned", "doing"} {
		s := a.createChatSession(ctx, a.db, p, peer, fmt.Sprint(i))
		exec(ctx, a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'Peer',$5)`, p.UserID, id(), peer, s, status)
	}
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("review-node")
	defer disconnect(ws, "review-node")
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='review-node'`, p.UserID)
	dispatch := func() (string, string) {
		r := f.tool(token, "run_on_node", map[string]any{"node_id": "review-node", "task": "fixture"}, 202)
		readSharedDispatch(t, ws)
		return r["task_id"].(string), r["worker_id"].(string)
	}
	first, w := dispatch()
	closed, x := dispatch()
	_, _ = dispatch()
	review, y := dispatch()
	exec(ctx, a.db, `UPDATE workers SET status='running' WHERE id IN ($1,$2)`, w, x)
	exec(ctx, a.db, `UPDATE items SET status='done' WHERE id=$1`, closed)
	f.tool(token, "ask_task", map[string]any{"task_id": first, "question": "confirm?"}, 200)
	var decision string
	must(a.db.QueryRow(`SELECT id FROM decisions WHERE task_id=$1 AND status='pending'`, first).Scan(&decision))
	exec(ctx, a.db, `UPDATE workers SET status='succeeded' WHERE id=$1`, y)
	exec(ctx, a.db, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type,evidence_ref) VALUES($1,$2,1,$3,'device','review.ready',$4)`, p.UserID, review, y, string(mustJSON(map[string]any{"id": y, "version": strings.Repeat("a", 64), "expires_at": 4102444800})))
	read := func() map[string]any { return f.tool(token, "list_tasks", map[string]any{"overview": true}, 200) }
	r := read()
	if r["total"] != float64(6) || r["running"] != float64(2) || r["queued"] != float64(1) || r["pending"] != float64(1) || r["reviews"] != float64(1) {
		t.Fatal(r)
	}
	rows := map[string]map[string]any{}
	for _, v := range r["tasks"].([]any) {
		row := v.(map[string]any)
		rows[row["id"].(string)] = row
	}
	if len(rows) != 6 || rows[closed]["running"] != float64(1) || rows[first]["running"] != float64(1) || fmt.Sprint(rows[first]["decision_ids"]) != "["+decision+"]" || fmt.Sprint(rows[review]["review_ids"]) != "["+y+"]" {
		t.Fatal(rows)
	}
	exec(ctx, a.db, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type) VALUES($1,$2,1,$3,'owner','review.applied')`, p.UserID, review, y)
	tx(ctx, a.db, func(tr *sql.Tx) { settleDecision(ctx, tr, p.UserID, call.Session, decision, "expired", nil) })
	if r = read(); r["pending"] != float64(0) || r["reviews"] != float64(0) {
		t.Fatal(r)
	}
	call.Collaboration = true
	call.WorkspaceWriteMode = "continuation"
	call.SourceTaskID = first
	var data map[string]any
	must(json.Unmarshal(mustJSON(a.listTasksTool(ctx, call, input{"overview": mustJSON(true)})), &data))
	if data["total"] != float64(4) {
		t.Fatal(data)
	}
}
