package main

import (
	"crypto/x509"
	"flag"
	"os"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestTransferDefaultPolicy(t *testing.T) {
	if transferICEPolicy != webrtc.ICETransportPolicyAll {
		t.Fatal("relay-only policy must be test-local")
	}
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
