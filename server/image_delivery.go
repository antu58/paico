package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// Only the bound Host turn creates these entries. Neither a quoted message
// nor a model-supplied path or MIME type can populate them.
type turnImage struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size_bytes,string"`
	MIME     string `json:"mime_type"`
	Hash     string `json:"sha256"`
	Stored   bool   `json:"stored,omitempty"`
	Message  string `json:"message_id,omitempty"`
	Copy     string `json:"copy,omitempty"`
}

type imageDelivery struct {
	Bot, Session, Message, Source, Cache string
	Target, Recipient, Generation        string
	Epoch                                int64
	Images                               []turnImage
	Documents                            []cardDocument `json:",omitempty"`
}

type imageApproval struct {
	Delivery imageDelivery
	Args     input
	Auto     bool
}

func (c callContext) selectedImages(ctx context.Context, q querier, i input, worker bool) []turnImage {
	var ids []string
	if raw := i["attachments"]; raw != nil {
		require(json.Unmarshal(raw, &ids) == nil && ids != nil && len(ids) <= 32, 400, "invalid attachments")
	}
	var chosen []turnImage
	if c.host != nil && c.pass().internal && c.RootOrigin == originOwner {
		for _, image := range c.host.images {
			if slices.Contains(ids, image.ID) {
				chosen = append(chosen, image)
			}
		}
	}
	// An explicit peer handoff can name an earlier owner image. Never
	// turn history into a default attachment or a device execution grant.
	if !worker && c.host != nil && c.pass().direct && len(ids) > len(chosen) {
		var prior []turnImage
		must(json.Unmarshal(many(ctx, q, `SELECT a.id,a.message_id,a.filename,a.mime_type,a.size_bytes::text AS size_bytes,u.sha256,true AS stored
 FROM session_attachments a JOIN chat_uploads u ON (u.user_id,u.session_id,u.id)=(a.user_id,a.session_id,a.id)
 JOIN `+visibleMessages+` origin ON (origin.session_id,origin.id)=(a.session_id,a.message_id)
 WHERE a.user_id=$1 AND a.bot_id=$2 AND a.session_id=$3 AND a.id=ANY($4) AND a.kind='image' AND NOT a.deleting
 AND origin.position<(SELECT position FROM session_messages WHERE session_id=$3 AND id=$5)
 AND `+ownerHistorySource+` ORDER BY array_position($4::text[],a.id)`, c.Actor.UserID, c.Bot, c.Session, pq.Array(ids), c.SourceMessageID), &prior))
		chosen = append(chosen, prior...)
	}
	var total int64
	for _, image := range chosen {
		total += image.Size
	}
	require(len(chosen) <= protocol.MaxChatAttachments && total <= protocol.MaxChatImageBytes, 413, "TOO_LARGE: image limit")
	return chosen
}

func (a *app) imageNode(ctx context.Context, q querier, p actor, node string) *nodeConn {
	requireDeviceWork(ctx, q, p.UserID, node)
	h := a.hosts(ctx, q, p, node)[node]
	require(h != nil && h.Owned, 403, "image_target_unavailable")
	require(h.Online && h.conn != nil, 409, "NODE_OFFLINE: image device unavailable")
	require(h.conn.chatUploads, 409, "image_target_unsupported")
	return h.conn
}

// Keep paths inside the source host. Recheck the source message and
// cache generation before copying and again before committing its use.
func (g imageDelivery) check(ctx context.Context, q querier, p actor) {
	user := p.UserID
	for _, d := range g.Documents {
		d.check(ctx, q, p)
	}
	for _, im := range g.Images {
		require(exists(ctx, q, `SELECT FROM chat_uploads u
   JOIN bot_sessions s ON (s.user_id,s.id)=(u.user_id,u.session_id)
   JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
   JOIN session_messages m ON m.session_id=s.id AND m.id=$5
   JOIN session_intent_receipts d ON d.scope='session-cache' AND `+directoryUpload+`
   WHERE u.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND u.node_id=$4 AND u.id=$6 AND u.sha256=$7 AND d.result_id=$8
   AND u.saved_path IS NOT NULL AND NOT u.deleting AND b.host_node_id=u.node_id AND b.deleted_at IS NULL AND b.deleting_at IS NULL
   AND s.deleting_at IS NULL AND m.status IN ('sending','sent') AND NOT m.interrupted AND NOT m.webhook_origin
   AND (NOT $11 OR m.status='sent' AND m.history_audience='' AND NOT m.queue_input ?| ARRAY['step_source','inline_resource'])
   AND NOT m.queue_input ?| ARRAY['sensitive','source','failed_source'] AND `+workbenchSession+` AND (
    m.role='user' AND m.queue_input @> '{"owner_workbench":true}' AND (
       EXISTS(SELECT FROM session_attachments a WHERE (a.user_id,a.bot_id,a.session_id,a.message_id,a.id)=(u.user_id,b.id,s.id,m.id,u.id)
        AND a.kind='image' AND NOT a.deleting AND a.mime_type=$9 AND a.size_bytes=u.size_bytes)
       OR (NOT $10 AND `+uploadMessage+`))
    OR m.role='assistant' AND EXISTS(SELECT FROM task_cards c JOIN session_intent_receipts r
     ON (r.user_id,r.session_id,r.intent_key,r.result_id)=(u.user_id,u.session_id,u.id,c.id)
     WHERE c.user_id=u.user_id AND c.id=m.id AND c.kind='request' AND c.to_bot_id=b.id AND c.target_session_id=s.id
     AND c.origin='owner_workbench' AND c.grant_ref IS NULL AND c.status='running' AND r.scope='image-copy'
     AND r.request_hash=u.sha256))`, user, g.Bot, g.Session, g.Source, firstConfigured(im.Message, g.Message), im.ID, im.Hash, g.Cache, im.MIME, im.Stored, im.Message != ""), 409, "image_unavailable")
	}
}

func (a *app) prepareAttachments(ctx context.Context, c *callContext, i input, worker bool) string {
	chosen := c.selectedImages(ctx, a.db, i, worker)
	var ids []string
	must(json.Unmarshal(i["attachments"], &ids))
	if len(ids) == 0 {
		return ""
	}
	g := imageDelivery{Bot: c.Bot, Session: c.Session, Message: c.SourceMessageID, Images: chosen}
	user := c.Actor.UserID
	var question string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		requireWorkspaceTurn(ctx, t, *c)
		for _, ref := range ids {
			if slices.ContainsFunc(chosen, func(im turnImage) bool { return im.ID == ref }) {
				continue
			}
			if d, ok := c.selectDocument(ctx, t, ref); ok {
				require(!worker || !d.Binary, 400, "UTF-8 text attachment required")
				require(!slices.Contains(g.Documents, d), 400, "duplicate attachment")
				g.Documents = append(g.Documents, d)
			} else {
				require(!worker, 409, "image_unavailable")
			}
		}
		if len(chosen)+len(g.Documents) == 0 {
			return
		}
		g.Source, g.Cache = c.host.n.host.node, c.host.imageCache
		g.check(ctx, t, c.Actor)
		var recipient string
		if worker {
			if i.str("node_id") == "" {
				if len(g.Documents) == 0 {
					return
				}
				// Let normal routing select the device, but never silently
				// hand documents to a different host.
				g.Target = g.Source
			} else {
				node, status := selectExecutionNode(a.executionNodes(ctx, t, c.Actor), i.str("node_id"), "")
				require(status == "ready", 409, "image_target_unavailable")
				g.Target = node.ID
			}
			if g.Target == g.Source && len(g.Documents) == 0 {
				return
			}
		} else {
			g.Recipient = resolvePaiTarget(ctx, t, user, i.str("to_bot_id"))
			require(g.Recipient != "" && g.Recipient != c.Bot, 403, "invalid image recipient")
			err := t.QueryRowContext(ctx, `SELECT host_node_id,host_epoch,name FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, user, g.Recipient).Scan(&g.Target, &g.Epoch, &recipient)
			require(err != sql.ErrNoRows, 404, "image recipient unavailable")
			must(err)
		}
		requireNotDraining(ctx, t, user, g.Source, g.Target)
		target := a.imageNode(ctx, t, c.Actor, g.Target)
		require(!worker || len(chosen) == 0 || target.workerImages, 409, "image_target_unsupported")
		g.Generation = target.generation
		for k := range g.Images {
			g.Images[k].Copy = id()
		}
		// A direct, explicit delegation on the owner's own host needs no transfer consent.
		if g.Target == g.Source && c.pass().direct && !slices.ContainsFunc(g.Documents, func(d cardDocument) bool { return d.Node != "" && d.Node != g.Source }) {
			c.images = &g
			return
		}
		receipt := toolIntent(ctx)
		if old := receipt.lookup(ctx, t); old != "" {
			question = old
			return
		}
		task := a.resolveTaskAttachment(ctx, t, user, c.Bot, i, nil)
		automatic := task == ""
		purpose := firstConfigured(i.str("task"), i.str("body"))
		require(purpose != "" && len([]rune(purpose)) <= 4000 && a.receiptSafeText(purpose) == purpose, 400, "explicit image purpose required")
		if task == "" {
			task = a.insertTask(ctx, t, user, c.Bot, c.Session, "doing", input{"title": jsonString(textPreview(purpose, 120))})
		}
		changed(ctx, t, `UPDATE items SET status='needs-you' WHERE user_id=$1 AND id=$2 AND session_id=$3 AND bot_id=$4 AND status='doing'`, user, task, c.Session, c.Bot)
		var names []string
		for _, im := range chosen {
			names = append(names, im.Filename)
		}
		for _, d := range g.Documents {
			names = append(names, d.Name)
		}
		var device string
		must(t.QueryRowContext(ctx, "SELECT coalesce(nullif(alias,''),name) FROM agent_nodes WHERE user_id=$1 AND id=$2", user, g.Target).Scan(&device))
		dest := strings.TrimSpace(recipient + " " + device + " (" + g.Target + ")")
		lang := userLanguage(ctx, t, user)
		title := localized(lang, "允许发送原图吗？", "Send the original images?")
		if len(g.Documents) > 0 {
			title = localized(lang, "允许发送附件吗？", "Send the attachments?")
		}
		summary := fmt.Sprintf(localized(lang, "将 %s 发给 %s，用于%s。仅限本次任务。", "Send %s to %s for this task only? Purpose: %s"), strings.Join(names, ", "), dest, purpose)
		question = id()
		options := []protocol.WorkerOption{{ID: "allow", Label: localized(lang, "仅本次允许", "Allow once")}, {ID: "deny", Label: localized(lang, "不发送", "Do not send")}}
		card := map[string]any{"kind": "worker-decision", "decision_kind": "task-question", "title": title, "description": summary, "target_kind": "image-delivery", "target_id": g.Target,
			"worker_decision": map[string]any{"worker_id": question, "question_id": question, "kind": "decision", "title": title, "summary": summary, "options": options, "allow_custom_input": false}}
		insertDecision(ctx, t, user, c.Session, c.Turn, task, question, summary, card, imageApproval{g, i, automatic}, nil)
		changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=clock_timestamp(),last_message_preview=$2 WHERE id=$1`, c.Session, title)
		refreshSessionNeedsYou(ctx, t, user, c.Session)
		receipt.save(ctx, t, question)
	})
	return question
}

func (a *app) imageSource(ctx context.Context, p actor, g imageDelivery, im turnImage) []byte {
	var content []byte
	if im.Stored {
		meta := readAttachmentMeta(ctx, a.db, p.UserID, im.ID, false)
		require(!meta.Deleting && meta.Message.String == firstConfigured(im.Message, g.Message) && meta.Session.String == g.Session && meta.Bot.String == g.Bot, 409, "image_unavailable")
		b, err := a.readAttachmentObject(ctx, meta)
		require(err == nil, 409, "image_source_unavailable")
		content = b
	} else {
		n := a.imageNode(ctx, a.db, p, g.Source)
		tr := protocol.Transfer{ID: im.ID, ChatBotID: g.Bot, ChatSessionID: g.Session, ChatCacheID: g.Cache, TargetNodeID: g.Source, FileName: im.Filename, FileSize: im.Size, SHA256: im.Hash}
		for offset := int64(0); offset < im.Size; offset += protocol.ResourceChunk {
			out := resourceRPC(ctx, n, protocol.Message{UserID: p.UserID, NodeID: g.Source, SessionID: g.Session, Transfer: &tr, Resource: &protocol.ResourceRPC{Op: "read_upload", Offset: offset}})
			require(int64(len(out.Data)) == min(im.Size-offset, protocol.ResourceChunk), 409, "image_source_changed")
			content = append(content, out.Data...)
		}
	}
	require(int64(len(content)) == im.Size && digest(string(content)) == im.Hash && http.DetectContentType(content) == im.MIME, 409, "image_source_changed")
	return content
}

func (im turnImage) publicRef() json.RawMessage {
	return mustJSON(map[string]any{"kind": "file", "ref": im.ID, "size": im.Size, "display_name": im.Filename, "managed_copy": !im.Stored})
}

func (g imageDelivery) copies() []turnImage {
	out := slices.Clone(g.Images)
	for n := range out {
		out[n].ID, out[n].Copy, out[n].Stored, out[n].Message = out[n].Copy, "", false, ""
	}
	return out
}

func imageResources(ctx context.Context, q querier, user, bot, session, node, cache string, images []turnImage) []json.RawMessage {
	var resources []json.RawMessage
	for _, im := range images {
		var path string
		err := q.QueryRowContext(ctx, `SELECT u.saved_path FROM chat_uploads u
   JOIN session_intent_receipts d ON d.scope='session-cache' AND `+directoryUpload+`
   WHERE u.user_id=$1 AND d.bot_id=$2 AND u.session_id=$3 AND u.node_id=$4 AND d.result_id=$5 AND u.id=$6
   AND u.sha256=$7 AND u.filename=$8 AND u.size_bytes=$9 AND NOT u.deleting AND u.saved_path IS NOT NULL
   AND NOT EXISTS(SELECT FROM session_attachments a WHERE a.id=u.id AND a.deleting)`,
			user, bot, session, node, cache, im.ID, im.Hash, im.Filename, im.Size).Scan(&path)
		require(err != sql.ErrNoRows, 409, "image_unavailable")
		must(err)
		resources = append(resources, mustJSON(map[string]string{"id": im.ID, "filename": im.Filename, "mime_type": im.MIME, "sha256": im.Hash, "path": path}))
	}
	return resources
}

// Allocate a new upload in the destination's generation, without creating
// a downloadable attachment. The account lock never spans a network read.
func (a *app) deliverImages(ctx context.Context, c callContext, g imageDelivery) {
	p := c.Actor
	var target *nodeConn
	var transfers []protocol.Transfer
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		requireWorkspaceTurn(ctx, t, c)
		g.check(ctx, t, p)
		requireNotDraining(ctx, t, p.UserID, g.Source, g.Target)
		target = a.imageNode(ctx, t, p, g.Target)
		require(len(g.Images) == 0 || target.generation == g.Generation, 409, "image_target_changed")
		if g.Recipient != "" {
			require(c.Bot == g.Recipient && c.host.frame.HostEpoch == g.Epoch && target == c.host.n, 403, "image recipient changed")
		} else {
			require((len(g.Images) == 0 || target.workerImages) && c.Bot == g.Bot && c.Session == g.Session, 409, "image_target_unsupported")
		}
		for _, im := range g.Images {
			tr := protocol.Transfer{ID: im.Copy, TargetNodeID: g.Target, ChatSessionID: c.Session, FileName: im.Filename, FileSize: im.Size, SHA256: im.Hash}
			trackUpload(ctx, t, p.UserID, c.Bot, g.Target, &tr)
			intentReceipt{p.UserID, c.Bot, c.Session, "image-copy", tr.ID, im.Hash}.save(ctx, t, c.SourceMessageID)
			transfers = append(transfers, tr)
		}
	})
	for k, tr := range transfers {
		data := a.imageSource(ctx, p, g, g.Images[k])
		require(c.workspaceLive(ctx, a.db) && a.imageNode(ctx, a.db, p, g.Target) == target, 409, "image_target_changed")
		saved := sendAttachment(ctx, target, tr, data)
		changed(ctx, a.db, `UPDATE chat_uploads SET saved_path=$2 WHERE id=$1 AND user_id=$3 AND NOT deleting`, tr.ID, saved, p.UserID)
	}
}

func (a *app) continueImages(ctx context.Context, j *collaborationJob) (completed bool) {
	if j.From != "owner" && (j.From != "pai" || j.Kind != "request") {
		return false
	}
	var raw []byte
	if j.From == "owner" {
		err := a.db.QueryRowContext(ctx, `SELECT d.payload_json->'proposal' FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
    WHERE (d.user_id,d.session_id,d.task_id,d.id,d.result_ref)=($1,$2,$3,$4,$5)
    AND d.kind='task-question' AND d.target_kind='image-delivery' AND d.status='accepted' AND `+taskOptionID+`='allow'`,
			j.User, j.Session, j.Task, j.Collaboration, j.ID).Scan(&raw)
		mustUnlessNoRows(err)
	} else {
		if j.Attachments == "[]" {
			return false
		}
		err := a.db.QueryRowContext(ctx, "SELECT queue_input->'image_delivery' FROM session_messages WHERE id=$1 AND session_id=$2", j.ID, j.Session).Scan(&raw)
		mustUnlessNoRows(err)
	}
	if raw == nil {
		return false
	}
	x := j.hostJob.host
	c := x.call
	c.Collaboration, c.Scheduled, c.RootOrigin, c.WorkspaceWriteMode = true, true, originOwner, "continuation"
	c.Until, _ = ctx.Deadline()
	x.call.Until = c.Until
	if j.From == "pai" {
		var g imageDelivery
		must(json.Unmarshal(raw, &g))
		a.deliverImages(ctx, c, g)
		x.incoming = &g
		return false
	}
	// Only the original, explicit option authorizes this exact immutable call.
	// It never becomes a general image grant for the next model turn.
	var approved imageApproval
	must(json.Unmarshal(raw, &approved))
	g, args := approved.Delivery, approved.Args
	require(g.Bot == j.Bot && g.Session == j.Session, 403, "image authorization scope")
	delete(args, "task_code")
	args["task_id"] = jsonString(j.Task)
	c.images = &g
	c.SourceTaskID = j.Task
	c.TaskID = j.Task
	op := digest(j.ID)
	if g.Recipient != "" {
		args["to_bot_id"] = jsonString(g.Recipient)
		a.sendCollaboration(withToolIntent(ctx, c, "send_to_bot", op, args), c, args)
	} else {
		args["node_id"] = jsonString(g.Target)
		ctx = context.WithValue(withToolIntent(ctx, c, "dispatch_worker", op, args), workspaceCallContextKey{}, c)
		a.dispatch(ctx, c.Actor, c.Bot, args, c.Permission, dispatchOrigin{Session: c.Session, Turn: c.Turn, autoImageTask: approved.Auto})
	}
	return true
}

func (d *collaborationDispatcher) deliverImageTurn(parent context.Context, j *collaborationJob) (done bool) {
	defer func() {
		if v := recover(); v != nil {
			code := "image_delivery_interrupted"
			if _, ok := v.(devicePaused); ok {
				code = devicePausedCode
			}
			if e, ok := v.(apiError); ok {
				key, _, _ := strings.Cut(e.message, ":")
				switch key {
				case "image_unavailable", "image_source_changed", "image_source_unavailable", "image_target_changed", "image_target_unsupported", "NODE_OFFLINE", "CLOUD_STORAGE_QUOTA_EXCEEDED", "DELIVERY_UNKNOWN", "ACCESS_REVOKED", "FILE_CHANGED":
					code = key
				}
			}
			log.Printf("event=image_delivery card_id=%s code=%s cause_type=%T", j.ID, code, v)
			j.Prompt += "\nOriginal image delivery was not confirmed (" + code + "). No image input is available."
			j.hostJob.host.incoming = nil
			if j.From == "pai" {
				d.saveOutcome(j, chatModelReply{}, modelRejected)
				done = true
			}
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	if !d.app.continueImages(ctx, j) {
		x := j.hostJob.host
		if x.incoming != nil && time.Now().After(x.offer.Deadline) {
			if code := x.reserve(ctx); code != "" {
				fail(409, code)
			}
		}
		return false
	}
	d.saveOutcome(j, chatModelReply{}, nil)
	return true
}

// Keep delegated images only as long as the originating card or a scoped
// execution still needs them. Existing upload cleanup retries after reconnect.
const imageCopy = `(d.user_id,d.session_id,d.intent_key,d.request_hash)=(u.user_id,u.session_id,u.id,u.sha256) AND d.scope='image-copy'`

func retireImages(ctx context.Context, q querier, user string) {
	exec(ctx, q, `UPDATE chat_uploads u SET deleting=true FROM session_intent_receipts d
  WHERE `+imageCopy+` AND ($1='' OR u.user_id=$1) AND NOT u.deleting
   AND NOT EXISTS(SELECT FROM task_cards c WHERE c.user_id=u.user_id AND c.status IN `+cardActive+` AND
   (c.id=d.result_id OR c.to_kind='device' AND c.origin_session_id=u.session_id AND c.attachments @> jsonb_build_array(jsonb_build_object('ref',u.id))))`, user)
}

// The socket reader must remain available for delete_upload acknowledgments.
func (a *app) flushImageCleanup(ctx context.Context, user string) {
	var pending bool
	if err := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM chat_uploads u JOIN session_intent_receipts d
 ON `+imageCopy+` WHERE u.user_id=$1 AND u.deleting)`, user).Scan(&pending); err == nil && pending {
		go a.cleanupUploads(context.WithoutCancel(ctx), user, "")
	}
}
