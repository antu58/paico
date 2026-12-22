package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func (a *app) updateBotProfileTx(ctx context.Context, t *sql.Tx, p actor, bot string, i input) {
	require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
	var name, summary, persona *string
	for field, dest := range map[string]**string{"name": &name, "summary": &summary, "persona": &persona} {
		if raw, ok := i[field]; ok {
			var value string
			require(string(raw) != "null" && json.Unmarshal(raw, &value) == nil, 400, "profile field must be a string")
			if field != "persona" {
				value = strings.TrimSpace(value)
			}
			*dest = &value
		}
	}
	if name != nil {
		require(*name != "" && len([]rune(*name)) <= 60, 400, "invalid name")
	}
	if summary != nil {
		require(len([]rune(*summary)) <= 120, 400, "summary too long")
	}
	if name != nil || summary != nil || persona != nil {
		exec(ctx, t, "UPDATE bots SET name=coalesce($3,name),summary=coalesce($4,summary),persona=coalesce($5,persona) WHERE user_id=$1 AND id=$2", p.UserID, bot, name, summary, persona)
	}
	if _, ok := i["avatar"]; ok {
		ella := exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", p.UserID, bot)
		canonical := validateAvatarChoice(i.str("avatar"), ella)
		asset := a.paiAvatarAsset(canonical, ella)
		exec(ctx, t, "UPDATE bots SET avatar=$3,avatar_file_id=$4,avatar_filename=$5 WHERE user_id=$1 AND id=$2", p.UserID, bot, asset.ID, asset.FileID, asset.Filename)
	}
}
