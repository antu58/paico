package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
)

func (a *app) prepareTarget(ctx context.Context, q querier, p actor, node string) (*nodeConn, string) {
	h := a.hosts(ctx, q, p, node)[node]
	switch {
	case h == nil:
		if exists(ctx, q, `SELECT FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3`, p.UserID, p.Subject, node) {
			return nil, "HOST_UNSUPPORTED"
		}
		return nil, "HOST_NOT_FOUND"
	case h.Paused:
		return nil, devicePausedCode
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
	i := readInputLimit(w, r, 2048+maxJellyAvatar)
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	name, node := i.str("name"), i.raw("host_node_id")
	identity := []string{name, node}
	firstAvatar := defaultPhotos[ellaAvatarID]
	if _, ok := i["avatar"]; ok {
		firstAvatar = selectableAvatar(i.str("avatar"), true)
		identity = append(identity, firstAvatar)
	}
	if len(i) != len(identity) || firstAvatar == "" || name == "" || len([]rune(name)) > 60 || strings.IndexFunc(i.raw("name"), unicode.IsControl) >= 0 || r.URL.RawQuery != "" {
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
		zh := userLanguage(ctx, t, p.UserID) == region.Chinese
		profile := newAccountProfile(zh)
		avatar := a.paiAvatarAsset(firstAvatar, true)
		personalize := func(s string) string { return strings.Replace(s, profile.name, name, 1) }
		exec(ctx, t, `INSERT INTO bots(user_id,id,host_node_id,name,persona,kind,role_type,avatar,avatar_file_id,avatar_filename,summary) VALUES($1,$2,$3,$4,$5,'secretary','secretary',$6,$7,$8,$9)`, p.UserID, bot, node, name, personalize(profile.persona), avatar.ID, avatar.FileID, avatar.Filename, profile.summary)
		finishPaiOnboarding(ctx, t, p.UserID)
		mountPersonalSkills(ctx, t, p.UserID, bot, "secretary", profile.summary)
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
		result["bot"] = a.hostBot(ctx, a.db, p, bot)
	}
	jsonOut(w, status, result)
}
