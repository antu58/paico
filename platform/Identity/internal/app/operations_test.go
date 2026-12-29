package app

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOperationsRoles(t *testing.T) {
	f := newInviteFixture(t)
	u, token := directInteractiveUserAccessToken(t, f.App, false)
	path := f.base + "/admin/users/" + u.ID + "/roles"
	all := map[string]any{"roles": []string{"model", "sales", "release"}}
	userJSON(t, "PUT", path, f.admin, all, 200)
	for _, p := range []string{path, f.base + "/api/me", f.base + "/oauth2/userinfo"} {
		tok := token
		if p == path {
			tok = f.admin
		}
		data := userJSON(t, "GET", p, tok, nil, 200)
		if !bytes.Contains(data, []byte(`["model","release","sales"]`)) || bytes.Contains(data, []byte(`"is_admin":true`)) {
			t.Fatal("wrong roles", p)
		}
	}
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM admin_audit_logs WHERE resource_id=$1 AND resource_type='app_roles' AND actor_user_id IS NOT NULL", u.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal("audit", count, err)
	}
	for _, v := range []any{nil, []string{"sales", "sales"}, []string{"admin"}} {
		userJSON(t, "PUT", path, f.admin, map[string]any{"roles": v}, 400)
	}
	for _, p := range []string{path, f.base + "/admin/users", f.base + "/admin/users/" + u.ID + "/personal-access-tokens"} {
		userJSON(t, "GET", p, token, nil, 403)
	}
	userJSON(t, "PUT", path, token, all, 403)
	userJSON(t, "PUT", f.base+"/admin/registration-policy", token, nil, 403)
	picker := userJSON(t, "GET", f.base+"/admin/subscribers", token, nil, 200)
	if !bytes.Contains(picker, []byte(u.Subject)) || bytes.Contains(picker, []byte(u.Email)) || bytes.Contains(picker, []byte("is_admin")) {
		t.Fatal("unsafe subscriber projection")
	}
	invites := f.base + "/admin/invite-codes"
	id := inviteJSON[inviteResult](t, userJSON(t, "POST", invites, token, map[string]int{"max_uses": 2}, 201)).ID
	userJSON(t, "GET", invites, token, nil, 200)
	userJSON(t, "GET", invites+"/"+id+"/uses", token, nil, 200)
	userJSON(t, "POST", invites+"/"+id+"/revoke", token, nil, 200)
	userJSON(t, "PUT", path, f.admin, map[string]any{"roles": []string{}}, 200)
	userJSON(t, "GET", invites, token, nil, 401)
	if bytes.Contains(userJSON(t, "GET", f.base+"/oauth2/userinfo", token, nil, 200), []byte("sales")) {
		t.Fatal("stale role")
	}
	admin, err := f.store.AccessToken(f.admin, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.redis.Del(context.Background(), f.store.redisKey("recent_authentication", admin.UserID, admin.SessionFamilyID)).Err(); err != nil {
		t.Fatal(err)
	}
	userJSON(t, "GET", path, f.admin, nil, 428)
	userJSON(t, "PUT", path, f.admin, all, 428)
}

func TestOperationsTokenBinding(t *testing.T) {
	f := newInviteFixture(t)
	u, raw := directInteractiveUserAccessToken(t, f.App, false)
	if _, err := f.store.db.Exec("INSERT INTO user_app_roles VALUES ($1,'paico','sales')", u.ID); err != nil {
		t.Fatal(err)
	}
	token, err := f.store.AccessToken(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []func(*AccessToken){
		func(v *AccessToken) { v.ClientID = "workspace"; v.Audience = v.ClientID },
		func(v *AccessToken) { v.Audience = "workspace" },
		func(v *AccessToken) { v.CredentialType = "personal_access_token" },
		func(v *AccessToken) { v.SessionFamilyID = "" },
		func(v *AccessToken) { v.UserID = "other" },
		func(v *AccessToken) { v.Scope = nil },
	} {
		v := token
		wrong(&v)
		if roles, err := f.operationsRoles(u, v); err != nil || len(roles) != 0 {
			t.Fatal("role leaked outside account session")
		}
	}
}
func TestOperationsSession(t *testing.T) {
	a, cookie, s := renewalFixture(t)
	check := func(path string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/internal/"+path, nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: cookie})
		}
		w := httptest.NewRecorder()
		a.InternalRoutes().ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
			t.Fatal(path, w.Code, want)
		}
		public := httptest.NewRecorder()
		a.Routes().ServeHTTP(public, r)
		if public.Code != 404 {
			t.Fatal("issuer exposed probe")
		}
	}
	exec := func(query string) {
		if _, err := a.store.db.Exec(query, s.UserID); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE users SET is_admin=false WHERE id=$1")
	root, release := "app-session/paico/operations", "app-session/paico/releases"
	check(root, 403)
	exec("INSERT INTO user_app_roles VALUES ($1,'paico','model'),($1,'paico','sales')")
	check(root, 204)
	check(release, 403)
	check("admin-session", 403)
	exec("INSERT INTO user_app_roles VALUES ($1,'paico','release')")
	check(release, 204)
	exec("UPDATE users SET disabled=true WHERE id=$1")
	check(root, 403)
	check(release, 403)
	exec("UPDATE users SET disabled=false WHERE id=$1")
	exec("DELETE FROM user_app_roles WHERE user_id=$1")
	check(root, 403)
	check(release, 403)
	exec("UPDATE users SET is_admin=true WHERE id=$1")
	check(root, 204)
	check(release, 204)
	cookie = ""
	check(root, 401)
	check(release, 401)
}
