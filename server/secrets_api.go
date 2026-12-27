package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const nodeOffline = "DEVICE_SECRET_OFFLINE: device offline"

func (a *app) deviceSecrets(ctx context.Context, p actor, node string, req protocol.SecretRequest, i input) []protocol.SecretMeta {
	require(validNode.MatchString(node), 400, "invalid device")
	requireDeviceWork(ctx, a.db, p.UserID, node)
	var generation string
	var online bool
	err := a.db.QueryRowContext(ctx, `SELECT coalesce(connection_id,''),online AND coalesce(connection_expires_at>now(),false) FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3`, p.UserID, node, p.Subject).Scan(&generation, &online)
	require(err != sql.ErrNoRows, 403, "device access denied")
	must(err)
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(online && n != nil && generation == n.generation && n.expiresAt.Load() > time.Now().UnixNano(), 409, nodeOffline)
	require(n.host != nil && len(n.secretPublicKey) == 32, 409, "请更新设备以使用本机密钥")
	if req.Method != "GET" {
		require(req.ValidName(), 400, "invalid or reserved environment variable name")
	}
	if req.Method == "PUT" {
		value := []byte(i.raw("value"))
		defer clear(value)
		clear(i["value"])
		req.Description = configString(i, "description")
		require(req.ValidWrite(value), 400, "invalid secret value or description")
		require(req.Seal(n.secretPublicKey, value) == nil, 409, "device encryption unavailable")
	}
	m := n.deviceRPC(ctx, protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &req}, 10*time.Second, "DEVICE_SECRET")
	require(m.Error != "exists", 409, "DEVICE_SECRET_EXISTS: secret already exists")
	require(m.Error == "", 503, "device secret storage unavailable")
	require(req.Method != "PUT" || len(m.Secrets) == 1 && m.Secrets[0].Name == req.Name && m.Secrets[0].Description == req.Description, 502, "invalid device response")
	if m.Secrets == nil {
		return []protocol.SecretMeta{}
	}
	return m.Secrets
}

func (a *app) secretsHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	w.Header().Set("Cache-Control", "no-store")
	require(r.URL.RawQuery == "", 400, "unexpected query")
	var i input
	if r.Method == "PUT" {
		i = readInputLimit(w, r, 256<<10)
		scheduleFields(i, "value", "description", "create_only")
	}
	node := r.PathValue("nodeId")
	req := protocol.SecretRequest{Method: r.Method, Name: r.PathValue("name"), CreateOnly: scheduleBool(i, "create_only", false)}
	items := a.deviceSecrets(r.Context(), who(r), node, req, i)
	switch r.Method {
	case "GET":
		jsonOut(w, 200, map[string]any{"node_id": node, "online": true, "secrets": items})
	case "PUT":
		jsonOut(w, 200, items[0])
	case "DELETE":
		w.WriteHeader(204)
	}
}

func secretReferences(i input) []string {
	if i["secret_refs"] == nil {
		return nil
	}
	var refs []string
	require(json.Unmarshal(i["secret_refs"], &refs) == nil && refs != nil && len(refs) <= protocol.MaxSecretRefs, 400, "invalid secret references")
	for k, name := range refs {
		require(protocol.ValidSecretName(name) && !slices.Contains(refs[:k], name), 400, "invalid or duplicate secret reference")
	}
	return refs
}
