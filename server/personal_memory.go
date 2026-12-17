package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	memoryHotFactLimit  = 150
	memoryFactChars     = 400
	memoryHotIndexBytes = 24 << 10
	memoryTopicBytes    = 64 << 10
)

var topicSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
var memoryTopicPointer = regexp.MustCompile(`\s*\((?:详见|see) memory/([a-z0-9][a-z0-9_-]{0,47}\.md)\)$`)
var memoryDate = regexp.MustCompile(`^- [0-9]{4}-[0-9]{2}-[0-9]{2}\s+`)

func skippedLocation(s string) bool {
	return strings.HasPrefix(s, "暂不关联的项目位置：") || strings.HasPrefix(s, "Unlinked project location: ")
}

func topicReference(lang, topic string) string {
	return localized(lang, "(详见 ", "(see ") + topicPath(topic) + ")"
}

func hasTopicReference(line, topic string) bool {
	match := memoryTopicPointer.FindStringSubmatch(line)
	return match != nil && match[1] == topic+".md"
}

func memoryName(raw string, acceptPath bool) string {
	if acceptPath && strings.HasPrefix(raw, "memory/") && strings.HasSuffix(raw, ".md") {
		raw = strings.TrimSuffix(strings.TrimPrefix(raw, "memory/"), ".md")
	}
	require(topicSlug.MatchString(raw), 400, "主题名只能包含 1 至 48 个小写字母、数字、短横线或下划线")
	return raw
}
func topicPath(name string) string { return "memory/" + name + ".md" }

// Memory accepts ordinary engineering language and paths verbatim. It is
// separate from the external connector/search presentation scrubbers.
func (a *app) safeMemoryText(s, token string) string {
	require(!strings.ContainsRune(s, '\x00') && !strings.Contains(s, "<!-- skiff:") &&
		(a.root == "" || !strings.Contains(s, a.root+"/")) &&
		(a.runtimeSecret == "" || !strings.Contains(s, a.runtimeSecret)) &&
		(token == "" || !strings.Contains(s, token)), 400, "记忆不能包含平台内部凭据、路径或标记")
	return a.memoryRuntimeText(s, token)
}

// Only known platform runtime values are scrubbed, never a guessed credential
// shape, project path or technical word. Excerpts are untrusted data.
func (a *app) memoryRuntimeText(s, token string) string {
	return strings.ReplaceAll(a.runtimeLiteralsText(s, token), "<!-- skiff:", "[redacted]")
}
func (a *app) runtimeLiteralsText(s, token string) string {
	for _, literal := range []string{token, a.runtimeSecret} {
		if literal != "" {
			s = strings.ReplaceAll(s, literal, "[redacted]")
		}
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
func factText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(strings.TrimPrefix(memoryDate.ReplaceAllString(s, ""), "- "))
}
func factKey(s string) string {
	return strings.ToLower(memoryTopicPointer.ReplaceAllString(factText(s), " (see memory/$1)"))
}
func datedFact(s, date string) string {
	s = factText(s)
	require(s != "" && utf8.RuneCountInString(s) <= memoryFactChars, 400, "事实须为 1 至 400 个字符")
	require(!skippedLocation(s), 400, "跳过的项目位置由平台维护")
	return "- " + date + " " + s
}

type personalIndex struct {
	lines    []string
	personal []int
	managed  []int
	bytes    int
}

func parsePersonalIndex(s string) personalIndex {
	idx := personalIndex{lines: strings.Split(s, "\n")}
	inBlock := false
	for n, line := range idx.lines {
		v := strings.TrimSpace(line)
		if strings.Contains(v, strings.TrimSpace(projectMemoryStart)) {
			inBlock = true
		}
		protected := inBlock || strings.Contains(v, "<!-- skiff:") || strings.HasPrefix(v, legacyNodePreferencePrefix) || strings.HasPrefix(v, devicePreferencePrefix) || strings.HasPrefix(v, devicePreferenceEnglish) ||
			(memoryDate.MatchString(v) && skippedLocation(factText(v)))
		if strings.Contains(v, projectMemoryEnd) {
			inBlock = false
		}
		if protected {
			idx.managed = append(idx.managed, n)
			continue
		}
		if v != "" && !strings.HasPrefix(v, "#") {
			idx.personal = append(idx.personal, n)
			idx.bytes += len(line) + 1
		}
	}
	return idx
}
func (idx personalIndex) personalDigest() string {
	var body strings.Builder
	for _, n := range idx.personal {
		body.WriteString(idx.lines[n])
		body.WriteByte('\n')
	}
	return digest(body.String())
}

func (idx personalIndex) matches(query string, partial bool) []int {
	key := factKey(query)
	var exact, substr []int
	for _, n := range idx.personal {
		line := factKey(idx.lines[n])
		if line == key {
			exact = append(exact, n)
		} else if partial && strings.Contains(line, key) {
			substr = append(substr, n)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return substr
}
func (idx personalIndex) prepend(line string) string {
	at := 0
	if strings.HasPrefix(strings.TrimSpace(idx.lines[0]), "#") {
		at = 1
	}
	lines := slices.Insert(idx.lines, at, line)
	return strings.Join(lines, "\n")
}

// os.Root confines every access to its member directory. Reject even an
// in-root symlink, and verify the opened inode before reading its contents.
func openMemoryRoot(base, user, bot string) *os.Root {
	r, err := os.OpenRoot(base)
	must(err)
	for _, name := range []string{user, "bots", bot} {
		info, e := r.Lstat(name)
		if e != nil || !info.IsDir() {
			r.Close()
			fail(400, "派派记忆目录无效")
		}
		next, e := r.OpenRoot(name)
		r.Close()
		must(e)
		verifyMemoryDirectory(next, info)
		r = next
	}
	return r
}
func topicDirectory(root *os.Root, create bool) *os.Root {
	info, err := root.Lstat("memory")
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil
		}
		must(root.Mkdir("memory", 0700))
		must(syncMemoryDir(root))
		info, err = root.Lstat("memory")
	}
	must(err)
	require(info.IsDir(), 400, "主题目录不能是符号链接")
	dir, err := root.OpenRoot("memory")
	must(err)
	verifyMemoryDirectory(dir, info)
	return dir
}

func verifyMemoryDirectory(dir *os.Root, expected os.FileInfo) {
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		dir.Close()
		fail(409, "记忆目录已变更")
	}
}

type memoryFile struct {
	body    string
	exists  bool
	updated time.Time
}

func loadMemoryFile(root *os.Root, name string, max int) memoryFile {
	if root == nil {
		return memoryFile{}
	}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return memoryFile{}
	}
	must(err)
	require(info.Mode().IsRegular() && (max == 0 || info.Size() <= int64(max)), 400, "记忆文件类型或大小无效")
	f, err := root.Open(name)
	must(err)
	defer f.Close()
	current, err := f.Stat()
	must(err)
	require(os.SameFile(info, current), 409, "记忆文件已变更")
	var reader io.Reader = f
	if max > 0 {
		reader = io.LimitReader(f, int64(max)+1)
	}
	b, err := io.ReadAll(reader)
	must(err)
	require(max == 0 || len(b) <= max, 400, "记忆文件过大")
	return memoryFile{string(b), true, current.ModTime()}
}

type memoryTopic struct {
	Topic   string    `json:"topic"`
	Path    string    `json:"path"`
	Bytes   int       `json:"bytes"`
	Lines   int       `json:"lines"`
	Updated time.Time `json:"updated_at"`
	Preview string    `json:"preview"`
}

func memoryTopicFiles(dir *os.Root) []memoryTopic {
	list := []memoryTopic{}
	if dir == nil {
		return list
	}
	f, err := dir.Open(".")
	must(err)
	defer f.Close()
	items, err := f.ReadDir(-1)
	must(err)
	for _, it := range items {
		name, ok := strings.CutSuffix(it.Name(), ".md")
		if !ok || !topicSlug.MatchString(name) {
			continue
		}
		info, err := it.Info()
		must(err)
		require(info.Mode().IsRegular() && info.Size() <= memoryTopicBytes, 400, "记忆文件类型或大小无效")
		list = append(list, memoryTopic{Topic: name, Path: topicPath(name), Bytes: int(info.Size()), Updated: info.ModTime()})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Updated.Equal(list[j].Updated) {
			return list[i].Topic < list[j].Topic
		}
		return list[i].Updated.After(list[j].Updated)
	})
	return list
}

func memoryOffset(i input, key string) int {
	n := 0
	if raw, ok := i[key]; ok {
		require(string(raw) != "null" && json.Unmarshal(raw, &n) == nil && n >= 0, 400, "invalid memory offset")
	}
	return n
}

// Sort metadata first and open only this page of topic files under userLock.
func memoryTopics(dir *os.Root, offset int) ([]memoryTopic, int) {
	list := slices.DeleteFunc(memoryTopicFiles(dir), func(note memoryTopic) bool { return reservedMemoryTopic(note.Topic) })
	start := min(offset, len(list))
	end := min(start+20, len(list))
	next := 0
	if end < len(list) {
		next = end
	}
	list = list[start:end]
	for n := range list {
		note := &list[n]
		file := loadMemoryFile(dir, note.Topic+".md", memoryTopicBytes)
		note.Lines = strings.Count(file.body, "\n")
		if file.body != "" && !strings.HasSuffix(file.body, "\n") {
			note.Lines++
		}
		note.Preview = textPreview(strings.Join(strings.Fields(file.body), " "), 100)
	}
	return list, next
}

type memoryChange struct {
	name      string
	old, next memoryFile
}

func syncMemoryDir(dir *os.Root) error {
	d, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeMemoryFile(dir *os.Root, name string, file memoryFile) error {
	if slug, ok := strings.CutPrefix(name, "memory/"); ok {
		topics := topicDirectory(dir, file.exists)
		if topics == nil {
			return os.ErrNotExist
		}
		defer topics.Close()
		return writeMemoryFile(topics, slug, file)
	}
	if !file.exists {
		if err := dir.Remove(name); err != nil {
			return err
		}
		return syncMemoryDir(dir)
	}
	tmp := ".memory-" + id()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, err = f.WriteString(file.body)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := dir.Rename(tmp, name); err != nil {
		return err
	}
	return syncMemoryDir(dir)
}

// Every prefix of this publication order keeps index references valid.
// Rollback replays the same changes in reverse, restoring targets first.
func orderMemoryChanges(changes []memoryChange) {
	rank := func(c memoryChange) int {
		switch {
		case !c.next.exists:
			return 3
		case c.name == "MEMORY.md":
			return 2
		case strings.HasPrefix(c.name, "memory/archive"):
			return 0
		default:
			return 1
		}
	}
	sort.SliceStable(changes, func(i, j int) bool { return rank(changes[i]) < rank(changes[j]) })
}

type memoryEdit struct {
	core                     memoryFile
	idx                      personalIndex
	topics                   *os.Root
	date, lang               string
	changes                  []memoryChange
	retired                  int
	safeArchiveText          func(string) string
	action, summary          string
	source, evidence, target string
	retract                  bool
}

func (m *memoryEdit) change(name string, old memoryFile, body string, exists bool) {
	if old.body != body || old.exists != exists {
		m.changes = append(m.changes, memoryChange{name, old, memoryFile{body: body, exists: exists}})
	}
}
func (m *memoryEdit) index(body string) {
	m.change("MEMORY.md", m.core, body, true)
}
func (m *memoryEdit) setTopic(topic, detail string, replace bool) {
	name := topic + ".md"
	old := loadMemoryFile(m.topics, name, memoryTopicBytes)
	body := "## " + m.date + "\n\n" + strings.TrimSpace(detail) + "\n"
	if old.exists && !replace && old.body != "" {
		if strings.HasSuffix(old.body, "\n\n"+body) || old.body == body {
			return
		}
		sep := ""
		if !strings.HasSuffix(old.body, "\n") {
			sep = "\n"
		}
		body = old.body + sep + body
	}
	require(len(body) <= memoryTopicBytes, 400, "主题笔记已达 64 KiB")
	if replace && old.exists && old.body != "" && old.body != body {
		m.archive(localized(m.lang, "替换前 ", "Before replacement: ") + topicPath(topic) + "\n\n" + old.body)
	}
	m.change(topicPath(topic), old, body, true)
}

// Both owner appends and system-maintained preferences run under the
// caller's user lock and storage lease. Duplicates publish no event.
func (a *app) appendPersonalMemoryTx(ctx context.Context, t *sql.Tx, user, bot, source string, edit func(*memoryEdit)) string {
	defer a.fileLocks.lock(user)()
	root := openMemoryRoot(a.root, user, bot)
	defer root.Close()
	old := loadMemoryFile(root, "MEMORY.md", 0)
	require(old.exists, 409, "核心记忆不存在")
	m := memoryEdit{lang: userLanguage(ctx, t, user), core: old, idx: parsePersonalIndex(old.body), date: time.Now().In(userZone(ctx, t, user)).Format("2006-01-02")}
	edit(&m)
	if len(m.changes) == 0 {
		return old.body
	}
	next := m.changes[0].next
	a.checkQuota(ctx, t, user, int64(len(next.body)-len(old.body)))
	onTransactionRollback(t, func() {
		defer a.fileLocks.lock(user)()
		restore := openMemoryRoot(a.root, user, bot)
		defer restore.Close()
		if err := writeMemoryFile(restore, "MEMORY.md", old); err != nil {
			log.Print("member memory restore failed")
		}
	})
	(revisionStore{ctx, t, user, bot}).apply(m.changes[0], "owner", source, false, "")
	must(writeMemoryFile(root, "MEMORY.md", next))
	a.recordMemoryEvent(ctx, t, user, bot, source, m.action, m.summary)
	return next.body
}

// Only Core can add this managed preference. It is not a user-editable fact.
func (a *app) rememberSkippedProjectLocation(ctx context.Context, t *sql.Tx, user, bot, session, note string) {
	entry := localized(userLanguage(ctx, t, user), "暂不关联的项目位置：", "Unlinked project location: ") + memoryQuoted(strings.TrimSpace(a.memoryRuntimeText(note, "")))
	a.appendPersonalMemoryTx(ctx, t, user, bot, session, func(m *memoryEdit) {
		for _, n := range m.idx.managed {
			if strings.HasSuffix(m.idx.lines[n], " "+entry) {
				return
			}
		}
		m.index(m.idx.prepend("- " + m.date + " " + entry))
		m.action, m.summary = "remember", localized(m.lang, "新增：", "Added: ")+entry
	})
}

func (m *memoryEdit) remember(fact, topic, detail string, replace bool) map[string]any {
	date := m.date
	normalized := strings.Join(strings.Fields(fact), " ")
	if prefix := memoryDate.FindString(normalized); prefix != "" {
		date = strings.TrimSpace(strings.TrimPrefix(prefix, "- "))
		_, err := time.Parse("2006-01-02", date)
		require(err == nil, 400, "事实的日期无效")
	}
	line := datedFact(fact, date)
	require(!replace || detail != "", 400, "替换主题需要 detail")
	if topic != "" {
		memoryName(topic, false)
		require(!reservedMemoryTopic(topic), 400, "归档卷只读")
		suffix := topicReference(m.lang, topic)
		if !hasTopicReference(line, topic) {
			line += " " + suffix
		}
		if detail == "" && !loadMemoryFile(m.topics, topic+".md", memoryTopicBytes).exists {
			detail = factText(fact)
		}
	}
	require(topic != "" || detail == "" && !replace, 400, "detail 和 replace_topic 需要 topic")
	matches := m.idx.matches(line, false)
	if topic == "" && len(matches) == 0 {
		for _, n := range m.idx.personal {
			if factKey(memoryTopicPointer.ReplaceAllString(m.idx.lines[n], "")) == factKey(line) {
				matches = append(matches, n)
			}
		}
	}
	if len(matches) == 0 {
		m.index(m.idx.prepend(line))
		m.action, m.summary = "remember", localized(m.lang, "新增：", "Added: ")+factText(line)
	}
	if detail != "" {
		m.setTopic(topic, detail, replace)
		m.action, m.summary = "topic_update", localized(m.lang, "更新主题 ", "Updated topic: ")+topicPath(topic)+" · "+factText(line)
	}
	return map[string]any{"deduplicated": len(matches) > 0 && len(m.changes) == 0}
}
func (m *memoryEdit) forget(fact, replacement, topic, archive string, del bool) map[string]any {
	require(fact != "" || topic != "", 400, "请提供旧事实或主题名")
	require(replacement == "" || fact != "", 400, "更正需要提供旧事实")
	require((topic != "") == (del || archive != "") && (archive == "" || archive == "archive" && !del && topic != "archive"), 400, "请为主题选择删除或归档")
	body := m.core.body
	var retiring []string
	var matches []int
	if fact != "" {
		key := factKey(fact)
		require(key != "", 400, "旧事实不能为空")
		// Suggestions can be partial, but an edit needs the exact dated line
		// or its complete undated, case-sensitive text.
		query := strings.TrimSpace(fact)
		for _, n := range m.idx.personal {
			line := strings.TrimSpace(m.idx.lines[n])
			if line == query || strings.TrimPrefix(memoryDate.ReplaceAllString(line, ""), "- ") == query {
				matches = append(matches, n)
			}
		}
		if len(matches) == 0 {
			for _, n := range m.idx.managed {
				require(!strings.Contains(factKey(m.idx.lines[n]), key), 403, "该记录由平台维护")
			}
			suggestions := m.idx.matches(fact, true)
			if len(suggestions) > 1 {
				matches = suggestions
			}
		}
		if len(matches) != 1 {
			candidates := []string{}
			for _, n := range matches {
				candidates = append(candidates, m.idx.lines[n])
			}
			return map[string]any{"matched": len(matches), "candidates": candidates}
		}
		n := matches[0]
		old := factText(m.idx.lines[n])
		lines := slices.Clone(m.idx.lines)
		m.action, m.summary = "forget", localized(m.lang, "遗忘：", "Forgot: ")+old
		if replacement != "" {
			line := datedFact(replacement, m.date)
			m.action, m.summary = "replace", localized(m.lang, "更正：", "Corrected: ")+old+" → "+factText(line)
			dup := m.idx.matches(line, false)
			if len(dup) == 0 || len(dup) == 1 && dup[0] == n {
				lines[n] = line
			} else {
				m.retired++ // Merged into another surviving row, not an in-place correction.
				lines = slices.Delete(lines, n, n+1)
			}
		} else {
			m.retired++
			lines = slices.Delete(lines, n, n+1)
		}
		body = strings.Join(lines, "\n")
		if body != m.core.body {
			retiring = append(retiring, m.idx.lines[n])
		}
	}
	if topic != "" {
		memoryName(topic, false)
		require(!reservedMemoryTopic(topic), 400, "归档卷只读")
		old := loadMemoryFile(m.topics, topic+".md", memoryTopicBytes)
		require(old.exists, 404, "主题笔记不存在")
		newSuffix := ""
		retiring = append(retiring, localized(m.lang, "归档 ", "Archived: ")+topicPath(topic)+"\n\n"+old.body)
		volumeName := m.archive(strings.Join(retiring, "\n\n"))
		// Install all cold copies before removing their source topic.
		m.change(topicPath(topic), old, "", false)
		if archive != "" {
			newSuffix = " " + topicReference(m.lang, volumeName)
		}
		idx := parsePersonalIndex(body)
		for _, n := range idx.personal {
			if hasTopicReference(idx.lines[n], topic) {
				idx.lines[n] = memoryTopicPointer.ReplaceAllString(idx.lines[n], "") + newSuffix
			}
		}
		body = strings.Join(idx.lines, "\n")
		if m.summary != "" {
			m.summary += localized(m.lang, "；", "; ")
		}
		m.summary += localized(m.lang, "移除主题 ", "Removed topic: ") + topicPath(topic)
		m.action = "topic_delete"
	} else if len(retiring) != 0 && !m.retract {
		m.archive(retiring[0])
	}
	if body != m.core.body {
		m.index(body)
	}
	return map[string]any{"matched": len(matches), "changed": len(m.changes) > 0}
}

func isMemoryTool(tool string) bool {
	switch tool {
	case "save_memory", "remember_fact", "forget_fact", "demote_fact", "list_memory_topics", "read_memory_topic", "read_memory_index":
		return true
	}
	return false
}

// The active, same-account queue entry is the authorization. Optional dispatch
// evidence refines success conditions; it isn't a second capability.
func ownerMemoryEvidence(ctx context.Context, q querier, call callContext) (point memorySavePoint, ok bool) {
	if call.IngressID != "" {
		if call.TrustMode != fullTrust || call.Collaboration || !ingressLive(ctx, q, call) {
			return
		}
		point.SourceMessageID = call.SourceMessageID
		err := q.QueryRowContext(ctx, "SELECT content FROM session_messages WHERE id=$1 AND session_id=$2 AND turn_id=$3 AND role='user'", call.SourceMessageID, call.Session, call.Turn).Scan(&point.OwnerExcerpt)
		mustUnlessNoRows(err)
		return point, err == nil
	}
	if call.AdmittedMemoryReceipt && admittedMemoryReceipt(ctx, q, call) {
		var worker string
		must(q.QueryRowContext(ctx, `SELECT j.id,w.id,w.status,j.body FROM bot_collaboration_turns j
        JOIN workers w ON (w.user_id,w.id)=(j.user_id,j.worker_id)
        WHERE j.user_id=$1 AND j.session_id=$2 AND j.turn_id=$3 AND j.kind='worker_receipt'`,
			call.Actor.UserID, call.Session, call.Turn).Scan(&point.SourceMessageID, &worker, &point.WorkerStatus, &point.DeviceExcerpt))
		point.WorkerReceipt, point.RequiresSuccess = true, true
		point.DeviceStates = map[string]string{worker: point.WorkerStatus}
		return point, true
	}
	if call.Permission != "plain_chat" || call.workspaceMode() == "none" {
		return
	}
	var err error
	if liveContinuation(ctx, q, call) {
		point.SourceMessageID = call.SourceMessageID
		if !call.AllowOwnerWorkerMemorySave {
			if call.Scheduled && !call.Collaboration {
				err = q.QueryRowContext(ctx, `SELECT content FROM session_messages WHERE session_id=$1 AND id=$2 AND turn_id=$3 AND role='user'`, call.Session, call.SourceMessageID, call.Turn).Scan(&point.OwnerExcerpt)
			}
			return point, point.SourceMessageID != "" && err == nil
		}
		var deviceID, dispatchTurn string
		var allowLesson bool
		err = q.QueryRowContext(ctx, `SELECT j.id,w.id,coalesce(j.receipt_input->>'body',j.body),w.status,coalesce(activity.queue_input->>'activity_turn_id',''),
		coalesce(activity.queue_input @> '{"allow_failure_lesson":true}',false)
		FROM (SELECT *,`+receiptInput+` AS receipt_input FROM bot_collaboration_turns) j
   JOIN workers w ON (w.user_id,w.bot_id,w.session_id,w.id)=(j.user_id,$2,j.session_id,j.worker_id)
   LEFT JOIN session_messages activity ON activity.id=w.message_id AND activity.session_id=w.session_id AND activity.role='assistant'
   WHERE j.user_id=$1 AND j.session_id=$3 AND j.turn_id=$4 AND j.kind='worker_receipt' AND w.root_origin='owner_workbench'`,
			call.Actor.UserID, call.Bot, call.Session, call.Turn).Scan(&point.SourceMessageID, &deviceID, &point.DeviceExcerpt, &point.WorkerStatus, &dispatchTurn, &allowLesson)
		if err == sql.ErrNoRows {
			return point, false
		}
		must(err)
		// Keep the exact initiating input when available (including retry-only
		// dispatches), never require an unrelated later owner message to exist.
		var denied bool
		must(q.QueryRowContext(ctx, `SELECT coalesce((SELECT content FROM session_messages WHERE session_id=$1 AND role='user'
     AND status='sent' AND queue_input @> '{"owner_workbench":true}' AND NOT (queue_input ? 'source') AND NOT webhook_origin
     ORDER BY created_at DESC,id DESC LIMIT 1),''),coalesce((
    SELECT m.content FROM session_messages m
    WHERE m.session_id=$1 AND m.role='user' AND NOT m.webhook_origin
      AND m.turn_id=nullif($3,'') AND m.status IN ('sent','sending')
      AND ((m.queue_input @> '{"owner_workbench":true}' AND NOT m.queue_input ? 'source') OR m.queue_input->'source'->>'kind'='schedule') LIMIT 1),''),
    EXISTS(SELECT FROM session_messages m WHERE m.session_id=$1 AND m.role='user'
      AND (m.turn_id=nullif($3,'') OR EXISTS(SELECT FROM session_intent_receipts r WHERE r.scope='tool:'||m.id AND r.session_id=m.session_id AND r.result_id=$2))
      AND (m.webhook_origin OR m.queue_input ? 'source' AND coalesce(m.queue_input->'source'->>'kind','') NOT IN ('schedule','collaboration')))`,
			call.Session, deviceID, dispatchTurn).Scan(&point.OwnerExcerpt, &point.DispatchOwnerExcerpt, &denied))
		point.dispatchTurn = dispatchTurn
		if denied {
			return point, false
		}
		point.WorkerReceipt = true
		point.DeviceStates = map[string]string{deviceID: point.WorkerStatus}
		point.RequiresSuccess = !allowLesson || !point.receiptAllowed()
	} else if call.workspaceMode() == "direct" && searchOwnerTurn(ctx, q, call) {
		point.directOwner = true
		err = q.QueryRowContext(ctx, `SELECT m.id,m.content,coalesce((SELECT reply.content FROM session_messages reply
			WHERE reply.session_id=m.session_id AND reply.reply_to_message_id=m.id AND reply.turn_id=m.turn_id AND reply.role='assistant' AND reply.question_card IS NULL AND NOT reply.interrupted
			AND reply.status='sent' AND NOT reply.webhook_origin ORDER BY reply.created_at DESC,reply.id DESC LIMIT 1),'')
			FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id AND m.turn_id=s.active_turn_id
			WHERE s.id=$1 AND s.active_turn_id=$2 AND s.source_bot_id IS NULL AND m.role='user' AND m.status IN ('sending','sent')
			AND NOT m.webhook_origin AND NOT (m.queue_input ? 'source') AND m.queue_input @> '{"owner_workbench":true}'
			ORDER BY m.created_at DESC,m.id DESC LIMIT 1`, call.Session, call.Turn).Scan(&point.SourceMessageID, &point.OwnerExcerpt, &point.AssistantExcerpt)
	} else {
		return
	}
	if err == sql.ErrNoRows {
		return point, false
	}
	must(err)
	return point, true
}

// Revalidate provenance under the same account lock as the file publication.
func (a *app) saveMemoryTool(w http.ResponseWriter, r *http.Request, call callContext, token string, i input) {
	ctx, user, bot := r.Context(), call.Actor.UserID, call.Bot
	var point memorySavePoint
	ctx, release := a.memoryWrite(ctx, user)
	// Release the storage lease before the best-effort live broadcast.
	release = sync.OnceFunc(release)
	defer release()
	var status, summary string
	var resultID string
	var resultRev int64
	count := 0
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		var ok bool
		point, ok = ownerMemoryEvidence(ctx, t, call)
		require(ok && a.owner(ctx, t, call.Actor), 403, "仅主人可信工作流可提交个人记忆")
		point.SessionID, point.TurnID, point.Action = call.Session, call.Turn, "remember"
		scheduleFields(i, "note", "action", "topic", "previous", "entry_id", "section_id", "expected_revision", "old_text")
		if raw, ok := i["old_text"]; ok {
			require(json.Unmarshal(raw, &point.OldText) == nil && point.OldText != "" && len(point.OldText) <= memoryTopicBytes && a.safeMemoryText(point.OldText, token) == point.OldText, 400, "无效的原文")
		}
		require(string(i["note"]) != "null" && json.Unmarshal(i["note"], &point.Note) == nil && (point.OldText != "" || strings.TrimSpace(point.Note) != "") && len(point.Note) <= memoryTopicBytes, 400, "无效的记忆正文")
		point.Note = a.safeMemoryText(point.Note, token)
		if point.OldText == "" {
			point.Note = strings.TrimSpace(point.Note)
		}
		if raw, ok := i["action"]; ok {
			point.Action = ""
			require(json.Unmarshal(raw, &point.Action) == nil, 400, "无效的记忆操作")
		}
		require(point.Action == "remember" || point.Action == "update" || point.Action == "forget", 400, "无效的记忆操作")
		if raw, ok := i["previous"]; ok {
			require(point.Action == "update" && json.Unmarshal(raw, &point.Previous) == nil && strings.TrimSpace(point.Previous) != "" && utf8.RuneCountInString(point.Previous) <= memoryFactChars, 400, "更正需要完整旧事实")
			point.Previous = a.receiptSafeText(a.safeMemoryText(point.Previous, token))
		}
		if raw, ok := i["topic"]; ok {
			require(json.Unmarshal(raw, &point.Topic) == nil, 400, "无效的主题名")
			memoryName(point.Topic, false)
			require(a.receiptSafeText(a.safeMemoryText(point.Topic, token)) == point.Topic, 400, "主题名不能包含凭据")
			require(!reservedMemoryTopic(point.Topic), 400, "归档卷只读")
		}
		scheduleString(i, "entry_id", &point.Entry)
		scheduleString(i, "section_id", &point.Section)
		targeted := point.Entry != "" || point.Section != ""
		require(targeted == (i["expected_revision"] != nil) && (!targeted || point.Action != "remember"), 400, "修改目标与版本须同时提供")
		if targeted {
			if point.Topic == "" {
				err := t.QueryRowContext(ctx, `SELECT topic FROM memory_revisions WHERE user_id=$1 AND bot_id=$2 AND status='current'
                AND ($3='' OR entry_id=$3) AND ($4='' OR section_id=$4)`, user, bot, point.Entry, point.Section).Scan(&point.Topic)
				require(err != sql.ErrNoRows, 409, "MEMORY_ENTRY_CHANGED: 目标已撤回或不存在")
				must(err)
			}
			require(json.Unmarshal(i["expected_revision"], &point.Revision) == nil && point.Revision > 0, 400, "无效的记忆版本")
		}
		require(point.OldText == "" || point.Topic != "" && point.Action == "update" && point.Previous == "", 400, "原文替换仅适用于专题")
		require(point.Topic == "" || point.Action == "remember" || targeted || point.OldText != "", 409, "MEMORY_REVISION_REQUIRED: 请提供小节或条目及当前版本")
		if call.workspaceMode() == "continuation" || call.AdmittedMemoryReceipt {
			require(point.Action == "remember", 403, "延续轮仅可追加记忆")
			require(a.receiptSafeText(point.Note) == point.Note, 400, "设备资料含凭据，请仅提交事实")
			point.DeviceExcerpt = clipMemoryBytes(a.memoryRuntimeText(a.receiptSafeText(point.DeviceExcerpt), token), 2048)
		}
		point.checkTurnDevices(ctx, t, user, bot)
		point.DispatchOwnerExcerpt = clipMemoryBytes(a.receiptSafeText(a.memoryRuntimeText(point.DispatchOwnerExcerpt, token)), 2048)
		point.Note = a.receiptSafeText(point.Note)
		require((point.Topic != "" && len(point.Note) <= memoryTopicBytes || utf8.RuneCountInString(point.Note) <= memoryFactChars) && !memoryTopicPointer.MatchString(factText(point.Note)), 400, "请提交简短事实，主题另传 topic")
		point.OwnerExcerpt = clipMemoryBytes(a.receiptSafeText(a.memoryRuntimeText(point.OwnerExcerpt, token)), 2048)
		point.AssistantExcerpt = clipMemoryBytes(a.receiptSafeText(a.memoryRuntimeText(point.AssistantExcerpt, token)), 2048)
		fresh := persistMemorySave(ctx, t, user, bot, &point)
		status, summary = "noop", "记忆已存在，无需重复保存"
		if !point.receiptAllowed() || point.Status == "insufficient_evidence" {
			status, summary = "rejected", firstConfigured(point.Summary, "未满足保存条件")
			return
		}
		if !fresh {
			if point.Status == "noop" && point.Summary != "" {
				summary = point.Summary
			}
			if point.Status != "saved" && point.Status != "noop" {
				status, summary = "rejected", "旧请求未完成，请重新确认"
			}
			return
		}
		defer a.fileLocks.lock(user)()
		root := openMemoryRoot(a.root, user, bot)
		defer root.Close()
		topics := topicDirectory(root, false)
		if topics != nil {
			defer topics.Close()
		}
		core := loadMemoryFile(root, "MEMORY.md", 0)
		require(core.exists, 409, "核心记忆文件缺失")
		m := memoryEdit{lang: userLanguage(ctx, t, user), core: core, idx: parsePersonalIndex(core.body), topics: topics, date: time.Now().In(userZone(ctx, t, user)).Format("2006-01-02"), safeArchiveText: func(s string) string { return a.safeMemoryText(s, token) }}
		m.source, m.evidence, m.retract = "owner_dialog", point.SourceMessageID, point.Action == "forget"
		if point.directOwner && lockInstruction.MatchString(strings.TrimSpace(point.OwnerExcerpt)) && strings.Contains(point.OwnerExcerpt, point.Note) && point.Note != "" {
			m.source = "owner_pinned"
		}
		if point.WorkerReceipt || call.workspaceMode() == "continuation" {
			m.source = "device_receipt"
		}
		if targeted || point.OldText != "" {
			status, summary = (revisionStore{ctx, t, user, bot}).patch(&m, point, i)
		} else {
			status, summary = m.savePoint(point)
		}
		// A later explicit lock is meaningful even if the fact already exists.
		// Supersede only its metadata, preserving the exact line and position.
		if status == "noop" && m.source == "owner_pinned" && point.Action == "remember" && point.Topic == "" {
			if saved := (revisionStore{ctx, t, user, bot}).pinExisting(core.body, point.Note, point.SourceMessageID); saved {
				status, summary = "saved", "已锁定长期记忆"
				m.action, m.summary = "remember", systemMessage(m.lang, summary)
			}
		}
		auditStatus := status
		if status == "rejected" {
			auditStatus = "insufficient_evidence"
		}
		if status == "saved" {
			a.publishPersonalEdit(ctx, t, root, user, bot, token, point.SaveID, &m)
			if point.Topic != "" && point.Action != "forget" {
				verifyCurrentTopic(root, point.Topic)
			}
			a.recordMemoryEvent(ctx, t, user, bot, call.Session, m.action, m.summary)
			if point.Action != "forget" {
				err := t.QueryRowContext(ctx, `SELECT entry_id,revision FROM memory_revisions
               WHERE user_id=$1 AND bot_id=$2 AND topic=$3 AND status='current' AND evidence_ref=$4
               ORDER BY created_at DESC,position DESC LIMIT 1`, user, bot, point.Topic, point.SourceMessageID).Scan(&resultID, &resultRev)
				if err != sql.ErrNoRows {
					must(err)
				}
			}
			count = 1
		}
		summary = systemMessage(userLanguage(ctx, t, user), summary)
		exec(ctx, t, "UPDATE bot_memory_save_requests SET status=$2,result_summary=$3,updated_at=clock_timestamp() WHERE id=$1", point.SaveID, auditStatus, summary)
	})
	release()
	a.publishMemorySaveStatus(context.WithoutCancel(ctx), memorySaveKey{user, bot}, call.Session, status, count, summary)
	out := map[string]any{"queued": false, "async": false, "saved": status == "saved", "save_id": point.SaveID, "status": status, "topic": point.Topic, "summary": summary, "count": count}
	if resultID != "" {
		out["id"], out["rev"] = resultID, resultRev
	}
	if status == "rejected" {
		out["reason"] = "insufficient_evidence"
	}
	jsonOut(w, 200, out)
}

// Flatten Markdown headings before clipping a topic into a homepage pointer.
// Preserve the original section and inline text (including C# and issue IDs).
var topicHeading = regexp.MustCompile(`(?m)^[ \t]*(?:(?:#{1,6}|[-*+]|[0-9]+[.)])(?:[ \t]+|$))+(?:[0-9]{4}-[0-9]{2}-[0-9]{2}\b[ \t]*)?`)

func topicPreview(note string, limit int) string {
	return textPreview(factText(topicHeading.ReplaceAllString(note, "")), limit)
}

var memoryTopicSection = regexp.MustCompile(`(?m)^## [0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func (m *memoryEdit) savePoint(p memorySavePoint) (string, string) {
	switch p.Action {
	case "forget":
		if p.Topic != "" {
			return "rejected", "请使用完整旧事实，不能按主题批量遗忘"
		}
		if matched := m.forget(p.Note, "", "", "", false)["matched"].(int); matched > 1 {
			return "rejected", "匹配不唯一，请指定 id 和 rev"
		} else if matched != 1 {
			return "noop", "未找到唯一匹配的旧事实"
		}
	case "update":
		if p.Topic != "" || p.Previous == "" || m.forget(p.Previous, p.Note, "", "", false)["matched"] != 1 {
			return "rejected", "请提供唯一匹配的完整旧事实"
		}
	default:
		fact, detail := p.Note, ""
		if p.Topic != "" {
			// Keep the pointer short. Compare complete entries, not the
			// preview: two notes may have the same opening sentence.
			fact, detail = firstConfigured(topicPreview(p.Note, 96), p.Topic), p.Note
			old := loadMemoryFile(m.topics, p.Topic+".md", memoryTopicBytes)
			for _, entry := range memoryTopicSection.Split(old.body, -1) {
				if factKey(entry) == factKey(p.Note) {
					detail = ""
					break
				}
			}
		}
		m.remember(fact, p.Topic, detail, false)
	}
	if len(m.changes) == 0 {
		return "noop", "记忆已存在，无需重复保存"
	}
	return "saved", map[string]string{"remember": "已保存长期记忆", "update": "已更新长期记忆", "forget": "已移除长期记忆"}[p.Action]
}

func (a *app) publishPersonalEdit(ctx context.Context, t *sql.Tx, root *os.Root, user, bot, token, request string, m *memoryEdit) {
	var delta int64
	for n := range m.changes {
		c := &m.changes[n]
		if strings.HasPrefix(c.name, "memory/") && c.next.exists {
			c.next.body = a.safeMemoryText(c.next.body, token)
			require(len(c.next.body) <= memoryTopicBytes, 400, "主题笔记已达 64 KiB")
		}
		delta += int64(len(c.next.body) - len(c.old.body))
	}
	a.checkQuota(ctx, t, user, delta)
	store := revisionStore{ctx, t, user, bot}
	for _, c := range m.changes {
		if marker := store.apply(c, firstConfigured(m.source, "upkeep"), firstConfigured(m.evidence, request), m.retract, m.target); marker != "" && !strings.HasPrefix(m.summary, "retracted ") && !strings.HasPrefix(m.summary, "superseded ") {
			m.summary = marker
		}
	}
	if m.retract || m.action == "replace" || m.action == "forget" || m.action == "topic_delete" || strings.HasPrefix(m.summary, "superseded ") {
		// Older unread notices may themselves contain the withdrawn value.
		exec(ctx, t, "UPDATE bot_memory_events SET summary=$3 WHERE user_id=$1 AND bot_id=$2", user, bot, systemMessage(m.lang, "个人记忆已变更"))
		if !strings.HasPrefix(m.summary, "retracted ") && !strings.HasPrefix(m.summary, "superseded ") {
			m.summary = systemMessage(m.lang, "个人记忆已变更")
		}
	}
	orderMemoryChanges(m.changes)
	var applied []memoryChange
	onTransactionRollback(t, func() {
		restore := openMemoryRoot(a.root, user, bot)
		defer restore.Close()
		for n := len(applied) - 1; n >= 0; n-- {
			c := applied[n]
			if err := writeMemoryFile(restore, c.name, c.old); err != nil && !(errors.Is(err, os.ErrNotExist) && !c.old.exists) {
				log.Printf("event=memory_rollback class=write_failed request_id=%s", request)
			}
		}
	})
	for _, c := range m.changes {
		applied = append(applied, c)
		must(writeMemoryFile(root, c.name, c.next))
	}

}

func (a *app) memoryTool(w http.ResponseWriter, r *http.Request, call callContext, tool, token string, i input) {
	if tool == "save_memory" {
		a.saveMemoryTool(w, r, call, token, i)
		return
	}
	ctx, user, bot := r.Context(), call.Actor.UserID, call.Bot
	write := tool == "remember_fact" || tool == "forget_fact" || tool == "demote_fact"
	upkeep := call.Permission == "memory_upkeep" && call.origin() == originMemory && call.Turn != "" &&
		!call.External && !call.IM && !call.Collaboration && !call.Scheduled && call.Project == "" &&
		call.Webhook.ID == "" && call.Webhook.Permission == ""
	var point memorySavePoint
	if write {
		point = call.MemorySaveResult.bind(i)
		require(upkeep && call.UpkeepGuard != nil && a.validMemoryUpkeep(ctx, a.db, call), 403, "仅有效的后台整理轮次可写个人记忆")
		if call.ReceiptSaveOnly {
			require(tool == "remember_fact" && !scheduleBool(i, "replace_topic", false), 403, "设备资料核实轮次仅可补充记忆")
		}
		call.UpkeepGuard.mu.Lock()
		defer call.UpkeepGuard.mu.Unlock()
		var release func()
		ctx, release = a.memoryWrite(ctx, user)
		defer release()
	}
	var result any
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		require(a.botAccess(ctx, t, call.Actor, bot), 403, "派派访问已撤销")
		if upkeep {
			require(a.validMemoryUpkeep(ctx, t, call), 403, "后台整理授权已失效")
		} else {
			require(a.memoryAudience(ctx, t, call) == originOwner, 403, "当前对话不可读取个人记忆")
		}
		root := openMemoryRoot(a.root, user, bot)
		defer root.Close()
		topics := topicDirectory(root, false)
		if topics != nil {
			defer topics.Close()
		}
		var fact, detail, topic, replacement, archive string
		scheduleString(i, "topic", &topic)
		topicUpdate := point.Action == "update" && point.Topic != ""
		if topicUpdate {
			require(tool == "remember_fact" && topic == point.Topic && scheduleBool(i, "replace_topic", false) && strings.TrimSpace(i.str("detail")) != "", 400, "更正专题须用原主题名及 replace_topic=true 提交完整新版，旧版自动归档")
			require(loadMemoryFile(topics, topic+".md", memoryTopicBytes).exists, 409, "当前专题不存在，请先核实")
		}
		if write && topic != "" {
			require(a.safeMemoryText(topic, token) == topic, 400, "主题名不能包含凭据")
		}
		switch tool {
		case "read_memory_index":
			scheduleFields(i, "offset", "content_offset", "query", "scope")
			require(i.str("scope") == "" || i.str("scope") == "hot" || i.str("scope") == "all_current", 400, "invalid scope")
			if i.str("scope") == "all_current" || i["query"] != nil {
				result = (revisionStore{ctx, t, user, bot}).search(root, topics, i.str("query"), memoryOffset(i, "offset"))
				return
			}
			core := loadMemoryFile(root, "MEMORY.md", 0)
			require(core.exists, 409, "核心记忆文件缺失")
			idx := parsePersonalIndex(core.body)
			verifyWithdrawnIndex(ctx, t, user, bot, idx)
			text := []rune(idx.view(false))
			start := min(memoryOffset(i, "content_offset"), len(text))
			end := min(start+32768, len(text))
			page, next := memoryTopics(topics, memoryOffset(i, "offset"))
			index := map[string]any{"path": "MEMORY.md", "content": string(text[start:end]), "topics": page}
			if end < len(text) {
				index["next_content_offset"] = end
			}
			if next != 0 {
				index["next_offset"] = next
			}
			result = index
			return
		case "list_memory_topics":
			scheduleFields(i, "offset")
			page, next := memoryTopics(topics, memoryOffset(i, "offset"))
			directory := map[string]any{"topics": page}
			if next != 0 {
				directory["next_offset"] = next
			}
			result = directory
			return
		case "read_memory_topic":
			scheduleFields(i, "topic", "query", "section_id", "offset")
			topic = memoryName(topic, true)
			require(!reservedMemoryTopic(topic), 404, "归档不参与召回")
			file := loadMemoryFile(topics, topic+".md", memoryTopicBytes)
			require(file.exists, 404, "主题笔记不存在")
			result = memorySections((revisionStore{ctx, t, user, bot}).current(topic, file.body), i)
			return
		}
		defer a.fileLocks.lock(user)()
		core := loadMemoryFile(root, "MEMORY.md", 0)
		require(core.exists, 409, "核心记忆文件缺失")
		guard := call.UpkeepGuard
		idx := parsePersonalIndex(core.body)
		if guard.expectedHash != idx.personalDigest() {
			guard.stale = true
		}
		appendOnly := tool == "remember_fact" && !scheduleBool(i, "replace_topic", false)
		require(!guard.stale || appendOnly, 409, "UPKEEP_MEMORY_CHANGED: 首页已由其他轮次更新，请结束本轮整理")
		m := memoryEdit{lang: userLanguage(ctx, t, user), core: core, idx: idx, topics: topics, date: time.Now().In(userZone(ctx, t, user)).Format("2006-01-02"), safeArchiveText: func(s string) string { return a.safeMemoryText(s, token) }}

		scheduleString(i, "fact", &fact)
		if tool == "remember_fact" {
			scheduleFields(i, "fact", "topic", "detail", "replace_topic")
			if scheduleBool(i, "replace_topic", false) && topic != "" {
				memoryName(topic, false)
				require(!reservedMemoryTopic(topic), 400, "归档卷只读")
				require(len(loadMemoryFile(topics, topic+".md", memoryTopicBytes).body) <= memoryFactChars, 409, "长专题仅允许按版本局部更正")
			}
			scheduleString(i, "detail", &detail)
			if call.ReceiptSaveOnly {
				require(a.receiptSafeText(fact) == fact && a.receiptSafeText(detail) == detail, 400, "设备资料含凭据，请仅保存事实")
			}
			result = m.remember(a.safeMemoryText(fact, token), topic, a.safeMemoryText(detail, token), scheduleBool(i, "replace_topic", false))
		} else if tool == "demote_fact" {
			scheduleFields(i, "fact", "facts", "topic", "keep_pointer")
			var facts []string
			if raw, ok := i["facts"]; ok {
				require(i["fact"] == nil && json.Unmarshal(raw, &facts) == nil, 400, "请提供 fact 或 facts 数组")
			} else {
				facts = []string{fact}
			}
			result = m.demote(facts, topic, scheduleBool(i, "keep_pointer", false))
		} else {
			scheduleFields(i, "fact", "replacement", "topic", "delete_topic", "archive_to")
			scheduleString(i, "replacement", &replacement)
			scheduleString(i, "archive_to", &archive)
			if archive != "" {
				require(a.safeMemoryText(archive, token) == archive, 400, "主题名不能包含凭据")
			}
			result = m.forget(fact, a.safeMemoryText(replacement, token), topic, archive, scheduleBool(i, "delete_topic", false))
		}
		if len(m.changes) == 0 {
			point.finish(ctx, t, "noop", "")
			return
		}
		require(guard.removed+m.retired <= max(1, call.UpkeepBaselineFacts/4), 409, "UPKEEP_REMOVAL_LIMIT: 本轮已达退役上限，请优先降级原文或等下轮整理")
		nextHash := guard.expectedHash
		for _, c := range m.changes {
			if c.name == "MEMORY.md" {
				nextHash = parsePersonalIndex(c.next.body).personalDigest()
			}
		}
		a.publishPersonalEdit(ctx, t, root, user, bot, token, point.SaveID, &m)
		if topicUpdate {
			verifyCurrentTopic(root, point.Topic)
		}
		action, source := "upkeep", firstConfigured(point.SessionID, call.MemorySourceSession)
		if m.action == "topic_update" && nextHash == guard.expectedHash {
			action = "topic_update"
		}
		a.recordMemoryEvent(ctx, t, user, bot, source, action, m.summary)
		summary := textPreview(a.upkeepText(m.summary), 300)
		if containsHan(summary) {
			summary = localized(m.lang, summary, "Memory saved.")
		}
		point.finish(ctx, t, "saved", summary)
		onTransactionCommit(t, func() {
			guard.expectedHash = nextHash
			guard.removed += m.retired
		})
	})
	jsonOut(w, 200, result)
}

// Called under the user lock after all files have been installed.
// Reopen after publication, before the event and saved state commit. A failed
// assertion rolls back every applied file, including the archive volume.
func verifyCurrentTopic(root *os.Root, topic string) {
	dir := topicDirectory(root, false)
	require(dir != nil, 409, "当前专题目录缺失")
	defer dir.Close()
	current := loadMemoryFile(dir, topic+".md", memoryTopicBytes)
	require(current.exists && strings.TrimSpace(current.body) != "", 409, "当前专题内容缺失")
	idx := parsePersonalIndex(loadMemoryFile(root, "MEMORY.md", 0).body)
	for _, n := range idx.personal {
		if hasTopicReference(strings.TrimSpace(idx.lines[n]), topic) {
			return
		}
	}
	fail(409, "当前专题索引缺失")
}

func (a *app) recordMemoryEvent(ctx context.Context, t *sql.Tx, user, bot, source, action, summary string) {
	summary = textPreview(a.upkeepText(summary), 300)
	var eventID int64
	must(t.QueryRowContext(ctx, `INSERT INTO bot_memory_events(user_id,bot_id,source_session_id,action,summary) VALUES($1,$2,nullif($3,''),$4,$5) RETURNING id`, user, bot, source, action, summary).Scan(&eventID))
	transactionVerifiers.Store(t, func() (bool, error) {
		check, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		probe, err := a.db.BeginTx(check, nil)
		if err != nil {
			return false, err
		}
		defer probe.Rollback()
		// Wait for the original writer to release its transaction lock. Use
		// a fresh READ COMMITTED snapshot in the following statement.
		if _, err = probe.ExecContext(check, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", user); err != nil {
			return false, err
		}
		var found bool
		err = probe.QueryRowContext(check, "SELECT EXISTS(SELECT 1 FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 AND id=$3)", user, bot, eventID).Scan(&found)
		return found, err
	})
	// Only the next committed owner reply may consume a notification about
	// other sessions' unseen changes; only a successful foreground turn may.
	exec(ctx, t, `DELETE FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 AND id <= (SELECT id FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 ORDER BY id DESC OFFSET 100 LIMIT 1)`, user, bot)
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('bot.updated',$1,'bot',$2,'{}'),('cloud_storage.updated',$1,'workspace',$1,'{}')`, user, bot)
}

// The owner REST replacement also preserves exact system-authored lines. Old
// clients may omit a protected line when submitting their edited document.
func (a *app) checkedMemoryReplacement(old, next string) string {
	before, after := parsePersonalIndex(old), parsePersonalIndex(next)
	available := map[string]int{}
	for _, n := range before.managed {
		available[before.lines[n]]++
	}
	managed := map[int]bool{}
	for _, n := range after.managed {
		line := after.lines[n]
		require(available[line] > 0, 409, "受管记忆由平台维护")
		available[line]--
		managed[n] = true
	}
	for n, line := range after.lines {
		if !managed[n] {
			after.lines[n] = a.safeMemoryText(line, "")
		}
	}
	// If a client omits or reorders managed rows, restore the original blocks
	// together. Restoring only the missing rows could put them after the end marker.
	same := slices.EqualFunc(before.managed, after.managed, func(i, j int) bool {
		return before.lines[i] == after.lines[j]
	})
	if !same {
		lines := make([]string, 0, len(after.lines)+len(before.managed))
		for n, line := range after.lines {
			if !managed[n] {
				lines = append(lines, line)
			}
		}
		for _, n := range before.managed {
			lines = append(lines, before.lines[n])
		}
		after.lines = lines
	}
	return strings.Join(after.lines, "\n")
}
