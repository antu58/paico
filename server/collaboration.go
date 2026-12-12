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

func (a *app) lookupBots(ctx context.Context, q querier, p actor, caller, query, role, scope string) collaboratorResult {
	safeID(caller)
	require(len(query) <= 512 && len(role) <= 512, 400, "query too long")
	require(scope == "" || scope == "project" || scope == "project_group" || scope == "global", 400, "invalid lookup scope")
	require(a.botAccess(ctx, q, p, caller), 404, "Pai not found")
	base := `SELECT b.id AS bot_id,b.name,b.summary,b.kind,NULL::text AS project_id,NULL::text AS project_name,NULL::text AS group_id,COALESCE((SELECT json_agg(p.code ORDER BY p.code) FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=b.user_id AND pb.bot_id=b.id),'[]') AS project_codes FROM bots b WHERE b.user_id=$1 AND b.id<>$2 AND b.deleted_at IS NULL AND ($3='' OR strpos(lower(b.name),lower($3))>0) AND ($4='' OR strpos(lower(b.name||' '||b.summary||' '||b.persona),lower($4))>0)`
	args := []any{p.UserID, caller, strings.TrimSpace(query), strings.TrimSpace(role)}
	if scope != "global" {
		if scope != "project_group" {
			items := many(ctx, q, base+` AND EXISTS(SELECT 1 FROM project_bots own JOIN project_bots peer ON (own.user_id,own.project_id)=(peer.user_id,peer.project_id) WHERE own.user_id=b.user_id AND own.bot_id=$2 AND peer.bot_id=b.id) ORDER BY b.name,b.id`, args...)
			if string(items) != "[]" {
				return collaboratorResult{"project", items}
			}
		}
		{
			items := many(ctx, q, base+` AND EXISTS(SELECT 1 FROM project_groups g WHERE g.user_id=b.user_id AND (EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(g.user_id,g.id,$2)) OR EXISTS(SELECT 1 FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id AND pb.bot_id=$2)) AND (EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(g.user_id,g.id,b.id)) OR EXISTS(SELECT 1 FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id AND pb.bot_id=b.id))) ORDER BY b.name,b.id`, args...)
			if string(items) != "[]" {
				return collaboratorResult{"project_group", items}
			}
		}
	}
	return collaboratorResult{"global", many(ctx, q, base+" ORDER BY b.name,b.id", args...)}
}
func (a *app) collaborators(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jsonOut(w, 200, a.lookupBots(r.Context(), a.db, who(r), r.PathValue("id"), q.Get("query"), q.Get("role"), q.Get("scope")))
}

// A connector bound to a shared project may only see directly participating
// members and direct members of its parent group (the same effective scope
// used by project access). Other project memberships and personas stay private.
func (a *app) lookupBoundProjectBots(ctx context.Context, q querier, p actor, caller, project, query, role string) collaboratorResult {
	require(len(query) <= 512 && len(role) <= 512, 400, "query too long")
	return collaboratorResult{"project", many(ctx, q, `SELECT b.id AS bot_id,b.name,b.summary,json_build_array(x.code) AS project_codes
      FROM projects x JOIN bots b ON b.user_id=x.user_id
      WHERE x.user_id=$1 AND x.id=$2 AND b.id<>$3 AND b.deleted_at IS NULL
        AND (EXISTS(SELECT 1 FROM project_bots pb WHERE (pb.user_id,pb.project_id,pb.bot_id)=(x.user_id,x.id,b.id))
          OR EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(x.user_id,x.group_id,b.id)))
        AND ($4='' OR strpos(lower(b.name),lower($4))>0)
        AND ($5='' OR strpos(lower(b.name||' '||b.summary),lower($5))>0)
      ORDER BY b.name,b.id`, p.UserID, project, caller, strings.TrimSpace(query), strings.TrimSpace(role))}
}
