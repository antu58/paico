package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCoreWithoutCloud(t *testing.T) {
	a := platformTestApp(t)
	user := a.initUser(t.Context(), "owner")
	for _, table := range []string{"bots", "agent_nodes", "bot_sessions"} {
		if exists(t.Context(), a.db, "SELECT FROM "+table+" WHERE user_id=$1", user) {
			t.Errorf("created %s", table)
		}
	}
	if !exists(t.Context(), a.db, "SELECT FROM users WHERE id=$1 AND default_upload_node_id IS NULL", user) {
		t.Fatal("unexpected upload target")
	}
	for _, rule := range append(a.routes(), a.adminRoutes()...) {
		if strings.Contains(rule.Path, "/cloud") || strings.Contains(rule.Path, "token-usage") || strings.Contains(rule.Path, "chat-resources") {
			t.Fatal(rule.Path)
		}
	}
	for _, path := range []string{"/internal/v1/cloud-model/chat", "/internal/tools/save_memory", "/internal/cloud-node/users", "/internal/v1/approvals"} {
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 {
			t.Error(path, w.Code)
		}
	}
}
