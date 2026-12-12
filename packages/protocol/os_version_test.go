package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanOSVersion(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"  macOS 26.2\r\n", "macOS 26.2"},
		{"Lin\x00ux\r\n\t\x7f", "Linux"},
		{"\x00\r\n ", ""},
		{"\xffUbuntu", "Ubuntu"},
		{strings.Repeat("界", 50), strings.Repeat("界", 42)},
		{strings.Repeat("a", 130), strings.Repeat("a", 128)},
	} {
		if got := CleanOSVersion(tc.in); got != tc.want || !utf8.ValidString(got) || len(got) > 128 {
			t.Errorf("CleanOSVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMessageOSVersionJSON(t *testing.T) {
	for _, typ := range []string{"register", "heartbeat"} {
		encoded, err := json.Marshal(Message{Type: typ, OSVersion: "Ubuntu 24.04.1 LTS"})
		if err != nil || !strings.Contains(string(encoded), `"os_version":"Ubuntu 24.04.1 LTS"`) {
			t.Fatalf("%s: %s %v", typ, encoded, err)
		}
		var decoded Message
		if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.OSVersion != "Ubuntu 24.04.1 LTS" {
			t.Fatalf("round trip: %+v %v", decoded, err)
		}
		encoded, _ = json.Marshal(Message{Type: typ})
		if strings.Contains(string(encoded), "os_version") {
			t.Fatalf("legacy empty OS version not omitted: %s", encoded)
		}
	}
}
