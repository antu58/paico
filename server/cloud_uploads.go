package main

import (
	"context"
	"encoding/json"
	"time"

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

func trackUpload(ctx context.Context, q querier, user, node string, t protocol.Transfer) {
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

// Only server-issued identities cross the deletion boundary, never a path
// from a message, a local reference, or even the host's saved_path receipt.
func (a *app) cleanupUploads(ctx context.Context, user, node string) {
	defer func() { _ = recover() }() // A lost RPC leaves its durable work for reconnect.
	var pending []protocol.Transfer
	must(json.Unmarshal(many(ctx, a.db, `SELECT id,node_id AS target_node_id,session_id AS chat_session_id,filename AS file_name,size_bytes AS file_size,sha256 FROM chat_uploads WHERE user_id=$1 AND deleting AND ($2='' OR node_id=$2)`, user, node), &pending))
	for _, t := range pending {
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(user, t.TargetNodeID)]
		a.nodesMu.Unlock()
		if n == nil || !n.chatUploads {
			continue
		}
		func() {
			defer func() { _ = recover() }()
			defer a.fileLocks.lock("offer/" + t.ID)()
			ack := n.deviceRPC(ctx, protocol.Message{Type: protocol.ResourceRequest, UserID: user, SessionID: t.ChatSessionID, Transfer: &t, Resource: &protocol.ResourceRPC{Op: "delete_upload"}}, 30*time.Second, "NODE")
			if ack.Error == "" && ack.Transfer != nil && ack.Transfer.ID == t.ID {
				exec(ctx, a.db, `DELETE FROM chat_uploads WHERE user_id=$1 AND id=$2 AND deleting`, user, t.ID)
			}
		}()
	}
}
