package main

import (
	"strings"
	"unicode/utf8"
)

func uniqueMemoryAnchor(body, old string) {
	at := strings.Index(body, old)
	require(at >= 0, 409, "MEMORY_ANCHOR: 未找到原文，请核对当前小节")
	require(strings.LastIndex(body, old) == at, 409, "MEMORY_ANCHOR: 匹配不唯一，请指定 section_id 和 rev 或补充上下文")
}

// Return the original bytes around a match, never edit the excerpt itself.
func memoryExcerpt(body, query string) string {
	const limit = 1536
	if len(body) <= limit {
		return body
	}
	start := 0
	if query != "" {
		lower := strings.ToLower(body)
		if i := strings.Index(lower, strings.ToLower(query)); i > 0 {
			// Unicode simple lowercasing preserves rune count, not byte offsets.
			at := 0
			for range utf8.RuneCountInString(lower[:i]) {
				_, size := utf8.DecodeRuneInString(body[at:])
				at += size
			}
			start = max(0, at-256)
			for start > 0 && !utf8.RuneStart(body[start]) {
				start--
			}
		}
	}
	return clipMemoryBytes(body[start:], limit)
}

func memorySections(rows []memoryEntry, i input) map[string]any {
	section, query, offset := i.str("section_id"), i.str("query"), memoryOffset(i, "offset")
	out := map[string]any{}
	sections := []memoryEntry{}
	for n, r := range rows {
		if n < offset || section != "" && r.Section != section || !strings.Contains(strings.ToLower(r.Body), strings.ToLower(query)) {
			continue
		}
		if len(sections) == 12 {
			out["next_offset"] = n
			break
		}
		if query == "" && section == "" {
			// A directory lists titles, not each section's body. Same-day
			// entries may start with a separator rather than another date.
			heading, _, _ := strings.Cut(strings.TrimSpace(r.Body), "\n")
			r.Body = memoryPreview(heading, 120)
		} else if section == "" || query != "" {
			r.Body = memoryExcerpt(r.Body, query)
		}
		sections = append(sections, r)
	}
	out["sections"] = sections
	return out
}
