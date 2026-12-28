package main

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

func TestSessionCache(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, p, ctx, main, bot := f.a, f.p, f.ctx, f.main(), f.bots[0]
	a.gatewayIP = "127.0.0.1"
	url := "/api/v1/sessions/" + main + "/cache"
	get := func() map[string]any {
		return platformObject(t, callPlatformAs(t, a, p.Subject, "GET", url, "getSessionCache", "", false, 200))
	}
	clear := func(version string, status int) string {
		return callPlatformAs(t, a, p.Subject, "DELETE", url+"?version="+version, "clearSessionCache", "", false, status).Body.String()
	}
	// The message, an external file, and the same named managed copy have distinct lifetimes.
	mid, upload := id(), id()
	files := []localFileRef{
		{NodeID: "desk", DeviceName: "Laptop", Name: "note.py", Source: "transferred", SizeBytes: 15},
		{NodeID: "desk", DeviceName: "Laptop", Name: "note.py", Path: "/project/note.py", Source: "reference", SizeBytes: 15},
	}
	var generation string
	tx(ctx, a.db, func(q *sql.Tx) {
		userLock(ctx, q, p.UserID)
		generation = sessionDirectory(ctx, q, p.UserID, bot, main, "desk")
	})
	files[0].Path = "/session/" + generation + "/" + upload + "/note.py"
	exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,'desk',$3,'note.py',15,$4,$5)`, upload, p.UserID, main, digest("temporary"), files[0].Path)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'保留聊天正文',$4)`, mid, main, f.turn, string(mustJSON(map[string]any{"local_files": files, "owner_workbench": true})))
	c := a.calls[f.sender]
	c.SourceMessageID = mid
	c.issueTools(map[string]any{})
	a.calls[f.sender] = c
	rf := resourceFixture{collaborationFixture: f.collaborationFixture}
	const body = "<main>临时网页</main>"
	artifact := rf.action("artifact", canvasArgs(body, "snapshot"), 200)
	card := resourceRecord{Card: resourceCard{Schema: 1, ID: id(), Kind: "files", Title: "Scripts", Rev: 1}}
	for _, file := range files {
		card.Card.Items = append(card.Card.Items, resourceItem{ID: id(), Node: file.NodeID, resourceFile: resourceFile{Name: file.Name}})
		card.Sources = append(card.Sources, resourceSource{Path: file.Path})
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'assistant','Scripts',$3)`, card.Card.ID, main, string(mustJSON(card)))
	preview := get()
	if preview["size_bytes"] != float64(len(body)+15) {
		t.Fatal("wrong cache size", preview)
	}
	version := preview["version"].(string)
	if !strings.Contains(clear(version, 409), "SESSION_CACHE_BUSY") {
		t.Fatal("active turn should prevent clearing")
	}
	exec(ctx, a.db, `UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1`, main)
	job := f.worker(main, bot, "desk", "running")
	if !strings.Contains(clear(get()["version"].(string), 409), "SESSION_CACHE_BUSY") {
		t.Fatal("active job should prevent clearing")
	}
	exec(ctx, a.db, `UPDATE workers SET status='succeeded' WHERE id=$1`, job)
	f.fact("SELECT FROM artifact_versions WHERE message_id=$1", artifact)
	var count int
	must(a.db.QueryRowContext(ctx, "SELECT count(*) FROM session_messages WHERE session_id=$1", main).Scan(&count))
	clear(id(), 409)
	previous := get()["version"].(string)
	exec(ctx, a.db, "INSERT INTO artifact_versions(user_id,message_id,version,body) VALUES($1,$2,2,'later')", p.UserID, artifact)
	if !strings.Contains(clear(previous, 409), "SESSION_CACHE_CHANGED") {
		t.Fatal("a newer file version needs a fresh confirmation")
	}
	if !strings.Contains(clear(get()["version"].(string), 200), `"pending":true`) {
		t.Fatal("offline cleanup must stay pending")
	}
	a.cleanupUploads(ctx, p.UserID, "other-device")
	f.fact("SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='desk' AND bot_id=$2", p.UserID, bot+":"+main+":"+generation)
	mixed := loadResource(ctx, a.db, p, card.Card.ID)
	if mixed.Card.Rev != 2 || mixed.Card.Items[0].Status != "cleared" || mixed.Card.Items[1].Status != "" {
		t.Fatal("mixed files changed unrelated item", mixed.Card.Items)
	}
	if get()["size_bytes"] != float64(0) || exists(ctx, a.db, "SELECT FROM artifact_versions WHERE message_id=$1", artifact) {
		t.Fatal("body still retained")
	}
	callPlatformAs(t, a, p.Subject, "GET", resourceAPI+artifact+"/versions/1", "readArtifactVersion", "", false, 404)
	var history struct {
		Items []struct {
			ID      string
			Content string
			Files   []map[string]any `json:"local_files"`
			Card    resourceCard     `json:"resource_card"`
		}
	}
	must(json.Unmarshal(callPlatformAs(t, a, p.Subject, "GET", "/api/v1/sessions/"+main+"/messages", "listChatSessionMessages", "", false, 200).Body.Bytes(), &history))
	if len(history.Items) != count || count < 2 || history.Items[0].Content != "保留聊天正文" || len(history.Items[0].Files) != 2 || history.Items[0].Files[0]["cleared"] != true || history.Items[0].Files[1]["cleared"] != nil || history.Items[0].Files[1]["path"] != "/project/note.py" || history.Items[1].Card.Status != "cleared" || history.Items[1].Card.Rev != 2 || history.Items[1].Card.Versions[0].Name != "demo.html" {
		t.Fatalf("unexpected history %#v", history)
	}
	clear(get()["version"].(string), 200)
	callPlatformAs(t, a, p.Subject, "DELETE", "/api/v1/sessions/"+main, "deleteChatSession", "", false, 409)
	url = "/api/v1/sessions/" + id() + "/cache"
	callPlatformAs(t, a, p.Subject, "GET", url, "getSessionCache", "", false, 403)
	clear(version, 403)
}

func TestSessionCacheDraft(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, p, ctx, bot, session := f.a, f.p, f.ctx, f.bots[0], id()
	a.gatewayIP = "127.0.0.1"
	exec(ctx, a.db, "INSERT INTO bot_sessions(user_id,id,bot_id,title,activated_at,attachment_only) VALUES($1,$2,$3,'draft',now(),true)", p.UserID, session, bot)
	upload := id()
	var path string
	tx(ctx, a.db, func(q *sql.Tx) {
		userLock(ctx, q, p.UserID)
		key := sessionDirectory(ctx, q, p.UserID, bot, session, "desk")
		path = `C:\session\` + key + `\` + upload + `\notes.md`
	})
	exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path)
	VALUES($1,$2,'desk',$3,'notes.md',10,$4,$5),($6,$2,'old-device',$3,'legacy.md',40,$4,'/received/legacy.md'),
	($7,$2,'desk',$3,'legacy.md',40,$4,'/received/legacy.md')`, upload, p.UserID, session, digest("sample"), path, id(), id())
	// Upgrades must also retain pending legacy cloud receipts until the
	// tenant confirms the old managed copy has actually been removed.
	legacy := id()
	exec(ctx, a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'pc-tenant',$2,'fixture','cloud')`, p.UserID, p.Subject)
	exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path)
	VALUES($1,$2,'pc-tenant',$3,'old.md',17,$4,$5)`, legacy, p.UserID, session, digest("sample"), "/workspace/uploads/"+session+"/"+legacy+"/old.md")
	url := "/api/v1/sessions/" + session + "/cache"
	info := platformObject(t, callPlatformAs(t, a, p.Subject, "GET", url, "getSessionCache", "", false, 200))
	if info["size_bytes"] != float64(27) || info["estimated"] != true {
		t.Fatal("expected managed uploads only", info)
	}
	callPlatformAs(t, a, p.Subject, "DELETE", url+"?version="+info["version"].(string), "clearSessionCache", "", false, 200)
	f.fact("SELECT FROM bot_sessions WHERE id=$1", session)
	f.fact("SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='desk' AND bot_id LIKE $2", p.UserID, bot+":"+session+":%")
	if exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='old-device'", p.UserID) {
		t.Fatal("external directory was scheduled for cleanup")
	}
	// Old unbound drafts never authorize filesystem operations or endless retries.
	exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path,deleting) VALUES($1,$2,'old-device',$3,'legacy.md',40,$4,'/received/legacy.md',true)`, id(), p.UserID, session, digest("sample"))
	a.cleanupUploads(ctx, p.UserID, "")
	f.fact("SELECT FROM chat_uploads WHERE user_id=$1 AND id=$2 AND deleting", p.UserID, legacy)
	if exists(ctx, a.db, "SELECT FROM chat_uploads WHERE user_id=$1 AND session_id=$2 AND deleting AND id<>$3", p.UserID, session, legacy) {
		t.Fatal("unscoped cleanup left retrying forever")
	}
}
