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
	// These relations and fields each used to be a production dependency.
	for _, name := range strings.Fields("platform_cloud_agents cloud_model_accounts cloud_storage_reports token_usage memory_revisions memory_upkeep_state memory_tombstones bot_memory_events bot_memory_save_requests") {
		if exists(t.Context(), a.db, "SELECT FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relname=$1", name) {
			t.Error("retired relation", name)
		}
	}
	for table, fields := range map[string]string{"users": "cloud_preferences cloud_storage_quota_bytes cloud_storage_updated_at", "bot_sessions": "external_session_id external_session_audience memory_seen_seq"} {
		for _, field := range strings.Fields(fields) {
			if exists(t.Context(), a.db, "SELECT FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2", table, field) {
				t.Error(table, field)
			}
		}
	}
	for _, rule := range append(a.routes(), a.adminRoutes()...) {
		if strings.Contains(rule.Path, "/cloud") || strings.Contains(rule.Path, "token-usage") || strings.Contains(rule.Path, "chat-resources") {
			t.Fatal(rule.Path)
		}
	}
	for _, path := range []string{"/internal/v1/cloud-model/chat", "/internal/tools/save_memory", "/internal/cloud-node/users", "/internal/v1/approvals", "/internal/cloud-node/storage/check", "/internal/cloud-node/workers/example/admit", "/internal/v1/token-usage", "/internal/v1/cloud-proxy/chat/completions", "/internal/v1/cloud-proxy/v1/messages", "/internal/v1/cloud-storage/check", "/internal/v1/cloud-storage/lease", "/internal/v1/cloud-storage/release", "/internal/v1/device-tools/updated", "/internal/v1/authorization/check"} {
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 {
			t.Error(path, w.Code)
		}
	}
}
