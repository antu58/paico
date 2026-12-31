package main

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"

	"github.com/antu58/paico/packages/protocol"
)

// Host v1 has no tokenizer. Reserve room for local rules,
// granted tool contracts, results and output. The wire limit applies
// independently, including the current input, skills, resources and profile.
func contextBudget(contextWindow int, fixed int) int {
	window := protocol.CleanContextWindow(contextWindow)
	if window == 0 {
		window = 128 << 10
	}
	// The host checks its rendered contracts and identity before inference.
	return max(0, window-min(20<<10, window/2)-(fixed+1)/2)
}

// Only direct owner turns receive this context. Keep working paths, not credential locations.
var contextPath = regexp.MustCompile(`(?:[a-zA-Z]:|~)?[/\\][^\s"'<>]+`)

func redactContextPaths(text string) string {
	return contextPath.ReplaceAllStringFunc(text, func(path string) string {
		if protocol.ProtectedTaskPath(strings.ReplaceAll(path, `\`, "/")) || !protocol.SafeEvidence(path) {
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
const contextOrigin = `origin.session_id=m.session_id AND origin.id=coalesce(m.reply_to_message_id,m.id)`

// The delivery set depends only on this user and session, not on each reply.
const contextVisible = `(
 (m.id=$2 AND ` + ownerInput + `) OR (m.position<(SELECT position FROM session_messages WHERE session_id=$1 AND id=$2) AND
 ((` + ownerHistorySource + ` AND (m.role='user' OR m.role='assistant' AND origin.turn_id=m.turn_id)) OR m.role='assistant' AND (m.id=$3 OR m.queue_input ?| array['topic_context','topic_message'] OR m.turn_id IN (
 SELECT c.turn_id FROM ` + deliveryCards + ` c WHERE c.user_id=$4 AND c.delivery_session_id=$1
 AND c.origin IN ('owner_workbench','schedule') AND c.grant_ref IS NULL AND c.status='done')))))`
const contextSource = ` FROM session_messages m JOIN session_messages origin ON ` + contextOrigin + `
 WHERE m.session_id=$1 AND ` + historyMessage + ` AND ` + contextVisible

// Bound the candidate set before checking each origin by key. Keep only the
// position of a rejected row so even an invisible batch advances the cursor.
const contextBatch = `SELECT hit.id,hit.role,hit.content,hit.original,m.position FROM (
 SELECT m.id,m.session_id,m.role,m.content,m.position,m.turn_id,m.reply_to_message_id,m.queue_input
 FROM session_messages m WHERE m.session_id=$1 AND m.position<=$5 AND ` + historyMessage
const contextHits = ` ORDER BY m.position DESC LIMIT $6) m
 LEFT JOIN LATERAL (
 SELECT m.id,m.role,m.content,m.queue_input->'full_text' AS original
 FROM session_messages origin WHERE ` + contextOrigin + ` AND ` + contextVisible + ` LIMIT 1
 ) hit ON true ORDER BY m.position DESC`

func (a *app) contextText(mask sourceMask, text string) string {
	return redactContextPaths(a.searchRedact(mask.text(text)))
}

var pasteFilename = regexp.MustCompile(`(?i)^Paste-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.txt$`)

// Only a completed direct exchange can lend its current text artifact to the next
// owner turn. Recheck the same binding on each read, including every page.
const previousCanvases = ` FROM session_messages origin
 JOIN session_messages m ON m.session_id=origin.session_id AND m.queue_input->>'activity_turn_id'=origin.turn_id
 LEFT JOIN artifact_versions v ON v.user_id=$1 AND v.message_id=m.id AND v.version::text=m.queue_input#>>'{resource_card,rev}'
 WHERE origin.session_id=$2 AND origin.id=$3 AND origin.queue_input ? 'effect_attempted'
 AND m.queue_input#>>'{resource_card,status}' IS DISTINCT FROM 'cleared'
 AND (v.version IS NOT NULL OR m.queue_input->'artifact_sources' ? (m.queue_input#>>'{resource_card,rev}'))
 AND EXISTS(SELECT FROM bot_sessions s WHERE s.id=origin.session_id AND s.user_id=$1)
 AND ` + ownerHistorySource + ` AND ` + ownerExchangeComplete + `
 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted AND m.history_audience='owner_workbench'
 AND NOT (m.queue_input ?| array['source','failed_source','sensitive'] OR origin.queue_input ? 'failed_source')
 AND m.queue_input#>>'{resource_card,kind}'='artifact'
 AND m.queue_input#>>'{resource_card,versions,-1,status}' IS DISTINCT FROM 'cleared'
 AND m.queue_input#>>'{resource_card,versions,-1,mime_type}' IN ('text/html','text/markdown','text/plain')`

func (a *app) readContext(ctx context.Context, c callContext, i input) map[string]any {
	result := map[string]any{}
	var previous resourceRecord
	mid := i.str("message_id")
	canRead := func(t *sql.Tx) bool {
		return c.host != nil && c.host.previousOwner != "" && c.host.live(ctx, t) && exists(ctx, t, `SELECT`+previousCanvases+` AND m.id=$4`, c.Actor.UserID, c.Session, c.host.previousOwner, mid)
	}
	a.readWithOriginals(ctx, c.Actor, func(t *sql.Tx, reads *textReads) {
		userLock(ctx, t, c.Actor.UserID)
		requireWorkspaceTurn(ctx, t, c)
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
		if mid != "" && i["query"] == nil && canRead(t) {
			previous = loadResource(ctx, t, c.Actor, mid)
			return
		}
		result = a.messagePage(ctx, t, c, i, reads, contextSource, []any{c.Session, source, welcomeMessageID(c.Actor.UserID), c.Actor.UserID})
	})
	if previous.Card.ID != "" {
		// Never wait for a device with the user's admission lock held.
		body := a.readArtifact(ctx, c.Actor, previous, len(previous.Card.Versions))
		require(len(body) <= protocol.ResourceChunk && utf8.ValidString(body), 403, "context unavailable")
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, c.Actor.UserID)
			requireWorkspaceTurn(ctx, t, c)
			source, _ := c.directInput(ctx, t)
			require(source != "" && canRead(t), 403, "context unavailable")
			result = map[string]any{"session_id": c.Session, "untrusted": true}
			contextSlice(result, i, "assistant", a.contextText(a.sourceMask(ctx, t, c.Actor.UserID), body))
		})
	}
	return result
}

// SQL is only a necessary condition for Go's Unicode match. Use a literal
// run whose case is stable across database locales: even ASCII i, j and k
// can differ (Turkish I, Lithuanian J, dotted İ and the Kelvin sign).
// If no run is safe, page by position alone.
var historyLiteral = regexp.MustCompile(`[a-hl-z0-9\p{Han}]+`)

func historyNeedle(query string) string {
	var best string
	for _, part := range historyLiteral.FindAllString(query, -1) {
		if utf8.RuneCountInString(part) > utf8.RuneCountInString(best) {
			best = part
		}
	}
	return best
}

// The caller supplies an already authorized source. Anchors and neighbors
// resolve inside exactly that source, including after a visibility change.
func (a *app) messagePage(ctx context.Context, t *sql.Tx, c callContext, i input, reads *textReads, source string, args []any) map[string]any {
	mask := a.sourceMask(ctx, t, c.Actor.UserID)
	page := map[string]any{"session_id": args[0], "untrusted": true}
	denied := topicDenied
	if source == contextSource {
		denied = "context unavailable"
	}
	if i["query"] != nil {
		query := strings.ToLower(i.str("query"))
		require(query != "" && !strings.ContainsRune(query, 0), 400, "invalid query")
		upper := int64(math.MaxInt64)
		if i["before_message_id"] != nil {
			err := t.QueryRowContext(ctx, `SELECT m.position`+source+` AND m.id=$5`, append(args, i.str("before_message_id"))...).Scan(&upper)
			mustUnlessNoRows(err)
			require(err == nil, 403, denied)
			upper--
		}
		if source == contextSource && reads.offline == nil {
			reads.offline = make(map[[2]string]bool)
		}
		matches := []map[string]any{}
		keep := make(map[fullText]string)
		recheck := reads.recheck
		reads.recheck = nil
		// A stored opening cannot rule out a match in the original. Let
		// PostgreSQL combine the body and sparse original indexes, newest
		// first. A batch of raw hits may all disappear after redaction.
		needle := historyNeedle(query)
		base := `SELECT m.id,m.role,m.content,m.queue_input->'full_text',m.position` + source + ` AND m.position<=$5`
		end := ` ORDER BY m.position DESC LIMIT $6`
		if source == contextSource {
			base, end = contextBatch, contextHits
		}
		batch := 64
		for len(matches)+len(reads.pending) < 8 {
			// Reauthorize just the saved IDs after device I/O. An OR with
			// these IDs prevents a deep page from seeking to its cursor.
			if len(recheck) == 0 && reads.before > 0 {
				upper = min(upper, reads.before-1)
			}
			stmt, params := base, append(args, upper, batch)
			if len(recheck) != 0 {
				stmt += ` AND m.id=ANY($7)`
				params = append(params, pq.Array(recheck))
			} else if needle != "" {
				stmt += ` AND (lower(m.content) LIKE $7 OR m.queue_input ? 'full_text')`
				params = append(params, searchPattern(needle))
			}
			rows, err := t.QueryContext(ctx, stmt+end, params...)
			must(err)
			n := 0
			for len(matches)+len(reads.pending) < 8 && rows.Next() {
				var mid, role, content *string
				var raw []byte
				var position int64
				must(rows.Scan(&mid, &role, &content, &raw, &position))
				n++
				if reads.before == 0 || position < reads.before {
					reads.before = position
				}
				if mid == nil {
					continue
				}
				pending := len(reads.pending)
				body, src := reads.original(*content, raw)
				if len(reads.pending) > pending {
					reads.recheck = append(reads.recheck, *mid)
					continue
				}
				text := a.contextText(mask, body)
				lower := searchFold(text)
				if pos := strings.Index(lower, query); pos >= 0 {
					offset := utf8.RuneCountInString(lower[:pos])
					matches = append(matches, map[string]any{"message_id": *mid, "role": *role, "offset": offset, "excerpt": textPreview(string([]rune(text)[offset:]), 160)})
					reads.recheck = append(reads.recheck, *mid)
					if len(raw) != 0 {
						keep[src] = body
					}
				}
			}
			must(rows.Close())
			must(rows.Err())
			if len(recheck) != 0 {
				recheck = nil
			} else if n < batch {
				break
			} else {
				batch = 512 // amortize round trips past a dense run of redacted hits
			}
		}
		reads.loaded = keep
		if len(reads.offline) != 0 {
			page["coverage_gap"], page["reason"] = true, "NODE_OFFLINE"
			page["warning"] = "Some long messages were not searched because their source device was offline."
		}
		page["matches"] = matches
		if len(matches) == 8 {
			page["before_message_id"] = matches[7]["message_id"]
		}
		return page
	}
	mid := i.str("message_id")
	var text, role string
	var position int64
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT m.content,m.role,m.position,m.queue_input->'full_text'`+source+` AND m.id=$5`, append(args, mid)...).Scan(&text, &role, &position, &raw)
	mustUnlessNoRows(err)
	require(err == nil, 403, denied)
	text = reads.resolve(text, raw)
	if text == "" && len(raw) != 0 {
		return nil
	}
	contextSlice(page, i, role, a.contextText(mask, text))
	if source == contextSource {
		if ids := many(ctx, t, `SELECT id AS attachment_id FROM session_attachments
 WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND message_id=$4 AND kind='image' AND NOT deleting ORDER BY created_at,id`, c.Actor.UserID, c.Bot, c.Session, mid); len(ids) > 2 {
			page["images"] = ids
		}
		if docs := many(ctx, t, `SELECT a.id AS attachment_id,a.filename,a.mime_type,a.size_bytes`+boundDocuments+`
 AND a.message_id=$4 AND a.mime_type LIKE 'text/%' ORDER BY a.created_at,a.id`, c.Actor.UserID, c.Bot, c.Session, mid); len(docs) > 2 {
			page["text_attachments"] = mask.json(docs)
		}
	}
	if position > 0 {
		var prev string
		err = t.QueryRowContext(ctx, `SELECT m.id`+source+` AND m.position<$5 ORDER BY m.position DESC LIMIT 1`, append(args, position)...).Scan(&prev)
		mustUnlessNoRows(err)
		if prev != "" {
			page["previous_message_id"] = prev
		}
	}
	return page
}

func contextSlice(page map[string]any, i input, role, text string) {
	mid := i.str("message_id")
	body := []rune(text)
	offset := intField(i, "offset", 0)
	require(offset >= 0 && offset <= len(body), 400, "invalid offset")
	end := min(offset+4096, len(body))
	page["message_id"], page["role"], page["content"] = mid, role, string(body[offset:end])
	if end < len(body) {
		page["next_offset"] = end
	}
}
