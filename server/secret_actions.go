package main

import (
	"context"
	"net/http"

	"github.com/antu58/paico/packages/protocol"
)

func (a *app) secretAction(ctx context.Context, w http.ResponseWriter, c callContext, tool string, i input) {
	node := i.str("node_id")
	if node == "" {
		must(a.db.QueryRowContext(ctx, "SELECT host_node_id FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", c.Actor.UserID, c.Bot).Scan(&node))
	}
	req := protocol.SecretRequest{Method: "GET", BotID: c.Bot}
	if tool == "save_secret" {
		req.Method, req.Name = "PUT", i.raw("name")
		a.checkSourceText(ctx, a.db, c.Actor.UserID, req.Name, i.str("description"))
	}
	items := a.deviceSecrets(ctx, c.Actor, node, req, i)
	if tool == "save_secret" {
		jsonOut(w, 201, map[string]string{"name": req.Name, "node_id": node})
		return
	}
	names := make([]map[string]string, len(items))
	for k, m := range items {
		names[k] = map[string]string{"name": m.Name, "description": m.Description}
	}
	jsonOut(w, 200, names)
}
