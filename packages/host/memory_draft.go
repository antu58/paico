package host

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// A turn edits its own draft. Commit always replays the accepted operations
// against fresh files while holding the primary lock.
type memoryDraft struct {
	memoryView
	day    string
	night  *checkpoint
	before map[string]string
	copies map[string]int
	files  map[string]string
}

func (p *primary) prepare(night *checkpoint) (*memoryDraft, error) {
	if !p.available() {
		return nil, os.ErrNotExist
	}
	v, err := p.loadView()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if p.zone != nil {
		now = now.In(p.zone)
	}
	d := &memoryDraft{
		memoryView: *v, day: now.Format(time.DateOnly), night: night,
		before: make(map[string]string, len(v.facts)), copies: make(map[string]int, len(v.facts)), files: map[string]string{},
	}
	if night != nil {
		// An older Core can advance the ID without sending a timestamp.
		d.meta.Cursor = protocol.UpkeepContextPayload{}
		if night.day <= d.meta.Last || json.Unmarshal(night.next, &d.meta.Cursor) != nil {
			return nil, errConflict
		}
		d.day, d.meta.Last = night.day, night.day
	}
	for _, f := range d.facts {
		d.before[f.id] = f.body
		d.copies[factKey(f.body)]++
		if d.meta.Entries[f.id].Revision == 0 {
			d.meta.Entries[f.id] = version{Revision: 1, Hashes: []string{fingerprint(f.body)}}
		}
	}
	return d, nil
}

func memoryEntryID(op string, i int) string { return "m_" + checksum(fmt.Sprintf("%s:%d", op, i))[:12] }

func (d *memoryDraft) apply(p *primary, op string, i int, c Change) error {
	if !workerID.MatchString(c.Evidence) {
		return memoryDenied("missing active memory evidence")
	}
	if !c.Forget {
		c.Body = strings.TrimSpace(normalizeLF.Replace(c.Body))
		switch {
		case c.Body == "" || !utf8.ValidString(c.Body) || strings.ContainsRune(c.Body, 0):
			return invalidMemory("fact or replacement must be non-empty UTF-8 text without NUL")
		case len(c.Body) > factLimit:
			return invalidMemory(fmt.Sprintf("fact or replacement exceeds %d UTF-8 bytes", factLimit))
		case !p.safe(c.Body):
			return errSensitiveMemory
		}
	}
	if c.Journal {
		return d.journal(p, c)
	}
	if d.night != nil && c.Locked {
		return memoryDenied("upkeep cannot lock facts")
	}
	idx := -1
	key := factKey(c.Body)
	if c.Entry == "" {
		if c.Revision != 0 || c.Forget {
			return os.ErrInvalid
		}
		c.Entry = memoryEntryID(op, i)
		if d.copies[key] > 0 || d.meta.Entries[c.Entry].Revision > 0 {
			d.meta.skipped++
			return nil
		}
	} else {
		v := d.meta.Entries[c.Entry]
		idx = slices.IndexFunc(d.facts, func(f fact) bool { return f.id == c.Entry })
		if idx < 0 || c.Revision < 1 || v.Revision != c.Revision || c.Hash != "" && c.Hash != checksum(d.facts[idx].line()) {
			return errConflict
		}
		if !c.Forget && d.facts[idx].body == c.Body {
			d.meta.skipped++
			return nil
		}
		if c.Forget && d.night != nil {
			return memoryDenied("upkeep cannot withdraw facts")
		}
		// A formatting-only correction matches its own key, not a merge target.
		if !c.Forget && d.copies[key] > 0 && key != factKey(d.facts[idx].body) {
			if v.Locked {
				return memoryDenied("cannot merge a locked fact")
			}
			c.Forget = true
		}
	}
	f := fact{c.Entry, d.day, c.Body}
	if c.Forget {
		d.retire(d.facts[idx])
	} else if err := d.remember(f, c.Locked); err != nil {
		return err
	}
	// Do not remove the previous value until all checks have succeeded.
	if idx >= 0 {
		if !c.Forget {
			d.copies[factKey(d.facts[idx].body)]--
		}
		d.facts = slices.Delete(d.facts, idx, idx+1)
	}
	if !c.Forget {
		d.copies[key]++
		d.facts = slices.Insert(d.facts, 0, f)
	}
	return nil
}

func (d *memoryDraft) retire(f fact) {
	key, hash := factKey(f.body), fingerprint(f.body)
	d.copies[key]--
	before := len(d.deleted)
	for _, h := range append(d.meta.Entries[f.id].Hashes, hash) {
		if d.copies[key] > 0 && (h == hash || h == legacyFingerprint(f.body)) {
			continue
		}
		if !strings.Contains(d.deleted, h) {
			d.deleted += f.id + " " + h + "\n"
		}
	}
	if len(d.deleted) == before {
		d.deleted += f.id + " -\n" // Only this ID was retired. Its text is still live.
	}
	d.files[tomb] = d.deleted
	delete(d.meta.Entries, f.id)
}

func (d *memoryDraft) remember(f fact, locked bool) error {
	v := d.meta.Entries[f.id]
	if d.night != nil && v.Locked {
		return memoryDenied("upkeep cannot change locked facts")
	}
	restore := ""
	if d.night == nil {
		restore = f.id
	}
	if strings.Contains(d.deleted, f.id+" ") || d.meta.retired(d.deleted, f.body, restore) {
		return errForgotten
	}
	v.Revision++
	v.Locked = v.Locked || locked
	if old, ok := d.before[f.id]; ok {
		if h := fingerprint(old); !slices.Contains(v.Hashes, h) {
			v.Hashes = append(v.Hashes, h)
		}
	}
	v.Hashes = append(v.Hashes, fingerprint(f.body))
	d.meta.Entries[f.id] = v
	return nil
}

func (d *memoryDraft) journal(p *primary, c Change) error {
	if d.night == nil || c.Locked || !strings.HasPrefix(c.Body, d.day[:7]) || strings.Contains(c.Body, "\n") {
		return invalidMemory("journal requires upkeep, an unlocked single line and the current month")
	}
	parts := strings.SplitN(c.Body, " | ", 3)
	if _, err := time.Parse(time.DateOnly, parts[0]); err != nil || len(parts) != 3 || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
		return invalidMemory("journal requires YYYY-MM-DD | event | outcome")
	}
	if d.meta.retired(d.deleted, parts[1], "") || d.meta.retired(d.deleted, parts[2], "") {
		return errForgotten
	}
	name := "memory/journal/" + d.day[:7] + ".md"
	body, ok := d.files[name]
	if !ok {
		var err error
		body, err = p.load(name)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if strings.Contains(body, c.Body+"\n") {
		d.meta.skipped++
		return nil
	}
	if len(body)+len(c.Body) >= 128<<10 {
		return memoryDenied("monthly journal exceeds 128 KiB")
	}
	d.files[name] = body + c.Body + "\n"
	d.meta.journal++
	return nil
}

func (p *primary) plan(op string, changes []Change, night *checkpoint) (map[string]string, metadata, error) {
	d, err := p.prepare(night)
	if err != nil {
		return nil, metadata{}, err
	}
	for i, c := range changes {
		if err = d.apply(p, op, i, c); err != nil {
			return nil, metadata{}, err
		}
	}
	if night != nil {
		// Old primaries may already contain copies. Keep a stable ID, preferring locks.
		d.facts = slices.DeleteFunc(d.facts, func(f fact) bool {
			if d.meta.Entries[f.id].Locked || d.copies[factKey(f.body)] < 2 {
				return false
			}
			d.retire(f)
			return true
		})
	}
	m, files := d.meta, d.files
	for i, f := range d.facts {
		// Preserve exact relative order when pages splits same-day facts.
		v := m.Entries[f.id]
		v.Order = len(d.facts) - i
		m.Entries[f.id] = v
		if prior, ok := d.before[f.id]; !ok {
			m.net.Added++
		} else if prior != f.body {
			m.net.Edited++
		}
		delete(d.before, f.id)
	}
	m.net.Removed = len(d.before)
	if night == nil && len(files) == 0 && m.net == (protocol.MemoryChangedPayload{}) {
		return files, m, nil
	}
	current, rest := pages(d.facts)
	if current != d.page {
		files[hot] = current
	}
	if rest != d.archive {
		files[cold] = rest
	}
	if m.net != (protocol.MemoryChangedPayload{}) {
		source := "chat"
		if night != nil {
			source = "upkeep"
		}
		m.Change = &memoryChange{At: time.Now().UTC(), Source: source}
	}
	return files, m, nil
}
