package host

import (
	"os"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// A view belongs to one locked primary. Only committed files can populate it.
// Keep a bounded index even when a large archive can't stay resident.
type memoryView struct {
	base                   memoryFiles
	meta                   metadata
	facts                  []fact
	hotCount               int
	page, archive, deleted string
	index                  memoryIndex
}

type memoryFiles map[string]os.FileInfo

func (p *primary) memoryFiles() (memoryFiles, error) {
	files := memoryFiles{}
	for _, name := range []string{stateFile, hot, cold, tomb} {
		st, err := p.root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, os.ErrPermission
		}
		files[name] = st
	}
	return files, nil
}

func (files memoryFiles) current(p *primary) bool {
	for name, old := range files {
		f, err := p.regular(name)
		if err != nil {
			return false
		}
		st, err := f.Stat()
		if f.Close() != nil || err != nil || !os.SameFile(st, old) || old.Size() != st.Size() || !old.ModTime().Equal(st.ModTime()) {
			return false
		}
	}
	return true
}

func (p *primary) view(full bool) (*memoryView, error) {
	if v := p.cached; v != nil && (!full || v.meta.Entries != nil) && v.base.current(p) {
		return v, nil
	}
	v, err := p.loadView()
	if err != nil {
		return nil, err
	}
	v.page, v.archive = "", ""
	base, m := v.base, v.meta
	v.index = factIndex(v.facts, m.Entries, hotLimit)
	if base[hot].Size()+base[cold].Size()+base[stateFile].Size()+base[tomb].Size() > 16<<20 {
		p.cached = &memoryView{base: base, meta: metadata{Change: m.Change, Last: m.Last}, index: v.index}
	} else {
		p.cached = v
	}
	return v, nil
}

// The same reader supplies both the read-only projection and a new draft.
// Never let a partially replaced page bring a withdrawn entry back to life.
func (p *primary) loadView() (*memoryView, error) {
	base, err := p.memoryFiles()
	if err != nil {
		return nil, err
	}
	m, err := p.meta()
	if err != nil {
		return nil, err
	}
	v := &memoryView{base: base, meta: m}
	if v.page, err = p.load(hot); err != nil {
		return nil, err
	}
	if v.archive, err = p.load(cold); err != nil {
		return nil, err
	}
	if v.deleted, err = p.load(tomb); err != nil {
		return nil, err
	}
	hotFacts, err := parseFacts(v.page)
	if err != nil {
		return nil, err
	}
	coldFacts, err := parseFacts(v.archive)
	if err != nil {
		return nil, err
	}
	v.hotCount = len(hotFacts)
	v.facts = append(hotFacts, coldFacts...)
	seen := make(map[string]bool, len(v.facts))
	for line := range strings.Lines(v.deleted) {
		id, _, _ := strings.Cut(line, " ")
		seen[id] = true
	}
	for _, f := range v.facts {
		if seen[f.id] {
			return nil, errConflict
		}
		seen[f.id] = true
	}
	if !base.current(p) {
		return nil, errConflict
	}
	return v, nil
}

type memoryIndex struct {
	text    string
	invalid bool
	hashes  map[string]string
	private []string
}

// Credential values may rotate while the files remain unchanged.
func (index memoryIndex) safe(p *primary) bool {
	return !index.invalid && (p.unsafe == nil || !p.unsafe(index.text))
}

// Reserve space for owner-locked facts first. Emit in the same newest-first
// order as the originals. New facts can still precede an unchanged base.
func factIndex(facts []fact, entries map[string]version, limit int) memoryIndex {
	index := memoryIndex{hashes: map[string]string{}}
	lines := map[int]string{}
	for _, locked := range []bool{true, false} {
		for i, f := range facts {
			if entries[f.id].Locked != locked {
				continue
			}
			head, _, _ := strings.Cut(f.body, "\n")
			if r := []rune(head); len(r) > 256 {
				head = string(r[:256]) + "…"
			}
			line := fact{f.id, f.date, head}.line()
			if len(line) > limit {
				break
			}
			limit -= len(line)
			lines[i] = line
			index.hashes[f.id] = checksum(f.line())
			for s := range strings.Lines(f.body) {
				if s = strings.TrimSpace(s); s != "" {
					index.private = append(index.private, s)
				}
			}
			if head != f.body && strings.HasSuffix(head, "…") {
				index.private = append(index.private, head)
			}
		}
	}
	var page strings.Builder
	for i := range facts {
		page.WriteString(lines[i])
	}
	index.text = page.String()
	index.invalid = !protocol.SafeEvidence(index.text)
	return index
}

func (p *primary) read(entry string) (out protocol.MemoryResultPayload, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.available() {
		return out, os.ErrNotExist
	}
	v, err := p.view(entry != "")
	if err != nil {
		return out, err
	}
	out.MemoryChange = v.meta.Change
	out.LastUpkeepDate = v.meta.Last
	if entry == "" {
		text := v.index.text
		if !v.index.safe(p) {
			return out, errSensitiveMemory
		}
		out.Content = &text
		out.ContentHash = checksum(text)
		return out, nil
	}
	for _, f := range v.facts {
		if f.id != entry {
			continue
		}
		if !p.safe(f.body) {
			return out, errSensitiveMemory
		}
		version := v.meta.Entries[entry]
		out.Entries = []protocol.MemoryEntry{{EntryID: entry, Body: f.body, Revision: int64(max(1, version.Revision)), OwnerLocked: version.Locked}}
		return out, nil
	}
	out.Code = protocol.CodeMemoryEntryNotFound
	return out, nil
}
