package main

import (
	"regexp"
	"strings"
)

// Match the complete marker before the legacy "secret:..." heuristic.
const maskPattern = `\[REDACTED_SECRET:[a-zA-Z0-9_.-]{1,64}\]`

var secretMask = regexp.MustCompile(maskPattern)

func maskedField(field string) string {
	if masks := secretMask.FindAllString(field, -1); len(masks) != 0 {
		return strings.Join(masks, " ")
	}
	return "[redacted]"
}
