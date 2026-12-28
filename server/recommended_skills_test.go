package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

var expectedRecommendedSeeds = [...]struct {
	slug, role, zh, en, tags string
}{
	{"paico-design", "design", "PaiCo设计风格", "PaiCo Design Style", "Design UI General"},
	{"okf-generate", "developer", "OKF 文档生成", "Write OKF docs", "Docs Development General"},
	{"okf-consume", "general", "OKF 文档消费", "Read OKF docs", "Docs General"},
	{"okf-audit", "developer", "OKF 文档审查", "Audit OKF docs", "Docs Review Development"},
	{"engineering-arch", "developer", "工程架构", "Engineering Architecture", "Architecture Review Development"},
	{"engineering-test", "qa", "工程测试", "Engineering Testing", "Testing Quality Development"},
	{"video-shotcraft", "design", "产品宣传视频制作（Video Shotcraft）", "Video Shotcraft", "Video Marketing Design"},
}

func TestRecommendedSkillSeeds(t *testing.T) {
	private := regexp.MustCompile(`(?i)/Users/|/home/|/tmp/|/var/folders/|[a-z]:\\Users\\|-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[a-z0-9]{30,}|sk-[a-z0-9_-]{30,}`)
	for _, locale := range []string{"zh-CN", "en-US"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("PAICO_DEFAULT_LOCALE", locale)
			a := platformTestApp(t)
			ctx := context.Background()
			a.initRecommendedSkills(ctx)
			var got []recommendedSkill
			must(json.Unmarshal(many(ctx, a.db, "SELECT "+recommendedColumns+",r.content FROM recommended_skills r WHERE r.enabled AND r.source_type='builtin_seed' ORDER BY r.sort_order"), &got))
			if len(got) != len(expectedRecommendedSeeds) {
				t.Fatalf("got %d seeds, want %d", len(got), len(expectedRecommendedSeeds))
			}
			for i, want := range expectedRecommendedSeeds {
				s := got[i]
				name := want.zh
				if locale == "en-US" {
					name = want.en
					if strings.Join(s.Tags, " ") != want.tags {
						t.Errorf("%s: tags %q", want.slug, s.Tags)
					}
				}
				if s.Slug != want.slug || s.Name != name || s.Description == "" || strings.Join(s.Roles, " ") != want.role {
					t.Errorf("unexpected metadata for %s: %s %s %v", want.slug, s.Slug, s.Name, s.Roles)
					continue
				}
				body, files := loadRecommendedSeed(s.Slug)
				if s.Content != body || !reflect.DeepEqual(s.References, skillFileManifest(files)) {
					t.Errorf("%s: installed seed differs from package", s.Slug)
				}
				readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", s.ID, "files"), s.References)
				files["SKILL.md"] = []byte(body)
				for path, data := range files {
					if private.Match(data) {
						t.Errorf("possible local path or secret: %s/%s", s.Slug, path)
					}
				}
				if strings.HasPrefix(s.Slug, "engineering-") {
					version := "2.0.2"
					if s.Slug == "engineering-arch" {
						version = "1.2.0"
					}
					if !strings.Contains(body, `version: "`+version+`"`) {
						t.Fatal("wrong package version", s.Slug)
					}
					if len(files["agents/openai.yaml"]) == 0 {
						t.Errorf("%s: missing agent metadata", s.Slug)
					}
					for _, link := range regexp.MustCompile(`\]\(((?:assets|scripts)/[^)]+)\)`).FindAllStringSubmatch(body, -1) {
						if len(files[link[1]]) == 0 {
							t.Errorf("%s: missing %s", s.Slug, link[1])
						}
					}
				}
			}
		})
	}
}

func TestRecommendedEngineeringUpgrade(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.initRecommendedSkills(ctx)
	a.testOwner(t, "platform-owner")
	for slug, hashes := range map[string][]string{
		"engineering-arch": {"1674b4a62c63a9b4fc51a054e165a7180e1499277b2f2df677c35851976d5e3d", "c9120e92f8ff12d98a3662f0321d45b56e9a87d71d2c3ead59c294246a3883e5", "ad5e0fb647961bb06bac6acb80c65da4266e53efb9aa66f66a3cd875f2195793"},
		"engineering-test": {"1c931decfbaa9a13234e9e6d61c415ff162bf1d35bcaec487d7f8377e5d1c90e", "8cc1b279017cb7ad18f82e69eab881f1108d4b540b4d850395a029b137ca0c17"},
	} {
		var key string
		must(a.db.QueryRow("SELECT id FROM recommended_skills WHERE slug=$1", slug).Scan(&key))
		copyID := platformObject(t, callPlatform(t, a, "POST", "/api/v1/recommended-skills/"+key+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
		body, current := loadRecommendedSeed(slug)
		refs := skillFileManifest(current)
		if slug == "engineering-arch" {
			// Both 1.0.1 handbook revisions shipped the same reference files.
			refs = []protocol.SkillReference{
				{Path: "agents/openai.yaml", Size: 331, Hash: "e6373ca5ab1c65eb7cda15e1d0431b89a821668316d64992711e9d028859559c"},
				{Path: "assets/AGENTS.md", Size: 294, Hash: "33ed9a6ffb57a379f6cd614d047f01e6704c3e34503450c93a9cbe1b6ed70625"},
				{Path: "assets/ARCHITECTURE.md", Size: 4091, Hash: "7347c9db342c75832a8acb36f7260153d2cbebf4e2d34bb3e8031c5372a61814"},
				{Path: "assets/lesson-entry.md", Size: 877, Hash: "a5ed7096de4ac77f53b078ae20e94ece72c589c5b004ed33b96341609b5f40f8"},
				{Path: "assets/review-1pager.md", Size: 1528, Hash: "bd9efa400f92dc36d7571dbcf95f240787c908fb2c6569bb4173f9cfaa395119"},
				{Path: "scripts/validate_arch.py", Size: 10833, Hash: "18b706b8157b482d0b41feac4c553d8cca5933fd2c2c1cdd708aa18e2f003538"},
			}
		}
		for i, hash := range hashes {
			previous := append([]protocol.SkillReference(nil), refs...)
			if slug == "engineering-arch" && i == 0 {
				previous[4].Size, previous[4].Hash = 1718, "92954834d89257f6ed22ac6c5ec20eaaacf6f42991e2567064c3794850bc2b9d"
				previous[5].Size, previous[5].Hash = 10751, "53e3f4183929a04bc80b07a60677b7fd9968582a10c6f74840ccf28c33b8d0b2"
			}
			exec(ctx, a.db, `UPDATE recommended_skills SET content_hash=$2,references_manifest=$3,name='custom',enabled=false WHERE id=$1`, key, hash, string(mustJSON(previous)))
			a.initRecommendedSkills(ctx)
			if !exists(ctx, a.db, `SELECT FROM recommended_skills WHERE id=$1 AND content_hash=$2 AND references_manifest=$3::jsonb AND NOT enabled AND name='custom'`, key, digest(body), string(mustJSON(skillFileManifest(current)))) {
				t.Fatal("missed upgrade", slug, hash)
			}
		}
		exec(ctx, a.db, `UPDATE recommended_skills SET content_hash=$2,content='custom body' WHERE id=$1`, key, digest("custom body"))
		a.initRecommendedSkills(ctx)
		if !exists(ctx, a.db, `SELECT FROM recommended_skills WHERE id=$1 AND content='custom body'`, key) || !exists(ctx, a.db, `SELECT FROM skill_versions WHERE skill_id=$1 HAVING count(*)=1 AND bool_and(content=$2)`, copyID, body) {
			t.Fatal("overwrote custom or personal package")
		}
	}
}
func TestRetiredRecommendedSkills(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	const base = "/api/v1/"
	for _, slug := range []string{"ui-auto-test", "flow-closure-audit", "engineering-ops"} {
		create := func() string {
			row := platformObject(t, callPlatform(t, a, "POST", base+"admin/recommended-skills", "", `{"slug":"`+slug+`","content":"# Original","files":[{"path":"references/old.md","content":"original"}]}`, true, 201))
			return row["id"].(string)
		}
		key := create()
		exec(ctx, a.db, "UPDATE recommended_skills SET source_type='builtin_seed',source_ref=slug WHERE id=$1", key)
		if slug == retiredOpsSeedSlug {
			// An administrator's rewrite can still be marked builtin_seed.
			a.initRecommendedSkills(ctx)
			if !exists(ctx, a.db, "SELECT FROM recommended_skills WHERE id=$1 AND content='# Original'", key) {
				t.Fatal("removed administrator edit")
			}
			continue
		}
		copyID := platformObject(t, callPlatform(t, a, "POST", base+"recommended-skills/"+key+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
		a.initRecommendedSkills(ctx)
		if exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1", key) || !exists(ctx, a.db, "SELECT 1 FROM skills WHERE id=$1 AND recommended_skill_id IS NULL AND deleted_at IS NULL", copyID) {
			t.Fatalf("%s: expected only the installed copy to remain", slug)
		}
		if _, err := os.Stat(filepath.Join(a.root, "_platform", "recommended-skills", key)); !os.IsNotExist(err) {
			t.Fatalf("%s: platform package not removed", slug)
		}
		ref := platformObject(t, callPlatform(t, a, "GET", base+"skills/"+copyID+"/references?path=references/old.md", "readSkillReference", "", false, 200))
		if ref["content"] != "original" {
			t.Fatal("lost installed reference")
		}
		manual := create()
		a.initRecommendedSkills(ctx)
		callPlatform(t, a, "GET", base+"admin/recommended-skills/"+manual, "", "", true, 200)
	}
}
