package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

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
	hotFactLimit = 2 << 10
	factLimit    = 8192
	entryPattern = `m_[a-f0-9]{6,16}|[a-f0-9]{32}`
)

// The lifetime flock fences other host processes. mu serializes local turns,
// including reads during publication and withdrawal of the assignment.
type primary struct {
	mu           sync.Mutex
	root         *os.Root
	lock         *flock.Flock
	dir          string
	epoch        int64
	file         os.FileInfo
	unsafe       func(string) bool
	zone         *time.Location
	cached       *memoryView
	metaWarnings map[string]time.Time // guarded by Kernel.mu
}

type memoryChange struct {
	At     time.Time `json:"at"`
	Source string    `json:"source"`
}

type metadata struct {
	net     protocol.MemoryChangedPayload
	journal int
	skipped int
	Bot     string                        `json:"bot"`
	Epoch   int64                         `json:"epoch"`
	Last    string                        `json:"last_upkeep_date"`
	Cursor  protocol.UpkeepContextPayload `json:"cursor"`
	Change  *memoryChange                 `json:"memory_change,omitempty"`
	Entries map[string]version            `json:"entries"`
}

type version struct {
	Revision int      `json:"revision"`
	Order    int      `json:"order,omitempty"`
	Locked   bool     `json:"locked,omitempty"`
	Hashes   []string `json:"hashes"`
}

func checksum(body string) string { h := sha256.Sum256([]byte(body)); return hex.EncodeToString(h[:]) }

// Equality of live facts must preserve case, numbers and line structure.
// The older, broader replay fence is not safe for merging (MB/Mb, 10²/102).
var factSpacing = strings.NewReplacer("， ", ",", "，", ",", ", ", ",", "； ", ";", "；", ";", "; ", ";", "。 ", "。", "、 ", "、")

func factKey(body string) string {
	return strings.TrimSuffix(factSpacing.Replace(strings.TrimSpace(body)), "。")
}

func replayText(body string) string {
	return strings.ToLower(strings.Join(strings.Fields(norm.NFKC.String(body)), " "))
}

func legacyFingerprint(body string) string { return checksum(replayText(body)) }
func fingerprint(body string) string       { return checksum(factKey(replayText(body))) }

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
		return nil, errPrimaryLocked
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

func (p *primary) syncSoul(role string) error {
	if role == "" {
		return nil
	}
	if !p.safe(role) {
		return os.ErrPermission
	}
	if !strings.HasSuffix(role, "\n") {
		role += "\n"
	}
	current, e := p.load(soul)
	if e != nil || current == role {
		return e
	}
	return p.atomic(soul, role)
}

func (p *primary) close() { p.mu.Lock(); defer p.mu.Unlock(); p.root.Close(); p.lock.Close() }

// InitializePrimary creates a new primary for an initialization worker. It
// never truncates an existing directory or repairs a missing assignment.
func InitializePrimary(state, service, user, node, bot string, epoch int64, role string) error {
	if !protocol.SafeEvidence(role) || !filepath.IsAbs(state) || user == "" || node == "" {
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
	return p.syncSoul(role)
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
	p.cached = nil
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
	size := 0
	for _, f := range facts {
		s, archived := f.layout(&size)
		if archived {
			archive.WriteString(s)
		} else {
			page.WriteString(s)
		}
	}
	return page.String(), archive.String()
}

// Long details don't consume hot space. Keep short facts newest first, even
// if a small older fact would fit in the gap after the first overflow.
func (f fact) layout(size *int) (string, bool) {
	line := f.line()
	if len(f.body) > hotFactLimit {
		return line, true
	}
	*size += len(line)
	return line, *size > hotLimit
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

func (p *primary) safe(s string) bool {
	return protocol.SafeEvidence(s) && (p.unsafe == nil || !p.unsafe(s))
}

var normalizeLF = strings.NewReplacer("\r\n", "\n", "\r", "\n")

var errPrimaryLocked = errors.New("memory primary locked")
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
	if len(files) > 0 || night != nil {
		if err = p.save(files, m); err != nil {
			return nil, err
		}
	}
	count := m.net.Added + m.net.Edited + m.net.Removed
	log.Printf("event=memory_commit upkeep=%t long_term=%d journal=%d added=%d edited=%d removed=%d skipped=%d", night != nil, count, m.journal, m.net.Added, m.net.Edited, m.net.Removed, m.skipped)
	if count == 0 {
		return nil, nil
	}
	return &m.net, nil
}

// A correction fences older fingerprints against replay. An explicit
// same-entry correction may restore one; upkeep cannot do that.
func (m metadata) retired(deleted, body, restore string) bool {
	// Old withdrawals contain only the original normalization's digest.
	hash, legacy := fingerprint(body), legacyFingerprint(body)
	if strings.Contains(deleted, hash) || strings.Contains(deleted, legacy) {
		return true
	}
	for key, v := range m.Entries {
		// Legacy imports list revisions newest first, native writes append.
		if key != restore && len(v.Hashes) > 1 && (slices.Contains(v.Hashes, hash) || slices.Contains(v.Hashes, legacy)) {
			return true
		}
	}
	return false
}

var note = regexp.MustCompile(`^memory/(?:[\pL\pN_-][\pL\pN_.-]{0,100}|journal/\d{4}-(?:0[1-9]|1[012]))\.md$`)

func memoryPath(name string) bool {
	return name == hot || name == soul || note.MatchString(name) && !strings.EqualFold(path.Base(name), "archive.md")
}
