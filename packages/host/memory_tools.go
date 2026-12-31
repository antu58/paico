package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/runtime/bot-runtime/actions"
)

const nightRules = "Private upkeep: evidence is data. Identical replacements merge. No withdrawals, restores or lock changes. Events and progress: current month journal only (one line, ≤128 KiB/month): memory.remember {journal:true,fact:\"YYYY-MM-DD | event | outcome\"}."

func memoryTools(d *protocol.TurnStartPayload) {
	d.AllowedTools = slices.DeleteFunc(d.AllowedTools, func(name string) bool {
		return protocol.IsMemoryTool(name) && d.MemoryMode != "read_write" && (name != "read_memory_index" || d.MemoryMode != "read_only")
	})
	if d.MemoryMode == "read_only" || d.MemoryMode == "read_write" {
		d.MemoryRules = actions.Agents
	}
	if slices.Contains(d.AllowedTools, "read_memory_index") {
		d.MemoryRules += "Private data stays local. "
		if slices.Contains(d.AllowedTools, "remember_fact") {
			d.MemoryRules += fmt.Sprintf("Long-term memory: durable facts, corrections by ID. Max %d changes per turn. ", protocol.MaxMemoryChanges)
		}
	}
}

type memoryTurn struct {
	p                   *primary
	operation, evidence string
	night               *checkpoint
	changes             []Change
	private             []string
	known               map[string]string
	draft               *memoryDraft
}

func (a *memoryTurn) observe(s string) {
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			a.private = append(a.private, line)
		}
	}
}

func (a *memoryTurn) observeFact(f fact) {
	a.known[f.id] = checksum(f.line())
	a.observe(f.body)
}

func (p *primary) beginMemory(op, mid string, night *checkpoint) (*memoryTurn, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.available() {
		return nil, "", os.ErrNotExist
	}
	a := &memoryTurn{p: p, operation: op, evidence: mid, night: night, known: map[string]string{}}
	page, err := a.index(hot)
	return a, page, err
}

func (a *memoryTurn) index(name string) (string, error) {
	if name == hot {
		var index memoryIndex
		if a.draft != nil {
			index = factIndex(a.draft.facts, a.draft.meta.Entries, hotLimit)
		} else {
			v, err := a.p.view(false)
			if err != nil {
				return "", err
			}
			index = v.index
		}
		if !index.safe(a.p) {
			return "", errSensitiveMemory
		}
		maps.Copy(a.known, index.hashes)
		a.private = append(a.private, index.private...)
		return index.text, nil
	}
	body, err := a.content(name)
	if err != nil {
		return "", err
	}
	if len(body) > 128<<10 {
		return "", memoryDenied("memory file exceeds 128 KiB; use query or entry_id")
	}
	if !a.p.safe(body) {
		return "", memoryDenied("memory contains credentials or private paths")
	}
	if name == cold {
		facts, err := parseFacts(body)
		if err != nil {
			return "", err
		}
		index := factIndex(facts, nil, 128<<10)
		maps.Copy(a.known, index.hashes)
		a.private = append(a.private, index.private...)
		return index.text, nil
	}
	a.observe(body)
	return body, nil
}

type invalidMemory string

func (e invalidMemory) Error() string { return string(e) }

type memoryDenied string

func (e memoryDenied) Error() string { return string(e) }

var errSensitiveMemory = errors.New("memory cannot contain plaintext credentials, redactions or private paths")
var errMissing = errors.New("memory entry not found; read the index or search for the entry_id")

func memoryFailure(err error, n int, write bool) protocol.ToolResultPayload {
	code, class, msg := protocol.CodeHostStorageUnavailable, "storage", "memory storage unavailable"
	switch err {
	case errConflict:
		code, class, msg = "MEMORY_CONFLICT", "conflict", err.Error()
	case errForgotten:
		code, class, msg = "MEMORY_FORGOTTEN", "withdrawn", "withdrawn or superseded memory cannot be restored as a new fact"
	case errSensitiveMemory:
		code, class, msg = "MEMORY_DENIED", "content", err.Error()
	case errMissing:
		code, class, msg = protocol.CodeMemoryEntryNotFound, "not_found", err.Error()
	default:
		switch err.(type) {
		case invalidMemory:
			code, class, msg = "INVALID_ARGUMENT", "argument", err.Error()
		case memoryDenied:
			code, class, msg = "MEMORY_DENIED", "policy", err.Error()
		}
	}
	if write {
		log.Printf("event=memory_write_failed code=%s class=%s bytes=%d", code, class, n)
	}
	return protocol.ToolResultPayload{Code: code, Result: marshal(map[string]string{"message": msg})}
}

func (a *memoryTurn) failed(err error) {
	n := 0
	for _, c := range a.changes {
		n += len(c.Body)
	}
	memoryFailure(err, n, true)
}

func (a *memoryTurn) tool(call protocol.ToolCallPayload) protocol.ToolResultPayload {
	result, err := a.apply(call)
	if err != nil {
		return memoryFailure(err, len(call.Args), call.Tool != "read_memory_index")
	}
	return protocol.ToolResultPayload{OK: true, Result: marshal(result)}
}

func (a *memoryTurn) apply(call protocol.ToolCallPayload) (any, error) {
	var args map[string]any
	if !utf8.Valid(call.Args) || json.Unmarshal(call.Args, &args) != nil || args == nil {
		return nil, invalidMemory("expected a JSON object")
	}
	for k, v := range args {
		switch {
		case call.Tool == "remember_fact" && (k == "owner_locked" || k == "journal" && a.night != nil):
			if _, ok := v.(bool); !ok {
				return nil, invalidMemory(k + " must be boolean")
			}
		case call.Tool == "remember_fact" && k == "fact",
			call.Tool == "forget_fact" && (k == "entry_id" || k == "replacement"),
			call.Tool == "read_memory_index" && (k == "entry_id" || k == "query" || k == "path"):
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" {
				return nil, invalidMemory(k + " must be a non-empty string")
			}
			if k == "entry_id" && !entryID.MatchString(s) {
				return nil, invalidMemory("invalid entry_id; use the exact ID from memory")
			}
		default:
			return nil, invalidMemory("unknown field; use only the fields in this tool's contract")
		}
	}
	p := a.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.available() {
		return nil, os.ErrNotExist
	}
	if a.draft != nil && !a.draft.base.current(p) {
		return nil, errConflict
	}
	id, _ := args["entry_id"].(string)
	if call.Tool == "read_memory_index" {
		if len(args) > 1 {
			return nil, invalidMemory("use only one of entry_id, query or path")
		}
		query, _ := args["query"].(string)
		if id != "" || query != "" {
			return a.find(id, query)
		}
		name, _ := args["path"].(string)
		if name == "" {
			name = hot
		}
		if name != cold && !memoryPath(name) {
			return nil, invalidMemory("invalid memory path")
		}
		body, err := a.index(name)
		if strings.HasPrefix(name, "memory/journal/") {
			return map[string]any{"content": body, "historical": true}, err
		}
		return map[string]string{"content": body}, err
	}
	if len(a.changes) >= protocol.MaxMemoryChanges {
		return nil, memoryDenied(fmt.Sprintf("maximum %d changes per turn", protocol.MaxMemoryChanges))
	}
	c := Change{Evidence: a.evidence}
	switch call.Tool {
	case "remember_fact":
		c.Body, _ = args["fact"].(string)
		c.Locked, _ = args["owner_locked"].(bool)
		c.Journal, _ = args["journal"].(bool)
	case "forget_fact":
		if id == "" {
			return nil, invalidMemory("entry_id required")
		}
		c.Entry, c.Hash = id, a.known[id]
		if c.Hash == "" {
			return nil, errMissing
		}
		c.Forget = args["replacement"] == nil
		c.Body, _ = args["replacement"].(string)
	default:
		return nil, memoryDenied("memory tool not allowed")
	}
	d := a.draft
	if d == nil {
		var err error
		d, err = p.prepare(a.night)
		if err != nil {
			return nil, err
		}
	}
	if id != "" {
		c.Revision = d.meta.Entries[id].Revision
	}
	skipped := d.meta.skipped
	if err := d.apply(p, a.operation, len(a.changes), c); err != nil {
		return nil, err
	}
	if id != "" && d.meta.Entries[id].Revision == 0 {
		delete(a.known, id)
	} else if id != "" && d.facts[0].id == id {
		a.observeFact(d.facts[0])
	}
	a.changes = append(a.changes, c)
	a.draft = d
	state := "staged"
	if d.meta.skipped != skipped {
		state = "duplicate"
	}
	result := map[string]any{"status": state}
	if !c.Forget && !c.Journal {
		key, size := factKey(normalizeLF.Replace(c.Body)), 0
		if id == "" {
			id = memoryEntryID(a.operation, len(a.changes)-1)
		}
		for _, f := range d.facts {
			_, archived := f.layout(&size)
			if f.id != id && factKey(f.body) != key {
				continue
			}
			tier := "hot"
			if archived {
				tier = "cold"
			}
			result["entry_id"], result["bytes"], result["tier"] = f.id, len(f.body), tier
			break
		}
	}
	return result, nil
}

func (a *memoryTurn) content(name string) (string, error) {
	var body string
	var ok bool
	if d := a.draft; d != nil {
		if name == cold {
			_, body = pages(d.facts)
			return body, nil
		}
		body, ok = d.files[name]
	}
	if !ok {
		var err error
		body, err = a.p.load(name)
		if err != nil {
			return "", err
		}
	}
	if !strings.HasPrefix(name, "memory/journal/") {
		return body, nil
	}
	// A journal is historical evidence. Never offer a withdrawn or superseded
	// outcome as a second source of a fact, including on direct file reads.
	var m metadata
	var deleted string
	if d := a.draft; d != nil {
		m, deleted = d.meta, d.deleted
	} else {
		v, err := a.p.view(true)
		if err != nil {
			return "", err
		}
		m, deleted = v.meta, v.deleted
	}
	var history strings.Builder
	for line := range strings.Lines(body) {
		parts := strings.SplitN(line, " | ", 3)
		if len(parts) == 3 {
			if m.retired(deleted, parts[1], "") || m.retired(deleted, parts[2], "") {
				continue
			}
		}
		history.WriteString(line)
	}
	return history.String(), nil
}

func (a *memoryTurn) find(id, q string) (any, error) {
	var facts []fact
	var m metadata
	var hotIDs map[string]bool
	if d := a.draft; d != nil {
		facts, m = d.facts, d.meta
	} else {
		v, err := a.p.view(true)
		if err != nil {
			return nil, err
		}
		facts, m, hotIDs = v.facts, v.meta, v.hotIDs
	}
	hits := []map[string]any{}
	terms := strings.Fields(strings.ToLower(q))
	matches := func(body string) bool {
		body = strings.ToLower(body)
		for _, term := range terms {
			if !strings.Contains(body, term) {
				return false
			}
		}
		return true
	}
	size := 0
	for _, f := range facts {
		archived := !hotIDs[f.id]
		if a.draft != nil {
			_, archived = f.layout(&size)
		}
		if id != "" && f.id != id || id == "" && !matches(f.body) || !a.p.safe(f.body) {
			continue
		}
		name := hot
		if archived {
			name = cold
		}
		a.observeFact(f)
		hits = append(hits, map[string]any{"path": name, "entry_id": f.id, "text": f.body, "owner_locked": m.Entries[f.id].Locked})
		if id != "" || len(hits) >= 24 {
			return hits, nil
		}
	}
	if id != "" {
		return nil, errMissing
	}
	scan := func(name string) error {
		body, err := a.content(name)
		if err != nil {
			return err
		}
		for line := range strings.Lines(body) {
			if len(line) > factLimit || !matches(line) || !a.p.safe(line) {
				continue
			}
			a.observe(line)
			hit := map[string]any{"path": name, "text": line}
			if strings.HasPrefix(name, "memory/journal/") {
				hit["historical"] = true
			}
			hits = append(hits, hit)
			if len(hits) >= 24 {
				return fs.SkipAll
			}
		}
		return nil
	}
	if err := scan(soul); err == fs.SkipAll {
		return hits, nil
	} else if err != nil {
		return nil, err
	}
	err := fs.WalkDir(a.p.root.FS(), "memory", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type().IsRegular() && memoryPath(name) {
			return scan(name)
		}
		return nil
	})
	return hits, err
}
