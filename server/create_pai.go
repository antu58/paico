package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

func authorizeCreatePai(ctx context.Context, t *sql.Tx, call callContext) {
	mid, _ := call.directInput(ctx, t)
	require(call.pass().direct && mid != "", 403, "owner workbench input required")
}

// Check the public preview before posting it and the full profile before insertion.
func (a *app) checkPaiText(ctx context.Context, t *sql.Tx, user, token string, texts ...string) {
	for _, s := range texts {
		require(a.connectorText(s, token) == s, 400, "unsafe Pai profile")
	}
	a.checkProjectText(ctx, t, user, texts...)
}

func paiPreviewDigest(i input) string {
	return digest(string(mustJSON([]string{i.str("name"), i.str("summary"), i.raw("host_node_id")})))
}

func (a *app) createPaiTool(ctx context.Context, call callContext, envelope, i input, token string, r *http.Request) json.RawMessage {
	p, key := call.Actor, id()
	var created json.RawMessage
	var target *nodeConn
	node := i.raw("host_node_id")
	if call.host == nil {
		require(i["host_node_id"] == nil, 400, "unexpected host")
		defer a.quotaWriteLock(ctx, p.UserID)()
	} else {
		var code string
		target, code = a.preparePai(ctx, p, node, key)
		if code != "" {
			panic(hostError{code, node, false})
		}
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		authorizeCreatePai(ctx, t, call)
		preview := consumeApproval(ctx, t, call, envelope, r)
		require(preview == paiPreviewDigest(i), 403, "Pai preview mismatch")
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			key = saved
		} else {
			a.checkPaiText(ctx, t, p.UserID, token, i.str("name"), i.str("summary"), i.raw("persona"), i.str("role_type"))
			project := taskProjectID(ctx, t, p.UserID, i)
			if target != nil {
				requireWorkspaceTurn(ctx, t, call)
				current, code := a.prepareTarget(ctx, t, p, node)
				require(code == "" && current == target, 409, "host changed")
				a.insertBot(ctx, t, p, key, project, i, node)
			} else {
				a.insertBot(ctx, t, p, key, project, i)
			}
			receipt.save(ctx, t, key)
		}
		created = one(ctx, t, "SELECT id,name,summary FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, key)
	})
	if target != nil {
		a.syncHost(ctx, target)
	}
	return created
}
