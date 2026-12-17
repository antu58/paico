package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/antu58/paico/server/eventbus"
)

type memorySaveKey struct{ user, bot string }
type memorySavePoint struct {
	Entry, Section, OldText                              string
	Revision                                             int64
	SaveID, SourceMessageID, Status, Previous, Summary   string
	SessionID, TurnID, Action, Note, Topic, OwnerExcerpt string
	WorkerReceipt, directOwner                           bool
	dispatchTurn, WorkerStatus                           string
	resultID                                             string
	resultRev                                            int64
}

// Capability is fixed at admission. At publication check the same live input,
// never infer permission from a user's wording or an unrelated device result.
func ownerMemoryEvidence(ctx context.Context, q querier, c callContext) (p memorySavePoint, ok bool) {
	if c.Permission != "plain_chat" || c.MemoryMode == "read_only" {
		return
	}
	if c.IngressID != "" {
		if c.TrustMode != fullTrust || c.Collaboration || !ingressLive(ctx, q, c) {
			return
		}
		err := q.QueryRowContext(ctx, `SELECT id,content FROM session_messages
		  WHERE id=$1 AND session_id=$2 AND turn_id=$3 AND role='user' AND status IN ('sending','sent')
		    AND queue_input#>>'{source,grant}'=$4 UNION ALL SELECT id,description FROM task_cards WHERE id=$1 AND target_session_id=$2 AND turn_id=$3 AND grant_ref=$4 AND from_kind='admission' AND status='running'`, c.SourceMessageID, c.Session, c.Turn, c.IngressID).Scan(&p.SourceMessageID, &p.OwnerExcerpt)
		mustUnlessNoRows(err)
		return p, err == nil
	}
	if c.workspaceMode() == "continuation" && liveContinuation(ctx, q, c) {
		p.SourceMessageID = c.SourceMessageID
		if c.AllowOwnerWorkerMemorySave {
			p.WorkerReceipt = true
			err := q.QueryRowContext(ctx, `SELECT j.id,w.status,coalesce(m.queue_input->>'activity_turn_id','')
        FROM task_cards j JOIN workers w ON (w.user_id,w.session_id,w.id)=(j.user_id,j.target_session_id,j.reply_to_card_id)
        LEFT JOIN session_messages m ON m.id=w.message_id AND m.session_id=w.session_id
        WHERE j.user_id=$1 AND j.target_session_id=$2 AND j.turn_id=$3 AND j.kind='receipt' AND j.from_kind='device' AND j.status='running' AND w.bot_id=$4`,
				c.Actor.UserID, c.Session, c.Turn, c.Bot).Scan(&p.SourceMessageID, &p.WorkerStatus, &p.dispatchTurn)
			mustUnlessNoRows(err)
			if err != nil {
				return p, false
			}
		}
		return p, p.SourceMessageID != ""
	}
	if c.workspaceMode() != "direct" || !searchOwnerTurn(ctx, q, c) {
		return
	}
	err := q.QueryRowContext(ctx, `SELECT m.id,m.content FROM bot_sessions s JOIN session_messages m
    ON m.session_id=s.id AND m.turn_id=s.active_turn_id
    WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.source_bot_id IS NULL
    AND m.role='user' AND m.status IN ('sending','sent') AND NOT m.webhook_origin AND NOT m.queue_input ? 'source'
    AND m.queue_input @> '{"owner_workbench":true}'`, c.Actor.UserID, c.Bot, c.Session, c.Turn).Scan(&p.SourceMessageID, &p.OwnerExcerpt)
	mustUnlessNoRows(err)
	p.directOwner = err == nil
	return p, p.directOwner
}

// The dedupe key and terminal result share the publication transaction.
// Neither notes nor the source transcript are copied into this ledger.
func persistMemorySave(ctx context.Context, t *sql.Tx, user, bot string, p *memorySavePoint) bool {
	request := id()
	note := p.Note
	if p.Topic == "" {
		note = strings.TrimRight(strings.Join(strings.Fields(note), " "), " 。.！!；;")
	}
	key := digest(string(mustJSON([]any{note, p.Topic, p.Entry, p.Section, p.Revision, p.OldText, p.Previous})))
	must(t.QueryRowContext(ctx, `INSERT INTO bot_memory_save_requests
 (id,user_id,bot_id,session_id,turn_id,source_message_id,action,dedupe_key,status)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'noop')
 ON CONFLICT(user_id,bot_id,source_message_id,action,dedupe_key) DO UPDATE SET dedupe_key=excluded.dedupe_key
 RETURNING id,status,result_summary,result_entry_id,result_revision`,
		request, user, bot, p.SessionID, p.TurnID, p.SourceMessageID, p.Action, key).Scan(&p.SaveID, &p.Status, &p.Summary, &p.resultID, &p.resultRev))
	return p.SaveID == request
}

func (a *app) publishMemorySaveStatus(ctx context.Context, key memorySaveKey, session, status string, count int, summary string) {
	if a.liveBus == nil {
		return
	}
	payload := map[string]any{"bot_id": key.bot, "session_id": session, "status": status, "changed": status == "saved"}
	payload["count"] = count
	if summary != "" {
		lang := userLanguage(ctx, a.db, key.user)
		if status == "saved" && containsHan(summary) {
			summary = localized(lang, summary, "Memory saved.")
		} else {
			summary = systemMessage(lang, summary)
		}
	}
	payload["summary"] = summary
	raw, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = a.liveBus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: "memory.save.status", UserID: key.user,
		ResourceType: "session", ResourceID: session, OccurredAt: time.Now().UTC(), Payload: raw})
}
