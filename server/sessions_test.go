package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionTextUsesRuneBoundaries(t *testing.T) {
	if got := textPreview("  普通聊天中文  ", 4); got != "普通聊天" {
		t.Fatalf("unexpected preview: %q", got)
	}
	if got := sessionTitle("  "); got != "新会话" {
		t.Fatalf("unexpected default title: %q", got)
	}
}

func TestPlainChatDoesNotAuthorizeCallbacks(t *testing.T) {
	a := &app{calls: map[string]callContext{}}
	p := actor{Subject: "user", UserID: "user-id"}
	first := plainChatPayload(p, "bot", "one", "name", "persona", "", "", "hello")
	second := plainChatPayload(p, "bot", "two", "name", "persona", "", "", "hello")
	if first["session_key"] == second["session_key"] || first["session_key"] == digest(p.Subject+"|full|") {
		t.Fatal("ordinary conversation namespace must be independent")
	}
	if first["permission"] != "plain_chat" || len(a.calls) != 0 {
		t.Fatal("ordinary conversation must not grant capabilities")
	}
	// Ordinary chat payloads cannot call any privileged runtime tool.
	r := httptest.NewRequest(http.MethodPost, "/internal/tools/lookup_bots", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+first["token"].(string))
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.internalTool)).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected callback rejection, got %d", w.Code)
	}
}

func TestSessionContract(t *testing.T) {
	a := &app{}
	want := map[string]bool{
		"GET /api/v1/bots/{id}/sessions":     false,
		"POST /api/v1/bots/{id}/sessions":    false,
		"GET /api/v1/sessions/{id}/messages": false,
		"POST /api/v1/sessions/{id}/read":    false,
		"PATCH /api/v1/sessions/{id}/state":  false,
		"DELETE /api/v1/sessions/{id}":       false,
		"POST /api/v1/bots/{id}/chat":        false,
	}
	for _, r := range a.routes() {
		k := r.Method + " " + r.Path
		if _, ok := want[k]; ok {
			want[k] = true
		}
	}
	for k, found := range want {
		if !found {
			t.Errorf("missing route %s", k)
		}
	}
}

func TestPlainSessionPatchValidation(t *testing.T) {
	i := input{"status": []byte(`"idle"`), "needs_you": []byte(`false`), "has_unread": []byte(`true`), "title": []byte(`" 新标题 "`)}
	patch := parsePlainSessionPatch(i)
	if *patch.Status != "idle" || *patch.NeedsYou || !*patch.HasUnread || *patch.Title != "新标题" {
		t.Fatal("unexpected patch values")
	}
	for _, bad := range []input{{}, {"status": []byte(`"invalid"`)}, {"has_unread": []byte(`"true"`)}} {
		func() {
			defer func() {
				e, ok := recover().(apiError)
				if !ok || e.status != 400 {
					t.Error("expected invalid patch rejection")
				}
			}()
			parsePlainSessionPatch(bad)
		}()
	}
}
