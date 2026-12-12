package protocol

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// CleanOSVersion bounds untrusted, single-line display metadata uniformly
// across runner, device registration and browser presence.
func CleanOSVersion(v string) string {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(v, "")))
	if len(v) > 128 {
		end := 128
		for !utf8.RuneStart(v[end]) {
			end--
		}
		v = v[:end]
	}
	return strings.TrimSpace(v)
}
