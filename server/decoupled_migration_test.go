package main

import (
	"context"
	"database/sql"

	"testing"
)

func TestDecoupledBaseline(t *testing.T) {
	ctx := context.Background()
	db := connectorTestDB(t)
	must(migrate(db))
	user := id()
	member := id()
	manager := id()
	secretary := id()
	session := id()
	tx(ctx, db, func(t *sql.Tx) {
		exec(ctx, t, "INSERT INTO users(id,subject) VALUES($1,'migration-owner')", user)
		exec(ctx, t, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud','migration-owner','Cloud','cloud')", user)
		seedTestHost(ctx, t, user)
		exec(ctx, t, "INSERT INTO bots(host_node_id,user_id,id,name,kind,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Member','member','file','avatar.webp'),('fixture-host',$1,$3,'Manager','member','file','avatar.webp'),('fixture-host',$1,$4,'Secretary','secretary','file','avatar.webp')", user, member, manager, secretary)
		exec(ctx, t, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, user, member)
	})
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		sql  string
		args []any
	}{
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='member'", []any{user, member}},
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='member'", []any{user, manager}},
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", []any{user, secretary}},
		{"SELECT 1 FROM bot_sessions WHERE id=$1 AND bot_id=$2", []any{session, member}},
	} {
		if !exists(ctx, db, check.sql, check.args...) {
			t.Fatal(check.sql)
		}
	}
	if exists(ctx, db, `SELECT FROM information_schema.columns WHERE table_schema=current_schema()
	 AND (table_name IN ('projects','project_groups','project_nodes','project_code_counters')
	 OR table_name IN ('items','workers','task_cards') AND column_name='project_id'
	 OR table_name='event_outbox' AND column_name='task_projection')`) {
		t.Fatal("retired workspace schema")
	}
}
