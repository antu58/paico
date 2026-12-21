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
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	memoryHotFactLimit  = 150
	memoryFactChars     = 4000
	memoryHotIndexBytes = 24 << 10
)

var memoryDate = regexp.MustCompile(`^- [0-9]{4}-[0-9]{2}-[0-9]{2}\s+`)

func skippedLocation(s string) bool {
	return strings.HasPrefix(s, "暂不关联的项目位置：") || strings.HasPrefix(s, "Unlinked project location: ")
}

// Memory accepts ordinary engineering language and paths verbatim. It is
// separate from the external connector/search presentation scrubbers.
func (a *app) safeMemoryText(s, token string) string {
	a.checkMemoryContent(s, token)
	require(!strings.Contains(s, "<!-- skiff:"), 400, "记忆不能包含平台标记")
	return a.memoryRuntimeText(s, token)
}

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

// Strip one legacy display prefix, never a leading date in the fact itself.
var memoryPrefix = regexp.MustCompile(`^(?:(?:- )?## [0-9]{4}-[0-9]{2}-[0-9]{2}(?: |$)|(?:[-*] )?#{1,6} |[-*] (?:[0-9]{4}-[0-9]{2}-[0-9]{2} )?)`)
var memoryProjection = regexp.MustCompile(`(?m)(?i:\((?:详见|see) memory/[-_a-z0-9]+\.md\))| \[id=[0-9a-f]{32}\][ \t\r]*$`)

func factText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return memoryPrefix.ReplaceAllString(s, "")
}

func (a *app) memoryNote(s, token string) string {
	s = a.memoryText(strings.TrimSpace(s), token)
	checkMemorySize(s, "")
	return s
}

func checkMemorySize(s, prior string) {
	require(utf8.RuneCountInString(s) <= max(memoryFactChars, utf8.RuneCountInString(prior)) && len(s) <= max(16<<10, len(prior)), 400, "事实须为 1 至 4000 个字符，超限旧文仅可等长或缩短")
}

func (a *app) memoryText(s, token string) string {
	s = a.safeMemoryText(s, token)
	require(factText(s) != "" && !memoryProjection.MatchString(s), 400, "请使用事实原文")
	require(!skippedLocation(factText(memoryLine(s))), 400, "跳过的项目位置由平台维护")
	return s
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
		protected := inBlock || strings.Contains(v, "<!-- skiff:") || (memoryDate.MatchString(v) && skippedLocation(factText(v)))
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
func verifyMemoryDirectory(dir *os.Root, expected os.FileInfo) {
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		dir.Close()
		fail(409, "记忆目录已变更")
	}
}

type memoryFile struct {
	body   string
	exists bool
}

func loadMemoryFile(root *os.Root) memoryFile {
	const name = "MEMORY.md"
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return memoryFile{}
	}
	must(err)
	require(info.Mode().IsRegular(), 400, "记忆文件类型或大小无效")
	f, err := root.Open(name)
	must(err)
	defer f.Close()
	current, err := f.Stat()
	must(err)
	require(os.SameFile(info, current) && current.Sys().(*syscall.Stat_t).Nlink == 1, 409, "记忆文件已变更")
	b, err := io.ReadAll(f)
	must(err)
	return memoryFile{string(b), true}
}

func memoryOffset(i input, key string) int {
	n := 0
	if raw, ok := i[key]; ok {
		require(string(raw) != "null" && json.Unmarshal(raw, &n) == nil && n >= 0, 400, "invalid memory offset")
	}
	return n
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

func (a *app) publishPage(ctx context.Context, t *sql.Tx, root *os.Root, user, bot, session, action, source string, old memoryFile, body string) {
	if old.body != body {
		a.checkMemoryContent(body, "")
		a.checkSourceText(ctx, t, user, body)
		a.checkQuota(ctx, t, user, int64(len(body)-len(old.body)))
		onTransactionRollback(t, func() {
			defer a.fileLocks.lock(user)()
			restore := openMemoryRoot(a.root, user, bot)
			defer restore.Close()
			if err := writeMemoryFile(restore, "MEMORY.md", old); err != nil {
				log.Print("member memory restore failed")
			}
		})
		must(writeMemoryFile(root, "MEMORY.md", memoryFile{body, true}))
	}
	change := memoryRanges(parsePersonalIndex(old.body).hotView(), parsePersonalIndex(body).hotView())
	change.Source = source
	a.recordMemoryEvent(ctx, t, user, bot, session, action, &change)
}

// Only Core can add managed preferences. They are not personal entries.
func (a *app) editPreference(ctx context.Context, t *sql.Tx, user, bot, session, source string, edit func(string) string) {
	defer a.fileLocks.lock(user)()
	root := openMemoryRoot(a.root, user, bot)
	defer root.Close()
	old := loadMemoryFile(root)
	require(old.exists, 409, "核心记忆不存在")
	if next := edit(old.body); next != old.body {
		store := revisionStore{ctx, t, user, bot, a}
		store.ensure(parsePersonalIndex(old.body))
		page, _ := store.page(parsePersonalIndex(next))
		a.publishPage(ctx, t, root, user, bot, session, "remember", source, old, page)
	}
}

func (a *app) rememberSkippedProjectLocation(ctx context.Context, t *sql.Tx, user, bot, session, note string) {
	entry := localized(userLanguage(ctx, t, user), "暂不关联的项目位置：", "Unlinked project location: ") + memoryQuoted(strings.TrimSpace(a.memoryRuntimeText(note, "")))
	a.editPreference(ctx, t, user, bot, session, "project", func(body string) string {
		idx := parsePersonalIndex(body)
		for _, n := range idx.managed {
			if strings.HasSuffix(idx.lines[n], " "+entry) {
				return body
			}
		}
		at := 0
		if strings.HasPrefix(idx.lines[0], "#") {
			at = 1
		}
		line := "- " + time.Now().In(userZone(ctx, t, user)).Format("2006-01-02") + " " + entry
		return strings.Join(slices.Insert(idx.lines, at, line), "\n")
	})
}

func isMemoryTool(tool string) bool {
	switch tool {
	case "save_memory", "remember_fact", "forget_fact", "read_memory_index":
		return true
	}
	return false
}

// Revalidate provenance under the same account lock as the file publication.
func (a *app) saveMemory(ctx context.Context, call callContext, token string, i input) map[string]any {
	user, bot := call.Actor.UserID, call.Bot
	var point memorySavePoint
	ctx, release := a.memoryWrite(ctx, user)
	// Release the storage lease before the best-effort live broadcast.
	release = sync.OnceFunc(release)
	defer release()
	var status, summary string
	count := 0
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		var ok bool
		point, ok = ownerMemoryEvidence(ctx, t, call)
		require(ok, 403, "仅主人可信工作流可提交个人记忆")
		point.SessionID, point.TurnID, point.Action = call.Session, call.Turn, "remember"

		scheduleFields(i, "action", "note", "entry_id", "expected_revision")
		scheduleString(i, "action", &point.Action)
		scheduleString(i, "entry_id", &point.Entry)
		if rev := i["expected_revision"]; rev != nil {
			require(point.Entry != "" && json.Unmarshal(rev, &point.Revision) == nil && point.Revision > 0, 400, "无效的记忆版本")
		}
		require(i["entry_id"] == nil || point.Entry != "", 400, "empty memory target")
		require(point.Action == "remember" && point.Entry == "" || point.Action == "update" && point.Revision > 0 || point.Action == "forget", 400, "无效的记忆操作")
		if point.Action == "forget" && point.Entry != "" {
			require(i["note"] == nil, 400, "forget by id or text")
		} else {
			point.Note = a.memoryText(i.raw("note"), token)
			if point.Action != "update" {
				point.Note = strings.TrimSpace(point.Note)
			}
			if point.Action == "remember" {
				checkMemorySize(point.Note, "")
			}
			a.checkSourceText(ctx, t, user, point.Note)
		}
		if point.WorkerReceipt {
			require(point.Action == "remember", 403, "设备回执只能追加事实")
		}
		store := revisionStore{ctx, t, user, bot, a}
		if call.sourceGuard.deferCopy(store, &point, i) {
			status = "pending"
			return
		}
		fresh := persistMemorySave(ctx, t, user, bot, &point)
		status, summary = "noop", "记忆已存在，无需重复保存"
		if point.WorkerReceipt && point.WorkerStatus != "succeeded" {
			exec(ctx, t, "UPDATE bot_memory_save_requests SET status='insufficient_evidence' WHERE id=$1", point.SaveID)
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
		core := loadMemoryFile(root)
		require(core.exists, 409, "核心记忆文件缺失")
		idx := parsePersonalIndex(core.body)
		store.ensure(idx)
		source := "owner_dialog"
		if point.directOwner && lockInstruction.MatchString(strings.TrimSpace(point.OwnerExcerpt)) && point.Note != "" && strings.Contains(point.OwnerExcerpt, point.Note) {
			source = "owner_pinned"
		} else if call.pass().mode == "continuation" {
			source = "device_receipt"
		}
		changed, matched := store.change(&point, point.Note, source)
		if changed {
			status = "saved"
			summary = map[string]string{"remember": "已保存长期记忆", "update": "已更新长期记忆", "forget": "已移除长期记忆"}[point.Action]
			action := point.Action
			if action == "update" {
				action = "replace"
			}
			page, _ := store.page(idx)
			a.publishPage(ctx, t, root, user, bot, call.Session, action, "chat", core, page)
			count = 1
		} else if point.Action == "forget" {
			summary = "未找到唯一匹配的旧事实"
			if matched > 1 {
				status, summary = "rejected", "匹配不唯一，请指定 id 和 rev"
			}
		}
		auditStatus := status
		if status == "rejected" {
			auditStatus = "insufficient_evidence"
		}
		summary = systemMessage(userLanguage(ctx, t, user), summary)
		exec(ctx, t, "UPDATE bot_memory_save_requests SET status=$2,result_summary=$3,result_entry_id=$4,result_revision=$5,updated_at=clock_timestamp() WHERE id=$1", point.SaveID, auditStatus, summary, point.resultID, point.resultRev)
	})
	release()
	if status == "pending" {
		return map[string]any{"queued": true, "saved": false, "status": "pending"}
	}
	a.publishMemorySaveStatus(context.WithoutCancel(ctx), memorySaveKey{user, bot}, call.Session, point.Action, status, count, summary)
	out := map[string]any{"queued": false, "async": false, "saved": status == "saved", "save_id": point.SaveID, "status": status, "summary": summary, "count": count}
	if point.resultID != "" {
		out["id"], out["rev"] = point.resultID, point.resultRev
	}
	if status == "rejected" {
		out["reason"] = "insufficient_evidence"
	}
	return out
}

func (a *app) memoryTool(w http.ResponseWriter, r *http.Request, call callContext, tool, token string, i input) {
	if tool == "save_memory" {
		jsonOut(w, 200, a.saveMemory(r.Context(), call, token, i))
		return
	}
	ctx, user, bot := r.Context(), call.Actor.UserID, call.Bot
	write := tool == "remember_fact" || tool == "forget_fact"
	pass := call.pass()
	if pass.upkeep && call.UpkeepGuard != nil {
		call.UpkeepGuard.mu.Lock()
		defer call.UpkeepGuard.mu.Unlock()
	}
	if write {
		require(pass.upkeep && call.UpkeepGuard != nil, 403, "仅有效的后台整理轮次可写个人记忆")
		var release func()
		ctx, release = a.memoryWrite(ctx, user)
		defer release()
	}
	var result any
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		require(a.botAccess(ctx, t, call.Actor, bot), 403, "派派访问已撤销")
		if pass.upkeep {
			require(a.validMemoryUpkeep(ctx, t, call), 403, "后台整理授权已失效")
		} else {
			require(pass.audience == originOwner, 403, "当前对话不可读取个人记忆")
			if pass.mode == "none" {
				require(a.owner(ctx, t, call.Actor), 403, "owner required")
			} else {
				requireWorkspaceTurn(ctx, t, call)
			}
		}
		root := openMemoryRoot(a.root, user, bot)
		defer root.Close()

		core := loadMemoryFile(root)
		require(core.exists, 409, "核心记忆文件缺失")
		store := revisionStore{ctx, t, user, bot, a}
		idx := parsePersonalIndex(core.body)
		store.ensure(idx)
		if !write {
			store.verify(idx)
			index := store.search(i, token)
			if pass.workspace && i["id"] == nil && i["query"] == nil && memoryOffset(i, "offset") == 0 {
				index["projects"] = a.projectNotes(ctx, t, user, bot)
			}
			result = index
			return
		}
		defer a.fileLocks.lock(user)()
		guard := call.UpkeepGuard
		require(guard.expectedHash == idx.personalDigest() && guard.version == store.version(), 409, "UPKEEP_MEMORY_CHANGED: 记忆已由其他轮次更新")
		p := memorySavePoint{SourceMessageID: call.Turn, Action: "remember"}
		fact := a.memoryText(strings.TrimSpace(i.raw("fact")), token)
		if tool == "remember_fact" {
			scheduleFields(i, "fact")
			checkMemorySize(fact, "")
			p.Note = fact
		} else {
			scheduleFields(i, "fact", "replacement")
			p.Action = "forget"
			if i["replacement"] != nil {
				p.Action = "update"
				p.Note = a.memoryNote(i.raw("replacement"), token)
			}
			for _, n := range idx.managed {
				require(!strings.Contains(idx.lines[n], fact), 403, "该记录由平台维护")
			}
		}
		a.checkSourceText(ctx, t, user, fact, p.Note)
		changed, matched := store.change(&p, fact, "upkeep")
		result = map[string]any{"matched": matched, "changed": changed, "deduplicated": !changed && p.Action == "remember"}
		if !changed {
			return
		}
		retired := guard.removed
		if p.Action == "forget" {
			retired++
			require(retired <= max(1, call.UpkeepBaselineFacts/4), 409, "UPKEEP_REMOVAL_LIMIT: 本轮已达退役上限")
		}
		page, _ := store.page(idx)
		a.publishPage(ctx, t, root, user, bot, "", "upkeep", "upkeep", core, page)
		version := store.version()
		onTransactionCommit(t, func() {
			switch p.Action {
			case "remember":
				guard.added++
			case "update":
				guard.updated++
			}
			guard.version, guard.removed, guard.expectedHash = version, retired, parsePersonalIndex(page).personalDigest()
		})
	})
	jsonOut(w, 200, result)
}

func (a *app) recordMemoryEvent(ctx context.Context, t *sql.Tx, user, bot, source, action string, refs *memoryRange) {
	var ranges any
	if refs != nil {
		ranges = string(mustJSON(refs))
	}
	var eventID int64
	must(t.QueryRowContext(ctx, `INSERT INTO bot_memory_events(user_id,bot_id,source_session_id,action,change_refs) VALUES($1,$2,nullif($3,''),$4,$5) RETURNING id`, user, bot, source, action, ranges).Scan(&eventID))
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
	// Keep anchors per Pai; event IDs are global and need not be consecutive.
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
