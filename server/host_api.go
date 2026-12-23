package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

func (a *app) prepareTarget(ctx context.Context, q querier, p actor, node string) (*nodeConn, string) {
	h := a.hosts(ctx, q, p)[node]
	switch {
	case h == nil:
		if exists(ctx, q, `SELECT FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3`, p.UserID, p.Subject, node) {
			return nil, "HOST_UNSUPPORTED"
		}
		return nil, "HOST_NOT_FOUND"
	case !h.Online:
		return nil, "PAI_HOST_OFFLINE"
	case !h.project().Ready:
		return nil, "HOST_AGENT_UNAVAILABLE"
	}
	return h.conn, ""
}
func (a *app) preparePai(ctx context.Context, p actor, node, bot string) (*nodeConn, string) {
	n, code := a.prepareTarget(ctx, a.db, p, node)
	if code != "" {
		return nil, code
	}
	var ready protocol.PaiPreparedPayload
	code = n.askHost(ctx, protocol.Message{Type: protocol.PaiPrepare, ConnectionID: n.generation, RequestID: id(), BotID: bot, HostEpoch: 1, Payload: mustJSON(protocol.PaiPreparePayload{})}, protocol.PaiPrepared, protocol.TurnOfferTimeout, &ready)
	if code == "" && !ready.OK {
		code = "HOST_STORAGE_UNAVAILABLE"
		if ready.Code == "HOST_AGENT_UNAVAILABLE" {
			code = ready.Code
		}
	}
	return n, code
}
func (a *app) firstPai(w http.ResponseWriter, r *http.Request) {
	a.createHosted(w, r, readInputLimit(w, r, 2048+maxJellyAvatar), true)
}
func (a *app) createHosted(w http.ResponseWriter, r *http.Request, i input, first bool) {
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	name, node := i.str("name"), i.raw("host_node_id")
	identity := []string{name, node}
	firstAvatar := ellaAvatarID
	if _, ok := i["avatar"]; first && ok {
		firstAvatar = selectableAvatar(i.str("avatar"), true)
		identity = append(identity, firstAvatar)
	}
	if first && (len(i) != len(identity) || firstAvatar == "" || name == "" || len([]rune(name)) > 60 || strings.IndexFunc(i.raw("name"), unicode.IsControl) >= 0 || r.URL.RawQuery != "") {
		panic(hostError{"INVALID_INPUT", node, false})
	}
	bot := id()
	receipt := intentReceipt{user: p.UserID, bot: bot, scope: "first-pai", key: "first", fingerprint: digest(string(mustJSON(identity)))}
	var status int
	var result map[string]any
	check := func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "user access revoked")
		o := a.hosts(ctx, t, p).onboarding(ctx, t, p)
		if !first {
			if o.FirstBotID == nil {
				panic(hostError{"FIRST_PAI_REQUIRED", node, false})
			}
			return
		}
		if o.FirstBotID == nil {
			return
		}
		key := *o.FirstBotID
		if !exists(ctx, t, `SELECT FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND session_id IS NULL AND scope='first-pai' AND intent_key='first' AND request_hash=$3`, p.UserID, key, receipt.fingerprint) {
			status = 409
			result = map[string]any{"code": "FIRST_PAI_EXISTS", "error": "首派已创建", "first_bot_id": key}
			return
		}
		status = 200
		result = map[string]any{"bot": a.hostBot(ctx, t, p, key), "session_id": o.FirstSessionID, "replayed": true}
	}
	tx(ctx, a.db, check)
	if result != nil {
		jsonOut(w, status, result)
		return
	}
	if !validNode.MatchString(node) || strings.HasPrefix(node, "browser-") {
		panic(hostError{"INVALID_INPUT", node, false})
	}
	n, code := a.preparePai(ctx, p, node, bot)
	tx(ctx, a.db, func(t *sql.Tx) {
		check(t)
		if result != nil {
			return
		}
		if code != "" {
			panic(hostError{code, node, false})
		}
		current, err := a.prepareTarget(ctx, t, p, node)
		if err != "" {
			panic(hostError{err, node, false})
		}
		if current != n {
			panic(hostError{"HOST_CHANGED", node, false})
		}
		status = 201
		if !first {
			a.insertBot(ctx, t, p, bot, i, node)
			result = a.hostBot(ctx, t, p, bot)
			return
		}
		zh := userLanguage(ctx, t, p.UserID) == region.Chinese
		profile := newAccountProfile(zh)
		avatar := a.paiAvatarAsset(firstAvatar, true)
		personalize := func(s string) string { return strings.Replace(s, profile.name, name, 1) }
		exec(ctx, t, `INSERT INTO bots(user_id,id,host_node_id,name,persona,kind,role_type,avatar,avatar_file_id,avatar_filename,summary) VALUES($1,$2,$3,$4,$5,'secretary','secretary',$6,$7,$8,$9)`, p.UserID, bot, node, name, personalize(profile.persona), avatar.ID, avatar.FileID, avatar.Filename, profile.summary)
		a.mountRecommended(ctx, t, p.UserID, bot, "secretary", profile.summary)
		title, body := welcomeCopy(zh, protocol.ClientHint(r.Header))
		body = personalize(body)
		session := a.createChatSession(ctx, t, p, bot, title)
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)`, welcomeMessageID(p.UserID), session, body)
		exec(ctx, t, `UPDATE bot_sessions SET unread_count=1,last_message_preview=$2 WHERE id=$1`, session, textPreview(body, 160))
		receipt.save(ctx, t, bot)
		result = map[string]any{"session_id": session, "replayed": false}
	})
	if status == 201 {
		a.syncHosts(p)
		if first {
			result["bot"] = a.hostBot(ctx, a.db, p, bot)
		}
	}
	jsonOut(w, status, result)
}

var memoryEntryID = regexp.MustCompile(`^(?:m_[a-f0-9]{6,16}|[a-f0-9]{32})$`)

func (a *app) readHostMemory(w http.ResponseWriter, r *http.Request, p actor, bot string) {
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(405)
		return
	}
	ctx := r.Context()
	query, err := url.ParseQuery(r.URL.RawQuery)
	entry := query.Get("entry_id")
	if r.URL.RawQuery != "" && (err != nil || len(query) != 1 || len(query["entry_id"]) != 1 || !memoryEntryID.MatchString(entry)) {
		panic(hostError{"INVALID_INPUT", "", false})
	}
	var node, revision string
	var epoch int64
	var n *nodeConn
	check := func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p) && a.botAccess(ctx, t, p, bot), 403, "access revoked")
		var key string
		var e int64
		must(t.QueryRowContext(ctx, `SELECT host_node_id,host_epoch FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NULL`, p.UserID, bot).Scan(&key, &e))
		h := a.hosts(ctx, t, p)[key]
		if n != nil && (key != node || epoch != e || h == nil || n != h.conn || revision != h.project().Revision) {
			panic(hostError{"HOST_CHANGED", node, false})
		}
		if s := h.storage(bot, e); s != "ready" {
			panic(hostError{hostCode(s), key, false})
		}
		require(h.Capabilities.MemoryRead, 403, "access revoked")
		node, epoch, revision, n = key, e, h.project().Revision, h.conn
	}
	tx(ctx, a.db, check)
	var body protocol.MemoryResultPayload
	code := n.askHost(ctx, protocol.Message{Type: protocol.MemoryRead, ConnectionID: n.generation, RequestID: id(), BotID: bot, HostEpoch: epoch, Payload: mustJSON(protocol.MemoryReadPayload{EntryID: entry})}, protocol.MemoryResult, protocol.MemoryReadTimeout, &body)
	if code != "" {
		panic(hostError{code, node, false})
	}
	tx(ctx, a.db, check)
	if body.Code == "MEMORY_ENTRY_NOT_FOUND" && entry != "" {
		panic(hostError{body.Code, node, false})
	}
	if body.Code != "" || entry == "" && (body.Content == nil || body.ContentHash != digest(*body.Content)) || entry != "" && (len(body.Entries) != 1 || body.Entries[0].EntryID != entry || body.Entries[0].Revision < 1) {
		panic(hostError{"HOST_STORAGE_UNAVAILABLE", node, false})
	}
	res := map[string]any{"host_node_id": node, "host_epoch": epoch, "host_revision": revision, "memory_change": body.MemoryChange, "last_upkeep_date": body.LastUpkeepDate}
	if entry == "" {
		res["content"], res["content_hash"] = body.Content, body.ContentHash
	} else {
		res["entries"] = body.Entries
	}
	jsonOut(w, 200, res)
}
