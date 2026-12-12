package main

import (
	"context"
	"os"
	"strings"
)

const externalMemoryAudience = "external"

// A trusted origin can authorize a particular action (e.g. a receipt save)
// without granting that turn access to the owner's private context.
func (a *app) memoryAudience(ctx context.Context, q querier, c callContext) string {
	if c.External || c.IM || c.Project != "" || c.Webhook.ID != "" || c.Webhook.Permission != "" {
		return externalMemoryAudience
	}
	if c.Collaboration || c.Scheduled {
		// A device reporting back to the same owner's private session is
		// distinct from a message from another Pai, even on the shared queue.
		if c.Collaboration && c.Scheduled && c.origin() == originOwner && c.WorkspaceWriteMode == "direct" &&
			exists(ctx, q, `SELECT 1 FROM bot_sessions s JOIN bot_collaboration_turns j ON (j.user_id,j.session_id,j.turn_id)=(s.user_id,s.id,s.active_turn_id)
            JOIN workers w ON (w.user_id,w.bot_id,w.session_id,w.id)=(s.user_id,s.bot_id,s.id,j.worker_id)
            WHERE s.user_id=$1 AND s.id=$2 AND s.bot_id=$3 AND s.active_turn_id=$4 AND s.source_bot_id IS NULL
            AND s.connector_kind IS NULL AND s.collaboration_id IS NULL AND j.kind='worker_receipt' AND j.collaboration_id IS NULL
            AND w.collaboration_id IS NULL AND w.root_origin='owner_workbench'`, c.Actor.UserID, c.Session, c.Bot, c.Turn) {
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
		scope := []string{c.origin(), c.Session, c.Project, c.Webhook.ID, c.Webhook.Permission}
		if c.Collaboration || (!c.Scheduled && !c.IM && c.Session != "") {
			scope = append(scope, c.SourceMessageID)
		}
		payload["audience_key"] = digest(strings.Join(scope, "|"))
		delete(payload, "external_session_id")
		return audience
	}
	root := openMemoryRoot(a.root, c.Actor.UserID, c.Bot)
	defer root.Close()
	core := loadMemoryFile(root, "MEMORY.md", 0)
	require(core.exists, 409, "核心记忆文件缺失")
	payload["memory"] = projectHotMemory(root, parsePersonalIndex(core.body))
	return audience
}

// Check only pointers visible this turn, never enumerate the archive. An
// interrupted import or a missing topic cannot invalidate the whole index.
func projectHotMemory(root *os.Root, idx personalIndex) string {
	view := idx.hotView()
	if !strings.Contains(view, "(详见 memory/") {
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
		name := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(ref), "(详见 memory/"), ")")
		if dir != nil {
			info, err := dir.Lstat(name)
			if err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		lines[n] = strings.TrimSuffix(line, ref) + "（主题暂不可用）"
	}
	return strings.Join(lines, "\n")
}
