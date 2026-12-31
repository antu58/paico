package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

const quoteBudget = 2560

var contextSections = map[string]*regexp.Regexp{
	"goals":              regexp.MustCompile(`(?i)需求|目标|希望|请|goal|request`),
	"progress":           regexp.MustCompile(`(?i)已完成|通过|已实现|进展|completed|done|passed`),
	"decisions":          regexp.MustCompile(`(?i)决策|决定|结论|采用|选定|decid|decision|conclusion`),
	"pitfalls_and_fixes": regexp.MustCompile(`(?i)错误|报错|失败|修复|修法|坑|error|failed|fix|workaround`),
	"active_and_todo":    regexp.MustCompile(`(?i)待办|当前|下一步|进行中|todo|pending|next step|in progress`),
	"corrections":        regexp.MustCompile(`(?i)纠偏|更正|改口|改为|不是.+而是|correction|instead|actually`),
	"gaps":               regexp.MustCompile(`(?i)缺口|待确认|未验证|缺少|阻塞|blocked|missing|unverified|unknown`),
	"constraints":        regexp.MustCompile(`(?i)禁止|不得|必须|不要|不许|别|先不|等等|红线|约束|限制|must|never|constraint|do not`),
}

// Ranges are Unicode code points in the freshly redacted message. Neither
// the checkpoint nor the preparatory cache contains a model-written fact.
type contextRef struct {
	Section      string `json:"section"`
	ID           string `json:"message_id"`
	Start        int    `json:"start"`
	End          int    `json:"end"`
	Fingerprint  string `json:"fingerprint"`
	SupersededBy string `json:"superseded_by,omitempty"`
	LocationOnly bool   `json:"location_only,omitempty"`
}

func (r contextRef) key() string { return r.ID + ":" + strconv.Itoa(r.Start) }

type contextSnapshot struct {
	Through int64        `json:"through_position,omitempty"`
	Version int          `json:"version"`
	Refs    []contextRef `json:"refs"`
	Gap     bool         `json:"gap,omitempty"`
}

type contextQuote struct {
	contextRef
	role, text string
	position   int64
}

// Keep code fences and complete sentences intact. A long or unfinished
// block can still be addressed, but must not be quoted as a partial rule.
func (r contextRow) sentences(visit func(contextQuote)) {
	fingerprint := digest(r.role + "\x00" + r.text)
	var from, offset int
	fence := false
	emit := func(end int, tail bool) {
		part := r.text[from:end]
		clean := strings.TrimSpace(part)
		if clean != "" {
			start := offset + utf8.RuneCountInString(part[:strings.Index(part, clean)])
			ref := contextRef{ID: r.id, Start: start, End: start + utf8.RuneCountInString(clean), Fingerprint: fingerprint}
			// The end of a stored opening is not the end of the original.
			// A missing continuation could reverse an apparent instruction.
			if tail && r.length.Valid {
				ref.Section, ref.LocationOnly = "gaps", true
			}
			visit(contextQuote{ref, r.role, clean, r.position})
		}
		offset += utf8.RuneCountInString(part)
		from = end
	}
	for i, ch := range r.text {
		if ch == '`' && strings.HasPrefix(r.text[i:], "```") && (i == 0 || r.text[i-1] != '`') {
			fence = !fence
		}
		if !fence && (strings.ContainsRune("。！？!?\n", ch) || ch == '.' && (i+1 == len(r.text) && !r.length.Valid || i+1 < len(r.text) && r.text[i+1] == ' ')) {
			emit(i+utf8.RuneLen(ch), false)
		}
	}
	if from < len(r.text) {
		emit(len(r.text), true)
	}
}

func (s *contextSnapshot) decode(raw []byte) bool {
	*s = contextSnapshot{}
	if json.Unmarshal(raw, s) == nil && (s.Version == 1 || s.Version == 2) && s.Refs != nil && len(s.Refs) <= quoteBudget {
		seen := map[string]bool{}
		left := quoteBudget
		for _, ref := range slices.Backward(s.Refs) {
			if !ref.LocationOnly {
				left -= ref.End - ref.Start
			}
			if left < 0 {
				return false
			}
			if contextSections[ref.Section] == nil || !validID.MatchString(ref.ID) || ref.Start < 0 || ref.End <= ref.Start || len(ref.Fingerprint) != 64 || seen[ref.key()] || ref.SupersededBy != "" && !seen[ref.SupersededBy] {
				return false
			}
			seen[ref.key()] = true
		}
		return true
	}
	// Legacy snapshots only named messages. Re-select from the current
	// authorized originals; never interpret a malformed version as legacy.
	var legacy map[string][]string
	if json.Unmarshal(raw, &legacy) != nil || len(legacy) != len(contextSections) {
		return false
	}
	*s = contextSnapshot{}
	for _, section := range contextOrder {
		ids, ok := legacy[section]
		if !ok || len(ids) > 2 {
			return false
		}
		for _, mid := range ids {
			if !validID.MatchString(mid) {
				return false
			}
			s.Refs = append(s.Refs, contextRef{ID: mid, Section: section})
		}
	}
	return true
}

func (a *app) resolveQuotes(ctx context.Context, t *sql.Tx, c callContext, mask sourceMask, p contextPoint) ([]contextQuote, bool) {
	s := p.snapshot
	if len(s.Refs) == 0 {
		return nil, s.Gap
	}
	wanted := map[string][]contextRef{}
	for _, ref := range s.Refs {
		wanted[ref.ID] = append(wanted[ref.ID], ref)
	}
	ids := make([]string, 0, len(wanted))
	for mid := range wanted {
		ids = append(ids, mid)
	}
	rows, err := t.QueryContext(ctx, `SELECT m.id,m.role,m.content,m.position,m.queue_input#>>'{full_text,length}'`+contextSource+` AND m.position<=$5 AND m.id=ANY($6) ORDER BY m.position`, append(contextArgs(c), p.position, pq.Array(ids))...)
	must(err)
	defer rows.Close()
	var quotes []contextQuote
	for rows.Next() {
		var r contextRow
		must(rows.Scan(&r.id, &r.role, &r.text, &r.position, &r.length))
		r.text = a.contextText(mask, r.text)
		refs := wanted[r.id]
		if s.Version == 0 {
			for _, ref := range refs {
				var pick contextQuote
				r.sentences(func(q contextQuote) {
					if pick.text == "" || contextSections[ref.Section].MatchString(q.text) && !contextSections[ref.Section].MatchString(pick.text) {
						pick = q
					}
				})
				if pick.text != "" {
					if !pick.LocationOnly {
						pick.Section = ref.Section
					}
					quotes = append(quotes, pick)
				}
			}
			continue
		}
		// Regenerate boundaries to reject a forged range that drops a negation.
		byStart := make(map[int]contextRef, len(refs))
		for _, ref := range refs {
			byStart[ref.Start] = ref
		}
		r.sentences(func(q contextQuote) {
			ref, ok := byStart[q.Start]
			if ok && ref.End == q.End && ref.Fingerprint == q.Fingerprint {
				// Even an old checkpoint cannot turn a preview tail into a quote.
				if !q.LocationOnly {
					q.contextRef = ref
				}
				quotes = append(quotes, q)
			}
		})
	}
	must(rows.Err())
	// A legacy snapshot cannot attest its replacement links. With any
	// evidence missing, even a surviving decision may have been revoked.
	if s.Version == 1 && len(quotes) != len(s.Refs) {
		return nil, true
	}
	// Never turn a revoked correction back into permission for the old action.
	active := map[string]bool{}
	for i, q := range slices.Backward(quotes) {
		if q.SupersededBy != "" && !active[q.SupersededBy] {
			quotes[i].text = ""
			continue
		}
		active[q.key()] = q.role == "user"
	}
	quotes = slices.DeleteFunc(quotes, func(q contextQuote) bool { return q.text == "" })
	return quotes, s.Gap || len(quotes) != len(s.Refs)
}

var contextOrder = []string{"constraints", "corrections", "active_and_todo", "goals", "decisions", "gaps", "pitfalls_and_fixes", "progress"}

func earlier(a, b contextQuote) int {
	if a.position < b.position {
		return -1
	}
	if a.position > b.position {
		return 1
	}
	return a.Start - b.Start
}

// One shared text budget. Candidates are bounded while streaming an import,
// including when no available sentence fits the remaining space.
type contextExtract struct {
	sections      map[string][]contextQuote
	size          map[string]int
	first, latest contextQuote
	gap           bool
}

func (e *contextExtract) add(q contextQuote) {
	if e.sections == nil {
		e.sections = map[string][]contextQuote{}
		e.size = map[string]int{}
	}
	if q.SupersededBy != "" {
		return
	}
	if q.Section == "" {
		if q.role == "user" && (e.first.ID == "" || earlier(q, e.first) < 0) {
			e.first = q
		}
		if e.latest.ID == "" || earlier(q, e.latest) > 0 {
			e.latest = q
		}
		for _, name := range contextOrder {
			if (name != "goals" || q.role == "user") && contextSections[name].MatchString(q.text) {
				q.Section = name
				break
			}
		}
	}
	if q.Section == "" {
		return
	}
	if e.size[q.Section] >= quoteBudget {
		e.gap = true
		return
	}
	// A short excerpt must not retain a whole multi-page message.
	if q.End-q.Start > quoteBudget {
		q.text = ""
		q.LocationOnly = true
		e.gap = true
	}
	q.text = strings.Clone(q.text)
	e.sections[q.Section] = append(e.sections[q.Section], q)
	e.size[q.Section] += min(quoteBudget, q.End-q.Start)
}

func (e *contextExtract) selected() []contextQuote {
	for k, q := range map[string]contextQuote{"goals": e.first, "active_and_todo": e.latest} {
		if q.ID != "" && len(e.sections[k]) == 0 {
			q.Section = k
			e.add(q)
		}
	}
	var out []contextQuote
	for _, section := range contextOrder {
		out = append(out, e.sections[section]...)
	}
	return out
}

func snapshotQuotes(quotes []contextQuote, gap bool) (contextSnapshot, []contextQuote) {
	// Model and local evidence share the same selection and replay budget.
	left := quoteBudget
	chosen := make([]contextQuote, 0, len(quotes))
	seen := map[string]bool{}
	for _, q := range quotes {
		if seen[q.key()] {
			continue
		}
		if n := q.End - q.Start; n > left || q.LocationOnly {
			gap = true
			q.LocationOnly = true
			q.text = ""
		} else {
			left -= n
		}
		seen[q.key()] = true
		chosen = append(chosen, q)
	}
	slices.SortStableFunc(chosen, earlier)
	snap := contextSnapshot{Version: 2, Refs: []contextRef{}, Gap: gap}
	for _, q := range chosen {
		snap.Refs = append(snap.Refs, q.contextRef)
	}
	return snap, chosen
}

type contextEvidence struct {
	ID           string `json:"message_id"`
	Role         string `json:"role"`
	Start        int    `json:"offset"`
	Text         string `json:"text,omitempty"`
	SupersededBy string `json:"superseded_by,omitempty"`
}

func contextSummary(quotes []contextQuote, gap bool, through string) json.RawMessage {
	sections := map[string][]contextEvidence{}
	for name := range contextSections {
		sections[name] = []contextEvidence{}
	}
	for _, q := range quotes {
		text := q.text
		if q.LocationOnly || q.End-q.Start > quoteBudget {
			text = ""
			gap = true
		}
		sections[q.Section] = append(sections[q.Section], contextEvidence{q.ID, q.role, q.Start, text, q.SupersededBy})
	}
	source := map[string]string{"tool": "context.read"}
	if through != "" {
		source["message_id"] = through
	}
	return mustJSON(map[string]any{"role": "summary", "sections": sections, "source": source, "coverage_gap": gap})
}
