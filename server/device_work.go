package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/lib/pq"

	"github.com/antu58/paico/packages/protocol"
)

const devicePausedCode = "device_paused"

var errDevicePaused = errors.New(devicePausedCode)

type devicePaused string

func (name devicePaused) message(lang string) string {
	return localized(lang, "主人已暂停设备「"+string(name)+"」接单，无法派发或访问。请主人在设备页手动开启接单。", "The owner paused work on “"+string(name)+"”. Dispatch and access are blocked. Ask the owner to enable Accept work in Devices.")
}

func (name devicePaused) toolResult(lang string) protocol.ToolResultPayload {
	return protocol.ToolResultPayload{Code: devicePausedCode, Result: mustJSON(map[string]any{"message": name.message(lang), "retryable": false})}
}

// Check before capability and presence so a paused, disconnected device
// still tells its owner why work is blocked.
func requireDeviceWork(ctx context.Context, q querier, user string, nodes ...string) {
	var name string
	err := q.QueryRowContext(ctx, `SELECT coalesce(nullif(alias,''),name) FROM agent_nodes
 WHERE user_id=$1 AND id=ANY($2) AND NOT accepting_work LIMIT 1`, user, pq.Array(nodes)).Scan(&name)
	if err == nil {
		panic(devicePaused(name))
	}
	mustUnlessNoRows(err)
}

func (a *app) setDeviceWork(w http.ResponseWriter, r *http.Request) {
	ctx, p, node := r.Context(), who(r), r.PathValue("nodeId")
	i := readInput(w, r)
	value := string(i["accepting_work"])
	require(len(i) == 1 && (value == "true" || value == "false"), 400, "invalid accepting_work")
	enabled := value == "true"
	var n *nodeConn
	var pending []protocol.WorkerReconcileItem
	var transfers []transferEntry
	// Registration publishes a connection under registerMu. Fence writes
	// across commit so previously admitted RPCs cannot slip past a pause.
	func() {
		a.registerMu.Lock()
		defer a.registerMu.Unlock()
		defer func() {
			if n != nil {
				n.mu.Unlock()
			}
		}()
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			var previous bool
			err := t.QueryRowContext(ctx, `SELECT accepting_work FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND device_type IN ('desktop','server')`, p.UserID, node, p.Subject).Scan(&previous)
			require(err != sql.ErrNoRows && a.owner(ctx, t, p), 403, "device owner required")
			must(err)
			if previous == enabled {
				return
			}
			exec(ctx, t, `UPDATE agent_nodes SET accepting_work=$3 WHERE user_id=$1 AND id=$2`, p.UserID, node, enabled)
			a.nodesMu.Lock()
			n = a.nodes[nodeKey(p.UserID, node)]
			a.nodesMu.Unlock()
			if n != nil {
				n.mu.Lock()
			}
		})
		if n != nil {
			n.paused.Store(!enabled)
			if enabled {
				pending, n.pendingReconcile = n.pendingReconcile, nil
			}
		}
		if !enabled {
			transfers = a.nodeTransfers(p.UserID, node)
			a.nodesMu.Lock()
			for key, ticket := range a.deviceTickets {
				if ticket.actor.UserID == p.UserID && ticket.node == node {
					delete(a.deviceTickets, key)
				}
			}
			a.nodesMu.Unlock()
			if n != nil {
				n.sessionMu.Lock()
				for _, s := range n.sessions {
					s.close()
				}
				n.sessionMu.Unlock()
			}
		}
	}()
	ctx = context.WithoutCancel(ctx)
	for _, transfer := range transfers {
		a.stopTransfer(ctx, transfer, "", true)
	}
	if enabled && n != nil {
		if n.host != nil {
			a.syncHost(ctx, n)
		}
		if len(pending) > 0 {
			a.reconcileWorkerCommands(ctx, p.UserID, node, n, pending)
		}
		a.pushWorkerCommands(ctx, p.UserID, node)
	}
	jsonOut(w, 200, map[string]any{"node_id": node, "accepting_work": enabled})
}
