package main

import (
	"context"
	"database/sql"
	"encoding/json"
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
	// A terminal worker can have an undelivered result, a private native
	// session or both. Bind cleanup to its immutable ID before a cascade.
	exec(ctx, t, `WITH retired AS (
		SELECT id,user_id,node_id,bot_id,session_id FROM workers WHERE user_id=$1 AND bot_id=$2 AND session_id IS NOT NULL
		AND ($3='' OR session_id=$3) AND status NOT IN `+collaborationActive+`
	), revoked AS (
		UPDATE workers w SET session_ref='',resume_history='[]',session_id=NULL
		FROM retired r WHERE (w.user_id,w.id)=(r.user_id,r.id)
	), commands AS (
		DELETE FROM worker_commands c USING retired w WHERE (c.user_id,c.worker_id)=(w.user_id,w.id) AND c.command_type='worker_resume'
	)
	INSERT INTO host_bot_cleanup(user_id,node_id,bot_id)
		SELECT w.user_id,w.node_id,w.bot_id||':'||w.session_id||':worker:'||w.id FROM retired w
		JOIN agent_nodes n ON (w.user_id,w.node_id)=(n.user_id,n.id) WHERE n.device_type IN ('desktop','server')
		ON CONFLICT DO NOTHING`, user, bot, session)
	retireDirectories(ctx, t, user, bot, session, "")
	retireFullText(ctx, t, user, bot, session, "")
	// Only a history deletion retires pre-upgrade cloud copies.
	exec(ctx, t, `UPDATE chat_uploads u SET deleting=true FROM bot_sessions s WHERE (s.user_id,s.id)=(u.user_id,u.session_id)
		AND s.user_id=$1 AND s.bot_id=$2 AND ($3='' OR s.id=$3)`, user, bot, session)
}

func retireDirectories(ctx context.Context, t *sql.Tx, user, bot, session, node string) {
	// A visible reply can reference an invisible source card or an attachment
	// in a different conversation. Refresh only those dependent messages.
	exec(ctx, t, `WITH origins AS (
		SELECT m.id FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
		 WHERE s.user_id=$1 AND s.bot_id=$2 AND ($3='' OR s.id=$3)
		 AND (m.queue_input ?| ARRAY['resource_card','local_files','cleared_attachments'] OR m.attachment_count>0))
		UPDATE session_messages m SET queue_input=m.queue_input FROM bot_sessions s
		WHERE s.id=m.session_id AND s.user_id=$1 AND m.queue_input ?| ARRAY['topic_files','resource_refs']
		AND (m.queue_input->>'topic_files' IN (SELECT id FROM origins) OR m.queue_input->'resource_refs' ?| ARRAY(SELECT id FROM origins))`, user, bot, session)
	exec(ctx, t, `WITH retired AS (
		DELETE FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND ($3='' OR session_id=$3)
		AND scope='session-cache' AND ($4='' OR intent_key=$4) RETURNING user_id,bot_id,session_id,intent_key,result_id
	), delegated AS (DELETE FROM chat_uploads u USING retired d WHERE `+directoryUpload+` RETURNING u.*),
	forgotten AS (DELETE FROM session_intent_receipts d USING delegated u WHERE `+imageCopy+`)
	INSERT INTO host_bot_cleanup(user_id,node_id,bot_id)
	SELECT user_id,intent_key,bot_id||':'||session_id||':'||result_id FROM retired`, user, bot, session, node)
}

type cacheDirectory struct {
	Node string
	Key  string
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
		a.cleanupDirectory(ctx, user, row.Node, row.Key)
	}
}

func (a *app) cleanupDirectory(ctx context.Context, user, node, key string) bool {
	ids := strings.Split(key, ":")
	op := "clear_session_cache"
	if len(ids) == 4 && ids[2] == "worker" {
		op = "retire_worker_session"
	} else if len(ids) != 3 {
		return false
	}
	if _, ok := a.cacheRPC(ctx, user, ids[0], ids[1], node, ids[len(ids)-1], op); !ok {
		return false
	}
	exec(ctx, a.db, `DELETE FROM host_bot_cleanup WHERE user_id=$1 AND node_id=$2 AND bot_id=$3`, user, node, key)
	return true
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

// Withdraw only files that have a receipt on this session's device. Project
// references and delivered copies never acquire ownership through a filename.
func retireLocalSessionFiles(ctx context.Context, t *sql.Tx, user, bot, session, node string) {
	require(node != "" && session != "", 403, topicDenied)
	const localUploads = ` FROM chat_uploads u JOIN session_intent_receipts d ON d.scope='session-cache' AND ` + directoryUpload + `
		WHERE u.user_id=$1 AND u.session_id=$2 AND u.node_id=$3 AND u.node_id=f->>'node_id'`
	exec(ctx, t, `WITH files AS (
		SELECT m.id,jsonb_agg(CASE WHEN f->>'source'='transferred' AND EXISTS(
			SELECT `+localUploads+` AND u.saved_path=f->>'path')
			THEN f||'{"cleared":true,"path":""}' ELSE f END ORDER BY n) AS items
		FROM session_messages m, jsonb_array_elements(m.queue_input->'local_files') WITH ORDINALITY AS x(f,n)
		WHERE m.session_id=$2 GROUP BY m.id)
		UPDATE session_messages m SET queue_input=jsonb_set(m.queue_input,'{local_files}',files.items) FROM files
		WHERE m.id=files.id AND m.queue_input->'local_files'<>files.items`, user, session, node)
	exec(ctx, t, `WITH cards AS (
		SELECT m.id,jsonb_agg(CASE WHEN EXISTS(
			SELECT `+localUploads+`
			AND u.saved_path=m.queue_input->'resource_sources'->(n::int-1)->>'Path')
			THEN f||'{"status":"cleared","retryable":false}' ELSE f END ORDER BY n) AS items
		FROM session_messages m, jsonb_array_elements(m.queue_input#>'{resource_card,items}') WITH ORDINALITY AS x(f,n)
		WHERE m.session_id=$2 AND m.queue_input#>>'{resource_card,kind}'='files' GROUP BY m.id)
		UPDATE session_messages m SET queue_input=jsonb_set(jsonb_set(m.queue_input,'{resource_card,items}',cards.items),
		'{resource_card,rev}',to_jsonb((m.queue_input#>>'{resource_card,rev}')::int+1)) FROM cards
		WHERE m.id=cards.id AND m.queue_input#>'{resource_card,items}'<>cards.items`, user, session, node)
	// Keep version numbers stable when a newer version lives on another host.
	// Historical database versions have no artifact_sources entry.
	exec(ctx, t, `WITH works AS (
		SELECT m.id,jsonb_agg(CASE WHEN d.result_id IS NULL THEN v ELSE
			(v-'canvas'-'timeline')||'{"status":"cleared"}' END ORDER BY n) AS versions,
			array_agg(n::text) FILTER (WHERE d.result_id IS NOT NULL) AS removed
		FROM session_messages m
		CROSS JOIN LATERAL jsonb_array_elements(m.queue_input#>'{resource_card,versions}') WITH ORDINALITY AS x(v,n)
		LEFT JOIN session_intent_receipts d ON d.user_id=$1 AND d.bot_id=$2 AND d.session_id=$3 AND d.intent_key=$4
			AND d.scope='session-cache' AND m.queue_input->'artifact_sources'->(n::text) @>
				jsonb_build_object('node_id',d.intent_key,'cache_id',d.result_id)
		WHERE m.session_id=$3 AND m.queue_input ? 'artifact_sources' GROUP BY m.id)
		UPDATE session_messages m SET queue_input=jsonb_set(jsonb_set(m.queue_input,'{resource_card,versions}',w.versions),
			'{artifact_sources}',(m.queue_input->'artifact_sources')-w.removed)
		FROM works w WHERE w.id=m.id AND w.removed IS NOT NULL`, user, bot, session, node)
	retireDirectories(ctx, t, user, bot, session, node)
	exec(ctx, t, "UPDATE bot_sessions SET updated_at=now() WHERE user_id=$1 AND id=$2", user, session)
	exec(ctx, t, `UPDATE session_messages m SET queue_input=queue_input-'retryable' WHERE m.session_id=$1
		AND m.queue_input ? 'failed_source' AND EXISTS(SELECT FROM session_messages src WHERE src.session_id=$1
		AND src.id=m.queue_input->>'failed_source' AND (src.queue_input ? 'cleared_attachments' OR src.queue_input->'local_files' @> '[{"cleared":true}]'))`, session)
}
