package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

const paicoDesignSeedSlug = "paico-design"
const previousDesignSeedSlug = "skiff" + "-design"

func loadRecommendedSeed(slug string) (string, map[string][]byte) {
	dir := filepath.Join(env("SKIFF_SKILLS_DIR", "skills"), "recommended-seeds", slug)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		dir = filepath.Join("..", dir)
	}
	body, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	must(err)
	files := map[string][]byte{}
	for _, sub := range []string{"references", "scripts"} {
		if _, err := os.Stat(filepath.Join(dir, sub)); os.IsNotExist(err) {
			continue
		}
		must(filepath.WalkDir(filepath.Join(dir, sub), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			require(d.Type().IsRegular(), 500, "invalid packaged skill file")
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(rel)] = b
			return nil
		}))
	}
	return string(body), files
}

func (a *app) upgradeDesignSeed(ctx context.Context, t *sql.Tx, description string) func() {
	var key, hash string
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT id,content_hash,references_manifest FROM recommended_skills
		WHERE slug=$1 AND source_type='builtin_seed' AND source_ref=$1 FOR UPDATE`, previousDesignSeedSlug).Scan(&key, &hash, &raw)
	if err == sql.ErrNoRows {
		// Carry the seed registration forward even if an administrator deleted the entry.
		return nil
	}
	must(err)
	// Keep the catalog ID so installed copies and their version snapshots stay linked.
	exec(ctx, t, `UPDATE recommended_skills SET slug=$2,source_ref=$2,
		description=CASE WHEN description='跨平台界面设计规范' THEN $3 ELSE description END,updated_at=now() WHERE id=$1`, key, paicoDesignSeedSlug, description)
	var refs []protocol.SkillReference
	must(json.Unmarshal(raw, &refs))
	// Published v1 packages had two manifests. Refresh only the stock text and files.
	switch digest(hash + string(mustJSON(refs))) {
	case "e3d55598925eeb571b50c706f49475078b4f36de9350d90c00016af7ec73f114",
		"fc8a859e0c8b3ffde3076ac82e9ecf925b3b492436e841fd07207b02882385f9":
		body, files := loadRecommendedSeed(paicoDesignSeedSlug)
		return a.saveRecommended(ctx, t, key, input{"content": mustJSON(body)}, files, "", "", false)
	}
	return nil
}

type builtinSpec struct {
	name, description    string
	roles                []string
	mountable, autoMount bool
}

var builtinSkills = []builtinSpec{
	{"device-onboarding", "新设备发现与接入引导", []string{"secretary"}, true, true},
	{"project-bootstrap", "按不变编号维护共享项目", []string{"secretary", "project_manager", "group_manager"}, true, false},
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

var builtinEnglish = map[string]string{
	"device-onboarding":  "Set up a new device",
	"project-bootstrap":  "Manage shared projects by permanent code",
	"project-management": "Manage project goals, plans and progress",
	"group-management":   "Coordinate project groups and summarize memory",
	"development":        "Engineering requirements, design and validation",
	"design":             "Design requirements and usability reviews",
	"product":            "Product goals and requirements",
	"quality-assurance":  "Test plans and acceptance",
	"operations":         "Operations and change records",
	"growth":             "Growth goals and experiment reviews",
	"user-onboarding":    "Get started with PaiCo",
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
	a.syncBuiltinTemplates(ctx, t, user, userLanguage(ctx, t, user), false)
}

// Preferences can publish a packaged translation but never change assignments,
// restore removed skills or modify a user's personal copies.
func (a *app) syncBuiltinTemplates(ctx context.Context, t *sql.Tx, user, lang string, languageOnly bool) {
	root := env("SKIFF_SKILLS_DIR", "skills")
	for _, spec := range builtinSkills {
		key := digest(user + ":" + spec.name)[:32]
		if languageOnly && !exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND builtin AND deleted_at IS NULL", user, key) {
			continue
		}
		path := filepath.Join(root, spec.name, localized(lang, "SKILL.md", "SKILL.en.md"))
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
			exec(ctx, t, "UPDATE skills SET description=$3 WHERE user_id=$1 AND id=$2 AND builtin AND description IS DISTINCT FROM $3", user, key, localized(lang, spec.description, builtinEnglish[spec.name]))
			if languageOnly {
				continue
			}
			// Earlier clients could unmount internal skills. Restore the
			// system role assignments on upgrade without adding user skills.
			exec(ctx, t, "UPDATE skills SET builtin=true,scope='bot',deleted_at=NULL,builtin_mountable=$3 WHERE user_id=$1 AND id=$2 AND (NOT builtin OR scope<>'bot' OR deleted_at IS NOT NULL OR builtin_mountable IS DISTINCT FROM $3)", user, key, spec.mountable)
			if spec.autoMount && !spec.mountable {
				exec(ctx, t, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND (role_type=ANY($3) OR (kind='secretary' AND 'secretary'=ANY($3))) AND deleted_at IS NULL ON CONFLICT DO NOTHING", user, key, pq.Array(spec.roles))
			}
			continue
		}
		exec(ctx, t, "INSERT INTO skills(user_id,id,name,description,scope,builtin,recommended_roles,builtin_mountable) VALUES($1,$2,$3,$4,'bot',true,$5,$6)", user, key, spec.name, localized(lang, spec.description, builtinEnglish[spec.name]), pq.Array(spec.roles), spec.mountable)
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content) VALUES($1,$2,1,$3,'manual',$4)", user, key, digest(string(body)), string(body))
		if spec.autoMount {
			exec(ctx, t, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND (role_type=ANY($3) OR (kind='secretary' AND 'secretary'=ANY($3))) AND deleted_at IS NULL ON CONFLICT DO NOTHING", user, key, pq.Array(spec.roles))
		}
	}
}

// Publish changed packaged skills as immutable new versions for existing users.
func (a *app) refreshBuiltinSkills(ctx context.Context) {
	var users []struct {
		ID string `json:"id"`
	}
	must(json.Unmarshal(many(ctx, a.db, "SELECT id FROM users WHERE deleted_at IS NULL"), &users))
	for _, user := range users {
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, user.ID); a.initBuiltin(ctx, t, user.ID) })
	}
}
