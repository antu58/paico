package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type collaboratorResult struct {
	ResolvedScope string          `json:"resolved_scope"`
	Items         json.RawMessage `json:"items"`
}

func (a *app) lookupBots(ctx context.Context, q querier, p actor, caller, query, role string) collaboratorResult {
	safeID(caller)
	require(len(query) <= 512 && len(role) <= 512, 400, "query too long")
	require(a.botAccess(ctx, q, p, caller), 404, "Pai not found")
	base := `SELECT b.id AS bot_id,b.name,b.summary,b.kind FROM bots b WHERE b.user_id=$1 AND b.id<>$2 AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND ($3='' OR strpos(lower(b.name),lower($3))>0) AND ($4='' OR strpos(lower(b.name||' '||b.summary||' '||b.persona),lower($4))>0)`
	args := []any{p.UserID, caller, strings.TrimSpace(query), strings.TrimSpace(role)}
	return collaboratorResult{"global", many(ctx, q, base+" ORDER BY b.name,b.id", args...)}
}
func (a *app) collaborators(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jsonOut(w, 200, a.lookupBots(r.Context(), a.db, who(r), r.PathValue("id"), q.Get("query"), q.Get("role")))
}

// Shared requests see only Pais with active tasks in this project.
func (a *app) lookupBoundProjectBots(ctx context.Context, q querier, p actor, caller, project, query, role string) collaboratorResult {
	require(len(query) <= 512 && len(role) <= 512, 400, "query too long")
	return collaboratorResult{"project", many(ctx, q, `SELECT b.id AS bot_id,b.name,b.summary
      FROM bots b WHERE b.user_id=$1 AND b.id<>$3 AND b.deleted_at IS NULL AND b.deleting_at IS NULL
        AND EXISTS(SELECT FROM items i WHERE i.user_id=b.user_id AND i.project_id=$2 AND i.bot_id=b.id AND i.status IN `+taskActive+`)
        AND ($4='' OR strpos(lower(b.name),lower($4))>0)
        AND ($5='' OR strpos(lower(b.name||' '||b.summary),lower($5))>0)
      ORDER BY b.name,b.id`, p.UserID, project, caller, strings.TrimSpace(query), strings.TrimSpace(role))}
}
