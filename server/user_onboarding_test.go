package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWelcomeFirstLoginMatrix(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	for _, language := range []string{"zh-CN", "en-US"} {
		for _, tc := range []struct{ client, zh, en string }{
			{"desktop", "iOS / Android", "iOS or Android"}, {"ios", "Mac / Windows / Linux", "Mac, Windows, or Linux"},
			{"android", "Mac / Windows / Linux", "Mac, Windows, or Linux"}, {"web", "三端进度实时同步", "All three stay in sync"},
			{"", "三端进度实时同步", "All three stay in sync"}, {"Desktop", "三端进度实时同步", "All three stay in sync"},
		} {
			t.Run(language+"/"+tc.client, func(t *testing.T) {
				r := onboardingRequest(a, "GET", "/api/me", "me", id(), nil)
				r.Header.Set("Accept-Language", language)
				if tc.client != "" {
					r.Header.Set("X-Skiff-Client", tc.client)
				}
				var user, session, title, body string
				login := func() {
					a.auth("me", func(_ http.ResponseWriter, r *http.Request) { user = who(r).UserID })(httptest.NewRecorder(), r)
				}
				login()
				must(a.db.QueryRowContext(ctx, `SELECT s.id,s.title,m.content FROM bot_sessions s JOIN bots b ON b.id=s.bot_id JOIN session_messages m ON m.session_id=s.id
				 WHERE s.user_id=$1 AND b.kind='secretary' AND b.is_protected AND m.role='assistant' AND s.has_unread AND s.unread_count=1 AND NOT s.title_customized`, user).Scan(&session, &title, &body))
				wantTitle, hint := "欢迎使用派派协作", tc.zh
				if language == "en-US" {
					wantTitle, hint = "Welcome to PaiCo", tc.en
				}
				if lines := len(strings.Split(body, "\n")); title != wantTitle || !strings.Contains(body, hint) || lines < 4 || lines > 6 {
					t.Fatalf("wrong welcome: %s\n%s", title, body)
				}
				r.Header.Set("Accept-Language", "fr")
				r.Header.Set("X-Skiff-Client", "web")
				login()
				if !exists(ctx, a.db, `SELECT FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.user_id=$1 HAVING count(*)=1 AND bool_and(m.content=$2)`, user, body) {
					t.Fatal("login changed the welcome")
				}
				exec(ctx, a.db, "UPDATE bot_sessions SET closed_at=now() WHERE id=$1", session)
				login()
				if !exists(ctx, a.db, `SELECT FROM bot_sessions WHERE user_id=$1 HAVING count(*)=1 AND bool_and(closed_at IS NOT NULL)`, user) {
					t.Fatal("login reopened the welcome")
				}
				exec(ctx, a.db, "DELETE FROM bot_sessions WHERE id=$1", session)
				login()
				if exists(ctx, a.db, "SELECT FROM bot_sessions WHERE user_id=$1", user) {
					t.Fatal("login recreated a deleted welcome")
				}
			})
		}
	}
}

func TestDesktopJoinUsesOnlyPristineWelcome(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	for _, state := range []string{"pristine", "user message", "queued", "another assistant", "expired", "closed", "deleting", "deleted"} {
		t.Run(state, func(t *testing.T) {
			user := a.initUser(ctx, id())
			var session string
			must(a.db.QueryRow("SELECT id FROM bot_sessions WHERE user_id=$1", user).Scan(&session))
			switch state {
			case "user message", "queued", "another assistant":
				role, status := "user", "sent"
				if state == "queued" {
					status = "queued"
				}
				if state == "another assistant" {
					role = "assistant"
				}
				exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,status,content) VALUES($1,$2,$3,$4,'hello')", id(), session, role, status)
			case "expired":
				exec(ctx, a.db, "UPDATE bot_sessions SET created_at=now()-interval '16 minutes' WHERE id=$1", session)
			case "closed":
				exec(ctx, a.db, "UPDATE bot_sessions SET closed_at=now() WHERE id=$1", session)
			case "deleting":
				exec(ctx, a.db, "UPDATE bot_sessions SET deleting_at=now() WHERE id=$1", session)
			case "deleted":
				exec(ctx, a.db, "DELETE FROM bot_sessions WHERE id=$1", session)
			}
			now := time.Now()
			e := DomainEvent{MessageID: id(), Source: domainEventSource, Type: "device.joined", Subject: "skiff.events.device.joined", OccurredAt: now, UserID: user, Data: []byte(`{"node_id":"desk","device_type":"desktop","name":"Desk","discovered":["codex"]}`)}
			tx(ctx, a.db, func(t *sql.Tx) { DomainEventRouter{a, time.Minute}.Route(ctx, t, e, now) })
			var target, title string
			must(a.db.QueryRow(`SELECT s.id,s.title FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.user_id=$1 AND m.status='queued' AND m.queue_input->'source'->>'kind'='business_event'`, user).Scan(&target, &title))
			if (target == session) != (state == "pristine") || (target != session && title != "新设备加入") {
				t.Fatal("incorrect event destination", state, target, title)
			}
		})
	}
}

func TestUserOnboardingOrdinarySkillLifecycle(t *testing.T) {
	// The fixture provisions packaged skills for an already-existing workspace.
	f := newEllaFixture(t)
	var key, body string
	must(f.a.db.QueryRow(`SELECT s.id,v.content FROM skills s JOIN skill_versions v ON v.skill_id=s.id WHERE s.user_id=$1 AND s.name='user-onboarding' AND s.builtin AND s.builtin_mountable`, f.p.UserID).Scan(&key, &body))
	// Force a role/tag match to exercise the new-Pai recommendation path too.
	exec(f.ctx, f.a.db, `UPDATE skills SET tags=ARRAY['设计'] WHERE id=$1`, key)
	f.tool(f.sender, "create_pai", createPaiArgs(), 201)
	checkAbsent := func() {
		t.Helper()
		if exists(f.ctx, f.a.db, "SELECT FROM bot_skills WHERE user_id=$1 AND skill_id=$2", f.p.UserID, key) {
			t.Fatal("unexpected automatic onboarding mount")
		}
	}
	checkAbsent()
	mounted := f.tool(f.sender, "mount_skill", map[string]any{"skill_id": key}, 200)
	if mounted["mounted"] != true || mounted["name"] != "user-onboarding" || mounted["description"] != "新用户上手引导" || mounted["version"] != float64(1) || body == "" || mounted["content"] != body {
		t.Fatal("mount did not return the packaged version")
	}
	f.fact("SELECT FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", f.p.UserID, f.bots[0], key)
	f.tool(f.sender, "unmount_skill", map[string]any{"skill_id": key}, 200)
	f.a.refreshBuiltinSkills(f.ctx)
	checkAbsent()
}
