package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

const retiredOpsSeedSlug = "engineering-ops"
const paicoDesignSeedSlug = "paico-design"
const previousDesignSeedSlug = "skiff" + "-design"

// Body hash plus the ordered reference manifest; admin edits can retain builtin_seed.
var retiredEngineeringSeeds = map[string][]string{
	"engineering-arch": {"6c97d416918cdace421d020c76d885034af313f57b4e8ad417f8c9013563296d", "e08b7282d246d8e5d43d5827e22488ea53903d5dd3214e4a1e51d1f9a2d01731", "c25eacf79111d780aa51ca4d9c3cd10d71b9918346326277b08b7651daa97f1a", "b29b13480c3b3fa2e1148355b13392cde9ba61b6b1b5fca1e125c00c2f1dfd12"},
	"engineering-test": {"6c47b4f3f59eeaf97fed34b3d8692ba357500005854935326886309b7c8f3645", "0621bbd16a6c582a7cb72f4cb171c05fe17cc1be8077cb59ae6f327beec8c962", "070b99a5a9e7a2fefd3edd303952299bc7cfe07b2c35745e4e157b0e58d5ba75", "060021e03d936ebb31d9cc04f38bfa09eb37dd2ba264cae0ce90916da5e05b39"},
	retiredOpsSeedSlug: {"8c8a6388739603ddf6e45fb68f781a6c60ea43edb152ffca97b7957341d9575c", "a0e4844df16f6dcd9bdb0fae63c5e41b5f2d14bc583515167d61ba9481625240", "7fc7b13bf05548d5882e6d121bb76038307f850f6f8a6b54b6a505a8c8abbcfd"},
}

func packagedSkillsDir() string {
	if dir := os.Getenv("SKIFF_SKILLS_DIR"); dir != "" {
		return dir
	}
	// Local runs start in the repository root or in server/.
	const dir = "server/assets/skills"
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return "assets/skills"
	}
	return dir
}

func loadRecommendedSeed(slug string) (string, map[string][]byte) {
	dir := filepath.Join(packagedSkillsDir(), "recommended-seeds", slug)
	body, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	must(err)
	files := map[string][]byte{}
	for _, sub := range []string{"references", "scripts", "assets", "agents", "templates"} {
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

func (a *app) reconcilePackagedSeed(ctx context.Context, t *sql.Tx, slug, description string) func() {
	var key, hash string
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT id,content_hash,references_manifest FROM recommended_skills
		WHERE slug=$1 AND source_type='builtin_seed' AND source_ref=$1 FOR UPDATE`, slug).Scan(&key, &hash, &raw)
	if err == sql.ErrNoRows {
		// Carry the seed registration forward even if an administrator deleted the entry.
		return nil
	}
	must(err)
	// Keep the catalog ID so installed copies and their version snapshots stay linked.
	if slug == previousDesignSeedSlug {
		exec(ctx, t, `UPDATE recommended_skills SET slug=$2,source_ref=$2,
		description=CASE WHEN description='跨平台界面设计规范' THEN $3 ELSE description END,updated_at=now() WHERE id=$1`, key, paicoDesignSeedSlug, description)
	}
	var refs []protocol.SkillReference
	must(json.Unmarshal(raw, &refs))
	fingerprint := digest(hash + string(mustJSON(refs)))
	if versions, retired := retiredEngineeringSeeds[slug]; retired {
		if !slices.Contains(versions, fingerprint) {
			return nil
		}
		changed(ctx, t, "DELETE FROM recommended_skills WHERE id=$1", key)
		return detachSkillFiles(t, skillDirectory(a.root, "_platform", "recommended-skills"), safeID(key))
	}
	switch fingerprint {
	case "e3d55598925eeb571b50c706f49475078b4f36de9350d90c00016af7ec73f114",
		"fc8a859e0c8b3ffde3076ac82e9ecf925b3b492436e841fd07207b02882385f9",
		"f52d789a80beef07f9a3b2e5178caba74d8ba4c99915d1d02a18df62c469789b",
		"08129f6af41f8c69015b3cd7482c4abe048f3122d1ec2fd0f55ef759e284137e",
		"196fb21c2bf289a9100bef9a5c47cf5aef9a4239d04e5b87ea34184b29246f51",
		"5731d635d88e7234768fbdb4c26fce0c600d09699c6e5ede143eb37f6da4807c",
		"dc92114326cc9e392a10ffc823b86f993d6b9b2615c7e835ed3f1f4b00b5e4b3",
		"67c40220bf56d32f8681d9a58629c0293fd0fdd8241f0875993b063cc0d0392f",
		"5111b43397d5db98add0e035ae4e515a0e42fa7c75a9a0262c369faf85e5fd2f",
		"78923c00fa23dd31e364dcd55f31571e632b2e9e6cd03474c179b62a5e1ac44f",
		"5850aa2257e016115e66fc06b87a1bd4e872b2a51173efcb8e0def58dd0ee2f2",
		"6d89caf4bdb97c46bd7a7c409a5aac02c0cfcb7009e92584aa29820f34a36449",
		"b7a532185c8dfdcc92b94a1ebcbbaa37f0e500fc043f5b8c56d6077d487e16be",
		"24549bd95c512f2cfaffb583a79f49f3ebd6d201f86e8a96e183594627ef6790",
		"1f87f58eeb2f3a6276f191223d1f8a0e69547c2c0abc77dffc2657bc203b0fa1",
		"7e82cff933611af4e56d2e8682d1dbb7b0d9f8b6c71943451bf066a8657fe954",
		"7d74cb9984df5c456f4447f57f314cec7e47e893c54d15166e3374ffbd1cc87e",
		"506dded0d091102b08e5dda04e97f686438bef0b929ede3ef0d85bfc36deead6",
		"1de8f8a5ad78bd68da72b1c4a9856d560532384ef768b01f4f5bb3d5a92baac3",
		"57d07cdc8f55021d5386962f66b7e703aeb319b6f17b6b8903c35a8fa6ca4a22",
		"37d6e6453bc0cbc4417b2effe056e062b78340a1c74a36890ecb3130158fcf72",
		"b4a16c241b5a16e9e005a3a219b4d69020a5f47c6cc25cdc42ee2e8e2930b373",
		"7390ff0ff584d607f3150f8df3833e7b64617f55763393f330f7b47a878b9c32",
		"a5698b043f3358c009999809c6d400cad9dc48eb816aa338bb4007b14246173a",
		"73a1d11717cb144713d5c87efb284a71e2e3dbf88d37bfe3a9cb0c562030646e":
		body, files := loadRecommendedSeed(paicoDesignSeedSlug)
		return a.saveRecommended(ctx, t, key, input{"content": mustJSON(body)}, files, "", "", false)
	}
	return nil
}

type builtinSpec struct {
	name, description string
	roles             []string
	mountable         bool
}

var builtinSkills = []builtinSpec{
	{"device-onboarding", "新设备发现与接入引导", []string{"secretary"}, true},
	{"development", "研发需求、设计与验证", []string{"developer"}, false},
	{"design", "设计需求与可用性检查", []string{"design"}, false},
	{"product", "产品目标与需求拆解", []string{"product"}, false},
	{"quality-assurance", "测试计划与验收", []string{"qa"}, false},
	{"operations", "运行维护与变更记录", []string{"ops"}, false},
	{"growth", "增长目标与实验复盘", []string{"growth"}, false},
	{"user-onboarding", "新用户上手引导", []string{"secretary"}, true},
}

var builtinEnglish = map[string]string{
	"device-onboarding": "Set up a new device",
	"development":       "Engineering requirements, design and validation",
	"design":            "Design requirements and usability reviews",
	"product":           "Product goals and requirements",
	"quality-assurance": "Test plans and acceptance",
	"operations":        "Operations and change records",
	"growth":            "Growth goals and experiment reviews",
	"user-onboarding":   "Get started with PaiCo",
}

func inferRole(s string) string {
	s = strings.ToLower(s)
	for _, r := range []struct {
		role  string
		words []string
	}{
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

const personalPaiSkills = `user_id=$1 AND NOT builtin AND deleted_at IS NULL AND scope IN ('bot','both')`

func mountPersonalSkills(ctx context.Context, t *sql.Tx, user, bot, role, description string) {
	exec(ctx, t, `INSERT INTO bot_skills(user_id,bot_id,skill_id) SELECT user_id,$2,id FROM skills WHERE `+personalPaiSkills+` AND ($3=ANY(recommended_roles) OR 'general'=ANY(recommended_roles) OR EXISTS(SELECT 1 FROM unnest(tags) tag WHERE strpos(lower($4),lower(tag))>0)) ON CONFLICT DO NOTHING`, user, bot, role, description)
}
func (a *app) initBuiltin(ctx context.Context, t *sql.Tx, user string) {
	a.syncBuiltinTemplates(ctx, t, user, userLanguage(ctx, t, user), false)
}

// Preferences can publish a packaged translation but never change assignments,
// restore removed skills or modify a user's personal copies.
func (a *app) syncBuiltinTemplates(ctx context.Context, t *sql.Tx, user, lang string, languageOnly bool) {
	root := packagedSkillsDir()
	for _, spec := range builtinSkills {
		key := digest(user + ":" + spec.name)[:32]
		if languageOnly && !exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND builtin AND deleted_at IS NULL", user, key) {
			continue
		}
		path := filepath.Join(root, spec.name, localized(lang, "SKILL.md", "SKILL.en.md"))
		body, err := os.ReadFile(path)
		must(err)
		if languageOnly || exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2", user, key) {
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
			exec(ctx, t, "UPDATE skills SET builtin=true,scope='bot',deleted_at=NULL,builtin_mountable=$3 WHERE user_id=$1 AND id=$2 AND (NOT builtin OR scope<>'bot' OR deleted_at IS NOT NULL OR builtin_mountable IS DISTINCT FROM $3)", user, key, spec.mountable)
			continue
		}
		exec(ctx, t, "INSERT INTO skills(user_id,id,name,description,scope,builtin,recommended_roles,builtin_mountable) VALUES($1,$2,$3,$4,'bot',true,$5,$6)", user, key, spec.name, localized(lang, spec.description, builtinEnglish[spec.name]), pq.Array(spec.roles), spec.mountable)
		exec(ctx, t, "INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content) VALUES($1,$2,1,$3,'manual',$4)", user, key, digest(string(body)), string(body))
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
