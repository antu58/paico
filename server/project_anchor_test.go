package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIndependentProjectInputAndDeviceMatching(t *testing.T) {
	// Legacy setup fields are not instructions to synthesize a project.
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		parseBootstrap(input{"description": jsonString("帮我建立一个项目"), "bot_templates": json.RawMessage("[]")})
	})).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	nodes := []questionOption{{ID: "cloud", Label: "云节点"}, {ID: "mac", Label: "Anchor MacBook Pro"}}
	if matched := matchNodes("在 Mac 节点工作", nodes); len(matched) != 1 || matched[0] != "mac" {
		t.Fatal(matched)
	}
}

func TestRemovedOperationsAreNotRoutable(t *testing.T) {
	h := (&app{}).handler()
	for _, op := range []string{
		"PATCH /bots/b/chat-defaults", "POST /projects/p/nodes", "DELETE /projects/p/nodes/n",
		"POST /sessions/s/question", "DELETE /bot-avatar-files/f", "DELETE /bot-avatars/a",
		"POST /nodes/n/tools/login/s/callback", "DELETE /admin/cloud-agents/codex",
	} {
		method, path, _ := strings.Cut(op, " ")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/v1"+path, nil))
		if w.Code != 404 && w.Code != 405 {
			t.Errorf("%s: %d", op, w.Code)
		}
	}
}
func TestExecutionRoutePreference(t *testing.T) {
	nodes := []executionNode{{ID: "cloud", Name: "Cloud"}, {ID: "mac", Name: "MacBook"}}
	if n, s := selectExecutionNode(nodes[:1], "", ""); s != "ready" || n.ID != "cloud" {
		t.Fatal("single node must not ask")
	}
	if _, s := selectExecutionNode(nodes, "", ""); s != "select_node" {
		t.Fatal("first multi-node turn must ask")
	}
	if n, s := selectExecutionNode(nodes, "", "mac"); s != "ready" || n.ID != "mac" {
		t.Fatal("old successful node should be remembered")
	}
	if n, s := selectExecutionNode(nodes, "Cloud", "mac"); s != "ready" || n.ID != "cloud" {
		t.Fatal("explicit choice must override memory")
	}
	if _, s := selectExecutionNode(nodes, "", "removed"); s != "select_node" {
		t.Fatal("removed preference must ask again")
	}
}
func TestNodeRecommendationsAndSkillRole(t *testing.T) {
	yes := true
	no := false
	one := 1
	zero := 0
	nodes := []questionOption{{ID: "cloud", Label: "云节点", Online: &yes, AgentCount: &one}, {ID: "mac", Label: "MacBook", Online: &yes, AgentCount: &one}, {ID: "old", Label: "Old", Online: &no, AgentCount: &zero}}
	options := recommendNodeOptions(nodes, "MacBook 专门用于开发", "开发文档检索工具")
	if options[0].ID != "mac" || !options[0].Recommended || !strings.Contains(options[0].Reason, "开发") {
		t.Fatalf("bad recommendation %+v", options)
	}
	for _, v := range []struct{ text, role string }{{"研发工程师", "developer"}, {"视觉设计", "design"}, {"项目管理 Bot", "project_manager"}, {"项目组管理者", "group_manager"}} {
		if inferRole(v.text) != v.role {
			t.Fatalf("bad role for %s", v.text)
		}
	}
}
func TestAvatarSeedAssetsAndPermissions(t *testing.T) {
	for _, id := range mascotIDs {
		content, err := avatarSeeds.ReadFile("assets/flat-bot-avatars/" + id + ".png")
		if err != nil || avatarMIME(id+".png", content) != "image/png" {
			t.Fatalf("invalid avatar %s", id)
		}
	}
	if roleAvatar("secretary") != ellaAvatarID || roleAvatar("developer") != "mascot:cat" || validAvatar("../unsafe") {
		t.Fatal("invalid avatar role mapping")
	}
	t.Setenv("FILE_AUTH_TOKEN", strings.Repeat("a", 64))
	a := &app{issuer: "http://identity.local"}
	body := func(permission string) string {
		b, _ := json.Marshal(map[string]any{"principal": map[string]string{"issuer": a.issuer, "sub": "workload:wld_skiff_avatar_seed"}, "service": "file", "permissions": []string{permission}})
		return string(b)
	}
	for _, permission := range []string{"file.file.upload", "file.file.retain", "file.file.manage"} {
		r := httptest.NewRequest(http.MethodPost, "/internal/v1/authorization/check", strings.NewReader(body(permission)))
		r.Header.Set("X-Internal-Service", "file-service")
		r.Header.Set("X-Organization-Internal-Token", strings.Repeat("a", 64))
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		var result map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		if w.Code != 200 || result["allowed"] != (permission != "file.file.manage") {
			t.Fatalf("incorrect permission %s", permission)
		}
	}
	const path = "/internal/v1/authorization/check"
	for _, rt := range append(a.routes(), a.adminRoutes()...) {
		if rt.Path == path {
			t.Fatal("file callback exposed through gateway")
		}
	}
	valid := strings.Repeat("a", 64)
	for _, tc := range []struct{ configured, token, service, method string }{
		{"", valid, "file-service", "POST"},
		{"short", "short", "file-service", "POST"},
		{valid, "", "file-service", "POST"},
		{valid, strings.Repeat("b", 64), "file-service", "POST"},
		{valid, valid, "gateway", "POST"},
		{valid, valid, "file-service", "GET"},
	} {
		t.Setenv("FILE_AUTH_TOKEN", tc.configured)
		r := httptest.NewRequest(tc.method, path, strings.NewReader(body("file.file.upload")))
		r.Header.Set("X-Internal-Service", tc.service)
		r.Header.Set("X-Organization-Internal-Token", tc.token)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("unavailable file callback returned %d", w.Code)
		}
	}
}
