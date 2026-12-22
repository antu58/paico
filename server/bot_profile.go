package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const profileStart = "<!-- skiff:profile:start -->\n"
const profileEnd = "<!-- skiff:profile:end -->\n"

// Only a leading server-owned block is replaced. Preserve the member's
// individual Markdown, including any historic headings, byte for byte.
func profileSoul(name, summary, old string) string {
	if strings.HasPrefix(old, profileStart) {
		if end := strings.Index(old[len(profileStart):], profileEnd); end >= 0 {
			old = old[len(profileStart)+end+len(profileEnd):]
		}
	}
	quoted := func(s string) string {
		// JSON quoting also escapes newlines and HTML comment delimiters.
		return memoryQuoted(s)
	}
	return profileStart + "PaiCo Pai.\nName: " + quoted(name) + "\nBio: " + quoted(summary) +
		"\nThis name and bio supersede conflicting notes below.\n" + profileEnd + old
}

// Compact only exact product defaults. Custom Markdown (even if the
// structured profile changed) remains byte-for-byte in the model view.
func profileNotes(name, summary, soul string) string {
	body := strings.TrimPrefix(soul, profileSoul(name, summary, ""))
	for _, zh := range []bool{true, false} {
		seed := newAccountProfile(zh)
		if summary == seed.summary {
			summary = ""
		}
		legacy := " I keep communication concise, clear, and focused on your goals."
		if zh {
			legacy = "沟通时我简洁自然，以主人的目标为先。"
		}
		if body == "\n"+seed.persona+"\n" || body == "\n"+seed.persona+legacy+"\n" {
			body = ""
		}
	}
	if summary != "" {
		return memoryQuoted(summary) + "\n" + body
	}
	return body
}

// Caller holds userLock. Projected context is a transactional companion to
// the row; atomic replacement and rollback preserve user-authored content.
func (a *app) syncSoulProfile(ctx context.Context, t *sql.Tx, user, bot string, replacePersona bool) (string, string, string, int64) {
	var name, summary, persona string
	var seq int64
	must(t.QueryRowContext(ctx, "SELECT name,summary,persona,profile_seq FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", user, bot).Scan(&name, &summary, &persona, &seq))
	if a.hosted(ctx, t, user, bot) {
		return name, summary, persona, seq
	}
	dir := filepath.Join(a.root, user, "bots", bot)
	must(os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "SOUL.md")
	defer a.fileLocks.lock(user)()
	body, err := os.ReadFile(path)
	missing := os.IsNotExist(err)
	if !missing {
		must(err)
	}
	old := string(body)
	if missing || replacePersona {
		old = "\n" + persona + "\n"
	}
	next := profileSoul(name, summary, old)
	if next != string(body) {
		a.checkQuota(ctx, t, user, int64(len(next)-len(body)))
		must(replaceMemoryFile(path, []byte(next)))
		onTransactionRollback(t, func() {
			defer a.fileLocks.lock(user)()
			if missing {
				_ = os.Remove(path)
			} else {
				_ = replaceMemoryFile(path, body)
			}
		})
	}
	return name, summary, next, seq
}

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
	replacePersona := false
	if persona != nil {
		var previous string
		must(t.QueryRowContext(ctx, "SELECT persona FROM bots WHERE user_id=$1 AND id=$2", p.UserID, bot).Scan(&previous))
		replacePersona = *persona != previous
	}
	if name != nil || summary != nil || persona != nil {
		exec(ctx, t, "UPDATE bots SET name=coalesce($3,name),summary=coalesce($4,summary),persona=coalesce($5,persona) WHERE user_id=$1 AND id=$2", p.UserID, bot, name, summary, persona)
	}
	if _, ok := i["avatar"]; ok {
		ella := exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", p.UserID, bot)
		canonical := validateAvatarChoice(i.str("avatar"), ella)
		asset := a.avatarAsset(canonical)
		exec(ctx, t, "UPDATE bots SET avatar=$3,avatar_file_id=$4,avatar_filename=$5 WHERE user_id=$1 AND id=$2", p.UserID, bot, asset.ID, asset.FileID, asset.Filename)
	}
	a.syncSoulProfile(ctx, t, p.UserID, bot, replacePersona)
}
