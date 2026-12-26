package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

func (a *app) updateBotProfileTx(ctx context.Context, t *sql.Tx, p actor, bot string, i input, token string) {
	require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
	var name, summary, persona, zh, en *string
	var texts []string
	for field, dest := range map[string]**string{"name": &name, "summary": &summary, "persona": &persona, "description_zh": &zh, "description_en": &en} {
		if raw, ok := i[field]; ok {
			var value string
			require(string(raw) != "null" && json.Unmarshal(raw, &value) == nil, 400, "profile field must be a string")
			if field != "persona" {
				value = strings.TrimSpace(value)
			}
			switch field {
			case "name":
				require(value != "" && len([]rune(value)) <= 60, 400, "invalid name")
			case "persona":
				argument(len(value) <= protocol.MaxPersonaBytes, 400, argInvalidLength, "persona must be at most 8192 UTF-8 bytes")
			default:
				argument(len([]rune(value)) <= 120, 400, argInvalidLength, "Check length of "+field)
			}
			texts = append(texts, value)
			*dest = &value
		}
	}
	if len(texts) > 0 {
		a.checkPaiText(ctx, t, p.UserID, token, texts...)
		if summary == nil {
			switch {
			case zh != nil && en != nil:
				value := localized(userLanguage(ctx, t, p.UserID), *zh, *en)
				summary = &value
			case zh != nil:
				summary = zh
			default:
				summary = en
			}
		}
		exec(ctx, t, `UPDATE bots SET name=coalesce($3,name),summary=coalesce($4,summary),persona=coalesce($5,persona),
			description_zh=coalesce($6,description_zh),description_en=coalesce($7,description_en),profile_seq=profile_seq+1
			WHERE user_id=$1 AND id=$2 AND (name<>$3 OR summary<>$4 OR persona<>$5 OR description_zh<>$6 OR description_en<>$7)`, p.UserID, bot, name, summary, persona, zh, en)
	}
	if _, ok := i["avatar"]; ok {
		ella := exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", p.UserID, bot)
		canonical := validateAvatarChoice(i.str("avatar"), ella)
		asset := a.paiAvatarAsset(canonical, ella)
		exec(ctx, t, "UPDATE bots SET avatar=$3,avatar_file_id=$4,avatar_filename=$5 WHERE user_id=$1 AND id=$2", p.UserID, bot, asset.ID, asset.FileID, asset.Filename)
	}
}
