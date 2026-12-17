package main

import (
	"strings"
)

// Treat unknown tools as potential writes. Read-only inspection and
// capability validation do not consume a request's retry eligibility.
func readOnlyCollaborationTool(tool string) bool {
	switch tool {
	case "collaboration_turn_valid", "schedule_turn_valid", "inspect_worker_progress", "search_workspace", "read_memory_topic", "read_memory_index", "read_skill":
		return true
	}
	return strings.HasPrefix(tool, "list_") || strings.HasPrefix(tool, "lookup_")
}
