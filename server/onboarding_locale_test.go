package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/resource"
)

func TestOnboardingLanguage(t *testing.T) {
	for _, tc := range []struct {
		fields []string
		zh     bool
	}{
		{nil, true}, {[]string{" \t, ,*"}, true},
		{[]string{"en-US,en;q=0.9"}, false}, {[]string{"en-GB;q=0.8,zh-CN;q=0.5"}, false},
		{[]string{"zh-CN,en;q=0.9"}, true}, {[]string{"ja,zh-HK"}, false},
		{[]string{"en;q=0.8", " ZH-Hans-TW ; Q=0.900\t"}, true},
		{[]string{"en;q=0,zh-HK;q=0.001"}, true}, {[]string{"zh;q=0.000,en;q=1.000"}, false},
		{[]string{"en;q=1.1,ja;q=.9,en--US,zh_HK,fr;q=+1,de;q=0.1234,es;q=NaN,fi;q=1;q=1, zh-TW;q=0.1"}, true},
		{[]string{"*;q=1,ja;q=0.5"}, false}, {[]string{"zh;q=0, *"}, false},
	} {
		if got := onboardingChinese(tc.fields); got != tc.zh {
			t.Errorf("onboardingChinese(%q) = %t, want %t", tc.fields, got, tc.zh)
		}
	}
}

func onboardingRequest(a *app, method, path, operation, subject string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, path, body)
	r.RemoteAddr = a.gatewayIP + ":1234"
	for key, value := range map[string]string{
		"X-Gateway-Authenticated": "true", "X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": operation,
		"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": a.issuer,
		"X-User-Subject": subject, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
	} {
		r.Header.Set(key, value)
	}
	return r
}

// A desktop model preflight can beat the first /api/me request. Exercise the
// real resource -> Core hop, not just its header construction.
func TestResourceFirstUsePreservesLanguage(t *testing.T) {
	a := platformTestApp(t)
	core := httptest.NewServer(http.HandlerFunc(a.resourceUser))
	defer core.Close()
	service := resource.New(t.Context(), a.db, resource.Config{
		Secret: a.resource.secret, EncryptionKey: strings.Repeat("e", 32), Issuer: a.issuer, GatewayIP: a.gatewayIP, CoreURL: core.URL,
	})
	r := onboardingRequest(a, http.MethodGet, "/api/v1/llm/v1/models", "listManagedModels", "preflight", nil)
	r.Header.Set("X-Skiff-Client", "desktop")
	r.Header.Add("Accept-Language", "zh-TW;q=0.5")
	r.Header.Add("Accept-Language", "en-GB;q=0.8")
	w := httptest.NewRecorder()
	service.Handler().ServeHTTP(w, r)
	if !exists(t.Context(), a.db, "SELECT 1 FROM bots b JOIN users u ON b.user_id=u.id JOIN bot_sessions s ON s.bot_id=b.id JOIN session_messages m ON m.session_id=s.id WHERE u.subject='preflight' AND b.name='Ella' AND b.kind='secretary' AND s.title='Welcome to PaiCo' AND m.content LIKE '%iOS or Android%'") {
		t.Fatalf("resource preflight did not create Ella (HTTP %d)", w.Code)
	}
}

func TestFirstAuthenticatedRequestSeedsProfileOnlyOnce(t *testing.T) {
	a := platformTestApp(t)
	login := func(subject, header string) string {
		r := onboardingRequest(a, http.MethodGet, "/api/me", "me", subject, nil)
		if header != "" {
			r.Header.Set("Accept-Language", header)
		}
		var user string
		a.auth("me", func(_ http.ResponseWriter, r *http.Request) { user = who(r).UserID })(httptest.NewRecorder(), r)
		return user
	}
	for _, tc := range []struct{ header, name, cloud, agent string }{
		{"en-US,en;q=0.9", "Ella", "Cloud Computer", "Default"}, {"en-GB;q=0.8,zh-CN;q=0.5", "Ella", "Cloud Computer", "Default"},
		{"zh-CN,en;q=0.9", "艾拉", "云电脑", "默认"}, {"", "艾拉", "云电脑", "默认"},
	} {
		sub := id()
		user := login(sub, tc.header)
		var bot, name, summary, persona, cloud, agent string
		read := func() {
			t.Helper()
			err := a.db.QueryRow(`SELECT b.id,b.name,b.summary,b.persona,n.name,p.name FROM bots b JOIN agent_nodes n ON n.user_id=b.user_id AND n.id='cloud' JOIN node_agents p ON p.user_id=n.user_id AND p.node_id=n.id AND p.engine='pi' WHERE b.user_id=$1 AND b.kind='secretary'`, user).Scan(&bot, &name, &summary, &persona, &cloud, &agent)
			if err != nil {
				t.Fatal(err)
			}
		}
		read()
		if name != tc.name || cloud != tc.cloud || agent != tc.agent {
			t.Fatalf("%q: %q, %q, %q", tc.header, name, cloud, agent)
		}
		intro, identity := "我是你的默认派派", "我是艾拉，派派协作（PaiCo）"
		if tc.name == "Ella" {
			intro, identity = "I'm your default Pai", "I'm Ella, your default Pai in PaiCo."
		}
		if !strings.HasPrefix(summary, intro) || len([]rune(summary)) > 120 || !strings.HasPrefix(persona, identity) {
			t.Fatalf("unexpected profile %q, %q", summary, persona)
		}
		originalPersona := persona
		file := filepath.Join(a.root, user, "bots", bot, "SOUL.md")
		soul, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(soul), name) || !strings.Contains(string(soul), summary) || !strings.Contains(string(soul), persona) {
			t.Fatalf("unexpected SOUL.md: %s, %v", soul, err)
		}
		r := onboardingRequest(a, http.MethodPatch, "/api/v1/bots/"+bot, "updateBot", sub, strings.NewReader(`{"name":"My Pai","summary":"My summary"}`))
		r.SetPathValue("id", bot)
		w := httptest.NewRecorder()
		a.auth("updateBot", func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") })(w, r)
		soul, err = os.ReadFile(file)
		if err != nil || w.Code != 200 || !strings.Contains(string(soul), "My summary") {
			t.Fatalf("profile edit failed: HTTP %d, %v", w.Code, err)
		}
		other := "en"
		if tc.name == "Ella" {
			other = "zh"
		}
		if login(sub, other) != user {
			t.Fatal("account changed")
		}
		read()
		after, err := os.ReadFile(file)
		if err != nil || string(after) != string(soul) || name != "My Pai" || summary != "My summary" || persona != originalPersona || cloud != tc.cloud || agent != tc.agent {
			t.Fatal("existing account was reseeded")
		}
	}
}
