package main

import (
	"context"
)

type memoryEvidence struct {
	SourceMessageID, OwnerExcerpt, dispatchTurn string
}

// Capability is fixed at admission. At publication check the same live input,
// never infer permission from a user's wording or an unrelated device result.
func ownerMemoryEvidence(ctx context.Context, q querier, c callContext) (p memoryEvidence, ok bool) {
	pass := c.pass()
	switch pass.mode {
	case "ingress":
		if !pass.original || !ingressLive(ctx, q, c) {
			return memoryEvidence{}, false
		}
		err := q.QueryRowContext(ctx, `SELECT id,content FROM session_messages
		  WHERE id=$1 AND session_id=$2 AND turn_id=$3 AND role='user' AND status IN ('sending','sent')
		    AND queue_input#>>'{source,grant}'=$4 UNION ALL SELECT id,description FROM task_cards WHERE id=$1 AND target_session_id=$2 AND turn_id=$3 AND grant_ref=$4 AND from_kind='admission' AND status='running'`, c.SourceMessageID, c.Session, c.Turn, c.IngressID).Scan(&p.SourceMessageID, &p.OwnerExcerpt)
		mustUnlessNoRows(err)
		return p, err == nil
	case "continuation":
		requireWorkspaceTurn(ctx, q, c)
		p.SourceMessageID = c.SourceMessageID
		if c.AllowOwnerWorkerMemorySave {
			err := q.QueryRowContext(ctx, `SELECT j.id,coalesce(m.queue_input->>'activity_turn_id','')
        FROM task_cards j JOIN workers w ON (w.user_id,w.session_id,w.id)=(j.user_id,j.target_session_id,j.reply_to_card_id)
        LEFT JOIN session_messages m ON m.id=w.message_id AND m.session_id=w.session_id
        WHERE j.user_id=$1 AND j.target_session_id=$2 AND j.turn_id=$3 AND j.kind='receipt' AND j.from_kind='device' AND j.status='running' AND w.bot_id=$4`,
				c.Actor.UserID, c.Session, c.Turn, c.Bot).Scan(&p.SourceMessageID, &p.dispatchTurn)
			mustUnlessNoRows(err)
			if err != nil {
				return p, false
			}
		}
		return p, p.SourceMessageID != ""
	case "direct":
		p.SourceMessageID, p.OwnerExcerpt = c.directInput(ctx, q)
		return p, p.SourceMessageID != ""
	}
	return
}
