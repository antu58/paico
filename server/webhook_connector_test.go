package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func TestUnifiedWebhookDirectionsPostgres(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("e", 64))
	user := a.testOwner(t, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	base := "/api/v1/bots/" + bot + "/connectors"
	manage := func(method, path, op string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw := ""
		if body != nil {
			raw = string(mustJSON(body))
		}
		return callPlatform(t, a, method, path, op, raw, false, status)
	}
	create := func(fields map[string]any, status int) connectorView {
		t.Helper()
		fields["kind"], fields["enabled"], fields["name"] = "webhook", true, "integration"
		r := manage("POST", base, "createBotConnector", fields, status)
		var v connectorView
		if status == 201 {
			if strings.Contains(r.Body.String(), `"bindings":`) || strings.Contains(r.Body.String(), `"has_signing_secret":`) {
				t.Fatal("unexpected connector fields")
			}
			must(json.Unmarshal(r.Body.Bytes(), &v))
		}
		return v
	}
	create(map[string]any{"inbound_enabled": false, "outbound_enabled": false}, 400)
	create(map[string]any{"outbound_enabled": true}, 400)
	create(map[string]any{"outbound_enabled": true, "target_url": "https://127.0.0.1/blocked"}, 400)
	v := create(map[string]any{"inbound_enabled": true}, 201)
	if v.InboundSecret == "" || v.BotID != bot || v.Config["outbound_enabled"] != false {
		t.Fatal("inbound-only create")
	}
	url := v.Config["inbound_url"].(string)
	path := base + "/" + v.ID
	test := func(v connectorView, want bool) {
		t.Helper()
		var result connectorTestResult
		must(json.Unmarshal(manage("POST", base+"/"+v.ID+"/test", "testBotConnector", nil, 200).Body.Bytes(), &result))
		if result.OK != want {
			t.Fatalf("test: %+v", result)
		}
	}
	test(v, true)
	rotate := manage("POST", path+"/rotate-secret", "rotateBotConnectorSecret", map[string]any{"inbound_secret": "new-provider-issued-test-secret"}, 200)
	var rotated connectorView
	must(json.Unmarshal(rotate.Body.Bytes(), &rotated))
	if rotated.InboundSecret != "new-provider-issued-test-secret" || rotated.InboundSecret == v.InboundSecret || rotated.Config["inbound_url"] != url {
		t.Fatal("invalid rotation")
	}
	raw := `{"event_key":"deploy"}`
	inbound := func(secret string, code int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, strings.TrimPrefix(url, a.issuer), strings.NewReader(raw))
		r.RemoteAddr = a.gatewayIP + ":2000"
		r.Header.Set("X-Skiff-Signature-256", "sha256="+webhookdriver.Hex(secret, []byte(raw)))
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("inbound %d want %d: %s", w.Code, code, w.Body.String())
		}
		return platformObject(t, w)
	}
	inbound(v.InboundSecret, 401)
	events := make(chan string, 16)
	const secret = "fixture-outgoing-secret"
	sink := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		must(err)
		if r.Method != "PUT" || r.URL.Path != "/sink" || r.Header.Get("X-Partner") != "sha256="+webhookdriver.Hex(secret, b) {
			t.Error("incorrect outbound configuration or signature")
		}
		var msg map[string]any
		must(json.Unmarshal(b, &msg))
		if ev, ok := msg["event"].(string); ok {
			events <- ev
		} else if msg["summary"] != "" && msg["summary"] == msg["reply"] && !strings.Contains(string(b), "private") {
			events <- "reply"
		} else {
			t.Errorf("unexpected callback %v", msg)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()
	target := sink.URL + "/sink"
	a.connectorHTTP.webhookClient = sink.Client()
	a.connectorHTTP.validateTarget = func(ctx context.Context, raw string) error {
		if raw == target {
			return nil
		}
		return webhookdriver.ValidateTarget(ctx, raw)
	}
	manage("PATCH", path, "updateBotConnector", map[string]any{"outbound_enabled": true, "reply_callback": true, "target_url": target, "http_method": "PUT", "signing_header": "X-Partner", "outbound_secret": secret, "events": []string{"worker.completed", "worker.failed", "schedule.failed", "bot.send"}}, 200)
	test(v, true)
	job := inbound(rotated.InboundSecret, 202)
	if !exists(ctx, a.db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND connector_id=$2 AND connector_kind='webhook'`, job["session_id"], v.ID) {
		t.Fatal("missing real member session")
	}
	d := a.webhookDispatcher()
	if d.workCallback(ctx) {
		t.Fatal("early callback")
	}
	approveAndFinish(t, a, ctx, job["task_id"].(string))
	if !d.workCallback(ctx) || d.workCallback(ctx) {
		t.Fatal("missing queued callback")
	}
	for _, status := range []string{"succeeded", "failed"} {
		exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,status) VALUES($1,$2,$3,'fixture-host','claude','test',$4)`, user, id(), bot, status)
		if !a.workConnectorWebhook(ctx) {
			t.Fatal("missing member event")
		}
	}
	schedule := id()
	exec(ctx, a.db, `WITH definition AS (INSERT INTO items(user_id,id,bot_id,title) VALUES ($1,$2,$3,'schedule') RETURNING id)
 INSERT INTO scheduled_tasks(task_id,user_id,id,executor_bot_id,schedule_kind,content) VALUES($2,$1,$2,$3,'once','test')`, user, schedule, bot)
	exec(ctx, a.db, `INSERT INTO user_notifications(user_id,id,kind,title,message,resource_id) VALUES($1,$2,'schedule.failed','test','failed',$3)`, user, id(), schedule)
	if !a.workConnectorWebhook(ctx) {
		t.Fatal("missing schedule event")
	}
	for _, want := range []string{"connector.test", "reply", "worker.completed", "worker.failed", "schedule.failed"} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("delivery %q, want %q", got, want)
			}
		default:
			t.Fatalf("missing %q", want)
		}
	}
	// Another member's completed worker cannot trigger this member's subscription.
	other := id()
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Other','a','a')`, user, other)
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,status) VALUES($1,$2,$3,'fixture-host','claude','test','succeeded')`, user, id(), other)
	if a.workConnectorWebhook(ctx) {
		t.Fatal("cross-member event")
	}
	// Turn off outbound after admission, before either queue is consumed.
	second := inbound(rotated.InboundSecret, 202)
	approveAndFinish(t, a, ctx, second["task_id"].(string))
	exec(ctx, a.db, "INSERT INTO connector_webhook_queue(user_id,connector_id,event,payload) VALUES($1,$2,'bot.send','{}')", user, v.ID)
	manage("PATCH", path, "updateBotConnector", map[string]any{"outbound_enabled": false, "target_url": ""}, 200)
	if !d.workCallback(ctx) || !a.workConnectorWebhook(ctx) || len(events) != 0 {
		t.Fatal("disabled outbound performed I/O")
	}
	out := create(map[string]any{"outbound_enabled": true, "target_url": target, "http_method": "PUT", "signing_header": "X-Partner", "outbound_secret": secret}, 201)
	if out.InboundSecret != "" || out.Config["public_id"] != nil {
		t.Fatal("outbound-only exposes inbound")
	}
	test(out, true)
	manage("PATCH", path, "updateBotConnector", map[string]any{"inbound_enabled": false, "outbound_enabled": true, "target_url": target}, 200)
	inbound(rotated.InboundSecret, 403)
	// Credential responses are single-use views; ordinary reads only expose the hint.
	list := manage("GET", base, "listBotConnectors", nil, 200).Body.String()
	if strings.Contains(list, secret) || strings.Contains(list, rotated.InboundSecret) {
		t.Fatal("credential exposed on read")
	}
}
