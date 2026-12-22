package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func Test649ChatGPTCallback(t *testing.T) {
	methods := loginFor("oauth_openai-codex").methods
	if len(methods) != 2 || methods[0] != "device_code" || methods[1] != "browser" {
		t.Fatal("expected device login first and browser fallback")
	}
	sid, user := id(), id()
	const callback = "http://localhost:1455/auth/callback?code=fixture&state=example"
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		must(json.NewDecoder(r.Body).Decode(&body))
		if r.RequestURI != "/internal/user-cli/login/"+sid+"/callback" || body["callback"] != callback || body["user_id"] != user {
			t.Error("callback must be scoped and forwarded only in body")
		}
		jsonOut(w, 200, map[string]any{"session_id": sid, "provider": "openai-codex", "status": "completed",
			"flow": "callback_url", "auth_url": callback, "user_code": "private", "callback": callback})
	}))
	defer rt.Close()
	a := &app{runtimeURL: rt.URL, runtimeSecret: strings.Repeat("r", 32)}
	req := httptest.NewRequest("POST", "/api/v1/cloud/agents/login/"+sid+"/callback", strings.NewReader(`{"callback":"`+callback+`"}`))
	req.SetPathValue("session_id", sid)
	w := httptest.NewRecorder()
	a.loginAPI(w, req, user, "")
	v := platformObject(t, w)
	if w.Code != 200 || v["status"] != "completed" || len(v) != 3 {
		t.Fatal("terminal DTO must include only id, status and expiry")
	}
}
