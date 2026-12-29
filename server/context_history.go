package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"

	"github.com/antu58/paico/packages/protocol"
)

func recordContext(ctx context.Context, t *sql.Tx, c callContext, point *contextPoint) {
	through, count, refs := point.through, point.count, point.snapshot
	// Preserve the boundary even when its final correction is deleted.
	// Replaying the prefix as raw history would revive the old decision.
	refs.Through = point.position
	key := digest("context:" + c.Session + ":" + through)[:32]
	payload := mustJSON(map[string]any{"context_cursor": through, "context_snapshot": refs, "context_compaction": map[string]int{"summarized_messages": count}})
	exec(ctx, t, `SAVEPOINT compact`)
	_, err := t.ExecContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,created_at,engine_switch,queue_input)
 VALUES($1,$2,'system','',clock_timestamp(),'null',$3) ON CONFLICT DO NOTHING`, key, c.Session, payload)
	if err == nil {
		_, err = t.ExecContext(ctx, `UPDATE event_outbox e SET payload=e.payload || jsonb_build_object('created_at',m.created_at,'context_compaction',m.queue_input->'context_compaction')
 FROM session_messages m WHERE m.id=$1 AND e.user_id=$2 AND e.transaction_id=pg_current_xact_id() AND e.type='message.created' AND e.resource_id=m.id`, key, c.Actor.UserID)
	}
	if err != nil {
		exec(ctx, t, `ROLLBACK TO compact`)
	}
	exec(ctx, t, `RELEASE compact`)
}

type contextPoint struct {
	through  string
	position int64
	count    int
	snapshot contextSnapshot
}

func contextArgs(c callContext) []any {
	return []any{c.Session, c.SourceMessageID, welcomeMessageID(c.Actor.UserID), c.Actor.UserID}
}

func contextBase(ctx context.Context, q querier, c callContext) contextPoint {
	rows, err := q.QueryContext(ctx, `SELECT coalesce(m.queue_input->>'context_cursor',''),coalesce(h.position,0),m.queue_input->'context_snapshot',src.position,m.position
 FROM session_messages m JOIN session_messages src ON (src.session_id,src.id)=(m.session_id,$2)
 LEFT JOIN session_messages h ON h.session_id=m.session_id AND h.id=m.queue_input->>'context_cursor'
 WHERE m.session_id=$1 AND m.role='system' AND m.queue_input ? 'context_compaction'
 ORDER BY m.position DESC`, c.Session, c.SourceMessageID)
	must(err)
	defer rows.Close()
	var lost contextPoint
	for rows.Next() {
		var raw []byte
		var id string
		var pos, upper, recorded int64
		must(rows.Scan(&id, &pos, &raw, &upper, &recorded))
		var snap contextSnapshot
		if validID.MatchString(id) {
			valid := snap.decode(raw)
			if pos == 0 && valid {
				pos, snap.Gap = snap.Through, true
			}
			if pos > 0 && pos < min(upper, recorded) && (snap.Through == 0 || snap.Through == pos) {
				// The cursor still fences raw history. A missing newer set of
				// corrections makes every earlier claim unverified.
				if !valid || lost.snapshot.Gap {
					snap = contextSnapshot{Gap: true}
				}
				return contextPoint{through: id, position: max(pos, lost.position), snapshot: snap}
			}
		}
		// Even without a readable boundary, never replay possibly superseded
		// text from before the latest compaction as fresh dialogue.
		if !lost.snapshot.Gap {
			lost.position = min(recorded, upper-1)
			lost.snapshot.Gap = true
		}
	}
	must(rows.Err())
	return lost
}

type contextRow struct {
	id, role, text, reply string
	position              int64
	unanswered            bool
	raw                   json.RawMessage
}

// A bounded keyset scan on an immutable, read-only view. Nothing returned
// to the foreground caller holds the full text of previewed messages.
func (a *app) contextRows(ctx context.Context, t *sql.Tx, c callContext, mask sourceMask, after, through int64, visit func(contextRow) bool) {
	const batch = 64
	for {
		rows, err := t.QueryContext(ctx, `SELECT m.id,m.role,m.content,m.position,coalesce(m.reply_to_message_id,''),m.role='user' AND NOT `+ownerExchangeComplete+contextSource+`
   AND m.id<>$2 AND m.position>$5 AND ($6::bigint=0 OR m.position<=$6) ORDER BY m.position DESC LIMIT $7`, append(contextArgs(c), after, through, batch)...)
		must(err)
		n := 0
		for rows.Next() {
			var r contextRow
			must(rows.Scan(&r.id, &r.role, &r.text, &r.position, &r.reply, &r.unanswered))
			r.text = a.contextText(mask, r.text)
			n++
			if !visit(r) {
				must(rows.Close())
				return
			}
			through = r.position - 1
		}
		must(rows.Err())
		must(rows.Close())
		if n < batch || through <= after {
			return
		}
	}
}

func historyCost(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	return protocol.ContextTokens(raw) + 8
}

func historyView(summary json.RawMessage, rows []contextRow) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(rows)+1)
	if summary != nil {
		out = append(out, summary)
	}
	for _, r := range slices.Backward(rows) {
		out = append(out, r.raw)
	}
	return out
}

// Keep a complete suffix. Only a genuine model-window overflow on a
// stable route may move the shared boundary. Wire pressure is local.
func (a *app) ownerContext(ctx context.Context, t *sql.Tx, x *hostTurn, mask sourceMask, budget, wire int) []json.RawMessage {
	c := x.call
	prior := contextBase(ctx, t, c)
	if prior.snapshot.Gap && len(x.pendingInputs) > 0 {
		// An input queued before a damaged checkpoint was recorded is still owed a reply.
		must(t.QueryRowContext(ctx, "SELECT least($1::bigint,position-1) FROM session_messages WHERE session_id=$2 AND id=$3",
			prior.position, c.Session, x.pendingInputs[len(x.pendingInputs)-1]).Scan(&prior.position))
	}
	quotes, gap := a.resolveQuotes(ctx, t, c, mask, prior)
	var summary json.RawMessage
	if prior.through != "" || gap {
		source := prior.through
		if source != "" && !exists(ctx, t, `SELECT`+contextSource+` AND m.id=$5`, append(contextArgs(c), source)...) {
			source = ""
			gap = true
		}
		summary = contextSummary(quotes, gap, source)
	}
	var recent []contextRow
	used, size := 0, 0
	keep, pinned := 0, 0
	open := map[string]bool{}
	pin := true
	a.contextRows(ctx, t, c, mask, prior.position, 0, func(r contextRow) bool {
		if r.role == "user" && !r.unanswered {
			pin = false
		}
		if pin && r.unanswered {
			pinned = len(recent) + 1
		} else {
			r.text = contextPreview(r.id, r.text)
		}
		r.raw = mustJSON(map[string]string{"role": r.role, "content": r.text})
		r.text = ""
		used += historyCost(r.raw)
		size += len(r.raw) + 1
		recent = append(recent, r)
		if r.reply != "" {
			open[r.reply] = true
		}
		delete(open, r.id)
		if len(open) == 0 && (len(recent) <= pinned || used <= budget*2/5 && size <= wire*2/5 || len(recent) <= 4 && used <= budget*2/3 && size <= wire*2/3) {
			keep = len(recent)
		}
		return used <= budget && size <= wire
	})
	full := used + historyCost(summary)
	if full <= budget && size+len(summary) <= wire {
		if keep < len(recent) && keep >= pinned && !x.temporary && x.maxContextBytes > 0 {
			boundary := recent[keep]
			x.prepare = &contextPreparation{base: prior.through, point: contextPoint{through: boundary.id, position: boundary.position, count: len(recent) - keep}, history: full, budget: budget}
		}
		return historyView(summary, recent)
	}
	if pinned > keep || pinned > 0 && pinned == len(recent) && (used > budget || size > wire) {
		x.inputOverflow = x.contextFailure(size > wire)
		return nil
	}
	permanent := full > budget && !x.temporary && (x.transientBudget == 0 || full > x.transientBudget)
	if permanent {
		if plan := a.preparedContext(c.Session, prior.through); plan != nil && plan.matches(x) {
			cut := slices.IndexFunc(recent, func(r contextRow) bool { return r.id == plan.point.through && r.position == plan.point.position })
			if cut >= pinned && contextSources(ctx, t, c.Actor.UserID) == plan.sources && contextRevision(ctx, t, c, plan.point.position) == plan.revision {
				selected, missing := a.resolveQuotes(ctx, t, c, mask, plan.point)
				head := contextSummary(selected, missing, plan.point.through)
				if len(selected) == len(plan.point.snapshot.Refs) && fitsContext(head, recent[:cut], budget, wire) {
					x.compaction = &plan.point
					return historyView(head, recent[:cut])
				}
			}
		}
	}
	// A larger prior summary can itself cause an overflow on a small model.
	// A temporary view may omit that summary, never an unanswered input.
	if keep == len(recent) {
		head := contextSummary(nil, true, "")
		if fitsContext(head, recent, budget, wire) {
			return historyView(head, recent)
		}
		if used <= budget && size <= wire {
			return historyView(nil, recent)
		}
		x.inputOverflow = x.contextFailure(size > wire)
		return nil
	}
	point := contextPoint{through: recent[keep].id, position: recent[keep].position}
	local := contextExtract{gap: gap}
	for _, q := range quotes {
		local.add(q)
	}
	a.contextRows(ctx, t, c, mask, prior.position, point.position, func(r contextRow) bool {
		point.count++
		r.sentences(local.add)
		return true
	})
	selected := local.selected()
	for {
		snap, evidence := snapshotQuotes(selected, local.gap)
		head := contextSummary(evidence, snap.Gap, point.through)
		if fitsContext(head, recent[:keep], budget, wire) {
			if permanent {
				point.snapshot = snap
				x.compaction = &point
			}
			return historyView(head, recent[:keep])
		}
		if len(selected) == 0 {
			if !permanent && fitsContext(nil, recent[:keep], budget, wire) {
				return historyView(nil, recent[:keep])
			}
			x.inputOverflow = x.contextFailure(!fitsContext(head, recent[:keep], math.MaxInt, wire))
			return nil
		}
		// Drop only whole lower priority quotes, bounding re-encoding work.
		selected = selected[:len(selected)*3/4]
		local.gap = true
	}
}

func fitsContext(summary json.RawMessage, rows []contextRow, budget, wire int) bool {
	budget -= historyCost(summary)
	wire -= len(summary)
	for _, r := range rows {
		budget -= historyCost(r.raw)
		wire -= len(r.raw) + 1
	}
	return budget >= 0 && wire >= 0
}
