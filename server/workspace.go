package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// A dashboard snapshot replaces the per-Bot/session HTTP fanout, keeping
// frequent refreshes within the Gateway's existing admission policy.
func (a *app) workspaceSnapshot(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	snapshot := map[string]any{}
	selection := newWorkspaceSelection()
	for _, domain := range workspaceDomains {
		selection.add(domain)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		// Capture the cursor before reading projections. Any concurrent commit
		// not visible at this point is covered by the next delta (even if a
		// READ COMMITTED projection happened to see the newer state already).
		snapshot["cursor"] = workspaceCursorAt(ctx, t, p.UserID).encode()
		a.readWorkspaceDomains(ctx, t, p, selection, snapshot)
	})
	snapshot["nodes"] = a.nodeProjection(ctx, p, "")
	jsonOut(w, 200, snapshot)
}

// Full and partial snapshots share their projections. Missing delta fields
// are untouched; an explicitly returned empty list is authoritative.
func (a *app) readWorkspaceDomains(ctx context.Context, t *sql.Tx, p actor, selection workspaceSelection, snapshot map[string]any) {
	if selection.domains["cloud_setup"] {
		snapshot["cloud_setup"] = a.cloudView(ctx, t, p.UserID, false).cloudSetup
	}
	if selection.domains["profile"] {
		snapshot["profile"] = readUserProfile(ctx, t, p.UserID).profile
		var target string
		must(t.QueryRowContext(ctx, "SELECT default_upload_node_id FROM users WHERE id=$1", p.UserID).Scan(&target))
		snapshot["default_upload_node_id"] = target
	}
	var connectors []connectorView
	if selection.domains["bots"] || selection.domains["connectors"] {
		connectors = a.connectorsFor(ctx, t, p.UserID, "")
	}
	if selection.domains["bots"] {
		var bots []map[string]any
		raw := many(ctx, t, `SELECT x.*,COALESCE((SELECT json_agg(bs.skill_id ORDER BY bs.skill_id) FROM bot_skills bs JOIN skills s ON (s.user_id,s.id)=(bs.user_id,bs.skill_id) WHERE bs.user_id=x.user_id AND bs.bot_id=x.id AND (NOT s.builtin OR s.builtin_mountable) AND s.deleted_at IS NULL),'[]') AS skill_ids,`+botProjectRelations+` AS project_relations FROM bots x WHERE x.user_id=$1 AND x.deleted_at IS NULL ORDER BY x.name,x.id`, p.UserID)
		must(json.Unmarshal(a.chatPreferenceRows(raw), &bots))
		func() {
			defer a.fileLocks.lock(p.UserID)()
			for _, bot := range bots {
				key := bot["id"].(string)
				content, err := os.ReadFile(filepath.Join(a.root, p.UserID, "bots", key, "MEMORY.md"))
				must(err)
				bot["memory"] = string(content)
			}
		}()
		byMember := map[string][]connectorView{}
		for _, c := range connectors {
			byMember[c.BotID] = append(byMember[c.BotID], c)
		}
		byBot := map[string][]protocol.BotWebhook{}
		for _, hook := range a.webhooksFor(ctx, t, p.UserID, "") {
			byBot[hook.BotID] = append(byBot[hook.BotID], hook)
		}
		for _, bot := range bots {
			member := bot["id"].(string)
			rows := byMember[member]
			if rows == nil {
				rows = []connectorView{}
			}
			bot["connectors"] = rows
			hooks := byBot[member]
			if hooks == nil {
				hooks = []protocol.BotWebhook{}
			}
			bot["webhooks"] = hooks
		}
		snapshot["bots"] = bots
	}
	if selection.domains["notifications"] {
		snapshot["notifications"] = pendingNotifications(ctx, t, p.UserID)
	}
	if selection.domains["schedules"] {
		snapshot["schedules"] = schedulesFor(ctx, t, p.UserID, "", true)
		snapshot["schedule_limits"] = a.scheduler().config.scheduleLimits
	}
	if selection.domains["projects"] {
		snapshot["tasks"] = a.projectTasks(ctx, t, p.UserID, "", "", "", "active")
		snapshot["activities"] = a.independentTaskActivities(ctx, t, p.UserID, "", "")
		// Keep history rows lazy. Only the owner's workspace needs totals on the grid.
		const overview = `SELECT p.*, coalesce(h.total, 0) AS archived_task_count FROM (` + projectSelect + `) p
			LEFT JOIN (SELECT project_id, count(*) AS total FROM items
				WHERE user_id=$1 AND project_id IS NOT NULL AND status IN ('done','canceled')
				GROUP BY project_id) h ON h.project_id=p.id`
		snapshot["projects"] = a.attachProjectTasks(ctx, t, p.UserID, many(ctx, t, overview, p.UserID), "", false)
	}
	if selection.domains["groups"] {
		snapshot["groups"] = many(ctx, t, groupSelect, p.UserID)
	}
	if selection.domains["skills"] {
		snapshot["skills"] = many(ctx, t, strings.Replace(skillSelect, "v.created_at FROM", "v.created_at,v.content FROM", 1), p.UserID)
	}
	if selection.domains["items"] {
		snapshot["items"] = many(ctx, t, "SELECT * FROM items WHERE user_id=$1", p.UserID)
	}
	if selection.domains["workers"] {
		snapshot["workers"] = many(ctx, t, `SELECT x.*,COALESCE((SELECT json_agg(ws.skill_id||'@'||ws.version::text ORDER BY ws.skill_id,ws.version) FROM worker_skills ws JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id) WHERE ws.user_id=x.user_id AND ws.worker_id=x.id AND NOT s.builtin),'[]') AS skills FROM workers x WHERE x.user_id=$1 ORDER BY created_at DESC LIMIT 500`, p.UserID)
	}
	if selection.domains["collaborations"] {
		snapshot["collaborations"] = many(ctx, t, `SELECT id,kind,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,project_id,depends_on_id,root_id,parent_id,depth,status,title,progress_note,result_summary,error_message,created_at,started_at,updated_at,completed_at,expect_reply FROM bot_collaborations WHERE user_id=$1 ORDER BY created_at DESC,id`, p.UserID)
	}
	if selection.domains["sessions"] {
		query := `SELECT ` + chatSessionColumns + `,COALESCE((SELECT json_agg(m ORDER BY m.created_at,m.id) FROM (SELECT ` + publicSessionMessageColumns + `,` + messageAttachments + ` FROM session_messages m WHERE m.session_id=bot_sessions.id) m),'[]') AS messages FROM bot_sessions WHERE bot_sessions.user_id=$1` + visibleChatSessionSQL("bot_sessions")
		args := []any{p.UserID}
		if !selection.allSessions {
			ids := selection.sortedSessionIDs()
			snapshot["session_ids"] = ids // Includes deleted and newly hidden sessions (which have no projected row).
			query += " AND bot_sessions.id=ANY($2::text[])"
			args = append(args, pq.Array(ids))
		}
		snapshot["sessions"] = a.chatPreferenceRows(many(ctx, t, query+chatSessionRecent, args...))
	}
	if selection.domains["connectors"] {
		snapshot["connectors"] = connectors
	}
}
