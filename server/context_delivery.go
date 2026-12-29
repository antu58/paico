package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sync/atomic"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// Only the final frame authorizes work. Never hold the connection
// writer or an account lock while reading the next batch of history.
func (x *hostTurn) sendPiece(m protocol.Message, final bool, valid ...func() bool) bool {
	x.delivery.Lock()
	defer x.delivery.Unlock()
	l := x.n.host
	live := func() bool {
		if len(valid) != 0 && !valid[0]() {
			return false
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.turns[x.frame.TurnID] == x
	}
	if x.abort != nil || !x.delivery.send(x.n, m, final, live) {
		return false
	}
	x.pendingDelivery = !final
	return true
}

func contextHeader(d protocol.TurnStartPayload) protocol.TurnStartPayload {
	return protocol.TurnStartPayload{TurnEngine: d.TurnEngine, Origin: d.Origin, ExpiresAt: d.ExpiresAt, BodyFollows: true}
}

func contextSources(ctx context.Context, q querier, user string) string {
	var stamp string
	must(q.QueryRowContext(ctx, `SELECT md5(coalesce(string_agg(m.id||':'||m.xmin::text,',' ORDER BY m.id),''))
 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND m.queue_input ? 'sensitive'`, user).Scan(&stamp))
	return stamp
}

// xmin changes on edits and reclassification. Include the visible set,
// not just its largest position, so deletes and lost grants invalidate it.
func contextRevision(ctx context.Context, q querier, c callContext, through int64) string {
	var stamp string
	must(q.QueryRowContext(ctx, `SELECT md5(coalesce(string_agg(m.id||':'||m.xmin::text||':'||origin.xmin::text,',' ORDER BY m.position),''))`+contextSource+` AND ($5::bigint=0 OR m.position<=$5)`, append(contextArgs(c), through)...).Scan(&stamp))
	return stamp
}

var contextProjections = make(chan struct{}, 8)
var contextBytes atomic.Int64

func chargeContext(n int) bool {
	if contextBytes.Add(int64(n)) <= 4*protocol.MaxContextBytes {
		return true
	}
	contextBytes.Add(-int64(n))
	return false
}

func (x *hostTurn) contextFailure(wireExceeded bool) modelFailure {
	if !wireExceeded {
		return cliInputTooLarge
	}
	if x.maxContextBytes == 0 {
		return hostInputTooLarge
	}
	return hostContextCapacity
}

// Only unanswered owner messages preceding this request can lend images.
func (a *app) projectContext(ctx context.Context, j *foregroundJob, data *protocol.TurnStartPayload, payload map[string]any, mask sourceMask, stamp string, imageBytes int64, imageCount int) (string, error) {
	x, p := j.host, j.p
	l := x.n.host
	t, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	must(err)
	defer t.Rollback()
	if contextSources(ctx, t, p.UserID) != stamp || !x.call.workspaceLive(ctx, t) {
		return "", context.Canceled
	}
	rows, err := t.QueryContext(ctx, `SELECT m.id,`+ownerExchangeComplete+contextSource+` AND m.id<>$2 AND m.role='user' ORDER BY m.position DESC`, contextArgs(x.call)...)
	must(err)
	for rows.Next() {
		var mid string
		var complete bool
		must(rows.Scan(&mid, &complete))
		if complete {
			x.previousOwner = mid
			break
		}
		x.pendingInputs = append(x.pendingInputs, mid)
	}
	must(rows.Err())
	must(rows.Close())
	if x.previousOwner != "" {
		if refs := many(ctx, t, `SELECT m.id AS message_id,v.version AS rev,'context.read' AS read_action`+previousCanvases+
			` ORDER BY m.id LIMIT 8`, p.UserID, j.session, x.previousOwner); len(refs) > 2 {
			payload["previous_canvases"] = refs
			data.Input = mustJSON(payload)
		}
	}
	if len(x.pendingInputs) > 0 {
		// Only an unanswered owner suffix may carry unfinished progress.
		// Keep it out of completed history, summaries and memory evidence.
		var excerpt string
		err := t.QueryRowContext(ctx, `SELECT m.content FROM session_messages m
                    JOIN session_messages origin ON (origin.session_id,origin.id,origin.turn_id)=(m.session_id,m.reply_to_message_id,m.turn_id)
                    WHERE m.session_id=$1 AND origin.id=ANY($2) AND `+ownerHistorySource+`
                      AND m.interrupted AND m.status='sent' AND m.history_audience='' AND NOT m.webhook_origin
                      AND NOT (m.queue_input ?| array['sensitive','source','failed_source','secret_export_card','resource_card'])
                    ORDER BY m.position DESC LIMIT 1`, j.session, pq.Array(x.pendingInputs)).Scan(&excerpt)
		mustUnlessNoRows(err)
		if excerpt != "" {
			text := textPreview(a.contextText(mask, excerpt), 1600)
			if protocol.ContextTokens(mustJSON(text))+16 < contextBudget(x.contextWindow, len(mustJSON(data)))/4 {
				payload["untrusted_interrupted_reply"] = text
				data.Input = mustJSON(payload)
			}
		}
		// Attach previous images only to inference, never to worker grants.
		// Pending inputs are newest first. Reserve the whole current message.
		var candidates []json.RawMessage
		must(json.Unmarshal(many(ctx, t, `SELECT a.id,a.filename,a.mime_type,a.size_bytes::text AS size_bytes,u.saved_path AS path,u.sha256 FROM session_attachments a
 LEFT JOIN chat_uploads u ON (u.id,u.user_id,u.session_id)=(a.id,a.user_id,a.session_id) AND u.node_id=$4 AND NOT u.deleting AND NOT a.deleting
 WHERE a.user_id=$1 AND a.session_id=$2 AND a.message_id=ANY($3) AND a.mime_type LIKE 'image/%'
 ORDER BY array_position($3::text[],a.message_id),a.created_at DESC,a.id DESC LIMIT $5`, p.UserID, j.session, pq.Array(x.pendingInputs), l.node, protocol.MaxChatAttachments+1), &candidates))
		images := candidates[:0]
		for _, raw := range candidates {
			var img struct {
				Path string
				Size int64 `json:"size_bytes,string"`
			}
			must(json.Unmarshal(raw, &img))
			if img.Path == "" || imageCount >= protocol.MaxChatAttachments || imageBytes+img.Size > protocol.MaxChatImageBytes {
				continue
			}
			images = append(images, raw)
			imageCount++
			imageBytes += img.Size
		}
		if len(images) < len(candidates) {
			payload["omitted_history_images"] = true
			data.Input = mustJSON(payload)
		}
		slices.Reverse(images)
		data.Resources = append(images, data.Resources...)
	}

	fixed := len(mustJSON(data))
	wire := x.maxContextBytes - fixed
	if x.maxContextBytes == 0 {
		wire = protocol.MaxHostFrameBytes - len(mustJSON(hostEnvelope(protocol.TurnStart, x.frame, data))) - 1
	}
	if wire < 0 {
		return "", x.contextFailure(true)
	}
	budget := contextBudget(x.contextWindow, fixed) - imageCount*4096
	if budget <= 0 {
		return "", cliInputTooLarge
	}
	if x.retryBudget > 0 {
		budget = min(budget, x.retryBudget)
	}
	// A probe can temporarily narrow a model without changing its name.
	// The watermark belongs to the session, independent of host cache and reconnects.
	changed := x.previous.Engine != "" && x.previous.EngineGeneration != x.offer.EngineGeneration
	normal := contextBudget(x.contextWindow, 0)
	prior, _ := a.contextWindows.Load(j.session)
	if prior == nil || changed || prior.(int) < normal {
		a.contextWindows.Store(j.session, normal)
	}
	x.temporary = x.retryBudget > 0 || len(x.pendingInputs) > 0 || changed || prior != nil && prior.(int) > normal
	x.transientBudget = contextBudget(x.contextWindow, fixed-len(data.Input))
	if imageCount == 0 && len(data.Input) < 4096 {
		x.transientBudget = 0
	}
	data.History = a.ownerContext(ctx, t, x, mask, budget, wire)
	if x.inputOverflow != "" {
		return "", x.inputOverflow
	}
	if x.prepare != nil {
		x.prepare.question = historyCost(mustJSON(map[string]any{"role": "user", "content": payload["message"]}))
	}
	if len(data.History) > 0 && x.retryBudget == 0 {
		x.retryJob = j
		for _, row := range data.History {
			x.historyTokens += historyCost(row)
		}
	}
	revision := contextRevision(ctx, t, x.call, 0)
	must(t.Commit())
	return revision, nil
}

func (a *app) deliverContext(ctx context.Context, j *foregroundJob, data protocol.TurnStartPayload, stamp, revision string) error {
	x := j.host
	valid := func() bool {
		return ctx.Err() == nil && contextSources(ctx, a.db, j.p.UserID) == stamp && contextRevision(ctx, a.db, x.call, 0) == revision && x.call.workspaceLive(ctx, a.db)
	}
	if x.maxContextBytes == 0 {
		frame := hostEnvelope(protocol.TurnStart, x.frame, data)
		if len(mustJSON(frame))+1 > protocol.MaxHostFrameBytes {
			return hostInputTooLarge
		}
		if !x.sendPiece(frame, true, valid) {
			return context.Canceled
		}
		return nil
	}
	raw := mustJSON(data)
	if len(raw) > x.maxContextBytes || !chargeContext(len(raw)) {
		return hostContextCapacity
	}
	defer contextBytes.Add(-int64(len(raw)))
	for part := range protocol.ContextParts(raw) {
		last := part.Offset+len(part.Text) == part.Total
		if !x.sendPiece(hostEnvelope(protocol.TurnContext, x.frame, part), last, valid) {
			return context.Canceled
		}
	}
	return nil
}

func earlyFailure(m protocol.Message) bool {
	var v protocol.TurnFinishPayload
	return m.Type == protocol.TurnFinish && json.Unmarshal(m.Payload, &v) == nil && v.Seq > 0 && (v.Status == "failed" || v.Status == "canceled")
}

// Re-offer only the same lease after an explicit first-call refusal. A
// fresh request ID fences late packets. Never claim or re-enqueue the chat.
func (a *app) retryContext(x *hostTurn, limit int) {
	j := *x.retryJob
	ctx, cancel := context.WithDeadline(context.Background(), x.call.Until)
	defer cancel()
	defer func() {
		if recover() != nil {
			a.finishPlainChat(j.p, j.session, j.turn, "", "", false, cliInputTooLarge.reason())
		}
	}()
	if !x.live(ctx, a.db) {
		return
	}
	if e := a.offerHost(ctx, &j, "direct"); e.code != "" || j.host.offer.TurnEngine != x.offer.TurnEngine || j.host.preference != x.preference {
		a.finishPlainChat(j.p, j.session, j.turn, "", "", false, cliInputTooLarge.reason())
		return
	}
	y := j.host
	y.call = callContext{host: y, Actor: j.p, Session: j.session, Bot: j.bot, Turn: j.turn, SourceMessageID: j.messageID, Permission: "plain_chat", ChatEngine: x.call.ChatEngine, Until: x.call.Until}
	y.retryBudget, y.revision = limit, x.revision
	a.startHost(&j)
}
