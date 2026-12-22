package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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
