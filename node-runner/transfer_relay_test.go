package main

import (
	"crypto/x509"
	"flag"
	"os"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pion/webrtc/v4"
)

func TestTransferICEServers(t *testing.T) {
	t.Setenv("SKIFF_STUN_URLS", "stun:legacy.example.com")
	if got := transferICEServers(nil); len(got) != 1 || got[0].URLs[0] != "stun:legacy.example.com" {
		t.Fatal("legacy fallback missing")
	}
	if len(transferICEServers([]protocol.ICEServer{})) != 0 {
		t.Fatal("explicit host-only policy ignored")
	}
	urls := []string{"turns:turn.example.com:5349?transport=tcp", "turn:turn.example.com:3478?transport=tcp", "turn:turn.example.com:3478?transport=udp"}
	got := transferICEServers([]protocol.ICEServer{{URLs: urls, Username: "user", Credential: "fixture"}})
	if len(got) != 1 || len(got[0].URLs) != 3 || got[0].Username != "user" || got[0].Credential != "fixture" || transferICEPolicy != webrtc.ICETransportPolicyAll {
		t.Fatal("server ICE configuration not preserved")
	}
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: got})
	if err != nil {
		t.Fatal(err)
	}
	pc.Close()
}

// Only server/TestP2PTransferEndToEnd runs this test binary as a receiver.
// Never expose a relay-only switch or test root in the production runner.
func TestRelayReceiverProcess(t *testing.T) {
	config := os.Getenv("SKIFF_TEST_RECEIVER_CONFIG")
	if config == "" {
		t.Skip("subprocess only")
	}
	if path := os.Getenv("SKIFF_TEST_TURN_CA"); path != "" {
		data, err := os.ReadFile(path)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(data) {
			t.Fatal("invalid test CA")
		}
		x509.SetFallbackRoots(roots)
	}
	transferICEPolicy = webrtc.ICETransportPolicyRelay
	os.Args = []string{os.Args[0], "-config", config}
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	main()
}
