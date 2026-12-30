package main

import (
	"database/sql"
	"encoding/json"
	"testing"
)

func TestSessionCache(t *testing.T) {
	f := topicTest{newCollaborationFixture(t)}
	a, p, ctx, main, bot := f.a, f.p, f.ctx, f.main(), f.bots[0]
	a.gatewayIP = "127.0.0.1"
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
	artifact := rf.legacyCanvas(canvasArgs(body, "snapshot"))
	otherKey, otherUpload := id(), id()
	tx(ctx, a.db, func(q *sql.Tx) { otherKey = sessionDirectory(ctx, q, p.UserID, bot, main, "worker") })
	files = append(files, localFileRef{NodeID: "worker", Name: "note.py", Source: "transferred", Path: "/session/" + otherKey + "/" + otherUpload + "/note.py"})
	exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,'worker',$3,'note.py',15,$4,$5)`, otherUpload, p.UserID, main, digest("temporary"), files[2].Path)
	card := resourceRecord{Card: resourceCard{Schema: 1, ID: id(), Kind: "files", Title: "Scripts", Rev: 1}}
	for _, file := range files {
		card.Card.Items = append(card.Card.Items, resourceItem{ID: id(), Node: file.NodeID, resourceFile: resourceFile{Name: file.Name}})
		card.Sources = append(card.Sources, resourceSource{Path: file.Path})
	}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'assistant','Scripts',$3)`, card.Card.ID, main, string(mustJSON(card)))
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", main)
	tx(ctx, a.db, func(q *sql.Tx) { retireLocalSessionFiles(ctx, q, p.UserID, bot, main, "desk") })
	f.fact("SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='desk' AND bot_id=$2", p.UserID, bot+":"+main+":"+generation)
	f.fact("SELECT FROM chat_uploads WHERE id=$1 AND NOT deleting", otherUpload)
	f.fact("SELECT FROM session_intent_receipts WHERE result_id=$1", otherKey)
	f.fact("SELECT FROM artifact_versions WHERE message_id=$1", artifact)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM chat_uploads WHERE id=$1)", upload)
	mixed := loadResource(ctx, a.db, p, card.Card.ID)
	if mixed.Card.Rev != 2 || mixed.Card.Items[0].Status != "cleared" || mixed.Card.Items[1].Status != "" || mixed.Card.Items[2].Status != "" {
		t.Fatal("mixed files changed unrelated item", mixed.Card.Items)
	}
	var history struct {
		Items []struct {
			ID      string
			Content string
			Files   []map[string]any `json:"local_files"`
			Card    resourceCard     `json:"resource_card"`
		}
	}
	must(json.Unmarshal(callPlatformAs(t, a, p.Subject, "GET", "/api/v1/sessions/"+main+"/messages", "listChatSessionMessages", "", false, 200).Body.Bytes(), &history))
	if len(history.Items) < 2 || history.Items[0].Content != "保留聊天正文" || len(history.Items[0].Files) != 2 || history.Items[0].Files[0]["cleared"] != true || history.Items[0].Files[1]["cleared"] != nil || history.Items[0].Files[1]["path"] != "/project/note.py" || history.Items[1].Card.Status == "cleared" || history.Items[1].Card.Rev != 1 || history.Items[1].Card.Versions[0].Name != "demo.html" {
		t.Fatalf("unexpected history %#v", history)
	}
	url := "/api/v1/sessions/" + main + "/history"
	version := historyVersion(ctx, a.db, p.UserID, main)
	callPlatformAs(t, a, p.Subject, "DELETE", url+"?version="+version, "clearSessionHistory", "", false, 200)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM artifact_versions WHERE message_id=$1)", artifact)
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
	url := "/api/v1/sessions/" + session + "/history"
	info := platformObject(t, callPlatformAs(t, a, p.Subject, "GET", url, "getSessionHistory", "", false, 200))

	callPlatformAs(t, a, p.Subject, "DELETE", url+"?version="+info["version"].(string), "clearSessionHistory", "", false, 200)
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
