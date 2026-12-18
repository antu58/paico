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
	"path/filepath"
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
		_, _ = w.Write(obj.content)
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
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud','attachment-owner','Cloud','cloud'),($2,'cloud','attachment-other','Cloud','cloud')`, user, other)
	exec(ctx, db, `INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Bot','file','bot.webp'),($3,$4,'Other','file','bot.webp')`, user, bot, other, otherBot)
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$3,$4),($2,$3,$4)`, session, second, user, bot)
	fixture := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	fileServer := httptest.NewServer(fixture)
	defer fileServer.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, fileServer.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	var received []struct {
		Message    string
		Images     []chatImage
		SessionKey string `json:"session_key"`
	}
	var receivedMu sync.Mutex
	var retryAttempts, textRetryAttempts int
	runtimeRoot := t.TempDir()
	runtimeStarted, releaseRuntime := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message    string
			Images     []chatImage
			SessionKey string `json:"session_key"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid runtime payload")
			w.WriteHeader(400)
			return
		}
		receivedMu.Lock()
		received = append(received, body)
		if strings.Contains(body.Message, "retry-text-only") {
			textRetryAttempts++
			if textRetryAttempts == 1 {
				receivedMu.Unlock()
				jsonOut(w, 503, map[string]string{"error": "fixture failure"})
				return
			}
		}
		if strings.Contains(body.Message, "retry-original-attachment") {
			retryAttempts++
			if retryAttempts == 1 {
				receivedMu.Unlock()
				jsonOut(w, 503, map[string]string{"error": "fixture failure"})
				return
			}
		}
		receivedMu.Unlock()
		if strings.Contains(body.Message, "cancelled-turn") {
			close(runtimeStarted)
			<-releaseRuntime
			// Simulate Claude writing its final history after the browser canceled
			// its HTTP request and another client deleted the session.
			dir := filepath.Join(runtimeRoot, user, "bots", bot, "rpc", body.SessionKey, "sessions")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Error(err)
			} else if err := os.WriteFile(filepath.Join(dir, "late.jsonl"), []byte("late attachment history"), 0600); err != nil {
				t.Error(err)
			}
		}
		jsonOut(w, 200, map[string]string{"text": "fixture analyzed attached content"})
	}))
	defer runtime.Close()
	defer releaseOnce.Do(func() { close(releaseRuntime) })
	a := &app{db: db, root: runtimeRoot, issuer: "https://identity.test", gatewayIP: "127.0.0.1", runtimeURL: runtime.URL, runtimeSecret: "fixture-runtime-only", calls: map[string]callContext{}}

	configureTestCLI(a)
	a.ensureBotFiles(user, bot, "Bot", "", "")
	a.ensureBotFiles(other, otherBot, "Other", "", "")
	h := a.handler()
	call := func(method, route, op, owner string, body io.Reader, mimeType string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, route, body)
		r.RemoteAddr = "127.0.0.1:1234"
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": owner, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
			r.Header.Set(k, v)
		}
		r.Header.Set("Content-Type", mimeType)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got HTTP %d, want %d: %.200s", method, route, w.Code, status, w.Body.String())
		}
		return w
	}
	owner := "attachment-owner"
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
		}
		if len(clientID) > 0 {
			_ = form.WriteField("client_upload_id", clientID[0])
		}
		_ = form.Close()
		w := call("POST", "/api/v1/attachments", "uploadAttachment", owner, &b, form.FormDataContentType(), status)
		var meta attachmentMetadata
		if status == 201 {
			if json.Unmarshal(w.Body.Bytes(), &meta) != nil || meta.ID == "" || meta.Size != int64(len(content)) || meta.Filename != name || meta.ContentURL != "/api/v1/attachments/"+meta.ID+"/content" {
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
		b, _ := json.Marshal(map[string]any{"message": message, "session_id": session, "attachment_ids": ids})
		return call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", who, bytes.NewReader(b), "application/json", want)
	}
	usage := func() cloudStorage { return a.cloudStorage(ctx, db, user) }
	base := usage()
	if base.QuotaBytes != defaultCloudQuotaBytes {
		t.Fatal("default quota not 5 GiB")
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aY1cAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	upload("unscoped.png", png, "", 400)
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
	if draft.Kind != "image" || draft.MimeType != "image/png" || usage().UsedBytes != base.UsedBytes+int64(len(png)) {
		t.Fatal("image type or quota mismatch")
	}
	if !exists(ctx, db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND type='attachment.updated' AND payload->>'operation'='insert'`, user, draft.ID) {
		t.Fatal("upload notification missing")
	}
	w := get(draft, owner, 200)
	if !bytes.Equal(w.Body.Bytes(), png) || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "private, max-age=3600" {
		t.Fatal("unsafe image content response")
	}
	get(draft, "attachment-other", 404)
	del(draft, "attachment-other", 404)
	del(draft, owner, 204)
	fixture.check(t, 0)
	if usage() != base {
		t.Fatal("cancel did not release exact quota")
	}
	exec(ctx, db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", user, base.UsedBytes+int64(len(png))-1)
	_, refused := upload("overflow.png", png, session, 413)
	if !strings.Contains(refused.Body.String(), quotaExceededCode) || fixture.declarations != 1 {
		t.Fatal("quota refusal created a file or omitted code")
	}
	exec(ctx, db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", user, base.QuotaBytes)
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
	response := chat(session, bot, owner, "", []string{image.ID}, 200)
	var turn struct {
		Messages []struct {
			Content     string
			Attachments []attachmentMetadata
		}
	}
	if json.Unmarshal(response.Body.Bytes(), &turn) != nil || len(turn.Messages) != 2 || turn.Messages[0].Content != "" || len(turn.Messages[0].Attachments) != 1 || turn.Messages[0].Attachments[0].ID != image.ID {
		t.Fatal("pure image message was not serialized")
	}
	del(image, owner, 409)
	chat(session, bot, owner, "reuse", []string{image.ID}, 409)
	text := []byte(strings.Repeat("日志内容\n", 8000))
	file, _ := upload("note.log", text, second, 201)
	fileContent := get(file, owner, 200)
	if !bytes.Equal(fileContent.Body.Bytes(), text) || !strings.HasPrefix(fileContent.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("unsafe or incomplete file download")
	}
	image2, _ := upload("second.png", png, second, 201)
	chat(second, bot, owner, "analyze this", []string{image2.ID, file.ID}, 200)
	chat(second, bot, owner, "follow up", nil, 200)
	fileOnly, _ := upload("file-only.txt", []byte("isolated marker"), second, 201)
	chat(second, bot, owner, "", []string{fileOnly.ID}, 200)
	receivedMu.Lock()
	if len(received) != 4 || len(received[0].Images) != 1 || received[0].Images[0].Data != base64.StdEncoding.EncodeToString(png) || len(received[1].Images) != 1 || !strings.Contains(received[1].Message, "UTF-8 content truncated") || !strings.Contains(received[1].Message, "日志内容") || received[1].SessionKey != received[2].SessionKey || !strings.Contains(received[3].Message, "isolated marker") {
		t.Error("wrong model input payload")
	}
	receivedMu.Unlock()
	messages := call("GET", "/api/v1/sessions/"+second+"/messages", "listChatSessionMessages", owner, nil, "", 200)
	workspace := call("GET", "/api/v1/workspace", "workspaceSnapshot", owner, nil, "", 200)
	for _, v := range []*httptest.ResponseRecorder{messages, workspace} {
		if !strings.Contains(v.Body.String(), file.ID) || !strings.Contains(v.Body.String(), image2.ID) || strings.Contains(v.Body.String(), "file_object_id") {
			t.Fatal("attachment message serialization missing or leaked storage identity")
		}
	}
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
	call("DELETE", "/api/v1/sessions/"+session, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)
	get(image, owner, 404)
	if exists(ctx, db, "SELECT 1 FROM session_attachments WHERE id=$1", image.ID) {
		t.Fatal("session attachments remained")
	}
	// A client abort while a model turn is running must not leave a second
	// persisted copy of its image/text in a deleted session's runtime history.
	cancelID := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, cancelID, user, bot)
	cancelImage, _ := upload("cancel.png", png, cancelID, 201)
	p := actor{UserID: user, Subject: owner, Expires: time.Now().Add(time.Hour)}
	cancelCtx, cancel := context.WithCancel(context.WithValue(ctx, contextKey{}, p))
	defer cancel()
	body, _ := json.Marshal(map[string]any{"session_id": cancelID, "message": "cancelled-turn", "attachment_ids": []string{cancelImage.ID}})
	r := httptest.NewRequest("POST", "/", bytes.NewReader(body)).WithContext(cancelCtx)
	r.SetPathValue("id", bot)
	done := make(chan struct{})
	go func() {
		defer close(done)
		recoverHTTP(http.HandlerFunc(a.plainChat)).ServeHTTP(httptest.NewRecorder(), r)
	}()
	select {
	case <-runtimeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not start")
	}
	cancel()
	call("DELETE", "/api/v1/sessions/"+cancelID, "deleteChatSession", owner, nil, "", 204)
	fixture.check(t, 3)
	releaseOnce.Do(func() { close(releaseRuntime) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runtime cleanup did not finish")
	}
	if _, err := os.Stat(a.chatRuntimePath(p, bot, cancelID)); !os.IsNotExist(err) {
		t.Fatal("deleted conversation's in-flight runtime history survived")
	}
	// Model failure binds the original message, but retry never creates
	// another attachment or user message, even if the response was lost.
	retrySession := id()
	exec(ctx, db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, retrySession, user, bot)
	retryFile, _ := upload("retry.txt", []byte("retry-original-attachment"), retrySession, 201)
	storedBytes := usage().UsedBytes
	failed := chat(retrySession, bot, owner, "retry", []string{retryFile.ID}, 503)
	var failedInfo struct {
		MessageID string `json:"message_id"`
	}
	if json.Unmarshal(failed.Body.Bytes(), &failedInfo) != nil || failedInfo.MessageID == "" || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed' AND error<>''`, failedInfo.MessageID) {
		t.Fatal("failed attachment turn not durable")
	}
	retryBody, _ := json.Marshal(map[string]string{"message_id": failedInfo.MessageID})
	for range 2 {
		call("POST", "/api/v1/sessions/"+retrySession+"/retry", "retryChatSession", owner, bytes.NewReader(retryBody), "application/json", 200)
	}
	receivedMu.Lock()
	attempts := retryAttempts
	receivedMu.Unlock()
	if attempts != 2 || usage().UsedBytes != storedBytes || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, failedInfo.MessageID) || !exists(ctx, db, `SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1)=2`, retrySession) {
		t.Fatal("retry changed message or attachment identity, or invoked model twice")
	}
	// Text-only model requests likewise retry the original persisted message.
	textFailed := chat(retrySession, bot, owner, "retry-text-only", nil, 503)
	if json.Unmarshal(textFailed.Body.Bytes(), &failedInfo) != nil || failedInfo.MessageID == "" || !exists(ctx, db, `SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, failedInfo.MessageID) {
		t.Fatal("failed text message not marked")
	}
	textBody, _ := json.Marshal(map[string]string{"message_id": failedInfo.MessageID})
	call("POST", "/api/v1/sessions/"+retrySession+"/retry", "retryChatSession", owner, bytes.NewReader(textBody), "application/json", 200)
	receivedMu.Lock()
	textAttempts := textRetryAttempts
	receivedMu.Unlock()
	if textAttempts != 2 {
		t.Fatal("text retry did not invoke original prompt")
	}
	// A tool can commit a pending relationship before its model reply fails.
	// Retrying the original turn preserves that exact actionable card.
	proposalTurn, proposalMessage := id(), id()
	proposal := projectRelationProposal{ProposalID: id(), Action: "create_and_link", Name: "Fixture project"}
	exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", retrySession, proposalTurn)
	tx(ctx, db, func(t *sql.Tx) {
		var bot string
		must(t.QueryRowContext(ctx, "SELECT bot_id FROM bot_sessions WHERE id=$1", retrySession).Scan(&bot))
		card := map[string]any{"kind": "project-relation", "relation": proposal}
		task := a.decisionTask(ctx, t, callContext{Actor: p, Bot: bot, Session: retrySession}, "proposal", card)
		insertDecision(ctx, t, p.UserID, retrySession, proposalTurn, task, id(), "", card, proposal, nil)
	})
	exec(ctx, db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input) VALUES($1,$2,'user','relation fixture','sending',$3,'{"owner_workbench":true}')`, proposalMessage, retrySession, proposalTurn)
	a.finishPlainChat(p, retrySession, proposalTurn, "", "", false)
	if !exists(ctx, db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you AND EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json->'proposal'->>'proposal_id'=$2) AND status='idle'`, retrySession, proposal.ProposalID) || !exists(ctx, db, `SELECT 1 FROM decisions WHERE session_id=$1 AND payload_json->'card'->'relation'->>'proposal_id'=$2`, retrySession, proposal.ProposalID) {
		t.Fatal("failed model reply lost pending relationship card")
	}
	retryProposal, _ := json.Marshal(map[string]string{"message_id": proposalMessage})
	call("POST", "/api/v1/sessions/"+retrySession+"/retry", "retryChatSession", owner, bytes.NewReader(retryProposal), "application/json", 200)
	if !exists(ctx, db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you AND EXISTS(SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json->'proposal'->>'proposal_id'=$2)
	AND (SELECT count(*) FROM decisions WHERE session_id=$1 AND payload_json->'card'->'relation'->>'proposal_id'=$2)=1`, retrySession, proposal.ProposalID) {
		t.Fatal("retry cleared or duplicated the pending relationship card")
	}
	cancelProposal, _ := json.Marshal(map[string]string{"proposal_id": proposal.ProposalID, "choice": "skip"})
	call("POST", "/api/v1/sessions/"+retrySession+"/project-relation", "answerProjectRelation", owner, strings.NewReader(decisionInput(db, retrySession, string(cancelProposal))), "application/json", 200)
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you", retrySession) {
		t.Fatal("canceled recovered relation still pending")
	}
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
	beforePartial := usage().UsedBytes
	// A slow batch must not require a second database connection while
	// already holding the account lock.
	db.SetMaxOpenConns(1)
	call("DELETE", "/api/v1/sessions/"+partial, "deleteChatSession", owner, nil, "", 503)
	fixture.check(t, 4)
	if exists(ctx, db, `SELECT 1 FROM session_attachments WHERE id=$1`, first.ID) || !exists(ctx, db, `SELECT 1 FROM session_attachments WHERE id=$1 AND deleting`, last.ID) || beforePartial-usage().UsedBytes != first.Size {
		t.Fatal("partial deletion restored a dangling remote object reference or miscounted quota")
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
	call("DELETE", "/api/v1/bots/"+bot, "delete_bots", owner, nil, "", 204)
	fixture.check(t, 0)
	get(unsent, owner, 404)
	if usage().UsedBytes != 0 || exists(ctx, db, "SELECT 1 FROM session_attachments WHERE user_id=$1", user) || !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='cloud_storage.updated'", user) {
		t.Fatal("member deletion did not release every attachment and runtime file")
	}
}

func TestAttachmentMediaSafety(t *testing.T) {
	if mime, kind := attachmentType([]byte("<svg xmlns='http://www.w3.org/2000/svg'><script/></svg>")); kind != "file" || strings.HasPrefix(mime, "image/") {
		t.Fatal("SVG must not become an inline image")
	}
	if textAttachment("bad.txt", "text/plain", []byte{0, 0xff}) || !textAttachment("example.go", "application/octet-stream", []byte("package main\n")) {
		t.Fatal("text attachment detection failed")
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
		recoverHTTP(http.HandlerFunc(a.fileAuthorization)).ServeHTTP(w, r)
		var response struct{ Allowed bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Allowed != tc.allowed {
			t.Fatalf("unexpected permission for %s / %s", tc.principal, tc.permission)
		}
	}
}
