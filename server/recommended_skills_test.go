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
)

func TestRecommendedSkillSeeds(t *testing.T) {
	seeds := []struct {
		slug, role, zh, en, tags string
	}{
		{"paico-design", "design", "PaiCo设计风格", "PaiCo Design Style", "Design UI General"},
		{"okf-generate", "developer", "OKF 文档生成", "Write OKF docs", "Docs Development General"},
		{"okf-consume", "general", "OKF 文档消费", "Read OKF docs", "Docs General"},
		{"okf-audit", "developer", "OKF 文档审查", "Audit OKF docs", "Docs Review Development"},
		{"engineering-ops", "ops", "工程运维", "Engineering Operations", "Ops Deployment Development"},
		{"engineering-test", "qa", "工程测试", "Engineering Testing", "Testing Quality Development"},
		{"video-shotcraft", "design", "产品宣传视频制作（Video Shotcraft）", "Video Shotcraft", "Video Marketing Design"},
	}
	private := regexp.MustCompile(`(?i)/Users/|/home/|/tmp/|/var/folders/|[a-z]:\\Users\\|-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[a-z0-9]{30,}|sk-[a-z0-9_-]{30,}`)
	for _, locale := range []string{"zh-CN", "en-US"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("PAICO_DEFAULT_LOCALE", locale)
			a := platformTestApp(t)
			ctx := context.Background()
			a.initRecommendedSkills(ctx)
			var got []recommendedSkill
			must(json.Unmarshal(many(ctx, a.db, "SELECT "+recommendedColumns+",r.content FROM recommended_skills r WHERE r.enabled AND r.source_type='builtin_seed' ORDER BY r.sort_order"), &got))
			if len(got) != len(seeds) {
				t.Fatalf("got %d seeds, want %d", len(got), len(seeds))
			}
			for i, want := range seeds {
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

func TestRetiredRecommendedSkills(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	const base = "/api/v1/"
	for _, slug := range []string{"ui-auto-test", "flow-closure-audit"} {
		create := func() string {
			row := platformObject(t, callPlatform(t, a, "POST", base+"admin/recommended-skills", "", `{"slug":"`+slug+`","content":"# Original","files":[{"path":"references/old.md","content":"original"}]}`, true, 201))
			return row["id"].(string)
		}
		key := create()
		exec(ctx, a.db, "UPDATE recommended_skills SET source_type='builtin_seed',source_ref=slug WHERE id=$1", key)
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
