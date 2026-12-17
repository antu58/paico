package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

const externalMemoryAudience = "external"

// Only a Core-issued grant may opt an external turn into private reads.
// Granting a read never changes its workspace origin or its history namespace.
func (a *app) memoryAudience(ctx context.Context, q querier, c callContext) string {
	if c.IngressID != "" {
		if ingressLive(ctx, q, c) && a.owner(ctx, q, c.Actor) {
			return originOwner
		}
		return externalMemoryAudience
	}
	if c.MemoryMode == "read_only" && c.Project == "" && c.Permission == "plain_chat" && exists(ctx, q,
		`SELECT FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND active_turn_id=$4 AND deleting_at IS NULL`, c.Actor.UserID, c.Bot, c.Session, c.Turn) {
		return originOwner
	}
	if c.External || c.IM || c.Project != "" || c.Webhook.ID != "" || c.Webhook.Permission != "" {
		return externalMemoryAudience
	}
	if c.origin() == originMemory && c.Permission == "memory_upkeep" && c.Turn != "" {
		return originMemory
	}
	if !a.owner(ctx, q, c.Actor) {
		return externalMemoryAudience
	}
	switch c.workspaceMode() {
	case "continuation":
		if liveContinuation(ctx, q, c) {
			return originOwner
		}
	case "direct":
		if c.Permission == "full" || c.Permission == "plain_chat" && searchOwnerTurn(ctx, q, c) && exists(ctx, q, `SELECT FROM session_messages
     WHERE session_id=$1 AND turn_id=$2 AND role='user' AND queue_input @> '{"owner_workbench":true}' AND NOT webhook_origin AND NOT queue_input ? 'source'`, c.Session, c.Turn) {
			return originOwner
		}
	}
	return externalMemoryAudience
}

func (a *app) projectMemoryView(ctx context.Context, q querier, c callContext, payload map[string]any) string {
	audience := a.memoryAudience(ctx, q, c)
	payload["memory_audience"] = audience
	delete(payload, "memory")
	if audience == externalMemoryAudience || c.MemoryMode == "read_only" {
		scope := []string{"restricted-v3", c.origin(), c.Session, c.Project, c.Webhook.ID, c.Webhook.Permission, c.MemoryMode}
		if c.IngressID != "" {
			scope = append(scope, c.IngressID)
		} else if c.Collaboration || (!c.Scheduled && !c.IM && c.Session != "") {
			scope = append(scope, c.SourceMessageID)
		}
		payload["audience_key"] = digest(strings.Join(scope, "|"))
		delete(payload, "external_session_id")
		if audience == externalMemoryAudience {
			return audience
		}
		payload["memory_mode"] = "read_only"
	} else {
		payload["memory_mode"] = "direct"
		if c.IngressID != "" {
			payload["audience_key"] = digest("ingress|" + c.IngressID)
		}
	}
	// Plain chat selects its snapshot only after checking the session cursor.
	if c.Permission != "plain_chat" {
		payload["memory"] = a.hotPage(ctx, q, c)
	}
	return audience
}

func (a *app) hotPage(ctx context.Context, q querier, c callContext) string {
	root := openMemoryRoot(a.root, c.Actor.UserID, c.Bot)
	defer root.Close()
	core := loadMemoryFile(root, "MEMORY.md", 0)
	require(core.exists, 409, "核心记忆文件缺失")
	idx := parsePersonalIndex(core.body)
	verifyWithdrawnIndex(ctx, q, c.Actor.UserID, c.Bot, idx)
	view := projectHotMemory(root, idx)
	a.checkMemoryContent(view, "")
	return view
}

// Ranges refer to the previous committed hot page, not a vendor transcript.
// Fold them against the latest page so superseded text is never replayed.
type memoryRange struct{ At, Remove, Add int }
type memoryDelta struct {
	At     int      `json:"at"`
	Remove int      `json:"remove"`
	Lines  []string `json:"lines"`
}

// A single edit usually inserts a line or replaces a contiguous region.
// Lost anchors and full replacements deliberately carry no patch.
func memoryRanges(before, after string) memoryRange {
	old, next := strings.Split(before, "\n"), strings.Split(after, "\n")
	at := 0
	for at < len(old) && at < len(next) && old[at] == next[at] {
		at++
	}
	for len(old) > at && len(next) > at && old[len(old)-1] == next[len(next)-1] {
		old = old[:len(old)-1]
		next = next[:len(next)-1]
	}
	return memoryRange{at, len(old) - at, len(next) - at}
}

func visibleChanges(page string, refs []memoryRange) ([]memoryDelta, bool) {
	lines := strings.Split(page, "\n")
	// Walk backwards to label surviving lines by their original offset.
	origin := make([]int, len(lines))
	for n := range origin {
		origin[n] = n + 1
	}
	for _, r := range slices.Backward(refs) {
		if r.At < 0 || r.At > len(origin) || r.Add < 0 || r.Add > len(origin)-r.At || r.Remove < 0 || r.Remove > memoryHotIndexBytes {
			return nil, false
		}
		origin = slices.Replace(origin, r.At, r.At+r.Add, make([]int, r.Remove)...)
	}
	var out []memoryDelta
	from, to := 0, 0
	for n, v := range append(origin, len(lines)+1) {
		if v == 0 {
			continue
		}
		if n != from || v-1 != to {
			out = append(out, memoryDelta{from, n - from, lines[to : v-1]})
		}
		from, to = n+1, v
	}
	return out, true
}

var memoryCoreBoot = id()

type memoryDelivery struct {
	user, bot, session, turn, model, ref, audience string
	generation                                     int
	seen                                           *int64
	current                                        int64
}

// Caller holds userLock. NULL is distinct from a confirmed version zero.
// Global event IDs can have holes between two changes for this Pai.
func (a *app) prepareMemorySync(ctx context.Context, q querier, c callContext, target cloudChatTarget, payload map[string]any, force bool) *memoryDelivery {
	d := &memoryDelivery{user: c.Actor.UserID, bot: c.Bot, session: c.Session, turn: c.Turn, generation: target.Generation, model: target.Model}
	var gap bool
	must(q.QueryRowContext(ctx, `SELECT s.memory_seen_seq,s.external_session_id,s.external_session_audience,coalesce(max(e.id),0),
    CASE WHEN s.memory_seen_seq=0 THEN count(e.id)>=100 ELSE NOT coalesce(bool_or(e.id=s.memory_seen_seq),false) END
    FROM bot_sessions s LEFT JOIN bot_memory_events e ON (e.user_id,e.bot_id)=(s.user_id,s.bot_id)
    WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 GROUP BY s.id`, d.user, d.bot, d.session, d.turn).Scan(&d.seen, &d.ref, &d.audience, &d.current, &gap))
	sync := map[string]any{"boot": memoryCoreBoot, "current": fmt.Sprint(d.current), "generation": target.Generation}
	payload["memory_sync"] = sync
	delete(payload, "memory")
	delete(payload, "memory_delta")
	warm := !force && d.seen != nil && !gap && !target.HandoffPending && d.ref != "" && payload["external_session_id"] == d.ref
	if warm {
		sync["seen"] = fmt.Sprint(*d.seen)
		if *d.seen == d.current {
			return d
		}
	}
	page := a.hotPage(ctx, q, c)
	if warm {
		var raw []byte
		must(q.QueryRowContext(ctx, `SELECT CASE WHEN bool_and(change_refs IS NOT NULL) THEN jsonb_agg(change_refs ORDER BY id) END
    FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 AND id>$3`, d.user, d.bot, *d.seen).Scan(&raw))
		var refs []memoryRange
		if json.Unmarshal(raw, &refs) == nil && len(refs) > 0 {
			if changes, ok := visibleChanges(page, refs); ok {
				if len(changes) > 0 {
					payload["memory_delta"] = changes
				}
				return d
			}
		}
	}
	payload["memory"] = page
	return d
}

// Called while the exact active turn is locked, in the reply transaction.
// Never acknowledge a later edit made while the model was running.
func (d *memoryDelivery) confirm(ctx context.Context, t *sql.Tx, session, turn string, r chatModelReply) {
	if d == nil || d.session != session || d.turn != turn || r.MemoryAck != fmt.Sprint(d.current) ||
		strings.TrimSpace(r.Text) == "" && !committedCard(ctx, t, session, turn) {
		return
	}
	exec(ctx, t, `UPDATE bot_sessions SET memory_seen_seq=$1 WHERE user_id=$2 AND bot_id=$3 AND id=$4 AND active_turn_id=$5
 AND engine_generation=$6 AND chat_model=$7 AND external_session_id=$8 AND external_session_audience=$9
 AND memory_seen_seq IS NOT DISTINCT FROM $10 AND deleting_at IS NULL`,
		d.current, d.user, d.bot, d.session, d.turn, d.generation, d.model, d.ref, d.audience, d.seen)
}

// Check only pointers visible this turn, never enumerate the archive. An
// interrupted import or a missing topic cannot invalidate the whole index.
func projectHotMemory(root *os.Root, idx personalIndex) string {
	view := idx.hotView()
	if !strings.Contains(view, " memory/") {
		return view
	}
	lines := strings.Split(view, "\n")
	dir := topicDirectory(root, false)
	if dir != nil {
		defer dir.Close()
	}
	for n, line := range lines {
		ref := memoryTopicPointer.FindString(line)
		if ref == "" {
			continue
		}
		name := memoryTopicPointer.FindStringSubmatch(ref)[1]
		if dir != nil {
			info, err := dir.Lstat(name)
			if err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		lines[n] = strings.TrimSuffix(line, ref) + " (topic unavailable)"
	}
	return strings.Join(lines, "\n")
}
