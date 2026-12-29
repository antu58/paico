package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// The first write on each host grants a fresh directory. The same receipt
// covers chat uploads, the runtime's temporary files and future retries.
func sessionDirectory(ctx context.Context, t *sql.Tx, user, bot, session, node string) string {
	r := intentReceipt{user, bot, session, "session-cache", node, digest(node)}
	if key := r.lookup(ctx, t); key != "" {
		return key
	}
	key := id()
	r.save(ctx, t, key)
	return key
}

// A receipt from an older installation can coexist with a new generation.
// The path only distinguishes the layout. No path is sent for deletion.
const directoryUpload = `(d.user_id,d.session_id,d.intent_key)=(u.user_id,u.session_id,u.node_id)
	AND (u.saved_path IS NULL OR strpos(replace(u.saved_path,chr(92),'/'),'/'||d.result_id||'/'||u.id||'/')>0)`
const cloudUpload = `EXISTS (SELECT FROM agent_nodes n WHERE (n.user_id,n.id)=(u.user_id,u.node_id) AND n.device_type='cloud')`

// A scoped cleanup key is deliberately not a bot ID. Never send one in
// HostSync.Cleanup, where a bare bot ID retires the entire primary.
func retireSessionDirectories(ctx context.Context, t *sql.Tx, user, bot, session string) {
	exec(ctx, t, `WITH retired AS (
		DELETE FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND ($3='' OR session_id=$3)
		AND scope='session-cache' RETURNING user_id,bot_id,session_id,intent_key,result_id
	), delegated AS (DELETE FROM chat_uploads u USING retired d WHERE `+directoryUpload+`)
	INSERT INTO host_bot_cleanup(user_id,node_id,bot_id)
	SELECT user_id,intent_key,bot_id||':'||session_id||':'||result_id FROM retired`, user, bot, session)
	// Pre-upgrade cloud copies still need their individual digest receipts.
	exec(ctx, t, `UPDATE chat_uploads u SET deleting=true FROM bot_sessions s WHERE (s.user_id,s.id)=(u.user_id,u.session_id)
		AND s.user_id=$1 AND s.bot_id=$2 AND ($3='' OR s.id=$3)`, user, bot, session)
}

type cacheDirectory struct {
	Node string
	Key  string
	Size int64
}

func (a *app) cacheRPC(ctx context.Context, user, bot, session, node, key, op string) (size int64, ok bool) {
	if key == "" { // No generation on pre-upgrade hosts.
		return 0, false
	}
	defer func() { _ = recover() }() // A missing reply leaves the durable cleanup intact.
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, node)]
	a.nodesMu.Unlock()
	if n == nil || !n.chatUploads || n.host == nil || n.host.actor.UserID != user || n.host.node != node || n.expiresAt.Load() <= time.Now().UnixNano() {
		return 0, false
	}
	m := protocol.Message{Type: protocol.ResourceRequest, UserID: user, NodeID: node, BotID: bot, SessionID: session, Resource: &protocol.ResourceRPC{Op: op, Identity: key}}
	ack := n.deviceRPC(ctx, m, 10*time.Second, "NODE")
	r := ack.Resource
	if ack.Error != "" || r == nil || r.Op != op || r.Identity != key || r.SizeBytes < 0 {
		return 0, false
	}
	a.nodesMu.Lock()
	defer a.nodesMu.Unlock()
	return r.SizeBytes, a.nodes[nodeKey(user, node)] == n
}

func (a *app) cleanupDirectories(ctx context.Context, user, node string) {
	var pending []cacheDirectory
	must(json.Unmarshal(many(ctx, a.db, `SELECT node_id AS node,bot_id AS key FROM host_bot_cleanup
	WHERE user_id=$1 AND ($2='' OR node_id=$2) AND strpos(bot_id,':')>0`, user, node), &pending))
	for _, row := range pending {
		ids := strings.Split(row.Key, ":")
		if len(ids) != 3 {
			continue
		}
		if _, ok := a.cacheRPC(ctx, user, ids[0], ids[1], row.Node, ids[2], "clear_session_cache"); ok {
			exec(ctx, a.db, `DELETE FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND bot_id=$3`, user, row.Node, row.Key)
		}
	}
}

const cacheBusy = "SESSION_CACHE_BUSY: 会话正在执行，请等回复和设备任务完成后再清理。"

func (a *app) requireCacheIdle(ctx context.Context, q querier, user, session string) {
	// A split moves delivery, but the running process still uses its dispatch directory.
	require(!exists(ctx, q, `SELECT FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id IS NOT NULL
		UNION ALL SELECT FROM workers w LEFT JOIN task_cards c ON (c.user_id,c.id)=(w.user_id,w.id)
			WHERE w.user_id=$1 AND (w.session_id=$2 OR c.origin_session_id=$2) AND w.status IN `+collaborationActive+`
		UNION ALL SELECT FROM session_messages WHERE session_id=$2 AND (status IN ('queued','sending') OR queue_input @> '{"resource_card":{"kind":"transfer","status":"running"}}')`, user, session), 409, cacheBusy)
	a.transferMu.Lock()
	defer a.transferMu.Unlock()
	for _, t := range a.transferEntries {
		require(t.UserID != user || t.ChatSessionID != session || !t.active(), 409, cacheBusy)
	}
}

// Bind confirmation to the exact conversation and its admitted files. A
// delayed DELETE cannot retire a later upload, turn or recreated session.
func cacheVersion(ctx context.Context, q querier, user, session string) string {
	var key string
	must(q.QueryRowContext(ctx, `SELECT concat_ws(':',s.created_at,s.turn_revision,
		(SELECT string_agg(id,',' ORDER BY id) FROM chat_uploads WHERE user_id=s.user_id AND session_id=s.id AND NOT deleting),
		(SELECT string_agg(v.message_id||':'||v.version,',' ORDER BY v.message_id,v.version) FROM artifact_versions v
		 JOIN session_messages m ON v.message_id=m.id WHERE v.user_id=s.user_id AND m.session_id=s.id),
		(SELECT string_agg(result_id,',' ORDER BY result_id) FROM session_intent_receipts WHERE user_id=s.user_id AND session_id=s.id AND scope='session-cache'))
		FROM bot_sessions s WHERE user_id=$1 AND id=$2`, user, session).Scan(&key))
	return digest(session + ":" + key)
}

func (a *app) sessionCache(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, session := r.Context(), who(r), safeID(r.PathValue("id"))
	w.Header().Set("Cache-Control", "private, no-store")
	owner := func(q querier) string {
		bot := lookupConversationBot(ctx, q, p, session, internalConversation)
		require(bot != "", 403, topicDenied)
		return bot
	}
	if r.Method == http.MethodGet {
		bot := owner(a.db)
		version := cacheVersion(ctx, a.db, p.UserID, session)
		var size int64
		must(a.db.QueryRowContext(ctx, `SELECT coalesce(sum(octet_length(v.body)),0) FROM artifact_versions v
			JOIN session_messages m ON m.id=v.message_id WHERE v.user_id=$1 AND m.session_id=$2`, p.UserID, session).Scan(&size))
		// Offline estimates exclude pre-upgrade receipts in the transfer
		// directory, even if this node has since created a managed generation.
		var dirs []cacheDirectory
		must(json.Unmarshal(many(ctx, a.db, `WITH dirs AS (
			SELECT * FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND scope='session-cache')
			SELECT d.intent_key AS node,d.result_id AS key,coalesce(sum(u.size_bytes),0) AS size
			FROM dirs d LEFT JOIN chat_uploads u ON `+directoryUpload+` AND NOT u.deleting AND u.saved_path IS NOT NULL
			GROUP BY d.intent_key,d.result_id
			UNION ALL SELECT u.node_id,'',sum(u.size_bytes) FROM chat_uploads u
			WHERE u.user_id=$1 AND u.session_id=$3 AND NOT u.deleting AND u.saved_path IS NOT NULL AND `+cloudUpload+`
			AND NOT EXISTS(SELECT FROM dirs d WHERE `+directoryUpload+`) GROUP BY u.node_id`, p.UserID, bot, session), &dirs))
		estimated := false
		for _, d := range dirs {
			if n, ok := a.cacheRPC(ctx, p.UserID, bot, session, d.Node, d.Key, "session_cache_size"); ok {
				size += n
			} else {
				size += d.Size
				estimated = true
			}
		}
		jsonOut(w, 200, map[string]any{"size_bytes": size, "estimated": estimated, "version": version})
		return
	}
	version := strictQuery(r, "version").Get("version")
	var bot string
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		bot = owner(conn)
		a.requireCacheIdle(ctx, conn, p.UserID, session)
		require(version == cacheVersion(ctx, conn, p.UserID, session), 409, "SESSION_CACHE_CHANGED: 会话文件已变化，请重新确认。")
		a.deleteAttachmentFiles(ctx, conn, p.UserID, session, false)
		tx(ctx, conn, func(t *sql.Tx) {
			clearSessionResources(ctx, t, p.UserID, session)
			retireSessionDirectories(ctx, t, p.UserID, bot, session)
			exec(ctx, t, `UPDATE bot_sessions SET topic_key=CASE WHEN NOT is_main THEN $3 END,updated_at=clock_timestamp()
				WHERE user_id=$1 AND id=$2`, p.UserID, session, id())
		})
		a.invalidateHost(p, "", bot, session)
	})
	pending := exists(ctx, a.db, `SELECT FROM host_bot_cleanup WHERE user_id=$1 AND bot_id LIKE $2
		UNION ALL SELECT FROM chat_uploads WHERE user_id=$1 AND session_id=$3 AND deleting`, p.UserID, bot+":"+session+":%", session)
	jsonOut(w, 200, map[string]any{"pending": pending})
}

// Withdraw only files that have a receipt on this session's device. Project
// references and delivered copies never acquire ownership through a filename.
func clearSessionResources(ctx context.Context, t *sql.Tx, user, session string) {
	exec(ctx, t, `WITH files AS (
		SELECT m.id,jsonb_agg(CASE WHEN f->>'source'='transferred' AND EXISTS(
			SELECT FROM chat_uploads u WHERE u.user_id=$1 AND u.session_id=$2 AND u.node_id=f->>'node_id' AND u.saved_path=f->>'path')
			THEN f||'{"cleared":true,"path":""}' ELSE f END ORDER BY n) AS items
		FROM session_messages m, jsonb_array_elements(m.queue_input->'local_files') WITH ORDINALITY AS x(f,n)
		WHERE m.session_id=$2 GROUP BY m.id)
		UPDATE session_messages m SET queue_input=jsonb_set(m.queue_input,'{local_files}',files.items) FROM files
		WHERE m.id=files.id AND m.queue_input->'local_files'<>files.items`, user, session)
	exec(ctx, t, `WITH cards AS (
		SELECT m.id,jsonb_agg(CASE WHEN EXISTS(
			SELECT FROM chat_uploads u WHERE u.user_id=$1 AND u.session_id=$2 AND u.node_id=f->>'node_id'
			AND u.saved_path=m.queue_input->'resource_sources'->(n::int-1)->>'Path')
			THEN f||'{"status":"cleared","retryable":false}' ELSE f END ORDER BY n) AS items
		FROM session_messages m, jsonb_array_elements(m.queue_input#>'{resource_card,items}') WITH ORDINALITY AS x(f,n)
		WHERE m.session_id=$2 AND m.queue_input#>>'{resource_card,kind}'='files' GROUP BY m.id)
		UPDATE session_messages m SET queue_input=jsonb_set(jsonb_set(m.queue_input,'{resource_card,items}',cards.items),
		'{resource_card,rev}',to_jsonb((m.queue_input#>>'{resource_card,rev}')::int+1)) FROM cards
		WHERE m.id=cards.id AND m.queue_input#>'{resource_card,items}'<>cards.items`, user, session)
	exec(ctx, t, `DELETE FROM artifact_versions v USING session_messages m WHERE v.user_id=$1 AND v.message_id=m.id AND m.session_id=$2`, user, session)
	exec(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(jsonb_set(queue_input #- '{resource_card,versions,-1,canvas}',
		'{resource_card,status}','"cleared"'),'{resource_card,rev}',to_jsonb((queue_input#>>'{resource_card,rev}')::int+1)) WHERE session_id=$1 AND queue_input#>>'{resource_card,kind}'='artifact'
		AND queue_input#>>'{resource_card,status}' IS DISTINCT FROM 'cleared'`, session)
	exec(ctx, t, `UPDATE session_messages m SET queue_input=queue_input-'retryable' WHERE m.session_id=$1
		AND m.queue_input ? 'failed_source' AND EXISTS(SELECT FROM session_messages src WHERE src.session_id=$1
		AND src.id=m.queue_input->>'failed_source' AND (src.queue_input ? 'cleared_attachments' OR src.queue_input->'local_files' @> '[{"cleared":true}]'))`, session)
}
