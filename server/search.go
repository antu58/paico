package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
)

const searchSnippetLimit = 160

type searchOptions struct {
	redact                       func(string) string
	query, scope, bot, connector string
	terms                        []string
	limit                        int
}

func parseSearchOptions(query, scope, bot, connector, limit string, maxLimit int) searchOptions {
	query = strings.TrimSpace(query)
	require(query != "" && utf8.ValidString(query) && utf8.RuneCountInString(query) <= 200 && !strings.ContainsRune(query, 0), 400, "q must contain 1–200 Unicode characters")
	if scope == "" {
		scope = "all"
	}
	require(slices.Contains([]string{"all", "messages", "sessions", "tasks"}, scope), 400, "invalid search scope")
	if bot != "" {
		safeID(bot)
	}
	require(slices.Contains([]string{"", "manual", "feishu", "wechat", "webhook"}, connector), 400, "invalid connector_kind")
	n := min(20, maxLimit)
	if limit != "" {
		var err error
		n, err = strconv.Atoi(limit)
		require(err == nil && n >= 1 && n <= maxLimit, 400, "invalid search limit")
	}
	return searchOptions{query: query, scope: scope, bot: bot, connector: connector, terms: strings.Fields(query), limit: n}
}

// Offsets are half-open Unicode code point indices, never byte offsets or
// UTF-16 code units. Ellipses are part of the returned string and its indices.
type searchHighlight struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type searchMessage struct {
	MessageID     string            `json:"message_id"`
	SessionID     string            `json:"session_id"`
	SessionTitle  string            `json:"session_title"`
	BotID         string            `json:"bot_id"`
	BotName       string            `json:"bot_name"`
	Role          string            `json:"role"`
	ConnectorKind *string           `json:"connector_kind"`
	ClosedAt      *time.Time        `json:"closed_at"`
	Snippet       string            `json:"snippet"`
	Highlights    []searchHighlight `json:"highlights"`
	CreatedAt     time.Time         `json:"created_at"`
}

type searchSession struct {
	SessionID          string            `json:"session_id"`
	Title              string            `json:"title"`
	BotID              string            `json:"bot_id"`
	BotName            string            `json:"bot_name"`
	ConnectorKind      *string           `json:"connector_kind"`
	ClosedAt           *time.Time        `json:"closed_at"`
	LastMessagePreview string            `json:"last_message_preview"`
	LastMessageAt      time.Time         `json:"last_message_at"`
	Highlights         []searchHighlight `json:"highlights"`
}

type searchTask struct {
	ID           string            `json:"id"`
	Code         string            `json:"code"`
	Title        string            `json:"title"`
	Status       string            `json:"status"`
	BotID        string            `json:"bot_id"`
	SessionID    string            `json:"session_id"`
	MatchedField string            `json:"matched_field"`
	Snippet      string            `json:"snippet"`
	Highlights   []searchHighlight `json:"highlights"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type searchResult struct {
	Query    string          `json:"query"`
	Terms    []string        `json:"terms"`
	Scope    string          `json:"scope"`
	Messages []searchMessage `json:"messages"`
	Sessions []searchSession `json:"sessions"`
	Tasks    []searchTask    `json:"tasks"`
	Counts   map[string]int  `json:"counts"`
	HasMore  map[string]bool `json:"has_more"`
}

// Reuse the collaboration/webhook credential scrubbers on entire fields
// BEFORE matching or extracting snippets. Also cover truncated PEM/token
// text (particularly persisted last-message previews) and credentialed URLs.
var searchPrivateKey = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?(?:-----END [^-]*PRIVATE KEY-----|$)`)
var searchToken = regexp.MustCompile(`(?i)\b(?:(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[a-z0-9_.-]+|eyJ[a-z0-9_.-]{8,})`)
var searchCredentials = regexp.MustCompile(`(?i)((?:authorization\s*[:=]\s*(?:basic|oauth)\s+|(?:access|refresh|oauth)[ _-]?token\s*[:=]\s*|(?:密码|密钥|令牌)\s*[:=：]\s*))(?:"[^"]*"|'[^']*'|[^\s"',;，；。]+)`)
var searchCredentialURL = regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://)[^/\s"<>?#]+@`)

func (a *app) searchRedact(s string) string {
	s = searchPrivateKey.ReplaceAllString(s, "[redacted]")
	s = searchCredentials.ReplaceAllString(s, "${1}[redacted]")
	s = collabSecretPattern.ReplaceAllString(redactWebhookText(s, a.sourceSecret), "[redacted]")
	s = collabCredentialField.ReplaceAllString(s, "${1}[redacted]")
	s = searchCredentialURL.ReplaceAllString(s, "${1}[redacted]@")
	return searchToken.ReplaceAllString(s, "[redacted]")
}

// Redaction markers are presentation text, never searchable data. Preserve
// their code point width for offset calculations while excluding them from
// ranking and matches (query validation rejects NUL).
func searchFold(s string) string {
	// Mask both current and historical placeholders without shifting rune offsets.
	for _, marker := range []string{"[redacted]", "[已脱敏]"} {
		s = strings.ReplaceAll(s, marker, strings.Repeat("\x00", len([]rune(marker))))
	}
	return strings.ToLower(s)
}

func matchesSearch(text string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func searchHighlights(runes []rune, terms []string, start, end, offset int) []searchHighlight {
	folded := []rune(searchFold(string(runes)))
	var ranges []searchHighlight
	for _, term := range terms {
		t := []rune(term)
		// Include a match clipped by either end of the snippet.
		for i := max(0, start-len(t)+1); i < end && i+len(t) <= len(folded); i++ {
			if slices.Equal(folded[i:i+len(t)], t) {
				ranges = append(ranges, searchHighlight{max(i, start) - start + offset, min(i+len(t), end) - start + offset})
			}
		}
	}
	slices.SortFunc(ranges, func(a, b searchHighlight) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	result := []searchHighlight{}
	for _, h := range ranges {
		if len(result) > 0 && h.Start < result[len(result)-1].End {
			result[len(result)-1].End = max(result[len(result)-1].End, h.End)
		} else {
			result = append(result, h)
		}
	}
	return result
}

func searchSnippet(text string, terms []string) (string, []searchHighlight) {
	runes := []rune(text)
	if len(runes) <= searchSnippetLimit {
		return text, searchHighlights(runes, terms, 0, len(runes), 0)
	}
	lower := searchFold(text)
	first, width := len(runes), 0
	for _, term := range terms {
		if i := strings.Index(lower, term); i >= 0 {
			pos := utf8.RuneCountInString(lower[:i])
			n := utf8.RuneCountInString(term)
			if pos < first || pos == first && n > width {
				first, width = pos, n
			}
		}
	}
	if first == len(runes) {
		first = 0
	}
	const bodyLimit = searchSnippetLimit - 2 // reserve room for both ellipses
	start := min(max(0, first-max(0, min(48, bodyLimit-width))), len(runes)-bodyLimit)
	end := start + bodyLimit
	prefix, suffix, offset := "", "", 0
	if start > 0 {
		prefix, offset = "…", 1
	}
	if end < len(runes) {
		suffix = "…"
	}
	return prefix + string(runes[start:end]) + suffix, searchHighlights(runes, terms, start, end, offset)
}

// SQL applies literal substring AND matching to narrow candidates, using
// strpos instead of LIKE: %, _ and backslash have no special meaning. Go
// verifies every match on redacted text so secrets cannot affect results,
// ranking or counts. SQL never selects dedicated credential or internal input columns.
var searchSessionTitle = strings.ReplaceAll(sessionTitleSQL, "bot_sessions.", "s.")

const searchSessionFrom = ` FROM bot_sessions s JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)`
const searchSessionFilter = ` WHERE s.user_id=$1 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
	AND ($2='' OR s.bot_id=$2) AND ($3='' OR coalesce(s.connector_kind,'manual')=$3)`

const searchTermPredicate = ` AND NOT EXISTS (
	SELECT 1 FROM unnest($4::text[]) AS needle(term) WHERE strpos(lower(%s),needle.term)=0)`

// The SQL query streams candidates in timestamp/id order. Keep only the
// first limit entries per relevance tier while counting all safe matches.
type searchRanked[T any] struct {
	tiers [4][]T
	count int
	limit int
}

func (r *searchRanked[T]) accept(rank int) bool {
	r.count++
	return len(r.tiers[rank]) < r.limit
}
func (r *searchRanked[T]) add(rank int, item T) {
	r.tiers[rank] = append(r.tiers[rank], item)
}
func (r *searchRanked[T]) items() []T {
	out := make([]T, 0, min(r.count, r.limit))
	for _, tier := range r.tiers {
		out = append(out, tier[:min(len(tier), r.limit-len(out))]...)
	}
	return out
}

func (a *app) searchMessages(ctx context.Context, tx *sql.Tx, user string, o searchOptions, terms []string) ([]searchMessage, int) {
	const searchable = `CASE WHEN d.payload_json#>>'{card,kind}'='agent-approval' THEN concat_ws(' ',i.code,'权限申请',m.content,
        CASE ` + publicCardStatus + ` WHEN 'allowed' THEN '已允许' WHEN 'denied' THEN '已拒绝' WHEN 'expired' THEN '已超时失效' ELSE '待你处理' END)
        ELSE m.content END`
	rows, err := tx.QueryContext(ctx, `SELECT m.id,s.id,`+searchSessionTitle+`,b.id,b.name,m.role,s.connector_kind,s.closed_at,`+searchable+`,m.created_at`+
		searchSessionFrom+` JOIN session_messages m ON m.session_id=s.id`+messageDecision+`
        LEFT JOIN items i ON i.user_id=s.user_id AND i.id=d.task_id`+searchSessionFilter+
		` AND m.role IN ('user','assistant') AND m.status<>'failed'`+strings.ReplaceAll(searchTermPredicate, "%s", searchable)+` ORDER BY m.created_at DESC,m.id ASC`,
		user, o.bot, o.connector, pq.Array(terms))
	must(err)
	defer rows.Close()
	ranked := searchRanked[searchMessage]{limit: o.limit}
	phrase := strings.ToLower(o.query)
	for rows.Next() {
		var hit searchMessage
		var content string
		must(rows.Scan(&hit.MessageID, &hit.SessionID, &hit.SessionTitle, &hit.BotID, &hit.BotName, &hit.Role, &hit.ConnectorKind, &hit.ClosedAt, &content, &hit.CreatedAt))
		content = o.redact(content)
		lower := searchFold(content)
		if !matchesSearch(lower, terms) {
			continue
		}
		rank := 1
		if strings.Contains(lower, phrase) {
			rank = 0
		}
		if ranked.accept(rank) {
			hit.SessionTitle = o.redact(hit.SessionTitle)
			hit.BotName = o.redact(hit.BotName)
			hit.Snippet, hit.Highlights = searchSnippet(content, terms)
			ranked.add(rank, hit)
		}
	}
	must(rows.Err())
	return ranked.items(), ranked.count
}

func (a *app) searchSessions(ctx context.Context, tx *sql.Tx, user string, o searchOptions, terms []string) ([]searchSession, int) {
	rows, err := tx.QueryContext(ctx, `SELECT s.id,`+searchSessionTitle+`,b.id,b.name,s.connector_kind,s.closed_at,`+strings.ReplaceAll(sessionPreview, "bot_sessions.", "s.")+`,s.last_message_at`+
		searchSessionFrom+searchSessionFilter+visibleChatSessionSQL("s")+strings.ReplaceAll(searchTermPredicate, "%s", searchSessionTitle)+
		` ORDER BY s.last_message_at DESC,s.id ASC`, user, o.bot, o.connector, pq.Array(terms))
	must(err)
	defer rows.Close()
	ranked := searchRanked[searchSession]{limit: o.limit}
	phrase := strings.ToLower(o.query)
	for rows.Next() {
		var hit searchSession
		must(rows.Scan(&hit.SessionID, &hit.Title, &hit.BotID, &hit.BotName, &hit.ConnectorKind, &hit.ClosedAt, &hit.LastMessagePreview, &hit.LastMessageAt))
		hit.Title = o.redact(hit.Title)
		lower := searchFold(hit.Title)
		if !matchesSearch(lower, terms) {
			continue
		}
		rank := 2
		if strings.HasPrefix(lower, phrase) {
			rank = 0
		} else if strings.Contains(lower, phrase) {
			rank = 1
		}
		if ranked.accept(rank) {
			hit.BotName = o.redact(hit.BotName)
			hit.LastMessagePreview = textPreview(o.redact(hit.LastMessagePreview), searchSnippetLimit)
			runes := []rune(hit.Title)
			hit.Highlights = searchHighlights(runes, terms, 0, len(runes), 0)
			ranked.add(rank, hit)
		}
	}
	must(rows.Err())
	return ranked.items(), ranked.count
}

func (a *app) searchTasks(ctx context.Context, tx *sql.Tx, user string, o searchOptions, terms []string) ([]searchTask, int) {
	// Exact permanent numbers resolve one task, including closed history.
	code := ""
	if taskCodePattern.MatchString(o.query) {
		code = strings.ToUpper(o.query)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,code,title,status,bot_id,session_id,updated_at,description,summary
	FROM items WHERE user_id=$1 AND ($2='' OR bot_id=$2) AND ($4='' OR code=$4)
	AND NOT EXISTS (SELECT 1 FROM unnest($3::text[]) AS needle(term)
		WHERE strpos(lower(concat_ws(E'\n',code,title,description,summary)),needle.term)=0)
	ORDER BY updated_at DESC,id`, user, o.bot, pq.Array(terms), code)
	must(err)
	defer rows.Close()
	ranked := searchRanked[searchTask]{limit: o.limit}
	phrase := strings.ToLower(o.query)
	for rows.Next() {
		var hit searchTask
		var description, summary string
		must(rows.Scan(&hit.ID, &hit.Code, &hit.Title, &hit.Status, &hit.BotID, &hit.SessionID, &hit.UpdatedAt, &description, &summary))
		hit.Title = o.redact(hit.Title)
		fields := []string{hit.Code, hit.Title, o.redact(description), o.redact(summary)}
		lower := make([]string, len(fields))
		for i, field := range fields {
			lower[i] = searchFold(field)
		}
		if !matchesSearch(strings.Join(lower, "\n"), terms) {
			continue
		}
		fieldIndex := slices.IndexFunc(lower, func(field string) bool {
			return slices.ContainsFunc(terms, func(term string) bool { return strings.Contains(field, term) })
		})
		rank := max(1, fieldIndex)
		if fieldIndex >= 0 && fieldIndex <= 1 && lower[fieldIndex] == phrase {
			rank = 0
		}
		if fieldIndex >= 0 && ranked.accept(rank) {
			hit.MatchedField = []string{"code", "title", "description", "summary"}[fieldIndex]
			hit.Snippet, hit.Highlights = searchSnippet(fields[fieldIndex], terms)
			ranked.add(rank, hit)
		}
	}
	must(rows.Err())
	return ranked.items(), ranked.count
}

func (a *app) workspaceSearch(ctx context.Context, p actor, o searchOptions, call *callContext) searchResult {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	must(err)
	defer tx.Rollback()
	o.redact = a.searchRedact
	if call == nil {
		require(a.owner(ctx, tx, p), 403, "user access denied")
	} else {
		mid, _ := call.directInput(ctx, tx)
		require(mid != "", 403, "active owner workbench conversation required")
		mask := a.sourceMask(ctx, tx, p.UserID)
		o.redact = func(text string) string { return a.searchRedact(mask.text(text)) }
	}
	result := searchResult{
		Query: o.query, Terms: o.terms, Scope: o.scope,
		Messages: []searchMessage{}, Sessions: []searchSession{}, Tasks: []searchTask{},
		Counts:  map[string]int{"messages": 0, "sessions": 0, "tasks": 0},
		HasMore: map[string]bool{"messages": false, "sessions": false, "tasks": false},
	}
	terms := make([]string, len(o.terms))
	for i, term := range o.terms {
		terms[i] = strings.ToLower(term)
	}
	if o.scope == "all" || o.scope == "messages" {
		result.Messages, result.Counts["messages"] = a.searchMessages(ctx, tx, p.UserID, o, terms)
		result.HasMore["messages"] = result.Counts["messages"] > len(result.Messages)
	}
	if o.scope == "all" || o.scope == "sessions" {
		result.Sessions, result.Counts["sessions"] = a.searchSessions(ctx, tx, p.UserID, o, terms)
		result.HasMore["sessions"] = result.Counts["sessions"] > len(result.Sessions)
	}
	if o.scope == "all" || o.scope == "tasks" {
		result.Tasks, result.Counts["tasks"] = a.searchTasks(ctx, tx, p.UserID, o, terms)
		result.HasMore["tasks"] = result.Counts["tasks"] > len(result.Tasks)
	}
	must(tx.Commit())
	return result
}

func (a *app) searchWorkspace(w http.ResponseWriter, r *http.Request) {
	q := strictQuery(r, "q", "scope", "bot_id", "limit", "connector_kind")
	for _, key := range []string{"scope", "limit", "connector_kind"} {
		require(!q.Has(key) || q.Get(key) != "", 400, "invalid search parameter")
	}
	o := parseSearchOptions(q.Get("q"), q.Get("scope"), q.Get("bot_id"), q.Get("connector_kind"), q.Get("limit"), 50)
	jsonOut(w, 200, a.workspaceSearch(r.Context(), who(r), o, nil))
}

func (a *app) searchWorkspaceTool(ctx context.Context, call callContext, i input) searchResult {
	require(call.pass().direct, 403, "active owner workbench conversation required")
	for k, v := range i {
		switch k {
		case "query", "scope", "bot_id":
			var s string
			require(string(v) != "null" && json.Unmarshal(v, &s) == nil && (k != "scope" || s != ""), 400, "invalid search parameter")
		case "limit":
			var n int
			require(json.Unmarshal(v, &n) == nil && n >= 1 && n <= 10, 400, "invalid search limit")
		default:
			fail(400, "unsupported search parameter")
		}
	}
	o := parseSearchOptions(i.str("query"), i.raw("scope"), i.str("bot_id"), "", string(i["limit"]), 10)
	return a.workspaceSearch(ctx, call.Actor, o, &call)
}
