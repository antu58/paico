package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/google/uuid"
)

func (a *app) codexResetCredits(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	node, agent := r.PathValue("nodeId"), safeID(r.PathValue("agentId"))
	require(validNode.MatchString(node), 404, "device not found")
	require(exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
	var generation string
	var online bool
	var enabled bool
	var engine string
	must(a.db.QueryRowContext(ctx, `SELECT COALESCE(n.connection_id,''),n.online AND n.supports_agents,a.enabled,a.engine FROM agent_nodes n JOIN node_agents a ON (n.user_id,n.id)=(a.user_id,a.node_id) WHERE n.user_id=$1 AND n.id=$2 AND a.id=$3 AND n.owner_subject=$4`, p.UserID, node, agent, p.Subject).Scan(&generation, &online, &enabled, &engine))
	require(engine == "codex" && enabled, 409, "CODEX_RESET_UNAVAILABLE: Codex is not enabled")
	if node == "cloud" {
		require(!a.userManaged() && a.cloudAgentSnapshot().enabled["codex"], 409, "CODEX_RESET_UNAVAILABLE: Codex is unavailable")
	}
	require(online, 409, "CODEX_RESET_OFFLINE: Device is offline")
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	available := n != nil && n.engines["codex"]
	a.nodesMu.Unlock()
	require(n != nil && n.generation == generation && time.Unix(0, n.expiresAt.Load()).After(time.Now()), 409, "CODEX_RESET_OFFLINE: Device is offline")
	require(available, 409, "CODEX_RESET_UNAVAILABLE: Codex is unavailable")
	message := protocol.Message{Type: protocol.CodexResetCreditsRead, RequestID: id()}
	if r.Method == "POST" {
		i := readInputLimit(w, r, 4096)
		// Credit identifiers are opaque: do not trim or otherwise transform
		// them before forwarding to the account service.
		optionalString := func(field string) *string {
			var value *string
			if raw, ok := i[field]; ok {
				require(json.Unmarshal(raw, &value) == nil, 400, "invalid "+field)
			}
			return value
		}
		key := ""
		if value := optionalString("idempotency_key"); value != nil {
			key = *value
		}
		if key == "" {
			key = uuid.NewString()
		}
		require(len(key) <= 128, 400, "invalid idempotency key")
		credit := optionalString("credit_id")
		require(credit == nil || len(*credit) > 0 && len(*credit) <= 512, 400, "invalid credit id")
		request := &protocol.CodexResetCreditRequest{IdempotencyKey: key}
		request.CreditID = credit
		message.Type = protocol.CodexResetCreditsConsume
		message.ResetCreditRequest = request
	}
	replies := make(chan protocol.Message, 1)
	n.sessionMu.Lock()
	connected := !n.disconnected
	busy := len(n.resetPending) > 0
	if connected && !busy {
		if n.resetPending == nil {
			n.resetPending = make(map[string]chan protocol.Message)
		}
		n.resetPending[message.RequestID] = replies
	}
	n.sessionMu.Unlock()
	require(connected, 409, "CODEX_RESET_OFFLINE: Device is offline")
	require(!busy, 409, "CODEX_RESET_BUSY: A reset card request is already in progress")
	defer func() { n.sessionMu.Lock(); delete(n.resetPending, message.RequestID); n.sessionMu.Unlock() }()
	deadline, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()
	require(n.send(message) == nil, 409, "CODEX_RESET_OFFLINE: Device disconnected")
	select {
	case <-deadline.Done():
		fail(504, "CODEX_RESET_TIMEOUT: Codex did not respond in time")
	case reply, ok := <-replies:
		require(ok, 409, "CODEX_RESET_OFFLINE: Device disconnected")
		switch reply.Error {
		case "CODEX_RESET_BUSY":
			fail(409, "CODEX_RESET_BUSY: Please wait and try again")
		case "CODEX_RESET_TIMEOUT":
			fail(504, "CODEX_RESET_TIMEOUT: Codex did not respond in time")
		case "":
		default:
			fail(502, "CODEX_RESET_UNAVAILABLE: Could not read Codex reset cards")
		}
		result := reply.ResetCreditResult
		require(result != nil, 502, "CODEX_RESET_UNAVAILABLE: Codex returned no response")
		if r.Method == "GET" {
			require(result.CodexResetCredits != nil, 502, "CODEX_RESET_UNAVAILABLE: Could not read reset cards")
		} else {
			switch result.Outcome {
			case "reset", "nothingToReset", "noCredit", "alreadyRedeemed":
			default:
				fail(502, "CODEX_RESET_UNAVAILABLE: Unexpected Codex response")
			}
		}
		jsonOut(w, 200, result)
	}
}

// Process the authoritative quota in socket order, before a subsequent
// heartbeat can supersede it. The generation and enabled agent are fenced
// in SQL; unsolicited or stale responses never write telemetry.
func (a *app) forwardCodexResetResult(ctx context.Context, user, node string, n *nodeConn, m protocol.Message) {
	n.sessionMu.Lock()
	pending := n.resetPending[m.RequestID] != nil
	n.sessionMu.Unlock()
	if !pending {
		return
	}
	if result := m.ResetCreditResult; m.Error == "" && result != nil && result.CodexResetCredits != nil {
		scope := "user"
		if node == "cloud" {
			scope = "shared"
		}
		result.Quota = cleanQuota(result.Quota, scope, time.Now())
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			res, err := t.ExecContext(ctx, `UPDATE node_agents a SET quota=$4::jsonb FROM agent_nodes n
					WHERE (a.user_id,a.node_id)=(n.user_id,n.id) AND a.user_id=$1 AND a.node_id=$2 AND n.connection_id=$3 AND n.online AND a.engine='codex' AND a.enabled AND a.quota IS DISTINCT FROM $4::jsonb`, user, node, n.generation, telemetryJSON(result.Quota))
			must(err)
			count, err := res.RowsAffected()
			must(err)
			if count > 0 {
				// node.agent.updated is emitted by the existing table
				// trigger; also invalidate the node detail itself.
				exec(ctx, t, "INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('node.updated',$1,'node',$2,'{}')", user, node)
			}
		})
	}
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	if ch := n.resetPending[m.RequestID]; ch != nil {
		select {
		case ch <- m:
		default:
		}
	}
}
