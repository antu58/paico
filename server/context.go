package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// Host v1 has no tokenizer. Reserve room for local rules,
// the full hot page, tool contracts, results and output. The wire limit applies
// independently, including the current input, skills, resources and profile.
func contextBudget(contextWindow int, fixed int) int {
	window := protocol.CleanContextWindow(contextWindow)
	if window == 0 {
		window = 128 << 10
	}
	// Leave space for the summary and envelope. Large fixed payloads must
	// not by themselves evict the latest exchange.
	tokens := max(4096, window-(20<<10)-fixed/2)
	return max(0, min(tokens, (protocol.MaxHostFrameBytes-(16<<10)-fixed)/3))
}

func contextTokens(raw []byte) int {
	// Approximate three ASCII bytes or one CJK character per token. Escaped
	// syntax and dense punctuation (logs, code) are more expensive than prose.
	units := len(raw)
	for _, b := range raw {
		if b < 128 && b != ' ' && !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9') {
			units++
		}
	}
	return (units + 2) / 3
}

// Only direct owner turns receive this context. Keep working paths, not credential locations.
var contextPath = regexp.MustCompile(`(?:[a-zA-Z]:|~)?[/\\][^\s"'<>]+`)

func redactContextPaths(text string) string {
	return contextPath.ReplaceAllStringFunc(text, func(path string) string {
		if protocol.ProtectedTaskPath(strings.ReplaceAll(path, `\`, "/")) || privateMemoryContent.MatchString(path) {
			return "[private path]"
		}
		return path
	})
}

func contextPreview(mid, text string) string {
	if len(text) <= 10<<10 && len(mustJSON(text)) <= 12<<10 {
		return text
	}
	body := []rune(text)
	n := min(240, len(body)/2)
	return fmt.Sprintf("%s\n… [context.read message_id=%s, %d characters, %d lines] …\n%s", string(body[:n]), mid, len(body), strings.Count(string(body), "\n")+1, string(body[len(body)-n:]))
}

// Direct context admits sent owner inputs independently of assistant completion.
// Cross-topic retrieval and memory still require completed exchanges.
const contextSource = ` FROM session_messages m
 JOIN session_messages origin ON origin.session_id=m.session_id AND origin.id=coalesce(m.reply_to_message_id,m.id)
 WHERE m.session_id=$1 AND ` + historyMessage + ` AND (
 (m.id=$2 AND ` + ownerInput + `) OR (m.created_at<(SELECT created_at FROM session_messages WHERE session_id=$1 AND id=$2) AND
 ((` + ownerHistorySource + ` AND (m.role='user' OR m.role='assistant' AND origin.turn_id=m.turn_id)) OR m.role='assistant' AND (m.id=$3 OR m.queue_input ?| array['topic_context','topic_message'] OR EXISTS(SELECT FROM task_cards c WHERE c.user_id=$4 AND c.target_session_id=m.session_id
 AND c.turn_id=m.turn_id AND c.origin IN ('owner_workbench','schedule') AND c.grant_ref IS NULL AND c.status='done')))))`

func (a *app) contextText(mask sourceMask, text string) string {
	return redactContextPaths(a.searchRedact(mask.text(text)))
}

var pasteFilename = regexp.MustCompile(`(?i)^Paste-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.txt$`)

// Only a completed direct exchange can lend its current HTML to the next
// owner turn. Recheck the same binding on each read, including every page.
const previousCanvases = ` FROM session_messages origin
 JOIN session_messages m ON m.session_id=origin.session_id AND m.queue_input->>'activity_turn_id'=origin.turn_id
 JOIN artifact_versions v ON v.user_id=$1 AND v.message_id=m.id AND v.version::text=m.queue_input#>>'{resource_card,rev}'
 WHERE origin.session_id=$2 AND origin.id=$3 AND origin.queue_input ? 'effect_attempted'
 AND ` + ownerHistorySource + ` AND ` + ownerExchangeComplete + `
 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted AND m.history_audience='owner_workbench'
 AND NOT (m.queue_input ?| array['source','failed_source','sensitive'] OR origin.queue_input ? 'failed_source')
 AND m.queue_input#>>'{resource_card,kind}'='artifact'
 AND m.queue_input#>>'{resource_card,versions,-1,mime_type}'='text/html'`

func (a *app) readContext(ctx context.Context, c callContext, i input) map[string]any {
	result := map[string]any{}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		source, _ := c.directInput(ctx, t)
		require(c.pass().direct && source != "", 403, "context unavailable")
		// Only grant this message's managed copies. The host opens its pinned
		// session directory; neither the model nor the receipt supplies a path.
		if key, ok := strings.CutPrefix(i.str("message_id"), "upload-"); ok {
			require(c.host != nil && slices.Contains(c.host.textUploads, key) && c.host.live(ctx, t), 403, "context unavailable")
			offset := intField(i, "offset", 0)
			require(offset >= 0 && i["query"] == nil, 400, "invalid offset")
			var name, hash string
			err := t.QueryRowContext(ctx, `SELECT filename,sha256 FROM chat_uploads WHERE user_id=$1 AND session_id=$2 AND node_id=$3 AND id=$4 AND NOT deleting`,
				c.Actor.UserID, c.Session, c.host.n.host.node, key).Scan(&name, &hash)
			mustUnlessNoRows(err)
			require(err == nil && pasteFilename.MatchString(name), 403, "context unavailable")
			result = map[string]any{"text_upload": key, "filename": name, "sha256": hash, "offset": offset, "code": "HOST_UPDATE_REQUIRED"}
			return
		}
		args := []any{c.Session, source, welcomeMessageID(c.Actor.UserID), c.Actor.UserID}
		mask := a.sourceMask(ctx, t, c.Actor.UserID)
		if i["query"] != nil {
			query := strings.ToLower(i.str("query"))
			require(query != "" && !strings.ContainsRune(query, 0) && i["offset"] == nil, 400, "invalid query")
			rows, err := t.QueryContext(ctx, `SELECT m.id,m.role,m.content`+contextSource+` AND strpos(lower(m.content),$5)>0 ORDER BY m.created_at DESC,m.id DESC`, append(args, query)...)
			must(err)
			defer rows.Close()
			matches := []map[string]any{}
			for len(matches) < 8 && rows.Next() {
				var mid, role, text string
				must(rows.Scan(&mid, &role, &text))
				text = a.contextText(mask, text)
				lower := strings.ToLower(text)
				if pos := strings.Index(lower, query); pos >= 0 {
					offset := utf8.RuneCountInString(lower[:pos])
					matches = append(matches, map[string]any{"message_id": mid, "role": role, "offset": offset, "excerpt": textPreview(string([]rune(text)[offset:]), 160)})
				}
			}
			must(rows.Err())
			result["matches"] = matches
			return
		}
		args = append(args, safeID(i.str("message_id")))
		var text string
		err := t.QueryRowContext(ctx, `SELECT m.content`+contextSource+` AND m.id=$5`, args...).Scan(&text)
		if err == sql.ErrNoRows && c.host != nil && c.host.previousOwner != "" && c.host.live(ctx, t) {
			err = t.QueryRowContext(ctx, `SELECT v.body`+previousCanvases+` AND m.id=$4`,
				c.Actor.UserID, c.Session, c.host.previousOwner, i.str("message_id")).Scan(&text)
			result["untrusted"] = true
		}
		mustUnlessNoRows(err)
		require(err == nil, 403, "context unavailable")
		// Scrub the entire source first; a range must not expose a credential prefix.
		body := []rune(a.contextText(mask, text))
		offset := intField(i, "offset", 0)
		require(offset >= 0 && offset <= len(body), 400, "invalid offset")
		end := min(offset+4096, len(body))
		result["content"] = string(body[offset:end])
		if end < len(body) {
			result["next_offset"] = end
		}
		if result["untrusted"] == true {
			return
		}
		var prev string
		err = t.QueryRowContext(ctx, `SELECT m.id`+contextSource+` AND (m.created_at,m.id)<(SELECT created_at,id FROM session_messages WHERE session_id=$1 AND id=$5) ORDER BY m.created_at DESC,m.id DESC LIMIT 1`, args...).Scan(&prev)
		mustUnlessNoRows(err)
		if prev != "" {
			result["previous_message_id"] = prev
		}
	})
	return result
}

// Deterministic extractive compression needs neither a second model call under
// the account lock nor a CLI transcript. Persist section references, not quoted
// text: re-check visibility and redact again on every turn (including restart).
var contextSections = map[string]*regexp.Regexp{
	"goals":              regexp.MustCompile(`(?i)需求|目标|希望|请|goal|request`),
	"progress":           regexp.MustCompile(`(?i)已完成|通过|已实现|进展|completed|done|passed`),
	"decisions":          regexp.MustCompile(`(?i)决策|决定|结论|采用|选定|decid|decision|conclusion`),
	"pitfalls_and_fixes": regexp.MustCompile(`(?i)错误|报错|失败|修复|修法|坑|error|failed|fix|workaround`),
	"active_and_todo":    regexp.MustCompile(`(?i)待办|当前|下一步|进行中|todo|pending|next step|in progress`),
	"corrections":        regexp.MustCompile(`(?i)纠偏|更正|改口|改为|不是.+而是|correction|instead|actually`),
	"gaps":               regexp.MustCompile(`(?i)缺口|待确认|未验证|缺少|阻塞|blocked|missing|unverified|unknown`),
	"constraints":        regexp.MustCompile(`(?i)禁止|不得|必须|红线|约束|限制|must|never|constraint|do not`),
}

type contextRow struct {
	id, role, text string
	unanswered     bool
	at             time.Time
	raw            json.RawMessage
}

// Consume newest first. Keep specific evidence per section plus an initial
// request and a recent exchange even when the transcript has no headings.
type contextEvidence struct {
	ID   string `json:"message_id"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type contextSummary map[string][]contextEvidence

func (s contextSummary) add(row contextRow) {
	for name, re := range contextSections {
		if name == "goals" && row.role != "user" || name != "goals" && len(s[name]) >= 2 {
			continue
		}
		match := re.FindStringIndex(row.text)
		if match == nil {
			continue
		}
		start := strings.LastIndexByte(row.text[:match[0]], '\n') + 1
		if match[0]-start > 96 {
			start = match[0]
		}
		line, _, _ := strings.Cut(row.text[start:], "\n")
		// Preserve both the original goal and the latest change of direction.
		if len(s[name]) == 2 {
			s[name] = s[name][:1]
		}
		s[name] = append(s[name], contextEvidence{row.id, row.role, textPreview(line, 160)})
	}
}

// Prepared only after a successful reply. No database calls, model calls or
// transcript text in the cache; a missed checkpoint simply leaves the suffix live.
type contextPlan struct {
	user, base, through string
	at                  time.Time
	ids                 []string
	count               int
}

func (a *app) prepareContext(user, session, base string, older []contextRow) {
	plan := &contextPlan{user: user, base: base, through: older[0].id, at: older[0].at, count: len(older)}
	selected := contextSummary{}
	first := ""
	for _, r := range older {
		if r.role == "user" {
			first = r.id
		}
		selected.add(r)
	}
	plan.ids = []string{plan.through, first}
	for _, section := range selected {
		for _, entry := range section {
			plan.ids = append(plan.ids, entry.ID)
		}
	}
	a.contextPlans.Store(session, plan)
	time.AfterFunc(10*time.Minute, func() { a.contextPlans.CompareAndDelete(session, plan) })
}

func (a *app) ownerContext(ctx context.Context, t *sql.Tx, c callContext, mask sourceMask, budget, percent int) []json.RawMessage {
	if budget == 0 && c.host == nil {
		return []json.RawMessage{}
	}
	var cursor string
	var snapshot []byte
	var at time.Time
	err := t.QueryRowContext(ctx, `SELECT h.id,h.created_at,m.queue_input->'context_snapshot' FROM session_messages m
 JOIN session_messages h ON h.session_id=m.session_id AND h.id=m.queue_input->>'context_cursor'
 WHERE m.session_id=$1 AND m.role='system' AND m.queue_input ? 'context_compaction' ORDER BY m.created_at DESC,m.id DESC LIMIT 1`, c.Session).Scan(&cursor, &at, &snapshot)
	mustUnlessNoRows(err)
	var refs map[string][]string
	valid := json.Unmarshal(snapshot, &refs) == nil && len(refs) == len(contextSections)
	var ids []string
	summary := contextSummary{}
	for name := range contextSections {
		summary[name] = []contextEvidence{}
		entries, ok := refs[name]
		valid = valid && ok && len(entries) <= 2
		ids = append(ids, entries...)
	}
	var prepared int
	if v, ok := a.contextPlans.LoadAndDelete(c.Session); ok {
		plan := v.(*contextPlan)
		if plan.user == c.Actor.UserID && plan.base == cursor {
			valid = valid || cursor == ""
			cursor, at, prepared = plan.through, plan.at, plan.count
			ids = append(ids, plan.ids...)
		}
	}
	args := []any{c.Session, c.SourceMessageID, welcomeMessageID(c.Actor.UserID), c.Actor.UserID, at, cursor}
	// The indexed suffix is the only uncompressed pool. Stream old imports rather
	// than retaining a full session in RAM. A malformed snapshot replays its prefix.
	query := `SELECT m.id,m.role,m.content,m.created_at,m.role='user' AND NOT ` + ownerExchangeComplete + contextSource + ` AND m.id<>$2 AND (m.created_at,m.id)>($5,$6) ORDER BY m.created_at DESC,m.id DESC`
	rows, err := t.QueryContext(ctx, query, args...)
	must(err)
	defer rows.Close()
	var recent []contextRow
	var used, keep, count int
	through := cursor
	scan := func(rows *sql.Rows) contextRow {
		var r contextRow
		must(rows.Scan(&r.id, &r.role, &r.text, &r.at, &r.unanswered))
		r.text = a.contextText(mask, r.text)
		return r
	}
	var first, latest contextRow
	fold := func(r contextRow) {
		if latest.id == "" {
			latest = r
		}
		if r.role == "user" {
			first = r
		}
		summary.add(r)
	}
	// Pin the unanswered owner suffix until a complete exchange. It must
	// never be abbreviated or moved behind a compaction cursor.
	pin := c.host != nil
	for rows.Next() {
		r := scan(rows)
		if pin && r.role == "user" && !r.unanswered {
			c.host.previousOwner = r.id
			pin = false
		}
		if count > 0 {
			fold(r)
			count++
			continue
		}
		body := r.text
		if pin && r.unanswered {
			c.host.pendingInputs = append(c.host.pendingInputs, r.id)
		} else {
			body = contextPreview(r.id, r.text)
		}
		r.raw = mustJSON(map[string]string{"role": r.role, "content": body})
		used += contextTokens(r.raw) + 8
		recent = append(recent, r)
		// Keep the latest message and aim for at least two exchanges.
		// Hysteresis leaves room for the next turn without another event.
		if pin && r.unanswered && used > budget {
			c.host.inputOverflow = true
			return nil
		}
		if pin || len(recent) == 1 || used <= budget*2/5 || len(recent) <= 4 && used <= budget*2/3 {
			keep = len(recent)
		}
		if used*100 < budget*percent || len(recent) == keep {
			continue
		}
		through = recent[keep].id
		count = len(recent) - keep
		for _, old := range recent[keep:] {
			fold(old)
		}
		recent = recent[:keep]
	}
	must(rows.Err())
	if c.host != nil && count == 0 && used*100 >= budget*60 && keep < len(recent) {
		older := slices.Clone(recent[keep:])
		c.host.prepareContext = func() { a.prepareContext(c.Actor.UserID, c.Session, cursor, older) }
	}
	count += prepared
	if cursor != "" {
		q := `SELECT m.id,m.role,m.content,m.created_at,false` + contextSource + ` AND (m.created_at,m.id)<=($5,$6)`
		if valid {
			q += ` AND m.id=ANY($7)`
			args = append(args, pq.Array(ids))
		}
		prior, e := t.QueryContext(ctx, q+` ORDER BY m.created_at DESC,m.id DESC`, args...)
		must(e)
		defer prior.Close()
		for prior.Next() {
			fold(scan(prior))
		}
		must(prior.Err())
	}
	out := make([]json.RawMessage, 0, len(recent)+1)
	if through != "" {
		for name, r := range map[string]contextRow{"goals": first, "active_and_todo": latest} {
			if len(summary[name]) == 0 && r.id != "" {
				summary[name] = append(summary[name], contextEvidence{r.id, r.role, textPreview(r.text, 160)})
			}
		}
		out = append(out, mustJSON(map[string]any{"role": "summary", "sections": summary, "source": map[string]string{"tool": "context.read", "message_id": through}}))
		if count > 0 {
			refs = map[string][]string{}
			for name, entries := range summary {
				refs[name] = make([]string, 0, len(entries))
				for _, entry := range entries {
					refs[name] = append(refs[name], entry.ID)
				}
			}
			recordContext(ctx, t, c, through, count, refs)
		}
	}
	slices.Reverse(recent)
	for _, r := range recent {
		out = append(out, r.raw)
	}
	return out
}

func recordContext(ctx context.Context, t *sql.Tx, c callContext, through string, count int, refs map[string][]string) {
	key := digest("context:" + c.Session + ":" + through)[:32]
	payload := mustJSON(map[string]any{"context_cursor": through, "context_snapshot": refs, "context_compaction": map[string]int{"summarized_messages": count}})
	exec(ctx, t, `SAVEPOINT compact`)
	_, err := t.ExecContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,created_at,engine_switch,queue_input)
 VALUES($1,$2,'system','',clock_timestamp(),'null',$3) ON CONFLICT DO NOTHING`, key, c.Session, payload)
	if err == nil {
		_, err = t.ExecContext(ctx, `UPDATE event_outbox e SET payload=e.payload || jsonb_build_object('created_at',m.created_at,'context_compaction',m.queue_input->'context_compaction')
 FROM session_messages m WHERE m.id=$1 AND e.user_id=$2 AND e.transaction_id=pg_current_xact_id() AND e.type='message.created' AND e.resource_id=m.id`, key, c.Actor.UserID)
	}
	if err != nil {
		exec(ctx, t, `ROLLBACK TO compact`)
	}
	exec(ctx, t, `RELEASE compact`)
}
