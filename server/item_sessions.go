package main

import (
	"context"
	"database/sql"
)

// One decision conversation per actionable item ensures clearing that item
// never clears another conversation's pending confirmation.
func (a *app) syncItemSession(ctx context.Context, t *sql.Tx, p actor, key, caller, requested string) {
	var state, title, responsible, origin string
	var project sql.NullString
	must(t.QueryRowContext(ctx, "SELECT status,title,project_id,bot_id,session_id FROM items WHERE user_id=$1 AND id=$2", p.UserID, key).Scan(&state, &title, &project, &responsible, &origin))
	// Managed project tasks have a source conversation; a legacy item update
	// must not spawn a second decision conversation or transfer task ownership.
	if responsible != "" || origin != "" {
		return
	}
	var session, activity string
	err := t.QueryRowContext(ctx, `SELECT s.id,m.id FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.user_id=$1 AND m.item_id=$2 AND ($3='' OR m.id=$3) ORDER BY m.created_at DESC,m.id DESC LIMIT 1 FOR UPDATE OF m`, p.UserID, key, requested).Scan(&session, &activity)
	if err != sql.ErrNoRows {
		must(err)
	} else {
		require(requested == "", 409, "item decision no longer active")
	}
	if activity != "" {
		exec(ctx, t, `UPDATE session_messages SET card_status=CASE WHEN $2::text IN ('needs-you','blocked') THEN NULL ELSE 'confirmed' END WHERE id=$1`, activity, state)
	}
	if state != "needs-you" && state != "blocked" {
		if session != "" {
			refreshSessionNeedsYou(ctx, t, p.UserID, session)
		}
		return
	}
	if session == "" {
		if caller == "" {
			must(t.QueryRowContext(ctx, `SELECT id FROM bots WHERE user_id=$1 AND deleted_at IS NULL AND (kind='secretary' OR EXISTS(SELECT 1 FROM project_bots pb WHERE pb.user_id=bots.user_id AND pb.bot_id=bots.id AND pb.project_id=$2)) ORDER BY (kind='secretary'),id LIMIT 1`, p.UserID, project).Scan(&caller))
		}
		session = a.createChatSession(ctx, t, p, caller, textPreview(title, 120))
		activity = id()
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,item_id,created_at,question_card)
		VALUES($1,$2,'assistant','请确认以下事项。',$3,clock_timestamp(),jsonb_build_object('kind','item-decision','title','请确认以下事项。','task_id',$3::text,'activity_id',$1::text))`, activity, session, key)
	}
	refreshSessionNeedsYou(ctx, t, p.UserID, session)
	exec(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, session, textPreview(title, 160))
}
