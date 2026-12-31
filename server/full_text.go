package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

type unstagedText string

type fullText struct {
	artifactSource
	Length int `json:"length"`
}

func overlong(text string) bool {
	return len(text) > protocol.ChatTextLimit && utf8.RuneCountInString(text) > protocol.ChatTextLimit
}

func textOpening(body string) string {
	opening := make([]rune, 0, 500)
	for _, r := range body {
		opening = append(opening, r)
		if len(opening) == 500 {
			break
		}
	}
	for _, marks := range []string{"\n", "。！？!?."} {
		for i := len(opening) - 1; i >= 299; i-- {
			if strings.ContainsRune(marks, opening[i]) && strings.TrimSpace(string(opening[:i+1])) != "" {
				return string(opening[:i+1])
			}
		}
	}
	if strings.TrimSpace(string(opening)) == "" {
		if trimmed := strings.TrimSpace(body); trimmed != "" {
			return textOpening(trimmed)
		}
	}
	return string(opening)
}

// A fresh, single-message generation is never a session-cache grant.
// Once claimed, it lives with the message, even after the Pai moves.
func (a *app) stageFullText(ctx context.Context, p actor, x *hostTurn, body string) fullText {
	src := fullText{artifactSource: artifactSource{Node: x.n.host.node, Bot: x.frame.BotID, Session: x.frame.SessionID, Cache: id(), File: "history-" + id() + ".txt", Hash: digest(body)}, Length: utf8.RuneCountInString(body)}
	require(x.n.sessionArtifacts && x.n.chatUploads, 409, "UNSUPPORTED: host update required")
	err := a.db.QueryRowContext(ctx, `SELECT extract(epoch FROM created_at)::text FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3 AND connection_id=$4 AND online`, p.UserID, p.Subject, src.Node, x.n.generation).Scan(&src.Stamp)
	mustUnlessNoRows(err)
	require(err == nil, 409, "NODE_OFFLINE: device offline")
	ok := false
	defer func() {
		if !ok {
			a.retireUnclaimed(p, src)
		}
	}()
	src.request(ctx, p, x.n, "put_artifact", []byte(body))
	ok = true
	return src
}

// Both owner chat and public device conclusions compute their final text
// inside a transaction. Roll it back before writing the original, then
// revalidate the turn, visibility and final digest in the same commit path.
func (a *app) commitPublicReply(x *hostTurn, reply *chatModelReply, commit func()) {
	reply.original = &fullText{}
	for attempt := 0; ; attempt++ {
		failure := func() (v any) {
			defer func() { v = recover() }()
			commit()
			return nil
		}()
		if failure == nil {
			return
		}
		body, ok := failure.(unstagedText)
		if !ok || attempt >= 3 {
			panic(failure)
		}
		src := a.stageFullText(context.Background(), x.call.Actor, x, string(body))
		defer a.retireUnclaimed(x.call.Actor, src)
		reply.original = &src
	}
}

// Admission can lose a race to a duplicate intent, a stop, or a host move.
// Recheck the reference in case the database committed but the ACK was lost.
func (a *app) retireUnclaimed(p actor, src fullText) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var key string
	err := a.db.QueryRowContext(ctx, `INSERT INTO host_bot_cleanup(user_id,node_id,bot_id)
 SELECT $1,$2,$3 WHERE NOT EXISTS (SELECT FROM session_messages WHERE session_id=$4 AND queue_input#>>'{full_text,cache_id}'=$5)
 ON CONFLICT DO NOTHING RETURNING bot_id`, p.UserID, src.Node, src.Bot+":"+src.Session+":"+src.Cache, src.Session, src.Cache).Scan(&key)
	mustUnlessNoRows(err)
	if err == nil {
		// Reclaim only the newly queued generation, not other pending work.
		// Without a host acknowledgement it stays queued for retry.
		a.cleanupDirectory(ctx, p.UserID, src.Node, key)
	}
}

func retireFullText(ctx context.Context, t *sql.Tx, user, bot, session, message string) {
	exec(ctx, t, `INSERT INTO host_bot_cleanup(user_id,node_id,bot_id)
 SELECT s.user_id,m.queue_input#>>'{full_text,node_id}',s.bot_id||':'||s.id||':'||(m.queue_input#>>'{full_text,cache_id}')
 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id
 WHERE s.user_id=$1 AND ($2='' OR s.bot_id=$2) AND ($3='' OR s.id=$3) AND ($4='' OR m.id=$4) AND m.queue_input ? 'full_text'
 ON CONFLICT DO NOTHING`, user, bot, session, message)
}

func (a *app) fullTextHost(ctx context.Context, p actor, src fullText) *nodeConn {
	requireDeviceWork(ctx, a.db, p.UserID, src.Node)
	var generation string
	var online bool
	err := a.db.QueryRowContext(ctx, `SELECT coalesce(connection_id,''),online FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3 AND extract(epoch FROM created_at)::text=$4`, p.UserID, p.Subject, src.Node, src.Stamp).Scan(&generation, &online)
	mustUnlessNoRows(err)
	require(err == nil, 403, topicDenied)
	n := a.connectedResource(p.UserID, src.Node, generation, online)
	require(n.sessionArtifacts && n.host != nil && n.host.actor.UserID == p.UserID && n.host.node == src.Node, 409, "UNSUPPORTED: host update required")
	return n
}

func (a *app) loadFullText(ctx context.Context, p actor, src fullText) string {
	return src.read(ctx, p, a.fullTextHost(ctx, p, src))
}

func (src fullText) read(ctx context.Context, p actor, n *nodeConn) string {
	body := string(src.request(ctx, p, n, "read_artifact", nil))
	require(digest(body) == src.Hash, 409, "FILE_CHANGED: original changed")
	return body
}

// Authorize with the existing context/topic query on both sides of the RPC.
// Never hold the account lock while waiting for the source computer.
type textReads struct {
	loaded  map[fullText]string
	pending []fullText
	// Search retries reauthorize hits and pending originals, then resume
	// below the last examined position instead of replaying every miss.
	before  int64
	recheck []string
	offline map[[2]string]bool
}

func (reads *textReads) resolve(preview string, raw []byte) string {
	body, _ := reads.original(preview, raw)
	return body
}

func (reads *textReads) original(preview string, raw []byte) (string, fullText) {
	var src fullText
	if len(raw) == 0 {
		return preview, src
	}
	must(json.Unmarshal(raw, &src))
	if body := reads.loaded[src]; body != "" {
		return body, src
	}
	if !reads.offline[[2]string{src.Node, src.Stamp}] {
		reads.pending = append(reads.pending, src)
	}
	return "", src
}

func (reads *textReads) load(ctx context.Context, a *app, p actor, src fullText) {
	// Only a context search may skip an offline device generation. Direct
	// reads, revoked access, paused devices and changed files still fail.
	if reads.offline != nil {
		key := [2]string{src.Node, src.Stamp}
		if reads.offline[key] {
			return
		}
		defer func() {
			if v := recover(); v != nil {
				if e, ok := v.(apiError); !ok || e.status != 409 || !strings.HasPrefix(e.message, "NODE_OFFLINE:") {
					panic(v)
				}
				reads.offline[key] = true
			}
		}()
	}
	reads.loaded[src] = a.loadFullText(ctx, p, src)
}

func (a *app) readWithOriginals(ctx context.Context, p actor, fn func(*sql.Tx, *textReads)) {
	reads := &textReads{loaded: make(map[fullText]string)}
	for {
		reads.pending = nil
		tx(ctx, a.db, func(t *sql.Tx) { fn(t, reads) })
		if len(reads.pending) == 0 {
			return
		}
		for _, src := range reads.pending {
			reads.load(ctx, a, p, src)
		}
	}
}

func (a *app) messageFullText(w http.ResponseWriter, r *http.Request) {
	ctx, p := r.Context(), who(r)
	session, mid := safeID(r.PathValue("id")), safeID(r.PathValue("message"))
	w.Header().Set("Cache-Control", "private, no-store")
	a.requireOwner(r)
	source := func() fullText {
		bot := lookupConversationBot(ctx, a.db, p, session, internalConversation)
		require(bot != "", 403, topicDenied)
		var raw []byte
		err := a.db.QueryRowContext(ctx, `SELECT queue_input->'full_text' FROM `+visibleMessages+` m WHERE session_id=$1 AND id=$2 AND NOT queue_input ?| array['canceling','sensitive']`, session, mid).Scan(&raw)
		mustUnlessNoRows(err)
		var src fullText
		require(err == nil && json.Unmarshal(raw, &src) == nil && src.Bot == bot && src.Session == session, 403, topicDenied)
		return src
	}
	src := source()
	body := a.loadFullText(ctx, p, src)
	require(time.Now().Before(p.Expires) && source() == src, 403, topicDenied)
	jsonOut(w, 200, map[string]string{"content": body})
}
