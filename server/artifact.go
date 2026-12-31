package main

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Private, immutable per-version source. Moving the conversation or changing
// its current host must never retarget an earlier version.
type artifactSource struct {
	Node    string `json:"node_id"`
	Stamp   string `json:"stamp"`
	Bot     string `json:"bot_id"`
	Session string `json:"session_id"`
	Cache   string `json:"cache_id"`
	File    string `json:"file_id"`
	Hash    string `json:"sha256"`
}

func newArtifactSource(ctx context.Context, t *sql.Tx, c callContext, receipt intentReceipt, ext, body string) artifactSource {
	src := artifactSource{Bot: c.Bot, Session: c.Session, Hash: digest(body)}
	err := t.QueryRowContext(ctx, `SELECT n.id,extract(epoch FROM n.created_at)::text FROM bots b JOIN agent_nodes n
		ON (n.user_id,n.id)=(b.user_id,b.host_node_id) WHERE b.user_id=$1 AND b.id=$2`, c.Actor.UserID, c.Bot).Scan(&src.Node, &src.Stamp)
	require(err != sql.ErrNoRows, 409, "NODE_OFFLINE: host unavailable")
	must(err)
	src.Cache = sessionDirectory(ctx, t, c.Actor.UserID, c.Bot, c.Session, src.Node)
	key := id()
	if receipt.key != "" {
		key = digest(src.Cache + ":" + receipt.scope + ":" + receipt.key)[:32]
	}
	src.File = "artifact-" + key + ext
	return src
}

// The exact node generation and topic cache must still be owned at delivery and at read time.
const artifactGrants = `(SELECT n.user_id,n.owner_subject,n.id AS node_id,extract(epoch FROM n.created_at)::text AS stamp,
	n.connection_id,n.online,n.accepting_work,d.bot_id,d.session_id,d.result_id AS cache_id
	FROM agent_nodes n JOIN session_intent_receipts d ON (d.user_id,d.intent_key)=(n.user_id,n.id)
	WHERE d.scope='session-cache')`

func (a *app) artifactHost(ctx context.Context, q querier, p actor, src artifactSource) *nodeConn {
	requireDeviceWork(ctx, q, p.UserID, src.Node)
	var generation string
	var online bool
	err := q.QueryRowContext(ctx, `SELECT coalesce(connection_id,''),online FROM `+artifactGrants+` g
		WHERE (user_id,owner_subject,node_id,stamp,bot_id,session_id,cache_id)=($1,$2,$3,$4,$5,$6,$7)`, p.UserID, p.Subject, src.Node, src.Stamp, src.Bot, src.Session, src.Cache).Scan(&generation, &online)
	require(err != sql.ErrNoRows, 403, "ACCESS_REVOKED: artifact source")
	must(err)
	n := a.connectedResource(p.UserID, src.Node, generation, online)
	require(n.sessionArtifacts && n.chatUploads && n.host != nil && n.host.actor.UserID == p.UserID && n.host.node == src.Node, 409, "UNSUPPORTED: host update required")
	return n
}

func (src artifactSource) request(ctx context.Context, p actor, n *nodeConn, op string, data []byte) []byte {
	m := protocol.Message{UserID: p.UserID, NodeID: src.Node, BotID: src.Bot, SessionID: src.Session, Data: data,
		Resource: &protocol.ResourceRPC{Op: op, Identity: src.Cache, Artifact: src.File}}
	out := resourceRPC(ctx, n, m)
	r := out.Resource
	require(r != nil && r.Op == op && r.Identity == src.Cache && r.Artifact == src.File, 409, "INTERRUPTED: invalid artifact receipt")
	require(r.SHA256 == src.Hash, 409, "FILE_CHANGED: artifact changed")
	if op == "read_artifact" && r.SizeBytes > protocol.ResourceChunk {
		require(r.SizeBytes <= 2<<20 && len(out.Data) == protocol.ResourceChunk, 409, "FILE_CHANGED: invalid size")
		for int64(len(out.Data)) < r.SizeBytes {
			m.Resource.Offset = int64(len(out.Data))
			next := resourceRPC(ctx, n, m)
			require(next.Resource != nil && next.Resource.Offset == m.Resource.Offset && next.Resource.SHA256 == src.Hash && int64(len(next.Data)) == min(protocol.ResourceChunk, r.SizeBytes-m.Resource.Offset), 409, "FILE_CHANGED: invalid chunk")
			out.Data = append(out.Data, next.Data...)
		}
	}
	return out.Data
}

func (a *app) readArtifact(ctx context.Context, p actor, rec resourceRecord, v int) string {
	require(rec.Card.Versions[v-1].Status != "cleared", 410, "artifact removed")
	src, ok := rec.Artifacts[v]
	if !ok {
		var body string
		err := a.db.QueryRowContext(ctx, `SELECT body FROM artifact_versions WHERE user_id=$1 AND message_id=$2 AND version=$3`, p.UserID, rec.Card.ID, v).Scan(&body)
		require(err != sql.ErrNoRows, 410, "artifact removed")
		must(err)
		return body
	}
	n := a.artifactHost(ctx, a.db, p, src)
	body := string(src.request(ctx, p, n, "read_artifact", nil))
	require(int64(len(body)) == rec.Card.Versions[v-1].Size && digest(body) == src.Hash, 409, "FILE_CHANGED: artifact changed")
	require(time.Now().Before(p.Expires) && a.artifactHost(ctx, a.db, p, src) == n && exists(ctx, a.db, `SELECT`+resourceScope+` AND m.queue_input#>>'{resource_card,rev}'=$4
	 AND m.queue_input->'artifact_sources'->($5::text) IS NOT NULL`, p.UserID, p.Subject, rec.Card.ID, strconv.Itoa(rec.Card.Rev), strconv.Itoa(v)), 403, "ACCESS_REVOKED: artifact changed")
	return body
}
