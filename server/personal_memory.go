package main

import (
	"os"
	"strings"
)

// Memory accepts ordinary engineering language and paths verbatim. It is
// separate from the external connector/search presentation scrubbers.
func (a *app) checkMemoryText(s string) {
	a.checkMemoryContent(s)
	require(!strings.Contains(s, "<!-- skiff:"), 400, "记忆不能包含平台标记")
}

func (a *app) upkeepText(s string) string {
	return strings.ReplaceAll(a.runtimeLiteralsText(s), "<!-- skiff:", "[redacted]")
}
func (a *app) runtimeLiteralsText(s string) string {
	if a.sourceSecret != "" {
		s = strings.ReplaceAll(s, a.sourceSecret, "[redacted]")
	}
	if a.root != "" {
		s = strings.ReplaceAll(s, a.root+"/", "[redacted]/")
	}
	// Keep exact configured service credentials out of memory as well.
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if len(value) >= 8 && (strings.HasSuffix(key, "_TOKEN") || strings.HasSuffix(key, "_SECRET") || strings.HasSuffix(key, "_KEY") || strings.HasSuffix(key, "_PASSWORD")) {
			s = strings.ReplaceAll(s, value, "[redacted]")
		}
	}
	return strings.ReplaceAll(s, "\x00", "")
}
