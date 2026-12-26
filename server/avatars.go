package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"

	flatavatars "github.com/antu58/paico/packages/flat-avatars"
	softavatars "github.com/antu58/paico/packages/soft-avatars"
)

//go:embed assets/default-photos.json
var photoCatalog []byte

var defaultPhotos, photoIDs = func() (map[string]string, map[string]string) {
	var photos map[string]string
	must(json.Unmarshal(photoCatalog, &photos))
	ids := make(map[string]string, len(photos))
	for id, photo := range photos {
		ids[photo] = id
	}
	return photos, ids
}()

const avatarPrefix = "mascot:"
const ellaAvatarID = "mascot:ella"

var (
	ordinaryAvatarIDs  = flatavatars.OrdinaryIDs()
	canonicalAvatarIDs = append(append([]string(nil), ordinaryAvatarIDs...), ellaAvatarID)
	defaultBotAvatarID = softavatars.DefaultID()
	legacyAvatarIDs    = softavatars.LegacyMapping()
	avatarAliases      = func() map[string]string {
		aliases := softavatars.LegacyMapping()
		// Historical IDs still resolve for stored profiles and file downloads.
		for _, id := range softavatars.IDs() {
			aliases[id] = id
		}
		for _, id := range canonicalAvatarIDs {
			aliases[id] = id
		}
		return aliases
	}()
	mascotIDs = func() []string {
		ids := make([]string, 0, len(canonicalAvatarIDs))
		for _, id := range canonicalAvatarIDs {
			ids = append(ids, strings.TrimPrefix(id, avatarPrefix))
		}
		return ids
	}()
)

// NormalizeBotAvatarID accepts canonical IDs and the twenty legacy aliases.
// Unknown inputs are rejected at the write boundary.
func NormalizeBotAvatarID(raw string) (string, bool) {
	canonical, ok := avatarAliases[raw]
	return canonical, ok
}

// ResolveBotAvatarID is for stored data, including unknown or empty legacy values.
func ResolveBotAvatarID(raw string) string {
	if canonical, ok := NormalizeBotAvatarID(raw); ok {
		return canonical
	}
	return defaultBotAvatarID
}

func selectableAvatar(raw string, ella bool) string {
	if strings.HasPrefix(raw, "jelly:") {
		if validJellyAvatar(raw, ella) {
			return raw
		}
		return ""
	}
	canonical, _ := NormalizeBotAvatarID(raw)
	if !validAvatar(canonical) || (canonical == ellaAvatarID && !ella) {
		return ""
	}
	return canonical
}

func validateAvatarChoice(raw string, ella bool) string {
	canonical := selectableAvatar(raw, ella)
	require(canonical != "", 400, "invalid avatar")
	return canonical
}

func validAvatar(avatar string) bool {
	return slices.Contains(canonicalAvatarIDs, avatar)
}
func (a *app) memberAvatar(ctx context.Context, q querier, user, requested string) string {
	if requested != "" {
		return validateAvatarChoice(requested, false)
	}
	var encoded []byte
	must(q.QueryRowContext(ctx, "SELECT COALESCE(json_agg(avatar),'[]'::json) FROM bots WHERE user_id=$1 AND deleted_at IS NULL", user).Scan(&encoded))
	var rawIDs []string
	must(json.Unmarshal(encoded, &rawIDs))
	used := make(map[string]bool)
	count := 0
	for _, raw := range rawIDs {
		if strings.HasPrefix(raw, "jelly:") {
			raw = photoIDs[raw]
			if raw == "" {
				continue
			}
		}
		count++
		used[ResolveBotAvatarID(raw)] = true
	}
	for _, id := range ordinaryAvatarIDs {
		if !used[id] {
			return defaultPhotos[id]
		}
	}
	return defaultPhotos[ordinaryAvatarIDs[count%len(ordinaryAvatarIDs)]]
}
