package main

import (
	"context"
	"fmt"
	"os"
	"strings"
)

const externalMemoryAudience = "external"

// An approved external request gets a distinct internal session. Its terminal
// receipt is private only while the exact child admission is still live. It
// grants neither a new dispatch nor access by the original external audience.
func admittedMemoryReceipt(ctx context.Context, q querier, c callContext) bool {
	if c.Permission != "plain_chat" || !c.Collaboration || c.External || c.IM || c.Project != "" || c.Webhook.ID != "" || c.Webhook.Permission != "" {
		return false
	}
	return exists(ctx, q, `SELECT FROM bot_collaboration_turns j
 JOIN bot_sessions s ON (s.user_id,s.id,s.active_turn_id)=(j.user_id,j.session_id,j.turn_id)
 JOIN workers w ON (w.user_id,w.bot_id,w.session_id,w.id)=(s.user_id,s.bot_id,s.id,j.worker_id)
 JOIN decisions d ON (d.user_id,d.session_id,d.task_id,d.task_epoch,d.result_ref)=(s.user_id,s.id,w.task_id,w.task_epoch,w.id)
 JOIN admissions a ON (a.user_id,a.session_id,a.bot_id,a.task_id,a.task_epoch,a.decision_id)=(s.user_id,s.id,s.bot_id,d.task_id,d.task_epoch,d.id)
 JOIN admissions parent ON (parent.user_id,parent.id)=(a.user_id,a.parent_admission_id)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.connector_kind IS NULL AND s.deleting_at IS NULL
 AND j.kind='worker_receipt' AND w.status IN ('succeeded','failed','canceled') AND d.kind='admission' AND d.status='accepted'
 AND a.channel='internal' AND a.audience='internal' AND a.status='active' AND a.expires_at>clock_timestamp()
 AND a.revoked_at IS NULL AND a.policy_version=1 AND parent.status='approved' AND parent.revoked_at IS NULL
 AND parent.decision_id=d.id AND parent.scope_json=a.scope_json AND d.payload_json->'proposal'=a.scope_json`,
		c.Actor.UserID, c.Bot, c.Session, c.Turn)
}

func (a *app) memoryAudience(ctx context.Context, q querier, c callContext) string {
	if c.IngressID != "" {
		if ingressLive(ctx, q, c) && a.owner(ctx, q, c.Actor) {
			return originOwner
		}
		return externalMemoryAudience
	}
	if c.External || c.IM || c.Project != "" || c.Webhook.ID != "" || c.Webhook.Permission != "" {
		return externalMemoryAudience
	}
	if c.Collaboration || c.Scheduled {
		if (liveContinuation(ctx, q, c) || c.AdmittedMemoryReceipt && admittedMemoryReceipt(ctx, q, c)) && a.owner(ctx, q, c.Actor) {
			return originOwner
		}
		return externalMemoryAudience
	}
	if c.origin() == originMemory && c.Permission == "memory_upkeep" && c.Turn != "" {
		return originMemory
	}
	if c.origin() != originOwner || c.workspaceMode() != "direct" || !a.owner(ctx, q, c.Actor) {
		return externalMemoryAudience
	}
	if c.Permission == "full" {
		return originOwner
	}
	if c.Permission == "plain_chat" && searchOwnerTurn(ctx, q, c) && exists(ctx, q, `SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
 WHERE m.session_id=$1 AND m.turn_id=$2 AND m.role='user' AND m.queue_input @> '{"owner_workbench":true}'
 AND NOT m.webhook_origin AND NOT (m.queue_input ? 'source') AND s.source_bot_id IS NULL`, c.Session, c.Turn) {
		return originOwner
	}
	return externalMemoryAudience
}

// Called under the account transaction lock. Restricted contexts have no
// implicit share, including the device preference and managed project block.
func (a *app) projectMemoryView(ctx context.Context, q querier, c callContext, payload map[string]any) string {
	audience := a.memoryAudience(ctx, q, c)
	payload["memory_audience"] = audience
	payload["memory"] = ""
	if audience == externalMemoryAudience {
		// Previous native histories may contain pre-isolation task lookups.
		// Rotate only the restricted audience, including engine handoffs.
		scope := []string{"restricted-v2", c.origin(), c.Session, c.Project, c.Webhook.ID, c.Webhook.Permission}
		if c.Collaboration || (!c.Scheduled && !c.IM && c.Session != "") {
			scope = append(scope, c.SourceMessageID)
		}
		payload["audience_key"] = digest(strings.Join(scope, "|"))
		delete(payload, "external_session_id")
		return audience
	}
	// A logical withdrawal also retires old handoffs and native contexts.
	if audience == originOwner {
		var withdrawn string
		must(q.QueryRowContext(ctx, `SELECT coalesce((SELECT extract(epoch from d.withdrawn_at)::text FROM memory_tombstones d
           JOIN memory_revisions r USING(user_id,bot_id,entry_id,revision)
           WHERE d.user_id=$1 AND d.bot_id=$2 AND r.status='retracted' ORDER BY d.withdrawn_at DESC LIMIT 1),'')`, c.Actor.UserID, c.Bot).Scan(&withdrawn))
		if c.IngressID != "" {
			payload["audience_key"] = digest("ingress|" + c.IngressID + "|" + withdrawn)
		} else if withdrawn != "" {
			payload["audience_key"] = digest("owner-memory|" + withdrawn)
		}
	}
	root := openMemoryRoot(a.root, c.Actor.UserID, c.Bot)
	defer root.Close()
	core := loadMemoryFile(root, "MEMORY.md", 0)
	require(core.exists, 409, "核心记忆文件缺失")
	idx := parsePersonalIndex(core.body)
	verifyWithdrawnIndex(ctx, q, c.Actor.UserID, c.Bot, idx)
	payload["memory"] = projectHotMemory(root, idx)
	return audience
}

// The runtime commits a hash-only view with its native transcript. Its digest
// comes back here only from the same transaction as a successful reply. Event
// IDs are global (holes between bots are normal); a pruned anchor is not.
func prepareMemorySync(ctx context.Context, q querier, c callContext, generation int, payload map[string]any) int64 {
	var seen, current int64
	var ack string
	var gap bool
	must(q.QueryRowContext(ctx, `SELECT s.memory_seen_seq,coalesce(cp.checkpoint,''),coalesce(max(e.id),0),
 coalesce(s.memory_seen_seq>max(e.id) OR count(e.id)>=100 AND s.memory_seen_seq<min(e.id)
 OR s.memory_seen_seq>0 AND NOT bool_or(s.memory_seen_seq=e.id),s.memory_seen_seq>0)
 FROM bot_sessions s LEFT JOIN memory_checkpoints cp ON (cp.user_id,cp.session_id)=(s.user_id,s.id)
 LEFT JOIN bot_memory_events e ON (e.user_id,e.bot_id)=(s.user_id,s.bot_id)
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 GROUP BY s.id,cp.checkpoint`, c.Actor.UserID, c.Bot, c.Session).Scan(&seen, &ack, &current, &gap))
	payload["memory_sync"] = map[string]any{"epoch": generation, "ack": ack, "current": fmt.Sprint(current), "seen": fmt.Sprint(seen), "gap": gap}
	return current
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
