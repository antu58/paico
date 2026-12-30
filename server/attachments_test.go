package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type storedFixtureAttachment struct {
	attachmentObject
	content  []byte
	expected string
	holder   string
	retained bool
}

// Exercise the complete file-platform control/data API contract. The stack
// verifier separately uses a real file-service container, not this fixture.
type attachmentFileFixture struct {
	t                        *testing.T
	mu                       sync.Mutex
	objects                  map[string]*storedFixtureAttachment
	declarations             int
	failDeleteID             string
	avatar                   bool
	reads, releases, deletes int
}

func (f *attachmentFileFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func(message string) {
		f.t.Error(message)
		w.WriteHeader(400)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	namespace, clientID, keyPrefix := attachmentNamespace, "skiff-chat-attachments", "skiff-chat-"
	if f.avatar {
		namespace, clientID, keyPrefix = userAvatarNamespace, userAvatarClient, "skiff-user-avatar-"
	}
	if r.URL.Path == "/oauth2/token" {
		client, secret, ok := r.BasicAuth()
		if !ok || client != clientID || secret != "fixture-only" || r.FormValue("scope") != "file.seed" {
			fail("wrong attachment workload token request")
			return
		}
		jsonOut(w, 200, map[string]any{"access_token": "fixture-workload-token", "expires_in": 3600})
		return
	}
	if len(parts) < 2 || parts[0] != "v1" {
		fail("invalid file API path")
		return
	}
	var obj *storedFixtureAttachment
	if len(parts) > 2 {
		for _, v := range f.objects {
			if parts[2] == v.ID || parts[2] == v.UploadID || parts[2] == v.BatchID {
				obj = v
				break
			}
		}
	}
	auth := r.Header.Get("Authorization")
	if parts[1] == "uploads" {
		if obj == nil || auth != "Bearer fixture-upload-"+obj.ID {
			fail("invalid upload capability")
			return
		}
		switch {
		case len(parts) == 5 && parts[3] == "chunks" && r.Method == "PUT":
			chunk, err := io.ReadAll(r.Body)
			if err != nil || r.Header.Get("X-Chunk-SHA256") != digest(string(chunk)) || parts[4] != fmt.Sprint(len(obj.content)/(16<<10)) {
				fail("invalid upload chunk")
				return
			}
			obj.content = append(obj.content, chunk...)
			jsonOut(w, 200, map[string]any{})
		case len(parts) == 4 && parts[3] == "complete" && r.Method == "POST":
			if digest(string(obj.content)) != obj.expected || int64(len(obj.content)) != obj.Size {
				fail("attachment content was not byte-exact")
				return
			}
			obj.Status, obj.SHA256 = "COMPLETED", obj.expected
			jsonOut(w, 200, map[string]any{})
		default:
			fail("unexpected upload operation")
		}
		return
	}
	if len(parts) == 4 && parts[1] == "files" && parts[3] == "content" {
		if obj == nil {
			w.WriteHeader(404)
			return
		}
		if auth != "Bearer fixture-read-"+obj.ID || !obj.retained {
			fail("wrong attachment content capability or not permanently retained")
			return
		}
		f.reads++
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(obj.content))
		return
	}
	if auth != "Bearer fixture-workload-token" {
		fail("wrong attachment control credential")
		return
	}
	if len(parts) == 2 && parts[1] == "batches" && r.Method == "POST" {
		var declaration struct {
			Namespace      string                     `json:"namespace"`
			OriginalSource struct{ Reference string } `json:"originalSource"`
			Files          []struct {
				ItemKey, OriginalName, MimeType string
				SizeBytes                       int64
				ExpectedChecksum                struct{ Value string }
			} `json:"files"`
		}
		if json.NewDecoder(r.Body).Decode(&declaration) != nil || declaration.Namespace != namespace || len(declaration.Files) != 1 {
			fail("invalid attachment file declaration")
			return
		}
		file := declaration.Files[0]
		if r.Header.Get("Idempotency-Key") != keyPrefix+file.ItemKey {
			fail("idempotency key missing")
			return
		}
		obj = &storedFixtureAttachment{attachmentObject: attachmentObject{ID: id(), BatchID: id(), UploadID: id(), ItemKey: file.ItemKey, Size: file.SizeBytes, Status: "UPLOADING"}, expected: file.ExpectedChecksum.Value}
		obj.holder = attachmentHolder(file.ItemKey)
		if f.avatar {
			user := strings.TrimPrefix(declaration.OriginalSource.Reference, "skiff:user-avatar:")
			if !validID.MatchString(user) || file.MimeType != "image/png" || file.OriginalName != file.ExpectedChecksum.Value+".png" {
				fail("invalid avatar declaration metadata")
				return
			}
			obj.holder = userAvatarHolder(user, file.ExpectedChecksum.Value)
		}
		f.objects[obj.ID] = obj
		f.declarations++
		jsonOut(w, 201, map[string]any{"files": []any{map[string]any{"file": obj.attachmentObject, "upload": map[string]any{"id": obj.UploadID, "chunkSizeBytes": 16 << 10, "status": "OPEN"}, "uploadCredential": map[string]string{"token": "fixture-upload-" + obj.ID}}}})
		return
	}
	if obj == nil {
		w.WriteHeader(404)
		return
	}
	if len(parts) == 4 && parts[1] == "batches" && parts[3] == "complete" && r.Method == "POST" {
		if obj.Status != "COMPLETED" {
			fail("finalized batch before upload verification")
			return
		}
		jsonOut(w, 200, map[string]any{})
		return
	}
	if len(parts) == 3 && parts[1] == "files" && r.Method == "GET" {
		jsonOut(w, 200, obj.attachmentObject)
		return
	}
	if len(parts) == 4 && parts[1] == "files" && r.Method == "POST" {
		switch parts[3] {
		case "retain", "release":
			var body struct {
				Permanent bool
				Holder    string
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Holder != obj.holder {
				fail("retention holder does not match attachment")
				return
			}
			if parts[3] == "retain" {
				if !body.Permanent {
					fail("TTL retention is prohibited")
					return
				}
				obj.retained = true
				jsonOut(w, 200, map[string]any{})
			} else {
				obj.retained = false
				f.releases++
				w.WriteHeader(204)
			}
		case "read-credentials":
			jsonOut(w, 201, map[string]any{"token": "fixture-read-" + obj.ID, "expiresAt": time.Now().Add(time.Minute)})
		default:
			fail("unexpected file control operation")
		}
		return
	}
	if len(parts) == 3 && parts[1] == "files" && r.Method == "DELETE" {
		q := r.URL.Query()
		if obj.retained || q.Get("expectedBatchId") != obj.BatchID || q.Get("expectedUploadId") != obj.UploadID || q.Get("expectedNamespace") != namespace || q.Get("reason") == "" {
			fail("unsafe attachment deletion")
			return
		}
		if f.failDeleteID == obj.ID {
			w.WriteHeader(503)
			return
		}
		delete(f.objects, obj.ID)
		f.deletes++
		w.WriteHeader(204)
		return
	}
	fail("unexpected file platform request")
}

func (f *attachmentFileFixture) check(t *testing.T, count int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.objects) != count {
		t.Fatalf("expected %d file objects, got %d", count, len(f.objects))
	}
	for _, v := range f.objects {
		if !v.retained || v.Status != "COMPLETED" {
			t.Fatal("draft or sent attachment was not durably retained")
		}
	}
}

func TestSessionAttachmentsPostgres(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL attachment integration")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "attachments_test_" + id()
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for range 2 {
		if err = migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	if !exists(ctx, db, "SELECT 1 FROM schema_migrations WHERE version='001_initial.sql'") {
		t.Fatal("migration missing")
	}
	user, other, bot, otherBot, session, second := id(), id(), id(), id(), id(), id()
	exec(ctx, db, `INSERT INTO users(id,subject) VALUES($1,'attachment-owner'),($2,'attachment-other')`, user, other)
	seedTestHost(ctx, db, user, other)
	exec(ctx, db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Bot','file','bot.webp'),('fixture-host',$3,$4,'Other','file','bot.webp')`, user, bot, other, otherBot)
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id,is_main) VALUES($1,$3,$4,false),($2,$3,$4,true)`, session, second, user, bot)
	fixture := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	fileServer := httptest.NewServer(fixture)
	defer fileServer.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, fileServer.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", gatewayIP: "127.0.0.1", sourceSecret: digest(id()), calls: map[string]callContext{}}
	p := actor{UserID: user, Subject: "attachment-owner", Expires: time.Now().Add(time.Hour)}
	a.connectTestHost(t, p)
	a.connectTestHost(t, actor{UserID: other, Subject: "attachment-other", Expires: p.Expires})
	rt := setupQueueRuntime(t, a)
	rt.failOnce = map[string]bool{"retry": true, "retry-text-only": true}
	h := a.handler()
	call := func(method, route, op, owner string, body io.Reader, mimeType string, status int, ranges ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, route, body)
		r.RemoteAddr = "127.0.0.1:1234"
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": owner, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
			r.Header.Set(k, v)
		}
		r.Header.Set("Content-Type", mimeType)
		for _, interval := range ranges {
			r.Header.Add("Range", interval)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got HTTP %d, want %d", method, route, w.Code, status)
		}
		return w
	}
	owner := "attachment-owner"
	target := "fixture-host"
	upload := func(name string, content []byte, sess string, status int, clientID ...string) (attachmentMetadata, *httptest.ResponseRecorder) {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		part, err := form.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(content)
		if sess != "" {
			_ = form.WriteField("session_id", sess)
			_ = form.WriteField("bot_id", bot)
			_ = form.WriteField("target_node_id", target)
		}
		if len(clientID) > 0 {
			_ = form.WriteField("client_upload_id", clientID[0])
		}
		_ = form.Close()
		w := call("POST", "/api/v1/attachments", "uploadAttachment", owner, &b, form.FormDataContentType(), status)
		var meta attachmentMetadata
		if status == 201 {
			if json.Unmarshal(w.Body.Bytes(), &meta) != nil || meta.Source != "transferred" || meta.ID == "" || meta.Size != int64(len(content)) || meta.Filename != name || meta.ContentURL != "/api/v1/attachments/"+meta.ID+"/content" {
				t.Fatal("invalid attachment metadata")
			}
		}
		return meta, w
	}
	del := func(m attachmentMetadata, owner string, status int) {
		call("DELETE", "/api/v1/attachments/"+m.ID, "deleteAttachment", owner, nil, "", status)
	}
	get := func(m attachmentMetadata, owner string, status int) *httptest.ResponseRecorder {
		return call("GET", m.ContentURL, "readAttachment", owner, nil, "", status)
	}
	chat := func(session, bot, who, message string, ids []string, want int) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"client_message_id": id(), "message": message, "session_id": session, "attachment_ids": ids})
		return call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", who, bytes.NewReader(b), "application/json", want)
	}
	usage := func() int64 {
		var n int64
		must(db.QueryRow("SELECT coalesce(sum(size_bytes),0) FROM session_attachments WHERE user_id=$1", user).Scan(&n))
		return n
	}
	base := usage()
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aY1cAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	upload("unscoped.png", png, "", 400)
	target = "wrong-host"
	upload("wrong.png", png, session, 409)
	target = "fixture-host"
	owner = "attachment-other"
	upload("foreign.png", png, session, 404)
	owner = p.Subject
	exec(ctx, db, "UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id=$2", user, target)
	_, off := upload("offline.png", png, session, 409)
	if !strings.Contains(off.Body.String(), "PAI_HOST_OFFLINE") || exists(ctx, db, "SELECT FROM chat_uploads") {
		t.Fatal("offline host routed an upload")
	}
	exec(ctx, db, "UPDATE agent_nodes SET online=true WHERE user_id=$1 AND id=$2", user, target)
	fixture.check(t, 0)
	draft, _ := upload("pixel.png", png, session, 201, "retransmission-fixture")
	duplicate, _ := upload("pixel.png", png, session, 201, "retransmission-fixture")
	if duplicate.ID != draft.ID || fixture.declarations != 1 {
		t.Fatal("idempotent upload created duplicate storage")
	}
	upload("other.png", png, session, 409, "retransmission-fixture")
	for _, response := range []*httptest.ResponseRecorder{
		call("GET", "/api/v1/sessions/"+session+"/messages", "listChatSessionMessages", owner, nil, "", 200),
		call("GET", "/api/v1/workspace", "workspaceSnapshot", owner, nil, "", 200),
	} {
		if !strings.Contains(response.Body.String(), `"draft_attachments"`) || !strings.Contains(response.Body.String(), draft.ID) {
			t.Fatal("draft unavailable across client snapshots")
		}
	}
	fixture.check(t, 1)
	if draft.Kind != "image" || draft.MimeType != "image/png" || usage() != base+int64(len(png)) {
		t.Fatal("image type or size mismatch")
	}
	if !exists(ctx, db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND type='attachment.updated' AND payload->>'operation'='insert'`, user, draft.ID) {
		t.Fatal("upload notification missing")
	}
	w := get(draft, owner, 200)
	if !bytes.Equal(w.Body.Bytes(), png) || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("unsafe image content response")
	}
	get(draft, "attachment-other", 404)
	del(draft, "attachment-other", 404)
	del(draft, owner, 204)
	fixture.check(t, 0)
	if usage() != base {
		t.Fatal("cancel did not release attachment bytes")
	}
	upload("too-large.bin", make([]byte, maxAttachmentBytes+1), session, 413)
	fixture.check(t, 0)
	image, _ := upload("pixel.png", png, session, 201)
	chat(second, bot, owner, "", []string{image.ID}, 409)
	chat("", otherBot, "attachment-other", "", []string{image.ID}, 404)
	chat(session, bot, owner, "", []string{image.ID, image.ID}, 400)
	chat(session, bot, owner, "", []string{id(), id(), id(), id(), id(), id()}, 400)
	// Aggregate preflight must reject without reading any remote object or
	// marking the conversation running. These rows exercise only metadata.
	var over []string
	for range 3 {
		key := id()
		over = append(over, key)
		exec(ctx, db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind) VALUES($1,$2,$3,$4,$5,$6,$7,'oversized.png','image/png',$8,'image')`, key, user, bot, session, id(), id(), id(), maxAttachmentBytes)
	}
	if response := chat(session, bot, owner, "", over, 413); !strings.Contains(response.Body.String(), "CHAT_IMAGE_SIZE_EXCEEDED") {
		t.Fatal("missing aggregate image limit error")
	}
	for _, key := range over {
		if !exists(ctx, db, `SELECT 1 FROM session_attachments WHERE id=$1 AND message_id IS NULL`, key) {
			t.Fatal("preflight failure bound an attachment")
		}
		exec(ctx, db, `DELETE FROM session_attachments WHERE id=$1`, key)
	}
	checkStart := func(session, message string, ids ...string) {
		t.Helper()
		req := rt.next(message)
		if req.Session != session || len(req.start.Resources) != len(ids) {
			t.Fatal("wrong attachment scope")
		}
		for _, raw := range req.start.Resources {
			var r map[string]string
			if json.Unmarshal(raw, &r) != nil || r["path"] != "/managed/"+bot+"/sessions/"+session+"/"+req.start.CacheID+"/"+r["id"]+"/"+r["filename"] || r["mime_type"] == "" || len(r["sha256"]) != 64 {
				t.Fatal("incomplete host attachment")
			}
			if r["id"] == image.ID && (r["mime_type"] != "image/png" || r["sha256"] != digest(string(png))) {
				t.Fatal("wrong host image")
			}
		}
		for _, key := range ids {
			if !strings.Contains(req.Message, key) {
				t.Fatal("resource missing")
			}
		}
		for _, marker := range []string{"file_object_id", "isolated marker", "retry-original-attachment", "日志内容", base64.StdEncoding.EncodeToString(png)} {
			if strings.Contains(req.Message, marker) {
				t.Fatal("attachment bytes or storage identity leaked")
			}
		}
		queueEventually(t, func() bool {
			return exists(ctx, db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", session)
		})
	}
	response := chat(session, bot, owner, "", []string{image.ID}, 202)
	var turn struct {
		Message struct {
			Content     string
			Attachments []attachmentMetadata
		}
	}
	if json.Unmarshal(response.Body.Bytes(), &turn) != nil || turn.Message.Content != "" || len(turn.Message.Attachments) != 1 || turn.Message.Attachments[0].ID != image.ID {
		t.Fatal("pure image message was not serialized")
	}
	checkStart(session, "", image.ID)
	del(image, owner, 409)
	chat(session, bot, owner, "reuse", []string{image.ID}, 409)
	text := []byte(strings.Repeat("日志内容\n", 8000))
	file, _ := upload("note.log", text, second, 201)
	fileContent := get(file, owner, 200)
	if !bytes.Equal(fileContent.Body.Bytes(), text) || !strings.HasPrefix(fileContent.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("unsafe or incomplete file download")
	}
	part := call("GET", file.ContentURL, "readAttachment", owner, nil, "", 206, "bytes=19-63")
	if part.Header().Get("Content-Range") != fmt.Sprintf("bytes 19-63/%d", len(text)) || !bytes.Equal(part.Body.Bytes(), text[19:64]) || part.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("wrong attachment range or caching policy")
	}
	call("GET", file.ContentURL, "readAttachment", owner, nil, "", 416, "bytes=9999999-")
	call("GET", file.ContentURL, "readAttachment", owner, nil, "", 416, "bytes=1-2", "bytes=3-5")
	call("GET", file.ContentURL, "readAttachment", "attachment-other", nil, "", 404, "bytes=0-1")
	image2, _ := upload("second.png", png, second, 201)
	chat(second, bot, owner, "analyze this", []string{image2.ID, file.ID}, 202)
	checkStart(second, "analyze this", image2.ID, file.ID)
	// Replay the next direct message, with no new upload. The reference
	// must survive both routes, but must never become a reusable draft.
	var retainedTarget string
	for _, route := range []string{"split", "relay"} {
		t.Run(route, func(t *testing.T) {
			source := second
			if route == "relay" {
				source = session // Pure screenshot. Its session will be deleted below.
			}
			rt.hold(route)
			defer rt.release(route)
			chat(source, bot, owner, route, nil, 202)
			req := rt.next(route)
			f := topicTest{&collaborationFixture{t: t, ctx: ctx, a: a, p: p, origin: source, bots: []string{bot}, turn: req.Turn}}
			f.sender = f.cap(p, bot, source, req.Turn)
			var target string
			want := []attachmentMetadata{image2, file}
			if route == "split" {
				target = f.accept(f.propose(), 200)["session_id"].(string)
			} else {
				target = f.request("POST", "bots/"+bot+"/topics", map[string]string{"title": "灯光复核"}, 201)["id"].(string)
				brief := f.create(bot, "摘要")
				f.action("topics.send", map[string]any{"session_id": brief, "message": "只投递摘要"}, 200)
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND NOT queue_input ? 'topic_files'", brief)
				f.action("topics.send", map[string]any{"session_id": target, "message": "请看截图", "include_attachments": true}, 200)
				retainedTarget, want = target, []attachmentMetadata{image}
			}
			rt.release(route)
			queueEventually(t, func() bool {
				return exists(ctx, db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", source)
			})
			var page struct {
				Items []struct {
					Count       int `json:"attachment_count"`
					Attachments []attachmentMetadata
				}
			}
			raw := call("GET", "/api/v1/sessions/"+target+"/messages?message_limit=30", "listChatSessionMessages", owner, nil, "", 200)
			must(json.Unmarshal(raw.Body.Bytes(), &page))
			if len(page.Items) != 1 || page.Items[0].Count != len(want) || len(page.Items[0].Attachments) != len(want) || strings.Contains(raw.Body.String(), "file_object_id") {
				t.Fatal("missing or unsafe attachments on topic message")
			}
			for _, meta := range page.Items[0].Attachments {
				body := png
				if meta.ID == file.ID {
					body = text
				}
				if meta.ContentURL != "/api/v1/attachments/"+meta.ID+"/content" || !bytes.Equal(get(meta, owner, 200).Body.Bytes(), body) {
					t.Fatal("wrong attachment bytes")
				}
				get(meta, "attachment-other", 404)
				chat(target, bot, owner, "reuse", []string{meta.ID}, 409)
			}
			for _, meta := range want {
				if !strings.Contains(raw.Body.String(), meta.ID) {
					t.Fatal("missing source object")
				}
			}
			if route == "split" {
				call("DELETE", "/api/v1/sessions/"+target, "deleteChatSession", owner, nil, "", 204)
				get(image2, owner, 200)
				get(file, owner, 200)
			}
		})
	}
	chat(second, bot, owner, "follow up", nil, 202)
	checkStart(second, "follow up")
	fileOnly, _ := upload("file-only.txt", []byte("isolated marker"), second, 201)
	chat(second, bot, owner, "", []string{fileOnly.ID}, 202)
	checkStart(second, "", fileOnly.ID)
	messages := call("GET", "/api/v1/sessions/"+second+"/messages", "listChatSessionMessages", owner, nil, "", 200)
	workspace := call("GET", "/api/v1/workspace", "workspaceSnapshot", owner, nil, "", 200)
	for _, v := range []*httptest.ResponseRecorder{messages, workspace} {
		if !strings.Contains(v.Body.String(), `"transferred"`) || !strings.Contains(v.Body.String(), file.ID) || !strings.Contains(v.Body.String(), image2.ID) || strings.Contains(v.Body.String(), "file_object_id") {
			t.Fatal("attachment message serialization missing or leaked storage identity")
		}
	}
	call("DELETE", "/api/v1/sessions/"+second, "deleteChatSession", owner, nil, "", 409)
	fixture.check(t, 4)
	// Failed remote removal is not reported as success or allowed to drop the
	// DB reference. The released retention is restored for retry.
	meta := readAttachmentMeta(ctx, db, user, image.ID, false)
	fixture.mu.Lock()
	fixture.failDeleteID = meta.Object.ID
	fixture.mu.Unlock()
	call("DELETE", "/api/v1/sessions/"+session, "deleteChatSession", owner, nil, "", 503)
	fixture.check(t, 4)
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1", session) {
		t.Fatal("failed deletion removed session")
	}
	fixture.mu.Lock()
	fixture.failDeleteID = ""
	fixture.mu.Unlock()
	// A missing file is accepted on the next deletion (idempotent remote 404).
	fixture.mu.Lock()
	delete(fixture.objects, meta.Object.ID)
	fixture.mu.Unlock()
	if retainedTarget != "" {
		checkCleared := func() {
			raw := call("GET", "/api/v1/sessions/"+retainedTarget+"/messages", "listChatSessionMessages", owner, nil, "", 200).Body.String()
			if !strings.Contains(raw, image.Filename) || !strings.Contains(strings.ReplaceAll(raw, " ", ""), `"cleared":true`) || strings.Contains(raw, "content_url") {
				t.Fatal("relay exposed a removed attachment or lost its label")
			}
		}
		checkCleared()
		url := "/api/v1/sessions/" + session + "/history"
		version := platformObject(t, call("GET", url, "getSessionHistory", owner, nil, "", 200))["version"].(string)
		call("DELETE", url+"?version="+version, "clearSessionHistory", owner, nil, "", 200)
		if exists(ctx, db, "SELECT FROM session_messages WHERE session_id=$1", session) {
			t.Fatal("history still readable")
		}
	}
	call("DELETE", "/api/v1/sessions/"+session, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)
	get(image, owner, 404)
	if retainedTarget != "" {
		raw := call("GET", "/api/v1/sessions/"+retainedTarget+"/messages", "listChatSessionMessages", owner, nil, "", 200)
		if strings.Contains(raw.Body.String(), image.ID) || !strings.Contains(raw.Body.String(), `"attachment_count":0`) {
			t.Fatal("deleted source still projected in other chat")
		}
	}
	if exists(ctx, db, "SELECT 1 FROM session_attachments WHERE id=$1", image.ID) {
		t.Fatal("session attachments remained")
	}
	// A client abort while a model turn is running must not leave a second
	// persisted copy of its image/text in a deleted session's runtime history.
	cancelID := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, cancelID, user, bot)
	cancelImage, _ := upload("cancel.png", png, cancelID, 201)
	rt.hold("cancelled-turn")
	chat(cancelID, bot, owner, "cancelled-turn", []string{cancelImage.ID}, 202)
	blocked := rt.next("cancelled-turn")
	// A busy topic cannot be deleted as a side effect of interrupting a turn.
	call("DELETE", "/api/v1/sessions/"+cancelID, "deleteChatSession", owner, nil, "", 409)
	fixture.check(t, 4)
	call("POST", "/api/v1/sessions/"+cancelID+"/stop", "stopChatSession", owner, bytes.NewReader(mustJSON(map[string]string{"turn_id": blocked.Turn})), "application/json", 200)
	rt.aborted(blocked)
	call("DELETE", "/api/v1/sessions/"+cancelID, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)
	rt.release("cancelled-turn")
	if exists(ctx, a.db, "SELECT FROM session_messages WHERE session_id=$1", cancelID) {
		t.Fatal("deleted conversation history survived")
	}
	// Model failure binds the original message, but retry never creates
	// another attachment or user message, even if the response was lost.
	retrySession := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, retrySession, user, bot)
	retryFile, _ := upload("retry.txt", []byte("retry-original-attachment"), retrySession, 201)
	storedBytes := usage()
	failed := chat(retrySession, bot, owner, "retry", []string{retryFile.ID}, 202)
	checkStart(retrySession, "retry", retryFile.ID)
	var failedInfo struct {
		MessageID string `json:"message_id"`
	}
	if json.Unmarshal(failed.Body.Bytes(), &failedInfo) != nil || failedInfo.MessageID == "" || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed' AND error<>''`, failedInfo.MessageID) {
		t.Fatal("failed attachment turn not durable")
	}
	retryBody, _ := json.Marshal(map[string]string{"message_id": failedInfo.MessageID})
	retry := func(body []byte, status int) {
		call("POST", "/api/v1/sessions/"+retrySession+"/retry", "retryChatSession", owner, bytes.NewReader(body), "application/json", status)
	}
	retry(retryBody, 202)
	checkStart(retrySession, "retry", retryFile.ID)
	retry(retryBody, 200)
	if usage() != storedBytes || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, failedInfo.MessageID) || !exists(ctx, db, `SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1)=2`, retrySession) {
		t.Fatal("retry changed message or attachment identity, or invoked model twice")
	}
	// Text-only model requests likewise retry the original persisted message.
	textFailed := chat(retrySession, bot, owner, "retry-text-only", nil, 202)
	checkStart(retrySession, "retry-text-only")
	if json.Unmarshal(textFailed.Body.Bytes(), &failedInfo) != nil || failedInfo.MessageID == "" || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, failedInfo.MessageID) {
		t.Fatal("failed text message not marked")
	}
	textBody, _ := json.Marshal(map[string]string{"message_id": failedInfo.MessageID})
	retry(textBody, 202)
	checkStart(retrySession, "retry-text-only")
	call("DELETE", "/api/v1/sessions/"+retrySession, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)

	// Partial remote deletion must commit each prior object cleanup, while
	// retaining the failed object for safe retry of the owning session.
	partial := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, partial, user, bot)
	first, _ := upload("first.txt", []byte("first"), partial, 201)
	last, _ := upload("last.txt", []byte("last"), partial, 201)
	if first.ID > last.ID {
		first, last = last, first
	}
	lastMeta := readAttachmentMeta(ctx, db, user, last.ID, false)
	fixture.mu.Lock()
	fixture.failDeleteID = lastMeta.Object.ID
	fixture.mu.Unlock()
	beforePartial := usage()
	// A slow batch must not require a second database connection while
	// already holding the account lock.
	db.SetMaxOpenConns(1)
	call("DELETE", "/api/v1/sessions/"+partial, "deleteChatSession", owner, nil, "", 503)
	fixture.check(t, 4)
	if exists(ctx, db, `SELECT 1 FROM session_attachments WHERE id=$1`, first.ID) || !exists(ctx, db, `SELECT 1 FROM session_attachments WHERE id=$1 AND deleting`, last.ID) || beforePartial-usage() != first.Size {
		t.Fatal("partial deletion restored a dangling remote object reference or miscounted bytes")
	}
	get(first, owner, 404)
	get(last, owner, 404)
	fixture.mu.Lock()
	fixture.failDeleteID = ""
	fixture.mu.Unlock()
	call("DELETE", "/api/v1/sessions/"+partial, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)
	db.SetMaxOpenConns(0)
	unsent, _ := upload("unsent.txt", []byte("retain until explicit removal"), second, 201)
	fixture.check(t, 4)
	historyURL := "/api/v1/sessions/" + second + "/history"
	preview := platformObject(t, call("GET", historyURL, "getSessionHistory", owner, nil, "", 200))

	call("DELETE", historyURL+"?version="+preview["version"].(string), "clearSessionHistory", "attachment-other", nil, "", 403)
	call("DELETE", historyURL+"?version="+preview["version"].(string), "clearSessionHistory", owner, nil, "", 200)
	fixture.check(t, 0)
	for _, item := range []attachmentMetadata{unsent, file, image2, fileOnly} {
		get(item, owner, 404)
	}
	for _, response := range []*httptest.ResponseRecorder{
		call("GET", "/api/v1/sessions/"+second+"/messages", "listChatSessionMessages", owner, nil, "", 200),
		call("GET", "/api/v1/workspace", "workspaceSnapshot", owner, nil, "", 200),
	} {
		data := response.Body.String()
		if strings.Contains(data, "follow up") || strings.Contains(data, file.Filename) || strings.Contains(data, image2.Filename) || strings.Contains(data, fileOnly.Filename) || strings.Contains(data, unsent.ID) || strings.Contains(data, "/attachments/"+image2.ID) {
			t.Fatal("cleared history still exposed a message or file")
		}
	}
	fresh, _ := upload("next.png", png, second, 201)
	call("DELETE", historyURL+"?version="+preview["version"].(string), "clearSessionHistory", owner, nil, "", 409)
	get(fresh, owner, 200)
	batch := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, batch, user, bot)
	upload("another.png", png, batch, 201)
	fixture.check(t, 2)
	db.SetMaxOpenConns(1)
	call("DELETE", "/api/v1/bots/"+bot, "delete_bots", owner, nil, "", 204)
	db.SetMaxOpenConns(0)
	fixture.check(t, 0)
	get(unsent, owner, 404)
	if usage() != 0 || exists(ctx, db, "SELECT 1 FROM session_attachments WHERE user_id=$1 UNION ALL SELECT 1 FROM chat_uploads WHERE user_id=$1", user) {
		t.Fatal("member deletion did not release every attachment and runtime file")
	}
}

func TestAttachmentMediaSafety(t *testing.T) {
	if mime, kind := attachmentType([]byte("<svg xmlns='http://www.w3.org/2000/svg'><script/></svg>")); kind != "file" || strings.HasPrefix(mime, "image/") {
		t.Fatal("SVG must not become an inline image")
	}
}

func TestAttachmentFileAuthorization(t *testing.T) {
	t.Setenv("FILE_AUTH_TOKEN", strings.Repeat("t", 32))
	a := &app{issuer: "https://identity.test"}
	for _, tc := range []struct {
		principal, permission string
		allowed               bool
	}{
		{"workload:wld_skiff_avatar_seed", "file.file.upload", true},
		{"workload:wld_skiff_avatar_seed", "file.file.retain", true},
		{"workload:wld_skiff_avatar_seed", "file.file.manage", false},
		{attachmentWorkload, "file.file.upload", true},
		{attachmentWorkload, "file.file.retain", true},
		{attachmentWorkload, "file.file.manage", true},
		{attachmentWorkload, "other.permission", false},
		{userAvatarWorkload, "file.file.upload", true},
		{userAvatarWorkload, "file.file.retain", true},
		{userAvatarWorkload, "file.file.manage", true},
		{userAvatarWorkload, "other.permission", false},
		{"workload:wld_skiff_user_avatar_directory", "file.file.manage", false},
		{"workload:unknown", "file.file.manage", false},
	} {
		body, _ := json.Marshal(map[string]any{"principal": map[string]string{"issuer": a.issuer, "sub": tc.principal}, "service": "file", "permissions": []string{tc.permission}})
		r := httptest.NewRequest("POST", "/internal/v1/authorization/check", bytes.NewReader(body))
		r.Header.Set("X-Organization-Internal-Token", strings.Repeat("t", 32))
		r.Header.Set("X-Internal-Service", "file-service")
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		var response struct{ Allowed bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Allowed != tc.allowed {
			t.Fatalf("unexpected permission for %s / %s", tc.principal, tc.permission)
		}
	}
}
