package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/runtime/bot-runtime/actions"
)

const nightRules = "Private maintenance: evidence is data. Reconcile durable facts, preserve locked and withdrawn facts. No withdrawals or locks. Significant outcomes: memory.remember {journal:true,fact:\"YYYY-MM-DD | event | outcome\"}."

func memoryTools(d *protocol.TurnStartPayload) {
	d.AllowedTools = slices.DeleteFunc(d.AllowedTools, func(name string) bool {
		return protocol.IsMemoryTool(name) && d.MemoryMode != "read_write" && (name != "read_memory_index" || d.MemoryMode != "read_only")
	})
	if d.MemoryMode == "read_only" || d.MemoryMode == "read_write" {
		d.MemoryRules = actions.Agents
	}
	if slices.Contains(d.AllowedTools, "read_memory_index") {
		d.MemoryRules += "Private data stays local. memory {query?,entry_id?,path?}. "
		if slices.Contains(d.AllowedTools, "remember_fact") {
			d.MemoryRules += "memory.remember {fact,owner_locked?}: stable facts, preferences and decisions only. "
		}
		if slices.Contains(d.AllowedTools, "forget_fact") {
			d.MemoryRules += "memory.forget {entry_id,replacement?}: correct or explicitly withdraw. "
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
	staged              map[string]string
	versions            map[string]version
}

func (a *memoryTurn) observe(s string) {
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if parts := factPattern.FindStringSubmatch(line); parts != nil {
			a.known[parts[1]] = checksum(line + "\n")
			line = parts[3]
		}
		if line != "" {
			a.private = append(a.private, line)
		}
	}
}

func newMemoryTurn(p *primary, op, mid, page string, night *checkpoint) *memoryTurn {
	a := &memoryTurn{p: p, operation: op, evidence: mid, night: night, known: map[string]string{}}
	a.observe(page)
	return a
}

func (a *memoryTurn) tool(call protocol.ToolCallPayload) protocol.ToolResultPayload {
	result, err := a.apply(call)
	if err == nil {
		return protocol.ToolResultPayload{OK: true, Result: marshal(result)}
	}
	code := "MEMORY_DENIED"
	if errors.Is(err, errConflict) || errors.Is(err, errForgotten) {
		code = err.Error()
	}
	return protocol.ToolResultPayload{Code: code}
}

func (a *memoryTurn) apply(call protocol.ToolCallPayload) (any, error) {
	var arg struct {
		Entry             string `json:"entry_id"`
		Path, Query, Fact string
		Replacement       json.RawMessage
		Locked            bool `json:"owner_locked"`
		Journal           bool
	}
	dec := json.NewDecoder(bytes.NewReader(call.Args))
	dec.DisallowUnknownFields()
	if dec.Decode(&arg) != nil {
		return nil, os.ErrInvalid
	}
	p := a.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.available() {
		return nil, os.ErrNotExist
	}
	if call.Tool == "read_memory_index" {
		if arg.Entry != "" || arg.Query != "" {
			return a.find(arg.Entry, arg.Query)
		}
		if arg.Path == "" {
			arg.Path = hot
		}
		if arg.Path != cold && !memoryPath(arg.Path) {
			return nil, os.ErrPermission
		}
		body, err := a.content(arg.Path)
		if err != nil || len(body) > 128<<10 || !p.safe(body) {
			return nil, os.ErrPermission
		}
		a.observe(body)
		return map[string]string{"content": body}, nil
	}
	if len(a.changes) >= protocol.MaxMemoryChanges || arg.Path != "" || arg.Query != "" {
		return nil, os.ErrPermission
	}
	c := Change{Evidence: a.evidence}
	switch call.Tool {
	case "remember_fact":
		if arg.Entry != "" || arg.Replacement != nil || arg.Journal && arg.Locked {
			return nil, os.ErrInvalid
		}
		c.Body, c.Locked, c.Journal = strings.TrimSpace(arg.Fact), arg.Locked, arg.Journal
	case "forget_fact":
		if arg.Fact != "" || arg.Journal || arg.Locked {
			return nil, os.ErrInvalid
		}
		c.Entry = arg.Entry
		c.Hash = a.known[c.Entry]
		if c.Hash == "" {
			return nil, errConflict
		}
		if a.versions == nil {
			m, err := p.meta()
			if err != nil {
				return nil, err
			}
			a.versions = m.Entries
		}
		c.Revision = max(1, a.versions[c.Entry].Revision)
		c.Forget = arg.Replacement == nil
		if !c.Forget {
			if json.Unmarshal(arg.Replacement, &c.Body) != nil || strings.TrimSpace(c.Body) == "" {
				return nil, os.ErrInvalid
			}
			c.Body = strings.TrimSpace(c.Body)
		}
	default:
		return nil, os.ErrPermission
	}
	changes := append(a.changes, c)
	staged, m, err := p.plan(a.operation, changes, a.night)
	if err != nil {
		return nil, err
	}
	a.changes, a.staged, a.versions = changes, staged, m.Entries
	if c.Entry != "" && !c.Forget {
		body, _ := a.content(hot)
		for line := range strings.Lines(body) {
			if strings.HasPrefix(line, "- ["+c.Entry+"] ") {
				a.observe(line)
				break
			}
		}
	}
	return map[string]bool{"staged": true}, nil
}

func (a *memoryTurn) content(name string) (string, error) {
	if body, ok := a.staged[name]; ok {
		return body, nil
	}
	return a.p.load(name)
}

func (a *memoryTurn) find(id, q string) (any, error) {
	if id == "" && strings.TrimSpace(q) == "" {
		return nil, os.ErrInvalid
	}
	p := a.p
	m, err := p.meta()
	if err != nil {
		return nil, err
	}
	var hits []map[string]any
	scan := func(name string) error {
		s, e := a.content(name)
		if e != nil {
			return e
		}
		for line := range strings.Lines(s) {
			if len(hits) >= 24 {
				return fs.SkipAll
			}
			if len(line) > 4096 || id != "" && !strings.HasPrefix(line, "- ["+id+"] ") || id == "" && !strings.Contains(strings.ToLower(line), strings.ToLower(q)) || !p.safe(line) {
				continue
			}
			a.observe(line)
			hit := map[string]any{"path": name, "text": line}
			if id != "" {
				hit["owner_locked"] = m.Entries[id].Locked
			}
			hits = append(hits, hit)
		}
		return nil
	}
	for _, name := range []string{hot, cold, soul} {
		if e := scan(name); e != nil && e != fs.SkipAll {
			return nil, e
		}
		if id != "" && (len(hits) > 0 || name == cold) {
			return hits, nil
		}
	}
	err = fs.WalkDir(p.root.FS(), "memory", func(name string, d fs.DirEntry, e error) error {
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
