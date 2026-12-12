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
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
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
	startTestResource(t, a)
	return a
}

func callPlatform(t *testing.T, a *app, method, path, op, body string, admin bool, status int) *httptest.ResponseRecorder {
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
		r.Header.Set("X-User-Subject", "platform-owner")
		r.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Hour).Format(time.RFC3339Nano))
	}
	w := httptest.NewRecorder()
	if strings.HasPrefix(path, "/api/v1/admin/llm/") {
		req, err := http.NewRequest(method, a.resource.url+path, strings.NewReader(body))
		must(err)
		req.Header = r.Header.Clone()
		res, err := http.DefaultClient.Do(req)
		must(err)
		defer res.Body.Close()
		w.WriteHeader(res.StatusCode)
		_, err = io.Copy(w, res.Body)
		must(err)
		if method != "GET" && w.Code < 300 {
			must(a.refreshResourceCatalog(r.Context()))
		}
	} else {
		a.handler().ServeHTTP(w, r)
	}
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
	for _, phrase := range []string{"主动发现项目", "remember_skipped_location", "link_existing", "context_note"} {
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
		// Simulate a historical system assignment removed by an old client.
		exec(ctx, a.db, "DELETE FROM bot_skills WHERE user_id=$1 AND skill_id=$2", user, key)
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

func TestPlatformSkillsIsolationAndCopy(t *testing.T) {
	a := platformTestApp(t)
	a.llm = exampleCatalog()
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	a.initRecommendedSkills(ctx)
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	bot, builtin := "", ""
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	must(a.db.QueryRow("SELECT id FROM skills WHERE user_id=$1 AND builtin AND name='project-bootstrap'", user).Scan(&builtin))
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
	if strings.Contains(snapshot.Body.String(), builtin) || len(platformObject(t, snapshot)["skills"].([]any)) != 2 {
		t.Fatal("builtin leaked in snapshot")
	}
	if exists(ctx, a.db, "SELECT 1 FROM event_outbox WHERE resource_type='skill' AND resource_id=$1", builtin) {
		t.Fatal("builtin ID leaked to event stream")
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", user, bot, builtin) {
		t.Fatal("internal skill not mounted")
	}

	recs := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200))
	if len(recs) != 6 {
		t.Fatalf("seeds=%d", len(recs))
	}
	if !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE slug='skiff-design' AND name='派派协作设计规范'") {
		t.Fatal("recommended design seed must use the PaiCo display name and retain its technical slug")
	}
	seedID := recs[0]["id"].(string)
	deletedID := recs[1]["id"].(string)
	admin("PATCH", "/recommended-skills/"+seedID, `{"name":"管理员更名","enabled":false}`, 200)
	admin("DELETE", "/recommended-skills/"+deletedID, "", 204)
	a.initRecommendedSkills(ctx)
	all := platformArray(t, admin("GET", "/recommended-skills", "", 200))
	if len(all) != 5 || !exists(ctx, a.db, "SELECT 1 FROM recommended_skills WHERE id=$1 AND name='管理员更名' AND NOT enabled", seedID) {
		t.Fatal("seed mutation or deletion overwritten")
	}
	call("GET", base+"/recommended-skills/"+seedID, "getRecommendedSkill", "", 404)
	if got := platformArray(t, call("GET", base+"/recommended-skills", "listRecommendedSkills", "", 200)); len(got) != 4 {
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
	cb := func(permission string, external bool, tool, body string, status int) *httptest.ResponseRecorder {
		a.calls[token] = callContext{Actor: p, Bot: bot, Permission: permission, External: external, Until: p.Expires}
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
	if got := platformArray(t, cb("plain_chat", false, "list_recommended_skills", query, 200)); len(got) != 1 {
		t.Fatal(got)
	}
	if got := platformArray(t, cb("plain_chat", false, "list_skills", "{}", 200)); len(got) != 1 || got[0]["name"] != "device-onboarding" {
		t.Fatal(got)
	}
	body := fmt.Sprintf(`{"recommended_skill_id":%q,"bot_id":%q}`, otherRec, bot)
	cb("lookup_only", false, "install_recommended_skill", body, 403)
	cb("full", true, "install_recommended_skill", body, 403)
	cb("read_only", true, "install_recommended_skill", body, 403)
	if strings.Contains(cb("read_only", true, "list_recommended_skills", query, 200).Body.String(), "installed_skill_id") {
		t.Fatal("external tool exposed personal library ID")
	}
	toolCopy := platformObject(t, cb("plain_chat", false, "install_recommended_skill", body, 201))["id"].(string)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", user, bot, toolCopy) {
		t.Fatal("tool install did not mount")
	}
	if strings.Contains(cb("plain_chat", false, "list_skills", "{}", 200).Body.String(), builtin) {
		t.Fatal("tool leaked builtin")
	}

	// Force even a mis-scoped legacy builtin into the dispatch candidate set.
	exec(ctx, a.db, "UPDATE skills SET scope='both' WHERE id=$1", builtin)
	runtimePayload := make(chan map[string]json.RawMessage, 2)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&payload)
		runtimePayload <- payload
		jsonOut(w, 200, map[string]string{"text": "ok"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	a.llm = exampleCatalog()
	session := a.createChatSession(ctx, a.db, p, bot, "测试内部技能")
	call("POST", base+"/bots/"+bot+"/chat", "plainChat", fmt.Sprintf(`{"session_id":%q,"message":"hello"}`, session), 200)
	if payload := <-runtimePayload; !strings.Contains(string(payload["skills"]), builtin) {
		t.Fatal("cloud Bot lost internal skill")
	}
	connect, closeNode := reauditSocket(t, a, p, "pi")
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

func TestPlatformLLMAdminAndHotReload(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("FIXTURE_ENV_KEY", "env-test-key")
	modelPath := filepath.Join(t.TempDir(), "models.json")
	var seen atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		jsonOut(w, 200, map[string]any{"choices": []any{}, "usage": map[string]int{"total_tokens": 1}})
	}))
	defer upstream.Close()
	must(os.WriteFile(modelPath, []byte(fmt.Sprintf(`{"providers":{"legacy":{"baseUrl":%q,"api":"openai-completions","apiKey":"$FIXTURE_ENV_KEY","models":[{"id":"old","name":"Old"}]}}}`, upstream.URL)), 0600))
	t.Setenv("PI_MODELS_FILE", modelPath)
	t.Setenv("PI_DEFAULT_MODEL", "legacy/old")
	startTestResource(t, a)
	startTestResource(t, a)
	admin := func(method, path, body string, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, method, "/api/v1/admin/llm"+path, "", body, true, status)
	}
	callPlatform(t, a, "GET", "/api/v1/admin/llm/config", "", "", false, 403)
	config := platformObject(t, admin("GET", "/config", "", 200))
	providers := config["providers"].([]any)
	if len(providers) != 1 || providers[0].(map[string]any)["api_key_masked"] != "env:$FIXTURE_ENV_KEY" || config["default_model"] != "legacy/old" {
		t.Fatal(config)
	}
	const key = "sk-super-secret-fixture-1234"
	provider := platformObject(t, admin("POST", "/providers", fmt.Sprintf(`{"slug":"next","name":"New","base_url":%q,"api_key":%q}`, upstream.URL, key), 201))
	pid := provider["id"].(string)
	if provider["api_key_source"] != "custom" || provider["api_key_masked"] != "sk-****1234" || provider["has_api_key"] != true {
		t.Fatal(provider)
	}
	var ciphertext string
	must(a.db.QueryRow("SELECT api_key_ciphertext FROM platform_llm_providers WHERE id=$1", pid).Scan(&ciphertext))
	if strings.Contains(ciphertext, key) || !strings.HasPrefix(ciphertext, "resource1.") {
		t.Fatal("key not encrypted")
	}
	model := platformObject(t, admin("POST", "/models", fmt.Sprintf(`{"provider_id":%q,"upstream_id":"new","name":"New","is_default":true}`, pid), 201))
	mid := model["id"].(string)
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, method, "/api/v1/llm/v1"+path, op, body, false, status)
	}
	list := platformObject(t, call("GET", "/models", "listManagedModels", "", 200))
	if list["default_model"] != "next/new" || len(list["data"].([]any)) != 2 {
		t.Fatal(list)
	}
	cfgBody := admin("GET", "/config", "", 200).Body.String()
	if strings.Contains(cfgBody, key) || strings.Contains(cfgBody, "env-test-key") || strings.Contains(cfgBody, ciphertext) {
		t.Fatal("admin credential leak")
	}
	internal := func() protocol.FuelCatalog {
		var c protocol.FuelCatalog
		must(a.resource.call(ctx, "GET", "/internal/catalog", nil, &c))
		if b := string(mustJSON(c)); strings.Contains(b, key) || strings.Contains(b, upstream.URL) {
			t.Fatal("private catalog fields leaked")
		}
		return c
	}
	cfg := internal()
	if cfg.DefaultModel != "next/new" {
		t.Fatal("runtime catalog incorrect")
	}
	call("POST", "/chat/completions", "managedChatCompletions", `{"messages":[{"role":"user","content":"test"}]}`, 200)
	if seen.Load() != "Bearer "+key {
		t.Fatal("hot model not used")
	}
	admin("PATCH", "/providers/"+pid, `{"api_key":"changed-private-secret"}`, 200)
	cfg2 := internal()
	if cfg2.Version == cfg.Version {
		t.Fatal("key rotation not reflected")
	}
	admin("PATCH", "/models/"+mid, `{"enabled":false}`, 200)
	if got := platformObject(t, call("GET", "/models", "listManagedModels", "", 200))["default_model"]; got != "legacy/old" {
		t.Fatal(got)
	}
	// Reload from DB as a fresh process, not deployment JSON.
	startTestResource(t, a)
	if cfg3 := internal(); cfg3.DefaultModel != "legacy/old" || len(cfg3.Data) != 1 {
		t.Fatal("disabled model revived")
	}
	admin("DELETE", "/models/"+mid, "", 204)
	admin("DELETE", "/providers/"+pid, "", 204)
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
