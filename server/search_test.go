package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSearchSnippetCodePointOffsets(t *testing.T) {
	text := strings.Repeat("前", 180) + "😀飞书 飞书 12H " + strings.Repeat("后", 180)
	snippet, highlights := searchSnippet(text, []string{"飞书", "12h"})
	if utf8.RuneCountInString(snippet) > searchSnippetLimit || !strings.HasPrefix(snippet, "…") || !strings.HasSuffix(snippet, "…") {
		t.Fatal(snippet)
	}
	runes := []rune(snippet)
	var actual []string
	for _, h := range highlights {
		if h.Start < 0 || h.Start >= h.End || h.End > len(runes) {
			t.Fatal(h, snippet)
		}
		actual = append(actual, string(runes[h.Start:h.End]))
	}
	if !slices.Equal(actual, []string{"飞书", "飞书", "12H"}) || string(runes[highlights[0].Start-1]) != "😀" {
		t.Fatalf("wrong code point offsets: %v %v", highlights, actual)
	}
	// Overlapping terms are merged; a long term is clipped to visible text.
	snippet, highlights = searchSnippet("😀Ababa", []string{"aba", "bab"})
	if snippet != "😀Ababa" || !slices.Equal(highlights, []searchHighlight{{1, 6}}) {
		t.Fatal(snippet, highlights)
	}
	long := strings.Repeat("字", 200)
	snippet, highlights = searchSnippet("x"+long+"y", []string{long})
	if len([]rune(snippet)) > searchSnippetLimit || len(highlights) != 1 ||
		strings.Trim(snippet, "…") != string([]rune(snippet)[highlights[0].Start:highlights[0].End]) {
		t.Fatal(snippet, highlights)
	}
}

func TestSearchRedactsBeforeMatchingAndHighlighting(t *testing.T) {
	a := &app{runtimeSecret: "runtime-fixture-literal"}
	raw := "😀 Authorization: Basic opaque-basic-value password=opaque-password " +
		"Bearer opaque-bearer sk-secret123456789 密钥：opaque-chinese https://user:opaque-pass@example.test " +
		"runtime-fixture-literal -----BEGIN PRIVATE KEY-----\nopaque-unclosed-pem"
	safe := a.searchRedact(raw)
	for _, value := range []string{"opaque-basic-value", "opaque-password", "opaque-bearer", "sk-secret123456789", "opaque-chinese", "opaque-pass", "runtime-fixture-literal", "opaque-unclosed-pem"} {
		if strings.Contains(safe, value) {
			t.Fatalf("credential not redacted: %s in %s", value, safe)
		}
	}
	safe = a.searchRedact("sk-fixturelongsecret 😀关键字")
	snippet, ranges := searchSnippet(safe, []string{"关键字"})
	if len(ranges) != 1 || string([]rune(snippet)[ranges[0].Start:ranges[0].End]) != "关键字" {
		t.Fatal(snippet, ranges)
	}
}

func TestWorkspaceSearch(t *testing.T) {
	db := connectorTestDB(t)
	must(migrate(db))
	ctx := context.Background()
	a := &app{db: db, gatewayIP: "192.0.2.1", issuer: "https://identity.test", runtimeSecret: "runtime-fixture-secret", calls: map[string]callContext{}}
	owner, other := actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}, actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}
	for _, p := range []actor{owner, other} {
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
	}
	bot := func(p actor, key, name string) string {
		exec(ctx, db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,$3,'seed','seed.webp')", p.UserID, key, name)
		return key
	}
	alice, bob, deleting, deleted := bot(owner, id(), "甲"), bot(owner, id(), "乙"), bot(owner, id(), "删除中"), bot(owner, id(), "已删除")
	bot(other, alice, "同编号的其他账户成员")
	recent := time.Now().UTC().Truncate(time.Second)
	old := recent.Add(-72 * time.Hour)
	session := func(p actor, b, title string, channel any, when time.Time, closed bool) string {
		key := id()
		exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id,title,connector_kind,last_message_at,created_at,closed_at,last_message_preview,external_session_id)
			VALUES($1,$2,$3,$4,$5,$6,$6,CASE WHEN $7::boolean THEN $6::timestamptz ELSE NULL END,'摘要 Bearer hidden-preview-token','internal-session-marker')`,
			key, p.UserID, b, title, channel, when, closed)
		return key
	}
	msg := func(s, role, content string, when time.Time) string {
		key := id()
		exec(ctx, db, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input,thinking)
			VALUES($1,$2,$3,$4,$5,'{"prompt":"internal-queue-marker"}','internal-thinking-marker')`, key, s, role, content, when)
		return key
	}
	manual := session(owner, alice, "飞书 12小时旧记录", nil, old, false)
	feishu := session(owner, bob, "其他 飞书 12小时", "feishu", recent, true)
	wechat := session(owner, bob, "12小时后看飞书", "wechat", recent.Add(time.Hour), false)
	webhook := session(owner, alice, "飞书 12小时回调", "webhook", old.Add(time.Hour), true)
	deletingSession := session(owner, alice, "飞书 12小时删除中", nil, recent, false)
	deletingBotSession := session(owner, deleting, "飞书 12小时删除中成员", nil, recent, false)
	deletedBotSession := session(owner, deleted, "飞书 12小时已删除成员", nil, recent, false)
	foreign := session(other, alice, "飞书 12小时独享", nil, recent, false)

	first := msg(manual, "user", "😀飞书 12小时 P-001 skiff-server 8443", old)
	second := msg(feishu, "assistant", "飞书 12小时 SKIFF-SERVER", recent)
	third := msg(wechat, "user", "12小时后需要飞书", recent.Add(time.Hour))
	fourth := msg(webhook, "assistant", "飞书 12小时", old.Add(time.Hour))
	msg(manual, "user", "只讨论飞书", recent)
	for _, s := range []string{deletingSession, deletingBotSession, deletedBotSession, foreign} {
		msg(s, "assistant", "飞书 12小时 foreign-marker", recent)
	}
	exec(ctx, db, "UPDATE bot_sessions SET deleting_at=now() WHERE id=$1", deletingSession)
	exec(ctx, db, "UPDATE bots SET deleting_at=now() WHERE user_id=$1 AND id=$2", owner.UserID, deleting)
	exec(ctx, db, "UPDATE bots SET deleted_at=now() WHERE user_id=$1 AND id=$2", owner.UserID, deleted)
	wildPercent := msg(manual, "user", "literal 100% done", recent)
	wildUnderline := msg(manual, "user", "literal under_score", recent)
	wildSlash := msg(manual, "assistant", `literal C:\path`, recent)
	msg(manual, "user", "literal 100X done underXscore C:path", recent)
	credential := "sk-fixtureabcd123456 secret=private-value Bearer bearer-fixture-token authorization: Basic basic-fixture-token https://fixture-user:fixture-pass@example.test " +
		"-----BEGIN PRIVATE KEY-----\nfixture-private-key-data\n-----END PRIVATE KEY----- " + a.runtimeSecret
	secretMessage := msg(manual, "user", "安全关键词 "+credential+" "+strings.Repeat("边", 220), recent)
	msg(manual, "assistant", strings.Repeat("长", 300)+"😀边界词"+strings.Repeat("长", 300), recent)
	// A raw credential term must not produce a hit or change the count.
	msg(manual, "user", "unrelated password=only-hidden-needle", recent)
	msg(manual, "user", "unrelated password=已脱敏秘密", recent)

	group, direct, inherited, description, note, foreignProject := id(), id(), id(), id(), id(), id()
	exec(ctx, db, "INSERT INTO project_groups(user_id,id,name,context_note,updated_at) VALUES($1,$2,'飞书 12小时项目组','# 组归档',$3)", owner.UserID, group, recent)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name,description,created_at) VALUES($1,$2,'飞书','上线 12小时',$3)", owner.UserID, direct, old)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name,description,group_id,created_at) VALUES($1,$2,'飞书 12小时','子项目',$3,$4)", owner.UserID, inherited, group, old)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name,description,created_at) VALUES($1,$2,'部署','飞书 12小时 P-001',$3)", owner.UserID, description, recent)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name,context_note,created_at) VALUES($1,$2,'档案','# 共享 Markdown\n飞书 12小时 skiff-server',$3)", owner.UserID, note, recent)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name,context_note) VALUES($1,$2,'飞书 12小时','foreign-marker')", other.UserID, foreignProject)
	exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3),($1,$4,$5)", owner.UserID, direct, alice, description, deleting)
	exec(ctx, db, "INSERT INTO project_group_bots(user_id,group_id,bot_id) VALUES($1,$2,$3)", owner.UserID, group, bob)
	// A separately linked child also makes the group visible by that member.
	exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", owner.UserID, inherited, alice)

	requestRaw := func(p actor, rawQuery string, status int) searchResult {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/search?"+rawQuery, nil)
		req.RemoteAddr = a.gatewayIP + ":1234"
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": "searchWorkspace", "X-Gateway-Authenticated": "true",
			"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": p.Subject,
			"X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": p.Expires.Format(time.RFC3339Nano)} {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: want HTTP %d, got %d: %s", req.URL, status, w.Code, w.Body)
		}
		var r searchResult
		if status == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &r))
			if r.Messages == nil || r.Sessions == nil || r.Projects == nil {
				t.Fatal("result arrays must never be null")
			}
		}
		return r
	}
	request := func(p actor, query url.Values, status int) searchResult {
		t.Helper()
		return requestRaw(p, query.Encode(), status)
	}
	q := func(value, scope string, opts ...string) searchResult {
		t.Helper()
		v := url.Values{"q": {value}, "scope": {scope}}
		for i := 0; i < len(opts); i += 2 {
			v.Set(opts[i], opts[i+1])
		}
		return request(owner, v, 200)
	}
	messageIDs := func(result searchResult) []string {
		var ids []string
		for _, hit := range result.Messages {
			ids = append(ids, hit.MessageID)
		}
		return ids
	}
	messageMatch := func(query string, want ...string) {
		t.Helper()
		if got := messageIDs(q(query, "messages")); !slices.Equal(got, want) {
			t.Fatalf("%q messages: want %v got %v", query, want, got)
		}
	}

	result := q(" 飞书 12小时 ", "all")
	if result.Query != "飞书 12小时" || !slices.Equal(result.Terms, []string{"飞书", "12小时"}) ||
		!slices.Equal(messageIDs(result), []string{second, fourth, first, third}) {
		t.Fatal(result)
	}
	if result.Counts["messages"] != 4 || result.Counts["sessions"] != 4 || result.Counts["projects"] != 5 {
		t.Fatalf("incorrect safe total counts: %+v", result.Counts)
	}
	if result.Sessions[0].SessionID != webhook || result.Sessions[1].SessionID != manual || result.Sessions[2].SessionID != feishu || result.Sessions[3].SessionID != wechat {
		t.Fatal("incorrect session ranking", result.Sessions)
	}
	if result.Messages[0].ClosedAt == nil || result.Messages[2].CreatedAt.After(recent.Add(-24*time.Hour)) {
		t.Fatal("lost closed or historical session metadata")
	}
	if got := q("飞", "messages"); got.Counts["messages"] != 5 {
		t.Fatal(got)
	}
	messageMatch("skiff-SERVER", second, first)
	messageMatch("P-001 8443", first)
	messageMatch("%", wildPercent)
	messageMatch("_", wildUnderline)
	messageMatch(`\`, wildSlash)
	messageMatch("100%", wildPercent)
	messageMatch("under_score", wildUnderline)

	for _, c := range []struct {
		kind, message, session string
	}{{"manual", first, manual}, {"feishu", second, feishu}, {"wechat", third, wechat}, {"webhook", fourth, webhook}} {
		r := q("飞书 12小时", "all", "connector_kind", c.kind)
		if len(r.Messages) != 1 || r.Messages[0].MessageID != c.message || len(r.Sessions) != 1 || r.Sessions[0].SessionID != c.session || len(r.Projects) != 5 {
			t.Fatal(c, r)
		}
		if c.kind == "manual" && r.Messages[0].ConnectorKind != nil ||
			c.kind != "manual" && (r.Messages[0].ConnectorKind == nil || *r.Messages[0].ConnectorKind != c.kind) {
			t.Fatal(c, r)
		}
	}
	if r := q("飞书 12小时", "all", "bot_id", bob); !slices.Equal(messageIDs(r), []string{second, third}) ||
		len(r.Projects) != 2 || r.Projects[0].ID != inherited || r.Projects[1].ID != group {
		t.Fatal(r)
	}
	if r := q("飞书 12小时", "projects", "bot_id", alice); len(r.Projects) != 3 {
		t.Fatal(r)
	}
	if r := q("飞书", "all", "bot_id", deleting); r.Counts["messages"]+r.Counts["sessions"]+r.Counts["projects"] != 0 {
		t.Fatal(r)
	}

	if r := q("P-001", "projects"); len(r.Projects) != 2 || r.Projects[0].ID != direct || r.Projects[0].MatchedField != "code" ||
		r.Projects[1].ID != description || r.Projects[1].MatchedField != "description" {
		t.Fatal("exact code ranking", r)
	}
	for _, c := range []struct{ query, id, field string }{
		{"飞书", direct, "name"}, {"上线", direct, "description"}, {"共享 Markdown", note, "context_note"}, {"组归档", group, "context_note"}, {"PG-001", group, "code"},
	} {
		r := q(c.query, "projects")
		if len(r.Projects) == 0 || r.Projects[0].ID != c.id || r.Projects[0].MatchedField != c.field {
			t.Fatal(c, r)
		}
	}
	if r := q("飞书 12小时", "all", "limit", "1"); len(r.Messages) != 1 || len(r.Sessions) != 1 || len(r.Projects) != 1 ||
		!r.HasMore["messages"] || !r.HasMore["sessions"] || !r.HasMore["projects"] || r.Counts["messages"] != 4 {
		t.Fatal(r)
	}

	for _, query := range []string{"foreign-marker", "hidden-preview-token", "private-value", "bearer-fixture-token", "basic-fixture-token", "fixture-private-key-data", "fixture-pass", "runtime-fixture-secret", "fixtureabcd123456", "only-hidden-needle", "已脱敏", "internal-session-marker", "internal-queue-marker", "internal-thinking-marker"} {
		r := q(query, "all")
		if r.Counts["messages"]+r.Counts["sessions"]+r.Counts["projects"] != 0 {
			t.Fatalf("private/internal text matched: %s %+v", query, r.Counts)
		}
	}
	if r := q("安全关键词", "messages"); len(r.Messages) != 1 || r.Messages[0].MessageID != secretMessage ||
		strings.Contains(r.Messages[0].Snippet, "fixture") || !strings.Contains(r.Messages[0].Snippet, "[redacted]") {
		t.Fatal(r)
	}
	if r := q("边界词", "messages"); len(r.Messages) != 1 || len([]rune(r.Messages[0].Snippet)) > searchSnippetLimit {
		t.Fatal(r)
	} else {
		m := r.Messages[0]
		h := m.Highlights[0]
		if got := string([]rune(m.Snippet)[h.Start:h.End]); got != "边界词" {
			t.Fatal(got)
		}
	}
	for _, s := range result.Sessions {
		if strings.Contains(s.LastMessagePreview, "hidden-preview-token") {
			t.Fatal(s)
		}
	}
	isolated := request(other, url.Values{"q": {"飞书 12小时"}}, 200)
	if isolated.Counts["messages"] != 1 || isolated.Messages[0].SessionID != foreign || isolated.Counts["sessions"] != 1 ||
		isolated.Counts["projects"] != 1 || isolated.Projects[0].ID != foreignProject {
		t.Fatal(isolated)
	}
	for _, values := range []url.Values{
		{}, {"q": {"  "}}, {"q": {strings.Repeat("😀", 201)}}, {"q": {"飞书"}, "scope": {"invalid"}},
		{"q": {"飞书"}, "limit": {"0"}}, {"q": {"飞书"}, "limit": {"51"}}, {"q": {"飞书"}, "limit": {"1.5"}},
		{"q": {"飞书"}, "connector_kind": {"unknown"}}, {"q": {"飞书"}, "bot_id": {"bad-id"}}, {"q": {"\x00"}},
	} {
		request(owner, values, 400)
	}
	request(owner, url.Values{"q": {strings.Repeat("😀", 200)}}, 200)
	requestRaw(owner, "q=hello&scope=%zz", 400)
	request(owner, url.Values{"q": {"飞书"}, "scope": {"messages", "projects"}}, 400)
	for _, param := range []string{"scope", "limit", "connector_kind"} {
		request(owner, url.Values{"q": {"飞书"}, param: {""}}, 400)
	}
	// Equal relevance and timestamps always use ascending IDs, across sessions.
	tied := []string{msg(manual, "user", "tie-rank", recent), msg(feishu, "assistant", "tie-rank", recent)}
	slices.Sort(tied)
	messageMatch("tie-rank", tied...)
	exec(ctx, db, "UPDATE projects SET description=$3 WHERE user_id=$1 AND id=$2", owner.UserID, note, "项目安全词 token=project-secret-fixture")
	r := q("项目安全词", "projects")
	if len(r.Projects) != 1 || strings.Contains(r.Projects[0].Description, "project-secret-fixture") ||
		strings.Contains(r.Projects[0].Snippet, "project-secret-fixture") {
		t.Fatal(r)
	}
	if r := q("project-secret-fixture", "projects"); r.Counts["projects"] != 0 {
		t.Fatal(r)
	}
	bad := httptest.NewRecorder()
	a.handler().ServeHTTP(bad, httptest.NewRequest("GET", "/api/v1/search?q=飞书", nil))
	if bad.Code != 401 {
		t.Fatal(bad.Code)
	}

	turn := id()
	exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", manual, turn)
	ownerInput := msg(manual, "user", "主人当前提问", recent)
	exec(ctx, db, `UPDATE session_messages SET turn_id=$2,queue_input='{"owner_workbench":true}' WHERE id=$1`, ownerInput, turn)
	call := callContext{Actor: owner, Bot: alice, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: manual, Turn: turn, Until: owner.Expires}
	tool := func(c callContext, args any, status int) searchResult {
		t.Helper()
		token := id() + id()
		a.calls[token] = c
		req := httptest.NewRequest("POST", "/internal/tools/search_workspace", bytes.NewReader(mustJSON(args)))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("search_workspace want %d got %d: %s", status, w.Code, w.Body)
		}
		var result searchResult
		if status == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &result))
		}
		return result
	}
	if r := tool(call, map[string]any{"query": "飞书 12小时", "limit": 1}, 200); r.Counts["messages"] != 4 || len(r.Messages) != 1 || r.Messages[0].MessageID != second {
		t.Fatal(r)
	}
	for _, args := range []map[string]any{{"query": "飞", "limit": 11}, {"query": "飞", "limit": 0}, {"query": "飞", "limit": nil}, {"query": "飞", "user_id": other.UserID}, {"query": 123}, {"query": "飞", "scope": nil}, {"query": "飞", "scope": " "}} {
		tool(call, args, 400)
	}
	for _, change := range []func(*callContext){
		func(c *callContext) { c.Permission = "read_only"; c.External = true; c.Project = direct },
		func(c *callContext) { c.Permission = "full" },
		func(c *callContext) { c.Permission = "lookup_only" },
		func(c *callContext) { c.External = true },
		func(c *callContext) { c.External = true; c.IM = true },
		func(c *callContext) { c.Webhook = webhookTurn{ID: id(), Permission: "analyze_only"}; c.External = true },
		func(c *callContext) {
			c.Webhook = webhookTurn{ID: id(), Permission: "auto_dispatch"}
			c.External = true
		},
		func(c *callContext) { c.Project = direct },
		func(c *callContext) { c.Scheduled = true },
		func(c *callContext) { c.Collaboration = true },
		func(c *callContext) { c.Session = "" },
		func(c *callContext) { c.Turn = id() },
		func(c *callContext) { c.Actor.Subject = other.Subject },
	} {
		denied := call
		change(&denied)
		tool(denied, map[string]any{"query": "飞书"}, 403)
	}
	// A forwarded external message lands in a manual session but cannot
	// borrow the owner-only search capability.
	exec(ctx, db, `UPDATE session_messages SET queue_input='{"source":{"kind":"forward","channel":"feishu"}}' WHERE id=$1`, ownerInput)
	tool(call, map[string]any{"query": "飞书"}, 403)
	exec(ctx, db, "UPDATE session_messages SET queue_input='{}' WHERE id=$1", ownerInput)
	// Even an erroneously unmarked callback from a connector session is denied.
	exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", webhook, turn)
	connectorCall := call
	connectorCall.Session = webhook
	exec(ctx, db, "UPDATE session_messages SET turn_id=$2 WHERE id=$1", msg(webhook, "user", "外部提问", recent), turn)
	tool(connectorCall, map[string]any{"query": "飞书"}, 403)

	// Reject fully valid external grants as well as malformed ones; proving
	// the live connector and leased turn are valid rules out a false positive.
	for _, permission := range []string{"analyze_only", "auto_dispatch"} {
		connector, public, delivery, externalTurn := id(), id(), id(), id()
		externalSession := session(owner, alice, "外部事件", "webhook", recent, false)
		config := string(mustJSON(map[string]any{"inbound_enabled": true, "adapter": "standard", "permission": permission}))
		exec(ctx, db, `INSERT INTO connectors(user_id,id,kind,name,enabled,bot_id,public_id,inbound_secret_ciphertext,config)
			VALUES($1,$2,'webhook','合法入口',true,$3,$4,'connector-secret-marker',$5)`,
			owner.UserID, connector, alice, public, config)
		exec(ctx, db, "UPDATE bot_sessions SET connector_id=$2,status='running',active_turn_id=$3 WHERE id=$1", externalSession, connector, externalTurn)
		exec(ctx, db, `INSERT INTO bot_webhook_deliveries(id,webhook_id,user_id,bot_id,session_id,status,permission)
			VALUES($1,$2,$3,$4,$5,'running',$6)`, delivery, connector, owner.UserID, alice, externalSession, permission)
		external := call
		external.Session, external.Turn, external.External = externalSession, externalTurn, true
		external.Webhook = webhookTurn{ID: connector, DeliveryID: delivery, Permission: permission}
		if !webhookTurnValid(ctx, db, external.Webhook, owner, alice, externalSession, externalTurn, false) {
			t.Fatal("fixture is not a valid live Webhook")
		}
		tool(external, map[string]any{"query": "飞书"}, 403)
	}
	externalSession, connector, appID, externalTurn := session(owner, alice, "外部飞书", "feishu", recent, false), id(), id(), id()
	exec(ctx, db, `INSERT INTO connectors(user_id,id,kind,name,app_id,enabled,bot_id,secret_ciphertext)
		VALUES($1,$2,'feishu','合法飞书',$3,true,$4,'connector-secret-marker')`, owner.UserID, connector, appID, alice)
	exec(ctx, db, "UPDATE bot_sessions SET connector_id=$2,status='running',active_turn_id=$3 WHERE id=$1", externalSession, connector, externalTurn)
	exec(ctx, db, `INSERT INTO connector_inbox(user_id,connector_id,bot_id,session_id,external_chat_id,external_message_id,reply_id,sender_id,source_app_id,body,state,turn_id)
		VALUES($1,$2,$3,$4,'chat','message','reply','sender',$5,'外部消息','running',$6)`, owner.UserID, connector, alice, externalSession, appID, externalTurn)
	external := call
	external.Session, external.Turn, external.External, external.IM = externalSession, externalTurn, true, true
	if external.pass().direct || !exists(ctx, db, "SELECT"+activeSession, external.liveArgs()...) {
		t.Fatal("not a live external conversation")
	}
	tool(external, map[string]any{"query": "飞书"}, 403)
	if r := q("connector-secret-marker", "all"); r.Counts["messages"]+r.Counts["sessions"]+r.Counts["projects"] != 0 {
		t.Fatal(r)
	}
}

func TestSearchGroupUpdateTimestamp(t *testing.T) {
	f := newCollaborationFixture(t)
	key := id()
	old := time.Now().Add(-time.Hour)
	exec(f.ctx, f.a.db, "INSERT INTO project_groups(user_id,id,name,updated_at) VALUES($1,$2,'旧组名',$3)", f.p.UserID, key, old)
	patch := func(name string) time.Time {
		tx(f.ctx, f.a.db, func(t *sql.Tx) {
			f.a.updateProjectEntity(f.ctx, t, f.p, key, true, input{"name": jsonString(name)})
		})
		var updated time.Time
		must(f.a.db.QueryRow("SELECT updated_at FROM project_groups WHERE user_id=$1 AND id=$2", f.p.UserID, key).Scan(&updated))
		return updated
	}
	updated := patch("新组名")
	if !updated.After(old) || !updated.Equal(patch("新组名")) {
		t.Fatal("group content timestamp should change exactly when searchable content changes")
	}
}
