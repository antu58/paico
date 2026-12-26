package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/runtime/bot-runtime/actions"
	"github.com/gofrs/flock"
	"golang.org/x/text/unicode/norm"
)

const (
	hot          = "MEMORY.md"
	cold         = "memory/archive.md"
	soul         = "SOUL.md"
	stateFile    = ".state.json"
	tomb         = ".tombstones"
	hotLimit     = 32 << 10
	factLimit    = 8192
	entryPattern = `m_[a-f0-9]{6,16}|[a-f0-9]{32}`
)

// The lifetime flock fences other host processes. mu serializes local turns,
// including reads during publication and withdrawal of the assignment.
type primary struct {
	mu     sync.Mutex
	root   *os.Root
	lock   *flock.Flock
	dir    string
	epoch  int64
	file   os.FileInfo
	unsafe func(string) bool
	zone   *time.Location
}

type metadata struct {
	net     protocol.MemoryChangedPayload
	Bot     string                        `json:"bot"`
	Epoch   int64                         `json:"epoch"`
	Last    string                        `json:"last_upkeep_date"`
	Cursor  protocol.UpkeepContextPayload `json:"cursor"`
	Change  *protocol.MemoryChange        `json:"memory_change,omitempty"`
	Entries map[string]version            `json:"entries"`
}

type version struct {
	Revision int      `json:"revision"`
	Locked   bool     `json:"locked,omitempty"`
	Hashes   []string `json:"hashes"`
}

func checksum(body string) string { h := sha256.Sum256([]byte(body)); return hex.EncodeToString(h[:]) }
func fingerprint(body string) string {
	return checksum(strings.ToLower(strings.Join(strings.Fields(norm.NFKC.String(body)), " ")))
}

func openPrimary(root, bot string, epoch int64, prepare bool) (*primary, error) {
	if !workerID.MatchString(bot) || epoch < 1 {
		return nil, os.ErrInvalid
	}
	dir := filepath.Join(root, bot)
	if prepare {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return nil, os.ErrNotExist
	}
	fs, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	p := &primary{dir: dir, epoch: epoch, file: st, root: fs, lock: flock.New(filepath.Join(dir, "writer.lock"))}
	success := false
	defer func() {
		if !success {
			p.close()
		}
	}()
	if info, e := fs.Lstat("writer.lock"); !os.IsNotExist(e) && (e != nil || !info.Mode().IsRegular()) {
		return nil, os.ErrPermission
	}
	if ok, e := p.lock.TryLock(); e != nil || !ok {
		return nil, errors.New("memory primary locked")
	}
	if err = fs.Chmod(".", 0700); err != nil {
		return nil, err
	}
	if err = p.recover(); err != nil {
		return nil, err
	}
	if _, e := fs.Lstat(stateFile); os.IsNotExist(e) {
		if err = p.initialize(bot, prepare); err != nil {
			return nil, err
		}
	}
	if _, err = p.meta(); err != nil || !p.available() {
		return nil, os.ErrInvalid
	}
	if _, e := fs.Lstat("memory.sqlite"); e == nil {
		if _, e = fs.Lstat("memory.sqlite.migrated.bak"); !os.IsNotExist(e) {
			return nil, os.ErrExist
		}
		if err = fs.Rename("memory.sqlite", "memory.sqlite.migrated.bak"); err != nil {
			return nil, err
		}
	}
	if err = p.syncAgents(); err != nil {
		return nil, err
	}
	success = true
	return p, nil
}

func (p *primary) syncAgents() error {
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if body, err := p.load(name); err == nil && body == actions.Agents {
			continue
		}
		if err := p.atomic(name, actions.Agents); err != nil {
			return err
		}
	}
	return nil
}

func (p *primary) initSoul(role string) error {
	if role == "" || !p.safe(role) {
		return nil
	}
	current, e := p.load(soul)
	if e != nil || current != "# 派派\n" {
		return e
	}
	return p.atomic(soul, role+"\n")
}

func (p *primary) close() { p.mu.Lock(); defer p.mu.Unlock(); p.root.Close(); p.lock.Close() }

// InitializePrimary creates a new primary for an initialization worker. It
// never truncates an existing directory or repairs a missing assignment.
func InitializePrimary(state, service, user, node, bot string, epoch int64, role string) error {
	if !safeEvidence(role) || !filepath.IsAbs(state) || user == "" || node == "" {
		return os.ErrInvalid
	}
	store, err := devicesecrets.New(state, service, user, node)
	if err != nil || store.ContainsValue(role) {
		return os.ErrPermission
	}
	root := hostRoot(state, service, user, node)
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	p, err := openPrimary(root, bot, epoch, true)
	if err != nil {
		return err
	}
	defer p.close()
	return p.initSoul(role)
}

// RemovePrimary is for a confirmed deletion, never an absent sync assignment.
// Call after releasing the running kernel's assignment.
func RemovePrimary(state, service, user, node, bot string, epoch int64) error {
	if !filepath.IsAbs(state) || user == "" || node == "" {
		return os.ErrInvalid
	}
	root := hostRoot(state, service, user, node)
	p, err := openPrimary(root, bot, epoch, false)
	if err != nil {
		return err
	}
	defer p.close()
	return os.RemoveAll(p.dir)
}

func (p *primary) available() bool {
	st, e := os.Lstat(p.dir)
	if e != nil || !os.SameFile(st, p.file) {
		return false
	}
	if _, e = p.root.Lstat(".pending"); !os.IsNotExist(e) {
		return false
	}
	for _, name := range []string{"memory", "memory/journal", ".snapshots"} {
		if st, err := p.root.Lstat(name); err != nil || !st.IsDir() {
			return false
		}
	}
	for _, name := range []string{hot, cold, tomb, soul, stateFile} {
		if s, e := p.root.Lstat(name); e != nil || !s.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (p *primary) regular(name string) (*os.File, error) {
	st, e := p.root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	f, e := p.root.Open(name)
	if e != nil {
		return nil, e
	}
	current, e := f.Stat()
	if e != nil || !os.SameFile(st, current) || !singleLink(f, current) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}
func (p *primary) load(name string) (string, error) {
	f, e := p.regular(name)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(f)
	return string(b), e
}

func (p *primary) meta() (m metadata, err error) {
	s, e := p.load(stateFile)
	if e != nil {
		return m, e
	}
	if e = json.Unmarshal([]byte(s), &m); e != nil || m.Entries == nil || m.Epoch != p.epoch || m.Bot != filepath.Base(p.dir) {
		return m, os.ErrInvalid
	}
	return m, nil
}

func (p *primary) atomic(name, body string) error {
	tmp := ".tmp-" + nonce()
	f, err := p.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer p.root.Remove(tmp)
	_, err = f.WriteString(body)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return p.root.Rename(tmp, name)
}

// Only a pending transaction contains bodies. Replay it after interruption
// before serving any file, so a forgotten entry cannot outrun its tombstone.
func (p *primary) recover() error {
	raw, err := p.load(".pending")
	if os.IsNotExist(err) {
		return nil
	}
	var files map[string]string
	if err != nil || json.Unmarshal([]byte(raw), &files) != nil || files[stateFile] == "" {
		return os.ErrInvalid
	}
	return p.publish(files)
}
func (p *primary) publish(files map[string]string) error {
	for name, body := range files {
		if name != tomb && name != stateFile && name != cold && !memoryPath(name) {
			return os.ErrPermission
		}
		if err := p.atomic(name, body); err != nil {
			return err
		}
	}
	return p.root.Remove(".pending")
}
func (p *primary) save(files map[string]string, m metadata) error {
	files[stateFile] = string(marshal(m))
	if err := p.atomic(".pending", string(marshal(files))); err != nil {
		return err
	}
	return p.publish(files)
}

func (p *primary) snapshot(body, deleted string) error {
	items, e := p.root.Open(".snapshots")
	if e != nil {
		return e
	}
	defer items.Close()
	names, e := items.Readdirnames(-1)
	if e != nil {
		return e
	}
	if deleted != "" {
		for _, name := range names {
			path := ".snapshots/" + name
			old, err := p.load(path)
			if err != nil {
				return err
			}
			facts, err := parseFacts(old)
			if err != nil {
				return err
			}
			kept := slices.DeleteFunc(facts, func(f fact) bool { return strings.Contains(deleted, f.id+" ") })
			if len(kept) != len(facts) {
				clean, _ := pages(kept)
				if err = p.atomic(path, clean); err != nil {
					return err
				}
			}
		}
		return nil
	}
	slices.Sort(names)
	for len(names) >= 10 {
		if err := p.root.Remove(".snapshots/" + names[0]); err != nil {
			return err
		}
		names = names[1:]
	}
	return p.atomic(fmt.Sprintf(".snapshots/%019d.md", time.Now().UnixNano()), body)
}

type fact struct{ id, date, body string }

// Indent every continuation, including blank lines and apparent entry headers.
func (f fact) line() string {
	return "- [" + f.id + "] " + f.date + " " + strings.ReplaceAll(f.body, "\n", "\n  ") + "\n"
}

var factPattern = regexp.MustCompile(`^- \[(` + entryPattern + `)\] (\d{4}-\d\d-\d\d) (.+)$`)
var entryID = regexp.MustCompile(`^(` + entryPattern + `)$`)

func factIndex(facts []fact) string {
	var page strings.Builder
	for _, f := range facts {
		f.body, _, _ = strings.Cut(f.body, "\n")
		if r := []rune(f.body); len(r) > 256 {
			f.body = string(r[:256]) + "…"
		}
		page.WriteString(f.line())
	}
	return page.String()
}

func parseFacts(page string) ([]fact, error) {
	var facts []fact
	if page == "" {
		return nil, nil
	}
	if !strings.HasPrefix(page, "- ") {
		return nil, os.ErrInvalid
	}
	for block := range strings.SplitSeq(strings.TrimSuffix(page[2:], "\n"), "\n- ") {
		line, tail, _ := strings.Cut("- "+block, "\n")
		parts := factPattern.FindStringSubmatch(line)
		if parts == nil {
			return nil, os.ErrInvalid
		}
		if _, err := time.Parse(time.DateOnly, parts[2]); err != nil {
			return nil, err
		}
		body := parts[3]
		if tail != "" {
			for continuation := range strings.Lines(tail) {
				if !strings.HasPrefix(continuation, "  ") {
					return nil, os.ErrInvalid
				}
			}
			body += "\n" + strings.ReplaceAll(tail[2:], "\n  ", "\n")
		}
		facts = append(facts, fact{parts[1], parts[2], body})
	}
	return facts, nil
}

func pages(facts []fact) (string, string) {
	var page, archive strings.Builder
	for _, f := range facts {
		s := f.line()
		if archive.Len() != 0 || page.Len()+len(s) > hotLimit {
			archive.WriteString(s)
		} else {
			page.WriteString(s)
		}
	}
	return page.String(), archive.String()
}

func (p *primary) read(entry string) (out protocol.MemoryResultPayload, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.available() {
		return out, os.ErrNotExist
	}
	m, err := p.meta()
	if err != nil {
		return out, err
	}
	out.MemoryChange = m.Change
	out.LastUpkeepDate = m.Last
	for _, name := range []string{hot, cold} {
		body, e := p.load(name)
		if e != nil {
			return out, e
		}
		facts, e := parseFacts(body)
		if e != nil {
			return out, e
		}
		if entry == "" {
			body = factIndex(facts)
			out.Content = &body
			out.ContentHash = checksum(body)
			return out, nil
		}
		for _, f := range facts {
			if f.id == entry {
				v := m.Entries[entry]
				out.Entries = []protocol.MemoryEntry{{EntryID: entry, Body: f.body, Revision: int64(max(1, v.Revision)), OwnerLocked: v.Locked}}
				return out, nil
			}
		}
	}
	out.Code = protocol.CodeMemoryEntryNotFound
	return out, nil
}

type Change struct {
	Entry, Body, Hash, Evidence string
	Revision                    int
	Forget, Locked, Journal     bool
}
type checkpoint struct {
	day  string
	next json.RawMessage
}

var credential = regexp.MustCompile(`(?i)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----|\b(?:sk-|github_pat_|gh[pousr]_|AIza|xox[baprs]-)[a-z0-9_.-]{8,}|\bbearer\s+[a-z0-9._~+/=-]{12,}|(?:token|secret|api[_-]?key|password|密钥|密码)\s*["']?\s*[:=：]\s*["']?[a-z0-9_.~+/=-]{16,}|\[redacted\]|~/\.ssh/|/user-cli-homes/|/secrets/`)

func safeEvidence(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !credential.MatchString(s)
}
func (p *primary) safe(s string) bool { return safeEvidence(s) && (p.unsafe == nil || !p.unsafe(s)) }

var normalizeLF = strings.NewReplacer("\r\n", "\n", "\r", "\n")

var errConflict = errors.New("memory changed; read again before editing")
var errForgotten = errors.New("forgotten memory")

func (p *primary) commit(ctx context.Context, operation string, changes []Change, night *checkpoint) (*protocol.MemoryChangedPayload, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, m, err := p.plan(operation, changes, night)
	if err != nil {
		return nil, err
	}
	if _, ok := files[hot]; ok || files[tomb] != "" {
		before, e := p.load(hot)
		if e != nil {
			return nil, e
		}
		if e = p.snapshot(before, files[tomb]); e != nil {
			return nil, e
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		if night == nil {
			return nil, nil
		}
		return nil, p.save(files, m)
	}
	if err = p.save(files, m); err != nil {
		return nil, err
	}
	return &m.net, nil
}

func (p *primary) plan(op string, changes []Change, night *checkpoint) (map[string]string, metadata, error) {
	m, err := p.meta()
	if err != nil {
		return nil, m, err
	}
	if !p.available() {
		return nil, m, os.ErrNotExist
	}
	now := time.Now()
	if p.zone != nil {
		now = now.In(p.zone)
	}
	day, source := now.Format(time.DateOnly), "chat"
	if night != nil {
		if night.day <= m.Last || json.Unmarshal(night.next, &m.Cursor) != nil {
			return nil, m, errConflict
		}
		day, source, m.Last = night.day, "upkeep", night.day
	}
	page, err := p.load(hot)
	if err != nil {
		return nil, m, err
	}
	archive, err := p.load(cold)
	if err != nil {
		return nil, m, err
	}
	deleted, err := p.load(tomb)
	if err != nil {
		return nil, m, err
	}
	facts, err := parseFacts(page + archive)
	if err != nil {
		return nil, m, err
	}
	files := map[string]string{}
	before := map[string]string{}
	for _, f := range facts {
		if _, ok := before[f.id]; ok {
			return nil, m, os.ErrInvalid
		}
		before[f.id] = f.body
		v := m.Entries[f.id]
		if v.Revision == 0 {
			v.Revision = 1
			v.Hashes = []string{fingerprint(f.body)}
			m.Entries[f.id] = v
		}
	}
	for i, c := range changes {
		if !workerID.MatchString(c.Evidence) {
			return nil, m, memoryDenied("missing active memory evidence")
		}
		if !c.Forget {
			c.Body = strings.TrimSpace(normalizeLF.Replace(c.Body))
			switch {
			case c.Body == "" || !utf8.ValidString(c.Body) || strings.ContainsRune(c.Body, 0):
				return nil, m, invalidMemory("fact or replacement must be non-empty UTF-8 text without NUL")
			case len(c.Body) > factLimit:
				return nil, m, invalidMemory(fmt.Sprintf("fact or replacement exceeds %d UTF-8 bytes", factLimit))
			case !p.safe(c.Body):
				return nil, m, errSensitiveMemory
			}
		}
		if c.Journal {
			if night == nil || c.Locked || !strings.HasPrefix(c.Body, day[:7]) || strings.Contains(c.Body, "\n") {
				return nil, m, invalidMemory("journal requires upkeep, an unlocked single line and the current month")
			}
			name := "memory/journal/" + day[:7] + ".md"
			body, ok := files[name]
			if !ok {
				body, err = p.load(name)
				if err != nil && !os.IsNotExist(err) {
					return nil, m, err
				}
			}
			parts := strings.SplitN(c.Body, " | ", 3)
			if _, err := time.Parse(time.DateOnly, parts[0]); err != nil || len(parts) != 3 || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
				return nil, m, invalidMemory("journal requires YYYY-MM-DD | event | outcome")
			}
			if len(body)+len(c.Body) >= 128<<10 {
				return nil, m, memoryDenied("monthly journal exceeds 128 KiB")
			}
			if h := fingerprint(parts[2]); strings.Contains(deleted, h) || m.superseded(h, "") {
				return nil, m, errForgotten
			}
			if !strings.Contains(body, c.Body+"\n") {
				files[name] = body + c.Body + "\n"
			}
			continue
		}
		if c.Entry == "" {
			if c.Revision != 0 || c.Forget {
				return nil, m, os.ErrInvalid
			}
			c.Entry = "m_" + checksum(fmt.Sprintf("%s:%d", op, i))[:12]
			h := fingerprint(c.Body)
			if slices.ContainsFunc(facts, func(f fact) bool { return f.id == c.Entry || fingerprint(f.body) == h }) {
				continue
			}
		} else {
			v := m.Entries[c.Entry]
			idx := slices.IndexFunc(facts, func(f fact) bool { return f.id == c.Entry })
			if idx < 0 || c.Revision < 1 || v.Revision != c.Revision || c.Hash != "" && c.Hash != checksum(facts[idx].line()) {
				return nil, m, errConflict
			}
			if !c.Forget && facts[idx].body == c.Body {
				continue
			}
			if c.Forget {
				if night != nil {
					return nil, m, memoryDenied("upkeep cannot withdraw facts")
				}
				for _, h := range append(v.Hashes, fingerprint(facts[idx].body)) {
					if !strings.Contains(deleted, h) {
						deleted += c.Entry + " " + h + "\n"
					}
				}
				files[tomb] = deleted
				delete(m.Entries, c.Entry)
			}
			facts = slices.Delete(facts, idx, idx+1)
			if c.Forget {
				continue
			}
		}
		if night != nil && c.Locked {
			return nil, m, memoryDenied("upkeep cannot lock facts")
		}
		f := fact{c.Entry, day, c.Body}
		if err = remember(m, f, deleted, night); err != nil {
			return nil, m, err
		}
		if c.Locked {
			v := m.Entries[c.Entry]
			v.Locked = true
			m.Entries[c.Entry] = v
		}
		facts = append([]fact{f}, facts...)
	}
	for _, f := range facts {
		if prior, ok := before[f.id]; !ok {
			m.net.Added++
		} else if prior != f.body {
			m.net.Edited++
		}
		delete(before, f.id)
	}
	m.net.Removed = len(before)
	if night == nil && len(files) == 0 && m.net == (protocol.MemoryChangedPayload{}) {
		return files, m, nil
	}
	current, rest := pages(facts)
	if current != page {
		files[hot] = current
	}
	if rest != archive {
		files[cold] = rest
	}
	if len(files) > 0 {
		m.Change = &protocol.MemoryChange{At: time.Now().UTC(), Source: source}
	}
	return files, m, nil
}

// A correction fences older fingerprints against replay. An explicit
// same-entry correction may restore one; upkeep cannot do that.
func (m metadata) superseded(hash, restore string) bool {
	for key, v := range m.Entries {
		// Legacy imports list revisions newest first, native writes append.
		if key != restore && len(v.Hashes) > 1 && slices.Contains(v.Hashes, hash) {
			return true
		}
	}
	return false
}

func remember(m metadata, f fact, deleted string, night *checkpoint) error {
	v := m.Entries[f.id]
	if night != nil && v.Locked {
		return memoryDenied("upkeep cannot change locked facts")
	}
	h := fingerprint(f.body)
	restore := ""
	if night == nil {
		restore = f.id
	}
	if strings.Contains(deleted, f.id+" ") || strings.Contains(deleted, h) || m.superseded(h, restore) {
		return errForgotten
	}
	v.Revision++
	v.Hashes = append(v.Hashes, h)
	m.Entries[f.id] = v
	return nil
}

var note = regexp.MustCompile(`^memory/(?:[\pL\pN_-][\pL\pN_.-]{0,100}|journal/\d{4}-(?:0[1-9]|1[012]))\.md$`)

func memoryPath(name string) bool {
	return name == hot || name == soul || note.MatchString(name) && !strings.EqualFold(path.Base(name), "archive.md")
}
