package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"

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

// Only real Markdown destinations can stand in for selected results.
// Code examples, external images and guessed IDs never add a grant.
func linkedReply(body string, cards []resourceCard) string {
	if len(cards) == 0 {
		return body
	}
	type destination struct {
		url   string
		image bool
	}
	seen := map[destination]bool{}
	if strings.Contains(body, resourceAPI) {
		doc := goldmark.DefaultParser().Parse(text.NewReader([]byte(body)))
		must(ast.Walk(doc, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
			if enter {
				switch v := node.(type) {
				case *ast.Link:
					seen[destination{string(v.Destination), false}] = true
				case *ast.Image:
					seen[destination{string(v.Destination), true}] = true
				}
			}
			return ast.WalkContinue, nil
		}))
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
		rec := loadResource(ctx, t, c.Actor, key)
		card := rec.Card
		require(rec.Session == c.Session && card.Kind == "artifact" && v <= len(card.Versions) && card.Versions[v-1].Status != "cleared" &&
			exists(ctx, t, `SELECT FROM `+visibleMessages+` m WHERE session_id=$1 AND role='assistant' AND status='sent' AND NOT interrupted
			AND queue_input->'resource_refs' @> jsonb_build_object($2::text,$3::int)`, c.Session, key, v), 404, "artifact version not found")
		if src, ok := rec.Artifacts[v]; ok {
			a.artifactHost(ctx, t, c.Actor, src)
		}
		card.Versions = card.Versions[:v]
		changed(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{result_refs}',
			  coalesce(queue_input->'result_refs','{}')||jsonb_build_object($2::text,$3::int)) WHERE id=$1`, mid, key, v)
		out = map[string]any{"message_id": key, "rev": v, "markdown": linkedReply("", []resourceCard{card})}
	})
	return out
}

type resultRefs map[string]int

func selectedResults(ctx context.Context, t *sql.Tx, user, session, turn string, reported []string) []resourceCard {
	var raw []byte
	must(t.QueryRowContext(ctx, `WITH authorized AS (
       SELECT jsonb_object_agg(ref.key,ref.value) AS refs FROM session_messages origin
       CROSS JOIN LATERAL jsonb_each(origin.queue_input->'result_refs') ref
       WHERE origin.queue_input ? 'result_refs' AND (
        (origin.session_id=$2 AND origin.turn_id=$3 AND `+ownerInput+`) OR origin.id IN (
           SELECT c.origin_message_id FROM `+deliveryCards+` c
           WHERE c.user_id=$1 AND c.delivery_session_id=$2 AND c.origin='owner_workbench' AND c.grant_ref IS NULL
           AND (c.turn_id=$3 OR c.origin_message_id=ANY($4::text[]) AND c.kind='receipt' AND c.status='pending')
        )))
       `+resultCards+`(SELECT refs FROM authorized)`+resultSources+`
       AND card->'versions'->(ref.value::int-1)->>'status' IS DISTINCT FROM 'cleared'
       AND (src IS NULL OR r.session_id<>$2 OR r.queue_input->>'activity_turn_id'=$3 OR EXISTS (
         SELECT FROM `+artifactGrants+` g JOIN users u ON (u.id,u.subject)=(g.user_id,g.owner_subject)
         WHERE g.accepting_work AND (g.user_id,g.bot_id,g.session_id)=($1,s.bot_id,$2)
           AND (g.node_id,g.stamp,g.cache_id)=(src->>'node_id',src->>'stamp',src->>'cache_id')))`, user, session, turn, pq.Array(reported)).Scan(&raw))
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
	reply.resources = resultRefs{}
	for _, c := range cards {
		reply.resources[c.ID] = c.Rev
	}
	reply.Text = linkedReply(reply.Text, cards)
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
