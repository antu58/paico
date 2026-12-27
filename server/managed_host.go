package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func configuredExtensions() map[string]hostExtensions {
	var ext map[string]hostExtensions
	if raw := os.Getenv("PAICO_ONBOARDING_EXTENSIONS"); raw != "" {
		must(json.Unmarshal([]byte(raw), &ext))
	}
	return ext
}

const managedHeader = "X-Pai-Managed-Host"

type managedGrant struct {
	UserID       string `json:"user_id"`
	Subject      string `json:"subject"`
	NodeID       string `json:"node_id"`
	DeviceType   string `json:"device_type"`
	ConnectionID string `json:"connection_id,omitempty"`
	Issued       int64  `json:"iat"`
	Expires      int64  `json:"exp"`
	Nonce        string `json:"jti"`
}

// Private service endpoint, deliberately absent from the gateway contract.
// Assertions can neither bootstrap a user nor enter the user API.
func (a *app) managedHost(w http.ResponseWriter, r *http.Request) {
	const denied = "invalid managed host grant"
	key := os.Getenv("PAICO_TRUSTED_MANAGED_HOST_SECRET")
	values := r.Header.Values(managedHeader)
	require(len(strings.TrimSpace(key)) >= 32 && len(r.Header.Values("Authorization")) == 0 && len(values) == 1 && len(values[0]) <= 4096, 403, denied)
	body, sig, ok := strings.Cut(values[0], ".")
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("paico/managed-host/v1." + body))
	tag, err := base64.RawURLEncoding.Strict().DecodeString(sig)
	require(ok && err == nil && hmac.Equal(mac.Sum(nil), tag), 403, denied)
	raw, err := base64.RawURLEncoding.DecodeString(body)
	var g managedGrant
	require(err == nil && json.Unmarshal(raw, &g) == nil && validID.MatchString(g.UserID) && g.Subject != "" &&
		g.DeviceType == "cloud" && validNode.MatchString(g.NodeID) && !strings.HasPrefix(g.NodeID, "browser-") &&
		(r.Method == "GET" && g.ConnectionID == "" || r.Method == "POST" && validID.MatchString(g.ConnectionID)) && validID.MatchString(g.Nonce), 403, denied)
	now := time.Now().Unix()
	require(g.Issued <= now && g.Expires > now && g.Issued >= g.Expires-900, 403, denied)
	exp := time.Unix(g.Expires, 0)
	// Share the expiring session fence, in a namespace impossible for a
	// node ID. Unique insertion also fences concurrent upgrades and restarts.
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO deleted_node_sessions(user_id,node_id,expires_at)
		SELECT id,$2,$3 FROM users WHERE id=$1 AND subject=$4 AND deleted_at IS NULL AND clock_timestamp()<$3 ON CONFLICT DO NOTHING`, g.UserID, "managed:"+g.Nonce, exp, g.Subject)
	must(err)
	count, err := res.RowsAffected()
	must(err)
	require(count == 1, 403, denied)
	p := actor{g.Subject, g.UserID, exp}
	if g.ConnectionID != "" {
		a.extendConnection(w, r.Context(), p, g.NodeID, g.ConnectionID, true)
		return
	}
	a.serveNode(w, r, p, g.NodeID)
}

func managedReport(m protocol.Message) bool {
	return (m.CatalogRevision == "" || approvalHash.MatchString(m.CatalogRevision)) && (len(m.Engines) == 0 || len(m.Engines) == 1 && m.Engines[0] == protocol.ManagedEngine) &&
		(m.AgentProbes == nil || len(*m.AgentProbes) == 0) && (m.DetectedEngines == nil || len(*m.DetectedEngines) == 0)
}

func requireUnmanaged(deviceType, node string) {
	if deviceType == "cloud" {
		panic(hostError{"HOST_MANAGED", node, false})
	}
}
