package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

func TestBilingualSystemEvents(t *testing.T) {
	for _, reason := range []string{"DEVICE_WRITE_FAILED", "DEVICE_SANDBOX_FAILED", "DEVICE_APPROVAL_REQUIRED", "agent execution failed", "执行器未返回有效结果", "设备实时进度暂不可用", "正在准备任务和技能", "缺少可核实的主人原话或设备终态", "已锁定长期记忆"} {
		en, zh := deviceFailure(region.English, reason), deviceFailure(region.Chinese, reason)
		if containsHan(en) || !containsHan(zh) || en == "" {
			t.Errorf("unlocalized reason %s", reason)
		}
	}
	for _, title := range []string{"云电脑访问受限", "需要本机目录访问权限", "确认本次工作目录", "待执行任务过多"} {
		q := protocol.WorkerQuestionPayload{Title: title, Options: []protocol.WorkerOption{{ID: "cancel", Label: "取消"}}}
		localizeDeviceQuestion(region.English, &q)
		if containsHan(string(mustJSON(q))) || q.Options[0].ID != "cancel" {
			t.Error("device question")
		}
	}
	if progressText(region.English, "修改文件: a.go") != "Editing file: a.go" {
		t.Error("missing file name")
	}
	for code, c := range transferReasons {
		if containsHan(c.en) || !containsHan(c.zh) || code != "canceled" && transferCode(code) != code {
			t.Errorf("invalid transfer code %s", code)
		}
	}
}

func TestRegionalWorkspace(t *testing.T) {
	for _, us := range []bool{true, false} {
		locale, zone, name := "zh-CN", "Asia/Shanghai", "艾拉"
		if us {
			locale, zone, name = "en-US", "America/Los_Angeles", "Ella"
		}
		t.Run(locale, func(t *testing.T) {
			t.Setenv("PAICO_DEFAULT_LOCALE", locale)
			t.Setenv("PAICO_DEFAULT_TIMEZONE", zone)
			t.Setenv("SKIFF_SCHEDULE_JITTER_SECONDS", "0")
			a := platformTestApp(t)
			ctx := context.Background()
			sub := id()
			english := us
			call := func(method, path, operation, lang, body string, status int) string {
				r := onboardingRequest(a, method, path, operation, sub, strings.NewReader(body))
				if lang != "" {
					r.Header.Set("Accept-Language", lang)
				}
				w := httptest.NewRecorder()
				a.handler().ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s returned %d, want %d: %.160s", operation, w.Code, status, w.Body.String())
				}
				raw := w.Body.String()
				if english && lang != "zh" && containsHan(raw) {
					t.Fatalf("%s leaked Chinese in English mode", operation)
				}
				return raw
			}
			const path = "/api/v1/me/profile"
			raw := call("GET", path, "getUserProfile", "", "", 200)
			var profile userProfile
			must(json.Unmarshal([]byte(raw), &profile))
			if profile.DefaultLocale != locale || profile.DefaultTimezone != zone || profile.PreferredLocale != nil {
				t.Fatal("incorrect regional defaults")
			}
			p := actor{UserID: profile.UserID, Subject: sub, Expires: time.Now().Add(time.Hour)}
			a.connectTestHost(t, p)
			call("POST", "/api/v1/bots/first", "createFirstPai", "", `{"name":"`+name+`","host_node_id":"fixture-host"}`, 201)
			var bot string
			must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND name=$2", p.UserID, name).Scan(&bot))
			tx(ctx, a.db, func(tx *sql.Tx) {
				op := deletionOperation("session", id(), "Fixture")
				op.recordFailure(ctx, tx, p.UserID, operationFailure(nil))
			})
			templates := func(zh bool) {
				var count int
				must(a.db.QueryRow(`SELECT count(*) FROM skills s JOIN LATERAL (SELECT content FROM skill_versions v WHERE v.user_id=s.user_id AND v.skill_id=s.id ORDER BY v.version DESC LIMIT 1) v ON true WHERE s.user_id=$1 AND s.builtin AND ((s.description||v.content) ~ '[一-鿿]')=$2`, p.UserID, zh).Scan(&count))
				if count != len(builtinSkills) {
					t.Fatalf("wrong language for packaged skills: %d", count)
				}
			}
			templates(!us)
			snapshot := call("GET", "/api/v1/workspace", "workspaceSnapshot", "", "", 200)
			if !strings.Contains(snapshot, name) {
				t.Fatal("missing initial Pai")
			}
			if us && exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND type LIKE 'notification.%' AND payload::text ~ '[一-鿿]'`, p.UserID) {
				t.Fatal("unlocalized notification event")
			}
			upkeep := func(zone string) {
				if !strings.Contains(call("GET", "/api/v1/me/memory-upkeep", "getMemoryUpkeep", "", "", 200), zone) {
					t.Fatal("incorrect upkeep zone")
				}
			}
			schedule := func(zone string, explicit bool) {
				i := input{"schedule_kind": mustJSON("cron"), "cron_expr": mustJSON("0 9 * * *"), "content": mustJSON("Daily")}
				if explicit {
					i["timezone"] = mustJSON(zone)
				}
				s := a.createSchedule(ctx, p, bot, i)
				loc, err := time.LoadLocation(zone)
				must(err)
				if s.Timezone != zone || s.NextRunAt == nil || s.NextRunAt.In(loc).Hour() != 9 {
					t.Fatal("incorrect schedule zone")
				}
			}
			upkeep(zone)
			schedule(zone, false)
			host := a.userHosts(p)[0].host
			syncID := func() string {
				host.mu.Lock()
				defer host.mu.Unlock()
				return host.syncID
			}
			before := syncID()
			for i := range 2 {
				call("PATCH", path, "updateUserProfile", "", `{"preferred_timezone":"Asia/Tokyo"}`, 200)
				after := syncID()
				if (after != before) != (i == 0) {
					t.Fatal("host must sync only when the time zone changes")
				}
				before = after
			}
			if !exists(ctx, a.db, `SELECT FROM event_outbox WHERE user_id=$1 AND type='profile.updated' HAVING count(*)=1`, p.UserID) {
				t.Fatal("repeated time zone sync must not publish duplicate events")
			}
			upkeep("Asia/Tokyo")
			schedule("Asia/Tokyo", false)
			call("PATCH", path, "updateUserProfile", "", `{"preferred_timezone":null}`, 200)
			bad := func(lang string, wantChinese bool) {
				raw := call("PATCH", path, "updateUserProfile", lang, `{"preferred_timezone":"Local"}`, 400)
				var e struct{ Code, Message string }
				must(json.Unmarshal([]byte(raw), &e))
				if e.Code != "INVALID_TIMEZONE" || e.Message == "" || containsHan(e.Message) != wantChinese {
					t.Fatalf("wrong error language or code: %s", raw)
				}
			}
			invalid := call("PATCH", path, "updateUserProfile", "", `{"preferred_locale":"en_US","preferred_timezone":"UTC"}`, 400)
			if !strings.Contains(invalid, "INVALID_LOCALE") {
				t.Fatal("invalid language accepted")
			}
			upkeep(zone)
			bad("", !us)
			bad("zh", true)
			bad("en", false)
			if us {
				raw = call("PATCH", path, "updateUserProfile", "", `{"preferred_locale":"zh-cn","preferred_timezone":"Asia/Shanghai"}`, 200)
				if !strings.Contains(raw, "zh-CN") {
					t.Fatal("locale not canonicalized")
				}
				english = false
				templates(true)
				bad("", true)
				bad("en", false)
				upkeep("Asia/Shanghai")
				schedule("Asia/Shanghai", false)
				schedule("America/Los_Angeles", true)
				call("PATCH", path, "updateUserProfile", "", `{"preferred_locale":null}`, 200)
				english = true
				templates(false)
				bad("", false)
				upkeep("Asia/Shanghai")
				call("PATCH", path, "updateUserProfile", "", `{"preferred_timezone":null}`, 200)
				upkeep(zone)
			}
		})
	}
}

func TestLosAngelesScheduleTransitions(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	must(err)
	for _, tc := range []struct{ expr, after, want string }{
		{"30 2 * * *", "2026-03-08T09:00:00Z", "2026-03-09T09:30:00Z"},
		{"30 1 * * *", "2026-11-01T08:30:00Z", "2026-11-01T09:30:00Z"},
		{"0 20 * * *", "2026-12-31T23:00:00Z", "2027-01-01T04:00:00Z"},
	} {
		cron, err := parseScheduleCron(tc.expr)
		must(err)
		start, err := time.Parse(time.RFC3339, tc.after)
		must(err)
		next, err := cron.next(start, loc)
		must(err)
		if next.Format(time.RFC3339) != tc.want {
			t.Errorf("%s: %s", tc.expr, next)
		}
	}
}
