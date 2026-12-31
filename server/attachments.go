package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

type attachmentMetadata struct {
	Source     string `json:"source"`
	ID         string `json:"id"`
	Filename   string `json:"filename"`
	MimeType   string `json:"mime_type"`
	Size       int64  `json:"size_bytes"`
	Kind       string `json:"kind"`
	ContentURL string `json:"content_url"`
	Deleting   bool   `json:"deleting,omitempty"`
}

type chatAttachment struct {
	attachmentMetadata
	Object                attachmentObject
	Bot, Session, Message sql.NullString
}

const attachmentColumns = `id,filename,mime_type,size_bytes,kind,file_object_id,file_batch_id,file_upload_id,bot_id,session_id,message_id,deleting`

type attachmentScanner interface{ Scan(...any) error }

func scanAttachment(s attachmentScanner) (m chatAttachment, err error) {
	err = s.Scan(&m.ID, &m.Filename, &m.MimeType, &m.Size, &m.Kind, &m.Object.ID, &m.Object.BatchID, &m.Object.UploadID, &m.Bot, &m.Session, &m.Message, &m.Deleting)
	m.Source = "transferred"
	m.ContentURL = "/api/v1/attachments/" + m.ID + "/content"
	return
}

// Only the public metadata is serialized. Keep storage identities and scope
// fields inside the service; clients fetch content via the authenticated URL.
const publicAttachmentJSON = `jsonb_build_object('id',a.id,'source','transferred','filename',a.filename,'mime_type',a.mime_type,'size_bytes',a.size_bytes,'kind',a.kind)
	|| CASE WHEN a.deleting AND a.message_id IS NOT NULL THEN '{"cleared":true}'::jsonb
	ELSE jsonb_build_object('content_url','/api/v1/attachments/'||a.id||'/content','deleting',a.deleting) END`

// A topic references a visible owner message, never the object store. Both
// sessions must still belong to the caller. Deleting either cannot rebind a file.
const topicAttachmentSource = ` LEFT JOIN session_messages origin ON m.role='assistant'
 AND origin.id=m.queue_input->>'topic_files'
 AND origin.session_id=coalesce(m.queue_input#>>'{topic_context,source_session_id}',m.queue_input#>>'{topic_message,source_session_id}')
 AND ` + ownerHistorySource + ` AND EXISTS(SELECT FROM bot_sessions s
 WHERE s.id=origin.session_id AND s.user_id=$1 AND ` + internalTopic + `) `
const messageAttachments = `coalesce(origin.attachment_count,m.attachment_count) AS attachment_count,
 coalesce(origin.queue_input->'local_files',m.queue_input->'local_files','[]'::jsonb) AS local_files,
 coalesce(origin.queue_input->'cleared_attachments',m.queue_input->'cleared_attachments','[]'::jsonb)
 || COALESCE((SELECT jsonb_agg(` + publicAttachmentJSON + ` ORDER BY a.created_at,a.id) FROM session_attachments a
 WHERE a.user_id=$1 AND a.session_id=coalesce(origin.session_id,m.session_id)
 AND a.message_id=coalesce(origin.id,m.id)),'[]') AS attachments`
const sessionDraftAttachments = `COALESCE((SELECT json_agg(` + publicAttachmentJSON + ` ORDER BY a.created_at,a.id) FROM session_attachments a WHERE a.user_id=bot_sessions.user_id AND a.session_id=bot_sessions.id AND a.message_id IS NULL),'[]') AS draft_attachments`

func readAttachmentMeta(ctx context.Context, q querier, user, key string, lock bool) chatAttachment {
	query := `SELECT ` + attachmentColumns + ` FROM session_attachments WHERE user_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	m, err := scanAttachment(q.QueryRowContext(ctx, query, user, key))
	must(err)
	return m
}

func safeAttachmentFilename(name string) string {
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(name, "\\", "/")))
	require(name != "" && name != "." && name != ".." && name != "/" && len(name) <= 255 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0, 400, "invalid attachment filename")
	return name
}

func attachmentType(content []byte) (string, string) {
	mimeType, _, _ := mime.ParseMediaType(http.DetectContentType(content))
	// Sniffing sees only the first 512 bytes. Check the full text both on
	// upload and when resolving a card, including ordinary page breaks.
	if strings.HasPrefix(mimeType, "text/") || mimeType == "application/xml" {
		if !utf8.Valid(content) || bytes.IndexFunc(content, func(r rune) bool {
			return r < 32 && r != '\t' && r != '\r' && r != '\n' && r != '\f'
		}) >= 0 {
			return "application/octet-stream", "file"
		}
	}
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return mimeType, "image"
	default:
		return mimeType, "file"
	}
}

func singleUpload(w http.ResponseWriter, r *http.Request) *multipart.FileHeader {
	// Allow a small multipart envelope above the actual 20 MiB file limit.
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentBytes+(128<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			fail(413, "ATTACHMENT_TOO_LARGE: File exceeds 20 MiB")
		}
		fail(400, "invalid multipart attachment")
	}
	require(len(r.MultipartForm.File) == 1 && len(r.MultipartForm.File["file"]) == 1, 400, "one file required")
	f := r.MultipartForm.File["file"][0]
	require(f.Size > 0, 400, "attachment is empty")
	require(f.Size <= maxAttachmentBytes, 413, "ATTACHMENT_TOO_LARGE: File exceeds 20 MiB")
	return f
}

func (a *app) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	f := singleUpload(w, r)
	defer r.MultipartForm.RemoveAll()
	name := safeAttachmentFilename(f.Filename)
	file, err := f.Open()
	must(err)
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxAttachmentBytes+1))
	must(err)
	require(int64(len(content)) == f.Size, 400, "invalid attachment size")
	require(len(content) <= maxAttachmentBytes, 413, "ATTACHMENT_TOO_LARGE: File exceeds 20 MiB")
	mimeType, kind := attachmentType(content)
	key := id()
	meta := chatAttachment{attachmentMetadata: attachmentMetadata{Source: "transferred", ID: key, Filename: name, MimeType: mimeType, Size: int64(len(content)), Kind: kind, ContentURL: "/api/v1/attachments/" + key + "/content"}}
	bot, session := strings.TrimSpace(r.Form.Get("bot_id")), strings.TrimSpace(r.Form.Get("session_id"))
	safeID(bot)
	target := r.Form.Get("target_node_id")
	require(validNode.MatchString(target), 400, "attachment host required")
	require(session != "", 400, "请先创建会话再上传附件")
	safeID(session)
	clientUploadID := strings.TrimSpace(r.Form.Get("client_upload_id"))
	require(len(clientUploadID) <= 128 && strings.IndexFunc(clientUploadID, unicode.IsControl) < 0, 400, "invalid client upload ID")
	uploadDigest := digest(string(content))
	var host *nodeConn
	transfer := protocol.Transfer{ID: key, TargetNodeID: target, ChatSessionID: session, FileName: name, FileSize: meta.Size, SHA256: uploadDigest}
	duplicate := false
	defer a.fileLocks.lock(p.UserID + "/attachments")()
	committed := false
	defer func() {
		if committed || duplicate || host == nil {
			return
		}
		if meta.Object.valid() {
			cleanup, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			// A lost COMMIT reply is ambiguous. Do not undo storage if the
			// attachment reference actually reached the committed database.
			var retained bool
			if a.db.QueryRowContext(cleanup, `SELECT EXISTS(SELECT 1 FROM session_attachments WHERE user_id=$1 AND id=$2)`, p.UserID, key).Scan(&retained) != nil || retained {
				return
			}
			if token, err := a.attachmentToken(cleanup); err != nil || deleteAttachmentObject(cleanup, token, meta.Object, key) != nil {
				log.Print("attachment upload cleanup failed")
			}
		}
		if _, err := a.db.Exec(`UPDATE chat_uploads SET deleting=true WHERE id=$1 AND NOT EXISTS(SELECT FROM session_attachments WHERE id=$1)`, key); err == nil {
			a.cleanupUploads(context.Background(), p.UserID, target)
		}
	}()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		host = a.uploadHost(ctx, t, p, bot, session, target)
		if clientUploadID != "" {
			var existing, filename, hash string
			err := t.QueryRowContext(ctx, `SELECT id,filename,coalesce(upload_digest,'') FROM session_attachments WHERE user_id=$1 AND session_id=$2 AND client_upload_id=$3`, p.UserID, session, clientUploadID).Scan(&existing, &filename, &hash)
			if err == nil {
				require(filename == name && hash == uploadDigest, 409, "client upload ID already used for a different file")
				duplicate = true
				meta = readAttachmentMeta(ctx, t, p.UserID, existing, false)
				require(!meta.Deleting, 409, "attachment deletion in progress")
				return
			}
			if err != sql.ErrNoRows {
				must(err)
			}
		}
		trackUpload(ctx, t, p.UserID, bot, target, &transfer)
	})
	if !duplicate {
		// Recheck ownership and the session after upload, before linking the object.
		require(a.storeAttachment(ctx, &meta, content) == nil, 503, "attachment storage unavailable")
		saved := sendAttachment(ctx, host, transfer, content)
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(host == a.uploadHost(ctx, t, p, bot, session, target), 409, "HOST_CHANGED")
			changed(ctx, t, `UPDATE chat_uploads SET saved_path=$2 WHERE id=$1 AND NOT deleting`, key, saved)
			exec(ctx, t, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind,client_upload_id,upload_digest)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''),$13)`, meta.ID, p.UserID, bot, session, meta.Object.ID, meta.Object.BatchID, meta.Object.UploadID, meta.Filename, meta.MimeType, meta.Size, meta.Kind, clientUploadID, uploadDigest)
		})
	}
	committed = true
	jsonOut(w, http.StatusCreated, meta.attachmentMetadata)
}

func (a *app) attachmentContent(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	meta := readAttachmentMeta(ctx, a.db, p.UserID, key, false)
	require(!meta.Deleting, 404, "附件正在删除")
	require(meta.Object.valid() && meta.Size > 0 && meta.Size <= maxAttachmentBytes, 503, "invalid attachment metadata")
	w.Header().Set("Cache-Control", "private, no-store")
	start, end, status := responseRange(w, r, meta.Size)
	if status == 416 {
		return
	}
	var interval, contentRange string
	if status == 206 {
		interval = fmt.Sprintf("bytes=%d-%d", start, end-1)
		contentRange = fmt.Sprintf("bytes %d-%d/%d", start, end-1, meta.Size)
	}
	token, err := a.attachmentToken(ctx)
	require(err == nil, 503, "attachment content unavailable")
	resp, err := openManagedFile(ctx, token, meta.Object.ID, interval)
	if attachmentMissing(err) {
		fail(404, "attachment not found")
	}
	require(err == nil, 503, "attachment content unavailable")
	defer resp.Body.Close()
	require(resp.StatusCode == status && resp.Header.Get("Content-Range") == contentRange && (resp.ContentLength < 0 || resp.ContentLength == end-start), 503, "attachment content size mismatch")
	if status == 206 {
		w.Header().Set("Content-Range", contentRange)
	}
	// Never present arbitrary HTML, SVG or script as inline same-origin content.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start, 10))
	w.Header().Set("Vary", "Authorization")
	w.Header().Set("Content-Type", meta.MimeType)
	if meta.Kind != "image" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": meta.Filename}))
	}
	w.WriteHeader(status)
	// A short stream remains truncated. Never append an error document.
	_, _ = io.CopyN(w, resp.Body, end-start)
}

// Pin a single connection and acquire the same account lock used by all
// ordinary authorization transactions. Autocommit per-object cleanup on this
// connection avoids nested-pool deadlocks when concurrent deletes wait for
// the account lock. Never return a locked connection to the pool.
func (a *app) attachmentDeletionConn(ctx context.Context, user string) (*sql.Conn, func()) {
	conn, err := a.db.Conn(ctx)
	must(err)
	discard := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }); _ = conn.Close() }
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtextextended($1,1))`, user); err != nil {
		discard()
		must(err)
	}
	return conn, func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var released bool
		if err := conn.QueryRowContext(cleanup, `SELECT pg_advisory_unlock(hashtextextended($1,1))`, user).Scan(&released); err != nil || !released {
			discard()
			return
		}
		_ = conn.Close()
	}
}

// A node may call Core for its storage lease. Release both the advisory lock
// and the SQL connection before requesting cleanup, even on partial failure.
func (a *app) withChatDeletion(ctx context.Context, user string, fn func(*sql.Conn)) {
	defer a.cleanupUploads(context.WithoutCancel(ctx), user, "")
	defer a.fileLocks.lock(user + "/attachments")()
	conn, release := a.attachmentDeletionConn(ctx, user)
	defer release()
	fn(conn)
}

func (a *app) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		meta := readAttachmentMeta(ctx, conn, p.UserID, key, false)
		require(!meta.Message.Valid, 409, "sent attachment belongs to its session")
		a.deleteAttachmentObjectRow(ctx, conn, p.UserID, meta)
	})
	w.WriteHeader(http.StatusNoContent)
}

// Call under userLock. The deletion marker and each successful cleanup commit
// independently of the enclosing session/member removal. A transaction failure
// can no longer resurrect metadata for an already deleted remote object.
func (a *app) deleteAttachmentObjectRow(ctx context.Context, conn *sql.Conn, user string, meta chatAttachment) {
	token, err := a.attachmentToken(ctx)
	require(err == nil, 503, "ATTACHMENT_CLEANUP_FAILED: 附件删除失败，请重试")
	exec(ctx, conn, `UPDATE session_attachments SET deleting=true WHERE user_id=$1 AND id=$2`, user, meta.ID)
	require(deleteAttachmentObject(ctx, token, meta.Object, meta.ID) == nil, 503, "ATTACHMENT_CLEANUP_FAILED: 附件删除失败，请重试")
	// Complete bookkeeping even when the browser disconnects after remote DELETE.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	exec(cleanup, conn, `WITH removed AS (DELETE FROM session_attachments WHERE user_id=$1 AND id=$2 RETURNING *),
		remembered AS (UPDATE session_messages m SET queue_input=jsonb_set(m.queue_input,'{cleared_attachments}',
			COALESCE(m.queue_input->'cleared_attachments','[]') || jsonb_build_array(`+publicAttachmentJSON+`))
			FROM removed a WHERE m.id=a.message_id AND m.session_id=a.session_id)
		UPDATE chat_uploads SET deleting=true WHERE user_id=$1 AND id IN (SELECT id FROM removed)`, user, meta.ID)
}

// Never sweep sent history; this is invoked only upon deletion of its owner
// session or member. Account mutation serialization is held by the caller.
func (a *app) deleteAttachmentFiles(ctx context.Context, conn *sql.Conn, user, key string, byBot bool) {
	where := `session_id=$2`
	if byBot {
		where = `(bot_id=$2 OR session_id IN (SELECT id FROM bot_sessions WHERE user_id=$1 AND bot_id=$2))`
	}
	rows, err := conn.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM session_attachments WHERE user_id=$1 AND `+where+` ORDER BY id`, user, key)
	must(err)
	var attachments []chatAttachment
	func() {
		defer rows.Close()
		for rows.Next() {
			m, err := scanAttachment(rows)
			must(err)
			attachments = append(attachments, m)
		}
		must(rows.Err())
	}()
	for _, meta := range attachments {
		a.deleteAttachmentObjectRow(ctx, conn, user, meta)
	}
}

func parseAttachmentIDs(i input) []string {
	var ids []string
	if raw, ok := i["attachment_ids"]; ok {
		require(json.Unmarshal(raw, &ids) == nil && len(ids) <= protocol.MaxChatAttachments, 400, "invalid attachment list (maximum 5)")
	}
	seen := make(map[string]bool, len(ids))
	for _, key := range ids {
		safeID(key)
		require(!seen[key], 400, "duplicate attachment")
		seen[key] = true
	}
	return ids
}

// Bind references in the admission transaction; the host fetches content on demand.
func (a *app) bindChatAttachments(ctx context.Context, t *sql.Tx, p actor, bot, session, messageID string, ids []string, files []localFileRef) []chatAttachment {
	selected := make([]chatAttachment, 0, len(ids))
	var imageBytes int64
	count := len(ids)
	for _, file := range files {
		if file.imageMIME() == "" {
			continue
		}
		require(file.Source == "transferred", 409, "CHAT_IMAGE_UPLOAD_REQUIRED: 请将图片作为附件上传")
		count++
		require(count <= protocol.MaxChatAttachments, 400, "invalid attachment list (maximum 5)")
		require(file.SizeBytes <= protocol.MaxCloudUploadBytes, 413, "CHAT_IMAGE_SIZE_EXCEEDED: 单张图片不能超过 20 MiB")
		imageBytes += file.SizeBytes
	}
	for _, key := range ids {
		meta := readAttachmentMeta(ctx, t, p.UserID, key, true)
		require(!meta.Deleting && !meta.Message.Valid && meta.Bot.Valid && meta.Bot.String == bot && meta.Session.Valid && meta.Session.String == session, 409, "attachment already used or belongs to another conversation")
		if meta.Kind == "image" {
			imageBytes += meta.Size
		}
		selected = append(selected, meta)
	}
	require(imageBytes <= protocol.MaxChatImageBytes, 413, "CHAT_IMAGE_SIZE_EXCEEDED: Images exceed 40 MiB per message")
	for _, meta := range selected {
		require(exists(ctx, t, `SELECT FROM chat_uploads u JOIN bots b ON b.user_id=u.user_id AND b.id=$2
			WHERE u.id=$1 AND u.user_id=$3 AND u.session_id=$4 AND u.node_id=b.host_node_id AND u.saved_path IS NOT NULL AND NOT u.deleting`, meta.ID, bot, p.UserID, session), 409, "HOST_CHANGED")
		changed(ctx, t, `UPDATE session_attachments SET bot_id=$3,session_id=$4,message_id=$5 WHERE user_id=$1 AND id=$2 AND message_id IS NULL`, p.UserID, meta.ID, bot, session, messageID)
	}
	return selected
}

// Pre-existing dispatches bind their original owner attachments on resume.
func bindWorkerImages(ctx context.Context, t *sql.Tx, j *protocol.Job, ids []string) {
	var selected []turnImage
	must(json.Unmarshal(many(ctx, t, `SELECT a.id,a.filename,a.mime_type,u.sha256,a.size_bytes::text AS size_bytes
 FROM session_attachments a JOIN chat_uploads u USING(user_id,session_id,id)
 WHERE a.user_id=$1 AND a.bot_id=$2 AND a.session_id=$3 AND u.node_id=$4 AND a.id=ANY($5)
 AND a.kind='image' AND a.message_id IS NOT NULL AND NOT a.deleting ORDER BY a.created_at,a.id`,
		j.UserID, j.BotID, j.SessionID, j.NodeID, pq.Array(ids)), &selected))
	require(len(selected) == len(ids), 409, "image_unavailable")
	j.Images = imageResources(ctx, t, j.UserID, j.BotID, j.SessionID, j.NodeID, j.CacheID, selected)
}
