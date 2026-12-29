package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

// Revalidate the entire profile without copying undisplayed legacy fields into decisions.
const deletePaiIdentity = `to_jsonb(encode(sha256(convert_to(jsonb_build_array(
 target.id,target.name,target.summary,target.description_zh,target.description_en,
 target.host_node_id,target.host_epoch,n.created_at,n.host_configured_at,coalesce(nullif(n.alias,''),n.name))::text,'UTF8')),'hex'))`

// Only a complete, affirmative command binds an object. Never search for an ID
// elsewhere in the message (it may belong to a Pai the owner wants to keep).
var deleteRequest = regexp.MustCompile(`^(?:(?:[请請]\s*)?(?:[帮幫]我\s*)?(?:(?:[删刪][除掉]?|移除)\s*(.+)|(?:把|将|將)\s*(.+?)\s*(?:[删刪][除掉]|移除)[。！!.]?)|(?i:(?:please\s+)?(?:delete|remove)\s+)(.+))$`)
var paiPrefix = regexp.MustCompile(`^(?:派派\s*|(?i:(?:the\s+)?pai\s+))`)
var paiIDLabel = regexp.MustCompile(`(?i)^(?:bot_id|id)\s*[:：=]\s*`)
var paiIDQualifier = regexp.MustCompile(`^(.+?)\s*[(（]\s*(?:(?i:bot_id|id)\s*[:：=]?\s*)?([a-f0-9]{32})\s*[)）]$`)

func deletePaiRequested(ctx context.Context, q querier, user, body, key, name string) bool {
	request := deleteRequest.FindStringSubmatch(strings.TrimSpace(body))
	if request == nil {
		return false
	}
	object := strings.TrimSpace(firstConfigured(request[1:]...))
	subject := paiPrefix.ReplaceAllString(object, "")
	ref := strings.TrimSpace(strings.TrimRight(subject, "。！!."))
	explicit := paiIDLabel.ReplaceAllString(ref, "") == key
	if !explicit {
		if qualifier := paiIDQualifier.FindStringSubmatch(ref); qualifier != nil {
			if qualifier[2] != key {
				return false
			}
			ref, explicit = qualifier[1], true
		}
		if name == "" || (ref != name && ref != "@"+name && ref != "「"+name+"」" && ref != "“"+name+"”" && ref != "\""+name+"\"") {
			return false
		}
	}
	// Stripping a prefix, quotes or punctuation must not select another real name.
	return !exists(ctx, q, `SELECT FROM bots WHERE user_id=$1 AND id<>$2 AND deleted_at IS NULL
 AND (name IN ($3,$4,rtrim($3,'。！!.'),rtrim($4,'。！!.')) OR (NOT $5 AND (name=$6 OR id=$6)))`, user, key, object, subject, explicit, name)
}

func (a *app) deletePaiCard(ctx context.Context, t *sql.Tx, x *hostTurn, body string, i input, lang string) map[string]any {
	c := x.call
	user, key := c.Actor.UserID, i.str("bot_id")
	argument(key != c.Bot, 400, "self_delete", "A Pai cannot propose deleting itself.")
	var name, summary, zh, en, device string
	var identity []byte
	err := t.QueryRowContext(ctx, `SELECT target.name,target.summary,target.description_zh,target.description_en,coalesce(nullif(n.alias,''),n.name),`+deletePaiIdentity+`
 FROM bots target JOIN agent_nodes n ON (n.user_id,n.id)=(target.user_id,target.host_node_id)
 WHERE (target.user_id,target.id,n.owner_subject)=($1,$2,$3) AND target.deleted_at IS NULL AND target.deleting_at IS NULL FOR SHARE`, user, key, c.Actor.Subject).Scan(&name, &summary, &zh, &en, &device, &identity)
	argument(err != sql.ErrNoRows, 400, "pai_not_found", "Choose an existing Pai from this account.")
	must(err)
	argument(deletePaiRequested(ctx, t, user, body, key, name), 400, "delete_source_denied", "A direct deletion request must identify exactly one Pai by full name or ID.")
	summary = firstConfigured(localized(lang, zh, en), summary, localized(lang, "暂无简介", "No description"))
	a.checkPaiText(ctx, t, user, digest(x.frame.RequestID), name, summary, device)
	checkMemberDeletion(ctx, t, user, key, false)
	i["target_identity"] = identity
	return map[string]any{"title": name, "description": summary, "device": device, "target_id": key}
}
