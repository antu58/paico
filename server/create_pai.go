package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func isSecretary(ctx context.Context, q querier, user, bot string) bool {
	return exists(ctx, q, `SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary' AND is_protected AND deleted_at IS NULL AND deleting_at IS NULL`, user, bot)
}

// Recheck the authenticated identity and the original turn under the same
// account lock as insertion. Model arguments never determine either.
func (a *app) authorizeCreatePai(ctx context.Context, t *sql.Tx, call callContext) {
	p := call.Actor
	require(a.owner(ctx, t, p) && isSecretary(ctx, t, p.UserID, call.Bot) &&
		call.RootOrigin == originOwner && call.WorkspaceWriteMode == "direct" && call.workspaceMode() == "direct" &&
		!call.External && !call.IM && !call.Scheduled && !call.Collaboration && call.Project == "" &&
		call.Webhook == (webhookTurn{}) && call.Permission == "plain_chat",
		403, "仅艾拉在主人工作台直发会话中可以创建派派")
	workspaceSessionTurn(ctx, t, call)
	require(call.Session != "" && call.Turn != "" && exists(ctx, t, `SELECT 1 FROM bot_sessions s
		WHERE s.user_id=$1 AND s.id=$2 AND s.bot_id=$3 AND s.active_turn_id=$4 AND s.status='running'
		AND EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.turn_id=s.active_turn_id
			AND m.role='user' AND m.status IN ('sending','sent') AND NOT m.webhook_origin AND NOT (m.queue_input ? 'source'))`,
		p.UserID, call.Session, call.Bot, call.Turn), 403, "需要当前主人直发轮次")
}

// Four clients submit the same localized, explicit delegation as the owner's
// chat input. It authorizes one profile, never a generic model creation tool.
const newPaiZH = "请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\n"
const newPaiEN = "Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\n"

func (a *app) createDelegatedPai(ctx context.Context, c callContext, target cloudChatTarget, request string) (chatModelReply, error) {
	en := strings.HasPrefix(request, newPaiEN)
	prefix := newPaiZH
	if en {
		prefix = newPaiEN
	}
	description, matched := strings.CutPrefix(request, prefix)
	require(matched, 400, "missing Pai delegation")
	description = strings.TrimSpace(description)
	require(description != "", 400, "missing Pai description")
	// No chat history, tools, private context, or streaming of draft fields.
	// The decision to create is made above, never parsed from a normal answer.
	prompt := "Pai profile JSON only, in the source language: name (1–60 chars), summary (first person, 1–120 chars), persona (first-person role, scope and style). Source data: " + string(mustJSON(description))
	payload := plainChatPayload(c.Actor, c.Bot, c.Session, "", "", "", "", prompt)
	payload["session_key"] = chatRuntimeKey(c.Actor, c.Session, target.Generation)
	scope := digest("pai-profile|" + c.SourceMessageID)
	payload["permission"], payload["turn_id"], payload["audience_key"], payload["history_audience"] = "profile_draft", c.Turn, scope, scope
	target.apply(payload, "")
	raw, err := a.runtimeRequest(ctx, "/chat", payload)
	if err != nil {
		return chatModelReply{}, err
	}
	var draft chatModelReply
	var fields input
	if json.Unmarshal(raw, &draft) != nil || json.Unmarshal([]byte(draft.Text), &fields) != nil || len(fields) != 3 {
		return chatModelReply{}, modelEmpty
	}
	profile := input{}
	for _, k := range []string{"name", "summary", "persona"} {
		value := fields.str(k)
		if value == "" || a.receiptSafeText(a.runtimeLiteralsText(value, payload["token"].(string))) != value {
			return chatModelReply{}, modelEmpty
		}
		profile[k] = mustJSON(value)
	}
	ctx = withToolIntent(ctx, c, "profile", digest("new-pai"), input{"description": mustJSON(description)})
	created := a.createPaiTool(ctx, c, profile)
	var result struct{ Name, Summary string }
	must(json.Unmarshal(created, &result))
	text := localized(userLanguage(ctx, a.db, c.Actor.UserID), "已创建派派「"+result.Name+"」。", "Created Pai “"+result.Name+"”.")
	if en {
		text = "Created Pai “" + result.Name + "”."
	}
	return chatModelReply{Text: text + "\n\n" + result.Summary}, nil
}

func (a *app) createPaiTool(ctx context.Context, call callContext, i input) json.RawMessage {
	p, key := call.Actor, id()
	var created json.RawMessage
	defer a.quotaWriteLock(ctx, p.UserID)()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.authorizeCreatePai(ctx, t, call)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			created = one(ctx, t, "SELECT name,summary FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, saved)
			return
		}
		for field, raw := range i {
			switch field {
			case "name", "summary", "persona", "role_type", "avatar", "project_id":
				var value string
				require(string(raw) != "null" && json.Unmarshal(raw, &value) == nil && !strings.ContainsRune(value, 0), 400, "invalid "+field)
			default:
				fail(400, "unsupported create Pai field")
			}
		}
		require(i.str("name") != "" && len([]rune(i.str("name"))) <= 60, 400, "invalid Pai name")
		require(i.str("summary") != "" && len([]rune(i.str("summary"))) <= 120, 400, "invalid Pai summary")
		require(i.str("persona") != "", 400, "persona required")
		require(i.str("role_type") != "secretary", 400, "reserved role")
		a.insertBot(ctx, t, p, key, i.str("project_id"), i)
		receipt.save(ctx, t, key)
		// Existing bot INSERT and project_bots triggers enqueue bot.created
		// and journal entries in the same transaction, driving all clients'
		// SSE / workspace-delta refresh without a second event or migration.
		created = one(ctx, t, "SELECT x.*,"+botProjectRelations+" AS project_relations FROM bots x WHERE x.user_id=$1 AND x.id=$2", p.UserID, key)
	})
	return created
}
