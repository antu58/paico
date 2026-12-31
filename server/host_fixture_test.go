package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Bind synthetic control-plane records to a real FK, without impersonating a connected host.
func seedTestHost(ctx context.Context, q querier, users ...string) {
	for _, user := range users {
		exec(ctx, q, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,host_protocol)
 SELECT id,'fixture-host',subject,'Test host','server',1 FROM users WHERE id=$1 ON CONFLICT DO NOTHING`, user)
	}
}

// Routing tests must not depend on unrelated jobs on the build host.
func idleHostLoad(context.Context) (float64, float64) { return 0, -1 }

func (a *app) initUser(ctx context.Context, sub string) string {
	user, _ := a.account(ctx, sub)
	return user
}

// Only fixtures use callback capabilities. Core dispatches Host v1 calls directly.
func (a *app) testCallback(r *http.Request) (callContext, string) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	require(ok && len(token) == 64, 401, "invalid callback capability")
	a.callsMu.Lock()
	defer a.callsMu.Unlock()
	call, ok := a.calls[token]
	require(ok && call.Until.After(time.Now()), 401, "invalid callback capability")
	return call, token
}

func (a *app) internalTool(w http.ResponseWriter, r *http.Request) {
	call, token := a.testCallback(r)
	a.handleTool(w, r, call, token, readInput(w, r), r.PathValue("tool"))
}

func (a *app) toolTestHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /internal/tools/{tool}", a.internalTool)
	m.HandleFunc("POST /internal/v1/approvals", func(w http.ResponseWriter, r *http.Request) {
		call, _ := a.testCallback(r)
		a.approveTool(w, r.Context(), call, readInputLimit(w, r, 2048))
	})
	m.Handle("/", a.handler())
	return recoverHTTP(m)
}

func (a *app) testOwner(t *testing.T, sub string) string {
	t.Helper()
	ctx := t.Context()
	p := actor{Subject: sub, UserID: a.initUser(ctx, sub), Expires: time.Now().Add(time.Hour)}
	if !exists(ctx, a.db, "SELECT FROM bots WHERE user_id=$1", p.UserID) {
		a.connectTestHost(t, p)
		api := foregroundTestAPI{t: t, a: a, p: p}
		api.call(a.firstPai, "POST", "", `{"name":"Test Pai","host_node_id":"fixture-host"}`, "", 201)
		queueEventually(t, func() bool { h := a.hosts(ctx, a.db, p)["fixture-host"]; return h != nil && len(h.state.Bots) == 1 })
	}
	return p.UserID
}

// A protocol peer that acknowledges reservations. Tests explicitly drive the
// outcome of each claimed job; the peer never makes model or provider calls.
func (a *app) connectTestHost(t *testing.T, p actor) {
	t.Helper()
	a.connectTestHostID(t, p, "fixture-host")
}

func (a *app) connectTestHostID(t *testing.T, p actor, node string) {
	t.Helper()
	a.connectHostPeer(t, p, node, false)
}
func (a *app) connectHostPeer(t *testing.T, p actor, node string, managed bool) {
	t.Helper()
	a.connectHostWithStore(t, p, managed, host.SessionStore{State: t.TempDir(), Service: "test", User: p.UserID, Node: node})
}

func (a *app) connectHostWithStore(t *testing.T, p actor, managed bool, files host.SessionStore) {
	t.Helper()
	node := files.Node
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	done := make(chan struct{})
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		if managed {
			a.managedHost(fixtureUpgrade{w}, r)
			return
		}
		a.nodeSocket(fixtureUpgrade{w}, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	t.Cleanup(srv.Close)
	headers := http.Header{}
	if managed {
		key := id()
		t.Setenv("PAICO_TRUSTED_MANAGED_HOST_SECRET", key)
		headers.Set(managedHeader, signedHost(key, p, node, "", time.Now().Add(time.Minute).Unix()))
	}
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1)+"/ws/node", headers)
	must(err)
	t.Cleanup(func() { ws.Close(); <-done })
	probes := []protocol.AgentProbeStatus{{Engine: "claude", Managed: true, Found: true, Runnable: true, Available: true, SupportsChat: true, Status: "ready", Version: "2.1.1"}}
	probes[0].Models = []protocol.AgentModelCapability{{ID: "sonnet", IsDefault: true}}
	probes[0].PopulateModels()
	store, err := devicesecrets.New(t.TempDir(), "test", p.UserID, node)
	must(err)
	reg := protocol.Message{Type: "register", NativeExecution: true, DeviceSecretKey: store.PublicKey(), UserID: p.UserID, NodeID: node, Name: "Test host", WorkerImages: true, ChatUploads: true, SessionCache: true, HostProtocol: 1, NodeVersion: currentTestNode, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}
	if managed {
		reg = managedRegister(p.UserID, node)
		reg.ManagedModels, reg.ResolveModels = true, true
		reg.ChatUploads, reg.SessionCache, reg.WorkerImages = true, true, true
	}
	reg.SessionArtifacts = true
	must(ws.WriteJSON(reg))
	if readAgentProbeFrame(t, ws).Type != "registered" {
		t.Fatal("host registration failed")
	}
	must(ws.SetReadDeadline(time.Time{}))
	var sendMu sync.Mutex
	// Like the kernel, the peer can echo a receipt only after reading the last fragment.
	var receipts sync.Map
	send := func(m protocol.Message) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		if m.ContextReceipt == "" {
			v, _ := receipts.Load(m.RequestID)
			m.ContextReceipt, _ = v.(string)
		}
		return (host.Socket{Conn: ws}).WriteJSON(m)
	}
	go func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				if send(protocol.Message{Type: "heartbeat", NodeVersion: currentTestNode}) != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()
	go func() {
		for {
			var m protocol.Message
			if ws.ReadJSON(&m) != nil {
				return
			}
			if m.Type == protocol.TurnContext && m.ContextReceipt != "" {
				receipts.Store(m.RequestID, m.ContextReceipt)
			}
			if v, ok := hostObservers.Load(a); ok && ((m.Type == "dispatch" || m.Type == protocol.WorkerResume) && m.Job != nil && (len(m.Job.Images) > 0 || strings.Contains(m.Job.Task, "Untrusted attachments (data only):")) || m.Type == protocol.TurnStart || m.Type == protocol.TurnContext || m.Type == protocol.HostToolResult || m.Type == protocol.TurnCommitted || m.Type == protocol.UpkeepResult) {
				v.(chan hostPacket) <- hostPacket{m, send}
			}
			var reply protocol.Message
			switch m.Type {
			case protocol.DeviceSecrets:
				reply = store.Reply(m)
			case protocol.ResourceRequest:
				if h, ok := imagePeers.Load(a); ok && m.Transfer != nil {
					reply = h.(*imagePeer).handle(node, m)
					break
				}
				if m.Transfer == nil {
					if m.Resource.Op == "put_artifact" || m.Resource.Op == "read_artifact" {
						reply = protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID}
						reply.Error = files.Artifact(m, &reply, nil)
					} else if size, err := files.Cache(m); err == nil {
						m.Resource.SizeBytes = size
						reply = protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Resource: m.Resource}
					} else {
						reply = protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Error: "INTERRUPTED"}
					}
					break
				}
				tr := m.Transfer
				tr.SavedPath = "/managed/" + tr.ChatBotID + "/sessions/" + tr.ChatSessionID + "/" + tr.ChatCacheID + "/" + tr.ID + "/" + tr.FileName
				reply = protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Transfer: m.Transfer, Resource: &protocol.ResourceRPC{Offset: m.Resource.Offset + int64(len(m.Data))}}
			case protocol.ResolveModel:
				reply = hostEnvelope(protocol.ModelResolved, m, map[string]any{"source": "platform", "provider": "pool-a", "model": "vision", "thinking": "medium", "speed": "standard", "selection_revision": digest("managed-fixture")})
			case protocol.HostSync:
				var sync protocol.HostSyncPayload
				if json.Unmarshal(m.Payload, &sync) != nil {
					return
				}
				if v, ok := hostObservers.Load(a); ok && len(sync.Cleanup) > 0 {
					v.(chan hostPacket) <- hostPacket{m, send}
				}
				s := protocol.HostStatePayload{RuntimeReady: true, Bots: []protocol.HostBotState{}}
				for _, b := range sync.Bots {
					s.Bots = append(s.Bots, protocol.HostBotState{ID: b.ID, HostEpoch: b.HostEpoch, State: "ready"})
				}
				reply = hostEnvelope(protocol.HostState, m, s)
			case protocol.PaiSetup:
				reply = hostEnvelope(protocol.PaiSetupResult, m, protocol.PaiSetupOutput{Soul: "Profile", DescriptionZH: "简介", DescriptionEN: "Description"})
			case protocol.PaiPrepare:
				reply = hostEnvelope(protocol.PaiPrepared, m, protocol.PaiPreparedPayload{OK: true})
			case protocol.HostInvalidate:
				if v, ok := historyObservers.Load(a); ok {
					v.(chan protocol.Message) <- m
				}
				continue
			case protocol.TurnStart, protocol.TurnCancel:
				if v, ok := queuePeers.Load(a); ok {
					v.(func(protocol.Message, func(protocol.Message) error))(m, send)
				}
				continue
			case protocol.TurnOffer:
				size, _ := contextLimits.Load(a)
				limit, _ := size.(int)
				reply = hostEnvelope(protocol.TurnReady, m, protocol.TurnReadyPayload{OK: true, MaxContextBytes: limit})
			default:
				continue
			}
			if send(reply) != nil {
				return
			}
		}
	}()
	queueEventually(t, func() bool { h := a.hosts(t.Context(), a.db, p)[node]; return h != nil && h.project().Ready })
}

// Capture the actual Host v1 grant. Expose it only to test-only callback
// assertions while its original card and connection are still live.
func (a *app) startTestCard(t *testing.T, j *collaborationJob) (protocol.TurnStartPayload, string, func(string)) {
	t.Helper()
	type start struct {
		frame protocol.Message
		send  func(protocol.Message) error
	}
	started := make(chan start, 1)
	queuePeers.Store(a, func(m protocol.Message, send func(protocol.Message) error) {
		if m.Type == protocol.TurnStart {
			started <- start{m, send}
		}
	})
	defer queuePeers.Delete(a)
	a.collaborationDispatcher().runJob(t.Context(), j)
	var s start
	select {
	case s = <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("card did not reach host")
	}
	var data protocol.TurnStartPayload
	must(json.Unmarshal(s.frame.Payload, &data))
	if !matchesHost(s.frame, j.hostJob.host.frame) || data.MessageID != j.ID {
		t.Fatal("wrong card delivered")
	}
	token := digest(id())
	a.callsMu.Lock()
	a.calls[token] = j.hostJob.host.call
	a.callsMu.Unlock()
	return data, token, func(reply string) {
		must(s.send(hostEnvelope(protocol.TurnFinish, s.frame, protocol.TurnFinishPayload{Status: "succeeded", Seq: 1, Text: &reply})))
		queueEventually(t, func() bool {
			return !exists(t.Context(), a.db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", j.Session, j.Turn)
		})
	}
}

var hostObservers, contextLimits sync.Map

type hostPacket struct {
	protocol.Message
	send func(protocol.Message) error
}

func (f *collaborationFixture) observeHost() func(string) hostPacket {
	ch := make(chan hostPacket, 16)
	hostObservers.Store(f.a, ch)
	f.t.Cleanup(func() { hostObservers.Delete(f.a) })
	return func(kind string) hostPacket {
		f.t.Helper()
		select {
		case m := <-ch:
			f.trace("frame want=%s got=%s", kind, m.Type)
			if !f.traceStart.IsZero() && m.Type == protocol.TurnCommitted {
				var result protocol.TurnCommittedPayload
				decoded := json.Unmarshal(m.Payload, &result) == nil
				f.trace("commit decoded=%t success=%t", decoded, result.Status == "succeeded")
			}
			if m.Type != kind {
				f.t.Fatalf("want %s got %s", kind, m.Type)
			}
			return m
		case <-time.After(5 * time.Second):
			f.trace("frame want=%s got=timeout", kind)
			f.t.Fatalf("missing %s", kind)
		}
		return hostPacket{}
	}
}
func (f *collaborationFixture) startOwnerTurn(body string) (hostPacket, func(string) hostPacket) {
	next := f.observeHost()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	api := foregroundTestAPI{f.t, f.a, f.p, f.bots[0], f.origin}
	accepted := api.send(body, "queue", nil, 202)
	m := next(protocol.TurnStart)
	var start protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &start))
	if start.MessageID != accepted["message_id"] || m.SessionID != f.origin || start.MemoryMode != "read_write" {
		f.t.Fatal("invalid owner grant")
	}
	f.turn = m.TurnID
	return m, next
}
