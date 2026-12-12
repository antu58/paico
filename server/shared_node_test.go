package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedFuelIsBoundToOwningUserAndActiveCloudJob(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	owner, bot := reauditOwner(t, a)
	guest := a.initUser(ctx, "another-owner")
	job := reauditInsertWorker(a, owner, bot, "cloud", "pi", "running", "")
	secret := strings.Repeat("s", 32)
	t.Setenv("CLOUD_NODE_SECRET", secret)
	handler := recoverHTTP(a.nodeAuth(a.workerFuel, nil))
	request := func(token string) int {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.SetPathValue("id", job)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	if code := request(secret); code != 401 {
		t.Fatal(code)
	}
	if code := request(tenantNodeToken(secret, guest)); code != 403 {
		t.Fatal(code)
	}
	if code := request(tenantNodeToken(secret, owner.UserID)); code != 200 {
		t.Fatal(code)
	}
	exec(ctx, a.db, "UPDATE platform_cloud_agents SET enabled=false WHERE engine='pi'")
	if code := request(tenantNodeToken(secret, owner.UserID)); code != 409 {
		t.Fatal(code)
	}
	exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", job)
	if code := request(tenantNodeToken(secret, owner.UserID)); code != 403 {
		t.Fatal(code)
	}
}
