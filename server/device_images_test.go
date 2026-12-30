package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func TestDeviceImageDispatch(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	files := httptest.NewServer(&attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}})
	defer files.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, files.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	root := t.TempDir()
	store := host.SessionStore{State: root, User: f.p.UserID, Node: "fixture-host"}
	var cache string
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		cache = sessionDirectory(f.ctx, t, f.p.UserID, api.bot, f.origin, store.Node)
	})
	paths := map[string][]byte{}
	upload := func(name string, width int) string {
		var b bytes.Buffer
		must(png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 3))))
		id := api.upload(name, b.String())
		dir, err := store.Directory(api.bot, f.origin, cache, true, id)
		must(err)
		path := filepath.Join(dir.Name(), name)
		dir.Close()
		must(os.WriteFile(path, b.Bytes(), 0600))
		exec(f.ctx, f.a.db, "UPDATE chat_uploads SET saved_path=$2 WHERE id=$1", id, path)
		paths[path] = b.Bytes()
		return id
	}
	old := upload("history.png", 4)
	clear(paths)
	first, second := upload("one.png", 2), upload("two.png", 3)
	exec(f.ctx, f.a.db, "UPDATE session_attachments SET message_id=$1 WHERE id=$2", id(), old)
	next := f.observeHost()
	api.send("compare", "queue", []string{first, second}, 202)
	m := next(protocol.TurnStart)
	target := "fixture-host"
	send := func(ids []string, count int) {
		args := map[string]any{"to": "device:" + target, "description": "compare"}
		if ids != nil {
			args["attachments"] = ids
		}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{OperationID: digest(id()), Tool: "dispatch_worker", Args: mustJSON(args)})))
		if count > 0 {
			j := next("dispatch").Job
			task, err := store.WorkerTask(*j)
			if err != nil || len(j.Images) != count {
				t.Fatal(err, len(j.Images))
			}
			f.fact(`SELECT FROM task_cards WHERE id=$1 AND jsonb_array_length(attachments)=$2 AND attachments::text NOT LIKE '%path%' AND NOT attachments @> '[{"managed_copy":true}]'`, j.ID, count)
			if count == 2 {
				tx(f.ctx, f.a.db, func(db *sql.Tx) {
					resumed := workerJob{Job: *j}
					resumed.Images = nil
					resumed.SessionID = ""
					f.a.resumeWorker(f.ctx, db, resumed, workerDecision{WorkerDecisionPayload: protocol.WorkerDecisionPayload{QuestionID: id(), Guidance: "continue"}})
				})
				f.fact("SELECT FROM worker_commands WHERE worker_id=$1 AND jsonb_array_length(payload->'job'->'images')=2 AND payload->'job'->>'image_session'=$2", j.ID, f.origin)
			}
			for path, want := range paths {
				if count == 1 && strings.Contains(path, first) {
					if strings.Contains(task, path) {
						t.Fatal("extra image")
					}
					continue
				}
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, want) || !strings.Contains(task, path) {
					t.Fatal("missing original")
				}
				if count == 1 {
					must(os.WriteFile(path, []byte("changed"), 0600))
					if _, err := store.WorkerTask(*j); err == nil {
						t.Fatal("changed image accepted")
					}
				}
			}
		}
		var result protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &result))
		if bytes.Contains(result.Result, []byte(root)) {
			t.Fatal("path in receipt")
		}
		if count == -2 {
			if !result.OK || !bytes.Contains(result.Result, []byte("image_approval_required")) {
				t.Fatal("missing cross-device confirmation", result.Code)
			}
			return
		}
		if result.OK != (count >= 0) || count < 0 && result.Code != "image_unavailable" {
			t.Fatal(result.Code)
		}
	}
	send([]string{old}, -1)
	send([]string{id()}, -1)
	send([]string{"/tmp/untrusted.png"}, -1)
	send(nil, 2)
	send([]string{}, 0)
	send([]string{second, second}, 1)
	exec(f.ctx, f.a.db, "UPDATE chat_uploads SET node_id='other' WHERE id=$1", first)
	send(nil, -1)
	f.fact("SELECT FROM workers HAVING count(*)=3")

	// A chat host may display the screenshot while its execution engine only accepts text.
	f.a.nodesMu.Lock()
	f.a.nodes[nodeKey(f.p.UserID, target)].workerImages = false
	f.a.nodesMu.Unlock()
	send([]string{second}, -1)
	send(nil, 0)
	f.fact("SELECT FROM workers w JOIN task_cards c USING(id) HAVING count(*)=4 AND count(*) FILTER (WHERE jsonb_array_length(c.attachments)=0)=2")

	target = "macbook"
	f.a.connectTestHostID(t, f.p, target)
	send([]string{second}, -2)
	f.fact("SELECT FROM workers HAVING count(*)=4")
	send(nil, 0)
	f.fact("SELECT FROM workers w JOIN task_cards c USING(id) WHERE w.node_id=$1 AND jsonb_array_length(c.attachments)=0", target)
}

func TestChatUploadLifecycle(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	var b bytes.Buffer
	must(png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))))
	root := t.TempDir()
	store := host.SessionStore{State: root, User: f.p.UserID, Node: "fixture-host"}
	var cache string
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		cache = sessionDirectory(f.ctx, t, f.p.UserID, api.bot, f.origin, store.Node)
	})
	upload := func() localFileRef {
		key := id()
		dir, err := store.Directory(api.bot, f.origin, cache, true, key)
		must(err)
		path := filepath.Join(dir.Name(), "shot.png")
		dir.Close()
		must(os.WriteFile(path, b.Bytes(), 0600))
		exec(f.ctx, f.a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,'fixture-host',$3,'shot.png',$4,$5,$6)`, key, f.p.UserID, f.origin, b.Len(), digest(b.String()), path)
		return localFileRef{NodeID: "fixture-host", DeviceName: "Laptop", Name: "shot.png", SizeBytes: int64(b.Len()), Path: path}
	}
	send := func(file localFileRef, delivery string, status int) map[string]any {
		return api.call(f.a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": f.origin, "client_message_id": id(), "delivery": delivery, "local_files": []localFileRef{file}})), "", status)
	}
	sent := upload()
	next := f.observeHost()
	send(sent, "interrupt", 202)
	frame := next(protocol.TurnStart)
	var payload protocol.TurnStartPayload
	must(json.Unmarshal(frame.Payload, &payload))
	payload.SessionID = frame.SessionID
	payload.BotID = frame.BotID
	images, err := store.TurnImages(payload)
	if err != nil || len(images) != 1 || !bytes.Equal(images[0].Data, b.Bytes()) {
		t.Errorf("verified screenshot missing: %v", err)
	}
	canceled := upload()
	mid := send(canceled, "queue", 202)["message_id"].(string)
	api.call(f.a.cancelQueuedMessage, "DELETE", f.origin, "", mid, 204)
	if exists(f.ctx, f.a.db, "SELECT FROM chat_uploads WHERE saved_path=$1 AND NOT deleting", canceled.Path) {
		t.Error("canceled copy retained")
	}
	draft := upload()
	reused := upload()
	pending := f.a.sweepUploadDrafts(nil)
	f.fact("SELECT FROM chat_uploads WHERE saved_path=$1 AND NOT deleting", draft.Path)
	send(reused, "queue", 202)
	f.a.sweepUploadDrafts(pending)
	f.fact("SELECT FROM chat_uploads WHERE saved_path=$1 AND NOT deleting", reused.Path)
	if exists(f.ctx, f.a.db, "SELECT FROM chat_uploads WHERE saved_path=$1 AND NOT deleting", draft.Path) {
		t.Error("abandoned draft retained")
	}
	f.fact("SELECT FROM chat_uploads WHERE saved_path=$1 AND NOT deleting", sent.Path)
	draft.Path = filepath.Join(root, "unbound.png")
	send(draft, "queue", 409)
}
