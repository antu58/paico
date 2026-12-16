package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/antu58/paico/server/internal/region"
)

type languageKey struct{}

func localized(lang, zh, en string) string {
	if region.Language(lang) == region.Chinese {
		return zh
	}
	return en
}

// Recovery statements span users. Use this predicate with a joined user profile
// (or a correlated subquery) and the deployment locale as $1.
const recoveryChinese = `lower(split_part(coalesce(preferred_locale,$1),'-',1))='zh'`

func recoveryLocale() string { return region.DefaultLocale() }

// Async work has no HTTP request. Resolve against its owner in the same transaction.
func userLanguage(ctx context.Context, q querier, user string) string {
	if lang, ok := ctx.Value(languageKey{}).(string); ok {
		return lang
	}
	var lang string
	must(q.QueryRowContext(ctx, `SELECT coalesce((SELECT preferred_locale FROM user_profiles WHERE user_id=$1),'')`, user).Scan(&lang))
	return region.Language(lang)
}

func userZone(ctx context.Context, q querier, user string) *time.Location {
	var zone string
	must(q.QueryRowContext(ctx, `SELECT coalesce((SELECT preferred_timezone FROM user_profiles WHERE user_id=$1),'')`, user).Scan(&zone))
	if loc, ok := region.Zone(zone); ok {
		return loc
	}
	return region.DefaultZone()
}

// Null clears a preference. An absent field is not a write, including on conflict
// with an avatar upload or a concurrent preference patch from another device.
func (a *app) updateUserProfile(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	i := readInput(w, r)
	scheduleFields(i, "preferred_locale", "preferred_timezone")
	require(len(i) > 0, 400, "empty profile update")
	var locale, zone *string
	if raw, ok := i["preferred_locale"]; ok {
		require(json.Unmarshal(raw, &locale) == nil, 400, "INVALID_LOCALE: invalid locale")
		if locale != nil {
			canonical, ok := region.Locale(*locale)
			require(ok, 400, "INVALID_LOCALE: invalid locale")
			locale = &canonical
		}
	}
	if raw, ok := i["preferred_timezone"]; ok {
		require(json.Unmarshal(raw, &zone) == nil, 400, "INVALID_TIMEZONE: invalid IANA timezone")
		if zone != nil {
			_, ok := region.Zone(*zone)
			require(ok, 400, "INVALID_TIMEZONE: invalid IANA timezone")
		}
	}
	var profile userProfile
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "user access denied")
		exec(ctx, t, `INSERT INTO user_profiles(user_id,preferred_locale,preferred_timezone) VALUES($1,$2,$3)
 ON CONFLICT(user_id) DO UPDATE SET
 preferred_locale=CASE WHEN $4 THEN excluded.preferred_locale ELSE user_profiles.preferred_locale END,
 preferred_timezone=CASE WHEN $5 THEN excluded.preferred_timezone ELSE user_profiles.preferred_timezone END,
 updated_at=clock_timestamp()`, p.UserID, locale, zone, i["preferred_locale"] != nil, i["preferred_timezone"] != nil)
		profile = readUserProfile(ctx, t, p.UserID).profile
		if i["preferred_locale"] != nil {
			lang := region.DefaultLocale()
			if locale != nil {
				lang = *locale
			}
			a.syncBuiltinTemplates(ctx, t, p.UserID, lang, true)
		}
	})
	jsonOut(w, 200, profile)
}
