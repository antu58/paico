package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const (
	minNodeProtocol        = 1
	minNodeVersion         = "1.0.1"
	recommendedNodeVersion = "1.0.2"
)

var releaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

func versionNumber(s string) int64 {
	var number int64
	for _, part := range strings.Split(s, ".") {
		n, _ := strconv.ParseInt(part, 10, 64)
		number = number*1_000_000 + n
	}
	return number
}

func versionSnapshot(v protocol.NodeVersion, kind string) any {
	if kind != "desktop" && kind != "server" {
		return nil
	}
	if !releaseVersion.MatchString(v.ClientVersion) {
		v.ClientVersion = ""
	}
	v.SelfUpdate = v.SelfUpdate && kind == "desktop" && v.ProtocolVersion >= 1
	state := "compatible"
	switch {
	case v.ProtocolVersion < minNodeProtocol || v.BuildNumber < 0 || versionNumber(v.ClientVersion) < versionNumber(minNodeVersion):
		state = "update_required"
	case versionNumber(v.ClientVersion) < versionNumber(recommendedNodeVersion):
		state = "update_available"
	}
	return telemetryJSON(struct {
		protocol.NodeVersion
		Compatibility string `json:"compatibility"`
		Recommended   string `json:"recommended_version"`
	}{v, state, recommendedNodeVersion})
}

func requireNotDraining(ctx context.Context, t *sql.Tx, user, source, target string) {
	require(!seatDraining(ctx, t, user, source, target) && !exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id IN ($2,$3) AND online AND metrics->>'update_status' IN ('draining','installing')`, user, source, target), 409, "device updating")
}

// Admission of workers, transfers and the drain fence share the account lock.
func (a *app) updateBusy(ctx context.Context, t *sql.Tx, user, node string) bool {
	if exists(ctx, t, `SELECT FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id) WHERE s.user_id=$1 AND b.host_node_id=$2 AND s.active_turn_id IS NOT NULL`, user, node) || exists(ctx, t, "SELECT FROM workers WHERE user_id=$1 AND node_id=$2 AND status IN "+collaborationActive, user, node) ||
		exists(ctx, t, `SELECT FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1
 AND m.queue_input @> '{"resource_card":{"kind":"transfer","status":"running"}}'
 AND (m.queue_input#>>'{resource_card,target_node_id}'=$2 OR m.queue_input#>'{resource_card,items}' @> jsonb_build_array(jsonb_build_object('node_id',$2::text)))`, user, node) {
		return true
	}
	a.transferMu.Lock()
	defer a.transferMu.Unlock()
	for _, entry := range a.transferEntries {
		if entry.UserID == user && entry.active() && (entry.TargetNodeID == node || entry.SourceNodeID != nil && *entry.SourceNodeID == node) {
			return true
		}
	}
	return false
}

func updateState(ctx context.Context, t *sql.Tx, p actor, node string) (name, gen, status string, supported bool, err error) {
	err = t.QueryRowContext(ctx, `SELECT coalesce(nullif(alias,''),name),connection_id,coalesce(metrics->>'update_status',''),
 coalesce(metrics#>>'{node_update,self_update}'='true',false)
 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND online AND device_type IN ('desktop','server')`, p.UserID, node, p.Subject).Scan(&name, &gen, &status, &supported)
	return
}

func (a *app) updateTarget(ctx context.Context, t *sql.Tx, p actor, node string) (*nodeConn, string) {
	name, gen, status, supported, err := updateState(ctx, t, p, node)
	require(err != sql.ErrNoRows, 409, "device offline or unavailable")
	must(err)
	require(supported, 409, "UNSUPPORTED: 此设备不支持远程更新，请在设备上手动更新")
	require(status == "" || status == "failed" || status == "current", 409, "device already updating")
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(n != nil && n.generation == gen && n.expiresAt.Load() > time.Now().UnixNano(), 409, "device disconnected")
	return n, name
}

func (a *app) triggerNodeUpdate(w http.ResponseWriter, r *http.Request) {
	// Keep the single error field, without the localized code/message envelope.
	w.Header().Del("Content-Language")
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256))
	require(err == nil && r.URL.RawQuery == "", 400, "invalid update request")
	if len(body) != 0 {
		var empty *struct{}
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		require(d.Decode(&empty) == nil && empty != nil && d.Decode(new(any)) == io.EOF, 400, "expected empty JSON object")
	}

	var n *nodeConn
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "owner required")
		require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
		n, _ = a.updateTarget(ctx, t, p, node)
		setUpdateStatus(ctx, t, p.UserID, node, n, "checking")
	})
	sendUpdate(n)
	jsonOut(w, 202, map[string]string{"node_id": node, "status": "checking"})
}

func (a *app) triggerUpdate(ctx context.Context, call callContext, node string) map[string]string {
	p := call.Actor
	result := map[string]string{"node_id": node}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		requireWorkspaceTurn(ctx, t, call)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			result["status"] = "replayed"
			return
		}
		n, name := a.updateTarget(ctx, t, p, node)
		activity := id()
		receipt.save(ctx, t, activity)
		lang := userLanguage(ctx, t, p.UserID)
		title := localized(lang, "更新并重启设备", "Update and restart device")
		detail := localized(lang, "当前空闲。", "Currently idle.")
		if a.updateBusy(ctx, t, p.UserID, node) {
			detail = localized(lang, "有任务或文件传输正在进行。", "Work or file transfers are in progress.")
		}
		detail = "「" + name + "」 · " + detail + localized(lang, "确认后将在空闲时更新并重启派派协作。", " PaiCo will update and restart when idle.")
		action := workspaceAction{ID: id(), Action: "trigger_update", Target: node, Fingerprint: n.generation}
		card := map[string]any{"kind": "workspace-action", "title": title, "description": detail, "workspace_action": map[string]string{"proposal_id": action.ID, "action": action.Action, "target_id": node}}
		task := a.decisionTask(ctx, t, call, title, card)
		insertDecision(ctx, t, p.UserID, call.Session, call.Turn, task, activity, detail, card, action, nil)
		result["status"] = "needs-you"
		result["activity_id"] = activity
	})
	return result
}

func sendUpdate(n *nodeConn) {
	if n.send(protocol.Message{Type: "trigger_update", ConnectionID: n.generation}) != nil {
		n.ws.Close()
		fail(409, "device disconnected")
	}
}

func setUpdateStatus(ctx context.Context, t *sql.Tx, user, node string, n *nodeConn, status string) {
	changed(ctx, t, `UPDATE agent_nodes SET metrics=jsonb_set(metrics,'{update_status}',to_jsonb($4::text)) WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online`, user, node, n.generation, status)
}

func (a *app) updateProgress(ctx context.Context, p actor, node string, n *nodeConn, m protocol.Message) {
	switch m.Status {
	case "checking", "downloading", "verifying", "draining", "installing", "current", "failed":
	default:
		return
	}
	user := p.UserID
	idle := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		_, gen, status, supported, err := updateState(ctx, t, p, node)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		if !supported || gen != n.generation {
			return
		}
		// Parent EOF keeps requesting idle after the install handoff.
		if status != "installing" {
			setUpdateStatus(ctx, t, user, node, n, m.Status)
		}
		idle = m.Status == "draining" && !a.updateBusy(ctx, t, user, node)
	})
	if idle {
		_ = n.send(protocol.Message{Type: "update_idle", ConnectionID: n.generation, RequestID: m.RequestID})
	}
}
