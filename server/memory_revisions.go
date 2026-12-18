package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

type memoryEntry struct {
	ID       string `json:"entry_id"`
	Revision int64  `json:"revision"`
	Body     string `json:"body"`
	Locked   bool   `json:"owner_locked"`
}

type revisionStore struct {
	ctx       context.Context
	t         querier
	user, bot string
	a         *app
}

const memoryInlineChars = 400
const currentMemory = ` FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND status='current'`
const hotOrder = " ORDER BY owner_locked DESC, created_at DESC, entry_id"

func (s revisionStore) rows(where string, args ...any) []memoryEntry {
	var rows []memoryEntry
	must(json.Unmarshal(many(s.ctx, s.t, "SELECT entry_id,revision,body,owner_locked"+currentMemory+where, append([]any{s.user, s.bot}, args...)...), &rows))
	return rows
}

// Import the personal lines of an unversioned workspace once. Even after the
// last withdrawal the database, not a restored file, remains authoritative.
func (s revisionStore) ensure(idx personalIndex) {
	if len(idx.personal) == 0 || exists(s.ctx, s.t, "SELECT FROM memory_revisions WHERE user_id=$1 AND bot_id=$2", s.user, s.bot) {
		return
	}
	var entries []memoryEntry
	for _, n := range slices.Backward(idx.personal) {
		line := idx.lines[n]
		s.a.checkMemoryContent(line, "")
		require(!memoryProjection.MatchString(line), 409, "不能导入记忆投影")
		entries = append(entries, memoryEntry{id(), 1, line, false})
	}
	s.a.checkSourceText(s.ctx, s.t, s.user, strings.Join(idx.lines, "\n"))
	s.insert(entries, "markdown_import", "")
}

func (s revisionStore) insert(rows []memoryEntry, source, ref string) {
	s.checkWithdrawals(rows, source, ref)
	exec(s.ctx, s.t, `INSERT INTO memory_revisions(user_id,bot_id,entry_id,revision,body,owner_locked,source_kind,evidence_ref,status)
 SELECT $1,$2,x->>'entry_id',(x->>'revision')::bigint,x->>'body',(x->>'owner_locked')::boolean,$4,$5,'current'
 FROM jsonb_array_elements($3::jsonb) x`, s.user, s.bot, string(mustJSON(rows)), source, ref)
}

func (s revisionStore) retire(r memoryEntry, next string) {
	status, reason := "retracted", "removed"
	if next != "" {
		status, reason = "superseded", "updated"
	}
	s.withdraw(r, next)
	changed(s.ctx, s.t, `UPDATE memory_revisions SET status=$4,retract_reason=$5 WHERE user_id=$1 AND bot_id=$2 AND entry_id=$3 AND status='current'`, s.user, s.bot, r.ID, status, reason)
}

func (s revisionStore) target(p *memorySavePoint) memoryEntry {
	rows := s.rows(" AND entry_id=$3", p.Entry)
	require(len(rows) == 1, 409, "MEMORY_ENTRY_CHANGED: 目标已撤回或不存在")
	r := rows[0]
	if p.Revision != 0 && p.Revision != r.Revision {
		panic(versionConflict{"revision", r.Revision})
	}
	if p.Action == "update" {
		checkMemorySize(p.Note, r.Body)
	}
	return r
}

// The account lock covers lookup, CAS, tombstones and hot-page publication.
func (s revisionStore) change(p *memorySavePoint, old, source string) (changed bool, matched int) {
	pin := source == "owner_pinned"
	var rows []memoryEntry
	switch {
	case p.Action == "remember":
		rows = s.rows(` AND lower(regexp_replace(btrim(regexp_replace(body,'[[:space:]　]+',' ','g')), $4, ''))=lower($3) LIMIT 2`, factText(p.Note), memoryPrefix.String())
		if len(rows) == 0 {
			p.resultID, p.resultRev = id(), 1
			s.insert([]memoryEntry{{p.resultID, 1, p.Note, pin}}, source, p.SourceMessageID)
			return true, 0
		}
		p.resultID, p.resultRev = rows[0].ID, rows[0].Revision
		if !pin || rows[0].Locked {
			return false, len(rows)
		}
		require(len(rows) == 1, 409, "匹配不唯一，请指定 id 和 rev")
		p.Note = rows[0].Body
	case p.Entry != "":
		rows = []memoryEntry{s.target(p)}
	default:
		rows = s.rows(` AND (btrim(body,E' \t\r\n\f\013　')=$3 OR regexp_replace(btrim(body,E' \t\r\n\f\013　'), $4, '')=$3) LIMIT 2`, old, memoryPrefix.String())
		if len(rows) != 1 {
			return false, len(rows)
		}
	}
	r := rows[0]
	require(!r.Locked || source == "owner" || source == "owner_dialog" || pin, 403, "主人约定不可由后台或设备改写")
	if source == "upkeep" && p.Action == "update" && exists(s.ctx, s.t, "SELECT"+currentMemory+" AND entry_id<>$3 AND body=$4", s.user, s.bot, r.ID, p.Note) {
		p.Action = "forget"
	}
	if p.Action == "forget" {
		s.retire(r, "")
		return true, 1
	}
	p.resultID, p.resultRev = r.ID, r.Revision
	if r.Body == p.Note && (!pin || r.Locked) {
		return false, 1
	}
	s.retire(r, p.Note)
	p.resultRev++
	s.insert([]memoryEntry{{r.ID, p.resultRev, p.Note, r.Locked || pin}}, source, p.SourceMessageID)
	return true, 1
}

func (s revisionStore) search(i input, token string) map[string]any {
	scheduleFields(i, "query", "id", "offset")
	var key, query string
	scheduleString(i, "id", &key)
	scheduleString(i, "query", &query)
	require(i["id"] == nil || key != "" && i["query"] == nil && i["offset"] == nil, 400, "invalid memory target")
	offset := memoryOffset(i, "offset")
	entries := s.rows(" AND ($3='' OR entry_id=$3) AND strpos(lower(body),lower($4))>0"+hotOrder+" OFFSET $5 LIMIT 21", key, query, offset)
	result := map[string]any{}
	if len(entries) > 20 {
		entries = entries[:20]
		result["next_offset"] = offset + 20
	}
	texts := make([]string, len(entries))
	for j, r := range entries {
		texts[j] = r.Body
		s.a.checkMemoryContent(r.Body, token)
		if key == "" {
			if query != "" {
				entries[j].Body = memoryExcerpt(r.Body, query)
			} else {
				entries[j].Body = r.summary()
			}
		}
	}
	s.a.checkSourceText(s.ctx, s.t, s.user, texts...)
	result["entries"] = entries
	return result
}

func (r memoryEntry) summary() string {
	if utf8.RuneCountInString(r.Body) <= memoryInlineChars {
		return r.Body
	}
	first, _, _ := strings.Cut(strings.TrimSpace(r.Body), "\n")
	if preview := memoryPreview(first, 96); preview != "" {
		return preview
	}
	return clipMemoryBytes(first, 288) + "…"
}

func memoryLine(line string) string {
	if strings.HasPrefix(line, "- ") {
		return line
	}
	return "- " + line
}

// The index is a projection, never input to a subsequent revision. Leave
// room for managed preferences and headings, and never split an entry.
func (s revisionStore) page(idx personalIndex) (string, []memoryEntry) {
	keep := make([]string, 0, len(idx.lines))
	for n, line := range idx.lines {
		if len(idx.personal) > 0 && idx.personal[0] == n {
			idx.personal = idx.personal[1:]
			continue
		}
		keep = append(keep, line)
	}
	base := strings.Join(keep, "\n")
	left := memoryHotIndexBytes - len(base)
	require(left >= 0, 409, "受管记忆超出热页预算")
	var visible []memoryEntry
	var lines []string
batch:
	for {
		rows := s.rows(hotOrder+" OFFSET $3 LIMIT 128", len(visible))
		for _, r := range rows {
			line := memoryLine(strings.ReplaceAll(strings.ReplaceAll(r.summary(), "\r", " "), "\n", " "))
			if utf8.RuneCountInString(r.Body) > memoryInlineChars {
				line += " [id=" + r.ID + "]"
			}
			if len(line)+1 > left {
				break batch
			}
			left -= len(line) + 1
			lines = append(lines, line)
			visible = append(visible, r)
		}
		if len(rows) < 128 {
			break
		}
	}
	if len(lines) == 0 {
		return base, visible
	}
	at := 0
	if len(keep) > 0 && strings.HasPrefix(keep[0], "#") {
		at = 1
	}
	for at < len(keep) && skippedLocation(factText(keep[at])) {
		at++
	}
	page := strings.Join(slices.Insert(keep, at, lines...), "\n")
	require(len(parsePersonalIndex(page).personal) == len(visible), 409, "受管记忆由平台维护")
	return page, visible
}

func (s revisionStore) verify(idx personalIndex) {
	if exists(s.ctx, s.t, "SELECT FROM memory_tombstones WHERE user_id=$1 AND bot_id=$2", s.user, s.bot) {
		page, _ := s.page(idx)
		require(parsePersonalIndex(page).personalDigest() == idx.personalDigest(), 409, "MEMORY_SNAPSHOT_CHANGED: 记忆快照与版本不一致")
	}
}

// A confirmed owner edit covers only visible lines. An abbreviated line
// cannot stand in for the original text, even in a bulk replacement.
func (s revisionStore) replacePage(before, after personalIndex) string {
	page, visible := s.page(before)
	current := parsePersonalIndex(page)
	require(slices.EqualFunc(before.personal, current.personal, func(i, j int) bool { return memoryLine(before.lines[i]) == current.lines[j] }), 409, "MEMORY_SNAPSHOT_CHANGED: 记忆快照与版本不一致")
	keep := map[string]int{}
	for _, n := range after.personal {
		keep[memoryLine(after.lines[n])]++
	}
	for j, n := range current.personal {
		line := current.lines[n]
		if keep[line] > 0 {
			keep[line]--
			continue
		}
		r := visible[j]
		require(utf8.RuneCountInString(r.Body) <= memoryInlineChars, 409, "请按条目修改长记忆")
		s.retire(r, "")
	}
	var titles []memoryEntry
	for _, line := range after.lines {
		if v := strings.TrimSpace(line); strings.HasPrefix(v, "#") {
			require(!memoryProjection.MatchString(v), 400, "标题不能包含记忆投影")
			titles = append(titles, memoryEntry{Body: strings.TrimLeft(v, "#")})
		}
	}
	s.checkWithdrawals(titles, "owner", "")
	var added []memoryEntry
	for _, n := range slices.Backward(after.personal) {
		line := memoryLine(after.lines[n])
		if keep[line] > 0 {
			added = append(added, memoryEntry{id(), 1, s.a.memoryNote(after.lines[n], ""), false})
			keep[line]--
		}
	}
	if len(added) > 0 {
		s.insert(added, "owner", "")
	}
	next, _ := s.page(after)
	return next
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

func memoryPreview(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	pairs := map[string]string{"(": ")", "（": "）", "[": "]", "【": "】", "{": "}", "《": "》", "「": "」", "“": "”", "‘": "’", "`": "`"}
	var stack []string
	it := uniseg.NewGraphemes(text)
	end, safe, count := 0, 0, 0
	for it.Next() {
		count++
		if count > limit {
			break
		}
		v := it.Str()
		if len(stack) > 0 && stack[len(stack)-1] == v {
			stack = stack[:len(stack)-1]
		} else if close := pairs[v]; close != "" {
			stack = append(stack, close)
		}
		_, end = it.Positions()
		if count < limit && len(stack) == 0 {
			safe = end
		}
	}
	if count <= limit && len(stack) == 0 {
		return text
	}
	prefix := strings.TrimSpace(text[:safe])
	if pos := strings.LastIndex(text[:end], "http"); pos >= 0 && pos < len(prefix) && !strings.ContainsAny(prefix[pos:], " \t") {
		prefix = strings.TrimSpace(prefix[:pos])
	}
	if prefix == "" {
		return ""
	}
	return prefix + "…"
}
