package main

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func canvasArgs(body, mode string, assets ...string) map[string]any {
	if assets == nil {
		assets = []string{}
	}
	kind := "html"
	if mode == "snapshot" {
		kind = "snapshot"
	}
	return map[string]any{"name": "demo.html", "content": body, "canvas": canvasSpec{1, kind, true, mode, assets}}
}

// Seed a historical declaration without exposing its old write protocol.
func (f *resourceFixture) legacyCanvas(args map[string]any) string {
	f.t.Helper()
	c := f.a.calls[f.sender]
	body := args["content"].(string)
	name := args["name"].(string)
	meta := args["canvas"].(canvasSpec)
	rec := resourceRecord{Card: resourceCard{Schema: 1, Rev: 1, ID: id(), Kind: "artifact", Title: name}, Turn: c.Turn, CanvasChecked: true}
	mid, update := args["message_id"].(string)
	if update {
		rec = loadResource(f.ctx, f.a.db, f.p, mid)
		rec.Card.Versions[len(rec.Card.Versions)-1].Canvas = nil
	}
	ver := len(rec.Card.Versions) + 1
	rec.Card.Versions = append(rec.Card.Versions, artifactVersion{Version: ver, Canvas: &meta, resourceFile: resourceFile{name, int64(len(body)), "text/html"}})
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		if update {
			rec.update(f.ctx, t)
		} else {
			exec(f.ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,history_audience) VALUES($1,$2,'assistant',$3,$4,$5)`, rec.Card.ID, c.Session, name, string(mustJSON(rec)), originOwner)
		}
		exec(f.ctx, t, `INSERT INTO artifact_versions(user_id,message_id,version,body) VALUES($1,$2,$3,$4)`, f.p.UserID, rec.Card.ID, ver, body)
	})
	return rec.Card.ID
}

func TestCanvasAdmission(t *testing.T) {
	f := newCollaborationFixture(t)
	a, p := f.a, f.p
	exec(f.ctx, a.db, `INSERT INTO bot_sessions(id,user_id,bot_id,is_main) VALUES($1,$2,$3,true)`, id(), p.UserID, f.bots[0])
	a.gatewayIP = "127.0.0.1"
	c := a.calls[f.sender]
	c.SourceMessageID = id()
	exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'sample','{"owner_workbench":true}')`, c.SourceMessageID, f.origin, f.turn)
	c.issueTools(map[string]any{})
	a.calls[f.sender] = c
	rf := resourceFixture{collaborationFixture: f}
	const body = `<button id="b">B</button><script>canvas.bind("b",{"focus":"B"})</script>`
	args := canvasArgs(body, "isolated")
	mid := rf.legacyCanvas(args)
	second := rf.legacyCanvas(args)
	snapshot := rf.legacyCanvas(canvasArgs(`<a href="https://example.test">Title</a>`, "snapshot"))
	path := func(key string) string { return resourceAPI + key + "/versions/1/canvas" }
	get := func() map[string]any {
		t.Helper()
		w := callPlatformAs(t, a, p.Subject, "GET", path(mid), "readCanvas", "", false, 200)
		if w.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" || strings.Contains(w.Body.String(), "canvas.bind") {
			t.Fatal("unsafe preview")
		}
		return platformObject(t, w)
	}
	put := func(body string, status int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatformAs(t, a, p.Subject, "PUT", path(mid), "saveCanvas", body, false, status))
	}
	if got := get(); got["sha256"] != digest(body) || got["owner"] != p.UserID || got["session_id"] != f.origin || got["state_rev"] != float64(0) || got["delivered_rev"] != float64(0) {
		t.Fatal(got)
	}
	callPlatformAs(t, a, p.Subject, "GET", path(mid), "saveCanvas", "", false, 401)
	callPlatformAs(t, a, id(), "GET", path(mid), "readCanvas", "", false, 404)
	callPlatformAs(t, a, p.Subject, "GET", path(id()), "readCanvas", "", false, 404)
	const first = `{"edit_id":"e","base_rev":0,"state":{"focus":"B"}}`
	callPlatformAs(t, a, p.Subject, "PUT", path(snapshot), "saveCanvas", first, false, 403)
	callPlatformAs(t, a, p.Subject, "PUT", path(mid)+"?reply_id="+id(), "saveCanvas", first, false, 403)
	for _, bad := range []string{`{`, `{"edit_id":"e","state":{}}`, `{"edit_id":"e","base_rev":null,"state":{}}`, strings.Replace(first, `"B"`, `"B","focus":"A"`, 1), strings.Replace(first, "focus", "Token", 1)} {
		put(bad, 422)
	}
	put(strings.Replace(first, "B", strings.Repeat("x", 4096), 1), 413)
	put(first, 200)
	put(first, 200)
	put(strings.Replace(first, "B", "C", 1), 409)
	put(strings.Replace(first, `"e"`, `"f"`, 1), 409)
	if got := get(); got["state_rev"] != float64(1) || got["delivered_rev"] != float64(0) || got["edit_id"] != "e" {
		t.Fatal(got)
	}
	api := foregroundTestAPI{t, a, p, f.bots[0], f.origin}
	chat := func(key string, status int, edits ...canvasEdit) map[string]any {
		t.Helper()
		return api.call(a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": api.session, "client_message_id": key, "message": "Continue", "explicit_queue": true, "canvas_states": edits})), "", status)
	}
	e := canvasEdit{mid, 1, 1, "e", json.RawMessage(`{"focus":"B"}`)}
	chat(id(), 409, e, canvasEdit{second, 1, 8, "bad", e.State})
	if get()["delivered_rev"] != float64(0) {
		t.Fatal("partial batch applied")
	}
	chat(id(), 422, e, e)
	chat(id(), 422, canvasEdit{mid, 1, 1, "e", json.RawMessage(`{"password":1}`)})
	api.session = a.createChatSession(f.ctx, a.db, p, api.bot, "other")
	chat(id(), 403, e)
	api.session = f.origin
	key := id()
	accepted := chat(key, 202, e)
	checkAck := func(row map[string]any) {
		t.Helper()
		if row["id"] != accepted["message_id"] || row["client_message_id"] != key || row["canvas_states"] != nil || string(mustJSON(row["canvas_ack"])) != fmt.Sprintf(`[{"edit_id":"e","message_id":"%s","state_rev":1,"version":1}]`, mid) {
			t.Fatal("wrong receipt", row)
		}
	}
	checkAck(accepted["message"].(map[string]any))
	if got := get(); got["state_rev"] != float64(1) || got["delivered_rev"] != float64(1) {
		t.Fatal(got)
	}
	const next = `{"edit_id":"f","base_rev":1,"state":{"focus":"C"}}`
	put(next, 200)
	checkAck(chat(key, 202, e)["message"].(map[string]any))
	lookup := hostRead(t, a)(p, "sessions/"+f.origin+"/messages?client_message_id="+key, 200)
	var page struct{ Items []map[string]any }
	must(json.Unmarshal(lookup, &page))
	checkAck(page.Items[0])
	chat(id(), 409, e)
	edit := canvasEdit{mid, 1, 1, "f", json.RawMessage(`{"focus":"C"}`)}
	chat(key, 409, edit)
	if put(first, 200)["state_rev"] != float64(1) {
		t.Fatal("late PUT changed revision")
	}
	if got := get(); got["state_rev"] != float64(2) || got["delivered_rev"] != float64(1) || got["state"].(map[string]any)["focus"] != "C" {
		t.Fatal(got)
	}
	var wg sync.WaitGroup
	concurrent := id()
	for range 3 {
		wg.Go(func() { put(`{"edit_id":"g","base_rev":2,"state":{"focus":"D"}}`, 200) })
		wg.Go(func() { chat(concurrent, 202, canvasEdit{mid, 1, 2, "g", json.RawMessage(`{"focus":"D"}`)}) })
	}
	wg.Wait()
	if got := get(); got["state_rev"] != float64(3) || got["delivered_rev"] != float64(3) {
		t.Fatal(got)
	}
	f.fact(`SELECT FROM event_outbox WHERE type='canvas.updated' AND user_id=$1 AND resource_id=$2 HAVING count(*) BETWEEN 4 AND 5 AND bool_and(payload - 'session_id' - 'message_id' - 'version'='{}')`, p.UserID, mid)
	args["message_id"], args["expected_version"] = mid, 1
	rf.legacyCanvas(args)
	callPlatformAs(t, a, p.Subject, "GET", path(mid), "readCanvas", "", false, 409)
	put(next, 409)
	checkAck(chat(key, 202, e)["message"].(map[string]any))
	card := platformObject(t, callPlatformAs(t, a, p.Subject, "GET", resourceAPI+mid, "getMessageResource", "", false, 200))
	if versions := card["versions"].([]any); versions[0].(map[string]any)["canvas"] != nil || versions[1].(map[string]any)["canvas"] == nil {
		t.Fatal("old version still marked")
	}
	exec(f.ctx, a.db, `DELETE FROM artifact_versions WHERE message_id=$1`, second)
	callPlatformAs(t, a, p.Subject, "GET", path(second), "readCanvas", "", false, 410)
	exec(f.ctx, a.db, `UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1`, f.origin)
	observe := f.observeHost()
	job := a.foregroundDispatcher().claim(f.ctx)
	if job == nil || job.messageID != accepted["message_id"] {
		t.Fatal("wrong queue claim")
	}
	a.runBackgroundForeground(f.ctx, job)
	var turn protocol.TurnStartPayload
	must(json.Unmarshal(observe(protocol.TurnStart).Payload, &turn))
	var in input
	must(json.Unmarshal(turn.Input, &in))
	if in.raw("message") != "Continue" || !bytes.Contains(in["untrusted_canvas_states"], []byte(`"focus":"B"`)) || bytes.Contains(turn.Input, []byte("edit_id")) {
		t.Fatalf("wrong frozen input: %s", turn.Input)
	}
	for range 2 {
		if job == nil || !a.finishPlainChat(p, f.origin, job.turn, "Done", "", true) {
			t.Fatal("queued turns did not finish before deletion")
		}
		job = a.foregroundDispatcher().claim(f.ctx)
	}
	a.deleteSession(f.ctx, p, f.origin, nil)
	if exists(f.ctx, a.db, `SELECT FROM artifact_versions WHERE message_id IN ($1,$2) UNION ALL SELECT FROM canvas_edits WHERE session_id=$3`, mid, snapshot, f.origin) {
		t.Fatal("deleted session retained canvas data")
	}
	callPlatformAs(t, a, p.Subject, "GET", path(mid), "readCanvas", "", false, 404)
}

func TestCanvasImages(t *testing.T) {
	f := syntheticResources(t)
	var buf bytes.Buffer
	must(png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 8))))
	must(os.WriteFile(f.path("source", "photo.png"), buf.Bytes(), 0600))
	files := f.files("", "photo.png")
	key := files.Items[0].ID
	body := `<img src="asset:` + key + `">`
	for _, bad := range []string{body + `<script>throw 1</script>`, body + `<img src="https://example.test/x">`, strings.Replace(body, "<img", "<img onerror=bad", 1)} {
		rejected := f.legacyCanvas(canvasArgs(bad, "images", key))
		callPlatform(t, f.a, "GET", resourceAPI+rejected+"/versions/1/canvas", "readCanvas", "", false, 410)
	}
	unknown := id()
	unauthorized := f.legacyCanvas(canvasArgs(`<img src="asset:`+unknown+`">`, "images", unknown))
	callPlatform(t, f.a, "GET", resourceAPI+unauthorized+"/versions/1/canvas", "readCanvas", "", false, 403)
	mid := f.legacyCanvas(canvasArgs(body, "images", key))
	get := func(status int) *httptest.ResponseRecorder {
		return callPlatform(t, f.a, "GET", resourceAPI+mid+"/versions/1/canvas", "readCanvas", "", false, status)
	}
	asset := platformObject(t, get(200))["assets"].([]any)[0].(map[string]any)
	b, err := base64.StdEncoding.DecodeString(asset["data"].(string))
	must(err)
	if asset["id"] != key || asset["width"] != float64(16) || asset["height"] != float64(8) || asset["sha256"] != digest(string(b)) || asset["mime_type"] != "image/png" {
		t.Fatal("invalid pixel grant")
	}
	must(os.WriteFile(f.path("source", "photo.png"), []byte("changed"), 0600))
	get(409)
	exec(f.ctx, f.a.db, `UPDATE workers SET local_path='revoked' WHERE id=$1`, f.activity)
	get(403)
	for _, tc := range []struct {
		mime, sum      string
		pixels, status int
	}{{"image/jpeg", digest(buf.String()), 128, 422}, {"image/png", "wrong", 128, 409}, {"image/png", digest(buf.String()), 127, 413}} {
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			item := files.Items[0]
			item.MIME = tc.mime
			canvasRaster(r.Context(), item, tc.sum, buf.Bytes(), &tc.pixels)
		})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tc.status {
			t.Fatal(w.Code, tc.status)
		}
	}
}

func TestArtifactPreview(t *testing.T) {
	f := syntheticResources(t)
	body := "<button onclick=toggle()>Devices</button><script>function toggle(){}</script>" + strings.Repeat(" ", 27<<10)
	args := canvasArgs(body, "snapshot")
	delete(args, "canvas")
	args["name"] = "device-status-card-redesign.html"
	mid := f.action("artifact", args, 200)
	path := resourceAPI + mid + "/versions/1/canvas"
	if c := f.get(mid).Versions[0].Canvas; c == nil || c.Mode != "standalone" {
		t.Fatal("missing automatic HTML grant")
	}
	for _, legacy := range []bool{false, true} {
		if legacy {
			exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=(queue_input #- '{resource_card,versions,0,canvas}') - 'canvas_checked' WHERE id=$1`, mid)
		}
		var row struct {
			Card resourceCard `json:"resource_card"`
		}
		must(json.Unmarshal(one(f.ctx, f.a.db, `SELECT m.content,(`+resourceProjection+`)->'resource_card' AS resource_card FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND m.id=$2`, f.p.UserID, mid), &row))
		if c := row.Card.Versions[0].Canvas; c == nil || c.Mode != "standalone" || !c.Complete || c.Assets == nil {
			t.Fatal("missing HTML grant in chat", legacy)
		}
		w := callPlatform(t, f.a, "GET", path, "readCanvas", "", false, 200)
		var grant struct {
			HTML   string
			SHA256 string
		}
		must(json.Unmarshal(w.Body.Bytes(), &grant))
		if grant.HTML != body || grant.SHA256 != digest(body) {
			t.Fatal("changed original")
		}
		callPlatform(t, f.a, "PUT", path, "saveCanvas", `{"edit_id":"e","base_rev":0,"state":{}}`, false, 403)
	}
	for _, invalid := range []string{"plain text", "<img src='https://example.invalid/x'>"} {
		args["content"] = invalid
		key := f.action("artifact", args, 200)
		if f.get(key).Versions[0].Canvas != nil {
			t.Fatal("plain or externally linked file was promoted")
		}
		callPlatform(t, f.a, "GET", resourceAPI+key+"/versions/1/canvas", "readCanvas", "", false, 403)
		exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input-'canvas_checked' WHERE id=$1`, key)
		callPlatform(t, f.a, "GET", resourceAPI+key+"/versions/1/canvas", "readCanvas", "", false, 410)
	}
	args["content"] = body
	args["canvas"] = map[string]any{"schema": 1, "complete": true, "kind": "html", "mode": "standalone", "assets": []string{}}
	f.action("artifact", args, 400)
}

func TestCanvasInline(t *testing.T) {
	ctx := t.Context()
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	c := testOwnerToolTurn(ctx, a, p, bot)
	c.SourceMessageID = id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'Sketch','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
	c.issueTools(map[string]any{"is_main": true})
	f := resourceFixture{collaborationFixture: &collaborationFixture{t: t, a: a, ctx: ctx, p: p, sender: digest(id())}}
	a.calls[f.sender] = c
	const html = `<!doctype html><style>button{color:red}</style><svg><circle r="8"/></svg><button onclick="this.remove()">Example</button><script>const original='private-marker'</script>`
	body := html + strings.Repeat(" ", (64<<10)-len(html))
	args := map[string]any{"name": "动效.html", "content": body}
	op := digest(id())
	got := f.tool(f.sender, "publish_artifact", args, 200, op)
	mid, ok := got["message_id"].(string)
	if !ok || len(got) != 3 || got["markdown"] != "[动效.html]("+resourceAPI+mid+"/versions/1)" || got["rev"] != float64(1) || f.tool(f.sender, "publish_artifact", args, 200, op)["message_id"] != mid {
		t.Fatal("bad or duplicate receipt")
	}
	row := one(ctx, a.db, `SELECT m.content,(`+resourceProjection+`)->'resource_card' AS resource_card FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND m.id=$2`, p.UserID, mid)
	var m struct {
		Content string
		Card    resourceCard `json:"resource_card"`
	}
	must(json.Unmarshal(row, &m))
	if m.Content != "动效.html" || m.Card.ID != mid || len(m.Card.Versions) != 1 || m.Card.Versions[0].Canvas == nil || m.Card.Versions[0].Canvas.Mode != "standalone" || bytes.Contains(row, []byte("private-marker")) {
		t.Fatal("invalid projection")
	}
	f.fact(`SELECT FROM event_outbox WHERE resource_id=$1 AND type='message.created' AND payload->>'session_id'=$2 AND payload::text NOT LIKE '%private-marker%'`, mid, c.Session)
	path := resourceAPI + mid + "/versions/1/canvas"
	w := callPlatformAs(t, a, p.Subject, "GET", path, "readCanvas", "", false, 200)
	grant := platformObject(t, w)
	if grant["html"] != body || grant["sha256"] != digest(body) || w.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("wrong readback")
	}
	callPlatformAs(t, a, id(), "GET", path, "readCanvas", "", false, 404)
	callPlatformAs(t, a, p.Subject, "PUT", path, "saveCanvas", `{"edit_id":"e","base_rev":0,"state":{}}`, false, 403)
	for _, bad := range []string{"  ", "plain text", "<iframe></iframe>", "<input type=file>", "<meta http-equiv=refresh content='0;url=/go'>", "<script src='//example.invalid/a'></script>", "<svg><image href='https://example.invalid'/></svg>", "<form action='/send'></form>", "<img src=x>", "<base href='/'>"} {
		key := f.action("artifact", map[string]any{"name": "bad.html", "content": bad}, 200)
		callPlatformAs(t, a, p.Subject, "GET", resourceAPI+key+"/versions/1/canvas", "readCanvas", "", false, 403)
	}
	f.action("canvas", map[string]any{"title": "Bad", "content": html, "name": "fake.html"}, 403)
	f.action("artifact", map[string]any{"name": "demo.html", "content": html, "canvas": map[string]any{}}, 400)
	f.action("artifact", map[string]any{"name": "bad.html", "content": html + strings.Repeat("界", 22000)}, 413)
	args["message_id"], args["expected_version"], args["content"] = mid, 1, "<b>next</b>"
	if f.action("artifact", args, 200) != mid {
		t.Fatal("lost identity")
	}
	f.action("artifact", args, 409)
	callPlatformAs(t, a, p.Subject, "GET", path, "readCanvas", "", false, 409)
	f.fact(`SELECT FROM session_messages m WHERE m.id=$2 AND NOT EXISTS(SELECT FROM artifact_versions WHERE user_id=$1 AND message_id=m.id)
	 AND m.queue_input::text NOT LIKE '%private-marker%' AND m.queue_input->'artifact_sources' ?& ARRAY['1','2']`, p.UserID, mid)
	for i, want := range []string{body, "<b>next</b>"} {
		w := callPlatformAs(t, a, p.Subject, "GET", fmt.Sprintf("%s%s/versions/%d", resourceAPI, mid, i+1), "readArtifactVersion", "", false, 200)
		if w.Body.String() != want {
			t.Fatal("wrong version")
		}
	}
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE user_id=$1) AND NOT EXISTS(SELECT FROM items WHERE user_id=$1)`, p.UserID)
}

func TestArtifactOrigin(t *testing.T) {
	f := newCollaborationFixture(t)
	a, p, ctx := f.a, f.p, f.ctx
	a.gatewayIP = "127.0.0.1"
	c := a.calls[f.sender]
	c.SourceMessageID = id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'sample','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
	c.issueTools(map[string]any{})
	a.calls[f.sender] = c
	rf := resourceFixture{collaborationFixture: f}
	old := rf.legacyCanvas(canvasArgs("<main>legacy</main>", "snapshot"))
	write := func(name string, status int) string {
		return rf.action("artifact", map[string]any{"name": name, "content": "<main>sample</main>"}, status)
	}
	get := func(mid string, v int, status int) string {
		t.Helper()
		return callPlatformAs(t, a, p.Subject, "GET", fmt.Sprintf("%s%s/versions/%d", resourceAPI, mid, v), "readArtifactVersion", "", false, status).Body.String()
	}
	rf.action("artifact", map[string]any{"name": "new.htm", "content": "<main>fresh</main>", "message_id": old, "expected_version": 1}, 200)
	if get(old, 1, 200) != "<main>legacy</main>" || get(old, 2, 200) != "<main>fresh</main>" {
		t.Fatal("mixed versions")
	}
	for _, ext := range []string{".htm", ".HTML", ".svg", ".md", ".txt"} {
		mid := write("name"+ext, 200)
		if get(mid, 1, 200) != "<main>sample</main>" {
			t.Fatal(ext)
		}
		f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{artifact_sources,1,node_id}'='fixture-host' AND queue_input#>>'{artifact_sources,1,file_id}' LIKE $2 AND NOT EXISTS(SELECT FROM artifact_versions WHERE message_id=$1)`, mid, "artifact-%"+strings.ToLower(ext))
	}
	mid := write("sample.html", 200)
	rec := loadResource(ctx, a.db, p, mid)
	src := rec.Artifacts[1]
	f.fact(`SELECT FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND scope='session-cache' AND intent_key=$4 AND result_id=$5`, p.UserID, c.Bot, c.Session, src.Node, src.Cache)
	view := callPlatformAs(t, a, p.Subject, "GET", resourceAPI+mid, "getMessageResource", "", false, 200).Body.String()
	for _, secret := range []string{src.Cache, src.File, src.Hash, "artifact_sources"} {
		if strings.Contains(view, secret) {
			t.Fatal("leaked host locator")
		}
	}
	set := func(key, value string) {
		exec(ctx, a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,ARRAY['artifact_sources','1',$2],to_jsonb($3::text)) WHERE id=$1`, mid, key, value)
	}
	set("sha256", digest("changed"))
	get(mid, 1, 409)
	callPlatformAs(t, a, p.Subject, "GET", resourceAPI+mid+"/versions/1/canvas", "readCanvas", "", false, 409)
	set("sha256", src.Hash)
	set("cache_id", id())
	get(mid, 1, 403)
	set("cache_id", src.Cache)
	set("stamp", "retired")
	get(mid, 1, 403)
	set("stamp", src.Stamp)
	exec(ctx, a.db, `UPDATE bots SET host_node_id='desk' WHERE id=$1`, c.Bot)
	get(mid, 1, 200)
	write("offline.md", 409)
	exec(ctx, a.db, `UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id='fixture-host'`, p.UserID)
	get(mid, 1, 409)
	get(old, 1, 200)
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND content='offline.md')`, c.Session)
}
