package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceBaselineFreshAndIdempotent(t *testing.T) {
	files, err := migrations.ReadDir("migrations")
	must(err)
	if len(files) != 1 || files[0].Name() != "001_initial.sql" {
		t.Fatalf("expected exactly one baseline migration, got %v", files)
	}
	body, err := migrations.ReadFile("migrations/001_initial.sql")
	must(err)
	db := connectorTestDB(t)
	ctx := context.Background()
	must(migrate(db))

	if !exists(ctx, db, `SELECT FROM pg_indexes WHERE schemaname=current_schema() AND tablename='session_messages'
		AND indexname='session_messages_content_trgm' AND indexdef LIKE '%USING gin (lower(content)%gin_trgm_ops)%'`) ||
		!exists(ctx, db, `SELECT FROM pg_indexes WHERE schemaname=current_schema() AND tablename='session_messages'
		AND indexname='session_messages_originals' AND indexdef LIKE '%WHERE%full_text%'`) {
		t.Fatal("missing message search indexes")
	}
	var count int
	if exists(ctx, db, "SELECT FROM pg_tables WHERE schemaname=current_schema() AND (tablename LIKE 'cloud_%' OR tablename IN ('platform_cloud_agents','memory_revisions','bot_memory_events','memory_upkeep_state'))") {
		t.Fatal("cloud or memory tables in core")
	}
	var generation string
	must(db.QueryRow("SELECT generation::text FROM workspace_sync_meta WHERE singleton").Scan(&generation))

	user, bot, session, message := id(), id(), id(), id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$1)", user)
	seedTestHost(ctx, db, user)
	exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'fixture','fixture','fixture.png')", user, bot)
	exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,chat_engine) VALUES($1,$2,$3,'agy')", session, user, bot)
	exec(ctx, db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','transcript')", message, session)
	must(migrate(db))
	must(migrate(db))
	must(db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&count))
	if count != 1 || !exists(ctx, db, "SELECT 1 FROM schema_migrations WHERE version='001_initial.sql' AND checksum=$1", digest(string(body))) {
		t.Fatal("baseline ledger/checksum mismatch")
	}
	if !exists(ctx, db, "SELECT 1 FROM workspace_sync_meta WHERE singleton AND generation::text=$1", generation) ||
		!exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.id=$1 AND s.chat_engine='agy' AND m.content='transcript'", session) {
		t.Fatal("restart reset workspace generation, agent settings or session history")
	}
	exec(ctx, db, "UPDATE schema_migrations SET checksum='old-fixture' WHERE version='001_initial.sql'")
	if err := migrate(db); err == nil || !strings.Contains(err.Error(), "migration changed: 001_initial.sql") ||
		!exists(ctx, db, "SELECT FROM schema_migrations WHERE checksum='old-fixture'") {
		t.Fatal("startup accepted or rewrote a different baseline")
	}
	exec(ctx, db, "UPDATE schema_migrations SET checksum=$1", digest(string(body)))
	must(migrate(db))
	exec(ctx, db, "UPDATE bot_sessions SET title='after restart' WHERE id=$1", session)
	exec(ctx, db, "UPDATE session_messages SET content='updated' WHERE id=$1", message)
	if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND user_id=$1 AND resource_id=$2 AND resource_type='session'", user, session) ||
		!exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND payload->>'operation'='update'", user, message) ||
		!exists(ctx, db, "SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND user_id=$1 AND resource_id=$2 AND delta_session_id=$3", user, message, session) {
		t.Fatal("baseline missed session or message invalidation")
	}
}

func TestWorkspaceWindow(t *testing.T) {
	f := newCollaborationFixture(t)
	var other string
	for n := 0; n < 20; n++ {
		s, count := f.origin, 64
		if n > 0 {
			s = f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Other")
			other = s
			count = 4
		}
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET activated_at=now() WHERE id=$1", s)
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,created_at)
			SELECT md5($1||n::text),$1,'user',repeat('a',1400),now() FROM generate_series(1,$2::int) n`, s, count)
	}
	call := func(handler http.HandlerFunc, path string) map[string]any {
		r := httptest.NewRequest("GET", path, nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		r.SetPathValue("id", f.origin)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var result map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	full := call(f.a.workspaceSnapshot, "/workspace?message_limit=48&history_id="+f.origin)
	base := "/workspace/delta?since=" + full["cursor"].(string) + "&domains=sessions&session_ids=" + f.origin
	count := func(body map[string]any) int {
		total := 0
		for _, v := range body["sessions"].([]any) {
			items, _ := v.(map[string]any)["messages"].([]any)
			total += len(items)
		}
		return total
	}
	legacy := call(f.a.workspaceDelta, base)
	delta := call(f.a.workspaceDelta, base+"&message_limit=48")
	t.Logf("20 sessions: legacy=%dB windowed=%dB", len(mustJSON(legacy)), len(mustJSON(delta)))
	if count(full) != 48 || count(legacy) != 140 || count(delta) != 0 || len(delta["sessions"].([]any)) != 20 {
		t.Fatal(count(full), count(legacy), count(delta))
	}
	// Notification clicks need the latest page even when SSE already advanced the cursor.
	target := call(f.a.workspaceDelta, "/workspace/delta?since="+full["cursor"].(string)+"&domains=bots&message_limit=30&history_id="+f.origin)
	rows := target["sessions"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != f.origin || count(target) != 30 {
		t.Fatal("missing targeted notification history")
	}
	path := "/messages?message_limit=48"
	first := call(f.a.chatSessionMessages, path)
	second := call(f.a.chatSessionMessages, path+"&before_cursor="+url.QueryEscape(first["next_before_cursor"].(string)))
	if first["has_more"] != true || second["has_more"] != false || len(second["items"].([]any)) != 16 {
		t.Fatal("bad pagination")
	}
	all := call(f.a.chatSessionMessages, "/messages")["items"]
	if !reflect.DeepEqual(append(second["items"].([]any), first["items"].([]any)...), all) {
		t.Fatal("gap/overlap")
	}
	mid := all.([]any)[0].(map[string]any)["id"]
	exec(f.ctx, f.a.db, "UPDATE session_messages SET content='edited' WHERE id=$1", mid)
	if count(call(f.a.workspaceDelta, base+"&message_limit=48")) != 1 {
		t.Fatal("missing old edit")
	}
	exec(f.ctx, f.a.db, "DELETE FROM session_messages WHERE id=$1", mid)
	deleted := call(f.a.workspaceDelta, base+"&message_limit=48")
	if count(deleted) != 0 || !strings.Contains(string(mustJSON(deleted)), mid.(string)) {
		t.Fatal("missing tombstone")
	}

	// A cold notification list needs the original card, not the rest of this chat.
	pending := id()
	tx(f.ctx, f.a.db, func(tr *sql.Tx) {
		card := map[string]any{"kind": "workspace-action", "title": "Review"}
		task := f.a.decisionTask(f.ctx, tr, f.a.calls[f.sender], "Review", card)
		insertDecision(f.ctx, tr, f.p.UserID, f.origin, f.turn, task, pending, "Review", card, nil, nil)
		card["expires_at"] = time.Now().Add(-time.Minute)
		insertDecision(f.ctx, tr, f.p.UserID, f.origin, f.turn, task, id(), "Expired", card, nil, nil)
	})
	background := func() []any {
		snapshot := call(f.a.workspaceSnapshot, "/workspace?message_limit=30&history_id="+other)
		for _, raw := range snapshot["sessions"].([]any) {
			row := raw.(map[string]any)
			if row["id"] == f.origin && row["history_pending"] == true {
				messages, _ := row["messages"].([]any)
				return messages
			}
		}
		t.Fatal("background history no longer deferred")
		return nil
	}
	messages := background()
	if len(messages) != 1 || messages[0].(map[string]any)["id"] != pending || messages[0].(map[string]any)["question_card"] == nil {
		t.Fatal("expected only the outstanding decision in the background chat")
	}
	tx(f.ctx, f.a.db, func(tr *sql.Tx) { settleDecision(f.ctx, tr, f.p.UserID, f.origin, pending, "canceled", nil) })
	if len(background()) != 0 {
		t.Fatal("settled decision still present")
	}
}

func TestWorkspaceDeltaCommittedLocalProjections(t *testing.T) {
	db := connectorTestDB(t)
	must(migrate(db))
	ctx := context.Background()
	a := &app{db: db, root: t.TempDir()}

	newOwner := func() (actor, string, string, string) {
		p := actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}
		bot, first, second := id(), id(), id()
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
		seedTestHost(ctx, db, p.UserID)
		exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'test','fixture','fixture.png')", p.UserID, bot)
		dir := filepath.Join(a.root, p.UserID, "bots", bot)
		must(os.MkdirAll(dir, 0700))
		must(os.WriteFile(filepath.Join(dir, "MEMORY.md"), nil, 0600))
		exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$3,$4,'one'),($2,$3,$4,'two')", first, second, p.UserID, bot)
		return p, bot, first, second
	}
	p, _, first, second := newOwner()
	other, _, foreign, _ := newOwner()
	call := func(p actor, handler http.HandlerFunc, path string) map[string]json.RawMessage {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil).WithContext(context.WithValue(ctx, contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(handler).ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		var out map[string]json.RawMessage
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	cursor := func(body map[string]json.RawMessage) string {
		t.Helper()
		var result string
		if err := json.Unmarshal(body["cursor"], &result); err != nil || result == "" {
			t.Fatalf("missing cursor: %s", body["cursor"])
		}
		return result
	}
	delta := func(p actor, since, extra string) map[string]json.RawMessage {
		return call(p, a.workspaceDelta, "/api/v1/workspace/delta?since="+url.QueryEscape(since)+extra)
	}
	sessions := func(body map[string]json.RawMessage, wantIDs, wantRows []string) {
		t.Helper()
		var ids []string
		must(json.Unmarshal(body["session_ids"], &ids))
		if !reflect.DeepEqual(ids, wantIDs) {
			t.Fatalf("session IDs %v want %v", ids, wantIDs)
		}
		var rows []struct {
			ID string `json:"id"`
		}
		must(json.Unmarshal(body["sessions"], &rows))
		gotRows := make([]string, 0, len(rows))
		for _, row := range rows {
			gotRows = append(gotRows, row.ID)
		}
		if !reflect.DeepEqual(gotRows, wantRows) {
			t.Fatalf("session rows %v want %v", gotRows, wantRows)
		}
	}
	assertOnly := func(body map[string]json.RawMessage, fields ...string) {
		t.Helper()
		wanted := map[string]bool{"show_onboarding_guide": true, "cursor": true, "resync_required": true, "host_schema_version": true, "capabilities": true}
		if string(body["host_schema_version"]) != "1" || string(body["capabilities"]) != `{"canvas":1}` {
			t.Fatal("missing host schema")
		}
		for _, field := range fields {
			wanted[field] = true
		}
		if len(body) != len(wanted) || string(body["resync_required"]) != "false" {
			t.Fatalf("partial fields: %v", body)
		}
		for key := range wanted {
			if body[key] == nil {
				t.Fatalf("missing %s", key)
			}
		}
	}
	full := call(p, a.workspaceSnapshot, "/api/v1/workspace")
	if full["projects"] != nil || full["groups"] != nil || full["items"] != nil || full["activities"] != nil || full["tasks"] == nil || full["workers"] == nil {
		t.Fatal("unexpected workspace task projection")
	}
	base := cursor(full)
	assertOnly(delta(p, base, ""))
	if _, err := db.ExecContext(ctx, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('chat.stream.delta',$1,'session',$2,'{}')`, p.UserID, first); err == nil {
		t.Fatal("temporary stream was accepted by the durable outbox")
	}

	// Two transactions allocate outbox IDs in one order and commit in the
	// opposite order. An ID watermark would miss the late transaction forever.
	late, err := db.BeginTx(ctx, nil)
	must(err)
	defer late.Rollback()
	exec(ctx, late, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','late')", id(), first)
	exec(ctx, db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','early')", id(), second)
	early := delta(p, base, "")
	assertOnly(early, "sessions", "session_ids")
	sessions(early, []string{second}, []string{second})
	must(late.Commit())
	// Outbox acknowledgement must not erase catch-up evidence.
	exec(ctx, db, "UPDATE event_outbox SET payload=NULL")
	recovered := delta(p, cursor(early), "")
	assertOnly(recovered, "sessions", "session_ids")
	sessions(recovered, []string{first}, []string{first})
	if !strings.Contains(string(recovered["sessions"]), `"content":"late"`) && !strings.Contains(string(recovered["sessions"]), `"content": "late"`) {
		t.Fatal("late message missing")
	}
	base = cursor(recovered)
	// Message-only edits must also be journaled, even if nothing touches
	// bot_sessions (e.g. status changes, card resolution, content repair).
	exec(ctx, db, "UPDATE session_messages SET content='edited' WHERE session_id=$1", first)
	edited := delta(p, base, "")
	assertOnly(edited, "sessions", "session_ids")
	sessions(edited, []string{first}, []string{first})
	if !strings.Contains(string(edited["sessions"]), "edited") {
		t.Fatal("message-only change missing")
	}
	base = cursor(edited)

	// Rollback and other users' changes produce no local business data.
	rollback, err := db.BeginTx(ctx, nil)
	must(err)
	exec(ctx, rollback, "UPDATE bot_sessions SET title='never' WHERE id=$1", first)
	must(rollback.Rollback())
	exec(ctx, db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','private')", id(), foreign)
	isolated := delta(p, base, "")
	assertOnly(isolated)
	if res := delta(other, base, ""); string(res["resync_required"]) != "true" {
		t.Fatal("foreign cursor accepted")
	}
	forced := delta(p, cursor(isolated), "&session_ids="+foreign)
	assertOnly(forced, "sessions", "session_ids")
	sessions(forced, []string{foreign}, []string{})

	// Ephemeral and durable node changes both refresh the entire host group.
	nodeOnly := delta(p, cursor(forced), "&domains=nodes")
	assertOnly(nodeOnly, "nodes", "bots", "onboarding")
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'device',$2,'phone',true,'ios')", p.UserID, p.Subject)
	nodeChanged := delta(p, cursor(nodeOnly), "")
	assertOnly(nodeChanged, "nodes", "bots", "onboarding")
	if !strings.Contains(string(nodeChanged["nodes"]), "device") {
		t.Fatal("node not projected")
	}
	// Unrelated durable changes share one request while retaining other
	// domains, especially conversation histories, on the client.
	exec(ctx, db, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES
		('worker.updated',$1,'worker',$2,'{}'),('schedule.updated',$1,'schedule',$2,'{}'),('connector.updated',$1,'connector',$2,'{}'),('notification.updated',$1,'notification',$2,'{}')`, p.UserID, id())
	modules := delta(p, cursor(nodeChanged), "")
	assertOnly(modules, "nodes", "onboarding", "bots", "workers", "schedules", "schedule_limits", "notifications")
	exec(ctx, db, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('task.updated',$1,'task',$2,'{}')`, p.UserID, id())
	relations := delta(p, cursor(modules), "")
	assertOnly(relations, "tasks")
	assertOnly(delta(p, cursor(relations), "&domains=tasks"), "tasks")
	// A toast is ephemeral feedback, not replayable workspace state.
	exec(ctx, db, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('toast',$1,'bot',$2,'{}')`, p.UserID, id())
	toast := delta(p, cursor(relations), "")
	assertOnly(toast)

	// A removed session is represented by its ID and an empty authoritative list.
	exec(ctx, db, "DELETE FROM bot_sessions WHERE id=$1", first)
	deleted := delta(p, cursor(toast), "")
	assertOnly(deleted, "sessions", "session_ids")
	sessions(deleted, []string{first}, []string{})
	base = cursor(deleted)

	stale, ok := decodeWorkspaceCursor(base, workspaceCursorAt(ctx, db, p.UserID))
	if !ok {
		t.Fatal("current cursor failed authentication")
	}
	stale.IssuedAt -= int64(workspaceCursorTTL / time.Second)
	decoded, err := base64.RawURLEncoding.DecodeString(base)
	must(err)
	decoded[0] ^= 1
	forged := base64.RawURLEncoding.EncodeToString(decoded)
	for _, invalid := range []string{"", "bad", stale.encode(), forged} {
		if body := delta(p, invalid, ""); len(body) != 3 || string(body["host_schema_version"]) != "1" || string(body["resync_required"]) != "true" {
			t.Fatalf("invalid cursor did not require resync: %v", body)
		}
	}
	// Oversized catch-up returns an explicit bounded fallback rather than a partial result.
	exec(ctx, db, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) SELECT 'session.updated',$1,'session',$2,'{}'::jsonb FROM generate_series(1,$3)`, p.UserID, second, workspaceDeltaLimit+1)
	if body := delta(p, base, ""); len(body) != 3 || string(body["host_schema_version"]) != "1" || string(body["resync_required"]) != "true" {
		t.Fatal("unbounded delta returned")
	}
	base = cursor(call(p, a.workspaceSnapshot, "/api/v1/workspace"))
	// Restoring/rebuilding a generation has the same explicit fallback.
	exec(ctx, db, "UPDATE workspace_sync_meta SET generation=gen_random_uuid()")
	if body := delta(p, base, ""); string(body["resync_required"]) != "true" {
		t.Fatal("old generation accepted")
	}
}

func TestWorkspaceDeltaPendingOwnerTaskEdits(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	ctx := context.Background()
	call := func(method, path, op, body string, want int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, method, "/api/v1"+path, op, body, false, want))
	}
	key := call("POST", "/tasks", "createTask", `{"title":"Review"}`, 201)["id"].(string)
	patch := func(body string, want int) map[string]any {
		return call("PATCH", "/tasks/"+key, "updateTask", body, want)
	}
	task := patch(`{"status":"needs-you"}`, 200)
	activity := task["activities"].([]any)[0].(map[string]any)
	session := activity["session_id"].(string)
	call("POST", "/sessions/"+session+"/read", "readChatSession", "", 200)
	// Neither an unrelated pending card nor another owner's same-ID task belongs in the delta.
	other := actor{Subject: "other", UserID: a.testOwner(t, "other")}
	tx(ctx, a.db, func(t *sql.Tx) {
		for owner, taskID := range map[actor]string{p: id(), other: key} {
			exec(ctx, t, `INSERT INTO items(user_id,id,title,status) VALUES($1,$2,'Other','needs-you')`, owner.UserID, taskID)
			a.askOwnerTask(ctx, t, owner, taskID)
		}
	})
	snapshot := func() map[string]any { return call("GET", "/workspace", "workspaceSnapshot", "", 200) }
	answer := func(version any, want int) {
		patch(fmt.Sprintf(`{"task_id":%q,"activity_id":%q,"expected_version":%v,"decision":"Yes","status":"done"}`, key, activity["id"], version), want)
	}
	full, version := snapshot(), task["version"]
	for _, edit := range []string{`{"title":"Revised"}`, `{"description":"Details"}`, `{"done_means":"Ready"}`} {
		task = patch(edit, 200)
		delta := call("GET", "/workspace/delta?since="+full["cursor"].(string), "workspaceDelta", "", 200)
		if !reflect.DeepEqual(delta["session_ids"], []any{session}) || len(delta["sessions"].([]any)) != 1 || delta["items"] != nil {
			t.Fatalf("wrong session delta: %v", delta["session_ids"])
		}
		answer(version, 409)
		full = snapshot()
		row := delta["sessions"].([]any)[0].(map[string]any)
		if !reflect.DeepEqual(delta["tasks"], full["tasks"]) ||
			!slices.ContainsFunc(full["sessions"].([]any), func(s any) bool { return reflect.DeepEqual(s, row) }) {
			t.Fatal("delta differs from snapshot after rejected stale answer")
		}
		msg := row["messages"].([]any)[0].(map[string]any)
		card := msg["question_card"].(map[string]any)
		if row["id"] != session || row["status"] != "idle" || row["unread_count"] != float64(0) || row["needs_you"] != true ||
			msg["card_status"] != nil || msg["id"] != activity["id"] || card["activity_id"] != activity["id"] || card["task_id"] != key ||
			card["title"] != task["title"] || card["description"] != task["description"] || card["version"] != task["version"] || card["version"] == version {
			t.Fatalf("stale or settled card: %v", row)
		}
		version = card["version"]
	}
	if !exists(ctx, a.db, "SELECT FROM notification_intents WHERE user_id=$1 AND visible_session_id=$2 HAVING count(*)=1", p.UserID, session) {
		t.Fatal("editing changed the number of reminders")
	}
	answer(version, 200)
	answer(version, 409)
}

func TestWorkspaceChangePruningPreservesLateCommits(t *testing.T) {
	db := connectorTestDB(t)
	must(migrate(db))
	ctx := context.Background()
	user := id()
	insert := `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('node.updated',$1,'node',$2,'{}')`
	exec(ctx, db, insert, user, "old")
	exec(ctx, db, insert, user, "pending")
	exec(ctx, db, "UPDATE event_outbox SET payload=NULL WHERE resource_id='old'")
	late, err := db.BeginTx(ctx, nil)
	must(err)
	defer late.Rollback()
	exec(ctx, late, insert, user, "late")
	// Checkpoint saw old, but cannot see the uncommitted late row. Simulate
	// passage of 30 minutes without sleeping and take a fresh valid cursor.
	exec(ctx, db, `UPDATE workspace_sync_meta SET checkpoint=pg_current_snapshot(),checkpoint_at=clock_timestamp()-interval '31 minutes'`)
	prior := workspaceCursorAt(ctx, db, user)
	must(late.Commit())
	must(pruneWorkspaceChanges(ctx, db))
	if !exists(ctx, db, "SELECT FROM event_outbox WHERE resource_id='pending' AND payload IS NOT NULL") || exists(ctx, db, "SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_id='old'") || !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_id='late'") {
		t.Fatal("pruning lost or retained the wrong changes")
	}
	selection := newWorkspaceSelection()
	tx(ctx, db, func(t *sql.Tx) {
		if !readWorkspaceChanges(ctx, t, prior, workspaceCursorAt(ctx, t, user), &selection) || !selection.domains["nodes"] {
			panic("late commit was not visible in delta")
		}
	})
}

func TestWorkspaceDeviceWorkersBeyondHistory(t *testing.T) {
	f := newCollaborationFixture(t)
	active := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,status)
		SELECT $1,md5(n::text),$2,'desk','codex','fixture','succeeded'
		FROM generate_series(1,501) AS n`, f.p.UserID, f.bots[0])
	check := func(want int, visible bool) {
		t.Helper()
		selection := newWorkspaceSelection()
		selection.add("workers")
		snapshot := map[string]any{}
		tx(f.ctx, f.a.db, func(q *sql.Tx) { f.a.readWorkspaceDomains(f.ctx, q, f.p, selection, snapshot) })
		var workers []struct{ ID string }
		must(json.Unmarshal(mustJSON(snapshot["workers"]), &workers))
		found := false
		for _, w := range workers {
			found = found || w.ID == active
		}
		if len(workers) != want || found != visible {
			t.Fatalf("got %d workers, oldest visible=%v", len(workers), found)
		}
	}
	check(501, true)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", active)
	check(500, false)
}
