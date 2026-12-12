package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/resource"
	"github.com/antu58/skiff/resource/account"
)

const defaultCloudQuotaBytes = account.DefaultStorageBytes

func connectTestResource(t *testing.T, a *app) {
	t.Helper()
	secret := strings.Repeat("r", 32)
	issuer := a.issuer
	if issuer == "" {
		issuer = "https://identity.test"
	}
	var schema string
	must(a.db.QueryRow("SELECT current_schema()").Scan(&schema))
	u, err := url.Parse(os.Getenv("SKIFF_TEST_DATABASE_URL"))
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	t.Cleanup(func() { db.Close() })
	r := resource.New(context.Background(), db, resource.Config{Secret: secret, EncryptionKey: strings.Repeat("e", 32), GatewayIP: "127.0.0.1", Issuer: issuer})
	srv := httptest.NewServer(r.Handler())
	t.Cleanup(srv.Close)
	a.resource = resourceClient{url: srv.URL, secret: secret}
}
func startTestResource(t *testing.T, a *app) {
	t.Helper()
	connectTestResource(t, a)
	must(a.refreshResourceCatalog(context.Background()))
}
func exampleCatalog() *modelCatalog {
	return newCatalog(protocol.FuelCatalog{LLMModelList: protocol.LLMModelList{Object: "list", DefaultModel: "fixture/two", DefaultThinking: "off", Data: []protocol.LLMModel{
		{ID: "fixture/one", DefaultThinking: "off", SupportedThinkingLevels: []string{"off"}}, {ID: "fixture/two", DefaultThinking: "off", SupportedThinkingLevels: []string{"off"}},
	}}})
}
func configureModelFixture(t *testing.T, a *app, origin, key string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "models.json")
	must(os.WriteFile(path, []byte(fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"$FIXTURE_PROVIDER_KEY","models":[{"id":"one"},{"id":"two"}]}}}`, origin)), 0600))
	t.Setenv("PI_MODELS_FILE", path)
	t.Setenv("PI_DEFAULT_MODEL", "fixture/two")
	t.Setenv("FIXTURE_PROVIDER_KEY", key)
	startTestResource(t, a)
}
