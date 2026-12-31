package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/antu58/paico/packages/canvas"
	"github.com/antu58/paico/packages/protocol"
)

type resourceCard struct {
	Schema     int               `json:"schema"`
	ID         string            `json:"id"`
	Rev        int               `json:"rev"`
	Kind       string            `json:"kind"`
	Title      string            `json:"title"`
	Items      []resourceItem    `json:"items,omitempty"`
	Versions   []artifactVersion `json:"versions,omitempty"`
	Operation  string            `json:"operation,omitempty"`
	Target     string            `json:"target_node_id,omitempty"`
	TargetName string            `json:"target_name,omitempty"`
	Status     string            `json:"status,omitempty"`
}
type resourceFile struct {
	Name string `json:"name"`
	Size int64  `json:"size_bytes"`
	MIME string `json:"mime_type"`
}
type artifactVersion struct {
	Status   string         `json:"status,omitempty"`
	Version  int            `json:"version"`
	Canvas   *canvasSpec    `json:"canvas,omitempty"`
	Timeline *mediaTimeline `json:"timeline,omitempty"`
	resourceFile
}
type resourceItem struct {
	ID      string `json:"id"`
	Node    string `json:"node_id"`
	Device  string `json:"device_name"`
	Preview string `json:"preview_kind,omitempty"`
	resourceFile
	Status    string `json:"status,omitempty"`
	Done      int64  `json:"bytes_done"`
	Error     string `json:"error_code,omitempty"`
	Retryable bool   `json:"retryable"`
}

// Only Card is public. No source path, fingerprint, body or capability enters
// SSE, search, model replies or the session projection.
type resourceSource struct {
	Root, Path, Activity, Stamp string
	Identity, SHA256            string
	ChunkDigest                 string
	Chunks                      []string `json:"chunks,omitempty"`
}
type resourceRecord struct {
	Card          resourceCard           `json:"resource_card"`
	Inline        bool                   `json:"inline_resource,omitempty"`
	CanvasChecked bool                   `json:"canvas_checked,omitempty"`
	Artifacts     map[int]artifactSource `json:"artifact_sources,omitempty"`
	Sources       []resourceSource       `json:"resource_sources,omitempty"`
	TargetStamp   string                 `json:"resource_target,omitempty"`
	Committing    string                 `json:"resource_committing,omitempty"`
	Turn          string                 `json:"activity_turn_id"`
	Session       string                 `json:"-"`
}

const standaloneDeclaration = `{"schema":1,"kind":"html","mode":"standalone","complete":true,"assets":[]}`

// Old published versions have no compilation result. Advertise only a
// candidate. GET /canvas must still authorize the exact bytes under resourceScope.
// Never retry a rejected declaration or expose a grant for an earlier version.
const resourceProjection = `CASE WHEN m.queue_input#>>'{resource_card,versions,-1,status}'='cleared'
 THEN CASE WHEN EXISTS (SELECT FROM jsonb_array_elements(m.queue_input#>'{resource_card,versions}') v
  WHERE v->>'status' IS DISTINCT FROM 'cleared') THEN m.queue_input
  ELSE jsonb_set(m.queue_input,'{resource_card,status}','"cleared"') END
 WHEN m.queue_input#>>'{resource_card,kind}'='artifact'
 AND m.queue_input#>>'{resource_card,status}' IS DISTINCT FROM 'cleared'
 AND NOT (m.queue_input ? 'canvas_checked')
 AND m.queue_input#>>'{resource_card,versions,-1,mime_type}'='text/html'
 AND m.queue_input#>'{resource_card,versions,-1,canvas}' IS NULL
 THEN jsonb_set(m.queue_input,'{resource_card,versions,-1,canvas}',
 '` + standaloneDeclaration + `')
 ELSE m.queue_input END`

const resourceScope = ` FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
 JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE s.user_id=$1 AND u.subject=$2 AND u.deleted_at IS NULL AND m.id=$3 AND m.role='assistant'
 AND s.activated_at IS NOT NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL
 AND m.queue_input#>>'{resource_card,status}' IS DISTINCT FROM 'cleared'
 AND m.status='sent' AND NOT m.interrupted AND m.queue_input ? 'resource_card' AND ` + workbenchSession

func loadResource(ctx context.Context, q querier, p actor, key string) resourceRecord {
	var rec resourceRecord
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT m.session_id,`+resourceProjection+resourceScope, p.UserID, p.Subject, key).Scan(&rec.Session, &raw)
	require(err != sql.ErrNoRows, 404, "NOT_FOUND: resource not found")
	must(err)
	must(json.Unmarshal(raw, &rec))
	require(rec.Card.Schema == 1 && rec.Card.ID == key, 409, "UNSUPPORTED: resource version")
	if rec.Card.Kind == "files" {
		for i := range rec.Card.Items {
			rec.Card.Items[i].classify()
		}
	}
	return rec
}

func (rec *resourceRecord) update(ctx context.Context, t *sql.Tx) {
	rec.Card.Rev++
	changed(ctx, t, `UPDATE session_messages SET content=$2,queue_input=queue_input-'resource_committing'||$3::jsonb WHERE id=$1`, rec.Card.ID, rec.Card.Title, string(mustJSON(rec)))
}

func (a *app) createResource(ctx context.Context, c callContext, tool string, i input) map[string]any {
	user, title := c.Actor.UserID, i.raw("name")
	if tool == "propose_transfer" {
		title = required(i.str("title"))
		require(localFileText(title, 120), 400, "invalid title")
	}
	receipt := toolIntent(ctx)
	rec := resourceRecord{Session: c.Session, Turn: c.Turn, Inline: tool != "propose_transfer", Card: resourceCard{Schema: 1, ID: id(), Rev: 1, Title: title}}
	check := func(t *sql.Tx) bool {
		userLock(ctx, t, user)
		requireWorkspaceTurn(ctx, t, c)
		if c.pass().direct {
			mid, _ := c.directInput(ctx, t)
			require(mid != "", 403, "owner input expired")
		} else if tool == "publish_artifact" && c.host != nil && c.host.card != nil && c.host.card.From == "owner" {
			require(exists(ctx, t, `SELECT FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
			  WHERE d.user_id=$1 AND i.bot_id=$2 AND i.session_id=$3 AND d.session_id=$3 AND d.task_id=$4 AND d.result_ref=$5
			  AND d.kind='task-question' AND d.status='accepted' AND d.decided_by='owner:'||$1 AND i.status IN `+taskActive, user, c.Bot, c.Session, c.SourceTaskID, c.SourceMessageID), 403, "answer scope expired")
		}
		if saved := receipt.lookup(ctx, t); saved != "" {
			rec = loadResource(ctx, t, c.Actor, saved)
			return true
		}
		return false
	}
	result := func() map[string]any {
		out := map[string]any{"message_id": rec.Card.ID, "rev": rec.Card.Rev}
		if rec.Card.Kind != "transfer" {
			out["markdown"] = linkedReply("", []resourceCard{rec.Card})
		}
		return out
	}
	update := i["message_id"] != nil
	var n *nodeConn
	var replay bool
	tx(ctx, a.db, func(t *sql.Tx) {
		replay = check(t)
		if replay || tool != "publish_artifact" {
			return
		}
		rec.Card.Kind = "artifact"
		a.checkSourceText(ctx, t, user, title, i.raw("content"))
		require(!update || c.pass().direct, 403, "only the owner conversation can revise an artifact")
		require(update == (i["expected_version"] != nil), 400, "message_id and expected_version required together")
		if update {
			rec = loadResource(ctx, t, c.Actor, i.str("message_id"))
			require(rec.Session == c.Session && rec.Card.Kind == "artifact" && rec.Card.Status != "cleared", 404, "NOT_FOUND: artifact not found")
			require(int64(len(rec.Card.Versions)) == i.integer("expected_version"), 409, "CONFLICT: stale version")
			rec.Card.Title, rec.Turn = title, c.Turn
		}
		body, name := i.raw("content"), i.raw("name")
		ext := strings.ToLower(path.Ext(name))
		types := map[string]string{".html": "text/html", ".htm": "text/html", ".svg": "image/svg+xml", ".txt": "text/plain", ".md": "text/markdown"}
		require(protocol.ValidUploadName(name) && !strings.HasPrefix(name, ".") && !strings.Contains(name, ":") && types[ext] != "" && !strings.ContainsRune(body, 0), 400, "invalid artifact")
		require(len(body) <= protocol.ResourceChunk && len(rec.Card.Versions) < 50, 413, "TOO_LARGE: artifact limit")

		if update {
			previous := &rec.Card.Versions[len(rec.Card.Versions)-1]
			previous.Canvas, previous.Timeline = nil, nil
		}
		v := artifactVersion{Version: len(rec.Card.Versions) + 1, resourceFile: resourceFile{name, int64(len(body)), types[ext]}}
		rec.CanvasChecked = v.MIME == "text/html"
		if rec.CanvasChecked {
			if canvas.Standalone(body) {
				v.Canvas = &canvasSpec{1, "html", true, "standalone", []string{}}
			}
			if v.Timeline = parseTimeline(body); v.Timeline != nil {
				require(v.Canvas != nil, 400, "timeline requires self-contained HTML")
				v.Timeline.checkFrames(selectedResults(ctx, t, user, c.Session, c.Turn, nil))
			}
		}
		rec.Card.Versions = append(rec.Card.Versions, v)
		src := newArtifactSource(ctx, t, c, receipt, ext, body)
		n = a.artifactHost(ctx, t, c.Actor, src)
		require(c.host == nil || c.host.n == n, 403, "ACCESS_REVOKED: host changed")
		if rec.Artifacts == nil {
			rec.Artifacts = map[int]artifactSource{}
		}
		rec.Artifacts[v.Version] = src
	})
	if replay {
		return result()
	}
	if n != nil {
		rec.Artifacts[len(rec.Card.Versions)].request(ctx, c.Actor, n, "put_artifact", []byte(i.raw("content")))
	} else {
		a.prepareFiles(ctx, c, &rec, i, tool == "propose_transfer")
		if rec.Inline {
			title = rec.Card.Items[0].Name
			rec.Card.Title = title
		}
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		if check(t) {
			return
		}
		a.checkSourceText(ctx, t, user, title, i.raw("content"))
		if n != nil {
			require(a.artifactHost(ctx, t, c.Actor, rec.Artifacts[len(rec.Card.Versions)]) == n, 409, "NODE_OFFLINE: host changed")
			if update {
				require(exists(ctx, t, `SELECT`+resourceScope+` AND m.session_id=$4 AND m.queue_input#>>'{resource_card,rev}'=$5`, user, c.Actor.Subject, rec.Card.ID, c.Session, strconv.Itoa(rec.Card.Rev)), 409, "CONFLICT: stale version")
			}
		} else {
			for n, item := range rec.Card.Items {
				a.checkSourceText(ctx, t, user, item.Name)
				rec.Sources[n].authorize(ctx, t, c.Actor, rec.Session, item.Node)
			}
		}
		if update {
			rec.update(ctx, t)
		} else {
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,history_audience,created_at)
 VALUES($1,$2,'assistant',$3,$4,$5,clock_timestamp())`, rec.Card.ID, c.Session, title, string(mustJSON(rec)), originOwner)
			if !rec.Inline {
				changed(ctx, t, `UPDATE bot_sessions SET last_message_at=clock_timestamp(),last_message_preview=$3,updated_at=clock_timestamp(),unread_count=unread_count+1 WHERE user_id=$1 AND id=$2`, user, c.Session, title)
			}
		}
		if rec.Card.Kind != "transfer" {
			changed(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{result_refs}',
              coalesce(queue_input->'result_refs','{}')||jsonb_build_object($4::text,$5::int))
              WHERE (session_id=$2 AND role='user' AND turn_id=$3) OR id IN (
               SELECT c.origin_message_id FROM `+deliveryCards+` c WHERE c.user_id=$1 AND c.delivery_session_id=$2
               AND c.turn_id=$3 AND c.status='running' AND c.origin='owner_workbench' AND c.grant_ref IS NULL)`,
				user, c.Session, c.Turn, rec.Card.ID, rec.Card.Rev)
		}
		if c.pass().direct {
			changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE session_id=$1 AND turn_id=$2 AND role='user'`, c.Session, c.Turn)
		}
		receipt.save(ctx, t, rec.Card.ID)
	})
	return result()
}

// File grants are either an exact owner selection or a successful same-chat
// execution directory. A model's bare path, device name or prior card is not a grant.
func (s *resourceSource) authorize(ctx context.Context, q querier, p actor, session, node string) {
	if node == "cloud" && strings.HasPrefix(s.Path, "/uploads/") {
		require(strings.HasPrefix(s.Path, "/uploads/"+session+"/"), 403, "ACCESS_REVOKED: upload scope")
	}
	if s.Activity != "" {
		var base string
		err := q.QueryRowContext(ctx, `SELECT CASE WHEN local_path='' AND engine='managed' AND EXISTS
 (SELECT FROM agent_nodes WHERE user_id=$1 AND id=$4 AND device_type='cloud')
 THEN '/jobs/'||id ELSE local_path END FROM workers WHERE user_id=$1 AND session_id=$2 AND id=$3 AND node_id=$4 AND root_origin='owner_workbench' AND status='succeeded'`, p.UserID, session, s.Activity, node).Scan(&base)
		mustUnlessNoRows(err)
		prefix := strings.TrimSuffix(strings.ReplaceAll(base, "\\", "/"), "/") + "/"
		require(err == nil && base != "" && strings.HasPrefix(strings.ReplaceAll(s.Path, "\\", "/"), prefix) && (s.Root == "" || base == s.Root), 403, "ACCESS_REVOKED: activity scope")
		s.Root = base
	} else {
		require(exists(ctx, q, `SELECT FROM session_messages origin WHERE session_id=$1 AND `+ownerInput+` AND status IN ('sent','sending') AND queue_input->'local_files' @> $2::jsonb`, session, string(mustJSON([]any{map[string]any{"node_id": node, "path": s.Path, "is_directory": false}}))), 403, "ACCESS_REVOKED: owner selection required")
		s.Root = s.Path[:strings.LastIndexAny(s.Path, "/\\")]
		if s.Root == "" && node == "cloud" {
			s.Root = "/"
		}
	}
}

func (a *app) resourceNode(ctx context.Context, p actor, node, expected string) (*nodeConn, string, string) {
	requireDeviceWork(ctx, a.db, p.UserID, node)
	var stamp, name, generation string
	var online bool
	err := a.db.QueryRowContext(ctx, `SELECT extract(epoch from created_at)::text,coalesce(nullif(alias,''),name),coalesce(connection_id,''),online FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3 AND (device_type='cloud' OR device_type IN ('desktop','server') AND supports_file_transfer)`, p.UserID, p.Subject, node).Scan(&stamp, &name, &generation, &online)
	mustUnlessNoRows(err)
	require(err == nil && (expected == "" || stamp == expected), 403, "ACCESS_REVOKED: device unavailable")
	n := a.connectedResource(p.UserID, node, generation, online)
	require(n.messageResources, 409, "UNSUPPORTED: device update required")
	return n, name, stamp
}

func (a *app) connectedResource(user, node, generation string, online bool) *nodeConn {
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, node)]
	a.nodesMu.Unlock()
	require(online && n != nil && n.generation == generation && time.Now().UnixNano() < n.expiresAt.Load(), 409, "NODE_OFFLINE: device offline")
	return n
}

// Never log raw errors, paths or device replies.
func resourceDenial(e apiError) string {
	switch e.message {
	case "NOT_FOUND: resource unavailable":
		return "file_not_found"
	case "ACCESS_REVOKED: resource unavailable":
		return "device_access_revoked"
	case "target not found", "ACCESS_REVOKED: device unavailable":
		return "device_unavailable"
	case "ACCESS_REVOKED: activity scope":
		return "activity_scope"
	case "ACCESS_REVOKED: owner selection required":
		return "owner_selection_required"
	case "ACCESS_REVOKED: copy required":
		return "copy_required"
	default:
		return "authorization"
	}
}

func resourceRPC(ctx context.Context, n *nodeConn, m protocol.Message) protocol.Message {
	m.Type = protocol.ResourceRequest
	out := n.deviceRPC(ctx, m, 15*time.Second, "NODE")
	if out.Error != "" {
		status := map[string]int{"NOT_FOUND": 404, "FILE_CHANGED": 409, "TOO_LARGE": 413, "CLOUD_STORAGE_QUOTA_EXCEEDED": 413, "ACCESS_REVOKED": 403, "CONFLICT": 409, "BUSY": 429, "SOURCE_RETAINED": 409, "DELIVERY_UNKNOWN": 409, "INTERRUPTED": 409}[out.Error]
		require(status != 0, 409, "INTERRUPTED: invalid device reply")
		if out.Error == "CLOUD_STORAGE_QUOTA_EXCEEDED" {
			fail(status, out.Error+": 个人云空间不足，请清理文件后重试")
		}
		fail(status, out.Error+": resource unavailable")
	}
	return out
}

func (a *app) prepareFiles(ctx context.Context, c callContext, rec *resourceRecord, i input, transfer bool) {
	p, node := c.Actor, i.str("node_id")
	if c.DeviceReceipt {
		activity := i.str("worker_id")
		require(c.host != nil && c.host.card != nil && activity != "" && (activity == c.host.card.WorkerID || slices.ContainsFunc(c.host.card.peers, func(peer map[string]any) bool { return peer["activity"] == activity })), 403, "ACCESS_REVOKED: activity scope")
	}
	card := &rec.Card
	card.Kind = "files"
	if transfer {
		card.Kind, card.Status, card.Operation, card.Target = "transfer", "pending", i.str("operation"), i.str("target")
		require(validNode.MatchString(card.Target) && card.Target != node, 400, "different target device required")
		target, name, stamp := a.resourceNode(ctx, p, card.Target, "")
		require(!target.TrustedCloud || card.Operation == "copy", 403, "ACCESS_REVOKED: copy required")
		card.TargetName, rec.TargetStamp = name, stamp
	}
	n, device, stamp := a.resourceNode(ctx, p, node, "")
	require(!transfer || !n.TrustedCloud || card.Operation == "copy", 403, "ACCESS_REVOKED: copy required")
	var paths []string
	must(json.Unmarshal(i["paths"], &paths))
	home := deviceHome(ctx, a.db, p, node)
	for idx, raw := range paths {
		requireWorkspaceTurn(ctx, a.db, c)
		file, ok := deviceDirectoryPath(protocol.ExpandDeviceHome(raw, home))
		if rel, managed := strings.CutPrefix(file, protocol.ManagedJobsDir+"/"); n.TrustedCloud && managed {
			file = "/jobs/" + rel
		}
		paths[idx] = file
		require(ok && !slices.Contains(paths[:idx], file) && localFileText(file, 2048), 400, "invalid file selection")
		src := resourceSource{Activity: i.str("worker_id"), Path: file, Stamp: stamp}
		src.authorize(ctx, a.db, p, c.Session, node)
		out := resourceRPC(ctx, n, protocol.Message{UserID: p.UserID, NodeID: node, SessionID: c.Session, Resource: &protocol.ResourceRPC{Op: "inspect", Path: file, Root: src.Root, Activity: src.Activity}})
		t, r := out.Transfer, out.Resource
		name := file[strings.LastIndexAny(file, "/\\")+1:]
		require(t != nil && r != nil && t.FileName == name && protocol.ValidUploadName(name) && transferHash.MatchString(t.SHA256) && transferHash.MatchString(r.Identity) && t.FileSize >= 0 && int64(len(r.Chunks)) == (t.FileSize+protocol.ResourceChunk-1)/protocol.ResourceChunk, 409, "INTERRUPTED: invalid snapshot")
		for _, sum := range r.Chunks {
			require(transferHash.MatchString(sum), 409, "INTERRUPTED: invalid chunk")
		}
		src.Identity, src.SHA256 = r.Identity, t.SHA256
		if transfer || t.FileSize == 0 {
			src.ChunkDigest = digest(strings.Join(r.Chunks, ","))
		}
		item := resourceItem{ID: id(), Node: node, Device: device, Status: card.Status, resourceFile: resourceFile{Name: name, Size: t.FileSize}}
		if transfer {
			require(t.FileSize <= protocol.MaxCloudUploadBytes, 413, "TOO_LARGE: transfer limit")
			item.MIME, _, _ = mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(path.Ext(name))))
			if item.MIME == "" {
				item.MIME = "application/octet-stream"
			}
		} else {
			require(t.FileSize <= protocol.ResourceFileLimit(name), 413, "TOO_LARGE: file limit")
			item.classify()
			src.Chunks = r.Chunks
		}
		card.Items = append(card.Items, item)
		rec.Sources = append(rec.Sources, src)
	}
}

func (a *app) messageResource(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, key := r.Context(), who(r), safeID(r.PathValue("id"))
	if r.Method == "POST" {
		a.controlTransfer(w, r, p, key)
		return
	}
	rec := loadResource(ctx, a.db, p, key)
	card := rec.Card
	if raw := r.PathValue("version"); raw != "" {
		version, err := strconv.Atoi(raw)
		require(err == nil && card.Kind == "artifact" && version >= 1 && version <= len(card.Versions), 404, "NOT_FOUND: version not found")
		body := a.readArtifact(ctx, p, rec, version)
		resourceHeaders(w, card.Versions[version-1].resourceFile)
		_, _ = w.Write([]byte(body))
		return
	}
	if file := r.PathValue("file"); file != "" {
		idx := slices.IndexFunc(card.Items, func(item resourceItem) bool { return item.ID == file })
		require(card.Kind == "files" && idx >= 0 && card.Items[idx].Status != "cleared", 404, "NOT_FOUND: file not found")
		a.readMessageFile(w, r, p, &rec, idx)
		return
	}
	jsonOut(w, 200, card)
}

func resourceHeaders(w http.ResponseWriter, file resourceFile) {
	resourceSecurity(w.Header())
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	h.Set("Content-Length", strconv.FormatInt(file.Size, 10))
	w.WriteHeader(200)
}

func resourceSecurity(h http.Header) {
	h.Set("Cache-Control", "private, no-store")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
}

func (a *app) checkResource(ctx context.Context, p actor, rec *resourceRecord, idx int) *nodeConn {
	require(time.Now().Before(p.Expires), 403, "ACCESS_REVOKED: login expired")
	require(exists(ctx, a.db, `SELECT`+resourceScope+` AND m.queue_input#>>'{resource_card,rev}'=$4`, p.UserID, p.Subject, rec.Card.ID, strconv.Itoa(rec.Card.Rev)), 409, "CANCELED: resource changed")
	src, item := &rec.Sources[idx], rec.Card.Items[idx]
	src.authorize(ctx, a.db, p, rec.Session, item.Node)
	n, _, _ := a.resourceNode(ctx, p, item.Node, src.Stamp)
	return n
}

func (a *app) streamResource(ctx context.Context, p actor, rec *resourceRecord, idx int, write func([]byte)) {
	a.streamResourceRange(ctx, p, rec, idx, 0, rec.Card.Items[idx].Size, write)
}

func (a *app) streamResourceRange(ctx context.Context, p actor, rec *resourceRecord, idx int, start, end int64, write func([]byte)) {
	src, item := rec.Sources[idx], rec.Card.Items[idx]
	n := a.checkResource(ctx, p, rec, idx)
	req := protocol.ResourceRPC{Op: "inspect", Root: src.Root, Activity: src.Activity, Path: src.Path, Identity: src.Identity}
	request := protocol.Message{UserID: p.UserID, NodeID: item.Node, SessionID: rec.Session, Resource: &req}
	chunks := src.Chunks
	if len(chunks) == 0 { // Pre-preview cards, empty files and transfers.
		out := resourceRPC(ctx, n, request)
		require(out.Resource != nil && out.Transfer != nil && out.Resource.Identity == src.Identity && out.Transfer.SHA256 == src.SHA256 && out.Transfer.FileSize == item.Size && digest(strings.Join(out.Resource.Chunks, ",")) == src.ChunkDigest, 409, "FILE_CHANGED: source changed")
		chunks = out.Resource.Chunks
	}
	if item.Size == 0 {
		write(nil)
		return
	}
	for offset := start - start%protocol.ResourceChunk; offset < end; offset += protocol.ResourceChunk {
		req.Op, req.Offset = "read", offset
		b := resourceRPC(ctx, n, request).Data
		require(int64(len(b)) == min(int64(protocol.ResourceChunk), item.Size-offset) && digest(string(b)) == chunks[offset/protocol.ResourceChunk], 409, "FILE_CHANGED: source changed")
		require(a.checkResource(ctx, p, rec, idx) == n, 409, "NODE_OFFLINE: source reconnected")
		write(b[max(0, start-offset):min(int64(len(b)), end-offset)])
	}
}
