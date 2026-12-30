package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func platformTestApp(t *testing.T) *app {
	t.Helper()
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL")
	}
	admin, err := sql.Open("postgres", dsn)
	must(err)
	schema := "platform_test_" + id()
	exec(context.Background(), admin, "CREATE SCHEMA "+schema)
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	t.Cleanup(func() { db.Close(); _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); admin.Close() })
	must(migrate(db))
	avatars := newAvatarStore()
	avatars.catalog = testAvatarCatalog(t)
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", gatewayIP: "192.0.2.1", sourceSecret: strings.Repeat("r", 32), avatars: avatars, nodes: map[string]*nodeConn{}, calls: map[string]callContext{}}
	return a
}

func callPlatform(t *testing.T, a *app, method, path, op, body string, admin bool, status int) *httptest.ResponseRecorder {
	t.Helper()
	return callPlatformAs(t, a, "platform-owner", method, path, op, body, admin, status)
}

func callPlatformAs(t *testing.T, a *app, subject, method, path, op, body string, admin bool, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = a.gatewayIP + ":1234"
	r.Header.Set("X-Gateway-Authenticated", "true")
	if admin {
		r.Header.Set("X-User-Is-Admin", "true")
	} else {
		r.Header.Set("X-Gateway-Service", "skiff")
		r.Header.Set("X-Gateway-Operation-ID", op)
		r.Header.Set("X-Gateway-Context-Version", "1")
		r.Header.Set("X-Gateway-Principal-Type", "user")
		r.Header.Set("X-Gateway-Issuer", a.issuer)
		r.Header.Set("X-User-Subject", subject)
		r.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Hour).Format(time.RFC3339Nano))
	}
	w := httptest.NewRecorder()
	a.toolTestHandler().ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s expected %d got %d: %s", method, path, status, w.Code, w.Body.String())
	}
	return w
}
func platformObject(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return v
}
func platformArray(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	var v []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return v
}

func TestVideoShotcraftRecommendedPackage(t *testing.T) {
	const slug = "video-shotcraft"
	pkg := os.DirFS(filepath.Join(packagedSkillsDir(), "recommended-seeds", slug))
	var total int
	var body string
	files := map[string][]byte{}
	must(fs.WalkDir(pkg, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() || (path != "SKILL.md" && (!strings.HasPrefix(path, "references/") || !skillRelativePath(path))) {
			t.Fatalf("unexpected seed file: %s", path)
		}
		content, err := fs.ReadFile(pkg, path)
		if err != nil {
			return err
		}
		if len(content) == 0 || len(content) > maxSkill || !utf8.Valid(content) || bytes.ContainsRune(content, 0) {
			t.Fatalf("invalid seed text: %s", path)
		}
		total += len(content)
		if path == "SKILL.md" {
			body = string(content)
		} else {
			files[path] = content
		}
		return nil
	}))
	for _, name := range []string{"LICENSE-APACHE-2.0.txt", "pipeline.md", "guided-free-creation.md", "sound-design.md", "sfx-sourcing.md", "music-beat-sync.md", "aesthetic-rules.md", "final-review.md"} {
		if _, ok := files["references/"+name]; !ok {
			t.Errorf("missing reference: %s", name)
		}
	}
	if body == "" || len(files)+1 > maxSkillFiles || total > maxSkillPackage {
		t.Fatal("missing SKILL.md or package exceeds limits")
	}

	t.Run("install and mount", func(t *testing.T) {
		a := platformTestApp(t)
		ctx := context.Background()
		a.initRecommendedSkills(ctx)
		call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
			t.Helper()
			return callPlatform(t, a, method, "/api/v1"+path, op, body, false, status)
		}
		result := platformArray(t, call("GET", "/recommended-skills?query="+slug, "listRecommendedSkills", "", 200))
		if len(result) != 1 || result[0]["slug"] != slug || result[0]["installed"] != false || result[0]["reference_count"] != float64(len(files)) {
			t.Fatalf("unexpected catalogue results: %v", result)
		}
		installPath := "/recommended-skills/" + result[0]["id"].(string) + "/install"
		skill := platformObject(t, call("POST", installPath, "installRecommendedSkill", "", 201))["id"].(string)
		if again := platformObject(t, call("POST", installPath, "installRecommendedSkill", "", 200))["id"]; again != skill {
			t.Fatal("second install did not reuse the existing copy")
		}
		version := platformObject(t, call("GET", "/skills/"+skill+"/versions/1", "getSkillVersion", "", 200))
		if version["content"] != body || version["source_ref"] != "recommended:"+slug {
			t.Fatal("copied SKILL.md or source does not match")
		}
		for path, want := range files {
			ref := platformObject(t, call("GET", "/skills/"+skill+"/references?path="+url.QueryEscape(path), "readSkillReference", "", 200))
			if ref["content"] != string(want) || ref["binary"] != false {
				t.Errorf("copied reference does not match: %s", path)
			}
		}
		user := a.testOwner(t, "platform-owner")
		var bot string
		must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
		call("POST", "/bots/"+bot+"/skills", "mountSkill", fmt.Sprintf(`{"skill_id":%q}`, skill), 204)
		for _, mounted := range platformArray(t, call("GET", "/bots/"+bot+"/skills", "listBotSkills", "", 200)) {
			if mounted["id"] == skill {
				return
			}
		}
		t.Fatal("copied skill is not mounted")
	})
}

func TestPaicoDesignRecommendedPackage(t *testing.T) {
	body, files := loadRecommendedSeed(paicoDesignSeedSlug)
	if !strings.HasPrefix(body, "---\nname: "+paicoDesignSeedSlug+"\n") || !strings.Contains(body, "\n# PaiCo设计风格\n") || !strings.Contains(body, `version: "2.3.0"`) {
		t.Fatal("unexpected design slug or title")
	}
	if strings.Contains(body, "resources.canvas") || !strings.Contains(body, "resources.artifact") || !strings.Contains(body, "resources.files") {
		t.Fatal("design package must use the two available result tools")
	}
	if len(skillFileManifest(files)) != 4 {
		t.Fatal("expected four design references")
	}
	for _, name := range []string{"DESIGN", "cross-platform-craft", "visual-craft", "workspace-patterns"} {
		if len(files["references/"+name+".md"]) == 0 {
			t.Errorf("missing design reference %s", name)
		}
	}
}

func TestPaicoDesignSeedUpgrade(t *testing.T) {
	ctx := context.Background()
	createPrevious := func(a *app, fields input, files map[string][]byte) string {
		key := id()
		fields["slug"] = mustJSON(previousDesignSeedSlug)
		var cleanup func()
		tx(ctx, a.db, func(tr *sql.Tx) {
			exec(ctx, tr, "INSERT INTO platform_settings(key,value) VALUES('recommended_skill_seed:'||$1,'true')", previousDesignSeedSlug)
			cleanup = a.saveRecommended(ctx, tr, key, fields, files, "builtin_seed", previousDesignSeedSlug, true)
		})
		cleanup()
		return key
	}
	t.Run("refresh stock package and keep personal copy", func(t *testing.T) {
		a := platformTestApp(t)
		const originalName, original = "派派协作设计规范", "# Original personal version"
		key := createPrevious(a, input{"name": mustJSON(originalName), "content": mustJSON(original)}, nil)
		const installPath = "/api/v1/recommended-skills/"
		copyID := platformObject(t, callPlatform(t, a, "POST", installPath+key+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
		// The previous release's stored fingerprint identifies the pristine catalog package.
		const oldHash = "ef206c83e6fba367bd1abc33e1f9df80ec73fd09574f5000deda0a27a33698eb"
		manifest := []protocol.SkillReference{
			{Path: "references/DESIGN.md", Size: 24354, Hash: "30bd30e72c48a16e4bdbd010f2d1c85fab657c6fae3cc85389399aab10f9cb5f"},
			{Path: "references/cross-platform-craft.md", Size: 14738, Hash: "f3d27e6e7537d5995a7335171774da9bc7fe4c88153e3f0b4f7a057f4d498449"},
		}
		exec(ctx, a.db, "UPDATE recommended_skills SET content_hash=$2,references_manifest=$3 WHERE id=$1", key, oldHash, string(mustJSON(manifest)))
		a.initRecommendedSkills(ctx)
		a.initRecommendedSkills(ctx)
		body, files := loadRecommendedSeed(paicoDesignSeedSlug)
		got := platformObject(t, callPlatform(t, a, "GET", installPath+key, "getRecommendedSkill", "", false, 200))
		if got["slug"] != paicoDesignSeedSlug || got["content"] != body || got["content_hash"] != digest(body) || got["installed_skill_id"] != copyID || got["reference_count"] != float64(4) {
			t.Fatal("upgrade did not refresh the existing catalog entry and retain its installed copy")
		}
		var packaged recommendedSkill
		must(json.Unmarshal(mustJSON(got), &packaged))
		stored := readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", key, "files"), packaged.References)
		for name, want := range files {
			if !bytes.Equal(stored[name], want) {
				t.Errorf("reference differs after upgrade: %s", name)
			}
		}
		copied := platformObject(t, callPlatform(t, a, "POST", installPath+key+"/install", "installRecommendedSkill", "", false, 200))
		version := platformObject(t, callPlatform(t, a, "GET", "/api/v1/skills/"+copyID+"/versions/1", "getSkillVersion", "", false, 200))
		if copied["id"] != copyID || copied["name"] != originalName || version["content"] != original || version["source_ref"] != "recommended:"+previousDesignSeedSlug {
			t.Fatal("upgrade changed the existing personal copy")
		}
	})
	t.Run("keep administrator edits and disabled state", func(t *testing.T) {
		a := platformTestApp(t)
		key := createPrevious(a, input{"name": mustJSON("Custom design"), "description": mustJSON("Custom description"), "content": mustJSON("# Custom"), "enabled": mustJSON(false)}, map[string][]byte{"references/custom.md": []byte("Custom reference")})
		a.initRecommendedSkills(ctx)
		got := platformObject(t, callPlatform(t, a, "GET", "/api/v1/admin/recommended-skills/"+key, "", "", true, 200))
		if got["slug"] != paicoDesignSeedSlug || got["name"] != "Custom design" || got["description"] != "Custom description" || got["content"] != "# Custom" || got["enabled"] != false || got["reference_count"] != float64(1) {
			t.Fatal("upgrade changed the administrator's catalog edits")
		}
		ref := got["files"].([]any)[0].(map[string]any)
		if ref["path"] != "references/custom.md" || ref["content"] != "Custom reference" {
			t.Fatal("upgrade changed the administrator's reference")
		}
	})
	t.Run("refresh registered paico stock only", func(t *testing.T) {
		a := platformTestApp(t)
		a.initRecommendedSkills(ctx)
		// Stock 2.1.0 from 704e4afd, including its last reference-only revision.
		const oldHash = "4b13cd693d33a7b35d02bd13e12ef680bcad005ffb7a3eb5a0ccf24d47d3fa69"
		manifest := []protocol.SkillReference{
			{Path: "references/DESIGN.md", Size: 6870, Hash: "3d9226035a0a5592e8c5656c2fa0f99b99cccff35f57ea4e1de2154480f2117e"},
			{Path: "references/cross-platform-craft.md", Size: 5261, Hash: "b7c7c40232001592da0c517d770aa43b9f57f3283f5d95cfd57b5c991b6e00e9"},
			{Path: "references/visual-craft.md", Size: 3770, Hash: "5317e43dff4aeac425e785654bebb0dbb02821d5c79bf73ff301e395faa9c37b"},
			{Path: "references/workspace-patterns.md", Size: 15096, Hash: "97e1ec027657729d6005a0e51ba470cf50c68cc6bca692eba9308a1f0dcea872"},
		}
		var key string
		must(a.db.QueryRow("SELECT id FROM recommended_skills WHERE slug=$1", paicoDesignSeedSlug).Scan(&key))
		reset := func(source, hash string) {
			exec(ctx, a.db, `UPDATE recommended_skills SET name='Custom',enabled=false,source_type=$2,content='previous',content_hash=$3,references_manifest=$4 WHERE id=$1`, key, source, hash, string(mustJSON(manifest)))
			a.initRecommendedSkills(ctx)
		}
		assertPreserved := func(source, hash string) {
			t.Helper()
			reset(source, hash)
			if !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND content='previous' AND references_manifest=$2", key, string(mustJSON(manifest))) {
				t.Fatal("overwrote an administrator edit")
			}
		}
		assertPreserved("manual", oldHash)
		assertPreserved("builtin_seed", digest("previous"))
		stock := manifest[0].Hash
		manifest[0].Hash = digest("edited")
		assertPreserved("builtin_seed", oldHash)
		manifest[0].Hash = stock
		reset("builtin_seed", oldHash)
		a.initRecommendedSkills(ctx)
		body, files := loadRecommendedSeed(paicoDesignSeedSlug)
		refs := skillFileManifest(files)
		if !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND content=$2 AND content_hash=$3 AND references_manifest=$4 AND name='Custom' AND NOT enabled", key, body, digest(body), string(mustJSON(refs))) {
			t.Fatal("registered stock package not refreshed in place")
		}
		readSkillFiles(skillDirectory(a.root, "_platform", "recommended-skills", key, "files"), refs)
		// Stock 2.2.0, the last package to request the separate canvas tool.
		manifest = []protocol.SkillReference{
			{Path: "references/DESIGN.md", Size: 6342, Hash: "70e7d9280909f52c364e824feca1dbf8b6996952045168e24def810e57e32a1d"},
			{Path: "references/cross-platform-craft.md", Size: 5642, Hash: "458350e07b4915be8d7d986fdd2ecdddf4635e4f4d173adeedee25f8c804570c"},
			{Path: "references/visual-craft.md", Size: 3834, Hash: "8e64823ec1d584725331fca91be99f8cd8e51aa5bf445aafb9c5c264231a436d"},
			{Path: "references/workspace-patterns.md", Size: 19271, Hash: "52ff1a341faa40e783307d37abc8d30c20f94913203c98c5e111f379da7856e8"},
		}
		reset("builtin_seed", "3f6f280651b8f9ebbd29e1d2c141171e106e45cb44d7943e054aa7854a7cf63d")
		if !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND content=$2", key, body) {
			t.Fatal("retired canvas instructions survived upgrade")
		}
	})
	t.Run("recognize legacy seed without registration", func(t *testing.T) {
		a := platformTestApp(t)
		key := createPrevious(a, input{"content": mustJSON("# Custom")}, nil)
		exec(ctx, a.db, "DELETE FROM platform_settings WHERE key='recommended_skill_seed:'||$1", previousDesignSeedSlug)
		a.initRecommendedSkills(ctx)
		if !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND slug=$2 AND content='# Custom'", key, paicoDesignSeedSlug) {
			t.Fatal("duplicated an unregistered legacy seed instead of migrating it")
		}
	})
	t.Run("keep deleted seed absent", func(t *testing.T) {
		a := platformTestApp(t)
		exec(ctx, a.db, "INSERT INTO platform_settings(key,value) VALUES('recommended_skill_seed:'||$1,'true')", previousDesignSeedSlug)
		a.initRecommendedSkills(ctx)
		a.initRecommendedSkills(ctx)
		if exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE slug=$1", paicoDesignSeedSlug) {
			t.Fatal("upgrade restored an administrator-deleted seed")
		}
	})
}

func TestPlatformSkillsIsolationAndCopy(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	a.initRecommendedSkills(ctx)
	user := a.testOwner(t, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	bot, builtin := "", ""
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	must(a.db.QueryRow("SELECT id FROM skills WHERE user_id=$1 AND builtin AND name='development'", user).Scan(&builtin))
	exec(ctx, a.db, "INSERT INTO bot_skills VALUES($1,$2,$3)", user, bot, builtin)
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, method, path, op, body, false, status)
	}
	admin := func(method, path, body string, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, method, "/api/v1/admin"+path, "", body, true, status)
	}
	base := "/api/v1"
	library := platformArray(t, call("GET", base+"/skills", "list_skills", "", 200))
	names := map[any]bool{}
	for _, item := range library {
		names[item["name"]] = true
	}
	if len(library) != 2 || !names["device-onboarding"] || !names["user-onboarding"] {
		t.Fatal(library)
	}
	if got := platformArray(t, call("GET", base+"/bots/"+bot+"/skills", "listBotSkills", "", 200)); len(got) != 0 {
		t.Fatal(got)
	}
	for _, check := range []struct{ method, path, op, body string }{
		{"GET", "/skills/" + builtin, "get_skills", ""},
		{"GET", "/skills/" + builtin + "/versions", "listSkillVersions", ""},
		{"GET", "/skills/" + builtin + "/versions/1", "getSkillVersion", ""},
		{"PATCH", "/skills/" + builtin, "update_skills", `{"name":"changed"}`},
		{"DELETE", "/skills/" + builtin, "delete_skills", ""},
		{"POST", "/bots/" + bot + "/skills", "mountSkill", fmt.Sprintf(`{"skill_id":%q}`, builtin)},
		{"DELETE", "/bots/" + bot + "/skills/" + builtin, "unmountSkill", ""},
	} {
		call(check.method, base+check.path, check.op, check.body, 404)
	}
	snapshot := call("GET", base+"/workspace", "workspaceSnapshot", "", 200)
	if strings.Contains(snapshot.Body.String(), builtin) || len(platformObject(t, snapshot)["skills"].([]any)) != len(library) {
		t.Fatal("builtin leaked in snapshot")
	}
	if exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE resource_type='skill' AND resource_id=$1", builtin) {
		t.Fatal("builtin ID leaked to event stream")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", user, bot, builtin) {
		t.Fatal("internal skill not mounted")
	}

	recs := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200))
	const seedCount = len(expectedRecommendedSeeds)
	if len(recs) != seedCount {
		t.Fatalf("seeds=%d want %d", len(recs), seedCount)
	}
	if recs[0]["slug"] != paicoDesignSeedSlug || recs[0]["name"] != "PaiCo设计风格" {
		t.Fatal("recommended design seed must use the PaiCo display name and retain its technical slug")
	}
	seedID := recs[0]["id"].(string)
	deletedID := recs[1]["id"].(string)
	admin("PATCH", "/recommended-skills/"+seedID, `{"name":"管理员更名","enabled":false}`, 200)
	admin("DELETE", "/recommended-skills/"+deletedID, "", 204)
	a.initRecommendedSkills(ctx)
	all := platformArray(t, admin("GET", "/recommended-skills", "", 200))
	if len(all) != seedCount-1 || !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND name='管理员更名' AND NOT enabled", seedID) {
		t.Fatal("seed mutation or deletion overwritten")
	}
	call("GET", base+"/recommended-skills/"+seedID, "getRecommendedSkill", "", 404)
	if got := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200)); len(got) != seedCount-2 {
		t.Fatal(got)
	}

	newSkill := platformObject(t, admin("POST", "/recommended-skills", `{"slug":"fixture","name":"Fixture","content":"# Test","files":[{"path":"references/readme.md","content":"reference text"},{"path":"scripts/sample.bin","content_base64":"AAEC"}]}`, 201))
	recID := newSkill["id"].(string)
	adminDetails := platformObject(t, admin("GET", "/recommended-skills/"+recID, "", 200))
	files := adminDetails["files"].([]any)
	if len(files) != 2 || files[0].(map[string]any)["content"] != "reference text" || files[1].(map[string]any)["content_base64"] != "AAEC" {
		t.Fatal(adminDetails)
	}
	installPath := base + "/recommended-skills/" + recID + "/install"
	installed := platformObject(t, call("POST", installPath, "installRecommendedSkill", `{"name":"My copy"}`, 201))
	skill := installed["id"].(string)
	if installed["reference_count"] != float64(2) || installed["source_type"] != "recommended" || installed["source_ref"] != "recommended:fixture" {
		t.Fatal(installed)
	}
	ownDir := filepath.Join(a.root, user, "skill-files", skill, "1")
	b, err := os.ReadFile(filepath.Join(ownDir, "references", "readme.md"))
	must(err)
	if string(b) != "reference text" {
		t.Fatal("reference not copied")
	}
	if info, err := os.Stat(filepath.Join(ownDir, "references", "readme.md")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe reference permissions", err)
	}
	detail := platformObject(t, call("GET", base+"/recommended-skills/"+recID, "getRecommendedSkill", "", 200))
	if detail["installed"] != true || detail["installed_skill_id"] != skill {
		t.Fatal(detail)
	}
	admin("PATCH", "/recommended-skills/"+recID, `{"content":"# Edited platform","files":[{"path":"references/readme.md","content":"updated"},{"path":"scripts/sample.bin","delete":true}]}`, 200)
	original := platformObject(t, call("GET", base+"/skills/"+skill+"/versions/1", "getSkillVersion", "", 200))
	if original["content"] != "# Test" || original["reference_count"] != float64(2) {
		t.Fatal(original)
	}
	b, err = os.ReadFile(filepath.Join(ownDir, "references", "readme.md"))
	must(err)
	if string(b) != "reference text" {
		t.Fatal("platform patch changed copied file")
	}
	call("PATCH", base+"/skills/"+skill, "update_skills", `{"content":"# My edit","name":"Renamed"}`, 200)
	version2 := platformObject(t, call("GET", base+"/skills/"+skill+"/versions/2", "getSkillVersion", "", 200))
	if version2["reference_count"] != float64(2) || version2["source_ref"] != "recommended:fixture" {
		t.Fatal(version2)
	}
	call("DELETE", base+"/skills/"+skill, "delete_skills", "", 204)
	if _, err = os.Stat(filepath.Dir(ownDir)); !os.IsNotExist(err) {
		t.Fatal("user package was not cleaned up")
	}
	detail = platformObject(t, call("GET", base+"/recommended-skills/"+recID, "getRecommendedSkill", "", 200))
	if detail["installed"] != false {
		t.Fatal(detail)
	}
	skill = platformObject(t, call("POST", installPath, "installRecommendedSkill", "", 201))["id"].(string)
	admin("DELETE", "/recommended-skills/"+recID, "", 204)
	if _, err = os.Stat(filepath.Join(a.root, "_platform", "recommended-skills", recID)); !os.IsNotExist(err) {
		t.Fatal("platform package not cleaned")
	}
	call("GET", base+"/skills/"+skill, "get_skills", "", 200)

	remaining := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200))
	otherRec := remaining[0]["id"].(string)
	token := id() + id()
	ownerCall := testOwnerToolTurn(ctx, a, p, bot)
	cb := func(permission string, external bool, tool, body string, status int) *httptest.ResponseRecorder {
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: permission, External: external, Until: p.Expires}
		if permission == "plain_chat" && !external {
			a.calls[token] = ownerCall
		}
		r := httptest.NewRequest("POST", "/internal/tools/"+tool, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.toolTestHandler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("tool %s %s -> %d %s", permission, tool, w.Code, w.Body.String())
		}
		return w
	}
	query := fmt.Sprintf(`{"query":%q}`, remaining[0]["slug"])
	cb("plain_chat", false, "list_recommended_skills", query, 200)
	if strings.Contains(cb("plain_chat", false, "list_skills", "{}", 200).Body.String(), builtin) {
		t.Fatal("tool leaked builtin")
	}
	body := fmt.Sprintf(`{"recommended_skill_id":%q}`, otherRec)
	cb("lookup_only", false, "install_recommended_skill", body, 403)
	cb("full", true, "install_recommended_skill", body, 403)
	cb("read_only", true, "install_recommended_skill", body, 403)
	cb("read_only", true, "list_recommended_skills", query, 403)
	toolCopy := platformObject(t, cb("plain_chat", false, "install_recommended_skill", body, 201))["skill_id"].(string)
	cb("plain_chat", false, "mount_skill", fmt.Sprintf(`{"skill_id":%q}`, toolCopy), 200)
	if strings.Contains(call("GET", base+"/bots/"+bot+"/skills", "listBotSkills", "", 200).Body.String(), builtin) {
		t.Fatal("tool leaked builtin")
	}

	// Force even a mis-scoped legacy builtin into the dispatch candidate set.
	exec(ctx, a.db, "UPDATE skills SET scope='both' WHERE id=$1", builtin)
	rt := setupQueueRuntime(t, a)
	session := a.createChatSession(ctx, a.db, p, bot, "测试内部技能")
	api := foregroundTestAPI{t, a, p, bot, session}
	mid := api.send("hello", "queue", nil, 202)["message_id"].(string)
	if !strings.Contains(string(rt.next("hello").start.Input), builtin) {
		t.Fatal("host lost internal skill")
	}
	api.waitReply(mid, "reply hello")
	connect, closeNode := reauditSocket(t, a, p, "claude")
	ws := connect("remote")
	defer closeNode(ws, "remote")
	job := a.dispatch(ctx, p, bot, input{"task": mustJSON("test"), "node_id": mustJSON("remote")}, "full")
	if len(job.Skills) != 1 || job.Skills[0].ID != toolCopy || len(job.Skills[0].References) == 0 {
		t.Fatal(job.Skills)
	}
	frame := readSharedDispatch(t, ws)
	if frame.Job == nil || len(frame.Job.Skills) != 1 || frame.Job.Skills[0].ID != toolCopy {
		t.Fatal(frame)
	}
	if exists(ctx, a.db, "SELECT 1 FROM worker_skills WHERE worker_id=$1 AND skill_id=$2", job.ID, builtin) {
		t.Fatal("worker pin leaked builtin")
	}
	exec(ctx, a.db, "INSERT INTO worker_skills VALUES($1,$2,$3,1)", user, job.ID, builtin)
	call("GET", base+"/workers/"+job.ID+"/skills/"+builtin+"/1", "downloadSkill", "", 404)
	ref := job.Skills[0].References[0]
	w := call("GET", base+"/workers/"+job.ID+"/skills/"+toolCopy+"/1?file="+url.QueryEscape(ref.Path), "downloadSkill", "", 200)
	if digest(w.Body.String()) != ref.Hash {
		t.Fatal("worker reference hash mismatch")
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: job.ID, Status: "succeeded", Log: "ok"}))
	deadline := time.Now().Add(5 * time.Second)
	for !exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND last_node_id='remote'", user, bot) {
		if time.Now().After(deadline) {
			t.Fatal("worker completion timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAdminAuthIdentityScopes(t *testing.T) {
	a := &app{gatewayIP: "192.0.2.1", issuer: "https://identity.test"}
	token := func(issuer, scope string) string {
		return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(mustJSON(map[string]string{"iss": issuer, "scope": scope})) + ".fixture"
	}
	read, write, wrong := token(a.issuer, "openid admin:read"), token(a.issuer, "openid admin:read admin:write"), token("https://wrong.test", "admin:read admin:write")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/userinfo" {
			t.Error(r.URL)
		}
		v := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch v {
		case read, write, wrong:
			jsonOut(w, 200, map[string]bool{"is_admin": true})
		case "ordinary":
			jsonOut(w, 200, map[string]bool{"is_admin": false})
		case "business-only":
			w.WriteHeader(403)
		default:
			w.WriteHeader(401)
		}
	}))
	defer identity.Close()
	t.Setenv("IDENTITY_INTERNAL_URL", identity.URL)
	for _, tc := range []struct {
		token  string
		write  bool
		remote string
		status int
	}{
		{"", false, a.gatewayIP, 401}, {"expired", false, a.gatewayIP, 401}, {"ordinary", false, a.gatewayIP, 403}, {"business-only", false, a.gatewayIP, 403},
		{read, false, a.gatewayIP, 204}, {read, true, a.gatewayIP, 403}, {write, true, a.gatewayIP, 204}, {wrong, true, a.gatewayIP, 403}, {write, false, "192.0.2.2", 401},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.remote + ":1234"
		if tc.token != "" {
			r.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.adminAuth(tc.write, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))).ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("admin auth %+v -> %d", tc, w.Code)
		}
	}
}

func TestRecommendedImportAndFileSafety(t *testing.T) {
	a := platformTestApp(t)
	upload := func(filename string, body []byte, slug string, status int) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		must(m.WriteField("slug", slug))
		part, err := m.CreateFormFile("file", filename)
		must(err)
		_, err = part.Write(body)
		must(err)
		must(m.Close())
		r := httptest.NewRequest("POST", "/api/v1/admin/recommended-skills/import", &b)
		r.RemoteAddr = a.gatewayIP + ":1234"
		r.Header.Set("X-Gateway-Authenticated", "true")
		r.Header.Set("X-User-Is-Admin", "true")
		r.Header.Set("Content-Type", m.FormDataContentType())
		w := httptest.NewRecorder()
		a.toolTestHandler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("import %s expected %d got %d: %s", filename, status, w.Code, w.Body.String())
		}
		return w
	}
	archive := func(files map[string]string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, body := range files {
			f, err := z.Create(name)
			must(err)
			_, err = io.WriteString(f, body)
			must(err)
		}
		must(z.Close())
		return b.Bytes()
	}
	upload("example.md", []byte("# body"), "md", 201)
	z := platformObject(t, upload("example.zip", archive(map[string]string{"fixture/SKILL.md": "# zip", "fixture/references/doc.md": "zip ref"}), "zip", 201))
	if z["reference_count"] != float64(1) {
		t.Fatal(z)
	}
	upload("bad.zip", archive(map[string]string{"SKILL.md": "# bad", "../escape": "no"}), "bad", 400)
	upload("oversize.zip", archive(map[string]string{"SKILL.md": "# bad", "large.txt": strings.Repeat("x", maxSkill+1)}), "large", 400)
	callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills", "", `{"slug":"escape","content":"# bad","files":[{"path":"../bad","content":"bad"}]}`, true, 400)
	callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills/import", "", `{"slug":"external","source_ref":"https://127.0.0.1/skill.md"}`, true, 422)
	key := z["id"].(string)
	p := filepath.Join(a.root, "_platform", "recommended-skills", key, "files", "references", "doc.md")
	must(os.Remove(p))
	escape := filepath.Join(t.TempDir(), "outside")
	must(os.WriteFile(escape, []byte("zip ref"), 0600))
	must(os.Symlink(escape, p))
	callPlatform(t, a, "GET", "/api/v1/admin/recommended-skills/"+key, "", "", true, 409)
}

func TestSkillReferencePathValidation(t *testing.T) {
	for _, p := range []string{"../bad", "/absolute", "refs/../bad", "refs\\bad", "SKILL.md", ".metadata", "refs/.secret"} {
		if protocol.ValidSkillReferencePath(p) {
			t.Fatal("accepted", p)
		}
	}
	if !protocol.ValidSkillReferencePath("references/example.md") {
		t.Fatal("valid path rejected")
	}
}
