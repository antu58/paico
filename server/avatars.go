package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/flat-avatars"
	"github.com/antu58/paico/packages/soft-avatars"
)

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

func roleAvatar(role string) string {
	ids := map[string]string{
		"secretary": ellaAvatarID, "group_manager": "mascot:lion",
		"project_manager": "mascot:product", "developer": "mascot:cat",
		"design": "mascot:jellyfish", "product": "mascot:starling",
		"qa": "mascot:snowpuff", "ops": "mascot:cactus", "growth": "mascot:ember",
	}
	return ResolveBotAvatarID(ids[role])
}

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

func validateAvatarChoice(raw string, ella bool) string {
	canonical, _ := NormalizeBotAvatarID(raw)
	require(validAvatar(canonical), 400, "invalid avatar")
	require(canonical != ellaAvatarID || ella, 400, "avatar is exclusive to Ella")
	return canonical
}

func validAvatar(avatar string) bool {
	return slices.Contains(canonicalAvatarIDs, avatar)
}
func (a *app) projectAvatar(ctx context.Context, q querier, user, project, requested string) string {
	if requested != "" {
		return validateAvatarChoice(requested, false)
	}
	var encoded []byte
	must(q.QueryRowContext(ctx, "SELECT COALESCE(json_agg(avatar),'[]'::json) FROM bots WHERE user_id=$1 AND deleted_at IS NULL", user).Scan(&encoded))
	var rawIDs []string
	must(json.Unmarshal(encoded, &rawIDs))
	used := make(map[string]bool)
	for _, raw := range rawIDs {
		used[ResolveBotAvatarID(raw)] = true
	}
	for _, id := range ordinaryAvatarIDs {
		if !used[id] {
			return id
		}
	}
	return ordinaryAvatarIDs[len(rawIDs)%len(ordinaryAvatarIDs)]
}
