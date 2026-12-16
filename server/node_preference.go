package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const nodePreferencePrefix = "<!-- skiff:node-preference --> "
const legacyNodePreferencePrefix = "- 最近成功执行任务的工作节点："
const devicePreferencePrefix = "- 最近成功执行任务的设备："

const devicePreferenceEnglish = "- Last successful device: "

func replaceNodePreference(old, node, engine string) string {
	return localizedNodePreference("", old, node, engine)
}
func localizedNodePreference(lang, old, node, engine string) string {
	// Legacy server-authored lines had this exact shape. Preserve ordinary
	// user notes even when they mention the same device elsewhere.
	lines := strings.Split(old, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(line, nodePreferencePrefix) {
			continue
		}
		if head, ok := strings.CutPrefix(line, legacyNodePreferencePrefix); ok {
			if n, e, ok := strings.Cut(head, "；Agent："); ok && validNode.MatchString(n) && allowedEngine[e] {
				continue
			}
		}
		out = append(out, line)
	}
	content := strings.Join(out, "\n")
	if node != "" && engine != "" {
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += nodePreferencePrefix + localized(lang, devicePreferencePrefix, devicePreferenceEnglish) + node + localized(lang, "；Agent：", "; Agent: ") + engine + "\n"
	}
	return content
}

func (a *app) writeNodePreference(ctx context.Context, t *sql.Tx, user, bot, node, engine string) {
	path := filepath.Join(a.root, user, "bots", bot, "MEMORY.md")
	defer a.fileLocks.lock(user)()
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	must(err)
	content := localizedNodePreference(userLanguage(ctx, t, user), string(old), node, engine)
	if content == string(old) {
		return
	}
	a.checkQuota(ctx, t, user, int64(len(content)-len(old)))
	must(replaceMemoryFile(path, []byte(content)))
	onTransactionRollback(t, func() {
		defer a.fileLocks.lock(user)()
		if err := replaceMemoryFile(path, old); err != nil {
			log.Print("node preference restore failed")
		}
	})
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('bot.updated',$1,'bot',$2,'{}')`, user, bot)
}

func (a *app) removeNodePreferences(ctx context.Context, t *sql.Tx, user, node string) {
	rows, err := t.QueryContext(ctx, "SELECT b.id,COALESCE(n.id,''),CASE WHEN n.id IS NULL THEN '' ELSE COALESCE(b.last_engine,'') END FROM bots b LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(b.user_id,b.last_node_id) WHERE b.user_id=$1 AND b.deleted_at IS NULL", user)
	must(err)
	type pref struct{ bot, node, engine string }
	var prefs []pref
	for rows.Next() {
		var p pref
		must(rows.Scan(&p.bot, &p.node, &p.engine))
		if p.node == node {
			p.node, p.engine = "", ""
		}
		prefs = append(prefs, p)
	}
	must(rows.Err())
	must(rows.Close())
	for _, p := range prefs {
		a.writeNodePreference(ctx, t, user, p.bot, p.node, p.engine)
		if p.node == "" || p.engine == "" {
			exec(ctx, t, "UPDATE bots SET last_node_id=NULL,last_engine=NULL WHERE user_id=$1 AND id=$2 AND (last_node_id IS NOT NULL OR last_engine IS NOT NULL)", user, p.bot)
		}
	}
}
