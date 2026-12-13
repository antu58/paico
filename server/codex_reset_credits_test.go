package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestCodexResetCreditsRESTAndNodeRPC(t *testing.T) {
	a := platformTestApp(t)
	db := a.db
	ctx := context.Background()
	user, other := id(), id()
	p := actor{UserID: user, Subject: "reset-owner", Expires: time.Now().Add(time.Hour)}
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2),($3,'other-owner')", user, p.Subject, other)
	agent, agy, disabled := id(), id(), id()
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents) VALUES
		($1,'device',$2,'Desktop','desktop',true),($1,'offline',$2,'Offline','server',true),($3,'not-mine','other-owner','Other','server',true)`, user, p.Subject, other)
	exec(ctx, db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled) VALUES
		($1,'device',$2,'codex','Codex',true),($1,'device',$3,'agy','Agy',true),($1,'offline',$4,'codex','Codex',true)`, user, agent, agy, disabled)

	connect := func(node string, shared bool) *websocket.Conn {
		t.Helper()
		srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c := context.WithValue(r.Context(), contextKey{}, p)
			if shared {
				c = context.WithValue(c, sharedNodeKey{}, true)
			}
			a.nodeSocket(w, r.WithContext(c))
		})))
		t.Cleanup(srv.Close)
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
		probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true, Available: true}}
		err = ws.WriteJSON(protocol.Message{Type: "register", UserID: user, NodeID: node, Name: node, Engines: []string{"codex"}, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}})
		if err != nil {
			t.Fatal(err)
		}
		var m protocol.Message
		if err = ws.ReadJSON(&m); err != nil || m.Type != "registered" {
			t.Fatalf("register: %+v %v", m, err)
		}
		return ws
	}
	ws := connect("device", false)
	call := func(p actor, node, agent, method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/nodes/"+node+"/agents/"+agent+"/reset-credits", strings.NewReader(body))
		r.SetPathValue("nodeId", node)
		r.SetPathValue("agentId", agent)
		r = r.WithContext(context.WithValue(r.Context(), contextKey{}, p))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.codexResetCredits)).ServeHTTP(w, r)
		return w
	}
	denied := func(p actor, node, agent, method, body string, want int) {
		t.Helper()
		if w := call(p, node, agent, method, body); w.Code != want {
			t.Fatalf("expected %d got %d: %s", want, w.Code, w.Body.String())
		}
	}
	denied(actor{UserID: user, Subject: "other-owner", Expires: p.Expires}, "device", agent, "GET", "", 403)
	denied(p, "not-mine", agent, "GET", "", 404)
	denied(p, "device", agy, "GET", "", 409)
	denied(p, "offline", disabled, "GET", "", 409)
	exec(ctx, db, "UPDATE node_agents SET enabled=false WHERE user_id=$1 AND id=$2", user, agent)
	denied(p, "device", agent, "GET", "", 409)
	exec(ctx, db, "UPDATE node_agents SET enabled=true WHERE user_id=$1 AND id=$2", user, agent)

	exchange := func(ws *websocket.Conn, node, agent, method, body, outcome string, check func(protocol.Message)) *protocol.CodexResetCreditResult {
		t.Helper()
		replies := make(chan *httptest.ResponseRecorder, 1)
		go func() { replies <- call(p, node, agent, method, body) }()
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		check(m)
		now := time.Now().UTC()
		used := 50.0
		if outcome == "reset" {
			used = 0
		}
		result := &protocol.CodexResetCreditResult{Outcome: outcome, CodexResetCredits: &protocol.CodexResetCredits{AvailableCount: 1, Credits: []protocol.CodexResetCredit{{ID: "card-1", Status: "available", ResetType: "codexRateLimits", GrantedAt: now.Unix()}}}, Quota: &protocol.AgentQuota{UpdatedAt: &now, Windows: []protocol.QuotaWindow{{Name: "5小时窗口", UsedPercent: &used}}}}
		if err := ws.WriteJSON(protocol.Message{Type: protocol.CodexResetCreditsResult, RequestID: m.RequestID, ResetCreditResult: result}); err != nil {
			t.Fatal(err)
		}
		select {
		case w := <-replies:
			if w.Code != 200 {
				t.Fatalf("bad response: %d %s", w.Code, w.Body.String())
			}
			var got protocol.CodexResetCreditResult
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.CodexResetCredits == nil || got.AvailableCount != 1 || got.Credits[0].ID != "card-1" || got.Outcome != outcome || got.Quota == nil || *got.Quota.Windows[0].UsedPercent != used {
				t.Fatalf("unexpected response %+v", got)
			}
			return &got
		case <-time.After(5 * time.Second):
			t.Fatal("REST reply not forwarded")
		}
		return nil
	}
	exchange(ws, "device", agent, "GET", "", "", func(m protocol.Message) {
		if m.Type != protocol.CodexResetCreditsRead || m.ResetCreditRequest != nil || !validID.MatchString(m.RequestID) {
			t.Fatalf("bad frame %+v", m)
		}
	})
	for _, outcome := range []string{"nothingToReset", "noCredit", "alreadyRedeemed", "reset"} {
		exchange(ws, "device", agent, "POST", `{"credit_id":"card-1","idempotency_key":"fixture-key"}`, outcome, func(m protocol.Message) {
			if m.Type != protocol.CodexResetCreditsConsume || m.ResetCreditRequest == nil || m.ResetCreditRequest.CreditID == nil || *m.ResetCreditRequest.CreditID != "card-1" || m.ResetCreditRequest.IdempotencyKey != "fixture-key" {
				t.Fatalf("bad frame %+v", m)
			}
		})
	}
	if !exists(ctx, db, `SELECT 1 FROM node_agents WHERE user_id=$1 AND id=$2 AND (quota->'windows'->0->>'used_percent')::numeric=0`, user, agent) {
		t.Fatal("confirmed reset not persisted")
	}
	if !exists(ctx, db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id='device'`, user) {
		t.Fatal("node update missing")
	}

	a.cloudAgentsMu.Lock()
	a.cloudAgents.enabled = map[string]bool{"codex": true}
	a.cloudAgentsMu.Unlock()
	cloud := connect("cloud", true)
	var cloudAgent string
	must(db.QueryRow("SELECT id FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND engine='codex'", user).Scan(&cloudAgent))
	got := exchange(cloud, "cloud", cloudAgent, "POST", `{"credit_id":null}`, "reset", func(m protocol.Message) {
		if m.ResetCreditRequest == nil || m.ResetCreditRequest.CreditID != nil {
			t.Fatalf("null card not forwarded: %+v", m)
		}
		if _, err := uuid.Parse(m.ResetCreditRequest.IdempotencyKey); err != nil {
			t.Fatalf("server did not generate UUID: %v", err)
		}
	})
	if got.Quota.Scope != "shared" {
		t.Fatal("cloud quota should be shared")
	}

	// Closing an active socket must release a waiting REST request promptly.
	replies := make(chan *httptest.ResponseRecorder, 1)
	go func() { replies <- call(p, "device", agent, "GET", "") }()
	var pending protocol.Message
	if err := ws.ReadJSON(&pending); err != nil {
		t.Fatal(err)
	}
	ws.Close()
	select {
	case w := <-replies:
		if w.Code != 409 {
			t.Fatalf("unexpected disconnect error: %d %s", w.Code, w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("disconnect did not release RPC")
	}
}
