package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestLocalFileRefValidation(t *testing.T) {
	valid := localFileRef{NodeID: "desktop-0123456789abcdef01234567", DeviceName: strings.Repeat("派", 128), Name: strings.Repeat("字", 255), Path: "/" + strings.Repeat("文", 2047), SizeBytes: 1 << 40}
	win := localFileRef{Name: "Folder", Path: `D:\Project\Folder`, IsDirectory: true}
	asInput := func(v any) input { return input{"local_files": mustJSON(v)} }
	if got := parseLocalFiles(asInput([]localFileRef{valid, valid, win})); !reflect.DeepEqual(got, []localFileRef{valid, win}) {
		t.Fatalf("bad normalized refs: %v", got)
	}
	old := digest(string(mustJSON([]any{"hello", "queue", []string{}, input{}})))
	if hash := chatIntentHash("hello", "queue", nil, input{}, nil); hash != old {
		t.Fatal("changed fingerprint for historical messages")
	}
	for _, tc := range []struct {
		name string
		edit func(*localFileRef)
	}{
		{"unsafe device ID", func(f *localFileRef) { f.NodeID = "desktop/one" }},
		{"non-local device ID", func(f *localFileRef) { f.NodeID = "cloud" }},
		{"device length", func(f *localFileRef) { f.DeviceName += "X" }},
		{"device control", func(f *localFileRef) { f.DeviceName = "foo\nbar" }},
		{"name length", func(f *localFileRef) { f.Name += "X" }},
		{"empty name", func(f *localFileRef) { f.Name = "" }},
		{"name control", func(f *localFileRef) { f.Name = "a\r" }},
		{"path length", func(f *localFileRef) { f.Path += "X" }},
		{"path NUL", func(f *localFileRef) { f.Path = "/xx\x00" }},
		{"relative path", func(f *localFileRef) { f.Path = "../notes.txt" }},
		{"drive-relative path", func(f *localFileRef) { f.Path = `C:notes.txt` }},
		{"Windows root-relative path", func(f *localFileRef) { f.Path = `\notes.txt` }},
		{"negative size", func(f *localFileRef) { f.SizeBytes = -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := valid
			tc.edit(&ref)
			assertBadLocalFiles(t, asInput([]localFileRef{ref}))
		})
	}
	assertBadLocalFiles(t, asInput(make([]localFileRef, 11)))
	assertBadLocalFiles(t, asInput(map[string]string{"path": "/path"}))
	assertBadLocalFiles(t, asInput([]any{nil}))
}

func assertBadLocalFiles(t *testing.T, i input) {
	t.Helper()
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { parseLocalFiles(i) })).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("wanted 400, got %d %s", w.Code, w.Body)
	}
}

func TestChatReceiptScope(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, api.bot, "Other")
	file := localFileRef{NodeID: "fixture-host", DeviceName: "Desk", Source: "reference", Name: "doc.txt", Path: "/received/doc.txt", SizeBytes: 3}
	exec(f.ctx, f.a.db, `INSERT INTO chat_uploads(id,user_id,session_id,node_id,filename,size_bytes,sha256,saved_path)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id(), f.p.UserID, f.origin, file.NodeID, file.Name, file.SizeBytes, digest("abc"), file.Path)
	send := func(session string, status int) map[string]any {
		return api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": session, "client_message_id": id(), "delivery": "queue", "local_files": []localFileRef{file}})), "", status)
	}
	send(other, 409)
	file.SizeBytes++
	send(f.origin, 409)
	file.SizeBytes--
	accepted := send(f.origin, 202)
	f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{local_files,0,source}'='transferred'`, accepted["message_id"])
}

func TestLocalFileRefsAdmissionQueueRetryAndHistory(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	ref := localFileRef{Source: "reference", NodeID: "fixture-host", DeviceName: `Work "Mac"`, Name: "huge.bin", Path: "/Users/test/huge.bin", SizeBytes: 50 << 30}
	folder := localFileRef{Source: "reference", NodeID: "fixture-host", Name: "docs", Path: `C:\work\docs`, IsDirectory: true}
	refs := []localFileRef{ref, folder}
	var calls atomic.Int32
	queuePeers.Store(f.a, func(m protocol.Message, send func(protocol.Message) error) {
		var data protocol.TurnStartPayload
		must(json.Unmarshal(m.Payload, &data))
		var in struct {
			Files   []localFileRef `json:"local_files"`
			Message string
		}
		must(json.Unmarshal(data.Input, &in))
		if in.Message != "" || len(data.Resources) != 0 || !reflect.DeepEqual(in.Files, refs) {
			t.Error("local reference was rewritten or materialized")
		}
		reply, status := "done", "succeeded"
		if calls.Add(1) == 1 {
			status = "failed"
		}
		_ = send(hostEnvelope(protocol.TurnFinish, m, protocol.TurnFinishPayload{Seq: 1, Status: status, Text: &reply}))
	})
	t.Cleanup(func() { queuePeers.Delete(f.a) })
	api.session = id()
	request := map[string]any{"explicit_queue": true, "new_session_id": api.session, "client_message_id": id(), "local_files": []localFileRef{ref, ref, folder}}
	send := func(status int) map[string]any {
		return api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(request)), "", status)
	}
	for _, node := range []string{"desk", "worker", "foreign", ""} {
		bad := ref
		bad.NodeID = node
		request["local_files"] = []localFileRef{bad}
		send(409)
	}
	forged := ref
	forged.Source = "transferred"
	request["local_files"] = []localFileRef{forged, folder}
	accepted := send(202)
	messageID := accepted["message_id"].(string)
	assertRefs := func(row map[string]any) {
		t.Helper()
		var got []localFileRef
		must(json.Unmarshal(mustJSON(row["local_files"]), &got))
		if row["content"] != "" || !reflect.DeepEqual(got, refs) || len(row["attachments"].([]any)) != 0 {
			t.Fatalf("bad message projection: %v", row)
		}
	}
	assertRefs(accepted["message"].(map[string]any))
	request["local_files"] = refs
	if got := send(202); got["message_id"] != messageID {
		t.Fatal("replay admitted another message", got)
	}
	request["local_files"] = []localFileRef{{Name: ref.Name, Path: ref.Path, SizeBytes: ref.SizeBytes + 1}, folder}
	send(409)
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND queue_input->'local_files'=$2::jsonb AND attachment_count=0`, messageID, string(mustJSON(refs)))
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND title='huge.bin'`, api.session)
	f.fact(`SELECT 1 WHERE NOT EXISTS (SELECT FROM session_attachments WHERE user_id=$1)`, f.p.UserID)

	job := f.a.foregroundDispatcher().claim(f.ctx)
	if job == nil || job.messageID != messageID {
		t.Fatalf("failed to claim local-only turn: %v", job)
	}
	f.a.runBackgroundForeground(f.ctx, job)
	queueEventually(t, func() bool {
		return exists(f.ctx, f.a.db, `SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, messageID)
	})
	reply := api.call(f.a.retryChatSession, "POST", api.session, string(mustJSON(map[string]string{"message_id": messageID})), "", 202)
	assertRefs(reply["message"].(map[string]any))
	api.waitReply(messageID, "done")
	history := api.call(f.a.chatSessionMessages, "GET", api.session, "", "", 200)["items"].([]any)
	assertRefs(history[0].(map[string]any))
	if len(history) != 2 || len(history[1].(map[string]any)["local_files"].([]any)) != 0 || calls.Load() != 2 {
		t.Fatalf("unexpected history or retry calls: %v, %d", history, calls.Load())
	}
}

func TestHostAttachmentText(t *testing.T) {
	f := newCollaborationFixture(t)
	files := httptest.NewServer(&attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}})
	defer files.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, files.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	next := f.observeHost()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	key := api.upload("Paste-00000000-0000-4000-a000-000000000000.txt", strings.Repeat("界", 5000)+"TAIL")
	api.send("check", "queue", []string{key}, 202)
	m := next(protocol.TurnStart)
	var start protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &start))
	if !strings.Contains(string(start.Input), "upload-"+key) || strings.Contains(string(start.Input), "TAIL") {
		t.Fatal("missing attachment text handle")
	}
	auditHost(t, m, next, `
 const ref=input.text_uploads[0];
 if (!results.length) return call("context.read",{message_id:ref.message_id,offset:5000});
 if (results.length===1) return call("context.read",{message_id:"upload-"+"0".repeat(32)});
 `, "", "permission_denied")
}

func TestHostTextUpload(t *testing.T) {
	f := newCollaborationFixture(t)
	next := f.observeHost()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	key := id()
	name := "Paste-00000000-0000-4000-a000-000000000000.txt"
	text := strings.Repeat("界", 5000) + "TAIL"
	file := localFileRef{NodeID: "fixture-host", Name: name, Path: "/received/" + key + "/" + name, SizeBytes: int64(len(text))}
	exec(f.ctx, f.a.db, `INSERT INTO chat_uploads(id,user_id,session_id,node_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, key, f.p.UserID, f.origin, file.NodeID, file.Name, file.SizeBytes, digest(text), file.Path)
	api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": f.origin, "client_message_id": id(), "delivery": "queue", "local_files": []localFileRef{file}})), "", 202)
	m := next(protocol.TurnStart)
	var start protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &start))
	if !strings.Contains(string(start.Input), "upload-"+key) || strings.Contains(string(start.Input), "TAIL") {
		t.Fatal("missing scoped text handle")
	}
	auditHost(t, m, next, `
 const ref=input.text_uploads[0];
 if (!results.length) return call("context.read",{message_id:ref.message_id,offset:5000});
 if (results.length===1) return call("context.read",{message_id:"upload-"+"0".repeat(32)});
 `, "", "permission_denied")
}
