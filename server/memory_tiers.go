package main

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// The file is authoritative; only the per-turn projection has a hot budget.
// Facts are prepended by remember, not sorted by the date inside their text.
func (idx personalIndex) hotCount() (count, bytes int) {
	for _, n := range idx.personal {
		size := len(idx.lines[n]) + 1
		if count == memoryHotFactLimit || bytes+size > memoryHotIndexBytes {
			break
		}
		count++
		bytes += size
	}
	return
}

func (idx personalIndex) hotView() string {
	count, bytes := idx.hotCount()
	lines := make([]string, 0, count+len(idx.managed)+1)
	p, m := 0, 0
	for n, line := range idx.lines {
		switch {
		case p < len(idx.personal) && n == idx.personal[p]:
			p++
			if p > count {
				continue
			}
		case m < len(idx.managed) && n == idx.managed[m]:
			m++
		default:
			// Imported headings and blank lines cannot bypass the byte budget.
			if bytes+len(line)+1 > memoryHotIndexBytes {
				continue
			}
			bytes += len(line) + 1
		}
		lines = append(lines, line)
	}
	if omitted := len(idx.personal) - count; omitted > 0 {
		lines = append(lines, fmt.Sprintf("（MEMORY.md 中另有 %d 条较早记忆未加载，可按需查阅主题笔记或等待后台整理降级）", omitted))
	}
	return strings.Join(lines, "\n")
}

// Show upkeep a small batch from the actual cold end of an over-target index.
// Without this separate sample the oldest hidden rows could never be selected.
func (idx personalIndex) olderCandidates() string {
	count, _ := idx.hotCount()
	var b strings.Builder
	for n := len(idx.personal) - 1; n >= count; n-- {
		line := idx.lines[idx.personal[n]]
		if len(line)+1 > (3<<10)-b.Len() {
			continue
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// callContext is copied on callback lookup. Share the turn fence by pointer;
// the lock spans the transaction (including commit/rollback hooks).
type upkeepMemoryGuard struct {
	mu           sync.Mutex
	expectedHash string
	removed      int
	stale        bool
}

var archiveVolume = regexp.MustCompile(`^archive-([0-9]{4}-(?:0[1-9]|1[0-2]))(?:-([0-9]+))?$`)

func reservedMemoryTopic(topic string) bool {
	return topic == "archive" || strings.HasPrefix(topic, "archive-")
}

// Legacy archive.md precedes all numbered monthly volumes. Within a month
// compare volume numbers numerically, not lexically (10 comes after 9).
func archiveOrder(topic string) (month string, volume int) {
	if topic == "archive" {
		return "", 1
	}
	m := archiveVolume.FindStringSubmatch(topic)
	if m == nil {
		return "", 0
	}
	if m[2] == "" {
		return m[1], 1
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < 2 || strconv.Itoa(n) != m[2] {
		return "", 0
	}
	return m[1], n
}

func archiveName(month string, volume int) string {
	name := "archive-" + month
	if volume > 1 {
		name += "-" + strconv.Itoa(volume)
	}
	return name
}

func latestArchive(notes []memoryTopic, month string) (topic string, volume int) {
	var latest string
	for _, note := range notes {
		m, v := archiveOrder(note.Topic)
		if v != 0 && (month == "" || month == m) && (m > latest || m == latest && v > volume) {
			topic, latest, volume = note.Topic, m, v
		}
	}
	return
}

// Stage all archive parts in the same transaction as the source removal.
// An entire 64 KiB topic plus its attribution can itself span volumes.
func (m *memoryEdit) archive(detail string) string {
	month := m.date[:7]
	_, volume := latestArchive(memoryTopicFiles(m.topics), month)
	volume = max(1, volume)
	nextVolume := func() {
		if volume == math.MaxInt {
			volume = 1
		} else {
			volume++
		}
	} // Also handle manually imported high ordinals.
	// Validate/redact before splitting, including literals crossing a boundary.
	record := m.safeArchiveText("## " + m.date + "\n\n" + detail)
	if !strings.HasSuffix(record, "\n") {
		record += "\n"
	}
	first := ""
	for record != "" {
		name := archiveName(month, volume)
		old := loadMemoryFile(m.topics, name+".md", memoryTopicBytes)
		prefix := old.body
		if prefix != "" {
			prefix += "\n\n"
		}
		if len(prefix) > 0 && len(prefix)+len(record) > memoryTopicBytes {
			nextVolume()
			continue
		}
		if first == "" {
			first = name
		}
		part := clipMemoryBytes(record, memoryTopicBytes-len(prefix))
		m.change(topicPath(name), old, prefix+part, true)
		record = record[len(part):]
		nextVolume()
	}
	return first
}

func (m *memoryEdit) demote(facts []string, topic string, keepPointer bool) map[string]any {
	memoryName(topic, false)
	require(!reservedMemoryTopic(topic), 400, "降级目标须为普通主题")
	require(len(facts) > 0, 400, "请指定要降级的原行")
	// Match verbatim lines (or their undated, case-sensitive text), never
	// partial matches. Ambiguity or a single miss rejects the whole batch.
	// Index only requested keys; even a large imported file needs one pass.
	matches := make(map[string]int, len(facts))
	for _, fact := range facts {
		key := strings.TrimSpace(fact)
		require(key != "", 400, "待降级事实不能为空")
		_, dup := matches[key]
		require(!dup, 400, "降级事实重复")
		matches[key] = -1
	}
	for _, n := range m.idx.personal {
		line := strings.TrimSpace(m.idx.lines[n])
		undated := strings.TrimPrefix(memoryDate.ReplaceAllString(line, ""), "- ")
		for i, key := range [...]string{line, undated} {
			if i == 1 && key == line {
				continue
			}
			if old, ok := matches[key]; ok {
				if old != -1 {
					matches[key] = -2
				} else {
					matches[key] = n
				}
			}
		}
	}
	for _, n := range m.idx.managed {
		for _, key := range [...]string{strings.TrimSpace(m.idx.lines[n]), factText(m.idx.lines[n])} {
			if at, ok := matches[key]; ok && at == -1 {
				fail(403, "该记录由平台维护")
			}
		}
	}
	selected := map[int]bool{}
	for _, match := range matches {
		require(match != -2, 409, "待降级事实不唯一")
		require(match >= 0, 409, "待降级的个人记忆未命中")
		require(!selected[match], 400, "降级事实重复")
		selected[match] = true
	}
	var moved, kept []string
	suffix := " (详见 " + topicPath(topic) + ")"
	pointerLine := "主题笔记：" + topic + suffix
	hasPointer, hasShort := false, false
	for _, n := range m.idx.personal {
		if !selected[n] && strings.HasSuffix(m.idx.lines[n], suffix) {
			hasPointer = true
			hasShort = hasShort || factText(m.idx.lines[n]) == pointerLine
		}
	}
	for n, line := range m.idx.lines {
		if selected[n] {
			moved = append(moved, line)
		} else {
			kept = append(kept, line)
		}
	}
	old := loadMemoryFile(m.topics, topic+".md", memoryTopicBytes)
	body := old.body
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += strings.Join(moved, "\n") + "\n"
	require(len(body) <= memoryTopicBytes, 400, "主题笔记已达 64 KiB，请选择其他主题或减少本批条数")
	m.change(topicPath(topic), old, body, true)
	index := strings.Join(kept, "\n")
	if !hasPointer || keepPointer && !hasShort {
		index = parsePersonalIndex(index).prepend(datedFact(pointerLine, m.date))
	}
	m.index(index)
	m.summary = fmt.Sprintf("降级 %d 条到 %s", len(moved), topicPath(topic))
	return map[string]any{"demoted": len(moved), "topic": topic}
}

// Bound both previews and the topic directory section injected into upkeep.
// Enumerating the directory does not open every topic body.
func (a *app) upkeepTopicContext(dir *os.Root) string {
	notes := memoryTopicFiles(dir)
	var b strings.Builder
	b.WriteString("已有主题（最近更新）：\n")
	shown, total := 0, 0
	for _, note := range notes {
		if _, volume := archiveOrder(note.Topic); volume != 0 {
			continue
		}
		total++
		if shown == 24 || b.Len() >= 3<<10 {
			continue
		}
		file := loadMemoryFile(dir, note.Topic+".md", memoryTopicBytes)
		preview := textPreview(strings.Join(strings.Fields(a.upkeepText(file.body)), " "), 60)
		fmt.Fprintf(&b, "%s：%s\n", a.upkeepText(note.Path), preview)
		shown++
	}
	if total > shown {
		fmt.Fprintf(&b, "另有 %d 篇主题未列出，可按需查询。\n", total-shown)
	}
	if latest, _ := latestArchive(notes, ""); latest != "" {
		// Redact the whole volume before cutting a UTF-8-safe tail so a
		// credential spanning the cut cannot leak in partial form.
		tail := a.upkeepText(loadMemoryFile(dir, latest+".md", memoryTopicBytes).body)
		start := max(0, len(tail)-(6<<10))
		for start < len(tail) && !utf8.RuneStart(tail[start]) {
			start++
		}
		fmt.Fprintf(&b, "以下是已退役归档（%s），仅作去重参考，不要把已退役的事实重新写回 MEMORY.md；若 MEMORY.md 仍有同名条目则以 MEMORY.md 为准：\n%s\n归档摘录结束。\n", topicPath(latest), tail[start:])
	}
	return b.String()
}
