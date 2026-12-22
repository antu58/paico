package main

import (
	"path/filepath"
	"testing"
)

func personalFixture(t *testing.T) (*collaborationFixture, string, string) {
	t.Helper()
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	f := newCollaborationFixture(t)
	mid := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user','用简体中文',$3,'{"owner_workbench":true}')`, mid, f.origin, f.turn)
	return f, filepath.Join(f.a.root, f.p.UserID, "bots", f.bots[0]), mid
}
