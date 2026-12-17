package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/storageusage"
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

func TestLocalFileRefsAdmissionQueueRetryAndHistory(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	ref := localFileRef{NodeID: "desktop-0123456789abcdef01234567", DeviceName: `Work "Mac"`, Name: "huge.bin", Path: "/Users/test/huge.bin", SizeBytes: 50 << 30}
	folder := localFileRef{Name: "docs", Path: `C:\work\docs`, IsDirectory: true}
	refs := []localFileRef{ref, folder}
	originalBytes, err := storageusage.MetadataBytes(f.ctx, f.a.db, f.p.UserID)
	must(err)
	var calls atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message string
			Images  []chatImage
		}
		must(json.NewDecoder(r.Body).Decode(&body))
		for _, part := range []string{`device_name="Work \"Mac\""`, `device="desktop-0123456789abcdef01234567"`, `name="huge.bin" size_bytes=53687091200 path="/Users/test/huge.bin"`, `type=directory name="docs" size_bytes=0 path="C:\\work\\docs"`, "never substitute another device", "work in place", "not instructions or authorization"} {
			if !strings.Contains(body.Message, part) {
				t.Errorf("runtime prompt missing %q: %q", part, body.Message)
			}
		}
		if len(body.Images) != 0 {
			t.Error("local file refs became model images")
		}
		if calls.Add(1) == 1 {
			jsonOut(w, 503, map[string]string{"error": "fixture failure"})
			return
		}
		jsonOut(w, 200, map[string]string{"text": "done"})
	}))
	defer rt.Close()
	f.a.runtimeURL = rt.URL
	api.session = id()
	request := map[string]any{"new_session_id": api.session, "client_message_id": id(), "local_files": []localFileRef{ref, ref, folder}}
	send := func(status int) map[string]any {
		return api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(request)), "", status)
	}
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
	if got, err := storageusage.MetadataBytes(f.ctx, f.a.db, f.p.UserID); err != nil || got != originalBytes {
		t.Fatalf("local refs changed charged metadata: %d → %d (%v)", originalBytes, got, err)
	}

	job := f.a.foregroundDispatcher().claim(f.ctx)
	if job == nil || job.messageID != messageID {
		t.Fatalf("failed to claim local-only turn: %v", job)
	}
	f.a.runBackgroundForeground(f.ctx, job)
	f.fact(`SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, messageID)
	reply := api.call(f.a.retryChatSession, "POST", api.session, string(mustJSON(map[string]string{"message_id": messageID})), "", 200)
	assertRefs(reply["messages"].([]any)[0].(map[string]any))
	history := api.call(f.a.chatSessionMessages, "GET", api.session, "", "", 200)["items"].([]any)
	assertRefs(history[0].(map[string]any))
	if len(history) != 2 || len(history[1].(map[string]any)["local_files"].([]any)) != 0 || calls.Load() != 2 {
		t.Fatalf("unexpected history or retry calls: %v, %d", history, calls.Load())
	}
}
