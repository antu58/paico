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
	paths := map[string][]byte{}
	upload := func(name string, width int) string {
		var b bytes.Buffer
		must(png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 3))))
		id := api.upload(name, b.String())
		path := filepath.Join(root, "PaiCo", f.p.UserID, f.origin, id, name)
		must(os.MkdirAll(filepath.Dir(path), 0700))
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
			task, err := host.WorkerTask(*j, root)
			if err != nil || len(j.Images) != count {
				t.Fatal(err, len(j.Images))
			}
			f.fact("SELECT FROM task_cards WHERE id=$1 AND jsonb_array_length(attachments)=$2 AND attachments::text NOT LIKE '%path%'", j.ID, count)
			if count == 2 {
				tx(f.ctx, f.a.db, func(db *sql.Tx) {
					resumed := workerJob{Job: *j}
					resumed.Images = nil
					resumed.ImageSession = ""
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
					if _, err := host.WorkerTask(*j, root); err == nil {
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
		if result.OK != (count >= 0) || count < 0 && result.Code != "image_unavailable" {
			t.Fatal(result.Code)
		}
	}
	send([]string{old}, -1)
	send([]string{id()}, -1)
	send([]string{"/tmp/untrusted.png"}, -1)
	send(nil, 2)
	send([]string{second, second}, 1)
	exec(f.ctx, f.a.db, "UPDATE chat_uploads SET node_id='other' WHERE id=$1", first)
	send(nil, -1)
	f.fact("SELECT FROM workers HAVING count(*)=2")

	target = "macbook"
	f.a.connectTestHostID(t, f.p, target)
	send([]string{second}, -1)
	send(nil, 0)
	f.fact("SELECT FROM workers w JOIN task_cards c USING(id) WHERE w.node_id=$1 AND jsonb_array_length(c.attachments)=0", target)
}
