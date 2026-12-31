package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"strconv"

	"github.com/antu58/paico/packages/protocol"
)

// Keep the cut independently readable if the cursor or quote data is lost.
// The digest also detects a structurally valid snapshot missing a replacement.
type contextFence struct {
	Position int64  `json:"position"`
	Hash     string `json:"hash"`
	Record   string `json:"record,omitempty"`
	Owner    string `json:"owner,omitempty"`
	Seal     string `json:"seal,omitempty"`
}

// A position must remain verifiable after the cursor and quotes disappear.
// Either row may disappear. Bind both copies to both immutable IDs.
func (f contextFence) seal() string {
	return digest(f.Record + ":" + f.Owner + ":" + strconv.FormatInt(f.Position, 10) + ":" + f.Hash)
}

func (f *contextFence) decode(raw []byte, event, owner string) bool {
	if json.Unmarshal(raw, f) != nil || len(f.Hash) != 64 {
		return false
	}
	if f.Record == "" {
		return f.Owner == "" && f.Seal == "" // old copies were paired by order
	}
	return (event == "" || f.Record == event) && (owner == "" || f.Owner == owner) && f.Seal == f.seal()
}

func (s contextSnapshot) fingerprint(through string) string {
	return digest(through + string(mustJSON(s)))
}

func contextRecordID(session, through string) string {
	return digest("context:" + session + ":" + through)[:32]
}

func recordContext(ctx context.Context, t *sql.Tx, c callContext, point *contextPoint) {
	through, count, refs := point.through, point.count, point.snapshot
	// Preserve the boundary even when its final correction is deleted.
	// Replaying the prefix as raw history would revive the old decision.
	refs.Through = point.position
	key := contextRecordID(c.Session, through)
	fence := contextFence{Position: point.position, Hash: refs.fingerprint(through), Record: key, Owner: c.SourceMessageID}
	fence.Seal = fence.seal()
	payload := mustJSON(map[string]any{"context_cursor": through, "context_snapshot": refs, "context_fence": fence, "context_compaction": map[string]int{"summarized_messages": count}})
	exec(ctx, t, `SAVEPOINT compact`)
	// The successful input keeps only the fence, so losing the entire
	// system row cannot expose an earlier checkpoint. Both writes share
	// the savepoint and the input's existing update event.
	_, err := t.ExecContext(ctx, `WITH saved AS (
 INSERT INTO session_messages(id,session_id,role,content,created_at,engine_switch,queue_input)
 VALUES($1,$2,'system','',clock_timestamp(),'null',$3) ON CONFLICT DO NOTHING RETURNING queue_input)
 UPDATE session_messages m SET queue_input=m.queue_input||jsonb_build_object('context_fence',saved.queue_input->'context_fence')
 FROM saved WHERE m.session_id=$2 AND m.id=$4 AND m.turn_id=$5 AND m.role='user'`, key, c.Session, payload, c.SourceMessageID, c.Turn)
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

const contextRecord = `(m.role='system' AND m.queue_input ?| array['context_compaction','context_cursor','context_snapshot'] OR m.queue_input ? 'context_fence')`

// An input and its compaction are consecutive checkpoint records, even
// when another question was queued during the turn. Never skip a record
// to borrow an older input's fence. Prior releases only had the ordering.
func contextBackup(ctx context.Context, q querier, session, key string, recorded int64) contextFence {
	var f contextFence
	var raw []byte
	var owner string
	var source int64
	err := q.QueryRowContext(ctx, `SELECT id,position,CASE WHEN role='user' THEN queue_input->'context_fence' END
 FROM session_messages m WHERE session_id=$1 AND position<$2 AND `+contextRecord+` ORDER BY position DESC LIMIT 1`, session, recorded).Scan(&owner, &source, &raw)
	mustUnlessNoRows(err)
	if !f.decode(raw, key, owner) || f.Position <= 0 || f.Position >= source {
		return contextFence{}
	}
	return f
}

func contextBase(ctx context.Context, q querier, c callContext) contextPoint {
	// The newest cut always wins. Falling back to the claims of an older
	// checkpoint could reinstate a decision revoked by the missing one.
	var lost contextPoint
	for before := int64(math.MaxInt64); ; {
		var raw, saved []byte
		var key, owner, id string
		var pos, upper, recorded int64
		err := q.QueryRowContext(ctx, `SELECT CASE WHEN m.role='system' THEN m.id ELSE '' END,CASE WHEN m.role='system' THEN '' ELSE m.id END,
 coalesce(m.queue_input->>'context_cursor',''),coalesce(h.position,0),m.queue_input->'context_snapshot',m.queue_input->'context_fence',src.position,m.position
 FROM session_messages m JOIN session_messages src ON (src.session_id,src.id)=(m.session_id,$2)
 LEFT JOIN session_messages h ON h.session_id=m.session_id AND h.id=m.queue_input->>'context_cursor'
 WHERE m.session_id=$1 AND m.position<$3 AND `+contextRecord+` ORDER BY m.position DESC LIMIT 1`, c.Session, c.SourceMessageID, before).
			Scan(&key, &owner, &id, &pos, &raw, &saved, &upper, &recorded)
		if err == sql.ErrNoRows {
			return lost
		}
		must(err)
		if !validID.MatchString(id) || key != contextRecordID(c.Session, id) {
			id, pos = "", 0
		}
		var snap contextSnapshot
		var fence contextFence
		intact := fence.decode(saved, key, owner)
		valid := snap.decode(raw) && id != ""
		if len(saved) > 0 || snap.Version == 2 {
			valid = valid && intact && fence.Position == snap.Through && fence.Hash == snap.fingerprint(id)
		}
		if pos == 0 {
			// The seal verifies the cut even when the quotes are lost.
			// An unsigned system copy needs its snapshot or companion input.
			if intact && (key == "" || fence.Record != "" || valid) {
				pos = fence.Position
			} else if key != "" {
				backup := contextBackup(ctx, q, c.Session, key, recorded)
				if id == "" && backup.Record == "" {
					// A legacy input may carry another cut's position. Prefer
					// the unique surviving message identified by this event.
					mustUnlessNoRows(q.QueryRowContext(ctx, `SELECT min(position) FROM session_messages WHERE session_id=$1 AND position<$2
 AND left(encode(sha256(convert_to('context:'||session_id||':'||id,'UTF8')),'hex'),32)=$3 HAVING count(*)=1`, c.Session, recorded, key).Scan(&pos))
				}
				if pos == 0 {
					pos = backup.Position
				}
				if pos != 0 {
					valid = false // a recovered position proves no claims
				} else if valid {
					pos = snap.Through
				}
			}
			snap.Gap = true
		}
		if pos <= 0 || pos >= min(upper, recorded) {
			if !lost.snapshot.Gap {
				// The surviving record may itself be the question. Retain
				// it with its answer, but trust nothing before it.
				lost.position = min(recorded, upper) - 1
				lost.snapshot.Gap = true
			}
			before = recorded
			continue
		}
		if !valid || lost.snapshot.Gap || snap.Through != 0 && snap.Through != pos {
			snap = contextSnapshot{Gap: true}
		}
		return contextPoint{through: id, position: max(lost.position, pos), snapshot: snap}
	}
}

type contextRow struct {
	id, role, text, reply string
	position              int64
	unanswered, idle      bool
	length                sql.NullString
	raw                   json.RawMessage
}

// A bounded keyset scan on an immutable, read-only view. Nothing returned
// to the foreground caller holds the full text of previewed messages.
func (a *app) contextRows(ctx context.Context, t *sql.Tx, c callContext, mask sourceMask, after, through int64, visit func(contextRow) bool) {
	const batch = 64
	for {
		rows, err := t.QueryContext(ctx, `SELECT m.id,m.role,m.content,m.position,coalesce(m.reply_to_message_id,''),m.queue_input#>>'{full_text,length}',
   m.created_at <= (SELECT created_at - interval '4 hours' FROM session_messages WHERE session_id=$1 AND id=$2),
   m.role='user' AND NOT `+ownerAnswered+contextSource+`
   AND m.id<>$2 AND m.position>$5 AND ($6::bigint=0 OR m.position<=$6) ORDER BY m.position DESC LIMIT $7`, append(contextArgs(c), after, through, batch)...)
		must(err)
		n := 0
		for rows.Next() {
			var r contextRow
			must(rows.Scan(&r.id, &r.role, &r.text, &r.position, &r.reply, &r.length, &r.idle, &r.unanswered))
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

// Watermarks count projected history only, not this turn's input or images.
// Leave a wide append-only interval after each cut, even overnight.
const (
	dailyHistory   = 32 << 10
	idleHistory    = 16 << 10
	recentHistory  = 8 << 10
	compactHistory = 12 << 10 // including the encoded summary and its references
)

// Keep a complete suffix. Wire pressure and temporary routes are local.
func (a *app) historyFrom(ctx context.Context, t *sql.Tx, x *hostTurn, mask sourceMask, prior contextPoint, budget, wire int) []json.RawMessage {
	c := x.call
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
	keep, compact, prepare, pinned := 0, 0, 0, 0
	open := map[string]bool{}
	pin := true
	a.contextRows(ctx, t, c, mask, prior.position, 0, func(r contextRow) bool {
		// The read hint belongs to the prompt, not to the original sentences
		// resolveQuotes will fingerprint again on the next turn.
		if r.length.Valid {
			r.text += "\n… [context.read message_id=" + r.id + ", " + r.length.String + " characters]"
		}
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
		room := used <= budget*2/5 && size <= wire*2/5 || len(recent) <= 4 && used <= budget*2/3 && size <= wire*2/3
		if len(open) == 0 && (len(recent) <= pinned || room) {
			keep = len(recent)
			// A temporary view may use the whole available frame. Only
			// committed cuts need a short tail for future turns.
			if used <= recentHistory || keep <= pinned {
				compact = keep
			}
			// Reserve space for two more exchanges before adoption.
			if used <= recentHistory/4 || keep <= pinned {
				prepare = keep
			}
		}
		return used <= budget && size <= wire
	})
	full := used + historyCost(summary)
	fits := full <= budget && size+len(summary) <= wire
	lighten := !x.temporary && compact < len(recent) && (full >= dailyHistory || recent[0].idle && full >= idleHistory)
	if fits && !lighten {
		// Soft cuts use the local extractor; don't buy extra background calls.
		if budget <= dailyHistory && keep < len(recent) && prepare >= pinned && !x.temporary && x.maxContextBytes > 0 {
			boundary := recent[prepare]
			x.prepare = &contextPreparation{base: prior.through, point: contextPoint{through: boundary.id, position: boundary.position, count: len(recent) - prepare}, history: full, budget: budget}
		}
		return historyView(summary, recent)
	}
	if pinned > keep || pinned > 0 && pinned == len(recent) && (used > budget || size > wire) {
		x.inputOverflow = x.contextFailure(size > wire)
		return nil
	}
	permanent := fits && lighten || full > budget && !x.temporary && (x.transientBudget == 0 || full > x.transientBudget)
	if permanent {
		keep = compact
		budget = min(budget, compactHistory)
		if plan := a.preparedContext(c.Session, prior.through); plan != nil && plan.matches(x) {
			cut := slices.IndexFunc(recent, func(r contextRow) bool { return r.id == plan.point.through && r.position == plan.point.position })
			// A once-valid tail may have grown while the selector ran.
			if cut >= pinned && fitsContext(nil, recent[:cut], recentHistory, wire) &&
				contextSources(ctx, t, c.Actor.UserID) == plan.sources && contextRevision(ctx, t, c, plan.point.position) == plan.revision {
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
		local.gap = local.gap || r.length.Valid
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
