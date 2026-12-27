package main

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerRoundTrips(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, user, bot := f.ctx, f.a.db, f.p.UserID, f.bots[0]
	connect, shutdown := reauditSocket(t, f.a, f.p, "claude")
	ws := connect("device")
	defer shutdown(ws, "device")
	// Twenty mounted execution skills plus one of each excluded kind.
	expected := make([]protocol.Skill, 20)
	for i := 23; i >= 0; i-- {
		key := fmt.Sprintf("skill-%02d", i)
		name := "Fixture " + key
		exec(ctx, db, `INSERT INTO skills(user_id,id,name,scope,builtin,deleted_at)
    VALUES($1,$2,$3,CASE WHEN $4=20 THEN 'bot' WHEN $4=19 THEN 'worker' ELSE 'both' END,$4=21,CASE WHEN $4=22 THEN now() END)`, user, key, name, i)
		refs := []protocol.SkillReference{{Path: "references/detail.md", Size: 3, Hash: digest("ref")}}
		exec(ctx, db, `INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content,references_manifest)
   VALUES($1,$2,1,$3,'manual','old','[]'),($1,$2,2,$4,'manual',$5,$6)`, user, key, digest("old"), digest(name), name, string(mustJSON(refs)))
		if i != 23 {
			exec(ctx, db, `INSERT INTO bot_skills VALUES($1,$2,$3)`, user, bot, key)
		}
		if i < 20 {
			expected[i] = protocol.Skill{ID: key, Version: 2, Name: name, Hash: digest(name), References: refs}
		}
	}
	job := f.a.dispatch(ctx, f.p, bot, input{"task": mustJSON("review"), "node_id": mustJSON("device")}, "full", dispatchOrigin{Session: f.origin, Turn: f.turn})
	frame := readSharedDispatch(t, ws)
	if frame.Job == nil || !reflect.DeepEqual(job.Skills, expected) || !reflect.DeepEqual(frame.Job.Skills, expected) {
		t.Fatal("dispatched skills differ from ordered mounted versions")
	}
	exec(ctx, db, `INSERT INTO skill_versions(user_id,skill_id,version,content_hash,source_type,content)
   SELECT user_id,skill_id,3,$2,'manual','new' FROM skill_versions WHERE user_id=$1 AND version=2`, user, digest("new"))
	f.fact(`SELECT FROM worker_skills WHERE user_id=$1 AND worker_id=$2 HAVING count(*)=20 AND bool_and(version=2)`, user, job.ID)
	send := func(m protocol.Message) {
		t.Helper()
		must(ws.WriteJSON(m))
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
		for {
			var reply protocol.Message
			must(ws.ReadJSON(&reply))
			if reply.Type == "heartbeat" {
				return
			}
			if reply.Type != "retire_skill" {
				t.Fatalf("unexpected reply %q", reply.Type)
			}
		}
	}
	result := protocol.Message{Type: protocol.WorkerResult, WorkerID: job.ID, Status: "succeeded", Log: "ready"}
	send(result)
	f.fact(`SELECT FROM workers w JOIN bot_sessions s ON (w.user_id,w.session_id)=(s.user_id,s.id)
    WHERE w.id=$1 AND w.status='succeeded' AND w.bot_id=$2 AND s.id=$3 AND s.unread_count=2 AND w.log_summary='ready'`, job.ID, bot, f.origin)
	result.Status = "failed"
	send(result)
	reauditWait(t, f.a, `SELECT FROM bots WHERE user_id=$1 AND id=$2 AND last_node_id='device' AND last_engine='claude'`, user, bot)
	f.fact(`SELECT FROM workers w JOIN bot_sessions s ON (w.user_id,w.session_id)=(s.user_id,s.id)
    WHERE w.id=$1 AND w.status='succeeded' AND s.unread_count=2 AND w.log_summary='ready'`, job.ID)
}
