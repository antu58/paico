package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUploadTargetProjectionAndDeletion(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	initial := api.call(f.a.workspaceSnapshot, "GET", "", "", "", 200)
	if initial["default_upload_node_id"] != nil {
		t.Fatal("unexpected upload default")
	}
	patch := func(node string, want int) {
		res := api.call(f.a.updateUploadTarget, "PATCH", "", string(mustJSON(map[string]string{"node_id": node})), "", want)
		if want == 200 && res["default_upload_node_id"] != node {
			t.Fatal(res)
		}
	}
	patch("desk", 404)
	patch("browser-x", 400)
	patch("", 400)
	exec(f.ctx, f.a.db, `UPDATE agent_nodes SET supports_file_transfer=true WHERE id='desk'`)
	exec(f.ctx, f.a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_file_transfer) VALUES($1,'phone',$2,'Phone','ios',true),($1,'linux',$2,'Linux','server',true)`, f.p.UserID, f.p.Subject)
	other := id()
	exec(f.ctx, f.a.db, `INSERT INTO users(id,subject) VALUES($1,$1)`, other)
	exec(f.ctx, f.a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_file_transfer) VALUES($1,'foreign',$1,'Other','desktop',true)`, other)
	patch("phone", 404)
	patch("foreign", 404)
	patch("linux", 200)
	patch("cloud", 404)
	patch("desk", 200) // offline but registered
	ctx := context.WithValue(f.ctx, contextKey{}, f.p)
	r := httptest.NewRequest("GET", "/?since="+url.QueryEscape(initial["cursor"].(string)), nil).WithContext(ctx)
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(f.a.workspaceDelta)).ServeHTTP(w, r)
	var delta map[string]any
	if json.Unmarshal(w.Body.Bytes(), &delta) != nil || delta["default_upload_node_id"] != "desk" {
		t.Fatal(w.Body.String())
	}
	for _, node := range []string{"linux", "desk"} {
		r = httptest.NewRequest("DELETE", "/", nil).WithContext(ctx)
		r.SetPathValue("nodeId", node)
		w = httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.deleteNode)).ServeHTTP(w, r)
		if w.Code != 204 {
			t.Fatal(w.Body.String())
		}
		want := "desk"
		if node == "desk" {
			want = ""
		}
		f.fact(`SELECT 1 FROM users WHERE id=$1 AND coalesce(default_upload_node_id,'')=$2`, f.p.UserID, want)
	}
	f.fact(`SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND user_id=$1 AND type='profile.updated' HAVING count(*)=3`, f.p.UserID)
}

func TestCloudUploadsOwnerLeaseQuotaAndReceipt(t *testing.T) {
	f := newCollaborationFixture(t)
	secret := id() + id()
	t.Setenv("CLOUD_NODE_SECRET", secret)
	var status, calls atomic.Int32
	status.Store(201)
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		data, err := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/internal/cloud-uploads" || r.Header.Get("Authorization") != "Bearer "+secret || q.Get("user_id") != f.p.UserID || q.Get("session_id") != f.origin || q.Get("filename") != "表 +.pdf" || err != nil || string(data) != "test" {
			t.Error("bad upload request")
		}
		f.a.leases.Lock()
		if f.a.leases.byUser[f.p.UserID] == nil {
			t.Error("missing storage lease")
		}
		f.a.leases.Unlock()
		if status.Load() != 201 {
			w.WriteHeader(int(status.Load()))
			return
		}
		if err := f.a.storeReport(f.ctx, f.p.UserID, "worker", 1, 4); err != nil {
			t.Error(err)
		}
		jsonOut(w, 201, map[string]any{"filename": "表 + (1).pdf", "virtual_path": "/uploads/" + f.origin + "/表 + (1).pdf", "size_bytes": 4})
	}))
	defer node.Close()
	f.a.cloudUploadURL = node.URL + "/internal/cloud-uploads"
	content := "test"
	send := func(name, session, bot, uploadID string) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		part, err := m.CreateFormFile("file", name)
		must(err)
		_, err = part.Write([]byte(content))
		must(err)
		must(m.WriteField("client_upload_id", uploadID))
		must(err)
		must(m.WriteField("session_id", session))
		must(m.WriteField("bot_id", bot))
		must(m.Close())
		r := httptest.NewRequest("POST", "/", &b).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		r.Header.Set("Content-Type", m.FormDataContentType())
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.uploadCloudFile)).ServeHTTP(w, r)
		return w
	}
	uploadID := ""
	upload := func(name, session, bot string, want int) map[string]any {
		t.Helper()
		w := send(name, session, bot, uploadID)
		if w.Code != want {
			t.Fatalf("want %d got %d %s", want, w.Code, w.Body)
		}
		var res map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &res))
		f.a.leases.Lock()
		defer f.a.leases.Unlock()
		if f.a.leases.byUser[f.p.UserID] != nil {
			t.Fatal("leaked storage lease")
		}
		return res
	}
	upload("../evil", f.origin, "", 400)
	upload("bad", "../session", "", 400)
	upload("bad", id(), "", 404)
	upload("bad", f.origin, f.bots[1], 404)
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=1 WHERE id=$1", f.p.UserID)
	if upload("bad", f.origin, "", 413)["code"] != quotaExceededCode || calls.Load() != 0 {
		t.Fatal("quota or authorization bypassed")
	}
	// Room for exactly one upload. The second writer must see the first report.
	limit := storageSnapshot(f.ctx, f.a.db, f.p.UserID).UsedBytes + 4
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", f.p.UserID, limit)
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- send("表 +.pdf", f.origin, f.bots[0], id()) }()
	}
	one, two := <-results, <-results
	if !(one.Code == 201 && two.Code == 413 || one.Code == 413 && two.Code == 201) ||
		calls.Load() != 1 || storageSnapshot(f.ctx, f.a.db, f.p.UserID).UsedBytes != limit {
		t.Fatalf("quota race: HTTP %d and %d, node calls %d", one.Code, two.Code, calls.Load())
	}
	f.fact("SELECT FROM session_intent_receipts WHERE scope='cloud-upload' HAVING count(*)=1")
	must(f.a.db.QueryRow("SELECT intent_key FROM session_intent_receipts WHERE scope='cloud-upload'").Scan(&uploadID))
	res := upload("表 +.pdf", f.origin, f.bots[0], 201)
	if res["node_id"] != "cloud" || res["name"] != "表 + (1).pdf" || res["path"] != "/uploads/"+f.origin+"/表 + (1).pdf" || res["size_bytes"] != float64(4) || res["is_directory"] != false || storageSnapshot(f.ctx, f.a.db, f.p.UserID).WorkerUsedBytes < 4 {
		t.Fatal(res)
	}
	if retry := upload("表 +.pdf", f.origin, f.bots[0], 201); retry["path"] != res["path"] {
		t.Fatal("receipt mismatch")
	}
	content = "diff"
	upload("表 +.pdf", f.origin, f.bots[0], 409)
	if calls.Load() != 1 {
		t.Fatal("retry wrote another file")
	}
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id=$1", f.p.UserID)
	content = "test"
	uploadID = ""
	for _, code := range []int{413, 429, 503, 507} {
		status.Store(int32(code))
		upload("表 +.pdf", f.origin, "", code)
	}
}

func TestCloudFileRefs(t *testing.T) {
	path := "/uploads/" + id() + "/x.txt"
	cloud := localFileRef{NodeID: "cloud", Name: "x.txt", Path: path}
	desk := cloud
	desk.NodeID = "desk"
	asInput := func(refs ...localFileRef) input { return input{"local_files": mustJSON(refs)} }
	refs := parseLocalFiles(asInput(cloud, desk, cloud))
	if len(refs) != 2 || refs[0].DeviceName != "云电脑" || !strings.Contains(appendLocalFilesPrompt("", refs), `device="cloud"`) || chatIntentHash("", "queue", nil, input{}, refs) == chatIntentHash("", "queue", nil, input{}, refs[1:]) {
		t.Fatal(refs)
	}
	for _, path := range []string{"/etc/passwd", "/uploads/../x.txt", "/uploads/" + id() + "/../x.txt", path + "\n", path + `\..\x.txt`, path + "/", path + "\x00"} {
		bad := cloud
		bad.Path = path
		assertBadLocalFiles(t, asInput(bad))
	}
	cloud.IsDirectory = true
	assertBadLocalFiles(t, asInput(cloud))
}
