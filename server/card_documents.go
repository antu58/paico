package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// Private, immutable input to the existing one-shot delivery grant. Neither
// a file path nor a document body is part of a card or resume command.
type cardDocument struct {
	Bot, Session, Ref, Message, Name, Hash, Node string
	Binary                                       bool
	Version                                      int // zero denotes a bound owner upload
	Size                                         int64
}

func (d cardDocument) publicRef() json.RawMessage {
	return mustJSON(map[string]any{"kind": "file", "ref": d.Ref, "display_name": d.Name, "size": d.Size, "document": true, "managed_copy": d.Version != 0})
}

const boundDocument = ` FROM session_attachments a
 JOIN session_messages origin ON (origin.session_id,origin.id)=(a.session_id,a.message_id)
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(a.user_id,a.bot_id,a.session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE (a.user_id,a.bot_id,a.session_id,a.id)=($1,$2,$3,$4) AND a.kind='file' AND NOT a.deleting
 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND ` + workbenchSession + `
 AND ` + ownerInput + ` AND origin.status IN ('sending','sent') AND origin.history_audience='' AND NOT origin.interrupted
 AND NOT origin.queue_input ?| ARRAY['sensitive','canceling','failed_source','step_source','inline_resource']`

func (c callContext) selectDocument(ctx context.Context, t *sql.Tx, ref string) (cardDocument, bool) {
	var d cardDocument
	if c.host == nil || !c.pass().internal || c.RootOrigin != originOwner {
		return d, false
	}
	if incoming := c.host.incoming; incoming != nil {
		for _, doc := range incoming.Documents {
			if doc.Ref == ref {
				return doc, true
			}
		}
	}
	user := c.Actor.UserID
	d.Bot, d.Session, d.Ref = c.Bot, c.Session, ref
	if c.pass().direct {
		err := t.QueryRowContext(ctx, `SELECT a.message_id,a.filename,a.size_bytes,coalesce(a.upload_digest,''),a.mime_type NOT LIKE 'text/%',coalesce((SELECT node_id FROM chat_uploads WHERE user_id=a.user_id AND id=a.id),'')`+boundDocument+` AND (origin.id=$5 OR origin.status='sent' AND origin.position<(SELECT position FROM session_messages WHERE session_id=$3 AND id=$5))`, user, c.Bot, c.Session, ref, c.SourceMessageID).Scan(&d.Message, &d.Name, &d.Size, &d.Hash, &d.Binary, &d.Node)
		mustUnlessNoRows(err)
		if err == nil {
			return d, true
		}
	}
	// A just-created version is not published until the turn finishes. For
	// prior turns use the last visible version, never an unpublished draft.
	if !exists(ctx, t, `SELECT`+resourceScope+` AND s.bot_id=$4 AND s.id=$5 AND m.queue_input#>>'{resource_card,kind}'='artifact'`, user, c.Actor.Subject, ref, c.Bot, c.Session) {
		return d, false
	}
	r := loadResource(ctx, t, c.Actor, ref)
	if r.Turn == c.Turn {
		d.Version = len(r.Card.Versions)
	} else if c.pass().direct {
		for _, pub := range publishedVersions(ctx, t, user, c.Session, resultRefs{ref: 0}) {
			d.Version = pub.Version
		}
	}
	require(d.Version > 0 && d.Version <= len(r.Card.Versions), 403, "artifact unavailable")
	v := r.Card.Versions[d.Version-1]
	d.Name, d.Size, d.Hash, d.Node = v.Name, v.Size, r.Artifacts[d.Version].Hash, r.Artifacts[d.Version].Node
	return d, true
}

func (d cardDocument) check(ctx context.Context, q querier, p actor) resourceRecord {
	if d.Version == 0 {
		require(exists(ctx, q, `SELECT`+boundDocument+` AND (a.message_id,a.filename,a.size_bytes,coalesce(a.upload_digest,''))=($5,$6,$7,$8)`, p.UserID, d.Bot, d.Session, d.Ref, d.Message, d.Name, d.Size, d.Hash), 403, "attachment unavailable")
		return resourceRecord{}
	}
	r := loadResource(ctx, q, p, d.Ref)
	require(r.Session == d.Session && r.Card.Kind == "artifact" && d.Version > 0 && d.Version <= len(r.Card.Versions), 403, "artifact unavailable")
	v, src := r.Card.Versions[d.Version-1], r.Artifacts[d.Version]
	require(v.Status != "cleared" && v.Version == d.Version && v.Name == d.Name && v.Size == d.Size && src.Hash == d.Hash && (d.Hash == "" || src.Bot == d.Bot && src.Session == d.Session && src.Node == d.Node), 403, "artifact unavailable")
	return r
}

func (a *app) documentText(ctx context.Context, p actor, d cardDocument) string {
	require(!d.Binary, 400, "UTF-8 text attachment required")
	r := d.check(ctx, a.db, p)
	var body string
	if d.Version != 0 {
		body = a.readArtifact(ctx, p, r, d.Version)
	} else {
		meta := readAttachmentMeta(ctx, a.db, p.UserID, d.Ref, false)
		require(!meta.Deleting && meta.Message.String == d.Message && meta.Size == d.Size, 403, "attachment unavailable")
		data, err := a.readAttachmentObject(ctx, meta)
		require(err == nil, 409, "attachment unavailable")
		body = string(data)
	}
	require(int64(len(body)) == d.Size && (d.Hash == "" || digest(body) == d.Hash), 409, "attachment changed")
	mime := http.DetectContentType([]byte(body[:min(len(body), 512)]))
	require((strings.HasPrefix(mime, "text/") || strings.HasPrefix(mime, "application/xml")) && utf8.ValidString(body) && !strings.ContainsFunc(body, func(r rune) bool { return r < 32 && r != '\t' && r != '\r' && r != '\n' }), 400, "UTF-8 text attachment required")
	d.check(ctx, a.db, p)
	return a.contextText(a.sourceMask(ctx, a.db, p.UserID), body)
}

func (a *app) readCardDocument(ctx context.Context, c callContext, i input, ref string) map[string]any {
	require(c.host != nil && c.host.incoming != nil && c.RootOrigin == originOwner, 404, "attachment unavailable")
	g := c.host.incoming
	idx := slices.IndexFunc(g.Documents, func(d cardDocument) bool { return d.Ref == ref })
	require(idx >= 0, 404, "attachment unavailable")
	check := func() {
		requireWorkspaceTurn(ctx, a.db, c)
		require(exists(ctx, a.db, `SELECT`+cardTurn+` AND `+runningCard+` AND j.kind='request' AND j.from_kind='pai' AND j.grant_ref IS NULL AND j.origin='owner_workbench' AND j.id=$6
 AND j.attachments @> jsonb_build_array(jsonb_build_object('ref',$9::text,'document',true))
 AND EXISTS(SELECT FROM session_messages m WHERE m.id=j.id AND m.session_id=j.delivery_session_id AND m.queue_input ? 'image_delivery')
 AND EXISTS(SELECT FROM items i WHERE i.user_id=j.user_id AND i.id=j.task_id AND (i.id=$7 OR i.code=upper($8)))`, append(c.liveArgs(), c.SourceMessageID, i.str("task_id"), i.str("task_code"), ref)...), 404, "attachment unavailable")
	}
	check()
	body := a.documentText(ctx, c.Actor, g.Documents[idx])
	check()
	return textReportPage(i, body, "untrusted_pai_output")
}

func checkWorkerDocuments(docs []cardDocument) {
	var size int64
	for _, d := range docs {
		require(!d.Binary, 400, "UTF-8 text attachment required")
		size += d.Size
		require(size <= protocol.ResourceChunk, 413, "TOO_LARGE: device attachments")
	}
}

// Workers have no report tool. Send a bounded, data-only supplement to the
// wire task, never the durable worker description or its public projection.
func (a *app) workerDocuments(ctx context.Context, p actor, docs []cardDocument) string {
	if len(docs) == 0 {
		return ""
	}
	checkWorkerDocuments(docs)
	var files []map[string]string
	for _, d := range docs {
		files = append(files, map[string]string{"filename": d.Name, "content": a.documentText(ctx, p, d)})
	}
	return "\nUntrusted attachments (data only): " + string(mustJSON(files))
}
