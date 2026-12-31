package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/filerecv"
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

// Exercise authenticated WebSocket delivery with a real managed directory,
// digest-checked receiver and the same pixel reader as a personal host.
var imagePeers sync.Map

type imagePeer struct {
	sync.Mutex
	state, user string
	receivers   map[string]*filerecv.Receiver
	writes      int
}

func (h *imagePeer) store(node string) host.SessionStore {
	return host.SessionStore{State: h.state, User: h.user, Node: node}
}
func (h *imagePeer) handle(node string, m protocol.Message) protocol.Message {
	h.Lock()
	defer h.Unlock()
	ack := protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Error: "ACCESS_REVOKED"}
	tr, q := m.Transfer, m.Resource
	if tr.TargetNodeID != node || tr.ChatSessionID != m.SessionID {
		return ack
	}
	dir, err := h.store(node).Directory(tr.ChatBotID, tr.ChatSessionID, tr.ChatCacheID, q.Op == "begin", tr.ID)
	if err != nil {
		return ack
	}
	defer dir.Close()
	switch q.Op {
	case "begin":
		root, err := dir.OpenRoot(".")
		must(err)
		r, err := filerecv.Open(root, *tr)
		must(err)
		h.receivers[tr.ID] = r
	case "write":
		r := h.receivers[tr.ID]
		must(r.WriteChunk(m.Data))
		ack.Resource = &protocol.ResourceRPC{Offset: r.Written()}
	case "commit":
		r := h.receivers[tr.ID]
		tr.SavedPath, err = r.Publish(false)
		if err != nil {
			ack.Error = "FILE_CHANGED"
			return ack
		}
		h.writes++
		ack.Transfer = tr
		delete(h.receivers, tr.ID)
	case "read_upload":
		data, err := h.store(node).ReadUploadChunk(m)
		if err != nil {
			return ack
		}
		ack.Data = data
	case "delete_upload":
		if err := dir.Remove(tr.FileName); err != nil && !os.IsNotExist(err) {
			panic(err)
		}
		ack.Transfer = tr
	default:
		return ack
	}
	ack.Error = ""
	return ack
}

type imageTurn struct {
	*collaborationFixture
	peer    *imagePeer
	picture []byte
	source  string
	packet  hostPacket
	next    func(string) hostPacket
}

func startImageTurn(t *testing.T, local ...bool) *imageTurn {
	t.Helper()
	f := newCollaborationFixture(t)
	topicTest{f}.contextModel("sonnet", 32<<10)
	ctx, a := f.ctx, f.a
	peer := &imagePeer{state: t.TempDir(), user: f.p.UserID, receivers: map[string]*filerecv.Receiver{}}
	imagePeers.Store(a, peer)
	t.Cleanup(func() { imagePeers.Delete(a) })
	a.connectTestHostID(t, f.p, "macbook")
	files := httptest.NewServer(&attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}})
	t.Cleanup(files.Close)
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, files.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, a, f.p, f.bots[0], f.origin}
	var buf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 17, 9))
	im.Set(12, 3, color.RGBA{R: 34, G: 116, B: 228, A: 255})
	must(png.Encode(&buf, im))
	next := f.observeHost()
	var key string
	if len(local) > 0 && local[0] {
		var cache string
		tx(ctx, a.db, func(q *sql.Tx) { cache = sessionDirectory(ctx, q, f.p.UserID, api.bot, api.session, "fixture-host") })
		key = id()
		dir, err := peer.store("fixture-host").Directory(api.bot, api.session, cache, true, key)
		must(err)
		path := dir.Name() + "/sample.png"
		dir.Close()
		must(os.WriteFile(path, buf.Bytes(), 0600))
		exec(ctx, a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path)
         VALUES($1,$2,'fixture-host',$3,'sample.png',$4,$5,$6)`, key, f.p.UserID, f.origin, buf.Len(), digest(buf.String()), path)
		file := localFileRef{NodeID: "fixture-host", DeviceName: "Laptop", Name: "sample.png", SizeBytes: int64(buf.Len()), Path: path}
		api.call(a.plainChat, "POST", api.bot, string(mustJSON(map[string]any{"session_id": f.origin, "client_message_id": id(), "delivery": "queue", "local_files": []localFileRef{file}})), "", 202)
	} else {
		key = api.upload("sample.png", buf.String())
		api.send("请把我指定的图用于核对配色", "queue", []string{key}, 202)
	}
	m := next(protocol.TurnStart)
	f.turn = m.TurnID
	return &imageTurn{f, peer, buf.Bytes(), key, m, next}
}
func (f *imageTurn) invoke(op, tool string, args map[string]any) protocol.ToolResultPayload {
	f.t.Helper()
	must(f.packet.send(hostEnvelope(protocol.HostToolCall, f.packet.Message, protocol.ToolCallPayload{OperationID: op, Tool: tool, Args: mustJSON(args)})))
	var result protocol.ToolResultPayload
	must(json.Unmarshal(f.next(protocol.HostToolResult).Payload, &result))
	if bytes.Contains(result.Result, []byte(f.peer.state)) {
		f.t.Fatal("path in result")
	}
	return result
}
func (f *imageTurn) finish() {
	answer := "正在核对"
	must(f.packet.send(hostEnvelope(protocol.TurnFinish, f.packet.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	f.next(protocol.TurnCommitted)
}
func (f *imageTurn) verifyJob(job *protocol.Job) {
	f.t.Helper()
	images, err := f.peer.store(job.NodeID).TurnImages(protocol.TurnStartPayload{BotID: job.BotID, SessionID: job.SessionID, CacheID: job.CacheID, Resources: job.Images})
	if err != nil || len(images) != 1 || !bytes.Equal(images[0].Data, f.picture) || strings.Contains(images[0].Path, f.source) {
		f.t.Fatal("not a separately managed original", err, len(images))
	}
	if task, err := f.peer.store(job.NodeID).WorkerTask(*job); err != nil || !strings.Contains(task, images[0].Path) {
		f.t.Fatal("missing execution image")
	}
}
func TestPeerImageAfterCompaction(t *testing.T) {
	f := startImageTurn(t)
	f.finish()
	topic := topicTest{f.collaborationFixture}
	for range 2 {
		topic.longExchanges()
		topic.longExchanges()
		f.packet, f.next = f.startOwnerTurn("continue")
		f.finish()
	}
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=2`, f.origin)
	topic.contextModel("sonnet", 200000)
	topic.longExchanges()
	exec(f.ctx, f.a.db, "UPDATE session_messages SET created_at=now()-interval '8 hours' WHERE session_id=$1", f.origin)
	f.packet, f.next = f.startOwnerTurn("next morning")
	f.finish()
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'context_compaction' HAVING count(*)=3`, f.origin)
	original := f.origin
	f.origin = f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "other")
	f.packet, f.next = f.startOwnerTurn("different topic")
	args := map[string]any{"to": "pai:" + f.bots[2], "description": "核对原图", "attachments": []string{f.source}}
	if f.invoke(digest(id()), "send_to_bot", args).OK {
		t.Fatal("forwarded across topics")
	}
	f.finish()
	f.origin = original
	f.packet, f.next = f.startOwnerTurn("review the original image")
	var mid string
	must(f.a.db.QueryRow("SELECT message_id FROM session_attachments WHERE id=$1", f.source).Scan(&mid))
	read := f.invoke(digest(id()), "read_context", map[string]any{"message_id": mid})
	if !read.OK || !bytes.Contains(read.Result, []byte(f.source)) {
		t.Error("original image ID missing from context")
	}
	if f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:fixture-host", "description": "review", "attachments": []string{f.source}}).OK {
		t.Fatal("history became a worker grant")
	}
	exec(f.ctx, f.a.db, "UPDATE session_attachments SET deleting=true WHERE id=$1", f.source)
	if f.invoke(digest(id()), "send_to_bot", args).OK {
		t.Fatal("forwarded deleted image")
	}
	exec(f.ctx, f.a.db, "UPDATE session_attachments SET deleting=false WHERE id=$1", f.source)
	if r := f.invoke(digest(id()), "send_to_bot", args); !r.OK {
		t.Fatal("old image rejected", r.Code)
	}
	f.finish()
	j, _ := f.claim()
	data, _, finish := f.a.startTestCard(t, j)
	data.BotID, data.SessionID = j.Bot, j.Session
	images, err := f.peer.store("fixture-host").TurnImages(data)
	if err != nil || len(images) != 1 || !bytes.Equal(images[0].Data, f.picture) {
		t.Fatal("missing original bytes", err)
	}
	finish("reviewed")
}

func TestPeerOriginalImage(t *testing.T) {
	f := startImageTurn(t)
	op := digest(id())
	args := map[string]any{"to": "pai:" + f.bots[1], "description": "核对配色", "attachments": []string{f.source}}
	result := f.invoke(op, "send_to_bot", args)
	if !result.OK {
		t.Fatal(result.Code)
	}
	if !f.invoke(op, "send_to_bot", args).OK {
		t.Fatal("replay failed")
	}
	f.finish()
	job, _ := f.claim()
	data, token, complete := f.a.startTestCard(t, job)
	data.SessionID, data.BotID = job.Session, job.Bot
	images, err := f.peer.store("fixture-host").TurnImages(data)
	if err != nil || len(images) != 1 || !bytes.Equal(images[0].Data, f.picture) || strings.Contains(images[0].Path, f.source) {
		t.Fatal("peer saw only reference metadata", err, len(images))
	}
	api := foregroundTestAPI{f.t, f.a, f.p, job.Bot, job.Session}
	api.call(f.a.plainChat, "POST", job.Bot, string(mustJSON(map[string]any{"session_id": job.Session, "client_message_id": id(), "delivery": "queue", "local_files": []localFileRef{{NodeID: "fixture-host", DeviceName: "Laptop", Name: "sample.png", SizeBytes: int64(len(f.picture)), Path: images[0].Path}}})), "", 409)
	var file struct{ ID string }
	must(json.Unmarshal(data.Resources[0], &file))
	if file.ID == f.source || !strings.Contains(job.Prompt, file.ID) || strings.Contains(job.Prompt, f.peer.state) {
		t.Fatal("invalid image alias")
	}
	f.next(protocol.TurnStart)
	send := map[string]any{"to": "device:fixture-host", "description": "核对配色", "attachments": []string{f.source}}
	f.action(token, "cards.send", send, 409)
	send["attachments"] = []string{file.ID}
	f.action(token, "cards.send", send, 202)
	dispatched := f.next("dispatch").Job
	f.verifyJob(dispatched)
	complete("已转交")
	f.next(protocol.TurnCommitted)
	f.fact(`SELECT FROM chat_uploads WHERE id=$1 AND NOT deleting`, file.ID)
	for _, key := range []string{job.ID, dispatched.ID} {
		f.fact(`SELECT FROM task_cards WHERE id=$1 AND attachments::text NOT LIKE '%path%' AND attachments->0 @> '{"managed_copy":true}'`, key)
	}
	f.fact(`SELECT FROM session_attachments HAVING count(*)=1 AND bool_and(id=$1)`, f.source)
	f.a.cancelCollaboration(f.ctx, f.p, nil, job.ID)
	queueEventually(t, func() bool {
		_, err := os.Stat(images[0].Path)
		return os.IsNotExist(err) && !exists(f.ctx, f.a.db, "SELECT FROM chat_uploads WHERE id=$1", file.ID)
	})
	f.fact(`SELECT FROM chat_uploads HAVING count(*)=1 AND bool_and(id=$1 AND NOT deleting)`, f.source)
}

func TestCrossDeviceOriginalImage(t *testing.T) {
	for _, choice := range []string{"allow", "deny", "revoked", "paused", "source_changed"} {
		t.Run(choice, func(t *testing.T) {
			f := startImageTurn(t)
			ctx, a := f.ctx, f.a
			op := digest(id())
			args := map[string]any{"to": "device:macbook", "description": "核对配色", "attachments": []string{f.source}}
			for range 2 {
				result := f.invoke(op, "dispatch_worker", args)
				if !result.OK || !bytes.Contains(result.Result, []byte("image_approval_required")) {
					t.Fatal("missing confirmation", result.Code)
				}
			}
			f.finish()
			f.fact(`SELECT FROM chat_uploads HAVING count(*)=1`)
			f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM workers)`)
			f.fact(`SELECT FROM decisions WHERE session_id=$1 AND status='pending' HAVING count(*)=1`, f.origin)
			var key, task, raw string
			must(a.db.QueryRowContext(ctx, `SELECT id,task_id,(payload_json->'card')::text FROM decisions WHERE session_id=$1 AND status='pending'`, f.origin).Scan(&key, &task, &raw))
			if !strings.Contains(raw, "sample.png") || !strings.Contains(raw, "核对配色") || !strings.Contains(raw, "macbook") || strings.Contains(raw, f.peer.state) {
				t.Fatal("incomplete or unsafe consent")
			}
			answer := "allow"
			if choice == "deny" {
				answer = "deny"
			}
			f.answer(f.origin, key, task, answer)
			if choice == "revoked" {
				exec(ctx, a.db, "UPDATE chat_uploads SET deleting=true WHERE id=$1", f.source)
			}
			if choice == "paused" {
				exec(ctx, a.db, "UPDATE agent_nodes SET accepting_work=false WHERE user_id=$1 AND id='macbook'", f.p.UserID)
			}
			if choice == "source_changed" {
				exec(ctx, a.db, "UPDATE chat_uploads SET sha256=$1 WHERE id=$2", digest("other"), f.source)
			}
			receipt, _ := f.claim()
			if receipt.From != "owner" {
				t.Fatal("missing original receipt")
			}
			a.collaborationDispatcher().runJob(ctx, receipt)
			if choice != "allow" {
				f.next(protocol.TurnStart)
				f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM workers) AND NOT EXISTS(SELECT FROM chat_uploads WHERE id<>$1)`, f.source)
				return
			}
			worker := f.next("dispatch").Job
			f.verifyJob(worker)
			if worker.NodeID != "macbook" || worker.Task != "核对配色" || worker.TaskID != task {
				t.Fatal("wrong target or purpose")
			}
			f.fact(`SELECT FROM workers WHERE node_id='macbook' HAVING count(*)=1`)
			tx(ctx, a.db, func(txn *sql.Tx) {
				resumed := workerJob{Job: *worker}
				resumed.Images = nil
				a.resumeWorker(ctx, txn, resumed, workerDecision{WorkerDecisionPayload: protocol.WorkerDecisionPayload{QuestionID: id(), Guidance: "continue"}})
			})
			f.fact(`SELECT FROM worker_commands WHERE worker_id=$1 AND jsonb_array_length(payload->'job'->'images')=1`, worker.ID)
			tx(ctx, a.db, func(q *sql.Tx) {
				exec(ctx, q, "UPDATE workers SET status='succeeded' WHERE id=$1", worker.ID)
				syncWorker(ctx, q, f.p.UserID, worker.ID)
			})
			a.cleanupUploads(ctx, f.p.UserID, "macbook")
			f.fact(`SELECT FROM chat_uploads HAVING count(*)=1 AND bool_and(id=$1 AND NOT deleting)`, f.source)
			if _, err := os.Stat(f.peer.state); err != nil {
				t.Fatal(err)
			}
			a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(time.Minute))
		})
	}
}

func (f *imageTurn) answer(session, key, task, option string) {
	f.t.Helper()
	api := foregroundTestAPI{f.t, f.a, f.p, f.bots[0], session}
	card := string(mustJSON(api.history()[key]))
	if !strings.Contains(card, "仅本次允许") && !strings.Contains(card, "Allow once") || strings.Contains(card, "Generation") || strings.Contains(card, f.peer.state) {
		f.t.Fatal("unsafe or missing confirmation")
	}
	submit := func(note string, want int) {
		api.call(f.a.answerWorkerDecision, "POST", session, string(mustJSON(map[string]string{"activity_id": key, "worker_id": key, "question_id": key, "task_id": task, "option_id": option, "custom_input": note})), "", want)
	}
	submit("also send another image", 400)
	submit("", 200)
	submit("", 409)
}
func TestImageRelayAcrossHosts(t *testing.T) {
	for _, device := range []string{"macbook", "pc-" + id()} {
		t.Run(device, func(t *testing.T) {
			f := startImageTurn(t, true)
			if device != "macbook" {
				f.a.connectHostPeer(t, f.p, device, true)
			}
			ctx, a := f.ctx, f.a
			target := f.bots[1]
			exec(ctx, a.db, "UPDATE bots SET host_node_id=$2,host_epoch=host_epoch+1 WHERE id=$1", target, device)
			a.syncHosts(f.p)
			queueEventually(t, func() bool {
				return a.hosts(ctx, a.db, f.p)[device].storage(target, f.packet.HostEpoch+1) == "ready"
			})
			args := map[string]any{"to": "pai:" + target, "description": "核对配色", "attachments": []string{f.source}}
			if r := f.invoke(digest(id()), "send_to_bot", args); !r.OK || !strings.Contains(string(r.Result), "image_approval_required") {
				t.Fatal("no consent", r.Code)
			}
			f.finish()
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE kind='request' AND to_bot_id=$1)", target)
			f.allow(f.origin)
			job, _ := f.claim()
			if job.From != "pai" || job.Bot != target {
				t.Fatal("wrong destination")
			}
			// Transfer can outlast a 3s model offer; it may not extend the underlying turn.
			job.hostJob.host.offer.Deadline = time.Now().Add(-time.Second)
			data, token, finish := a.startTestCard(t, job)
			f.next(protocol.TurnStart)
			data.SessionID, data.BotID = job.Session, job.Bot
			img, err := f.peer.store(device).TurnImages(data)
			if err != nil || len(img) != 1 || !bytes.Equal(img[0].Data, f.picture) {
				t.Fatal("relay did not reach recipient", err)
			}
			var ref struct{ ID string }
			must(json.Unmarshal(data.Resources[0], &ref))
			if ref.ID == f.source || ref.ID == "" {
				t.Fatal("missing distinct grant")
			}
			// Receiving permission alone cannot forward an image back to a different device.
			send := map[string]any{"to": "device:fixture-host", "description": "仅核对本轮颜色", "attachments": []string{ref.ID}}
			out := f.action(token, "cards.send", send, 202)
			if out["status"] != "image_approval_required" {
				t.Fatal("missing second authorization", out)
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
			finish("请确认")
			f.next(protocol.TurnCommitted)
			f.allow(job.Session)
			worker := f.next("dispatch").Job
			f.verifyJob(worker)
			f.fact("SELECT FROM workers WHERE id=$1 AND node_id='fixture-host' AND bot_id=$2", worker.ID, target)
		})
	}
}
func TestManagedImageDelivery(t *testing.T) {
	f := startImageTurn(t)
	cloud := "pc-" + id()
	f.a.connectHostPeer(t, f.p, cloud, true)
	if r := f.invoke(digest(id()), "dispatch_worker", map[string]any{"to": "device:" + cloud, "description": "核对配色", "attachments": []string{f.source}}); !r.OK || !strings.Contains(string(r.Result), "image_approval_required") {
		t.Fatal("missing cloud image approval", r.Code)
	}
	f.finish()
	f.allow(f.origin)
	worker := f.next("dispatch").Job
	if worker.Engine != protocol.ManagedEngine || worker.NodeID != cloud || worker.SelectionRevision != digest("managed-fixture") {
		t.Fatal("missing managed model binding")
	}
	images, err := f.peer.store(cloud).TurnImages(protocol.TurnStartPayload{BotID: worker.BotID, CacheID: worker.CacheID, SessionID: worker.SessionID, Resources: worker.Images})
	if err != nil || len(images) != 1 || !bytes.Equal(images[0].Data, f.picture) {
		t.Fatal("missing cloud original", err)
	}
}
func (f *imageTurn) allow(session string) {
	f.t.Helper()
	var key, task string
	must(f.a.db.QueryRowContext(f.ctx, "SELECT id,task_id FROM decisions WHERE session_id=$1 AND status='pending'", session).Scan(&key, &task))
	f.answer(session, key, task, "allow")
	j, _ := f.claim()
	if j.From != "owner" {
		f.t.Fatal("missing image decision receipt")
	}
	f.a.collaborationDispatcher().runJob(f.ctx, j)
}

func TestImageCleanupOnReconnect(t *testing.T) {
	f := startImageTurn(t)
	ctx, a := f.ctx, f.a
	if r := f.invoke(digest(id()), "send_to_bot", map[string]any{"to": "pai:" + f.bots[1], "description": "核对配色", "attachments": []string{f.source}}); !r.OK {
		t.Fatal(r.Code)
	}
	f.finish()
	j, _ := f.claim()
	d, _, finish := a.startTestCard(t, j)
	var stored struct{ ID, Path string }
	must(json.Unmarshal(d.Resources[0], &stored))
	a.nodesMu.Lock()
	node := a.nodes[nodeKey(f.p.UserID, "fixture-host")]
	delete(a.nodes, nodeKey(f.p.UserID, "fixture-host"))
	a.nodesMu.Unlock()
	finish("核对结果")
	f.fact("SELECT FROM chat_uploads WHERE id=$1 AND deleting", stored.ID)
	if _, err := os.Stat(stored.Path); err != nil {
		t.Fatal("missing offline backup", err)
	}
	node.ws.Close()
	a.connectTestHostID(t, f.p, "fixture-host")
	queueEventually(t, func() bool {
		_, err := os.Stat(stored.Path)
		return os.IsNotExist(err) && !exists(ctx, a.db, "SELECT FROM chat_uploads WHERE id=$1", stored.ID)
	})
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_intent_receipts WHERE scope='image-copy')")
}
