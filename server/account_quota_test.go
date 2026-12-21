package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func Test660PersonalQuota(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	tenant := a.initUser(ctx, "platform-owner")
	user := providerPool
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("d", 64))
	google := id()
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=jsonb_build_object('google_binding',$2::text) WHERE id=$1`, user, google)
	login := func(binding string) {
		ticket := a.issueModelLease(&modelLease{User: user, Account: codexAccount, Binding: binding, Login: true})
		data := a.modelPacket(ticket, "login").Seal(nil, nil, []byte(`{"type":"oauth","access":"fixture"}`), nil)
		req := httptest.NewRequest("POST", "/internal/v1/cloud-model/login", bytes.NewReader(mustJSON(data)))
		req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
		req.Header.Set("X-Model-Lease", ticket)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal("login", w.Code)
		}
	}
	var probes atomic.Int32
	release := make(chan struct{})
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		snapshot := protocol.AgentQuota{Scope: "user", UpdatedAt: &now, Windows: []protocol.QuotaWindow{{Name: "5小时窗口", UsedPercent: telemetryPtr(0.)}}}
		switch r.URL.Path {
		case "/chat":
			req := httptest.NewRequest("POST", "/internal/v1/cloud-model/material", nil)
			req.Header.Set("Authorization", r.Header.Get("Authorization"))
			req.Header.Set("X-Model-Lease", r.Header.Get("X-Model-Lease"))
			result := httptest.NewRecorder()
			a.handler().ServeHTTP(result, req)
			if result.Code != 200 {
				t.Error("missing authorized quota owner")
			}
			jsonOut(w, 200, map[string]any{"text": "ok", "account_quota": snapshot})
		case "/internal/user-cli/probe":
			p := protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Runnable: true}
			jsonOut(w, 200, cliCatalog{Google: &cliEngine{p, true}, Binding: google})
		case "/internal/user-cli/usage":
			probes.Add(1)
			var in map[string]string
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["user_id"] != user || in["binding"] != google {
				t.Error("wrong Google binding")
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			snapshot.Windows[0].Group = "Gemini Models"
			jsonOut(w, 200, snapshot)
		default:
			w.WriteHeader(404)
		}
	}))
	defer rt.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	a.runtimeURL = rt.URL
	login("")
	rec, _ := loadAccount(ctx, a.db, user, codexAccount, false)
	list := func() map[string]modelAccount {
		w := callPlatform(t, a, "GET", providerRoot, "", "", true, 200)
		var body struct{ Accounts []modelAccount }
		var legacy struct{ Accounts []struct{ ID string } }
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || json.Unmarshal(w.Body.Bytes(), &legacy) != nil || len(legacy.Accounts) != 7 {
			t.Fatal("broken catalog")
		}
		out := map[string]modelAccount{}
		for _, item := range body.Accounts {
			out[item.ID] = item
		}
		return out
	}
	before := list()
	if before[googleID].Quota != nil || before[codexAccount].Quota != nil {
		t.Fatal("invented cold quota")
	}
	_, err := a.runtimeRequest(ctx, "/chat", map[string]any{"user_id": tenant, "account_id": codexAccount, "account_binding": rec.Binding, "model": "fixture", "engine": "pi"})
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		q := list()[codexAccount].Quota
		if q == nil || q.Scope != "user" || *q.Windows[0].UsedPercent != 0 {
			t.Fatal("lost zero usage")
		}
	}
	close(release)
	for deadline := time.Now().Add(time.Second); ; {
		q := list()[googleID].Quota
		if q != nil && q.Windows[0].Group == "Gemini Models" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("personal Google quota unavailable")
		}
		time.Sleep(time.Millisecond * 10)
	}
	if probes.Load() != 1 {
		t.Fatal("duplicate usage requests")
	}
	for _, endpoint := range [][2]string{{directoryRoot, "listUserCloudAgents"}, {"/api/v1/chat-resources", "listChatResources"}, {"/api/v1/nodes/cloud/agents", "listNodeAgents"}, {"/api/v1/nodes", "listAgents"}, {"/api/v1/workspace", "workspaceSnapshot"}} {
		body := callPlatform(t, a, "GET", endpoint[0], endpoint[1], "", false, 200).Body.String()
		for _, field := range []string{`"used_percent"`, `"remaining_percent"`, "Gemini Models", `"account_quota"`} {
			if strings.Contains(body, field) {
				t.Fatalf("cloud quota in %s", endpoint[0])
			}
		}
	}
	login(rec.Binding)
	if _, ok := a.accountQuotas.Load(before[codexAccount].Revision); ok || list()[codexAccount].Quota != nil {
		t.Fatal("new binding inherited previous quota")
	}
	revision := list()[codexAccount].Revision
	callPlatform(t, a, "DELETE", providerRoot+"/"+codexAccount+"?confirm="+revision, "deleteUserCloudAgent", "", true, 204)
	if _, ok := a.accountQuotas.Load(revision); ok || list()[codexAccount].Quota != nil {
		t.Fatal("deleted account retained quota")
	}
}

func Test660QuotaFence(t *testing.T) {
	a := &app{}
	user := id()
	rev := cloudRevision(user, codexAccount, id(), 1)
	slot := a.quotaSlot(user, rev)
	now := time.Now()
	past := now.Add(-time.Second)
	q := &protocol.AgentQuota{Label: "private", Summary: "private", UpdatedAt: &now, Windows: []protocol.QuotaWindow{{Name: "5小时窗口", UsedPercent: telemetryPtr(100.)}, {Name: "7天窗口", UsedPercent: telemetryPtr(30.), ResetsAt: &past}}}
	a.saveAccountQuota(user, rev, slot, q, false)
	if slot.value == nil || len(slot.value.Windows) != 1 || slot.value.Label != "" || slot.value.Summary != "" {
		t.Fatal("invalid projection")
	}
	for _, other := range []string{cloudRevision(id(), codexAccount, id(), 1), cloudRevision(user, googleID, id(), 1), cloudRevision(user, codexAccount, id(), 2)} {
		account := modelAccount{ID: codexAccount, Status: "ready", Revision: other}
		a.projectAccountQuota(user, "", &account)
		if account.Quota != nil {
			t.Fatal("another owner, provider or binding inherited quota")
		}
	}
	late := now.Add(-time.Minute)
	a.saveAccountQuota(user, rev, slot, &protocol.AgentQuota{UpdatedAt: &late, Windows: []protocol.QuotaWindow{{Name: "7天窗口", UsedPercent: telemetryPtr(13.)}}}, false)
	if *slot.value.Windows[0].UsedPercent != 100 {
		t.Fatal("out-of-order snapshot won")
	}
	a.projectAccountQuota(user, "", &modelAccount{ID: codexAccount, Revision: rev, Status: "reauth"})
	a.saveAccountQuota(user, rev, slot, q, false)
	if _, ok := a.accountQuotas.Load(rev); ok {
		t.Fatal("stale result resurrected quota")
	}
}
