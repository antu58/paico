package main

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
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

func TestSessionCacheArtifact(t *testing.T) {
	for _, node := range []string{"source", "target"} {
		t.Run(node, func(t *testing.T) { checkSessionCacheArtifact(t, node) })
	}
}

func checkSessionCacheArtifact(t *testing.T, node string) {
	f := syntheticResources(t)
	ctx, a, p, session := f.ctx, f.a, f.p, f.origin
	bot := a.calls[f.sender].Bot
	exec(ctx, a.db, "UPDATE bots SET host_node_id='source' WHERE user_id=$1 AND id=$2", p.UserID, bot)
	key := f.action("artifact", map[string]any{"name": "preview.html", "content": "<p>version one</p>"}, 200)
	rec := loadResource(ctx, a.db, p, key)
	exec(ctx, a.db, "UPDATE bots SET host_node_id='target' WHERE user_id=$1 AND id=$2", p.UserID, bot)
	f.action("artifact", map[string]any{"name": "preview.html", "content": "<p>version two</p>", "message_id": key, "expected_version": 1}, 200)
	link := id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input)
		VALUES($1,$2,'assistant','可读文字',jsonb_build_object('resource_refs',jsonb_build_object($3::text,1)))`, link, session, key)
	files := func(host, version, want string) protocol.SessionFileInfo {
		t.Helper()
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, host)]
		a.nodesMu.Unlock()
		reply := n.deviceRPC(ctx, protocol.Message{Type: protocol.ResourceRequest, ConnectionID: n.generation,
			SessionID: session, Payload: mustJSON(version), Resource: &protocol.ResourceRPC{Op: "test_session_files"}}, 15*time.Second, "NODE")
		var info protocol.SessionFileInfo
		if json.Unmarshal(reply.Payload, &info) != nil || info.Error != want {
			t.Fatalf("session files %s: %q, want %q", host, info.Error, want)
		}
		return info
	}
	old := files(node, "", "")
	if old.Size != int64(len("<p>version one</p>")) || old.Version == "" {
		t.Fatal("host-only size or confirmation mismatch", old.Size)
	}
	files(node, old.Version, "BUSY")
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM artifact_versions WHERE message_id=$1)", key)
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", session)
	files(node, old.Version, "SESSION_FILES_CHANGED")
	current := files(node, "", "")
	other := "target"
	if node == other {
		other = "source"
	}
	files(other, current.Version, "SESSION_FILES_CHANGED")
	unrelated := bot + ":" + id() + ":" + id()
	exec(ctx, a.db, "INSERT INTO host_bot_cleanup VALUES($1,$2,$3)", p.UserID, node, unrelated)
	// A rejected answer has its own generation. Reclaim only that directory
	// without sweeping unrelated work or invalidating desktop confirmation.
	x := &hostTurn{n: a.hosts(ctx, a.db, p)[node].conn, frame: protocol.Message{BotID: bot, SessionID: session}}
	src := a.stageFullText(ctx, p, x, strings.Repeat("文", 2001))
	a.retireUnclaimed(p, src)
	if size, ok := a.cacheRPC(ctx, p.UserID, bot, session, node, src.Cache, "session_cache_size"); !ok || size != 0 {
		t.Fatal("unclaimed original still on host")
	}
	if got := files(node, "", ""); got.Version != current.Version || got.Size != current.Size {
		t.Fatal("rejected answer changed session cache")
	}
	files(node, current.Version, "")
	files(node, current.Version, "SESSION_FILES_CHANGED")
	if files(node, "", "").Size != 0 || files(other, "", "").Size != old.Size {
		t.Fatal("wrong device cleared")
	}
	f.fact("SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND bot_id=$3", p.UserID, node, unrelated)
	// A lost receipt is not proof that a retired directory takes no space.
	exec(ctx, a.db, "INSERT INTO host_bot_cleanup VALUES($1,$2,$3)", p.UserID, node, bot+":"+session+":"+src.Cache)
	a.retireUnclaimed(p, src) // A duplicate notification must not consume the existing retry.
	files(node, "", "UNAVAILABLE")
	if files(other, "", "").Size != old.Size {
		t.Fatal("unrelated device blocked by pending cleanup")
	}
	rec = loadResource(ctx, a.db, p, key)
	if rec.Card.Rev != 2 || rec.Card.Status == "cleared" || len(rec.Artifacts) != 1 {
		t.Fatal("unaffected version must remain available on the same card")
	}
	url := resourceAPI + key + "/versions/"
	for index, name := range []string{"source", "target"} {
		v := []string{"1", "2"}[index]
		if (rec.Card.Versions[index].Status == "cleared") != (name == node) {
			t.Fatal("wrong retirement", v)
		}
		if name == node {
			callPlatform(t, a, "GET", url+v, "readArtifactVersion", "", false, 410)
			continue
		}
		if r := callPlatform(t, a, "GET", url+v, "readArtifactVersion", "", false, 200); r.Body.String() != []string{"<p>version one</p>", "<p>version two</p>"}[index] {
			t.Fatal("wrong remaining host version")
		}
	}
	f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.id=$2) row WHERE (coalesce(row.resource_links#>>'{0,status}','')='cleared')=$3 AND row.content='可读文字'`, p.UserID, link, node == "source")
}
