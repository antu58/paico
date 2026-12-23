package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
)

func assertSecretCreateRace(t *testing.T, f *agentProbeFixture, path string, store *devicesecrets.Store) {
	t.Helper()
	values := []string{id(), id()}
	var wg sync.WaitGroup
	var results [2]*httptest.ResponseRecorder
	for i, value := range values {
		wg.Go(func() {
			body := string(mustJSON(map[string]any{"value": value, "create_only": true}))
			results[i] = f.call(f.p.Subject, "PUT", path, "putNodeSecret", body)
		})
	}
	wg.Wait()
	win := 0
	if results[0].Code != 200 {
		win = 1
	}
	lose := results[1-win]
	if results[win].Code != 200 || lose.Code != 409 || platformObject(t, lose)["code"] != "secret_exists" {
		t.Fatalf("unexpected conditional create statuses: %d, %d", results[0].Code, results[1].Code)
	}
	items, err := store.Resolve("", []string{path[strings.LastIndexByte(path, '/')+1:]})
	must(err)
	defer protocol.ClearCredentials(items)
	if string(items[0].Value) != values[win] {
		t.Fatal("losing create changed saved value")
	}
}

func TestDeviceSecrets(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", "")
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	p, bot := reauditOwner(t, a)
	a.testOwner(t, "unrelated-owner")
	store, err := devicesecrets.New(t.TempDir(), "test", p.UserID, "device")
	must(err)
	connect, disconnect := reauditSocket(t, a, p, "claude", store.PublicKey())
	ws := connect("device")
	must(ws.SetReadDeadline(time.Time{}))
	first, second := id(), id()
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	unsafe := func(b string) bool { return strings.Contains(b, first) || strings.Contains(b, second) }
	jobs := make(chan protocol.Job, 1)
	writes := make(chan []byte, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var m protocol.Message
			if ws.ReadJSON(&m) != nil {
				return
			}
			if unsafe(string(mustJSON(m))) {
				t.Error("plaintext on socket")
				return
			}
			switch m.Type {
			case protocol.DeviceSecrets:
				if r := m.SecretRequest; r != nil && r.Method == "PUT" {
					writes <- r.Ciphertext
				}
				if ws.WriteJSON(store.Reply(m)) != nil {
					return
				}
			case "dispatch":
				jobs <- *m.Job
			}
		}
	}()
	const path = "/api/v1/nodes/device/secrets"
	call := func(subject, method, value string, status int) string {
		t.Helper()
		url := path
		if method != "GET" {
			url += "/CI_KEY"
		}
		body := ""
		if method == "PUT" {
			body = string(mustJSON(map[string]string{"description": "build fixture", "value": value}))
		}
		op := map[string]string{"GET": "listNodeSecrets", "PUT": "putNodeSecret", "DELETE": "deleteNodeSecret"}[method]
		w := callPlatformAs(t, a, subject, method, url, op, body, false, status)
		out := w.Body.String()
		if unsafe(out) || strings.Contains(out, `"value"`) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unsafe device response")
		}
		return out
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		call("unrelated-owner", method, first, 403)
	}
	for _, name := range []string{"PATH", "NODE_OPTIONS", "lower", "A-B", strings.Repeat("A", 65)} {
		callPlatform(t, a, "PUT", path+"/"+name, "putNodeSecret", `{"value":"fixture"}`, false, 400)
	}
	callPlatform(t, a, "PUT", path+"/CI_KEY", "putNodeSecret", `{"value":"fixture","create_only":"true"}`, false, 400)
	assertSecretCreateRace(t, &agentProbeFixture{a: a, p: p, h: a.handler()}, "/nodes/device/secrets/CI_KEY", store)
	for _, v := range []string{first, second} {
		var meta protocol.SecretMeta
		must(json.Unmarshal([]byte(call(p.Subject, "PUT", v, 200)), &meta))
		if meta.Name != "CI_KEY" || meta.Description != "build fixture" || meta.UpdatedAt.IsZero() {
			t.Fatal("wrong metadata")
		}
		var got struct {
			Node    string `json:"node_id"`
			Online  bool
			Secrets []protocol.SecretMeta
		}
		must(json.Unmarshal([]byte(call(p.Subject, "GET", "", 200)), &got))
		if !got.Online || got.Node != "device" || !slices.Equal(got.Secrets, []protocol.SecretMeta{meta}) {
			t.Fatal("wrong list")
		}
	}
	// Scan only this test's disposable Core schema before either record can be
	// removed. No probe includes a value or ciphertext in SQL or diagnostics.
	var tables []struct{ Name string }
	must(json.Unmarshal(many(t.Context(), a.db, "SELECT quote_ident(tablename) AS name FROM pg_tables WHERE schemaname=current_schema()"), &tables))
	if len(writes) != 4 || len(tables) == 0 {
		t.Fatal("missing encrypted writes or schema")
	}
	needles := []string{first, second, "build fixture"}
	for range 4 {
		b := <-writes
		if len(b) == 0 {
			t.Fatal("empty ciphertext")
		}
		needles = append(needles, hex.EncodeToString(b), base64.StdEncoding.EncodeToString(b))
	}
	for _, table := range tables {
		data := string(many(t.Context(), a.db, "SELECT * FROM "+table.Name))
		for _, needle := range needles {
			if strings.Contains(data, needle) {
				t.Fatalf("secret data persisted in %s", table.Name)
			}
		}
	}
	callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/workers", "dispatchWorker", `{"node_id":"device","task":"check","secret_refs":["CI_KEY"]}`, false, 202)
	select {
	case j := <-jobs:
		if !slices.Equal(j.SecretRefs, []string{"CI_KEY"}) || j.BotID != bot {
			t.Fatal("wrong worker refs")
		}
		values, err := store.Resolve(bot, j.SecretRefs)
		must(err)
		defer protocol.ClearCredentials(values)
		if string(values[0].Value) != second {
			t.Fatal("stale device value")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing dispatch")
	}
	if !exists(t.Context(), a.db, `SELECT WHERE to_regclass('user_secrets') IS NULL AND to_regclass('user_secret_grants') IS NULL AND EXISTS(SELECT FROM task_cards WHERE secret_refs='["CI_KEY"]')`) {
		t.Fatal("expected references only")
	}
	call(p.Subject, "DELETE", "", 204)
	if !strings.Contains(call(p.Subject, "GET", "", 200), `"secrets":[]`) {
		t.Fatal("stale list")
	}
	disconnect(ws, "device")
	<-done
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		if !strings.Contains(call(p.Subject, method, first, 409), `"code":"node_offline"`) {
			t.Fatal("missing offline status")
		}
	}
	if unsafe(logs.String()) {
		t.Fatal("credential in log")
	}
}

func TestSecretStoreFailClosed(t *testing.T) {
	for _, driver := range []string{"local", "openbao"} {
		t.Setenv("PAICO_SECRET_STORE", driver)
		t.Setenv("PAICO_SECRET_MASTER_KEY", "")
		if _, err := secrets.Open(); err == nil {
			t.Fatal("unconfigured encryption")
		}
	}
}
