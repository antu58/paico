package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

type questionOption struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	OriginalName string `json:"original_name,omitempty"`
}

func jsonString(s string) json.RawMessage { b, err := json.Marshal(s); must(err); return b }
func matchNodes(message string, nodes []questionOption) []string {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(message), " ", ""))
	normalizeName := func(name string) string { return strings.ToLower(strings.ReplaceAll(name, " ", "")) }
	var out []string
	for _, n := range nodes {
		name, original := normalizeName(n.Label), normalizeName(n.OriginalName)
		if (len([]rune(name)) >= 2 && strings.Contains(normalized, name)) || (len([]rune(original)) >= 2 && strings.Contains(normalized, original)) || strings.Contains(normalized, strings.ToLower(n.ID)) || (n.ID == "cloud" && (strings.Contains(normalized, "云电脑") || strings.Contains(normalized, "云节点") || strings.Contains(normalized, "云端"))) {
			out = append(out, n.ID)
		}
	}
	if len(out) == 0 {
		// Partial device names are matched only when unambiguous.
		for _, n := range nodes {
			if len([]rune(normalized)) >= 2 && (strings.Contains(normalizeName(n.Label), normalized) || strings.Contains(normalizeName(n.OriginalName), normalized)) {
				out = append(out, n.ID)
			}
		}
		if len(out) == 1 {
			return out
		}
		out = nil
		for _, token := range regexp.MustCompile(`[a-z0-9_-]{3,}`).FindAllString(strings.ToLower(message), -1) {
			var matched []string
			for _, n := range nodes {
				if strings.Contains(strings.ToLower(n.Label+" "+n.OriginalName+" "+n.ID), token) {
					matched = append(matched, n.ID)
				}
			}
			if len(matched) == 1 {
				out = appendUnique(out, matched[0])
			}
		}
	}
	return out
}
func appendUnique(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}
