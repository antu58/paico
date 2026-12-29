package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

// Bind the displayed profile and host generation, not just a reusable name.
const deletePaiIdentity = `jsonb_build_array(target.id,target.name,target.summary,target.description_zh,target.description_en,
 target.host_node_id,target.host_epoch,n.created_at,n.host_configured_at,coalesce(nullif(n.alias,''),n.name))`

var deleteRequest = regexp.MustCompile(`(?i)删|刪|移除|\b(delete|remove)\b`)

func deletePaiCard(ctx context.Context, t *sql.Tx, c callContext, body string, i input, lang string) map[string]any {
	user, key := c.Actor.UserID, i.str("bot_id")
	argument(key != c.Bot, 400, "self_delete", "A Pai cannot propose deleting itself.")
	var name, summary, zh, en, device string
	var identity []byte
	err := t.QueryRowContext(ctx, `SELECT target.name,target.summary,target.description_zh,target.description_en,coalesce(nullif(n.alias,''),n.name),`+deletePaiIdentity+`
 FROM bots target JOIN agent_nodes n ON (n.user_id,n.id)=(target.user_id,target.host_node_id)
 WHERE (target.user_id,target.id,n.owner_subject)=($1,$2,$3) AND target.deleted_at IS NULL AND target.deleting_at IS NULL FOR SHARE`, user, key, c.Actor.Subject).Scan(&name, &summary, &zh, &en, &device, &identity)
	argument(err != sql.ErrNoRows, 400, "pai_not_found", "Choose an existing Pai from this account.")
	must(err)
	// Do not turn a partial identifier or the initial of a longer name into a target.
	mentions := func(value string) bool {
		return value != "" && regexp.MustCompile(`(^|[^[:alnum:]_])`+regexp.QuoteMeta(value)+`($|[^[:alnum:]_])`).MatchString(body)
	}
	explicit := mentions(key) || mentions(name) && !exists(ctx, t, `SELECT FROM bots WHERE user_id=$1 AND id<>$2 AND deleted_at IS NULL AND name<>'' AND strpos($3,name)>0`, user, key, body)
	argument(explicit && deleteRequest.MatchString(strings.ReplaceAll(strings.ReplaceAll(body, key, ""), name, "")), 400, "delete_source_denied", "The current owner message must request deletion and identify one Pai by name or ID.")
	checkMemberDeletion(ctx, t, user, key, false)
	i["target_identity"] = identity
	return map[string]any{"title": name, "description": firstConfigured(localized(lang, zh, en), summary, localized(lang, "暂无简介", "No description")), "device": device, "target_id": key}
}
