package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
)

// The decision, its one child grant and the durable command commit together.
// Only this owner-only endpoint can mint the latter. No external text is
// replayed as an owner instruction, even on a retry after a crash.
func decideAdmission(ctx context.Context, t *sql.Tx, p actor, session, task, activity, approval, status string) {
	var goal, origin string
	err := t.QueryRowContext(ctx, `SELECT a.scope_json->>'goal',a.origin FROM admissions a JOIN decisions d ON (d.user_id,d.id,d.task_id,d.session_id,d.task_epoch)=(a.user_id,a.decision_id,a.task_id,a.session_id,a.task_epoch)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 WHERE a.user_id=$1 AND a.session_id=$2 AND a.task_id=$3 AND a.decision_id=$4 AND a.id=$5 AND a.status='pending' AND i.status='needs-you'
 AND a.expires_at>clock_timestamp() AND a.revoked_at IS NULL AND EXISTS(SELECT FROM bound_ingress r WHERE (r.user_id,r.id)=(a.user_id,a.id)) AND d.revision=1 AND d.kind='admission' AND d.status='pending'
 AND d.target_id=a.id AND d.payload_json->'proposal'=a.scope_json AND d.payload_json#>>'{card,description}'=a.scope_json->>'goal'
 FOR UPDATE`, p.UserID, session, task, activity, approval).Scan(&goal, &origin)
	require(err != sql.ErrNoRows, 409, "approval no longer active")
	must(err)
	settleDecision(ctx, t, p.UserID, session, activity, status, nil)
	accept := status == "allowed"
	changed(ctx, t, `UPDATE admissions SET status=CASE WHEN $3 THEN 'approved' ELSE 'declined' END WHERE user_id=$1 AND id=$2`, p.UserID, approval, accept)
	changed(ctx, t, `UPDATE items SET status=CASE WHEN $3 THEN 'doing' ELSE 'canceled' END WHERE user_id=$1 AND id=$2`, p.UserID, task, accept)
	if !accept {
		return
	}
	command := id()
	changed(ctx, t, `INSERT INTO admissions(user_id,id,channel,origin,source_id,parent_admission_id,actor,audience,bot_id,session_id,task_id,task_epoch,decision_id,scope_json,status,expires_at,policy_version)
 SELECT user_id,$3,'internal',origin,$3,id,actor,'internal',bot_id,session_id,task_id,task_epoch,decision_id,scope_json,'active',least(expires_at,now()+interval '1 hour'),policy_version
 FROM admissions WHERE user_id=$1 AND id=$2`, p.UserID, approval, command)
	changed(ctx, t, "UPDATE decisions SET result_ref=$3 WHERE user_id=$1 AND id=$2 AND result_ref IS NULL", p.UserID, activity, command)
	queueIngress(ctx, t, command, session, goal, origin, command, task)
}

// Bind pending decisions to the original grant, not merely its reusable task.
func (a *app) expireGrantDecisions(ctx context.Context, t *sql.Tx, user, task, grant string) {
	var pending []struct{ ID, Session, Worker, Node, Path, Question string }
	must(json.Unmarshal(many(ctx, t, `SELECT DISTINCT d.id,d.session_id AS session,w.id AS worker,w.node_id AS node,w.local_path AS path,w.pending_question_id AS question FROM decisions d
 JOIN admissions g ON (g.user_id,g.task_id,g.task_epoch)=(d.user_id,d.task_id,d.task_epoch)
 LEFT JOIN workers w ON d.kind='worker-decision' AND w.status='waiting_user'
 AND (w.user_id,w.id,w.task_id,w.task_epoch,w.session_id,w.pending_question_id)=
     (d.user_id,d.target_id,d.task_id,d.task_epoch,d.session_id,d.payload_json#>>'{card,worker_decision,question_id}')
 WHERE g.user_id=$1 AND g.task_id=$2 AND ($3='' OR g.id=$3) AND g.finalized_at IS NULL AND d.status='pending'
 AND (d.id=g.decision_id OR EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.id,c.grant_ref)=(d.user_id,d.id,g.id)))`, user, task, grant), &pending))
	for _, d := range pending {
		settleDecision(ctx, t, user, d.Session, d.ID, "expired", nil)
		if d.Worker != "" {
			var job workerJob
			job.UserID, job.ID, job.NodeID, job.Path = user, d.Worker, d.Node, d.Path
			cancelWorkerTx(ctx, t, job, "", d.Question)
			onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), user, d.Node) })
		}
	}
}

// A completed ingress turn retains only its original, expiring publication
// binding. The task is already closed, so executableIngress excludes it.
func closeTaskAdmissions(ctx context.Context, t *sql.Tx, user, task, grant string) {
	exec(ctx, t, `UPDATE admissions SET status='revoked',revoked_at=now()
	 WHERE user_id=$1 AND task_id=$2 AND status IN ('pending','active') AND finalized_at IS NULL
	 AND NOT (policy_version=2 AND status='active' AND id=$3)`, user, task, grant)
	if grant != "" {
		changed(ctx, t, `UPDATE admissions SET outcome='succeeded' WHERE user_id=$1 AND task_id=$2 AND id=$3 AND status='active' AND outcome IS DISTINCT FROM 'stopped'`, user, task, grant)
	}
}

func (a *app) expireAdmissions(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("admission expiration deferred")
		}
	}()
	a.settleIngress(ctx)
	var folders []struct{ User, Session, Decision string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS "User",session_id AS "Session",id AS "Decision" FROM decisions WHERE target_kind='working-folder-grant' AND status='pending' AND expires_at<=now() LIMIT 100`), &folders))
	for _, d := range folders {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.User)
			if exists(ctx, t, "SELECT FROM decisions WHERE user_id=$1 AND id=$2 AND status='pending' FOR UPDATE", d.User, d.Decision) {
				settleDecision(ctx, t, d.User, d.Session, d.Decision, "expired", nil)
			}
		})
	}
	var due []struct{ User, Session, Decision string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS "User",session_id AS "Session",decision_id AS "Decision" FROM admissions WHERE status='pending' AND expires_at<=now() LIMIT 100`), &due))
	for _, d := range due {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.User)
			if !exists(ctx, t, `SELECT FROM admissions WHERE user_id=$1 AND decision_id=$2 AND status='pending' AND expires_at<=now() FOR UPDATE`, d.User, d.Decision) {
				return
			}
			settleDecision(ctx, t, d.User, d.Session, d.Decision, "expired", nil)
			exec(ctx, t, `UPDATE admissions SET status='expired' WHERE user_id=$1 AND decision_id=$2`, d.User, d.Decision)
			exec(ctx, t, `UPDATE items i SET status='canceled',cancel_reason=$3 FROM admissions g
 WHERE g.user_id=$1 AND g.decision_id=$2 AND (i.user_id,i.id,i.epoch)=(g.user_id,g.task_id,g.task_epoch)
 AND i.status='needs-you'`, d.User, d.Decision, localized(userLanguage(ctx, t, d.User), "请求已过期", "Request expired"))
		})
	}
}
