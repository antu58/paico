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
	"github.com/gofrs/flock"
	"golang.org/x/text/unicode/norm"
)

const (
	hot       = "MEMORY.md"
	cold      = "memory/archive.md"
	soul      = "SOUL.md"
	stateFile = ".state.json"
	tomb      = ".tombstones"
	hotLimit  = 32 << 10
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
	success = true
	return p, nil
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

func (f fact) line() string { return "- [" + f.id + "] " + f.date + " " + f.body + "\n" }

var factPattern = regexp.MustCompile(`^- \[(m_[a-f0-9]{6,16}|[a-f0-9]{32})\] (\d{4}-\d\d-\d\d) (.+)$`)

func parseFacts(page string) ([]fact, error) {
	var facts []fact
	for line := range strings.Lines(page) {
		parts := factPattern.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if parts == nil {
			return nil, os.ErrInvalid
		}
		if _, err := time.Parse(time.DateOnly, parts[2]); err != nil {
			return nil, err
		}
		facts = append(facts, fact{parts[1], parts[2], parts[3]})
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
	Entry    string `json:"entry_id"`
	Body     string `json:"body"`
	Revision int    `json:"revision"`
	Forget   bool   `json:"forget"`
	Locked   bool   `json:"owner_locked"`
	Evidence string `json:"-"`
	Path     string `json:"path"`
	Hash     string `json:"hash"`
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

var errConflict = errors.New("memory changed; read again before editing")
var errGuard = errors.New("bulk removal refused; use incremental edits or explicit forget")
var errForgotten = errors.New("forgotten memory")

func (p *primary) commit(ctx context.Context, operation string, changes []Change, night *checkpoint) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	files, m, err := p.plan(operation, changes, night)
	if err != nil {
		return false, err
	}
	changed := len(files) > 0
	if !changed && night == nil {
		return false, nil
	}
	if _, ok := files[hot]; ok || files[tomb] != "" {
		before, e := p.load(hot)
		if e != nil {
			return false, e
		}
		if e = p.snapshot(before, files[tomb]); e != nil {
			return false, e
		}
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if err = p.save(files, m); err != nil {
		return false, err
	}
	return changed, nil
}

func (p *primary) plan(op string, changes []Change, night *checkpoint) (map[string]string, metadata, error) {
	m, err := p.meta()
	if err != nil || !p.available() {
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
	seen := map[string]bool{}
	for _, f := range facts {
		if seen[f.id] {
			return nil, m, os.ErrInvalid
		}
		seen[f.id] = true
		v := m.Entries[f.id]
		if v.Revision == 0 {
			v.Revision = 1
			v.Hashes = []string{fingerprint(f.body)}
			m.Entries[f.id] = v
		}
	}
	for i, c := range changes {
		if !workerID.MatchString(c.Evidence) || !p.safe(c.Body) {
			return nil, m, os.ErrPermission
		}
		if c.Path != "" {
			if !memoryPath(c.Path) || len(c.Body) > 128<<10 {
				return nil, m, os.ErrPermission
			}
			before, ok := files[c.Path]
			if !ok {
				before, err = p.load(c.Path)
				if err != nil && !os.IsNotExist(err) {
					return nil, m, err
				}
			}
			if checksum(before) != c.Hash {
				return nil, m, errConflict
			}
			if c.Path != hot {
				if err = validateFile(c, deleted, night, before); err != nil {
					return nil, m, err
				}
				if c.Body != before {
					files[c.Path] = c.Body
				}
				continue
			}
			// File edits may add or change lines. Omitted facts are archived, never forgotten.
			updated, e := parseFacts(c.Body)
			if e != nil {
				return nil, m, e
			}
			original, _ := parseFacts(page)
			if i != 0 {
				return nil, m, errConflict
			}
			prior := map[string]fact{}
			for _, f := range original {
				prior[f.id] = f
			}
			ids := map[string]bool{}
			removed := len(original)
			for _, f := range updated {
				if ids[f.id] || seen[f.id] && prior[f.id].id == "" || len(f.body) > 2048 {
					return nil, m, os.ErrInvalid
				}
				ids[f.id] = true
				if old := prior[f.id]; old == f {
					removed--
					continue
				}
				if err = remember(m, f, deleted, night); err != nil {
					return nil, m, err
				}
			}
			if removed > 0 && (len(updated) == 0 || removed == len(original) && len(original) > 1 || removed >= 3 && removed*2 >= len(original)) {
				return nil, m, errGuard
			}
			for _, f := range original {
				if !ids[f.id] {
					updated = append(updated, f)
				}
			}
			facts = append(updated, facts[len(original):]...)
			continue
		}
		if !c.Forget && (strings.TrimSpace(c.Body) == "" || len(c.Body) > 2048 || strings.ContainsAny(c.Body, "\r\n")) {
			return nil, m, os.ErrInvalid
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
			if c.Forget {
				if night != nil {
					return nil, m, os.ErrPermission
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
			return nil, m, os.ErrPermission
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

func remember(m metadata, f fact, deleted string, night *checkpoint) error {
	v := m.Entries[f.id]
	if night != nil && v.Locked {
		return os.ErrPermission
	}
	h := fingerprint(f.body)
	if strings.Contains(deleted, f.id+" ") || strings.Contains(deleted, h) {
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
