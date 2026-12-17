package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
	"github.com/lib/pq"
)

func (a *app) secretAction(ctx context.Context, w http.ResponseWriter, c callContext, tool string, i input) {
	user := c.Actor.UserID
	status := http.StatusOK
	var result map[string]any
	defer a.secretLocks.lock(user)()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		requireWorkspaceTurn(ctx, t, c)
		if tool == "save_secret" {
			value := []byte(i.raw("value"))
			defer clear(value)
			clear(i["value"])
			require(protocol.ValidSecretValue(value), 400, "invalid secret value")
			target := i.raw("target_name")
			m := secrets.Meta{Handle: i.raw("handle"), Kind: i.raw("kind"), Description: i.str("description"), Enabled: true}
			m.Name = i.def("name", m.Handle)
			if m.Kind == "file" {
				m.FileName = target
			} else {
				m.EnvVarName = target
			}
			a.checkSourceText(ctx, t, user, m.Name, m.Handle, m.Description, target)
			ref := secrets.Ref{UserID: user, ID: id()}
			version := insertSecret(ctx, t, ref, value, m)
			exec(ctx, t, "INSERT INTO user_secret_grants(user_id,secret_id,bot_id) VALUES($1,$2,$3)", user, ref.ID, c.Bot)
			status = http.StatusCreated
			result = map[string]any{"id": ref.ID, "handle": m.Handle, "kind": m.Kind, "target_name": target, "version": version, "authorized": true}
			return
		}

		// Project the grant directly, without opening the vault or forwarding the
		// card to the model. A missing grant rejects the entire selection.
		note := i.str("note")
		require(a.searchRedact(note) == note, 400, "invalid note")
		a.checkSourceText(ctx, t, user, note)
		var handles []string
		must(json.Unmarshal(i["handles"], &handles))
		for k, h := range handles {
			require(!slices.Contains(handles[:k], h), 400, "duplicate secret handle")
		}
		rows := many(ctx, t, `SELECT s.id,s.handle,s.name,s.kind,coalesce(nullif(s.file_name,''),s.env_var_name) AS target_name`+grantedSecrets+`
		 AND s.handle=ANY($3) ORDER BY array_position($3::text[],s.handle)`, user, c.Bot, pq.Array(handles))
		var items []json.RawMessage
		must(json.Unmarshal(rows, &items))
		require(len(items) == len(handles), 403, "secret unavailable or not authorized for this Pai")
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			require(exists(ctx, t, `SELECT FROM session_messages WHERE session_id=$1 AND id=$2 AND queue_input#>'{secret_export_card,items}'=$3::jsonb`, c.Session, saved, string(rows)), 409, "handoff card changed")
			result = map[string]any{"message_id": saved}
			return
		}
		payload := mustJSON(map[string]any{"activity_turn_id": c.Turn, "secret_export_card": map[string]any{"items": items, "note": note}})
		a.checkQuota(ctx, t, user, int64(len(payload)))
		message := id()
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
		 VALUES($1,$2,'assistant','',$3,clock_timestamp())`, message, c.Session, string(payload))
		preview := localized(userLanguage(ctx, t, user), "密钥交接卡", "Secret handoff")
		changed(ctx, t, `UPDATE bot_sessions SET last_message_at=clock_timestamp(),last_message_preview=$3,updated_at=clock_timestamp(),has_unread=true,unread_count=unread_count+1 WHERE user_id=$1 AND id=$2`, user, c.Session, preview)
		if c.pass().direct {
			changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE session_id=$1 AND turn_id=$2 AND id=$3 AND role='user'`, c.Session, c.Turn, c.SourceMessageID)
		}
		receipt.save(ctx, t, message)
		result = map[string]any{"message_id": message}
	})
	jsonOut(w, status, result)
}
