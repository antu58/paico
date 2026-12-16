package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// One current row per personal line or Markdown section. The managed block,
// headings of the index and cold archives are not personal facts. Keep line
// endings in section bodies so editing one never reformats its neighbours.
type memoryEntry struct {
	ID       string `json:"entry_id"`
	Section  string `json:"section_id,omitempty"`
	Topic    string `json:"topic"`
	Revision int64  `json:"revision"`
	Body     string `json:"body"`
	Locked   bool   `json:"owner_locked"`
}

var sectionStart = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)

func memoryParts(topic, body string) []string {
	var parts []string
	if topic == "" {
		idx := parsePersonalIndex(body)
		for _, n := range idx.personal {
			parts = append(parts, idx.lines[n])
		}
		return parts
	}
	start := 0
	for _, p := range sectionStart.FindAllStringIndex(body, -1) {
		if p[0] > start {
			parts = append(parts, body[start:p[0]])
		}
		start = p[0]
	}
	if start < len(body) {
		parts = append(parts, body[start:])
	}
	return parts
}

type revisionStore struct {
	ctx       context.Context
	t         *sql.Tx
	user, bot string
}

func (s revisionStore) insert(rows []memoryEntry, source, ref string) {
	if len(rows) == 0 {
		return
	}
	exec(s.ctx, s.t, `INSERT INTO memory_revisions(user_id,bot_id,entry_id,section_id,topic,revision,position,body,owner_locked,source_kind,evidence_ref,status)
 SELECT $1,$2,x->>'entry_id',coalesce(x->>'section_id',''),x->>'topic',(x->>'revision')::bigint,n-1,x->>'body',(x->>'owner_locked')::boolean,$4,$5,'current'
 FROM jsonb_array_elements($3::jsonb) WITH ORDINALITY a(x,n) WHERE x->>'entry_id'<>''`, s.user, s.bot, string(mustJSON(rows)), source, ref)
}
func newEntry(topic, body string, locked bool) memoryEntry {
	r := memoryEntry{ID: id(), Topic: topic, Revision: 1, Body: body, Locked: locked}
	if topic != "" {
		r.Section = id()
	}
	return r
}

// Lazy import under userLock. Once imported, a stale file is never silently
// re-imported (including after the last current entry was retracted).
func (s revisionStore) current(topic, body string) []memoryEntry {
	var rows []memoryEntry
	must(json.Unmarshal(many(s.ctx, s.t, `SELECT entry_id,section_id,topic,revision,body,owner_locked FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic=$3 AND status='current' ORDER BY position`, s.user, s.bot, topic), &rows))
	parts := memoryParts(topic, body)
	if len(rows) == 0 && len(parts) > 0 && !exists(s.ctx, s.t, `SELECT 1 FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND topic=$3`, s.user, s.bot, topic) {
		for _, p := range parts {
			rows = append(rows, newEntry(topic, p, false))
		}
		s.checkWithdrawals(rows, "markdown_import", "")
		s.insert(rows, "markdown_import", "")
		return rows
	}
	require(len(rows) == len(parts), 409, "MEMORY_SNAPSHOT_CHANGED: 记忆快照与版本不一致")
	for n, r := range rows {
		require(r.Body == parts[n], 409, "MEMORY_SNAPSHOT_CHANGED: 记忆快照与版本不一致")
	}
	return rows
}

// Match unchanged entries before assigning IDs to edits. Insertion at the
// front changes display positions only, never every existing revision.
func (s revisionStore) apply(c memoryChange, source, ref string, forget bool, target string) string {
	topic := ""
	if c.name != "MEMORY.md" {
		topic = memoryName(c.name, true)
		if reservedMemoryTopic(topic) {
			return ""
		}
	}
	old := s.current(topic, c.old.body)
	parts := memoryParts(topic, c.next.body)
	byBody := map[string][]int{}
	for n, r := range old {
		if target == "" || r.ID != target {
			byBody[r.Body] = append(byBody[r.Body], n)
		}
	}
	used := make([]bool, len(old))
	added := make([]memoryEntry, len(parts))
	var unmatched []int
	positions := map[string]int{}
	for n, p := range parts {
		indices := byBody[p]
		if len(indices) == 0 {
			unmatched = append(unmatched, n)
			continue
		}
		k := indices[0]
		byBody[p] = indices[1:]
		used[k] = true
		if n != k {
			positions[old[k].ID] = n
		}
	}
	if len(positions) > 0 {
		exec(s.ctx, s.t, `UPDATE memory_revisions m SET position=p.value::int FROM jsonb_each_text($3::jsonb) p WHERE m.user_id=$1 AND m.bot_id=$2 AND m.entry_id=p.key AND m.status='current'`, s.user, s.bot, string(mustJSON(positions)))
	}
	var retired []int
	for n := range old {
		if !used[n] {
			retired = append(retired, n)
		}
	}
	var marker string
	for j, n := range retired {
		r := old[n]
		original := r
		// Old direct saves were accidentally locked solely because of their
		// provenance. Only a verbatim tier move can bypass such a legacy lock.
		legacyMove := source == "demote" && topic == "" && r.Locked && exists(s.ctx, s.t, `SELECT 1 FROM memory_revisions r
        JOIN bot_memory_save_requests q ON (q.user_id,q.bot_id,q.source_message_id)=(r.user_id,r.bot_id,r.evidence_ref)
        WHERE r.user_id=$1 AND r.bot_id=$2 AND r.entry_id=$3 AND r.status='current' AND r.source_kind='owner'`, s.user, s.bot, r.ID)
		owner := source == "owner" || source == "owner_dialog" || source == "owner_pinned"
		require(!r.Locked || owner || legacyMove, 403, "主人约定不可由后台或设备改写")
		next := ""
		state, reason := "retracted", "removed"
		if source == "demote" && topic == "" {
			state, reason = "superseded", "demoted"
		} else if !forget && (len(retired) == len(unmatched) || (j < len(unmatched) && strings.TrimRight(r.Body, "\n") == strings.TrimRight(parts[unmatched[j]], "\n"))) {
			state, reason = "superseded", "updated"
			k := unmatched[j]
			r.Body = parts[k]
			r.Revision++
			next = r.Body
			r.Locked = r.Locked || source == "owner_pinned"
			added[k] = r
		}
		if reason != "demoted" {
			s.withdraw(original, next)
		}
		changed(s.ctx, s.t, `UPDATE memory_revisions SET status=$4,retract_reason=$5 WHERE user_id=$1 AND bot_id=$2 AND entry_id=$3 AND status='current'`, s.user, s.bot, r.ID, state, reason)
		if marker == "" {
			marker = fmt.Sprintf("%s entry_id=%s topic=%s revision=%d", state, r.ID, topic, r.Revision)
		}
	}
	for _, n := range unmatched {
		if added[n].ID == "" {
			added[n] = newEntry(topic, parts[n], source == "owner_pinned")
		}
	}
	if len(unmatched) > 0 {
		s.checkWithdrawals(added, source, ref)
	}
	s.insert(added, source, ref)
	return marker
}

func (s revisionStore) search(root, dir *os.Root, query string, offset int) map[string]any {
	s.current("", loadMemoryFile(root, "MEMORY.md", 0).body)
	// Once a file is imported the database supplies its current version.
	// Do not reopen every topic or rehydrate an old retracted file on every page.
	var topics []struct{ Topic string }
	must(json.Unmarshal(many(s.ctx, s.t, "SELECT DISTINCT topic FROM memory_revisions WHERE user_id=$1 AND bot_id=$2", s.user, s.bot), &topics))
	known := make(map[string]bool, len(topics))
	for _, r := range topics {
		known[r.Topic] = true
	}
	for _, note := range memoryTopicFiles(dir) {
		if !known[note.Topic] && !reservedMemoryTopic(note.Topic) {
			s.current(note.Topic, loadMemoryFile(dir, note.Topic+".md", memoryTopicBytes).body)
		}
	}
	var entries []memoryEntry
	must(json.Unmarshal(many(s.ctx, s.t, `SELECT entry_id,section_id,topic,revision,body,owner_locked FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND status='current' AND strpos(lower(body),lower($3))>0 ORDER BY topic,position,entry_id OFFSET $4 LIMIT 21`, s.user, s.bot, query, offset), &entries))
	result := map[string]any{}
	if len(entries) > 20 {
		entries = entries[:20]
		result["next_offset"] = offset + 20
	}
	for j := range entries {
		entries[j].Body = memoryExcerpt(entries[j].Body, query)
	}
	result["entries"] = entries
	return result
}

// A caller can replace or withdraw exactly one previously observed entry.
// A topic slug or a short summary alone never authorizes whole-file replacement.
func (s revisionStore) patch(m *memoryEdit, p memorySavePoint, i input) (string, string) {
	body := m.core.body
	var file memoryFile
	if p.Topic != "" {
		file = loadMemoryFile(m.topics, p.Topic+".md", memoryTopicBytes)
		body = file.body
	}
	rows := s.current(p.Topic, body)
	if p.OldText != "" && p.Entry == "" && p.Section == "" {
		uniqueMemoryAnchor(body, p.OldText)
		for _, row := range rows {
			if strings.Contains(row.Body, p.OldText) {
				p.Entry = row.ID
				break
			}
		}
		require(p.Entry != "", 409, "MEMORY_ANCHOR: 不能跨节修改")
	}
	for n, r := range rows {
		if p.Entry != "" && p.Entry != r.ID || p.Section != "" && p.Section != r.Section {
			continue
		}
		if i["expected_revision"] != nil {
			checkExpected(i, "expected_revision", r.Revision)
		}
		m.target = r.ID
		if p.Topic == "" {
			// Address the selected occurrence even if imported lines repeat.
			lines := slices.Clone(m.idx.lines)
			at := m.idx.personal[n]
			if p.Action == "forget" {
				lines = slices.Delete(lines, at, at+1)
				m.action = "forget"
			} else {
				lines[at] = datedFact(p.Note, m.date)
				m.action = "replace"
			}
			m.index(strings.Join(lines, "\n"))
		} else {
			parts := memoryParts(p.Topic, body)
			var pointer string
			if p.Action == "forget" {
				parts = slices.Delete(parts, n, n+1)
			} else if p.OldText != "" {
				uniqueMemoryAnchor(parts[n], p.OldText)
				parts[n] = strings.Replace(parts[n], p.OldText, p.Note, 1)
				require(strings.TrimSpace(parts[n]) != "" && slices.Equal(parts, memoryParts(p.Topic, strings.Join(parts, ""))), 409, "MEMORY_ANCHOR: 不可删除小节或改动相邻节边界")
			} else {
				old := parts[n]
				heading, _, _ := strings.Cut(old, "\n")
				prefix := ""
				if sectionStart.MatchString(heading) {
					prefix = heading + "\n"
				}
				text := p.Note
				if strings.HasPrefix(text, prefix) && prefix != "" {
					text = strings.TrimPrefix(text, prefix)
				}
				require(!sectionStart.MatchString(text), 400, "一次只修改一个小节")
				parts[n] = prefix + text + old[len(strings.TrimRight(old, "\r\n")):]
			}
			next := strings.Join(parts, "")
			require(slices.Equal(parts, memoryParts(p.Topic, next)), 409, "不可改变相邻节边界")
			if next == body {
				return "noop", "主题内容未变化"
			}
			m.change(topicPath(p.Topic), file, next, next != "")
			m.action = "topic_update"
			// A projected preview can itself contain the old value. Replace the
			// pointer with neutral metadata, not a stale preview or an archive link.
			suffix := " " + topicReference(m.lang, p.Topic)
			var lines []string
			for j, line := range m.idx.lines {
				if hasTopicReference(line, p.Topic) && slices.Contains(m.idx.personal, j) {
					continue
				}
				lines = append(lines, line)
			}
			if next != "" {
				pointer = datedFact(localized(m.lang, "专题：", "Topic: ")+p.Topic, m.date) + suffix
			}
			idx := parsePersonalIndex(strings.Join(lines, "\n"))
			if pointer != "" {
				m.index(idx.prepend(pointer))
			} else {
				m.index(strings.Join(lines, "\n"))
			}
		}
		if len(m.changes) == 0 {
			return "noop", "记忆未变化"
		}
		return "saved", "记忆版本已更新"
	}
	fail(409, "MEMORY_ENTRY_CHANGED: 目标已撤回或不存在")
	return "", ""
}
