package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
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
	{"eng-shape", "product", "需求定界", "Shape Requirements", "Requirements Product Development"},
	{"eng-verify", "qa", "独立验真", "Independent Verification", "Testing Quality Development"},
	{"eng-evolve", "developer", "工程初始化与精简", "Project Setup and Simplification", "Engineering Maintenance Development"},
	{"video-shotcraft", "design", "产品宣传视频制作（Video Shotcraft）", "Video Shotcraft", "Video Marketing Design"},
}

func TestRecommendedSkillRoots(t *testing.T) {
	t.Setenv("SKIFF_SKILLS_DIR", "")
	repo := t.TempDir()
	server := filepath.Join(repo, "server")
	root := filepath.Join(server, "assets", "skills")
	seed := filepath.Join(root, "recommended-seeds", "fixture")
	must(os.MkdirAll(seed, 0700))
	must(os.WriteFile(filepath.Join(seed, "SKILL.md"), []byte("fixture"), 0600))
	check := func(cwd string) {
		t.Helper()
		t.Chdir(cwd)
		if body, _ := loadRecommendedSeed("fixture"); body != "fixture" {
			t.Fatal("unexpected packaged skill")
		}
	}
	check(repo)
	check(server)
	t.Setenv("SKIFF_SKILLS_DIR", root)
	check(t.TempDir())
}

func TestRecommendedEngineeringPackages(t *testing.T) {
	private := regexp.MustCompile(`(?i)/Users/|/home/|/tmp/|/var/folders/|[a-z]:\\Users\\|-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[a-z0-9]{30,}|sk-[a-z0-9_-]{30,}`)
	for _, seed := range expectedRecommendedSeeds {
		body, files := loadRecommendedSeed(seed.slug)
		skillFileManifest(files)
		files["SKILL.md"] = []byte(body)
		for path, data := range files {
			if private.Match(data) {
				t.Errorf("possible local path or secret: %s/%s", seed.slug, path)
			}
		}
		if !strings.HasPrefix(seed.slug, "eng-") {
			continue
		}
		if !strings.Contains(body, "name: "+seed.slug+"\n") || !strings.Contains(body, `version: "1.0.0"`) || len(files["agents/openai.yaml"]) == 0 {
			t.Error("wrong package metadata", seed.slug)
		}
		for _, link := range regexp.MustCompile(`\]\(((?:templates|scripts)/[^)]+)\)`).FindAllStringSubmatch(body, -1) {
			if len(files[link[1]]) == 0 {
				t.Errorf("%s: missing %s", seed.slug, link[1])
			}
		}
	}
}

func TestRecommendedSkillSeeds(t *testing.T) {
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
			}
		})
	}
}

func TestRecommendedEngineeringUpgrade(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.initRecommendedSkills(ctx)
	historical := map[string][]string{
		"engineering-arch": {"1674b4a62c63a9b4fc51a054e165a7180e1499277b2f2df677c35851976d5e3d", "c9120e92f8ff12d98a3662f0321d45b56e9a87d71d2c3ead59c294246a3883e5", "ad5e0fb647961bb06bac6acb80c65da4266e53efb9aa66f66a3cd875f2195793"},
		"engineering-test": {"1c931decfbaa9a13234e9e6d61c415ff162bf1d35bcaec487d7f8377e5d1c90e", "8cc1b279017cb7ad18f82e69eab881f1108d4b540b4d850395a029b137ca0c17"},
	}
	// Last published manifests, without retaining a second set of retired packages.
	for _, pkg := range []struct {
		slug, hash string
		refs       []protocol.SkillReference
	}{
		{"engineering-arch", "e59141fb6acae138ac41ff365a5ea190127f7ae8f7f5d4870aa46c16f37b0cba", []protocol.SkillReference{
			{Path: "agents/openai.yaml", Size: 304, Hash: "500f55afe390ff3e609dc05f6a9788e84beeb2ccac02277e39981b5bfeec0dde"},
			{Path: "assets/AGENTS.md", Size: 315, Hash: "be840e07be11ddbf91e2267fc9e4c47617865dbcb1a61cc3e34d7ebec9c1168a"},
			{Path: "assets/ARCHITECTURE.md", Size: 1351, Hash: "520ea94fade0bfa768055e6c4a768e001cf0f842bc0968ce623f8b6c3c167304"},
			{Path: "assets/lesson-entry.md", Size: 524, Hash: "8af7d1b843c34b621a65332059d0a27fa7ee1507b016899b8ae90fb68116d014"},
			{Path: "assets/review-1pager.md", Size: 564, Hash: "f59a4265ff512964981ccd0f421d45acde5d88d01de343975844a62233ea713c"},
			{Path: "scripts/validate_arch.py", Size: 19258, Hash: "92714b65bf555d9a0d3d7744d28f8c59cc3d0df6aca001987b32189ee1107282"},
		}},
		{"engineering-test", "f84b2fb3388850de981e32dee856d5e1bcf51f90957e0afb9ebcd7b61fe0ca49", []protocol.SkillReference{
			{Path: "agents/openai.yaml", Size: 302, Hash: "f0752ac98f69bbf0364a96842c37338616102f10175c22b6f61e317c00d778e1"},
			{Path: "assets/TESTING.md", Size: 5314, Hash: "cda2a83e405e128dafdd525900341b0154fdf3d34094b1d0a32087916de0d0cb"},
			{Path: "assets/client-checklist.md", Size: 496, Hash: "e3133de26d5cab53044c9622ecd0b7159277a13a000598d820e90f92c4df3a13"},
			{Path: "assets/environment-checklist.md", Size: 792, Hash: "cccb015616e417069b0bdc191fe3bfd38f1185f1c4919619959977b1ea03f746"},
			{Path: "assets/module-checklist.md", Size: 1153, Hash: "846d498750d46c10e654a32fb2a92c32ad00776ee611acee81ba53973bbd1adf"},
			{Path: "assets/module-index.md", Size: 1937, Hash: "214ecf11ca565b7afa9d042d5ddd7704773f947c7c27e88fdaf391c83cda4b86"},
			{Path: "assets/shared-environment.md", Size: 2298, Hash: "cd1ecafad26e55ab2b69e405b16919482e39bef842bc3f0843b81a002ea1127b"},
			{Path: "assets/tests-index.md", Size: 1290, Hash: "caa22b7beb24ecd0df9e8b1e47174994b1ccd8ca8a813f1125f48363dce44ba1"},
			{Path: "scripts/runs.py", Size: 6155, Hash: "caead987c0e56b9305204a7be96be09be467b2bb122c97bd09fd239888bb2cba"},
			{Path: "scripts/validate_tests.py", Size: 12935, Hash: "c72c90550b15ab7113c99b1d3f2ac693a2cd967df53f6ed4c5c8f65940befb97"},
		}},
	} {
		slug := pkg.slug
		refs := pkg.refs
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
		for i, hash := range historical[slug] {
			previous := append([]protocol.SkillReference(nil), refs...)
			if slug == "engineering-arch" && i == 0 {
				previous[4].Size, previous[4].Hash = 1718, "92954834d89257f6ed22ac6c5ec20eaaacf6f42991e2567064c3794850bc2b9d"
				previous[5].Size, previous[5].Hash = 10751, "53e3f4183929a04bc80b07a60677b7fd9968582a10c6f74840ccf28c33b8d0b2"
			}
			if !slices.Contains(retiredEngineeringSeeds[slug], digest(hash+string(mustJSON(previous)))) {
				t.Fatal("unknown historical release", slug, hash)
			}
		}
		key := platformObject(t, callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills", "", `{"slug":"`+slug+`","content":"# Original","files":[{"path":"references/old.md","content":"original"}]}`, true, 201))["id"].(string)
		a.initRecommendedSkills(ctx) // A manual entry with the same slug must survive.
		copyID := platformObject(t, callPlatform(t, a, "POST", "/api/v1/recommended-skills/"+key+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
		exec(ctx, a.db, `UPDATE recommended_skills SET source_type='builtin_seed',source_ref=slug,content_hash=$2 WHERE id=$1`, key, pkg.hash)
		a.initRecommendedSkills(ctx)
		if !exists(ctx, a.db, "SELECT FROM recommended_skills WHERE id=$1", key) {
			t.Fatal("removed reference-only edit", slug)
		}
		exec(ctx, a.db, `UPDATE recommended_skills SET content_hash=$2,references_manifest=$3 WHERE id=$1`, key, digest("# Original"), string(mustJSON(pkg.refs)))
		a.initRecommendedSkills(ctx)
		if !exists(ctx, a.db, "SELECT FROM recommended_skills WHERE id=$1", key) {
			t.Fatal("removed body-only edit", slug)
		}
		exec(ctx, a.db, "UPDATE recommended_skills SET content_hash=$2 WHERE id=$1", key, pkg.hash)
		a.initRecommendedSkills(ctx)
		if exists(ctx, a.db, "SELECT FROM recommended_skills WHERE id=$1", key) {
			t.Fatal("retained unmodified package", slug)
		}
		if !exists(ctx, a.db, `SELECT FROM skill_versions WHERE skill_id=$1 HAVING count(*)=1 AND bool_and(content='# Original')`, copyID) {
			t.Fatal("lost personal copy", slug)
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
