package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// The socket, not an HTTP parameter, selects the account and desktop. The
// reader must remain free to receive the size and deletion acknowledgements.
func (a *app) sessionFiles(ctx context.Context, n *nodeConn, m protocol.Message) {
	defer n.storageRequests.Add(-1)
	var out protocol.SessionFileInfo
	defer func() {
		if err := recover(); err != nil {
			out = protocol.SessionFileInfo{Error: "UNAVAILABLE"}
			if e, ok := err.(apiError); ok {
				switch e.message {
				case cacheBusy:
					out.Error = "BUSY"
				case topicDenied:
					out.Error = "ACCESS_REVOKED"
				case "SESSION_FILES_CHANGED":
					out.Error = e.message
				}
			}
		}
		_ = n.sendControl(protocol.Message{Type: protocol.SessionFilesResult, ConnectionID: n.generation, RequestID: m.RequestID, Payload: mustJSON(out)})
	}()
	var version string
	require(json.Unmarshal(m.Payload, &version) == nil, 400, topicDenied)
	p, node, session := n.host.actor, n.host.node, m.SessionID
	bot := lookupConversationBot(ctx, a.db, p, session, internalConversation)
	require(bot != "", 403, topicDenied)
	var key string
	err := a.db.QueryRowContext(ctx, `SELECT result_id FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2
		AND session_id=$3 AND scope='session-cache' AND intent_key=$4`, p.UserID, bot, session, node).Scan(&key)
	if err == sql.ErrNoRows {
		require(version == "", 409, "SESSION_FILES_CHANGED")
		return
	}
	must(err)
	size, ok := a.cacheRPC(ctx, p.UserID, bot, session, node, key, "session_cache_size")
	require(ok, 503, "UNAVAILABLE")
	confirmation := func(q querier) string {
		return digest(n.generation + ":" + key + ":" + strconv.FormatInt(size, 10) + ":" + historyVersion(ctx, q, p.UserID, session))
	}
	if version == "" {
		out = protocol.SessionFileInfo{Size: size, Version: confirmation(a.db)}
		return
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.nodesMu.Lock()
		current := a.nodes[nodeKey(p.UserID, node)] == n
		a.nodesMu.Unlock()
		require(current && !n.paused.Load() && n.expiresAt.Load() > time.Now().UnixNano() && lookupConversationBot(ctx, t, p, session, internalConversation) == bot, 403, topicDenied)
		a.requireCacheIdle(ctx, t, p.UserID, session)
		require(version == confirmation(t), 409, "SESSION_FILES_CHANGED")
		retireLocalSessionFiles(ctx, t, p.UserID, bot, session, node)
	})
	a.cleanupDirectories(ctx, p.UserID, node)
	require(!exists(ctx, a.db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND bot_id=$3", p.UserID, node, bot+":"+session+":"+key), 503, "UNAVAILABLE")
}
