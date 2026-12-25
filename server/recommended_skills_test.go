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
		{"engineering-arch", "developer", "工程架构", "Engineering Architecture", "Architecture Review Development"},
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
					version := "2.0.2"
					if s.Slug == "engineering-arch" {
						version = "1.0.1"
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
	for slug, oldHash := range map[string]string{
		"engineering-arch": "1674b4a62c63a9b4fc51a054e165a7180e1499277b2f2df677c35851976d5e3d",
		"engineering-test": "1c931decfbaa9a13234e9e6d61c415ff162bf1d35bcaec487d7f8377e5d1c90e",
		"engineering-ops":  "f5d5290790b4cff3d4eb8de816a4be1f3ebf312519f2665284ac7954c53b789c",
	} {
		var key string
		must(a.db.QueryRow("SELECT id FROM recommended_skills WHERE slug=$1", slug).Scan(&key))
		copyID := platformObject(t, callPlatform(t, a, "POST", "/api/v1/recommended-skills/"+key+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
		// Restore the previous release's manifest, including reference-only edits.
		_, current := loadRecommendedSeed(slug)
		refs := skillFileManifest(current)
		for i, r := range refs {
			switch r.Path {
			case "assets/review-1pager.md":
				refs[i].Size, refs[i].Hash = 1718, "92954834d89257f6ed22ac6c5ec20eaaacf6f42991e2567064c3794850bc2b9d"
			case "scripts/validate_arch.py":
				refs[i].Size, refs[i].Hash = 10751, "53e3f4183929a04bc80b07a60677b7fd9968582a10c6f74840ccf28c33b8d0b2"
			case "assets/OPS.md":
				refs[i].Size, refs[i].Hash = 5920, "9696f83a853f112a18830c064f235090215003f665f85356f2867b3205e34ca6"
			case "assets/environment.md":
				refs[i].Size, refs[i].Hash = 2611, "6c9a742d48fb9f59ce888cec916f4106b0f57370ee3077c352ae162dde8aafd9"
			case "assets/runbook.md":
				refs[i].Size, refs[i].Hash = 2306, "16c7b9171592647ad2401b01454097570b3c486f050147b3c729a5b1f57d129f"
			case "assets/shared-standards.md":
				refs[i].Size, refs[i].Hash = 3792, "61cc471bdd4719d381c3e7691b9e68b6ce2ac33f704f56fd90287819e7acc982"
			case "scripts/validate_ops.py":
				refs[i].Size, refs[i].Hash = 14634, "4e588838924a1183065974bb8b4921e2fb8e35dc0686fdc67a0ecc884cb38fcc"
			}
		}
		exec(ctx, a.db, `UPDATE recommended_skills SET content_hash=$2,references_manifest=$3,name='custom',enabled=false WHERE id=$1`, key, oldHash, string(mustJSON(refs)))
		a.initRecommendedSkills(ctx)
		body, _ := loadRecommendedSeed(slug)
		if !exists(ctx, a.db, `SELECT FROM recommended_skills WHERE id=$1 AND content_hash=$2 AND NOT enabled AND name='custom'`, key, digest(body)) {
			t.Fatal("missed upgrade", slug)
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
