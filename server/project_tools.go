package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func (a *app) lookupProjects(ctx context.Context, q querier, p actor, query, code, activityBot string) json.RawMessage {
	require(len(query) <= 512 && len(code) <= 64, 400, "invalid project query")
	rows := many(ctx, q, `SELECT * FROM (
 SELECT x.id,x.code,x.name,x.description,x.context_note,g.code AS group_code,g.name AS group_name,`+projectMembers+` AS members FROM projects x LEFT JOIN project_groups g ON (g.user_id,g.id)=(x.user_id,x.group_id) WHERE x.user_id=$1
 UNION ALL SELECT g.id,g.code,g.name,g.description,g.context_note,NULL,NULL,`+groupMembers+` FROM project_groups g WHERE g.user_id=$1
 ) e WHERE ($2='' OR strpos(lower(e.code||' '||e.name||' '||e.description),lower($2))>0) AND ($3='' OR e.code=$3) ORDER BY e.code`, p.UserID, strings.TrimSpace(query), strings.ToUpper(strings.TrimSpace(code)))
	return a.attachProjectTasks(ctx, q, p.UserID, rows, activityBot, true)
}

func (a *app) updateSelfProfile(ctx context.Context, p actor, bot string, i input) json.RawMessage {
	for key := range i {
		require(key != "bot_id" && key != "current_bot_id", 403, "只能修改自己的资料")
		require(key == "name" || key == "summary" || key == "persona" || key == "avatar", 400, "unsupported profile field")
	}
	require(len(i) > 0, 400, "at least one profile field required")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		a.updateBotProfileTx(ctx, t, p, bot, i)
		// This member already knows the profile it just edited. Other active
		// conversations still see the change on their next round.
		if call, ok := ctx.Value(workspaceCallContextKey{}).(callContext); ok && call.Session != "" {
			exec(ctx, t, `UPDATE bot_sessions s SET profile_seen_seq=b.profile_seq FROM bots b
				WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND (b.user_id,b.id)=(s.user_id,s.bot_id)`,
				p.UserID, bot, call.Session, call.Turn)
		}
	})
	return one(ctx, a.db, "SELECT id AS bot_id,name,summary,persona,avatar FROM bots WHERE user_id=$1 AND id=$2", p.UserID, bot)
}

func (a *app) createProjectTool(ctx context.Context, p actor, bot string, i input) json.RawMessage {
	for field := range i {
		require(field != "bot_id" && field != "current_bot_id" && field != "bot_ids" && field != "member_relations", 403, "只能修改自己的项目关系")
		require(field == "name" || field == "description" || field == "group_code" || field == "link_self" || field == "relation_description" || field == "context_note", 400, "unsupported create project field")
	}
	data := parseBootstrap(i)
	// No tool-provided identity or members are accepted at creation.
	data.BotIDs = nil
	data.GroupID = ""
	if raw, ok := i["link_self"]; !ok || string(raw) == "true" {
		data.BotIDs = []string{bot}
		data.MemberRelations = []memberRelation{{BotID: bot, RelationDescription: relationDescription(i.raw("relation_description"))}}
	} else {
		require(i.str("relation_description") == "", 400, "relation_description requires link_self")
	}
	key := id()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(!exists(ctx, t, "SELECT 1 FROM projects WHERE user_id=$1 AND lower(trim(name))=lower(trim($2))", p.UserID, data.Name), 409, "PROJECT_RELATION_CONFIRMATION_REQUIRED: 已有同名项目，请先查询项目编号并用 projects(action=propose_relation) 让用户确认")
		if code := i.str("group_code"); code != "" {
			must(t.QueryRowContext(ctx, "SELECT id FROM project_groups WHERE user_id=$1 AND code=$2", p.UserID, strings.ToUpper(code)).Scan(&data.GroupID))
		}
		a.insertProject(ctx, t, p, key, data)
	})
	return one(ctx, a.db, projectSelect+" AND x.id=$2", p.UserID, key)
}

func (a *app) updateProjectTool(ctx context.Context, p actor, bot string, i input) json.RawMessage {
	for field := range i {
		require(field != "bot_id" && field != "current_bot_id" && field != "member_relations", 403, "只能修改自己的项目关系")
		require(field == "code" || field == "project_id" || field == "name" || field == "description" || field == "link_self" || field == "link_bot_ids" || field == "unlink_bot_ids" || field == "relation_description" || field == "context_note" || field == "append_context_note", 400, "unsupported project update field")
	}
	for _, other := range append(idList(i, "link_bot_ids"), idList(i, "unlink_bot_ids")...) {
		require(other == bot, 403, "只能修改自己的项目关系")
	}
	code, key := strings.ToUpper(i.str("code")), i.str("project_id")
	require(code != "" || key != "", 400, "project code required")
	group := strings.HasPrefix(code, "PG-")
	if key != "" {
		safeID(key)
	}
	// Direct relation changes are not available to model callbacks. Ordinary
	// chat must use the persisted confirmation card, and external connectors
	// cannot confirm on behalf of the owner.
	if i.yes("link_self") || len(idList(i, "link_bot_ids")) > 0 || len(idList(i, "unlink_bot_ids")) > 0 {
		fail(409, "PROJECT_RELATION_CONFIRMATION_REQUIRED: 请用 projects(action=propose_relation)，由用户在会话卡片确认加入或离开项目；外部连接器请前往个人工作台确认。")
	}

	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		if code != "" {
			provided := key
			table := "projects"
			if group {
				table = "project_groups"
			}
			must(t.QueryRowContext(ctx, "SELECT id FROM "+table+" WHERE user_id=$1 AND code=$2", p.UserID, code).Scan(&key))
			require(provided == "" || provided == key, 400, "project identity mismatch")
		} else if !exists(ctx, t, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key) {
			group = true
		}
		table, column := "project_bots", "project_id"
		if group {
			table, column = "project_group_bots", "group_id"
		}
		related := exists(ctx, t, "SELECT 1 FROM "+table+" WHERE user_id=$1 AND "+column+"=$2 AND bot_id=$3", p.UserID, key, bot)
		if !group && !related {
			related = exists(ctx, t, "SELECT 1 FROM projects p JOIN project_group_bots gb ON (gb.user_id,gb.group_id)=(p.user_id,p.group_id) WHERE p.user_id=$1 AND p.id=$2 AND gb.bot_id=$3", p.UserID, key, bot)
		}
		require(related, 403, "只能编辑已参与的项目")
		if i.yes("append_context_note") {
			require(!group && strings.TrimSpace(i.raw("context_note")) != "", 400, "appending context requires a project and non-empty context_note")
			appendProjectContextNote(ctx, t, p.UserID, key, i.raw("context_note"))
			delete(i, "context_note")
		}
		if _, ok := i["relation_description"]; ok {
			table, column := "project_bots", "project_id"
			if group {
				table, column = "project_group_bots", "group_id"
			}
			require(exists(ctx, t, "SELECT 1 FROM "+table+" WHERE user_id=$1 AND "+column+"=$2 AND bot_id=$3", p.UserID, key, bot), 400, "current Pai relationship required")
			i["member_relations"] = relationPayload([]memberRelation{{BotID: bot, RelationDescription: relationDescription(i.raw("relation_description"))}})
		}
		a.updateProjectEntity(ctx, t, p, key, group, i)
	})
	if group {
		return one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key)
	}
	return one(ctx, a.db, projectSelect+" AND x.id=$2", p.UserID, key)
}

func (a *app) lookupBoundProject(ctx context.Context, q querier, p actor, project, query, code string) json.RawMessage {
	require(len(query) <= 512 && len(code) <= 64, 400, "invalid project query")
	return many(ctx, q, `SELECT x.id,x.code,x.name,x.description,x.context_note,`+projectMembers+` AS members FROM projects x
        WHERE x.user_id=$1 AND x.id=$2 AND ($3='' OR strpos(lower(x.code||' '||x.name||' '||x.description),lower($3))>0)
        AND ($4='' OR x.code=$4)`, p.UserID, project, strings.TrimSpace(query), strings.ToUpper(strings.TrimSpace(code)))
}
