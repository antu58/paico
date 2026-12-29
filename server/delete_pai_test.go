package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func (f *collaborationFixture) proposeDeletion(body, target string) protocol.ToolResultPayload {
	f.t.Helper()
	m, next := f.startOwnerTurn(body)
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "delete_pai", OperationID: digest(id()), Args: mustJSON(map[string]string{"bot_id": target})})))
	var out protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
	return out
}

func (f *collaborationFixture) deletionCard() map[string]any {
	f.t.Helper()
	out := f.proposeDeletion("请删除派派 B", f.bots[1])
	if !out.OK || out.Committed == nil || !strings.Contains(string(out.Result), "pending_confirmation") {
		f.t.Fatal("not terminal", out.Code, string(out.Result))
	}
	var task string
	must(f.a.db.QueryRow(`SELECT d.task_id FROM decisions d JOIN task_cards c USING(user_id,id)
 WHERE d.id=$1 AND d.kind='pai-delete' AND d.status='pending' AND d.target_id=$2 AND NOT c.need_callback
 AND d.payload_json#>>'{card,title}'='B' AND d.payload_json#>>'{card,device}'<>''`, out.Committed.MessageID, f.bots[1]).Scan(&task))
	f.fact("SELECT FROM bot_sessions s JOIN decisions d ON d.session_id=s.id WHERE d.id=$1 AND s.needs_you=(d.expires_at>now()) AND s.active_turn_id IS NULL", out.Committed.MessageID)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' HAVING count(*)=1", f.origin)
	return map[string]any{"task_id": task, "activity_id": out.Committed.MessageID, "expected_revision": 1, "decision": "confirm"}
}

func TestDeletePaiRefusesUnboundTargets(t *testing.T) {
	f := newEllaFixture(t)
	args := map[string]any{"bot_id": f.bots[1]}
	f.tool(f.sender, "delete_pai", args, 403)
	f.tool(f.sender, "use_action", map[string]any{"action": "pais.delete", "input": args}, 403)
	request := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(string(mustJSON(map[string]any{"operation": "tool", "target": "skiff", "action": "pais.delete", "args_digest": digest(id()), "item_digest": digest(id()), "timeout_seconds": 1}))))
	request.Header.Set("Authorization", "Bearer "+f.sender)
	w := httptest.NewRecorder()
	f.a.toolTestHandler().ServeHTTP(w, request)
	if w.Code != 403 {
		t.Fatal("generic approval available", w.Code)
	}
	other := newCollaborationAccount(f)
	for _, tc := range []struct{ body, target string }{
		{"删除艾拉", f.bots[0]}, {"好", f.bots[1]}, {"删除 C", f.bots[1]}, {"删除 Bob", f.bots[1]}, {"删除 B", other}, {"删除 B", id()}, {"介绍一下 B", f.bots[1]},
	} {
		out := f.proposeDeletion(tc.body, tc.target)
		if out.OK || out.Committed != nil || out.Code != "invalid_arguments" || !strings.Contains(string(out.Result), "reason") {
			t.Fatal(tc.body, out.Code, string(out.Result))
		}
	}
	exec(f.ctx, f.a.db, "UPDATE bots SET name='B' WHERE id=$1", f.bots[2])
	if f.proposeDeletion("删除 B", f.bots[1]).OK {
		t.Fatal("ambiguous name")
	}
	tx(f.ctx, f.a.db, func(x *sql.Tx) {
		f.a.insertTask(f.ctx, x, f.p.UserID, f.bots[1], f.a.createChatSession(f.ctx, x, f.p, f.bots[1], "Busy"), "doing", input{"title": mustJSON("Busy")})
	})
	if f.proposeDeletion("删除 "+f.bots[1], f.bots[1]).OK {
		t.Fatal("active task")
	}
	f.fact("SELECT WHERE NOT EXISTS (SELECT FROM decisions WHERE session_id=$1)", f.origin)
}

func TestDeletePaiOwnerCommand(t *testing.T) {
	for _, tc := range []struct {
		label, name, body string
		duplicate, allow  bool
	}{
		{"retained ID", "B", "请删除 C，保留 {id}", false, false},
		{"retained name", "B", "删除 {other}，保留 B", false, false},
		{"mismatched ID", "B", "删除 C（ID：{id}）", false, false},
		{"partial CJK", "小白", "请删除小白兔", false, false},
		{"negative", "小白", "不要删除小白", false, false},
		{"message", "小白", "帮我删除小白的昨天那条消息", false, false},
		{"question", "小白", "如何删除小白？", false, false},
		{"question mark", "小白", "删除小白？", false, false},
		{"negated English", "B", "do not delete B", false, false},
		{"group", "B", "remove B from the group", false, false},
		{"another command", "B", "delete B and keep C", false, false},
		{"direct", "小白", "请删除小白", false, true},
		{"named", "小白", "帮我删除派派「小白」。", false, true},
		{"object first", "小白", "请把小白删掉", false, true},
		{"English", "B", "Please delete Pai B.", false, true},
		{"English remove", "B", "remove B", false, true},
		{"traditional", "小白", "請刪除小白", false, true},
		{"duplicate", "B", "删除 B", true, false},
		{"ID label", "B", "请删除派派 ID：{id}", true, true},
		{"wrong namesake", "B", "delete B (ID: {other})", true, false},
		{"ID", "B", "请删除 {id}", true, true},
		{"name and ID", "B", "请删除派派 B（ID：{id}）", true, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newEllaFixture(t)
			key := f.bots[1]
			exec(f.ctx, f.a.db, "UPDATE bots SET name=$1 WHERE id=$2", tc.name, key)
			if tc.duplicate {
				exec(f.ctx, f.a.db, "UPDATE bots SET name=$1 WHERE id=$2", tc.name, f.bots[2])
			}
			body := strings.NewReplacer("{id}", key, "{other}", f.bots[2]).Replace(tc.body)
			out := f.proposeDeletion(body, key)
			if tc.allow {
				if !out.OK || out.Committed == nil {
					t.Fatal("expected committed proposal", out.Code)
				}
				f.fact("SELECT FROM decisions WHERE id=$1 AND target_id=$2 AND kind='pai-delete' AND status='pending'", out.Committed.MessageID, key)
			} else {
				if out.OK || out.Committed != nil || out.Code != "invalid_arguments" || !strings.Contains(string(out.Result), "delete_source_denied") {
					t.Fatal("unbound request not rejected", out.Code)
				}
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)", f.origin)
			}
			f.fact("SELECT FROM bots WHERE id=$1 AND deleting_at IS NULL", key)
		})
	}
}

func TestDeletePaiAmbiguousName(t *testing.T) {
	f := newEllaFixture(t)
	for _, other := range []string{"B.", "派派B", "@B", "「B」", f.bots[1]} {
		exec(f.ctx, f.a.db, "UPDATE bots SET name=$1 WHERE id=$2", other, f.bots[2])
		out := f.proposeDeletion("请删除"+other, f.bots[1])
		if out.OK || out.Committed != nil {
			t.Fatal("another Pai has the literal name")
		}
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)", f.origin)
}

func TestDeletePaiLegacyFields(t *testing.T) {
	const fake = "password=" + "test-legacy-value-1045"
	for _, field := range []string{"summary", "localized", "name", "device", "alias", "hidden"} {
		t.Run(field, func(t *testing.T) {
			f := newEllaFixture(t)
			key := f.bots[1]
			if f.a.safeMemoryContent(fake) {
				t.Fatal("invalid fixture")
			}
			switch field {
			case "summary":
				exec(f.ctx, f.a.db, "UPDATE bots SET summary=$1,description_zh='',description_en='' WHERE id=$2", fake, key)
			case "localized":
				exec(f.ctx, f.a.db, "UPDATE bots SET description_zh=$1,description_en=$1 WHERE id=$2", fake, key)
			case "name":
				exec(f.ctx, f.a.db, "UPDATE bots SET name=$1 WHERE id=$2", fake, key)
			case "device":
				exec(f.ctx, f.a.db, "UPDATE agent_nodes SET name=$1,alias='' WHERE user_id=$2 AND id='fixture-host'", fake, f.p.UserID)
			case "alias":
				exec(f.ctx, f.a.db, "UPDATE agent_nodes SET alias=$1 WHERE user_id=$2 AND id='fixture-host'", fake, f.p.UserID)
			case "hidden":
				exec(f.ctx, f.a.db, "UPDATE bots SET summary=$1,description_zh='设计',description_en='Design' WHERE id=$2", fake, key)
			}
			body := "请删除 B"
			if field == "name" {
				body = "请删除 " + key
			}
			out := f.proposeDeletion(body, key)
			if field == "hidden" {
				if !out.OK || out.Committed == nil {
					t.Fatal("safe display rejected")
				}
				f.fact("SELECT FROM decisions d WHERE id=$1 AND ("+publicQuestion+")->>'description' IN ('设计','Design') AND ("+validPaiProposal+")", out.Committed.MessageID)
				exec(f.ctx, f.a.db, "UPDATE bots SET summary='' WHERE id=$1", key)
				f.fact("SELECT FROM decisions d WHERE id=$1 AND NOT ("+validPaiProposal+")", out.Committed.MessageID)
			} else {
				if out.OK || out.Committed != nil || out.Code != "invalid_arguments" || !strings.Contains(string(out.Result), "unsafe_profile") {
					t.Fatal("unsafe display not rejected", out.Code)
				}
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)", f.origin)
			}
			if strings.Contains(string(mustJSON(out)), fake) {
				t.Fatal("legacy field leaked into tool reply")
			}
			f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE strpos(payload_json::text,$1)>0)
 AND NOT EXISTS(SELECT FROM session_messages WHERE strpos(content,$1)>0)
 AND NOT EXISTS(SELECT FROM bot_sessions WHERE strpos(last_message_preview,$1)>0)
 AND NOT EXISTS(SELECT FROM items WHERE strpos(title,$1)>0)`, fake)
		})
	}
}

func newCollaborationAccount(f *collaborationFixture) string {
	user := f.a.initUser(f.ctx, id())
	seedTestHost(f.ctx, f.a.db, user)
	key := id()
	exec(f.ctx, f.a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'B','seed','seed.webp')`, user, key)
	return key
}

func TestDeletePaiConfirm(t *testing.T) {
	f := newEllaFixture(t)
	target := f.bots[1]
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, target, "Target")
	cmd := f.deletionCard()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	call := func(status int) map[string]any {
		return api.call(f.a.decidePaiDelete, "POST", f.origin, string(mustJSON(cmd)), "", status)
	}
	for k, v := range map[string]any{"bot_id": f.bots[2], "owner": true, "expected_revision": 2, "activity_id": id(), "task_id": id(), "decision": "preview"} {
		old := cmd[k]
		cmd[k] = v
		if k == "expected_revision" || k == "task_id" || k == "activity_id" {
			call(409)
		} else {
			call(400)
		}
		if old == nil {
			delete(cmd, k)
		} else {
			cmd[k] = old
		}
	}
	api.p.Subject = id()
	call(403)
	api.p = f.p
	api.call(f.a.decidePai, "POST", f.origin, string(mustJSON(cmd)), "", 409)
	f.fact("SELECT FROM bots WHERE id=$1", target)
	next := f.observeHost()
	for range 2 {
		if call(200)["deleted"] != true {
			t.Fatal("not deleted")
		}
	}
	var sync protocol.HostSyncPayload
	must(json.Unmarshal(next(protocol.HostSync).Payload, &sync))
	if len(sync.Cleanup) != 1 || sync.Cleanup[0] != target {
		t.Fatal("host cleanup not delivered")
	}
	f.fact(`SELECT FROM decisions d WHERE id=$1 AND status='accepted' AND revision=2
 AND NOT EXISTS(SELECT FROM bots WHERE id=$2) AND NOT EXISTS(SELECT FROM bot_sessions WHERE id=$3)
 AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=d.id)
 AND EXISTS(SELECT FROM host_bot_cleanup WHERE user_id=d.user_id AND bot_id=$2)`, cmd["activity_id"], target, session)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you AND active_turn_id IS NULL", f.origin)
}

func TestDeletePaiInvalidation(t *testing.T) {
	for _, mode := range []string{"gone", "expired", "changed", "generation", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newEllaFixture(t)
			if mode == "expired" {
				// Expiry is immutable. Seed the test schema with an already elapsed deadline.
				exec(f.ctx, f.a.db, `CREATE FUNCTION elapsed_deadline() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN NEW.expires_at=clock_timestamp()-interval '1 minute'; RETURN NEW; END $$;
 CREATE TRIGGER elapsed BEFORE INSERT ON decisions FOR EACH ROW EXECUTE FUNCTION elapsed_deadline()`)
			}
			cmd := f.deletionCard()
			switch mode {
			case "gone":
				f.a.deleteMember(f.ctx, f.p, f.bots[1], nil)
			case "expired":
				f.a.expirePaiProposals(f.ctx)
			case "changed":
				exec(f.ctx, f.a.db, "UPDATE bots SET name='renamed' WHERE id=$1", f.bots[1])
			case "generation":
				exec(f.ctx, f.a.db, "UPDATE items SET status='canceled' WHERE id=$1", cmd["task_id"])
				exec(f.ctx, f.a.db, "UPDATE items SET status='doing',epoch=epoch+1 WHERE id=$1", cmd["task_id"])
			case "cancel":
				cmd["decision"] = "cancel"
			}
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			status := 409
			if mode == "cancel" {
				status = 200
			}
			result := api.call(f.a.decidePaiDelete, "POST", f.origin, string(mustJSON(cmd)), "", status)
			if mode == "gone" && result["code"] != "PAI_NOT_FOUND" {
				t.Fatal("missing reason", result)
			}
			f.fact("SELECT FROM decisions WHERE id=$1 AND status IN ('expired','revoked')", cmd["activity_id"])
			if mode == "gone" {
				f.fact("SELECT FROM decisions d WHERE d.id=$1 AND ("+publicCardStatus+")='missing'", cmd["activity_id"])
			}
			if mode != "gone" {
				f.fact("SELECT FROM bots WHERE id=$1", f.bots[1])
			}
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you AND active_turn_id IS NULL", f.origin)
		})
	}
}

func TestDeletePaiRollback(t *testing.T) {
	f := newEllaFixture(t)
	cmd := f.deletionCard()
	target := f.bots[1]
	// A failed cleanup insert must roll back both owner settlement and deletion.
	exec(f.ctx, f.a.db, "INSERT INTO host_bot_cleanup VALUES($1,'fixture-host',$2)", f.p.UserID, target)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.decidePaiDelete, "POST", f.origin, string(mustJSON(cmd)), "", 409)
	f.fact("SELECT FROM decisions d WHERE d.id=$1 AND status='pending' AND revision=1 AND EXISTS(SELECT FROM bots WHERE id=$2)", cmd["activity_id"], target)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
}

func TestDeletePaiRace(t *testing.T) {
	f := newEllaFixture(t)
	cmd := f.deletionCard()
	results := make(chan int, 4)
	for _, choice := range []string{"confirm", "cancel", "confirm", "cancel"} {
		cmd["decision"] = choice
		body := string(mustJSON(cmd))
		go func() {
			r := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			r.SetPathValue("id", f.origin)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.decidePaiDelete)).ServeHTTP(w, r)
			results <- w.Code
		}()
	}
	wins := 0
	for range cap(results) {
		switch code := <-results; code {
		case 200:
			wins++
		case 409:
		default:
			t.Fatal(code)
		}
	}
	if wins != 2 {
		t.Fatal(wins)
	}
	f.fact(`SELECT FROM decisions d WHERE id=$1 AND revision=2 AND (status='accepted')=(NOT EXISTS(SELECT FROM bots WHERE id=$2))
 AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=d.id)`, cmd["activity_id"], f.bots[1])
}
