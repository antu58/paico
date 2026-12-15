package main

import (
	"crypto/hmac"
	"crypto/sha1" // coturn TURN REST API uses HMAC-SHA1.
	"encoding/base64"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pion/stun/v3"
)

// Sign only outbound copies. Neither transferEntries nor the shared SSE bus
// should retain a TURN password. [] explicitly requests host-only ICE.
func (t transferEntry) withICE() transferEntry {
	if t.active() {
		t.ICEServers = transferICEServers(time.Now())
	}
	return t
}

func iceURLs(raw string, turn bool) []string {
	var urls []string
	for _, entry := range strings.Split(raw, ",") {
		u := strings.TrimSpace(entry)
		if strings.ContainsAny(u, "@/\\#") || strings.ContainsFunc(u, unicode.IsSpace) {
			continue
		}
		uri, err := stun.ParseURI(u)
		if err != nil || uri.Host == "" || uri.Port < 1 || uri.Port > 65535 {
			continue
		}
		if turn && (uri.Scheme == stun.SchemeTypeTURN || uri.Scheme == stun.SchemeTypeTURNS) ||
			!turn && uri.Scheme == stun.SchemeTypeSTUN {
			urls = append(urls, u)
		}
	}
	return urls
}

func transferICEServers(now time.Time) []protocol.ICEServer {
	servers := []protocol.ICEServer{}
	urls := protocol.DefaultSTUN
	if raw, ok := os.LookupEnv("SKIFF_STUN_URLS"); ok {
		urls = iceURLs(raw, false)
	}
	if len(urls) > 0 {
		servers = append(servers, protocol.ICEServer{URLs: urls})
	}
	turn := iceURLs(os.Getenv("SKIFF_TURN_URLS"), true)
	secret := os.Getenv("SKIFF_TURN_SECRET")
	if len(turn) == 0 || strings.TrimSpace(secret) == "" {
		return servers
	}
	ttl, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("SKIFF_TURN_TTL_SECONDS")), 10, 32)
	if err != nil || ttl <= 0 {
		ttl = 600
	}
	username := strconv.FormatInt(now.Unix()+ttl, 10) + ":" + id()[:16]
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(username))
	return append(servers, protocol.ICEServer{URLs: turn, Username: username, Credential: base64.StdEncoding.EncodeToString(mac.Sum(nil))})
}
