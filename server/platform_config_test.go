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
	a := &app{db: db, root: t.TempDir(), issuer: "https://identity.test", gatewayIP: "192.0.2.1", runtimeSecret: strings.Repeat("r", 32), avatars: avatars, nodes: map[string]*nodeConn{}, calls: map[string]callContext{}}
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
	a.handler().ServeHTTP(w, r)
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

func TestRefreshProjectBootstrapForExistingUsers(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	root, err := filepath.Abs("../skills")
	must(err)
	packaged, err := os.ReadFile(filepath.Join(root, "project-bootstrap", "SKILL.md"))
	must(err)
	current := string(packaged)
	for _, phrase := range []string{"永久编号", "归属", "已确认", "对应设备"} {
		if !strings.Contains(current, phrase) {
			t.Fatalf("packaged project skill missing %q", phrase)
		}
	}
	const old = "# Previous project-bootstrap rules\n"
	oldRoot := t.TempDir()
	for _, spec := range builtinSkills {
		content, err := os.ReadFile(filepath.Join(root, spec.name, "SKILL.md"))
		must(err)
		if spec.name == "project-bootstrap" {
			content = []byte(old)
		}
		dir := filepath.Join(oldRoot, spec.name)
		must(os.MkdirAll(dir, 0700))
		must(os.WriteFile(filepath.Join(dir, "SKILL.md"), content, 0600))
	}
	t.Setenv("SKIFF_SKILLS_DIR", oldRoot)
	users := []string{a.initUser(ctx, "existing-owner-a"), a.initUser(ctx, "existing-owner-b")}
	for _, user := range users {
		key := digest(user + ":project-bootstrap")[:32]
		if user == users[0] {
			exec(ctx, a.db, "INSERT INTO bot_skills SELECT user_id,id,$2 FROM bots WHERE user_id=$1 AND kind='secretary'", user, key)
		}
	}
	// This is the same startup refresh called by main before serving turns.
	t.Setenv("SKIFF_SKILLS_DIR", root)
	a.refreshBuiltinSkills(ctx)
	a.refreshBuiltinSkills(ctx)
	for _, user := range users {
		key := digest(user + ":project-bootstrap")[:32]
		var count int
		must(a.db.QueryRow("SELECT count(*) FROM skill_versions WHERE user_id=$1 AND skill_id=$2", user, key).Scan(&count))
		if count != 2 || !exists(ctx, a.db, "SELECT 1 FROM skill_versions WHERE user_id=$1 AND skill_id=$2 AND version=1 AND content=$3 AND content_hash=$4", user, key, old, digest(old)) {
			t.Fatal("refresh must preserve old version and publish exactly one new version")
		}
		if exists(ctx, a.db, "SELECT FROM bot_skills WHERE user_id=$1 AND skill_id=$2", user, key) != (user == users[0]) {
			t.Fatal("refresh changed explicit selection")
		}
		if user != users[0] {
			continue
		}
		// Same latest-version selection as the member runtime payload.
		var version int
		var content, hash string
		must(a.db.QueryRow(`SELECT v.version,v.content,v.content_hash FROM bots b
			JOIN bot_skills bs ON (b.user_id,b.id)=(bs.user_id,bs.bot_id)
			JOIN skills s ON (s.user_id,s.id)=(bs.user_id,bs.skill_id)
			JOIN LATERAL (SELECT version,content,content_hash FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1) v ON true
			WHERE b.user_id=$1 AND b.kind='secretary' AND s.id=$2 AND s.builtin AND s.deleted_at IS NULL AND s.scope='bot'`, user, key).Scan(&version, &content, &hash))
		if version != 2 || content != current || hash != digest(current) {
			t.Fatal("existing member does not receive current packaged skill")
		}
	}
}

func TestVideoShotcraftRecommendedPackage(t *testing.T) {
	const slug = "video-shotcraft"
	pkg := os.DirFS(filepath.Join("..", "skills", "recommended-seeds", slug))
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
		user := a.initUser(ctx, "platform-owner")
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
	if !strings.HasPrefix(body, "---\nname: "+paicoDesignSeedSlug+"\n") || !strings.Contains(body, "\n# PaiCo设计风格\n") {
		t.Fatal("unexpected design slug or title")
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
	configureTestCLI(a)
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	a.initRecommendedSkills(ctx)
	user := a.initUser(ctx, "platform-owner")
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
	if len(library) != 3 || !names["project-bootstrap"] || !names["device-onboarding"] || !names["user-onboarding"] {
		t.Fatal(library)
	}
	if got := platformArray(t, call("GET", base+"/bots/"+bot+"/skills", "listBotSkills", "", 200)); len(got) != 1 || got[0]["name"] != "device-onboarding" {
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
	if strings.Contains(snapshot.Body.String(), builtin) || len(platformObject(t, snapshot)["skills"].([]any)) != 3 {
		t.Fatal("builtin leaked in snapshot")
	}
	if exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE resource_type='skill' AND resource_id=$1", builtin) {
		t.Fatal("builtin ID leaked to event stream")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", user, bot, builtin) {
		t.Fatal("internal skill not mounted")
	}

	recs := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200))
	const seedCount = 7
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
	before := a.cloudStorage(ctx, a.db, user).UsedBytes
	installPath := base + "/recommended-skills/" + recID + "/install"
	installed := platformObject(t, call("POST", installPath, "installRecommendedSkill", `{"name":"My copy"}`, 201))
	skill := installed["id"].(string)
	if installed["reference_count"] != float64(2) || installed["source_type"] != "recommended" || installed["source_ref"] != "recommended:fixture" {
		t.Fatal(installed)
	}
	if a.cloudStorage(ctx, a.db, user).UsedBytes-before != int64(len("# Test")+len("reference text")+3) {
		t.Fatal("quota does not include skill and referenced bytes")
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

	// Quota denial must leave neither a row nor an attachment package.
	remaining := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200))
	otherRec := remaining[0]["id"].(string)
	exec(ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", user, a.cloudStorage(ctx, a.db, user).UsedBytes)
	call("POST", base+"/recommended-skills/"+otherRec+"/install", "installRecommendedSkill", "", 413)
	exec(ctx, a.db, "UPDATE users SET cloud_storage_quota_bytes=$2 WHERE id=$1", user, defaultCloudQuotaBytes)
	token := id() + id()
	project := id()
	exec(ctx, a.db, "INSERT INTO projects(user_id,id,name,code) VALUES($1,$2,'Test','P-001')", user, project)
	ownerCall := testOwnerToolTurn(ctx, a, p, bot)
	cb := func(permission string, external bool, tool, body string, status int) *httptest.ResponseRecorder {
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: permission, External: external, Until: p.Expires}
		if permission == "plain_chat" && !external {
			a.calls[token] = ownerCall
		}
		if permission == "read_only" {
			// For an external project, the tool still checks the existing
			// project capability before any catalogue access.
			call := a.calls[token]
			call.Project = project
			a.calls[token] = call
		}
		r := httptest.NewRequest("POST", "/internal/tools/"+tool, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("tool %s %s -> %d %s", permission, tool, w.Code, w.Body.String())
		}
		return w
	}
	query := fmt.Sprintf(`{"query":%q}`, remaining[0]["slug"])
	cb("plain_chat", false, "list_recommended_skills", query, 403)
	cb("plain_chat", false, "list_skills", "{}", 403)
	body := fmt.Sprintf(`{"recommended_skill_id":%q,"bot_id":%q}`, otherRec, bot)
	cb("lookup_only", false, "install_recommended_skill", body, 403)
	cb("full", true, "install_recommended_skill", body, 403)
	cb("read_only", true, "install_recommended_skill", body, 403)
	cb("read_only", true, "list_recommended_skills", query, 403)
	cb("plain_chat", false, "install_recommended_skill", body, 403)
	toolCopy := platformObject(t, call("POST", base+"/recommended-skills/"+otherRec+"/install", "installRecommendedSkill", "{}", 201))["id"].(string)
	call("POST", base+"/bots/"+bot+"/skills", "mountSkill", fmt.Sprintf(`{"skill_id":%q}`, toolCopy), 204)
	if strings.Contains(call("GET", base+"/bots/"+bot+"/skills", "listBotSkills", "", 200).Body.String(), builtin) {
		t.Fatal("tool leaked builtin")
	}

	// Force even a mis-scoped legacy builtin into the dispatch candidate set.
	exec(ctx, a.db, "UPDATE skills SET scope='both' WHERE id=$1", builtin)
	runtimePayload := make(chan map[string]json.RawMessage, 2)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/user-cli/probe" {
			jsonOut(w, 200, workerGoogleFixture())
			return
		}
		var payload map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&payload)
		runtimePayload <- payload
		jsonOut(w, 200, map[string]string{"text": "ok"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	configureTestCLI(a)
	session := a.createChatSession(ctx, a.db, p, bot, "测试内部技能")
	call("POST", base+"/bots/"+bot+"/chat", "plainChat", fmt.Sprintf(`{"session_id":%q,"message":"hello"}`, session), 200)
	if payload := <-runtimePayload; !strings.Contains(string(payload["skills"]), builtin) {
		t.Fatal("cloud Bot lost internal skill")
	}
	connect, closeNode := reauditSocket(t, a, p, "claude")
	ws := connect("cloud")
	defer closeNode(ws, "cloud")
	job := a.dispatch(ctx, p, bot, input{"task": mustJSON("test"), "node_id": mustJSON("cloud")}, "full", "")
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
	for !exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND last_node_id='cloud'", user, bot) {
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
		a.handler().ServeHTTP(w, r)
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
