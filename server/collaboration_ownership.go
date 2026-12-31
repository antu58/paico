package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// Only the exact claim can delegate. A conversation's previous requests and
// unrelated inputs are not authority, even in a dedicated conversation.
func turnCollaboration(ctx context.Context, t *sql.Tx, user, session, turn string) string {
	var key string
	err := t.QueryRowContext(ctx, `SELECT id FROM `+deliveryCards+` c WHERE user_id=$1 AND delivery_session_id=$2 AND turn_id=$3 AND status='running'`, user, session, turn).Scan(&key)
	mustUnlessNoRows(err)
	return key
}

// A reverse edge is itself pending work for the original parent. One-way
// children and unrelated decisions in the same conversation never block it.
const pendingChild = `child.status IN ('pending','running') AND (child.need_callback OR child.kind='receipt')`
const collaborationHasPending = `EXISTS(SELECT FROM task_cards child WHERE child.user_id=c.user_id AND child.parent_id=c.id AND ` + pendingChild + `
 AND NOT (child.kind='decision' AND child.purpose='task-question' AND EXISTS(
 SELECT FROM scheduled_tasks r WHERE (r.user_id,r.id)=(c.user_id,c.schedule_id) AND r.schedule_kind<>'once')))`

// Never accept an assertion about an attachment's owner, digest or version.
func cardAttachments(ctx context.Context, t *sql.Tx, c callContext, i input) string {
	var refs []string
	if raw := i["attachments"]; raw != nil {
		require(json.Unmarshal(raw, &refs) == nil && len(refs) <= 32, 400, "invalid attachments")
	}
	out := []json.RawMessage{}
	for _, ref := range refs {
		if c.images != nil && (slices.ContainsFunc(c.images.Images, func(im turnImage) bool { return im.ID == ref }) || slices.ContainsFunc(c.images.Documents, func(d cardDocument) bool { return d.Ref == ref })) {
			continue
		}
		var data []byte
		err := t.QueryRowContext(ctx, `SELECT jsonb_build_object('kind','report','ref',r.report_id,'task_id',r.task_id,'epoch',r.task_epoch,'digest',r.digest,'size',r.received_bytes,'display_name',r.filename)
    FROM task_reports r JOIN items i ON (i.user_id,i.id,i.epoch)=(r.user_id,r.task_id,r.task_epoch)
    WHERE r.user_id=$1 AND r.bot_id=$2 AND r.session_id=$3 AND r.report_id=$4 AND r.connection_id IS NULL
    UNION ALL SELECT jsonb_build_object('kind','file','ref',a.id,'size',a.size_bytes,'display_name',a.filename) `+boundDocument+` AND $5`, c.Actor.UserID, c.Bot, c.Session, ref, c.pass().internal && c.RootOrigin == originOwner && i["summary"] != nil).Scan(&data)
		if err == sql.ErrNoRows && c.pass().direct && exists(ctx, t, `SELECT`+resourceScope+` AND s.bot_id=$4 AND s.id=$5 AND m.queue_input#>>'{resource_card,kind}'='files'`, c.Actor.UserID, c.Actor.Subject, ref, c.Bot, c.Session) {
			argument(false, 400, argInvalidField, "attachments: resources.files links stay on the source device. Delegate without attachments or use a resources.artifact message_id.")
		}
		require(err != sql.ErrNoRows, 403, "attachment unavailable")
		must(err)
		out = append(out, data)
	}
	if c.images != nil {
		for _, d := range c.images.Documents {
			out = append(out, d.publicRef())
		}
		for _, im := range c.images.copies() {
			out = append(out, im.publicRef())
		}
	}
	return string(mustJSON(out))
}
