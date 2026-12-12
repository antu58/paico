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
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUploadTargetProjectionAndDeletion(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	initial := api.call(f.a.workspaceSnapshot, "GET", "", "", "", 200)
	if initial["default_upload_node_id"] != "cloud" {
		t.Fatal("missing cloud default")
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
	patch("cloud", 200)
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
			want = "cloud"
		}
		f.fact(`SELECT 1 FROM users WHERE id=$1 AND default_upload_node_id=$2`, f.p.UserID, want)
	}
	f.fact(`SELECT 1 FROM workspace_change_log WHERE user_id=$1 AND type='profile.updated' HAVING count(*)=4`, f.p.UserID)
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
	upload := func(name, session, bot string, want int) map[string]any {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		part, err := m.CreateFormFile("file", name)
		must(err)
		_, err = part.Write([]byte("test"))
		must(err)
		must(m.WriteField("session_id", session))
		must(m.WriteField("bot_id", bot))
		must(m.Close())
		r := httptest.NewRequest("POST", "/", &b).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		r.Header.Set("Content-Type", m.FormDataContentType())
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.uploadCloudFile)).ServeHTTP(w, r)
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
	exec(f.ctx, f.a.db, "UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id=$1", f.p.UserID)
	res := upload("表 +.pdf", f.origin, f.bots[0], 201)
	if res["node_id"] != "cloud" || res["name"] != "表 + (1).pdf" || res["path"] != "/uploads/"+f.origin+"/表 + (1).pdf" || res["size_bytes"] != float64(4) || res["is_directory"] != false || storageSnapshot(f.ctx, f.a.db, f.p.UserID).WorkerUsedBytes < 4 {
		t.Fatal(res)
	}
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
	if len(refs) != 2 || refs[0].DeviceName != "云电脑" || !strings.Contains(appendLocalFilesPrompt("", refs), `node_id="cloud"`) || chatIntentHash("", "queue", nil, input{}, refs) == chatIntentHash("", "queue", nil, input{}, refs[1:]) {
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

func TestUploadTargetUpgradeTwice(t *testing.T) {
	db := connectorTestDB(t)
	baseline, err := migrations.ReadFile("migrations/001_initial.sql")
	must(err)
	upgrade, err := os.ReadFile("../deploy/dev/ops/symmetric-file-uploads.psql")
	must(err)
	_, sql, _ := strings.Cut(string(upgrade), "\n")
	ddl := "ALTER TABLE users ADD COLUMN default_upload_node_id text DEFAULT 'cloud'::text NOT NULL;"
	if !strings.Contains(strings.Replace(sql, "IF NOT EXISTS ", "", 1), ddl) {
		t.Fatal("upload target DDL missing")
	}
	before := strings.Replace(string(baseline), ddl, "", 1)
	if before == string(baseline) {
		t.Fatal("upgrade no longer matches baseline")
	}
	_, err = db.Exec(before)
	must(err)
	_, err = db.Exec(`CREATE TABLE schema_migrations(version text PRIMARY KEY,checksum text NOT NULL);
		INSERT INTO schema_migrations VALUES('001_initial.sql','eef316c2823ee001b78bb34cd5417fc87358e6db38ae6a62a1504f608be722bc');
		INSERT INTO users(id,subject) VALUES('existing','existing')`)
	must(err)
	for range 2 {
		_, err = db.Exec(sql)
		must(err)
	}
	if !exists(t.Context(), db, `SELECT 1 FROM schema_migrations WHERE checksum='1ea6725a9cfb59796626d0d454f14cc0d5cdecaf513b90a483d7a8e45b71c73b'`) {
		t.Fatal("upload target migration ledger mismatch")
	}
	if !exists(t.Context(), db, `SELECT 1 FROM users WHERE id='existing' AND default_upload_node_id='cloud'`) {
		t.Fatal("existing account not initialized")
	}
}
