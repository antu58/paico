package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
)

func connectorTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for PostgreSQL connector integration")
	}
	admin, err := sql.Open("postgres", dsn)
	must(err)
	schema := "connector_test_" + id()
	exec(context.Background(), admin, "CREATE SCHEMA "+schema)
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	t.Cleanup(func() {
		db.Close()
		// An interrupted turn can still hold a transaction while it checks
		// the old lease. Close blocks new checkouts but does not drain those
		// transactions; dropping the fixture now can deadlock their last read.
		queueEventually(t, func() bool { return db.Stats().InUse == 0 })
		_, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if err != nil {
			t.Error(err)
		}
		admin.Close()
	})
	return db
}

func TestMemberConnectorResources(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user := a.testOwner(t, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	other := id()
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Member','file','avatar.webp')", user, other)
	a.ensureBotFiles(user, other, "Member", "", "")
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("e", 40))
	root := "/api/v1/bots/" + bot + "/connectors"
	otherRoot := "/api/v1/bots/" + other + "/connectors"
	create := func(root, body string) connectorView {
		var result connectorView
		data := callPlatform(t, a, "POST", root, "createBotConnector", body, false, 201).Body.Bytes()
		if strings.Contains(string(data), "fixture-secret") {
			t.Fatal("credential leaked")
		}
		must(json.Unmarshal(data, &result))
		return result
	}
	c := create(root, `{"kind":"wechat","name":"客服","enabled":true,"config":{"bot_id":"provider-a","secret":"fixture-secret","allowed_senders":["user-a"]}}`)
	if c.BotID != bot || c.Config["bot_id"] != "provider-a" || c.Config["has_secret"] != true {
		t.Fatal(c)
	}
	row := connectorStored(ctx, a.db, user, c.ID)
	if a.decrypt(row.Encrypted) != "fixture-secret" || strings.Contains(string(row.StoredConfig), "fixture-secret") {
		t.Fatal("invalid credential storage")
	}
	callPlatform(t, a, "POST", otherRoot, "createBotConnector", `{"kind":"wechat","name":"客服","enabled":true,"bot_id":"provider-a","secret":"different"}`, false, 409)
	callPlatform(t, a, "PATCH", otherRoot+"/"+c.ID, "updateBotConnector", `{"name":"change"}`, false, 404)
	callPlatform(t, a, "DELETE", otherRoot+"/"+c.ID, "deleteBotConnector", "", false, 404)
	for _, op := range []struct{ method, suffix, id string }{{"GET", "/status", "botConnectorStatus"}, {"POST", "/test", "testBotConnector"}, {"POST", "/rotate-secret", "rotateBotConnectorSecret"}} {
		callPlatform(t, a, op.method, otherRoot+"/"+c.ID+op.suffix, op.id, "", false, 404)
	}
	callPlatform(t, a, "PATCH", root+"/"+c.ID, "updateBotConnector", `{"allowed_senders":[],"secret":"","name":"群聊"}`, false, 200)
	updated := connectorStored(ctx, a.db, user, c.ID)
	if updated.Encrypted != row.Encrypted || len(updated.Settings.AllowedSenders) != 0 {
		t.Fatal("partial update changed credentials or failed to clear allowlist")
	}
	f := create(otherRoot, `{"kind":"feishu","name":"飞书","app_id":"app-fixture","app_secret":"fixture-secret"}`)
	if f.BotID != other || !f.Configured || f.Status != "disabled" {
		t.Fatal(f)
	}
	snapshot := platformObject(t, callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200))
	if _, duplicate := snapshot["connectors"]; duplicate {
		t.Fatal("legacy workspace projection")
	}
	for _, r := range snapshot["bots"].([]any) {
		m := r.(map[string]any)
		list := m["connectors"].([]any)
		if len(list) != 1 || list[0].(map[string]any)["bot_id"] != m["id"] || m["webhooks"] != nil || m["memory"] != nil {
			t.Fatal("member projection does not match connector owner")
		}
	}
	callPlatform(t, a, "GET", root, "listBotConnectors", "", false, 200)
	callPlatform(t, a, "DELETE", root+"/"+c.ID, "deleteBotConnector", "", false, 204)
	if err := migrate(a.db); err != nil {
		t.Fatal(err)
	}
	exec(ctx, a.db, "DELETE FROM bots WHERE user_id=$1 AND id=$2", user, other)
	if exists(ctx, a.db, "SELECT 1 FROM connectors WHERE user_id=$1", user) {
		t.Fatal("orphaned connector")
	}
}
