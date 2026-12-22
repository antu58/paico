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
	Expires      int64  `json:"exp"`
	Nonce        string `json:"jti"`
}

// The gateway authenticates the owner independently. Consume a second,
// single-use authorization before Upgrade (or renewal of this generation).
func (a *app) managedLease(r *http.Request, p *actor, connection string) string {
	const denied = "invalid managed host grant"
	key := os.Getenv("PAICO_TRUSTED_MANAGED_HOST_SECRET")
	values := r.Header.Values(managedHeader)
	require(len(strings.TrimSpace(key)) >= 32 && len(values) == 1 && len(values[0]) <= 4096, 403, denied)
	body, sig, ok := strings.Cut(values[0], ".")
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("paico/managed-host/v1." + body))
	tag, err := base64.RawURLEncoding.DecodeString(sig)
	require(ok && err == nil && hmac.Equal(mac.Sum(nil), tag), 403, denied)
	raw, err := base64.RawURLEncoding.DecodeString(body)
	var g managedGrant
	require(err == nil && json.Unmarshal(raw, &g) == nil && g.UserID == p.UserID && g.Subject == p.Subject &&
		g.DeviceType == "cloud" && validNode.MatchString(g.NodeID) && !strings.HasPrefix(g.NodeID, "browser-") &&
		g.ConnectionID == connection && validID.MatchString(g.Nonce), 403, denied)
	now := time.Now().Unix()
	require(g.Expires > now && g.Expires <= now+3600, 403, denied)
	exp := time.Unix(g.Expires, 0)
	// Share the expiring session fence, in a namespace impossible for a
	// node ID. Unique insertion also fences concurrent upgrades and restarts.
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO deleted_node_sessions(user_id,node_id,expires_at)
		SELECT $1,$2,$3 WHERE clock_timestamp()<$3 ON CONFLICT DO NOTHING`, p.UserID, "managed:"+g.Nonce, exp)
	must(err)
	count, err := res.RowsAffected()
	must(err)
	require(count == 1, 403, denied)
	if exp.Before(p.Expires) {
		p.Expires = exp
	}
	return g.NodeID
}

func managedReport(m protocol.Message) bool {
	return (len(m.Engines) == 0 || len(m.Engines) == 1 && m.Engines[0] == protocol.ManagedEngine) &&
		(m.AgentProbes == nil || len(*m.AgentProbes) == 0) && (m.DetectedEngines == nil || len(*m.DetectedEngines) == 0)
}

func requireUnmanaged(deviceType, node string) {
	if deviceType == "cloud" {
		panic(hostError{"HOST_MANAGED", node, false})
	}
}
