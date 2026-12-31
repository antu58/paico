package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/lib/pq"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const resourceAPI = "/api/v1/message-resources/"

type resourceLink struct {
	name, url string
	image     bool
}

var markdownLabel = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "*", "\\*", "_", "\\_", "`", "\\`", "<", "\\<", ">", "\\>")

func (l resourceLink) markdown() string {
	label := markdownLabel.Replace(l.name)
	prefix := ""
	if l.image {
		prefix = "!"
	}
	return prefix + "[" + label + "](" + l.url + ")"
}

func (c resourceCard) links() []resourceLink {
	base := resourceAPI + c.ID
	if c.Kind == "artifact" {
		v := c.Versions[len(c.Versions)-1]
		url := base + "/versions/" + strconv.Itoa(v.Version)
		page := resourceLink{v.Name, url, false}
		if v.Timeline != nil {
			return []resourceLink{{v.Name, url + "#cover", true}, {v.Timeline.Unit, url + "#chart", true}, page}
		}
		return []resourceLink{page}
	}
	var links []resourceLink
	for _, item := range c.Items {
		links = append(links, resourceLink{item.Name, base + "/files/" + item.ID, item.Preview == "image"})
	}
	return links
}

// Keep joiners in prose and other URLs; only repair local Markdown targets.
var markdownTarget = regexp.MustCompile(`\]\(\s*<?[^\s<>()]+`)
var zeroWidth = strings.NewReplacer("\u200b", "", "\u200c", "", "\u200d", "", "\ufeff", "")

func cleanResourceLinks(body string) string {
	if !strings.ContainsAny(body, "\u200b\u200c\u200d\ufeff") {
		return body
	}
	return markdownTarget.ReplaceAllStringFunc(body, func(target string) string {
		clean := zeroWidth.Replace(target)
		if strings.HasPrefix(strings.TrimLeft(clean[2:], " \t\r\n<"), resourceAPI) {
			return clean
		}
		return target
	})
}

// Only real Markdown destinations can stand in for selected results.
func linkedReply(body string, cards []resourceCard) string {
	body = cleanResourceLinks(body)
	seen, _ := replyReferences(body)
	return appendLinks(body, cards, seen)
}

type destination struct {
	url   string
	image bool
}

func appendLinks(body string, cards []resourceCard, seen map[destination]bool) string {
	if len(cards) == 0 {
		return body
	}
	// Timed frames are consumed by the cover and chart. Never append the
	// entire sequence as duplicate photographs below the answer.
	frames := map[string]bool{}
	for _, card := range cards {
		if n := len(card.Versions); n > 0 {
			if series := card.Versions[n-1].Timeline; series != nil {
				for _, p := range series.Points {
					frames[p.Image] = true
				}
			}
		}
	}
	parts := []string{}
	if strings.TrimSpace(body) != "" {
		parts = append(parts, body)
	}
	for _, card := range cards {
		for i, link := range card.links() {
			if card.Kind == "files" && link.image && frames[card.Items[i].ID] {
				continue
			}
			if !seen[destination{link.url, link.image}] {
				parts = append(parts, link.markdown())
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// A private result manifest is attached to the authorizing turn, never
// parsed from model text. Only the exact reply gets a public projection.
const resultCards = `SELECT jsonb_agg(CASE WHEN card->>'kind'='artifact' THEN
 card||jsonb_build_object('rev',ref.value::int,'versions',jsonb_build_array(card->'versions'->(ref.value::int-1)))
 || CASE WHEN card->'versions'->(ref.value::int-1)->>'status'='cleared' THEN '{"status":"cleared"}'::jsonb ELSE '{}' END
 ELSE card END ORDER BY r.created_at,r.id)
 FROM jsonb_each_text(`
const resultSources = `) ref JOIN session_messages r ON r.id=ref.key
 JOIN bot_sessions s ON s.id=r.session_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 CROSS JOIN LATERAL (SELECT r.queue_input->'resource_card' AS card,r.queue_input->'artifact_sources'->ref.value AS src) data
 WHERE s.user_id=$1 AND s.activated_at IS NOT NULL AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL
 AND r.role='assistant' AND r.status='sent' AND NOT r.interrupted AND card->>'status' IS DISTINCT FROM 'cleared'
 AND (card->>'kind'='files' OR card->>'kind'='artifact' AND card->'versions'->(ref.value::int-1) IS NOT NULL)
 AND ` + workbenchSession

// An explicit reference may reuse a delivered version, not an unpublished
// draft or another topic's result. Image links carry no file or worker grant.
func (a *app) relinkResource(ctx context.Context, c callContext, i input) map[string]any {
	user := c.Actor.UserID
	var out map[string]any
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		mid, _ := c.directInput(ctx, t)
		require(mid != "", 403, "owner input expired")
		if key := i.str("attachment_id"); key != "" {
			argument(len(i) == 1, 400, argInvalidCombination, "use attachment_id alone")
			var name string
			err := t.QueryRowContext(ctx, `SELECT a.filename FROM session_attachments a JOIN `+visibleMessages+` origin
			  ON (origin.session_id,origin.id)=(a.session_id,a.message_id)
			  WHERE a.user_id=$1 AND a.session_id=$2 AND a.id=$3 AND a.kind='image' AND NOT a.deleting AND `+ownerHistorySource, user, c.Session, key).Scan(&name)
			require(err != sql.ErrNoRows, 404, "image not found")
			must(err)
			out = map[string]any{"attachment_id": key, "markdown": resourceLink{name, "/api/v1/attachments/" + key + "/content", true}.markdown()}
			return
		}
		key, v := i.str("message_id"), int(i.integer("version"))
		matches := publishedVersions(ctx, t, user, c.Session, resultRefs{key: v})
		require(len(matches) == 1 && matches[0].Version == v, 404, "artifact version not found")
		card := a.publishedArtifact(ctx, t, c.Actor, c.Session, key, v, false)
		changed(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{result_refs}',
			  coalesce(queue_input->'result_refs','{}')||jsonb_build_object($2::text,$3::int)) WHERE id=$1`, mid, key, v)
		out = map[string]any{"message_id": key, "rev": v, "markdown": linkedReply("", []resourceCard{card})}
	})
	return out
}

type resultRefs map[string]int

// Only canonical work paths, never bare IDs or guessed filenames.
var artifactURL = regexp.MustCompile(`^` + resourceAPI + `([0-9a-f]{32})(?:/versions/([1-9][0-9]*))?$`)

func replyReferences(body string) (map[destination]bool, resultRefs) {
	if !strings.Contains(body, resourceAPI) {
		return nil, nil
	}
	raw := []byte(body)
	seen, refs := map[destination]bool{}, resultRefs{}
	add := func(s string) {
		if m := artifactURL.FindStringSubmatch(s); m != nil {
			if m[2] == "" && refs[m[1]] == 0 {
				refs[m[1]] = 0
			} else if v, err := strconv.Atoi(m[2]); err == nil {
				refs[m[1]] = v
			}
		}
	}
	doc := goldmark.DefaultParser().Parse(text.NewReader(raw))
	must(ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if enter {
			switch v := n.(type) {
			case *ast.Link:
				url := string(v.Destination)
				seen[destination{url, false}] = true
				add(url)
				return ast.WalkSkipChildren, nil
			case *ast.Image:
				seen[destination{string(v.Destination), true}] = true
				return ast.WalkSkipChildren, nil
			case *ast.CodeSpan:
				return ast.WalkSkipChildren, nil
			case *ast.Text:
				for _, word := range strings.FieldsFunc(string(v.Segment.Value(raw)), func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("，。；：、（）,;()", r) }) {
					add(word)
				}
			}
		}
		return ast.WalkContinue, nil
	}))
	return seen, refs
}

type publication struct {
	ID, Subject string
	Version     int
}

// An unversioned path selects the latest delivered version, not the latest draft.
// Resolve the whole set before looking up any device grants.
func publishedVersions(ctx context.Context, t *sql.Tx, user, session string, want resultRefs) []publication {
	var matches []publication
	must(json.Unmarshal(many(ctx, t, `SELECT r.id,u.subject,max(pub.value::int) AS version
 FROM `+visibleMessages+` m JOIN bot_sessions s ON s.id=m.session_id JOIN users u ON u.id=s.user_id
 CROSS JOIN LATERAL jsonb_each_text(m.queue_input->'resource_refs') pub
 JOIN session_messages r ON r.id=pub.key AND r.session_id=m.session_id
 WHERE s.user_id=$1 AND s.id=$2 AND m.role='assistant' AND m.status='sent' AND NOT m.interrupted
 AND m.history_audience='' AND NOT m.webhook_origin AND m.queue_input ? 'resource_refs' AND r.queue_input#>>'{resource_card,kind}'='artifact'
 AND $3::jsonb->>pub.key IN ('0',pub.value)
 GROUP BY r.id,u.subject ORDER BY r.id`, user, session, string(mustJSON(want))), &matches))
	return matches
}

func (a *app) linkPublished(ctx context.Context, t *sql.Tx, user, session, body string, refs resultRefs) (string, resultRefs) {
	body = cleanResourceLinks(body)
	seen, want := replyReferences(body)
	for key := range refs {
		delete(want, key)
	}
	if len(want) == 0 {
		return body, refs
	}
	var cards []resourceCard
	for _, m := range publishedVersions(ctx, t, user, session, want) {
		card := a.publishedArtifact(ctx, t, actor{UserID: user, Subject: m.Subject}, session, m.ID, m.Version, true)
		if card.ID == "" {
			continue
		}
		if refs == nil {
			refs = resultRefs{}
		}
		refs[m.ID] = m.Version
		cards = append(cards, card)
	}
	return appendLinks(body, cards, seen), refs
}

func (a *app) publishedArtifact(ctx context.Context, t *sql.Tx, p actor, session, key string, v int, optional bool) resourceCard {
	if optional {
		// An unavailable link must not discard the rest of the reply.
		defer func() {
			switch e := recover().(type) {
			case nil, apiError, devicePaused:
			default:
				panic(e)
			}
		}()
	}
	rec := loadResource(ctx, t, p, key)
	card := rec.Card
	require(rec.Session == session && card.Kind == "artifact" && v > 0 && v <= len(card.Versions) && card.Versions[v-1].Status != "cleared", 404, "artifact version not found")
	if src, ok := rec.Artifacts[v]; ok {
		require(src.Session == rec.Session, 403, "artifact source mismatch")
		a.artifactHost(ctx, t, p, src)
	} else {
		require(exists(ctx, t, "SELECT FROM artifact_versions WHERE user_id=$1 AND message_id=$2 AND version=$3", p.UserID, key, v), 404, "artifact version not found")
	}
	card.Versions = card.Versions[:v]
	return card
}

// A returned work keeps its source topic's grant, even across a peer relay.
const liveResults = resultSources + `
       AND card->'versions'->(ref.value::int-1)->>'status' IS DISTINCT FROM 'cleared'
       AND (src IS NULL OR EXISTS (
         SELECT FROM ` + artifactGrants + ` g JOIN users u ON (u.id,u.subject)=(g.user_id,g.owner_subject)
         WHERE g.accepting_work AND (g.user_id,g.bot_id,g.session_id)=($1,s.bot_id,r.session_id)
           AND (g.node_id,g.stamp,g.cache_id)=(src->>'node_id',src->>'stamp',src->>'cache_id')))`

// The acknowledgment covers the versions actually linked in that answer,
// not future work added to the same anchor. Apply the same delta at release.
const unreportedResults = `CROSS JOIN LATERAL jsonb_each(origin.queue_input->'result_refs') ref
 LEFT JOIN session_messages sent ON (sent.session_id,sent.id)=(origin.session_id,origin.queue_input->>'reported_by')
 WHERE sent.queue_input->'resource_refs'->ref.key IS DISTINCT FROM ref.value`

func selectedResults(ctx context.Context, t *sql.Tx, user, session, turn string, reported []string) []resourceCard {
	var raw []byte
	must(t.QueryRowContext(ctx, `WITH authorized AS (
       SELECT jsonb_object_agg(ref.key,ref.value) AS refs FROM session_messages origin
       `+unreportedResults+`
       AND origin.queue_input ? 'result_refs' AND (
        (origin.session_id=$2 AND origin.turn_id=$3 AND `+ownerInput+`) OR origin.id IN (
           SELECT c.origin_message_id FROM `+deliveryCards+` c
           WHERE c.user_id=$1 AND c.delivery_session_id=$2 AND c.origin='owner_workbench' AND c.grant_ref IS NULL
           AND (c.turn_id=$3 OR c.origin_message_id=ANY($4::text[]) AND c.kind='receipt' AND c.status='pending')
        )))
       `+resultCards+`(SELECT refs FROM authorized)`+liveResults, user, session, turn, pq.Array(reported)).Scan(&raw))
	var cards []resourceCard
	if raw != nil {
		must(json.Unmarshal(raw, &cards))
	}
	return cards
}

func (reply *chatModelReply) linkResults(ctx context.Context, t *sql.Tx, user, session, turn string) {
	cards := selectedResults(ctx, t, user, session, turn, reply.reported)
	if len(cards) == 0 {
		return
	}
	reply.resources = cardRefs(cards)
	reply.beforeLinks = reply.Text
	reply.Text = linkedReply(reply.Text, cards)
}

func cardRefs(cards []resourceCard) resultRefs {
	refs := resultRefs{}
	for _, c := range cards {
		refs[c.ID] = c.Rev
	}
	return refs
}

// Return only the files selected by this completed assignment. A nested
// receipt contributes to its waiting parent, never to a neighboring turn.
func returnResults(ctx context.Context, t *sql.Tx, user, key string) {
	exec(ctx, t, `UPDATE session_messages dst SET queue_input=jsonb_set(dst.queue_input,'{result_refs}',
        coalesce(dst.queue_input->'result_refs','{}') || (src.queue_input->'result_refs'))
        FROM task_cards c JOIN session_messages src ON src.id=c.origin_message_id
        JOIN task_cards next ON next.user_id=c.user_id AND next.root_id=c.root_id
         AND (c.kind='request' AND c.need_callback AND next.reply_to_card_id=c.id AND next.status='pending'
           OR c.kind='receipt' AND next.id=c.parent_id AND next.status='running')
        WHERE c.user_id=$1 AND c.id=$2 AND c.status='done' AND c.origin='owner_workbench' AND c.grant_ref IS NULL
        AND src.queue_input ? 'result_refs' AND dst.id=next.origin_message_id`, user, key)
}
