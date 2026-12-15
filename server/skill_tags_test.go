package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
)

func TestSkillTagsSeedAndStartupRepair(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	defaults := map[string][]string{
		"skiff-design":       {"设计", "UI", "通用"},
		"okf-generate":       {"文档", "开发", "通用"},
		"okf-consume":        {"文档", "通用"},
		"okf-audit":          {"文档", "审查", "开发"},
		"ui-auto-test":       {"测试", "自动化", "UI"},
		"flow-closure-audit": {"测试", "审查", "通用"},
		"video-shotcraft":    {"视频", "宣传片", "设计"},
	}
	ids := map[string]string{}
	for slug, want := range defaults {
		var key string
		var tags []string
		must(a.db.QueryRow("SELECT id,tags FROM recommended_skills WHERE slug=$1", slug).Scan(&key, pq.Array(&tags)))
		if !reflect.DeepEqual(tags, want) {
			t.Fatalf("%s tags=%q want %q", slug, tags, want)
		}
		ids[slug] = key
	}
	user := a.initUser(ctx, "platform-owner")
	copies := map[string]string{}
	for _, slug := range []string{"skiff-design", "okf-generate", "okf-audit", "ui-auto-test"} {
		got := platformObject(t, callPlatform(t, a, "POST", "/api/v1/recommended-skills/"+ids[slug]+"/install", "installRecommendedSkill", "", false, 201))
		copies[slug] = got["id"].(string)
	}
	assertTags := func(query, key string, want []string) {
		t.Helper()
		var tags []string
		must(a.db.QueryRow(query, key).Scan(pq.Array(&tags)))
		if !reflect.DeepEqual(tags, want) {
			t.Fatalf("%s tags=%q want %q", key, tags, want)
		}
	}
	reset := func() {
		exec(ctx, a.db, "UPDATE recommended_skills SET tags='{}' WHERE id=$1", ids["skiff-design"])
		exec(ctx, a.db, "UPDATE skills SET tags='{}' WHERE id=$1", copies["skiff-design"])
		exec(ctx, a.db, "UPDATE recommended_skills SET tags=ARRAY['自定义'] WHERE id IN ($1,$2)", ids["okf-generate"], ids["okf-audit"])
		exec(ctx, a.db, "UPDATE skills SET tags=ARRAY['我的标签'] WHERE id=$1", copies["okf-generate"])
		exec(ctx, a.db, "UPDATE skills SET tags='{}' WHERE id=$1", copies["okf-audit"])
		exec(ctx, a.db, "UPDATE skills SET tags='{}',deleted_at=now() WHERE user_id=$1 AND id=$2", user, copies["ui-auto-test"])
		exec(ctx, a.db, "UPDATE recommended_skills SET tags='{}',source_type='manual' WHERE id=$1", ids["flow-closure-audit"])
	}
	verify := func() {
		const recQuery = "SELECT tags FROM recommended_skills WHERE id=$1"
		const copyQuery = "SELECT tags FROM skills WHERE id=$1"
		assertTags(recQuery, ids["skiff-design"], defaults["skiff-design"])
		assertTags(copyQuery, copies["skiff-design"], defaults["skiff-design"])
		assertTags(recQuery, ids["okf-generate"], []string{"自定义"})
		assertTags(copyQuery, copies["okf-generate"], []string{"我的标签"})
		assertTags(recQuery, ids["okf-audit"], []string{"自定义"})
		assertTags(copyQuery, copies["okf-audit"], []string{"自定义"})
		assertTags(copyQuery, copies["ui-auto-test"], []string{})
		assertTags(recQuery, ids["flow-closure-audit"], []string{})
	}
	// Startup repairs default tags and preserves administrator/user edits.
	reset()
	a.initRecommendedSkills(ctx)
	verify()
	a.initRecommendedSkills(ctx)
	verify()
	must(migrate(a.db))
	verify()
}

func TestSkillTagsRecommendedSearch(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	assertSlugs := func(got []map[string]any, want []string) {
		t.Helper()
		slugs := make([]string, 0, len(got))
		for _, row := range got {
			slugs = append(slugs, row["slug"].(string))
		}
		sort.Strings(slugs)
		if !reflect.DeepEqual(slugs, want) {
			t.Fatalf("got slugs %q want %q", slugs, want)
		}
	}
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"自动化", []string{"ui-auto-test"}},
		{"UI", []string{"skiff-design", "ui-auto-test"}},
		{"ui", []string{"skiff-design", "ui-auto-test"}},
		{"文档", []string{"okf-audit", "okf-consume", "okf-generate"}},
		{"通用", []string{"flow-closure-audit", "okf-consume", "okf-generate", "skiff-design"}},
		{"视频", []string{"video-shotcraft"}},
		{"设计", []string{"skiff-design", "video-shotcraft"}},
		{"not-found", []string{}},
	} {
		path := "/api/v1/recommended-skills?query=" + url.QueryEscape(test.query)
		assertSlugs(platformArray(t, callPlatform(t, a, "GET", path, "listRecommendedSkills", "", false, 200)), test.want)
		assertSlugs(platformArray(t, callPlatform(t, a, "GET", "/api/v1/admin/recommended-skills?query="+url.QueryEscape(test.query), "", "", true, 200)), test.want)
		for _, permission := range []string{"plain_chat", "read_only"} {
			token := id() + id()
			a.calls[token] = callContext{Actor: p, Bot: bot, Permission: permission, Until: p.Expires}
			r := httptest.NewRequest("POST", "/internal/tools/list_recommended_skills", strings.NewReader(string(mustJSON(map[string]string{"query": test.query}))))
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			a.handler().ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatalf("tool response %d: %s", w.Code, w.Body.String())
			}
			assertSlugs(platformArray(t, w), test.want)
		}
	}
}

func TestSkillTagsMetadataList(t *testing.T) {
	for _, test := range []struct {
		input json.RawMessage
		want  []string
	}{
		{json.RawMessage(`[" 设计 ", "UI ", "", "  ", "设计", " ui", "文档"]`), []string{"设计", "UI", "文档"}},
		{json.RawMessage(`" 设计 , UI , ,设计, ui, 文档 "`), []string{"设计", "UI", "文档"}},
		{json.RawMessage(`["", "   "]`), []string{}},
	} {
		if got := metadataList(input{"tags": test.input}, "tags"); !reflect.DeepEqual(got, test.want) {
			t.Fatalf("metadataList(%s)=%q want %q", test.input, got, test.want)
		}
	}
	if got := metadataList(input{"recommended_roles": mustJSON([]string{" Developer ", "DEVELOPER", "qa"})}, "recommended_roles"); !reflect.DeepEqual(got, []string{"developer", "qa"}) {
		t.Fatalf("recommended_roles normalization changed: %q", got)
	}
}

func TestSkillTagsPersonalSearchAndSave(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, method, "/api/v1"+path, op, body, false, status)
	}
	skill := platformObject(t, call("POST", "/skills", "create_skills", `{"name":"Named fixture","description":"A long description","content":"# Test","tags":[" 开发 ", "UI", "", "开发", " ui "],"recommended_roles":[" Developer "]}`, 201))
	if !reflect.DeepEqual(skill["tags"], []any{"开发", "UI"}) || !reflect.DeepEqual(skill["recommended_roles"], []any{"developer"}) {
		t.Fatal(skill)
	}
	key := skill["id"].(string)
	updated := platformObject(t, call("PATCH", "/skills/"+key, "update_skills", `{"tags":"  自动化 , UI , ,自动化,ui "}`, 200))
	if !reflect.DeepEqual(updated["tags"], []any{"自动化", "UI"}) || !reflect.DeepEqual(updated["recommended_roles"], []any{"developer"}) {
		t.Fatal(updated)
	}
	call("POST", "/skills", "create_skills", `{"name":"unrelated","content":"# Other"}`, 201)
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	call("POST", "/bots/"+bot+"/skills", "mountSkill", string(mustJSON(map[string]string{"skill_id": key})), 204)
	token := id() + id()
	expires := time.Now().Add(time.Hour)
	a.calls[token] = callContext{Actor: actor{UserID: user, Subject: "platform-owner", Expires: expires}, Bot: bot, Permission: "plain_chat", Until: expires}
	for _, query := range []string{"自动化", "ui", "NAMED", "long description", "not-found"} {
		assertResults := func(got []map[string]any) {
			t.Helper()
			if query == "not-found" {
				if len(got) != 0 {
					t.Fatal(got)
				}
			} else if len(got) != 1 || got[0]["id"] != key {
				t.Fatalf("query %q got %v", query, got)
			}
		}
		assertResults(platformArray(t, call("GET", "/skills?query="+url.QueryEscape(query), "list_skills", "", 200)))
		assertResults(platformArray(t, call("GET", "/bots/"+bot+"/skills?query="+url.QueryEscape(query), "listBotSkills", "", 200)))
		r := httptest.NewRequest("POST", "/internal/tools/list_skills", strings.NewReader(string(mustJSON(map[string]string{"query": query}))))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("tool response %d: %s", w.Code, w.Body.String())
		}
		assertResults(platformArray(t, w))
	}
	if got := platformArray(t, call("GET", "/skills", "list_skills", "", 200)); len(got) != 5 {
		t.Fatal(got)
	}
}

func TestSkillsReadReference(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	rec := platformObject(t, callPlatform(t, a, "POST", "/api/v1/admin/recommended-skills", "", `{"slug":"fixture","content":"# Test","files":[{"path":"references/note.md","content":"参考正文"},{"path":"assets/image.bin","content_base64":"//4="},{"path":"references/empty.md","content":""}]}`, true, 201))
	recID := rec["id"].(string)
	skill := platformObject(t, callPlatform(t, a, "POST", "/api/v1/recommended-skills/"+recID+"/install", "installRecommendedSkill", "", false, 201))["id"].(string)
	read := func(key, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, "GET", "/api/v1/skills/"+key+"/references?path="+url.QueryEscape(path), "readSkillReference", "", false, status)
	}
	for _, test := range []struct {
		path    string
		content string
		size    int
		binary  bool
	}{
		{"references/note.md", "参考正文", len("参考正文"), false},
		{"assets/image.bin", "", 2, true},
		{"references/empty.md", "", 0, false},
	} {
		got := platformObject(t, read(skill, test.path, 200))
		want := map[string]any{"path": test.path, "size": float64(test.size), "content": test.content, "binary": test.binary}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("reference got %v want %v", got, want)
		}
	}
	for _, path := range []string{"", "../note.md", "/note.md", "SKILL.md", "references/../note.md", "references/a?.md"} {
		read(skill, path, 400)
	}
	read(skill, "references/missing.md", 404)
	user := a.initUser(ctx, "platform-owner")
	var builtin string
	must(a.db.QueryRow("SELECT id FROM skills WHERE user_id=$1 AND builtin LIMIT 1", user).Scan(&builtin))
	read(builtin, "references/note.md", 404)
	other := a.initUser(ctx, "other-owner")
	raw, status := a.copyRecommended(ctx, actor{UserID: other, Subject: "other-owner"}, recID, "", input{}, "")
	if status != 201 {
		t.Fatal(status)
	}
	var otherSkill map[string]any
	must(json.Unmarshal(raw, &otherSkill))
	read(otherSkill["id"].(string), "references/note.md", 404)

	callPlatform(t, a, "PATCH", "/api/v1/skills/"+skill, "update_skills", `{"content":"# New version"}`, false, 200)
	// Ensure the view does not fall back to an old version.
	oldFile := filepath.Join(a.root, user, "skill-files", skill, "1", "references", "note.md")
	must(os.WriteFile(oldFile, []byte("stale"), 0600))
	read(skill, "references/note.md", 200)
	latestFile := filepath.Join(a.root, user, "skill-files", skill, "2", "references", "note.md")
	must(os.WriteFile(latestFile, []byte("篡改正文"), 0600)) // same length, different SHA-256
	read(skill, "references/note.md", 409)
	unlistedFile := filepath.Join(filepath.Dir(latestFile), "unlisted.md")
	must(os.WriteFile(unlistedFile, []byte("参考正文"), 0600))
	read(skill, "references/unlisted.md", 404)
	must(os.Remove(latestFile))
	// Even a link to an identical file inside the package must be rejected.
	must(os.Symlink("unlisted.md", latestFile))
	read(skill, "references/note.md", 409)
	must(os.Remove(latestFile))
	must(os.WriteFile(latestFile, []byte("参考正文"), 0600))
	// Reject symlinked directory components too, before reading a file.
	versionDir := filepath.Dir(filepath.Dir(latestFile))
	must(os.Rename(versionDir, versionDir+"-moved"))
	must(os.Symlink(versionDir+"-moved", versionDir))
	read(skill, "references/note.md", 409)
	must(os.Remove(versionDir))
	must(os.Rename(versionDir+"-moved", versionDir))
	callPlatform(t, a, "DELETE", "/api/v1/skills/"+skill, "delete_skills", "", false, 204)
	read(skill, "references/note.md", 404)
}
