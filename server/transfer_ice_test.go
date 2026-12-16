package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestTransferICEConfiguration(t *testing.T) {
	now := time.Unix(1800000000, 0)
	t.Setenv("SKIFF_STUN_URLS", " stun:stun.example.com:3478,turn:ignored,https://example.com")
	t.Setenv("SKIFF_TURN_URLS", "turns:turn.example.com:5349?transport=tcp, turn:turn.example.com:3478?transport=udp,turn:user@turn.example.com,stun:other,turn:host:99999")
	t.Setenv("SKIFF_TURN_SECRET", "")
	if got := transferICEServers(now); len(got) != 1 || !slices.Equal(got[0].URLs, []string{"stun:stun.example.com:3478"}) {
		t.Fatal("missing secret should disable TURN without affecting STUN")
	}
	secret := id()
	t.Setenv("SKIFF_TURN_SECRET", secret)
	for value, expiry := range map[string]string{"": "1800000600", "-1": "1800000600", "bad": "1800000600", "90": "1800000090"} {
		t.Setenv("SKIFF_TURN_TTL_SECONDS", value)
		got := transferICEServers(now)
		if len(got) != 2 || !slices.Equal(got[1].URLs, []string{"turns:turn.example.com:5349?transport=tcp", "turn:turn.example.com:3478?transport=udp"}) {
			t.Fatal("unexpected TURN URLs")
		}
		user := got[1].Username
		unix, tag, ok := strings.Cut(user, ":")
		if !ok || unix != expiry || len(tag) != 16 || strings.ContainsAny(tag, ":@") || got[0].Username != "" || got[0].Credential != "" {
			t.Fatal("invalid username, TTL or STUN credentials")
		}
		mac := hmac.New(sha1.New, []byte(secret))
		mac.Write([]byte(user))
		if got[1].Credential != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			t.Fatal("invalid HMAC")
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), secret) {
			t.Fatal("unsafe ICE serialization")
		}
	}
	row := transferEntry{Transfer: protocol.Transfer{Status: "connecting"}}
	if row.withICE().ICEServers[1].Username == row.withICE().ICEServers[1].Username || row.ICEServers != nil {
		t.Fatal("credentials reused or cached")
	}
	row.Status = "completed"
	if row.withICE().ICEServers != nil {
		t.Fatal("terminal records must not mint credentials")
	}
	t.Setenv("SKIFF_TURN_URLS", "")
	t.Setenv("SKIFF_STUN_URLS", "")
	row.Status = "connecting"
	raw, err := json.Marshal(row.withICE())
	if err != nil || !strings.Contains(string(raw), `"ice_servers":[]`) {
		t.Fatal("host-only must not invoke legacy fallback")
	}
}

func TestTransferFailureLocalization(t *testing.T) {
	for _, reason := range []string{"connection_failed", "Direct connection failed. Check both networks and retry.", "点对点直连失败，请检查双方网络环境后重试"} {
		code := transferCode(reason)
		zh := transferReasons[code].zh
		if zh != "点对点连接失败，请检查双方网络后重试。" || transferReasons[code].en != "Direct connection failed. Check both networks and retry." {
			t.Fatal("connection failure not localized")
		}
	}
	if transferReasons[transferCode("File SHA-256 verification failed.")].zh != protocol.TransferChecksumFailure ||
		transferCode("Direct connection timed out.") != "connection_timeout" ||
		transferCode("unrecognized client exception") != "incomplete" {
		t.Fatal("untranslated failure")
	}
	offer := &protocol.Signal{Type: "offer", SDP: "v=0\r\na=candidate:1 1 udp 1 127.0.0.1 5000 typ relay\r\n"}
	if !validSignal(offer, "offer") {
		t.Fatal("SDP relay candidate rejected")
	}
}
