package main

import (
	"bytes"
	"context"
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
	a := &app{sourceSecret: "runtime-fixture-literal"}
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
	a := &app{db: db, gatewayIP: "192.0.2.1", issuer: "https://identity.test", sourceSecret: "runtime-fixture-secret", calls: map[string]callContext{}}
	owner, other := actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}, actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}
	for _, p := range []actor{owner, other} {
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
	}
	bot := func(p actor, key, name string) string {
		seedTestHost(ctx, db, p.UserID)
		exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,$3,'seed','seed.webp')", p.UserID, key, name)
		return key
	}
	alice, bob, deleting, deleted := bot(owner, id(), "甲"), bot(owner, id(), "乙"), bot(owner, id(), "删除中"), bot(owner, id(), "已删除")
	bot(other, alice, "同编号的其他账户成员")
	recent := time.Now().UTC().Truncate(time.Second)
	old := recent.Add(-72 * time.Hour)
	session := func(p actor, b, title string, channel any, when time.Time, closed bool) string {
		key := id()
		exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id,title,connector_kind,last_message_at,created_at,closed_at,last_message_preview)
			VALUES($1,$2,$3,$4,$5,$6,$6,CASE WHEN $7::boolean THEN $6::timestamptz ELSE NULL END,'摘要 Bearer hidden-preview-token')`,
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
	fixture := "fixture" + strings.Repeat("a", 10)
	credential := "sk-" + fixture + " secret=private-value Bearer bearer-fixture-token authorization: Basic basic-fixture-token https://fixture-user:fixture-pass@example.test " +
		"-----BEGIN PRIVATE KEY-----\nfixture-private-key-data\n-----END PRIVATE KEY----- " + a.sourceSecret
	secretMessage := msg(manual, "user", "安全关键词 "+credential+" "+strings.Repeat("边", 220), recent)
	msg(manual, "assistant", strings.Repeat("长", 300)+"😀边界词"+strings.Repeat("长", 300), recent)
	// A raw credential term must not produce a hit or change the count.
	msg(manual, "user", "unrelated password=only-hidden-needle", recent)
	msg(manual, "user", "unrelated password=已脱敏秘密", recent)
	marked := msg(manual, "user", "private-source-marker", recent)
	exec(ctx, db, `UPDATE session_messages SET queue_input='{"sensitive":[]}' WHERE id=$1`, marked)

	archive, direct, exact, note, foreignTask := id(), id(), id(), id(), id()
	var code string
	must(db.QueryRow(`INSERT INTO items(user_id,id,bot_id,session_id,title,description,status) VALUES($1,$2,$3,$4,'飞书','上线 12小时','done') RETURNING code`, owner.UserID, direct, alice, manual).Scan(&code))
	exec(ctx, db, `INSERT INTO items(user_id,id,bot_id,title,description,summary,status) VALUES
	 ($1,$2,$3,'飞书 12小时','','','doing'),
	 ($1,$4,$3,'档案','','飞书 12小时 组归档','canceled'),
	 ($1,$5,$6,'部署','飞书 12小时 '||$7,'','done'),
	 ($1,$8,$6,'存档','','共享 Markdown 飞书 12小时 skiff-server','planned'),
	 ($9,$10,$6,'飞书 12小时','foreign-marker','','doing')`, owner.UserID, exact, bob, archive, id(), alice, code, note, other.UserID, foreignTask)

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
		a.toolTestHandler().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: want HTTP %d, got %d: %s", req.URL, status, w.Code, w.Body)
		}
		var r searchResult
		if status == 200 {
			must(json.Unmarshal(w.Body.Bytes(), &r))
			if r.Messages == nil || r.Sessions == nil || r.Tasks == nil {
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
	if result.Counts["messages"] != 4 || result.Counts["sessions"] != 4 || result.Counts["tasks"] != 5 {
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
	approval := msg(manual, "assistant", "测试审批内容", old)
	exec(ctx, db, `INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json)
		VALUES($1,$2,$3,1,$4,'agent-approval','test',$2,'test','{"card":{"kind":"agent-approval"}}')`, owner.UserID, approval, direct, manual)
	messageMatch(code+" 待你处理", approval)
	messageMatch("测试审批内容", approval)

	for _, c := range []struct {
		kind, message, session string
	}{{"manual", first, manual}, {"feishu", second, feishu}, {"wechat", third, wechat}, {"webhook", fourth, webhook}} {
		r := q("飞书 12小时", "all", "connector_kind", c.kind)
		if len(r.Messages) != 1 || r.Messages[0].MessageID != c.message || len(r.Sessions) != 1 || r.Sessions[0].SessionID != c.session || len(r.Tasks) != 5 {
			t.Fatal(c, r)
		}
		if c.kind == "manual" && r.Messages[0].ConnectorKind != nil ||
			c.kind != "manual" && (r.Messages[0].ConnectorKind == nil || *r.Messages[0].ConnectorKind != c.kind) {
			t.Fatal(c, r)
		}
	}
	if r := q("飞书 12小时", "all", "bot_id", bob); !slices.Equal(messageIDs(r), []string{second, third}) ||
		len(r.Tasks) != 2 || r.Tasks[0].ID != exact || r.Tasks[1].ID != archive {
		t.Fatal(r)
	}
	if r := q("飞书 12小时", "tasks", "bot_id", alice); len(r.Tasks) != 3 {
		t.Fatal(r)
	}
	if r := q("飞书", "all", "bot_id", deleting); r.Counts["messages"]+r.Counts["sessions"]+r.Counts["tasks"] != 0 {
		t.Fatal(r)
	}

	if r := q(strings.ToLower(code), "tasks"); len(r.Tasks) != 1 || r.Tasks[0].ID != direct || r.Tasks[0].Status != "done" || r.Tasks[0].SessionID != manual || r.Tasks[0].BotID != alice || r.Tasks[0].MatchedField != "code" || r.Tasks[0].Snippet != code || !slices.Equal(r.Tasks[0].Highlights, []searchHighlight{{0, len(code)}}) {
		t.Fatal("exact code ranking", r)
	}
	for _, c := range []struct{ query, id, field string }{
		{"飞书", direct, "title"}, {"上线", direct, "description"}, {"共享 Markdown", note, "summary"}, {"组归档", archive, "summary"},
	} {
		r := q(c.query, "tasks")
		if len(r.Tasks) == 0 || r.Tasks[0].ID != c.id || r.Tasks[0].MatchedField != c.field {
			t.Fatal(c, r)
		}
	}
	if r := q("飞书 12小时", "all", "limit", "1"); len(r.Messages) != 1 || len(r.Sessions) != 1 || len(r.Tasks) != 1 ||
		!r.HasMore["messages"] || !r.HasMore["sessions"] || !r.HasMore["tasks"] || r.Counts["messages"] != 4 {
		t.Fatal(r)
	}

	for _, query := range []string{"foreign-marker", "private-source-marker", "hidden-preview-token", "private-value", "bearer-fixture-token", "basic-fixture-token", "fixture-private-key-data", "fixture-pass", "runtime-fixture-secret", fixture, "only-hidden-needle", "已脱敏", "internal-session-marker", "internal-queue-marker", "internal-thinking-marker"} {
		r := q(query, "all")
		if r.Counts["messages"]+r.Counts["sessions"]+r.Counts["tasks"] != 0 {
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
		isolated.Counts["tasks"] != 1 || isolated.Tasks[0].ID != foreignTask {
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
	request(owner, url.Values{"q": {"飞书"}, "scope": {"messages", "tasks"}}, 400)
	for _, param := range []string{"scope", "limit", "connector_kind"} {
		request(owner, url.Values{"q": {"飞书"}, param: {""}}, 400)
	}
	// Equal relevance and timestamps always use ascending IDs, across sessions.
	tied := []string{msg(manual, "user", "tie-rank", recent), msg(feishu, "assistant", "tie-rank", recent)}
	slices.Sort(tied)
	messageMatch("tie-rank", tied...)
	exec(ctx, db, "UPDATE items SET description=$3 WHERE user_id=$1 AND id=$2", owner.UserID, note, "任务安全词 token=task-secret-fixture")
	r := q("任务安全词", "tasks")
	if len(r.Tasks) != 1 ||
		strings.Contains(r.Tasks[0].Snippet, "task-secret-fixture") {
		t.Fatal(r)
	}
	if r := q("task-secret-fixture", "tasks"); r.Counts["tasks"] != 0 {
		t.Fatal(r)
	}
	bad := httptest.NewRecorder()
	a.toolTestHandler().ServeHTTP(bad, httptest.NewRequest("GET", "/api/v1/search?q=飞书", nil))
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
		a.toolTestHandler().ServeHTTP(w, req)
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
		func(c *callContext) { c.Permission = "read_only"; c.External = true },
		func(c *callContext) { c.Permission = "full" },
		func(c *callContext) { c.Permission = "lookup_only" },
		func(c *callContext) { c.External = true },
		func(c *callContext) { c.External = true; c.IM = true },
		func(c *callContext) { c.RootOrigin = originWebhook },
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

	// Even a live legacy webhook turn has no callback authority.
	for _, permission := range []string{"analyze_only", "auto_dispatch"} {
		connector, public, delivery, externalTurn := id(), id(), id(), id()
		externalSession := session(owner, alice, "外部事件", "webhook", recent, false)
		config := string(mustJSON(map[string]any{"inbound_enabled": true, "adapter": "standard", "permission": permission}))
		exec(ctx, db, `INSERT INTO connectors(user_id,id,kind,name,enabled,bot_id,public_id,inbound_secret_ciphertext,config)
			VALUES($1,$2,'webhook','合法入口',true,$3,$4,'connector-secret-marker',$5)`,
			owner.UserID, connector, alice, public, config)
		exec(ctx, db, "UPDATE bot_sessions SET connector_id=$2,status='running',active_turn_id=$3 WHERE id=$1", externalSession, connector, externalTurn)
		exec(ctx, db, `INSERT INTO bot_webhook_deliveries(id,webhook_id,user_id,bot_id,session_id,status)
			VALUES($1,$2,$3,$4,$5,'running')`, delivery, connector, owner.UserID, alice, externalSession)
		external := call
		external.Session, external.Turn, external.External = externalSession, externalTurn, true
		external.RootOrigin = originWebhook
		tool(external, map[string]any{"query": "飞书"}, 403)
	}
	externalSession, connector, appID, externalTurn := session(owner, alice, "外部飞书", "feishu", recent, false), id(), id(), id()
	exec(ctx, db, `INSERT INTO connectors(user_id,id,kind,name,app_id,enabled,bot_id,secret_ciphertext)
		VALUES($1,$2,'feishu','合法飞书',$3,true,$4,'connector-secret-marker')`, owner.UserID, connector, appID, alice)
	exec(ctx, db, "UPDATE bot_sessions SET connector_id=$2,status='running',active_turn_id=$3 WHERE id=$1", externalSession, connector, externalTurn)
	exec(ctx, db, `INSERT INTO connector_inbox(user_id,connector_id,bot_id,session_id,external_chat_id,external_message_id,reply_id,sender_id,source_app_id,body,state)
		VALUES($1,$2,$3,$4,'chat','message','reply','sender',$5,'外部消息','waiting')`, owner.UserID, connector, alice, externalSession, appID)
	external := call
	external.Session, external.Turn, external.External, external.IM = externalSession, externalTurn, true, true
	if external.pass().direct || !exists(ctx, db, "SELECT"+activeSession, external.liveArgs()...) {
		t.Fatal("not a live external conversation")
	}
	tool(external, map[string]any{"query": "飞书"}, 403)
	if r := q("connector-secret-marker", "all"); r.Counts["messages"]+r.Counts["sessions"]+r.Counts["tasks"] != 0 {
		t.Fatal(r)
	}
}
