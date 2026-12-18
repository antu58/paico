package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

const projectNodeRelations = `SELECT pn.project_id,pn.node_id,coalesce(nullif(n.alias,''),n.name) AS node_name,pn.relation_description
	FROM project_nodes pn JOIN agent_nodes n ON (n.user_id,n.id)=(pn.user_id,pn.node_id)
	WHERE pn.user_id=$1 AND pn.project_id=$2`

// The single-line device purpose field has its own deployed database
// constraint. It is not a personal memory fact and retains that contract.
var devicePurposeCredentialShape = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]+|github_pat_[a-z0-9_]+|gh[pousr]_[a-z0-9_]+|eyJ[a-z0-9_.-]{8,}|(bearer|basic)[[:space:]]+[a-z0-9+/=.~-]+|-----BEGIN [^-]*PRIVATE KEY|[a-z][a-z0-9+.-]*://[^/[:space:]]+@|[?&](key|token|secret|signature)=)`)
var devicePurposeCredential = regexp.MustCompile(`(?i)(password|passwd|api[ _-]?key|access[ _-]?token|refresh[ _-]?token|client[ _-]?secret|authorization|cookie|token|secret|密码|密钥|令牌)[[:space:]]*[:=：][[:space:]]*[^[:space:]]+`)

func (a *app) deviceRelationDescription(raw json.RawMessage) string {
	var s string
	require(string(raw) != "null" && json.Unmarshal(raw, &s) == nil, 400, "relation_description must be a string")
	require(!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }), 400, "设备用途备注仅支持一句话，不能包含控制字符")
	s = strings.TrimSpace(s)
	require(len([]rune(s)) <= 200, 400, "设备用途备注最多 200 字")
	require(!devicePurposeCredential.MatchString(s) && !devicePurposeCredentialShape.MatchString(s) && a.safeMemoryText(s, "") == s && a.searchRedact(s) == s, 400, "设备用途备注不能包含凭据")
	return s
}

func (a *app) setProjectNodeRelation(ctx context.Context, t *sql.Tx, p actor, project, node, description string) {
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	a.checkProjectText(ctx, t, p.UserID, description)
	require(a.projectAccess(ctx, t, p, project), 404, "project not found")
	// This is descriptive metadata, not a grant to run tasks. Any owned
	// persistent device can have a note; ephemeral browsers have no row.
	require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
	exec(ctx, t, `INSERT INTO project_nodes(user_id,project_id,node_id,relation_description) VALUES($1,$2,$3,$4)
		ON CONFLICT(user_id,project_id,node_id) DO UPDATE SET relation_description=excluded.relation_description
		WHERE project_nodes.relation_description IS DISTINCT FROM excluded.relation_description`, p.UserID, project, node, description)
}
