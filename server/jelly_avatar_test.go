package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func jellyFixture(t *testing.T, size int) string {
	t.Helper()
	pic := image.NewNRGBA(image.Rect(0, 0, size, size))
	var buf bytes.Buffer
	if err := png.Encode(&buf, pic); err != nil {
		t.Fatal(err)
	}
	return "jelly:1:138883:8:-3300:-1600:" + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestJellyValidation(t *testing.T) {
	v := jellyFixture(t, 128)
	if !validJellyAvatar(v, false) || !validJellyAvatar(strings.Replace(v, "138883", "6068DE", 1), true) {
		t.Fatal("valid photo rejected")
	}
	for _, bad := range []string{v + "AAAA", v[:len(v)-4], v + "\n", jellyFixture(t, 127), strings.Repeat("A", maxJellyAvatar+1),
		strings.Replace(v, "138883", "6068DE", 1), strings.Replace(v, ":8:", ":9:", 1), strings.Replace(v, "3300", "18001", 1), strings.Replace(v, "1600", "9001", 1), strings.Replace(v, "1:", "2:", 1)} {
		if validJellyAvatar(bad, false) {
			t.Fatal("invalid photo accepted")
		}
	}
}

func TestJellyProfile(t *testing.T) {
	a := platformTestApp(t)
	a.testOwner(t, "platform-owner")
	v := jellyFixture(t, 128)
	created := platformObject(t, callPlatform(t, a, "POST", "/api/v1/bots", "create_bots", `{"host_node_id":"fixture-host","name":"Jelly","purpose":"Help","idempotency_key":"jelly","avatar":"`+v+`"}`, false, 201))
	if created["avatar"] != v || created["avatar_file_id"] != a.avatars.catalog[defaultBotAvatarID].FileID {
		t.Fatal("photo or legacy fallback missing")
	}
	path := "/api/v1/bots/" + created["id"].(string)
	cursor := platformObject(t, callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200))["cursor"].(string)
	updated := strings.Replace(v, "3300", "2710", 1)
	callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":"`+updated+`"}`, false, 200)
	callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":"`+strings.Replace(v, "138883", "6068DE", 1)+`"}`, false, 400)
	delta := callPlatform(t, a, "GET", "/api/v1/workspace/delta?since="+url.QueryEscape(cursor), "workspaceDelta", "", false, 200)
	if !strings.Contains(delta.Body.String(), updated) {
		t.Fatal("missing photo in workspace delta")
	}
	callPlatformAs(t, a, "other-owner", "PATCH", path, "update_bots", `{"avatar":"mascot:cat"}`, false, 404)
	if platformObject(t, callPlatform(t, a, "GET", path, "get_bots", "", false, 200))["avatar"] != updated {
		t.Fatal("unexpected photo after failed edits")
	}
	if !strings.Contains(callPlatform(t, a, "GET", "/api/v1/bots", "list_bots", "", false, 200).Body.String(), updated) {
		t.Fatal("missing photo in list")
	}
	if platformObject(t, callPlatform(t, a, "PATCH", path, "update_bots", `{"avatar":"mascot:H1"}`, false, 200))["avatar"] != "mascot:cat" {
		t.Fatal("legacy alias not restored")
	}
}

func TestJellyFirstPai(t *testing.T) {
	a := platformTestApp(t)
	sub := id()
	login := onboardingRequest(a, "GET", "/api/me", "me", sub, nil)
	var user string
	a.auth("me", func(_ http.ResponseWriter, r *http.Request) { user = who(r).UserID })(httptest.NewRecorder(), login)
	a.connectTestHost(t, actor{Subject: sub, UserID: user, Expires: time.Now().Add(time.Hour)})
	invalid := callPlatformAs(t, a, sub, "POST", "/api/v1/bots/first", "createFirstPai", `{"name":"Ella","host_node_id":"fixture-host","avatar":"jelly:bad"}`, false, 400)
	if platformObject(t, invalid)["code"] != "INVALID_INPUT" {
		t.Fatal("invalid first avatar must allow correction")
	}
	photo := strings.Replace(jellyFixture(t, 128), "138883", "6068DE", 1)
	callPlatformAs(t, a, sub, "POST", "/api/v1/bots", "create_bots", `{"name":"Member","purpose":"Help","idempotency_key":"member","host_node_id":"fixture-host","avatar":"`+photo+`"}`, false, 400)
	for i, code := range []int{201, 200, 409} {
		avatar := photo
		if i == 2 {
			avatar = "mascot:ella"
		}
		body := `{"name":"Ella","host_node_id":"fixture-host","avatar":"` + avatar + `"}`
		out := callPlatformAs(t, a, sub, "POST", "/api/v1/bots/first", "createFirstPai", body, false, code)
		if i < 2 && !strings.Contains(out.Body.String(), photo) {
			t.Fatal("missing photo on first creation or retry")
		}
	}
}
