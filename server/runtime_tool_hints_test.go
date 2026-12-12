package main

import (
	"database/sql"
	"testing"
)

func TestRuntimeToolHintsFollowPaiAndTurn(t *testing.T) {
	f := newCollaborationFixture(t)
	user, sender, recipient := f.p.UserID, f.bots[0], f.bots[1]
	check := func(bot, session, turn string, connectors, received bool) {
		t.Helper()
		payload := map[string]any{}
		tx(f.ctx, f.a.db, func(t *sql.Tx) { runtimeToolHints(f.ctx, t, payload, user, bot, session, turn) })
		if payload["has_connectors"] != connectors || payload["has_received_collaborations"] != received {
			t.Fatalf("unexpected discovery hints: %v", payload)
		}
	}
	check(recipient, "", "", false, false)
	connector := id()
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,id,bot_id,kind,name,enabled) VALUES($1,$2,$3,'feishu','fixture',false)`, user, connector, recipient)
	check(recipient, "", "", false, false)
	exec(f.ctx, f.a.db, `UPDATE connectors SET enabled=true WHERE id=$1`, connector)
	check(recipient, "", "", true, false)
	f.send(f.sender, recipient, nil, 202)
	check(recipient, "", "", true, true)
	check(sender, f.origin, f.turn, false, false)
	job, _ := f.claim()
	exec(f.ctx, f.a.db, `UPDATE bot_collaborations SET status='completed' WHERE user_id=$1 AND id=$2`, user, job.Collaboration)
	check(recipient, "", "", true, false)
	check(recipient, job.Session, job.Turn, true, true)
	check(sender, job.Session, job.Turn, false, false)
}
