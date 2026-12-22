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
	project := id()
	second := id()
	group := id()
	member := id()
	manager := id()
	secretary := id()
	session := id()
	tx(ctx, db, func(t *sql.Tx) {
		exec(ctx, t, "INSERT INTO users(id,subject) VALUES($1,'migration-owner')", user)
		exec(ctx, t, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud','migration-owner','Cloud','cloud')", user)
		exec(ctx, t, "INSERT INTO project_groups(user_id,id,name) VALUES($1,$2,'Group')", user, group)
		exec(ctx, t, "INSERT INTO projects(user_id,id,name,group_id,created_at) VALUES($1,$3,'First',NULL,'2026-01-01'),($1,$2,'Second',$4,'2026-01-02')", user, project, second, group)
		seedTestHost(ctx, t, user)
		exec(ctx, t, "INSERT INTO bots(host_node_id,user_id,id,name,kind,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Member','project','file','avatar.webp'),('fixture-host',$1,$3,'Manager','project','file','avatar.webp'),('fixture-host',$1,$4,'Secretary','secretary','file','avatar.webp')", user, member, manager, secretary)
		exec(ctx, t, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, project, member)
		exec(ctx, t, "INSERT INTO project_bots(user_id,group_id,bot_id) VALUES($1,$2,$3)", user, group, manager)
		exec(ctx, t, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, user, member)
	})
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		sql  string
		args []any
	}{
		{"SELECT 1 FROM projects WHERE user_id=$1 AND id=$2 AND code='P-002'", []any{user, project}},
		{"SELECT 1 FROM projects WHERE user_id=$1 AND id=$2 AND code='P-001'", []any{user, second}},
		{"SELECT 1 FROM project_groups WHERE user_id=$1 AND id=$2 AND code='PG-001'", []any{user, group}},
		{"SELECT 1 FROM project_bots WHERE user_id=$1 AND project_id=$2 AND bot_id=$3", []any{user, project, member}},
		{"SELECT 1 FROM project_bots WHERE user_id=$1 AND group_id=$2 AND bot_id=$3", []any{user, group, manager}},
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='project'", []any{user, member}},
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='project'", []any{user, manager}},
		{"SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", []any{user, secretary}},
		{"SELECT 1 FROM bot_sessions WHERE id=$1 AND bot_id=$2", []any{session, member}},
	} {
		if !exists(ctx, db, check.sql, check.args...) {
			t.Fatal(check.sql)
		}
	}
	if !exists(ctx, db, "SELECT 1 FROM project_bots WHERE user_id=$1 AND project_id=$2 AND relation_description='' AND updated_at IS NOT NULL", user, project) || !exists(ctx, db, "SELECT 1 FROM project_groups WHERE user_id=$1 AND id=$2 AND context_note=''", user, group) {
		t.Fatal("relation and context defaults missing")
	}
	if _, err := db.Exec("UPDATE projects SET code='P-999' WHERE user_id=$1 AND id=$2", user, project); err == nil {
		t.Fatal("mutable code")
	}
	if _, err := db.Exec("UPDATE project_groups SET code='PG-999' WHERE user_id=$1 AND id=$2", user, group); err == nil {
		t.Fatal("mutable group code")
	}
	exec(ctx, db, "DELETE FROM projects WHERE user_id=$1 AND id=$2", user, project)
	newID := id()
	exec(ctx, db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Next')", user, newID)
	if !exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2 AND code='P-003'", user, newID) {
		t.Fatal("code reused")
	}
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1", session) {
		t.Fatal("member session deleted with project")
	}
}
