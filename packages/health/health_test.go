package health

import (
	"strings"
	"testing"
)

func TestWire(t *testing.T) {
	good := "1.web.12345." + strings.Repeat("a", 32) + ".fast"
	if _, _, ok := Parse(good, 12345); !ok {
		t.Fatal("valid")
	}
	for _, v := range []string{good + ".SENSITIVE", good + "\n", strings.Replace(good, "web", "user", 1), strings.Replace(good, "fast", "999", 1), strings.Replace(good, "12345", "12340", 1), strings.Repeat("X", 512), strings.Replace(good, "12345", "012345", 1)} {
		if _, _, ok := Parse(v, 12345); ok {
			t.Fatal("invalid accepted")
		}
	}
}
