package main

import (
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
	h := hmac.New(sha256.New, []byte(a.runtimeSecret))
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
	for i := 0; i+6 <= len(text); i++ {
		mac.Reset()
		mac.Write([]byte(text[i : i+6]))
		hex.Encode(encoded[:], mac.Sum(hash[:0]))
		for _, tag := range tags[string(encoded[:])] {
			if tag.Size >= 6 && tag.Size <= len(text)-i && sourceTag(key, text[i:i+tag.Size]).Full == tag.Full {
				return text[i : i+tag.Size]
			}
		}
	}
	return ""
}

func (a *app) checkSourceText(ctx context.Context, q querier, user string, texts ...string) {
	tags := a.sourceTags(ctx, q, user)
	for _, text := range texts {
		require(!tags.contains(a.sourceKey(user), text), 400, "记忆不能包含明文凭据或受管路径")
	}
}

// Commit source protection independently. A validation error, duplicate
// handle or failed approval in the vault transaction must not undo it.
func (a *app) protectSecretSource(ctx context.Context, c callContext, value, token string, hint secretTag) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		workspaceSessionTurn(ctx, t, c)
		require(a.owner(ctx, t, c.Actor), 403, "owner required")
		label := localized(userLanguage(ctx, t, c.Actor.UserID), "已隐藏密钥", "Credential hidden")
		if c.IngressID != "" {
			// The private IM request lives on a card, not a workbench input.
			// Never change the original admission scope or binding proof.
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
			 SELECT $1,$2,'user',$3,$4,'{"source":{"kind":"admission"}}'
			 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$2 AND turn_id=$4 AND role='user')`, id(), c.Session, label, c.Turn)
		}
		var original string
		err := t.QueryRowContext(ctx, `SELECT content FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='user' FOR UPDATE`, c.Session, c.Turn).Scan(&original)
		if err == sql.ErrNoRows {
			// Only isolated synthetic/tool-only turns can lack a chat message.
			require(c.SourceMessageID == "", 409, "source message unavailable")
			return
		}
		must(err)
		// On a local rejection or interactive approval, authenticate the match
		// inside the original input. Never persist the turn key or hint.
		if token != "" {
			value = sourceTags{hint.Prefix: {hint}}.match([]byte(token), original)
			if value == "" {
				return
			}
		}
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
		exec(ctx, t, `UPDATE session_messages SET content=$3,queue_input=jsonb_set(queue_input,'{sensitive}',coalesce(queue_input->'sensitive','[]')||$4::jsonb)
		 WHERE session_id=$1 AND turn_id=$2 AND role='user'`, c.Session, c.Turn, label, string(mustJSON(tags)))
	})
}

// A model can call memory before secrets.save. Delay only writes copying a
// possible literal (the protocol minimum is six bytes) until this actual
// runtime turn ends. Never speculate into files, revisions or the audit log.
type sourceGuard struct {
	mu      sync.Mutex
	closed  bool
	pending []input
}

func (g *sourceGuard) deferCopy(source string, i input) bool {
	if g == nil || len(source) < 6 {
		return false
	}
	windows := map[string]bool{}
	for n := 0; n+6 <= len(source); n++ {
		windows[source[n:n+6]] = true
	}
	for _, text := range []string{i.raw("note"), i.raw("topic"), i.raw("old_text"), i.raw("previous")} {
		for n := 0; n+6 <= len(text); n++ {
			if windows[text[n:n+6]] {
				g.mu.Lock()
				defer g.mu.Unlock()
				require(!g.closed && len(g.pending) < 32, 409, "memory turn closed")
				g.pending = append(g.pending, i)
				return true
			}
		}
	}
	return false
}

func (a *app) finishSourceGuard(ctx context.Context, c callContext, token string, success bool) {
	g := c.sourceGuard
	if g == nil {
		return
	}
	g.mu.Lock()
	g.closed = true
	pending := g.pending
	g.pending = nil
	g.mu.Unlock()
	if !success {
		return
	}
	c.sourceGuard = nil
	for _, i := range pending {
		func() {
			defer func() {
				if recover() != nil {
					a.publishMemorySaveStatus(ctx, memorySaveKey{c.Actor.UserID, c.Bot}, c.Session, "rejected", 0, "未满足保存条件")
				}
			}()
			a.saveMemory(ctx, c, token, i)
		}()
	}
}
