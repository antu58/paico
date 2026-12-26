package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventrouter"
	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
	"github.com/nats-io/nats.go"
)

func TestCanonicalResourceRoutes(t *testing.T) {
	operations := map[string]string{}
	for _, r := range (&app{}).routes() {
		operations[r.Method+" "+r.Path] = r.Op
	}
	for _, retired := range []string{
		"GET /api/v1/secrets", "POST /api/v1/secrets", "PATCH /api/v1/secrets/{id}", "DELETE /api/v1/secrets/{id}", "POST /api/v1/secrets/{id}/reveal",
		"GET /api/v1/chat/resources", "GET /api/v1/cloud-agents", "PATCH /api/v1/cloud-agents", "GET /api/v1/chat-resources", "GET /api/v1/cloud/agents", "PATCH /api/v1/cloud/preferences", "PATCH /api/v1/sessions/{id}", "POST /api/v1/tasks/{id}/done",
		"GET /api/v1/projects/{id}/tasks", "POST /api/v1/projects/{id}/tasks", "POST /api/v1/tasks/{id}/complete", "POST /api/v1/tasks/{id}/cancel",
		"POST /api/v1/items", "PATCH /api/v1/items/{id}", "DELETE /api/v1/items/{id}", "DELETE /api/v1/tasks/{id}", "POST /api/v1/bots/{id}/tool-chat",
		"POST /api/v1/projects/bootstrap", "POST /api/v1/project-groups/bootstrap", "POST /api/v1/sessions/{id}/group-question",
		"GET /api/v1/items", "GET /api/v1/items/{id}", "GET /api/v1/connectors", "GET /api/v1/connectors/{id}", "PATCH /api/v1/connectors/{id}", "POST /api/v1/connectors/{id}/test",
		"POST /api/v1/connectors", "DELETE /api/v1/connectors/{id}", "GET /api/v1/connectors/{id}/status",
		"GET /api/v1/bots/{id}/webhooks", "POST /api/v1/bots/{id}/webhooks", "PATCH /api/v1/bots/{id}/webhooks/{webhookId}",
		"POST /api/v1/bots/{id}/webhooks/{webhookId}/rotate-secret", "POST /api/v1/bots/{id}/webhooks/{webhookId}/test", "DELETE /api/v1/bots/{id}/webhooks/{webhookId}",
	} {
		if op := operations[retired]; op != "" {
			t.Errorf("duplicate route %s (%s)", retired, op)
		}
	}
	for _, current := range []string{
		"GET /api/v1/nodes/{nodeId}/secrets", "PUT /api/v1/nodes/{nodeId}/secrets/{name}", "DELETE /api/v1/nodes/{nodeId}/secrets/{name}",
		"PATCH /api/v1/sessions/{id}/state", "PATCH /api/v1/tasks/{id}",
		"POST /api/v1/bots/{id}/connectors/{connectorId}/test", "POST /api/v1/webhooks/inbound/{publicId}",
		"HEAD /api/v1/users/{userId}/avatar/{sha256}", "GET /api/v1/workers/{id}/skills/{skill}/{version}",
	} {
		if operations[current] == "" {
			t.Errorf("missing route %s", current)
		}
	}
}

func TestDeletedAccountFencesBackgroundWork(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", digest(id()))
	connect, _ := reauditSocket(t, a, p, "codex")
	socket := connect("device")
	session := a.createChatSession(ctx, a.db, p, bot, "test")
	worker := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	if exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND avatar_file_id IS NOT NULL", p.UserID) {
		t.Fatal("fixture must not depend on an avatar")
	}
	schedule := id()
	exec(ctx, a.db, `WITH definition AS (INSERT INTO items(user_id,id,bot_id,title) VALUES ($1,$2,$3,'schedule') RETURNING id)
 INSERT INTO scheduled_tasks(task_id,user_id,id,executor_bot_id,schedule_kind,interval_seconds,content,next_run_at,request_id,retry,requested_at)
        VALUES($2,$1,$2,$3,'interval',3600,'review',now()-interval '1 hour',$4,false,now())`, p.UserID, schedule, bot, id())
	var hook connectorView
	must(json.Unmarshal(callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/connectors", "createBotConnector", `{"kind":"webhook","inbound_enabled":true,"enabled":true,"name":"review"}`, false, 201).Body.Bytes(), &hook))
	inbound := func() int {
		body := `{"event":"review"}`
		req := httptest.NewRequest("POST", "/api/v1/webhooks/inbound/"+hook.Config["public_id"].(string), strings.NewReader(body))
		req.RemoteAddr = a.gatewayIP + ":1234"
		req.Header = webhookdriver.SampleHeaders(hook.Config["adapter"].(string), hook.InboundSecret, id(), []byte(body), time.Now())
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		return w.Code
	}
	if inbound() != 202 {
		t.Fatal("active webhook admission failed")
	}
	for _, path := range []string{"/internal/cloud-node/users", "/internal/tools/dispatch_worker"} {
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatalf("legacy route %s: %d", path, w.Code)
		}
	}
	router := DomainEventRouter{app: a}
	msg := nats.NewMsg(identityEventSubject)
	event := id()
	msg.Header.Set(nats.MsgIdHdr, event)
	emit := func(issuer string) error {
		msg.Data = mustJSON(map[string]any{"schema_version": 1, "event_id": event, "event_type": "user.deleted", "issuer": issuer, "sub": p.Subject, "user_id": id(), "occurred_at": time.Now()})
		return router.consume(ctx, msg)
	}
	if !errors.Is(emit("https://other.example"), eventrouter.ErrInvalid) || !activeUser(ctx, a.db, p.UserID) {
		t.Fatal("issuer not enforced")
	}
	exec(ctx, a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,'private')", p.UserID, session, id(), id())
	must(emit(a.issuer))
	if exists(ctx, a.db, "SELECT FROM pending_outputs WHERE user_id=$1", p.UserID) {
		t.Fatal("pending output survived deletion")
	}
	if cmd := reauditReadCommand(t, socket, protocol.WorkerCancel); cmd.WorkerID != worker {
		t.Fatal("wrong execution canceled")
	}
	if _, _, err := socket.ReadMessage(); err == nil {
		t.Fatal("device socket remained open")
	}
	if !exists(ctx, a.db, "SELECT FROM workers WHERE user_id=$1 AND id=$2 AND status='canceled'", p.UserID, worker) {
		t.Fatal("worker still active")
	}
	must(emit(a.issuer))
	callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 403)
	if a.owner(ctx, a.db, p) || inbound() != 403 {
		t.Fatal("access survived deletion")
	}
	if exists(ctx, a.db, `SELECT FROM scheduled_tasks WHERE user_id=$1 AND (enabled OR status='active')
       UNION ALL SELECT FROM scheduled_tasks WHERE user_id=$1 AND request_id IS NOT NULL
       UNION ALL SELECT FROM connectors WHERE user_id=$1 AND enabled
       UNION ALL SELECT FROM bot_webhook_deliveries WHERE user_id=$1 AND status IN ('accepted','running')`, p.UserID) {
		t.Fatal("active work survived deletion")
	}
	if a.scheduler().claim(ctx, scheduleCandidate{UserID: p.UserID, ID: schedule}, true) != nil {
		t.Fatal("stale schedule claimed")
	}
	if exists(ctx, a.db, "SELECT FROM bound_ingress WHERE user_id=$1", p.UserID) {
		t.Fatal("stale webhook claimed")
	}
}

func TestItemDecisionCancellationAtomic(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	ctx := context.Background()
	for _, test := range []struct{ state, card, outcome string }{{"canceled", "canceled", "revoked"}, {"done", "confirmed", "accepted"}} {
		item := platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks", "createTask", `{"title":"review"}`, false, 201))
		key := item["id"].(string)
		path := "/api/v1/tasks/" + key
		task := platformObject(t, callPlatform(t, a, "PATCH", path, "updateTask", `{"status":"needs-you"}`, false, 200))
		var card struct {
			Task     string `json:"task_id"`
			Activity string `json:"activity_id"`
			Version  int    `json:"version"`
			Decision string `json:"decision"`
		}
		read := func() {
			var raw []byte
			must(a.db.QueryRow("SELECT "+publicQuestion+" FROM decisions d WHERE user_id=$1 AND task_id=$2 AND kind='item-decision'", p.UserID, key).Scan(&raw))
			must(json.Unmarshal(raw, &card))
		}
		read()
		activity := card.Activity
		if card.Task != key || activity == "" || float64(card.Version) != task["version"] {
			t.Fatal("missing original task binding", card)
		}
		callPlatform(t, a, "PATCH", path, "updateTask", fmt.Sprintf(`{"task_id":%q,"activity_id":%q,"status":"done","decision":"yes","expected_version":%d}`, key, activity, card.Version+1), false, 409)
		patch := func(ref string, status int) {
			callPlatform(t, a, "PATCH", path, "updateTask", fmt.Sprintf(`{"task_id":%q,"activity_id":%q,"status":%q,"decision":"yes","expected_version":%v}`, key, ref, test.state, task["version"]), false, status)
		}
		patch(id(), 409)
		patch(activity, 200)
		patch(activity, 409)
		read()
		if (card.Decision == "yes") != (test.state == "done") {
			t.Fatal("inconsistent historical answer", card)
		}
		if !exists(ctx, a.db, `SELECT FROM items i JOIN decisions d ON d.task_id=i.id JOIN session_messages m ON m.id=d.id JOIN bot_sessions s ON s.id=m.session_id
            JOIN event_outbox e ON e.resource_id=s.id AND e.type='question.updated' AND e.payload->>'activity_id'=d.id
            WHERE i.id=$1 AND i.status=$2 AND `+publicCardStatus+`=$3 AND d.status=$4 AND NOT s.needs_you AND NOT EXISTS(SELECT FROM notification_intents n WHERE n.user_id=d.user_id AND n.decisions ? d.id AND n.due_at IS NOT NULL)
            AND e.payload->>'status'=$3 AND e.payload->>'decision_status'=d.status AND e.payload->>'task_id'=i.id`, key, test.state, test.card, test.outcome) {
			t.Fatalf("inconsistent item decision for %s", test.state)
		}
	}
}

func TestOwnerTaskIntentAndVersion(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	create := func(title string, status int) map[string]any {
		return platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks", "createTask", fmt.Sprintf(`{"title":%q,"client_request_id":"create-one"}`, title), false, status))
	}
	task := create("review", 201)
	if task["id"] != create("review", 201)["id"] {
		t.Fatal("duplicate task")
	}
	retry := platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks", "createTask", `{"title":"review","client_request_id":"create-one"}`, false, 201))
	if retry["id"] != task["id"] {
		t.Fatal("explicit null changed unassigned task receipt")
	}
	create("other", 409)
	if !exists(context.Background(), a.db, "SELECT 1 FROM items WHERE user_id=$1 HAVING count(*)=1", p.UserID) {
		t.Fatal("intent not unique")
	}
	body := fmt.Sprintf(`{"title":"edit","expected_version":%v}`, task["version"])
	path := "/api/v1/tasks/" + task["id"].(string)
	callPlatform(t, a, "PATCH", path, "updateTask", body, false, 200)
	callPlatform(t, a, "PATCH", path, "updateTask", body, false, 409)
}
