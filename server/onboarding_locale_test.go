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

	"github.com/antu58/paico/server/internal/region"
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
		if got := region.Negotiate(tc.fields, "") == region.Chinese; got != tc.zh {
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
	for _, tc := range []struct{ header, name string }{
		{"en-US,en;q=0.9", "Ella"}, {"en-GB;q=0.8,zh-CN;q=0.5", "Ella"}, {"zh-CN,en;q=0.9", "艾拉"}, {"", "艾拉"},
	} {
		sub := id()
		user := login(sub, tc.header)
		if exists(t.Context(), a.db, "SELECT FROM bots WHERE user_id=$1 UNION ALL SELECT FROM agent_nodes WHERE user_id=$1", user) {
			t.Fatal("unexpected auto-provisioning")
		}
		p := actor{Subject: sub, UserID: user, Expires: time.Now().Add(time.Hour)}
		a.connectTestHost(t, p)
		create := onboardingRequest(a, "POST", "/api/v1/bots/first", "createFirstPai", sub, strings.NewReader(`{"name":"`+tc.name+`","host_node_id":"fixture-host"}`))
		create.Header.Set("Accept-Language", tc.header)
		out := httptest.NewRecorder()
		a.auth("createFirstPai", a.firstPai)(out, create)
		if out.Code != 201 {
			t.Fatal(out.Code)
		}
		var bot, name, summary, persona string
		read := func() {
			t.Helper()
			err := a.db.QueryRow("SELECT id,name,summary,persona FROM bots WHERE user_id=$1 AND kind='secretary' AND host_node_id='fixture-host'", user).Scan(&bot, &name, &summary, &persona)
			if err != nil {
				t.Fatal(err)
			}
		}
		read()
		if name != tc.name {
			t.Fatal(name)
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
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("Core created SOUL")
		}
		r := onboardingRequest(a, http.MethodPatch, "/api/v1/bots/"+bot, "updateBot", sub, strings.NewReader(`{"name":"My Pai","summary":"My summary"}`))
		r.SetPathValue("id", bot)
		w := httptest.NewRecorder()
		a.auth("updateBot", func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") })(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		other := "en"
		if tc.name == "Ella" {
			other = "zh"
		}
		if login(sub, other) != user {
			t.Fatal("account changed")
		}
		read()
		if _, err := os.Stat(file); !os.IsNotExist(err) || name != "My Pai" || summary != "My summary" || persona != originalPersona {
			t.Fatal("existing account was reseeded")
		}
	}
}
