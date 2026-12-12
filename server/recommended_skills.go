package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/lib/pq"
)

type builtinSpec struct {
	name, description    string
	roles                []string
	mountable, autoMount bool
}

var builtinSkills = []builtinSpec{
	{"device-onboarding", "新设备发现与接入引导", []string{"secretary"}, true, true},
	{"project-bootstrap", "按不变编号维护共享项目", []string{"secretary", "project_manager", "group_manager"}, false, true},
	{"project-management", "项目目标、计划与进度管理", []string{"project_manager"}, false, true},
	{"group-management", "项目组协调与记忆汇总", []string{"group_manager"}, false, true},
	{"development", "研发需求、设计与验证", []string{"developer"}, false, true},
	{"design", "设计需求与可用性检查", []string{"design"}, false, true},
	{"product", "产品目标与需求拆解", []string{"product"}, false, true},
	{"quality-assurance", "测试计划与验收", []string{"qa"}, false, true},
	{"operations", "运行维护与变更记录", []string{"ops"}, false, true},
	{"growth", "增长目标与实验复盘", []string{"growth"}, false, true},
	{"user-onboarding", "新用户上手引导", []string{"secretary"}, true, false},
}

func templateRole(role string) string {
	switch role {
	case "manager":
		return "project_manager"
	case "development":
		return "developer"
	case "testing":
		return "qa"
	case "operations":
		return "ops"
	default:
		return role
	}
}
func inferRole(s string) string {
	s = strings.ToLower(s)
	for _, r := range []struct {
		role  string
		words []string
	}{
		{"project_manager", []string{"项目管理", "项目经理", "project manager"}},
		{"group_manager", []string{"项目组管理", "项目总监", "group manager", "group lead"}},
		{"developer", []string{"开发", "研发", "工程师", "developer", "coding"}},
		{"design", []string{"设计", "视觉", "design"}},
		{"product", []string{"产品", "product"}},
		{"qa", []string{"测试", "质量", "qa", "testing"}},
		{"ops", []string{"运维", "ops", "operations"}},
		{"growth", []string{"增长", "growth"}},
	} {
		for _, word := range r.words {
			if strings.Contains(s, word) {
				return r.role
			}
		}
	}
	return "general"
}
func metadataList(i input, key string) []string {
	var values []string
	if raw, ok := i[key]; ok {
		if err := json.Unmarshal(raw, &values); err != nil {
			var csv string
			require(key == "tags" && json.Unmarshal(raw, &csv) == nil, 400, "invalid "+key)
			values = strings.Split(csv, ",")
		}
	}
	require(len(values) <= 32, 400, "too many "+key)
	out := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if key == "tags" {
			if value == "" {
				continue
			}
		} else {
			value = strings.ToLower(value)
		}
		require(value != "" && len(value) <= 128, 400, "invalid "+key)
		// Preserve the first tag's display case while retaining case-insensitive uniqueness.
		normalized := strings.ToLower(value)
		if !seen[normalized] {
			seen[normalized] = true
			out = append(out, value)
		}
	}
	return out
}
func (a *app) mountRecommended(ctx context.Context, t *sql.Tx, user, bot, role, description string) {
	onDemand := []string{}
	for _, spec := range builtinSkills {
		if !spec.autoMount {
			onDemand = append(onDemand, digest(user + ":" + spec.name)[:32])
		}
	}
	exec(ctx, t, `INSERT INTO bot_skills(user_id,bot_id,skill_id) SELECT user_id,$2,id FROM skills s WHERE s.user_id=$1 AND s.id <> ALL($5) AND s.deleted_at IS NULL AND s.scope IN ('bot','both') AND ($3=ANY(s.recommended_roles) OR 'general'=ANY(s.recommended_roles) OR EXISTS(SELECT 1 FROM unnest(s.tags) tag WHERE strpos(lower($4),lower(tag))>0)) ON CONFLICT DO NOTHING`, user, bot, role, description, pq.Array(onDemand))
}
func (a *app) initBuiltin(ctx context.Context, t *sql.Tx, user string) {
	root := env("SKIFF_SKILLS_DIR", "skills")
	for _, spec := range builtinSkills {
		key := digest(user + ":" + spec.name)[:32]
		path := filepath.Join(root, spec.name, "SKILL.md")
		body, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			body, err = os.ReadFile(filepath.Join("..", path))
		}
		must(err)
		if exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2", user, key) {
			var version int
			var hash string
			must(t.QueryRowContext(ctx, "SELECT version,content_hash FROM skill_versions WHERE user_id=$1 AND skill_id=$2 ORDER BY version DESC LIMIT 1", user, key).Scan(&version, &hash))
			if hash != digest(string(body)) {
				exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content) VALUES($1,$2,$3,$4,'manual',$5)", user, key, version+1, digest(string(body)), string(body))
			}
			// Earlier clients could unmount internal skills. Restore the
			// system role assignments on upgrade without adding user skills.
			exec(ctx, t, "UPDATE skills SET builtin=true,scope='bot',deleted_at=NULL,builtin_mountable=$3 WHERE user_id=$1 AND id=$2 AND (NOT builtin OR scope<>'bot' OR deleted_at IS NOT NULL OR builtin_mountable IS DISTINCT FROM $3)", user, key, spec.mountable)
			if spec.autoMount && !spec.mountable {
				exec(ctx, t, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND (role_type=ANY($3) OR (kind='secretary' AND 'secretary'=ANY($3))) AND deleted_at IS NULL ON CONFLICT DO NOTHING", user, key, pq.Array(spec.roles))
			}
			continue
		}
		exec(ctx, t, "INSERT INTO skills(user_id,id,name,description,scope,builtin,recommended_roles,builtin_mountable) VALUES($1,$2,$3,$4,'bot',true,$5,$6)", user, key, spec.name, spec.description, pq.Array(spec.roles), spec.mountable)
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content) VALUES($1,$2,1,$3,'manual',$4)", user, key, digest(string(body)), string(body))
		if spec.autoMount {
			exec(ctx, t, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND (role_type=ANY($3) OR (kind='secretary' AND 'secretary'=ANY($3))) AND deleted_at IS NULL ON CONFLICT DO NOTHING", user, key, pq.Array(spec.roles))
		}
	}
	exec(ctx, t, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND kind='secretary' ON CONFLICT DO NOTHING", user, digest(user + ":project-bootstrap")[:32])
}

// Publish changed packaged skills as immutable new versions for existing users.
func (a *app) refreshBuiltinSkills(ctx context.Context) {
	var users []struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(many(ctx, a.db, "SELECT id FROM users"), &users))
	for _, user := range users {
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, user.ID); a.initBuiltin(ctx, t, user.ID) })
	}
}
