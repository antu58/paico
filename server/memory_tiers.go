package main

import (
	"fmt"
	"strings"
	"sync"
)

// Current projections already fit. Bound imported files too, excluding
// legacy managed project blocks (focus is always queried live).
func (idx personalIndex) hotView() string {
	var lines []string
	left := memoryHotIndexBytes
	if idx.bytes >= memoryHotIndexBytes {
		left -= 80
	}
	personal, omitted := 0, 0
	inProject := false
	for n, line := range idx.lines {
		if strings.Contains(line, strings.TrimSpace(projectMemoryStart)) {
			inProject = true
		}
		if inProject {
			inProject = !strings.Contains(line, projectMemoryEnd)
			continue
		}
		fits := len(line)+1 <= left
		if personal < len(idx.personal) && idx.personal[personal] == n {
			personal++
			if !fits || omitted > 0 {
				omitted++
				continue
			}
		}
		if fits {
			lines = append(lines, line)
			left -= len(line) + 1
		}
	}
	if omitted > 0 && left >= 80 {
		lines = append(lines, fmt.Sprintf("(%d older entries omitted; searchable via memory)", omitted))
	}
	return strings.Join(lines, "\n")
}

type upkeepMemoryGuard struct {
	mu                              sync.Mutex
	expectedHash                    string
	version                         int64
	added, updated, removed, titles int
}

func (s revisionStore) version() (v int64) {
	must(s.t.QueryRowContext(s.ctx, "SELECT coalesce(max(id),0) FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2", s.user, s.bot).Scan(&v))
	return
}
