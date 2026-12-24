package main

import "testing"

func TestWorkspaceOnboardingGuide(t *testing.T) {
	a := platformTestApp(t)
	const base = "/api/v1/workspace"
	const guide = "show_onboarding_guide"
	snapshot := func(subject string) map[string]any {
		return platformObject(t, callPlatformAs(t, a, subject, "GET", base, "workspaceSnapshot", "", false, 200))
	}
	register := func(kind string) {
		callPlatformAs(t, a, kind, "POST", "/api/v1/nodes/register-device", "registerDevice",
			`{"node_id":"device","name":"Device","device_type":"`+kind+`"}`, false, 200)
	}
	for _, kind := range []string{"desktop", "server", "ios", "android"} {
		if snapshot(kind)[guide] != true {
			t.Fatal("new account", kind)
		}
		register(kind)
		if snapshot(kind)[guide] != true {
			t.Fatal("unconfigured device", kind)
		}
		callPlatformAs(t, a, kind, "DELETE", "/api/v1/nodes/device", "deleteNode", "", false, 204)
		if snapshot(kind)[guide] != true {
			t.Fatal("removed device", kind)
		}
	}

	patch := func(body string, code int) map[string]any {
		return platformObject(t, callPlatformAs(t, a, "ios", "PATCH", base+"/onboarding", "dismissOnboarding", body, false, code))
	}
	for _, body := range []string{`{}`, `{"dismissed":false}`, `{"dismissed":"true"}`, `{"dismissed":true,"user_id":"android"}`} {
		patch(body, 400)
	}
	before := snapshot("ios")
	if before[guide] != true {
		t.Fatal("invalid patch dismissed guide")
	}
	for range 2 {
		if v := patch(`{"dismissed":true}`, 200); len(v) != 1 || v[guide] != false {
			t.Fatal(v)
		}
	}
	after := snapshot("ios")
	if after[guide] != false || after["onboarding"].(map[string]any)["stage"] != "host_required" || snapshot("android")[guide] != true {
		t.Fatal("dismissal changed device history or another account")
	}
	delta := platformObject(t, callPlatformAs(t, a, "ios", "GET", base+"/delta?since="+before["cursor"].(string), "workspaceDelta", "", false, 200))
	if delta[guide] != false || delta["resync_required"] != false || delta["profile"] == nil {
		t.Fatal("missing guide invalidation", delta)
	}
	if !exists(t.Context(), a.db, `SELECT FROM event_outbox WHERE user_id=(SELECT id FROM users WHERE subject='ios') AND type='profile.updated' HAVING count(*)=1`) {
		t.Fatal("expected one profile event")
	}
}
