package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/antu58/paico/packages/protocol"
)

// A chat upload is bound to one live owner connection. A regular device-to-
// device transfer has no chat scope and never enters the cleanup ledger.
func (a *app) uploadHost(ctx context.Context, q querier, p actor, bot, session, target string) *nodeConn {
	require(a.requireWritableChat(ctx, q, p, session) == bot, 404, "session not found")
	require(exists(ctx, q, `SELECT FROM bots WHERE user_id=$1 AND id=$2 AND host_node_id=$3`, p.UserID, bot, target), 409, "HOST_CHANGED: attachment target changed")
	h := a.hosts(ctx, q, p, target)[target]
	require(h != nil && h.Owned, 403, "attachment host unavailable")
	require(h.Online, 409, "PAI_HOST_OFFLINE: 派派所在电脑已离线，无法发送附件")
	require(h.conn.chatUploads, 409, "UNSUPPORTED: update the receiving computer")
	return h.conn
}

func trackUpload(ctx context.Context, q *sql.Tx, user, bot, node string, t *protocol.Transfer) {
	t.ChatBotID = bot
	t.ChatCacheID = sessionDirectory(ctx, q, user, bot, t.ChatSessionID, node)
	exec(ctx, q, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256) VALUES($1,$2,$3,$4,$5,$6,$7)`, t.ID, user, node, t.ChatSessionID, t.FileName, t.FileSize, t.SHA256)
}

// Private previews and cloud files already arrive over authenticated multipart.
// Stream those bytes once to the same managed receiver, never to a fallback.
func sendAttachment(ctx context.Context, n *nodeConn, t protocol.Transfer, content []byte) string {
	var offset int64
	call := func(op string, data []byte) protocol.Message {
		return resourceRPC(ctx, n, protocol.Message{SessionID: t.ChatSessionID, Transfer: &t, Resource: &protocol.ResourceRPC{Op: op, Offset: offset}, Data: data})
	}
	call("begin", nil)
	committed := false
	defer func() {
		if !committed {
			defer func() { _ = recover() }()
			call("abort", nil)
		}
	}()
	for len(content) > 0 {
		count := min(len(content), protocol.ResourceChunk)
		ack := call("write", content[:count]).Resource
		offset += int64(count)
		require(ack != nil && ack.Offset == offset, 409, "INTERRUPTED: invalid offset")
		content = content[count:]
	}
	ack := call("commit", nil).Transfer
	require(ack != nil && ack.ID == t.ID && ack.FileSize == t.FileSize && ack.SHA256 == t.SHA256 && ack.FileName == t.FileName && absoluteDevicePath(ack.SavedPath) && localFileText(ack.SavedPath, 2048), 409, "DELIVERY_UNKNOWN: missing attachment receipt")
	committed = true
	return ack.SavedPath
}

const uploadMessage = `m.session_id=u.session_id AND m.queue_input->'local_files' @>
 jsonb_build_array(jsonb_build_object('node_id',u.node_id,'path',u.saved_path))`
const draftUpload = `NOT u.deleting AND u.saved_path IS NOT NULL
 AND NOT EXISTS (SELECT FROM session_attachments a WHERE a.id=u.id)
 AND NOT EXISTS (SELECT FROM session_intent_receipts d WHERE ` + imageCopy + `)
 AND NOT EXISTS (SELECT FROM session_messages m WHERE ` + uploadMessage + `)`

// Device drafts have no server-side removal event or creation timestamp.
// Retire only copies unreferenced on two daily passes. A restart resets the grace period.
func (a *app) sweepUploadDrafts(previous map[string][]string) (next map[string][]string) {
	defer func() {
		if recover() != nil {
			log.Print("chat draft cleanup interrupted")
		}
	}()
	ctx := context.Background()
	for user, ids := range previous {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			exec(ctx, t, `UPDATE chat_uploads u SET deleting=true WHERE u.user_id=$1 AND u.id=ANY($2) AND `+draftUpload, user, pq.Array(ids))
		})
	}
	retireImages(ctx, a.db, "")
	// Retry lost replies even when the original connection stayed online.
	var pending []struct{ User string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS "user" FROM host_bot_cleanup WHERE strpos(bot_id,':')>0
		UNION SELECT user_id FROM chat_uploads WHERE deleting`), &pending))
	for _, row := range pending {
		a.cleanupUploads(ctx, row.User, "")
	}
	rows, err := a.db.QueryContext(ctx, `SELECT u.user_id,u.id FROM chat_uploads u WHERE `+draftUpload)
	must(err)
	defer rows.Close()
	next = map[string][]string{}
	for rows.Next() {
		var user, key string
		must(rows.Scan(&user, &key))
		next[user] = append(next[user], key)
	}
	must(rows.Err())
	return next
}

// Only server-issued identities cross the deletion boundary, never a path
// from a message, a local reference, or even the host's saved_path receipt.
func (a *app) cleanupUploads(ctx context.Context, user, node string) {
	defer func() { _ = recover() }() // A lost RPC leaves its durable work for reconnect.
	a.cleanupDirectories(ctx, user, node)
	// Only cloud hosts had private managed uploads before session caches.
	// Never send a legacy deletion to a user's transfer destination.
	exec(ctx, a.db, `DELETE FROM chat_uploads u WHERE user_id=$1 AND deleting AND ($2='' OR node_id=$2)
		AND NOT `+cloudUpload+` AND NOT EXISTS (SELECT FROM session_intent_receipts d
		WHERE d.scope='session-cache' AND `+directoryUpload+`)`, user, node)
	var pending []protocol.Transfer
	must(json.Unmarshal(many(ctx, a.db, `SELECT u.id,u.node_id AS target_node_id,u.session_id AS chat_session_id,u.filename AS file_name,u.size_bytes AS file_size,u.sha256,
		d.bot_id AS chat_bot_id,d.result_id AS chat_cache_id FROM chat_uploads u LEFT JOIN session_intent_receipts d
		ON d.scope='session-cache' AND `+directoryUpload+`
		WHERE u.user_id=$1 AND u.deleting AND ($2='' OR u.node_id=$2)`, user, node), &pending))
	for _, t := range pending {
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(user, t.TargetNodeID)]
		a.nodesMu.Unlock()
		if n == nil || !n.chatUploads || t.ChatCacheID == "" && !n.TrustedCloud {
			continue
		}
		func() {
			defer func() { _ = recover() }()
			defer a.fileLocks.lock("offer/" + t.ID)()
			ack := n.deviceRPC(ctx, protocol.Message{Type: protocol.ResourceRequest, UserID: user, SessionID: t.ChatSessionID, Transfer: &t, Resource: &protocol.ResourceRPC{Op: "delete_upload"}}, 30*time.Second, "NODE")
			if ack.Error == "" && ack.Transfer != nil && ack.Transfer.ID == t.ID {
				exec(ctx, a.db, `WITH removed AS (DELETE FROM chat_uploads WHERE user_id=$1 AND id=$2 AND deleting RETURNING *)
					DELETE FROM session_intent_receipts d USING removed u WHERE `+imageCopy, user, t.ID)
			}
		}()
	}
}
