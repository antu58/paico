package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// A receipt has no public tool or structured-answer channel. An ambiguous
// array prefix must wait for the host's next complete public snapshot.
func privateEnvelope(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "<") {
		return true
	}
	if !strings.HasPrefix(text, "[") {
		return false
	}
	rest := strings.TrimSpace(text[1:])
	return rest == "" || strings.ContainsAny(rest[:1], "{[\"")
}

func (x *hostTurn) publicSource(ctx context.Context, q querier) bool {
	c := x.call
	if x.card == nil {
		return c.pass().direct && x.connected() && exists(ctx, q, liveHostTurn+`
            AND EXISTS(SELECT FROM session_messages origin WHERE origin.session_id=$3 AND origin.turn_id=$4
                AND origin.id=$10 AND `+ownerHistorySource+`)`, append(x.leaseArgs(), c.SourceMessageID)...)
	}
	return c.DeviceReceipt && c.RootOrigin == originOwner && x.live(ctx, q) && exists(ctx, q, ownerReceiptConclusion+`
        AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=$3 AND m.id IN
          (SELECT origin_message_id FROM chain) AND m.queue_input ? 'reported_by')`, append(c.liveArgs(), c.SourceMessageID)...)
}

func (s *liveChatStream) hasPrefix() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.current) > 0
}

// Public transitions may be prose or links, never raw objects or local paths.
var privateStep = regexp.MustCompile(`(?i)\{\s*"|(?:^|[^:/a-z0-9])(?:[a-z]:[\\/]|/[\w.-]+/)`)

// Partial frames are ephemeral. Only the active host can publish and only a
// complete replacement can recover from a missing delta. Reject unknown
// fields before accepting the sequence number, including hidden tool output.
func (a *app) publicFrame(ctx context.Context, x *hostTurn, raw json.RawMessage) {
	c := x.call
	stream := a.chatStreams.get(c.Actor.UserID, c.Session, c.Turn)
	var v protocol.TurnStreamPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&v) != nil || v.Seq <= x.seq {
		return
	}
	if v.Tool != "" || v.Status != "" {
		if v.Text == nil && v.Delta == nil && x.card == nil && (stream != nil || v.Status != "running") {
			a.toolActivity(ctx, x, v)
		}
		return
	}
	if stream == nil || (v.Delta == nil) == (v.Text == nil) {
		return
	}
	if v.Delta != nil && (x.gap || v.Seq != x.seq+1) {
		x.gap = true
		return
	}
	if v.StepID != "" {
		if _, err := hex.DecodeString(v.StepID); err != nil || len(v.StepID) != 64 || v.Text == nil || len(*v.Text) >= protocol.MaxAnswerBytes ||
			strings.TrimSpace(*v.Text) == "" || strings.ContainsRune(*v.Text, 0) || privateEnvelope(*v.Text) || privateStep.MatchString(*v.Text) || x.card != nil || len(x.receipts) > 0 {
			return
		}
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, c.Actor.UserID)
			if !x.publicSource(ctx, t) || exists(ctx, t, deviceHandoff, c.Session, c.Turn) || exists(ctx, t, proposedInTurn, c.Session, c.Turn) {
				return
			}
			body := a.searchRedact(redactContextPaths(a.receiptSafeText(a.sourceMask(ctx, t, c.Actor.UserID).text(*v.Text))))
			mid := digest("step:" + c.Session + ":" + c.Turn + ":" + v.StepID)[:32]
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
                VALUES($1,$2,'assistant',$3,jsonb_build_object('activity_turn_id',$4::text,'step_source',$5::text,'thinking_ms',$6::bigint),clock_timestamp())
                ON CONFLICT(id) DO UPDATE SET content=excluded.content
                WHERE session_messages.session_id=$2 AND session_messages.queue_input->>'step_source'=$5
                  AND session_messages.queue_input->>'activity_turn_id'=$4 AND session_messages.content<>excluded.content`,
				mid, c.Session, body, c.Turn, c.SourceMessageID, stream.markBody())
			onTransactionCommit(t, func() { x.seq = v.Seq; x.gap = false })
		})
		return
	}
	if !x.publicSource(ctx, a.db) {
		return
	}
	var body string
	if v.Text != nil {
		body = *v.Text
	} else {
		stream.mu.Lock()
		body = string(stream.current) + *v.Delta
		stream.mu.Unlock()
	}
	if len(body) > chatStreamMax || strings.ContainsRune(body, 0) || x.card != nil && privateEnvelope(body) ||
		len(x.receipts) > 0 && strings.HasPrefix(strings.TrimSpace(body), "{") {
		return
	}
	safe := a.searchRedact(x.mask.text(body))
	if v.Delta != nil && safe == body {
		stream.append(*v.Delta, false)
	} else {
		stream.append(safe, true)
	}
	// A redacted prefix cannot safely receive a suffix of the original
	// text. Wait for a fresh complete frame or the filtered terminal answer.
	x.seq, x.gap = v.Seq, safe != body
}

// A dispatch keeps the text preceding its card. A proposal replaces the
// unfinished confirmation draft and is itself the only actionable message.
func (a *app) sealCardStream(ctx context.Context, t *sql.Tx, user, session, turn string, keepPrefix bool) {
	stream := a.chatStreams.get(user, session, turn)
	if stream == nil {
		return
	}
	body := stream.freeze()
	onTransactionRollback(t, stream.unfreeze)
	onTransactionCommit(t, func() { a.chatStreams.finish(user, session, turn, "completed", "") })
	if !keepPrefix || strings.TrimSpace(body) == "" {
		return
	}
	body = a.searchRedact(a.sourceMask(ctx, t, user).text(body))
	exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
        SELECT $3,$1,'assistant',$4,jsonb_build_object('activity_turn_id',$2::text,'step_source',origin.id,'thinking_ms',$5::bigint),clock_timestamp()
        FROM session_messages origin WHERE origin.session_id=$1 AND origin.turn_id=$2 AND `+ownerHistorySource+`
        AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=$1 AND m.queue_input->>'activity_turn_id'=$2
            AND m.queue_input ? 'step_source' AND m.content=$4)`, session, turn, id(), body, stream.markBody())
}
