package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// Sample at most one response per endpoint per minute. No request identifiers,
// URLs, bodies, headers or runtime diagnostics are recorded.
type timingSample struct{ last atomic.Int64 }

var workspaceTiming, cloudAgentsTiming timingSample

func (s *timingSample) due(start time.Time) bool {
	last := s.last.Load()
	return start.Unix()-last >= 60 && s.last.CompareAndSwap(last, start.Unix())
}

type sizedJSONWriter struct {
	http.ResponseWriter
	size int
}

func (w *sizedJSONWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.size += n
	return n, err
}

// A dashboard snapshot replaces the per-Bot/session HTTP fanout, keeping
// frequent refreshes within the Gateway's existing admission policy.
func (a *app) workspaceSnapshot(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	snapshot := map[string]any{}
	selection := newWorkspaceSelection()
	selection.limit, selection.snapshot = messageLimit(r), true
	if history := r.URL.Query().Get("history_id"); history != "" && selection.limit > 0 {
		selection.historyID = safeID(history)
	}
	for _, domain := range workspaceDomains {
		selection.add(domain)
	}
	started := time.Now()
	var locked time.Time
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		locked = time.Now()
		// Capture the cursor before reading projections. Any concurrent commit
		// not visible at this point is covered by the next delta (even if a
		// READ COMMITTED projection happened to see the newer state already).
		snapshot["cursor"] = workspaceCursorAt(ctx, t, p.UserID).encode()
		a.readWorkspaceDomains(ctx, t, p, selection, snapshot)
	})
	committed := time.Now()
	snapshot["host_schema_version"] = 1
	projected := time.Now()
	out := &sizedJSONWriter{ResponseWriter: w}
	jsonOut(out, 200, snapshot)
	if workspaceTiming.due(started) {
		log.Printf("workspace begin_lock_ms=%d domains_commit_ms=%d nodes_ms=%d encode_write_ms=%d bytes=%d",
			locked.Sub(started).Milliseconds(), committed.Sub(locked).Milliseconds(), projected.Sub(committed).Milliseconds(),
			time.Since(projected).Milliseconds(), out.size)
	}
}

// Full and partial snapshots share their projections. Missing delta fields
// are untouched; an explicitly returned empty list is authoritative.
func (a *app) readWorkspaceDomains(ctx context.Context, t *sql.Tx, p actor, selection workspaceSelection, snapshot map[string]any) {
	if selection.domains["cloud_setup"] {
		snapshot["cloud_setup"] = a.workspaceCloudSetup(ctx, t, p.UserID)
	}
	if selection.domains["profile"] {
		snapshot["profile"] = readUserProfile(ctx, t, p.UserID).profile
		var target *string
		must(t.QueryRowContext(ctx, "SELECT default_upload_node_id FROM users WHERE id=$1", p.UserID).Scan(&target))
		snapshot["default_upload_node_id"] = target
	}
	if selection.domains["bots"] || selection.domains["nodes"] || selection.domains["onboarding"] {
		hosts := a.hosts(ctx, t, p)
		snapshot["nodes"] = a.projectNodesWithHosts(ctx, t, p, "", hosts)
		snapshot["onboarding"] = hosts.onboarding(ctx, t, p)
		connectors := a.connectorsFor(ctx, t, p.UserID, "")
		var bots []map[string]any
		raw := many(ctx, t, `SELECT `+botColumns+`,COALESCE((SELECT json_agg(bs.skill_id ORDER BY bs.skill_id) FROM bot_skills bs JOIN skills s ON (s.user_id,s.id)=(bs.user_id,bs.skill_id) WHERE bs.user_id=x.user_id AND bs.bot_id=x.id AND (NOT s.builtin OR s.builtin_mountable) AND s.deleted_at IS NULL),'[]') AS skill_ids,`+botProjectRelations+` AS project_relations FROM bots x WHERE x.user_id=$1 AND x.deleted_at IS NULL ORDER BY x.name,x.id`, p.UserID)
		must(json.Unmarshal(raw, &bots))
		byMember := map[string][]connectorView{}
		for _, c := range connectors {
			byMember[c.BotID] = append(byMember[c.BotID], c)
		}
		for _, bot := range bots {
			hosts.decorate(bot)
			member := bot["id"].(string)
			rows := byMember[member]
			if rows == nil {
				rows = []connectorView{}
			}
			bot["connectors"] = rows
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
		// Keep history rows lazy. Only the owner's workspace needs totals on the grid.
		const overview = `SELECT p.*, coalesce(h.total, 0) AS archived_task_count FROM (` + projectSelect + `) p
			LEFT JOIN (SELECT project_id, count(*) AS total FROM items
				WHERE user_id=$1 AND project_id IS NOT NULL AND status IN ('done','canceled')
				GROUP BY project_id) h ON h.project_id=p.id`
		snapshot["projects"] = a.projectCards(ctx, t, p.UserID, many(ctx, t, overview, p.UserID), "", false, false)
	}
	if selection.domains["groups"] {
		snapshot["groups"] = many(ctx, t, groupSelect, p.UserID)
	}
	if selection.domains["skills"] {
		snapshot["skills"] = many(ctx, t, strings.Replace(skillSelect, "v.created_at FROM", "v.created_at,v.content FROM", 1), p.UserID)
	}
	if selection.domains["workers"] {
		// History is bounded, but a long-running worker must remain visible
		// on its device even after newer work fills the history window.
		snapshot["workers"] = many(ctx, t, workerSelect+` AND (
            x.status IN `+collaborationActive+` OR x.id IN (
                SELECT id FROM workers WHERE user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 500
            )
        ) ORDER BY x.created_at DESC,x.id DESC`, p.UserID)
	}
	if selection.domains["collaborations"] {
		snapshot["collaborations"] = many(ctx, t, `SELECT id,purpose AS kind,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,project_id,task_id,depends_on_id,root_id,parent_id,depth,CASE status WHEN 'pending' THEN 'queued' WHEN 'done' THEN 'completed' ELSE status END AS status,title,progress_note,left(result_summary,1200) AS result_summary,CASE WHEN status='failed' THEN left(result_summary,1200) ELSE '' END AS error_message,created_at,started_at,updated_at,completed_at,need_callback AS expect_reply FROM task_cards WHERE user_id=$1 AND from_kind='pai' AND to_kind='pai' AND kind='request' ORDER BY status IN ('running','pending') DESC,created_seq DESC LIMIT (500+(SELECT count(*) FROM task_cards WHERE user_id=$1 AND status IN ('running','pending')))`, p.UserID)
	}
	if selection.domains["sessions"] {
		query := "SELECT " + chatSessionColumns
		if selection.limit == 0 {
			query += `,COALESCE((SELECT json_agg(m ORDER BY m.created_at,m.id) FROM (` + projectedMessages + `WHERE m.session_id=bot_sessions.id) m),'[]') AS messages`
		}
		query += " FROM bot_sessions WHERE bot_sessions.user_id=$1" + visibleChatSessionSQL("bot_sessions")
		args := []any{p.UserID}
		if !selection.allSessions {
			ids := selection.sortedSessionIDs()
			snapshot["session_ids"] = ids // Includes deleted and newly hidden sessions (which have no projected row).
			query += " AND bot_sessions.id=ANY($2::text[])"
			args = append(args, pq.Array(ids))
		}
		rows := many(ctx, t, query+chatSessionRecent, args...)
		if selection.limit > 0 {
			rows = selection.windowSessions(ctx, t, p.UserID, rows)
		}
		snapshot["sessions"] = rows
	}
}
