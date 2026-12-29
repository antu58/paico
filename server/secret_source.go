package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
)

// Store only domain-separated, account-keyed tags in private source metadata.
// A prefix index lets the write barrier scan arbitrary prose in linear time,
// without opening the vault or returning a verifier to a client or model.
type secretTag struct {
	Prefix, Full string
	Size         int
}

func (a *app) sourceKey(user string) []byte {
	// Provision the previous v1 root as PAICO_SOURCE_SECRET on existing installations.
	return deriveSourceKey([]byte(a.sourceSecret), user)
}

func deriveSourceKey(root []byte, user string) []byte {
	require(len(root) > 0, 500, "source key unavailable")
	h := hmac.New(sha256.New, root)
	h.Write([]byte("paico/secret-source/v1/" + user))
	return h.Sum(nil)
}

func sourceTag(key []byte, value string) secretTag {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value[:6]))
	prefix := hex.EncodeToString(mac.Sum(nil))
	mac.Reset()
	mac.Write([]byte(value))
	return secretTag{prefix, hex.EncodeToString(mac.Sum(nil)), len(value)}
}

type sourceTags map[string][]secretTag

func (a *app) sourceTags(ctx context.Context, q querier, user string) sourceTags {
	var list []secretTag
	must(json.Unmarshal(many(ctx, q, `SELECT tag.* FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
	CROSS JOIN LATERAL jsonb_to_recordset(m.queue_input->'sensitive') tag("Prefix" text,"Full" text,"Size" int)
	WHERE s.user_id=$1 AND m.queue_input ? 'sensitive'`, user), &list))
	tags := sourceTags{}
	for _, tag := range list {
		tags[tag.Prefix] = append(tags[tag.Prefix], tag)
	}
	return tags
}

func (tags sourceTags) contains(key []byte, text string) bool {
	return tags.match(key, text) != ""
}

func (tags sourceTags) match(key []byte, text string) string {
	if len(tags) == 0 || len(text) < 6 {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	var hash [sha256.Size]byte
	var encoded [sha256.Size * 2]byte
	var prefix [6]byte
	for i := 0; i+6 <= len(text); i++ {
		mac.Reset()
		copy(prefix[:], text[i:i+6])
		mac.Write(prefix[:])
		hex.Encode(encoded[:], mac.Sum(hash[:0]))
		for _, tag := range tags[string(encoded[:])] {
			if tag.Size >= 6 && tag.Size <= len(text)-i && sourceTag(key, text[i:i+tag.Size]).Full == tag.Full {
				return text[i : i+tag.Size]
			}
		}
	}
	return ""
}

// One account snapshot per projection. No HMACs or JSON walk without tags.
type sourceMask func(string) bool

func (a *app) sourceMask(ctx context.Context, q querier, user string) sourceMask {
	tags := a.sourceTags(ctx, q, user)
	if len(tags) == 0 {
		return nil
	}
	key := a.sourceKey(user)
	return func(s string) bool { return tags.contains(key, s) }
}

func (m sourceMask) text(s string) string {
	if m != nil && m(s) {
		return "[redacted]"
	}
	return s
}

// Test decoded field values, never their escaped JSON representation.
func (m sourceMask) json(raw json.RawMessage) json.RawMessage {
	if m == nil {
		return raw
	}
	var data any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	must(d.Decode(&data))
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return m.text(x)
		case []any:
			for k, e := range x {
				x[k] = walk(e)
			}
		case map[string]any:
			for k, e := range x {
				x[k] = walk(e)
			}
		}
		return v
	}
	return mustJSON(walk(data))
}

func (a *app) checkSourceText(ctx context.Context, q querier, user string, texts ...string) {
	mask := a.sourceMask(ctx, q, user)
	for _, text := range texts {
		require(mask == nil || !mask(text), 400, "记忆不能包含明文凭据或受管路径")
	}
}

// Protect the source even when validation or delivery to the device fails.
func (a *app) protectSecretSource(ctx context.Context, c callContext, value, token string, hint secretTag) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		mid, original := c.directInput(ctx, t)
		require(mid != "", 409, "source message unavailable")
		// Redacting the first credential hides every later one in this message.
		if g := c.sourceGuard; g != nil {
			g.mu.Lock()
			original = firstConfigured(g.original, original)
			g.original = original
			g.mu.Unlock()
		}
		if token != "" {
			value = sourceTags{hint.Prefix: {hint}}.match([]byte(token), original)
			if value == "" {
				if g := c.sourceGuard; g != nil {
					g.mu.Lock()
					g.original = ""
					g.mu.Unlock()
				}
				return
			}
		}
		label := localized(userLanguage(ctx, t, c.Actor.UserID), "已隐藏密钥", "Credential hidden")
		key := a.sourceKey(c.Actor.UserID)
		tags := []secretTag{}
		value = strings.TrimSpace(value)
		if len(value) >= 6 {
			tags = append(tags, sourceTag(key, value))
			if flat := strings.Join(strings.Fields(value), " "); flat != value {
				tags = append(tags, sourceTag(key, flat))
			}
		}
		exec(ctx, t, `UPDATE bot_sessions SET title=CASE WHEN NOT title_customized AND title=$3 THEN $5 ELSE title END,
		 last_message_preview=CASE WHEN last_message_preview=$4 THEN $5 ELSE last_message_preview END,updated_at=clock_timestamp()
		 WHERE user_id=$1 AND id=$2`, c.Actor.UserID, c.Session, textPreview(original, 24), textPreview(original, 160), label)
		changed(ctx, t, `UPDATE session_messages SET content=$3,queue_input=jsonb_set(queue_input,'{sensitive}',coalesce(queue_input->'sensitive','[]')||$4::jsonb)
		 WHERE session_id=$1 AND turn_id=$2 AND role='user'`, c.Session, c.Turn, label, string(mustJSON(tags)))
	})
}

// Keep the original owner input available for subsequent saves in the same turn.
type sourceGuard struct {
	mu       sync.Mutex
	original string
}
