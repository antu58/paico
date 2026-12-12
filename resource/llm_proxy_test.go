package resource

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/resource/account"
)

func llmFixture(t *testing.T, origin string, getenv func(string) string) *llmProxy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"$FIXTURE_KEY","models":[{"id":"one","name":"One"},{"id":"two","name":"Two","contextWindow":64000}]},"unavailable":{"baseUrl":%q,"api":"openai-completions","apiKey":"$MISSING_KEY","models":[{"id":"no"}]}}}`, origin+"/v1", origin+"/v1")), 0600); err != nil {
		t.Fatal(err)
	}
	return loadLLMProxy(path, "fixture/two", getenv)
}

func TestManagedCatalogueWithoutKeys(t *testing.T) {
	p := llmFixture(t, "http://127.0.0.1:1", func(name string) string {
		if name == "FIXTURE_KEY" {
			return "fixture-private-token"
		}
		return ""
	})
	if len(p.list.Data) != 2 || p.list.DefaultModel != "fixture/two" || p.models["fixture/two"].upstreamID != "two" {
		t.Fatalf("bad catalogue: %+v", p.list)
	}
	b, _ := json.Marshal(p.list)
	for _, forbidden := range []string{"apiKey", "api_key", "FIXTURE_KEY", "fixture-private-token", "baseUrl", "127.0.0.1"} {
		if strings.Contains(string(b), forbidden) {
			t.Fatalf("catalogue disclosed %s", forbidden)
		}
	}
	if p.models["fixture/two"].public.ContextWindow != 64000 {
		t.Fatal("catalogue metadata lost")
	}
	empty := llmFixture(t, "http://127.0.0.1:1", func(string) string { return "" })
	if len(empty.models) > 0 {
		t.Fatal("unconfigured models advertised")
	}
}

func modelCapabilityFixture(t *testing.T) *llmProxy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pi-models.json")
	if err := os.WriteFile(path, []byte(`{"providers":{"bailian":{"baseUrl":"http://127.0.0.1:1/v1","api":"openai-completions","apiKey":"$FIXTURE_KEY","models":[{"id":"qwen3.8-flash"},{"id":"qwen4-max"},{"id":"deepseek-v4.1-flash"},{"id":"glm-5.4"},{"id":"non-reasoning","reasoning":false},{"id":"reasoning","reasoning":true},{"id":"override","reasoning":false,"supportedThinkingLevels":["low","xhigh"],"defaultThinking":"xhigh"}]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	return loadLLMProxy(path, "bailian/qwen4-max", func(string) string { return "fixture-key" })
}

func assertManagedModelCapabilities(t *testing.T, list protocol.LLMModelList) {
	t.Helper()
	if len(list.Data) != 7 || list.DefaultModel != "bailian/qwen4-max" || list.DefaultThinking != "medium" {
		t.Fatalf("catalogue defaults: %+v", list)
	}
	for _, m := range list.Data {
		levels, thinking := []string{"off", "low", "medium", "high"}, "medium"
		switch m.ID {
		case "bailian/non-reasoning":
			levels, thinking = []string{"off"}, "off"
		case "bailian/override":
			levels, thinking = []string{"low", "xhigh"}, "xhigh"
		}
		if !slices.Equal(m.SupportedThinkingLevels, levels) || m.DefaultThinking != thinking || m.IsDefault != (m.ID == list.DefaultModel) || m.Name == "" {
			t.Fatalf("wrong model capabilities: %+v", m)
		}
	}
}

func TestManagedThinkingCapabilities(t *testing.T) {
	assertManagedModelCapabilities(t, modelCapabilityFixture(t).list)
}

func TestManagedLLMPostgres(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL integration")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "llm_test_" + id()
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = installTestBaseline(db); err != nil {
		t.Fatal(err)
	}
	user, other := id(), id()
	ctx := context.Background()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,'fixture-user'),($2,'fixture-other')", user, other)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'desktop','fixture-user','Desktop','desktop'),($2,'other-node','fixture-other','Other','desktop')", user, other)
	const key = "fixture-private-upstream-secret"
	// This exceeds the ordinary two MiB JSON decoder limit. The proxy's
	// independently bounded decoder must preserve multimodal content verbatim.
	imageDataURL := "data:image/png;base64," + strings.Repeat("A", 3<<20)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("X-Skiff-Node-Id") != "" {
			t.Error("wrong upstream request")
		}
		var request struct {
			Model         string `json:"model"`
			Stream        bool   `json:"stream"`
			StreamOptions struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
			User     string `json:"user"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if request.Model != "two" && request.Model != "one" {
			t.Error("model was not mapped to provider ID")
		}
		if request.User == "error" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":`+fmt.Sprintf("%q", key)+`}`)
			return
		}
		if request.User == "multimodal" {
			var parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if len(request.Messages) != 1 || request.Messages[0].Role != "user" || json.Unmarshal(request.Messages[0].Content, &parts) != nil || len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "Describe this image" || parts[1].Type != "image_url" || parts[1].ImageURL.URL != imageDataURL {
				t.Error("proxy discarded or modified multimodal content")
			}
		}
		if !request.Stream {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-fixture","object":"chat.completion","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
			return
		}
		if request.StreamOptions.IncludeUsage != (request.User != "no-usage") {
			t.Error("incorrect stream usage option")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		w.(http.Flusher).Flush()
		if request.StreamOptions.IncludeUsage {
			fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":4,\"total_tokens\":11}}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		w.(http.Flusher).Flush()
	}))
	defer upstream.Close()
	a := &Service{db: db, llm: llmFixture(t, upstream.URL, func(s string) string {
		if s == "FIXTURE_KEY" {
			return key
		}
		return ""
	}), gatewayIP: "127.0.0.1", issuer: "https://identity.test"}
	h := a.Handler()
	call := func(method, path, op, body, subject, node string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4321"
		if subject != "" {
			for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": subject, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
				r.Header.Set(k, v)
			}
		}
		if node != "" {
			r.Header.Set("X-Skiff-Node-Id", node)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s expected %d got %d: %s", method, path, status, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), key) {
			t.Fatal("upstream secret leaked")
		}
		return w
	}
	const models = "/api/v1/llm/v1/models"
	const chat = "/api/v1/llm/v1/chat/completions"
	const modelOp = "listManagedModels"
	const chatOp = "managedChatCompletions"
	const subject = "fixture-user"
	call("GET", models, modelOp, "", "", "", 401)
	call("POST", chat, chatOp, `{}`, "", "", 401)
	list := call("GET", models, modelOp, "", subject, "", 200)
	if strings.Contains(list.Body.String(), "apiKey") || !strings.Contains(list.Body.String(), "fixture/two") {
		t.Fatal("invalid model list")
	}
	previous := a.llm
	a.llm = modelCapabilityFixture(t)
	var capabilities protocol.LLMModelList
	if err := json.Unmarshal(call("GET", models, modelOp, "", subject, "", 200).Body.Bytes(), &capabilities); err != nil {
		t.Fatal(err)
	}
	assertManagedModelCapabilities(t, capabilities)
	a.llm = previous
	call("POST", chat, chatOp, `{"model":"invalid"}`, subject, "", 400)
	call("POST", chat, chatOp, `{"base_url":"http://example.invalid"}`, subject, "", 400)
	call("POST", chat, chatOp, `{}`, subject, "other-node", 400)
	if calls.Load() != 0 {
		t.Fatal("invalid request reached upstream")
	}
	// No policy row: unlimited. An explicit NULL policy remains unlimited.
	call("POST", chat, chatOp, `{"messages":[]}`, subject, "desktop", 200)
	exec(ctx, db, "INSERT INTO user_llm_quotas(user_id) VALUES($1)", user)
	stream := call("POST", chat, chatOp, `{"model":"fixture/one","stream":true,"messages":[]}`, subject, "desktop", 200)
	if !stream.Flushed || stream.Header().Get("X-Accel-Buffering") != "no" || !strings.Contains(stream.Body.String(), "data: [DONE]") {
		t.Fatal("missing SSE passthrough")
	}
	call("POST", chat, chatOp, `{"stream":true,"stream_options":{"include_usage":false},"user":"no-usage"}`, subject, "", 200)
	call("POST", chat, chatOp, `{"user":"error"}`, subject, "", 502)
	var count, total, prompt, completion int64
	if err = db.QueryRow("SELECT COUNT(*),SUM(total_tokens),SUM(prompt_tokens),SUM(completion_tokens) FROM llm_usage_records WHERE user_id=$1", user).Scan(&count, &total, &prompt, &completion); err != nil {
		t.Fatal(err)
	}
	if count != 4 || total != 16 || prompt != 10 || completion != 6 {
		t.Fatalf("wrong accounting %d %d %d %d", count, total, prompt, completion)
	}
	if !exists(ctx, db, "SELECT 1 FROM llm_usage_records WHERE user_id=$1 AND node_id='desktop' AND source='pi' AND model='fixture/one' AND total_tokens=11 AND status='succeeded'", user) || !exists(ctx, db, "SELECT 1 FROM llm_usage_records WHERE user_id=$1 AND node_id IS NULL AND source='api' AND total_tokens IS NULL AND status='usage_unavailable'", user) {
		t.Fatal("incorrect attribution or unknown usage")
	}
	summary, err := (account.LLMQuotaGuard{DB: db}).Summary(ctx, user)
	if err != nil || summary.TodayTokens != 16 || summary.MonthTokens != 16 || !summary.Enabled || summary.DailyTokenLimit != nil {
		t.Fatalf("unexpected summary %+v %v", summary, err)
	}
	assertDenial := func(column, window string) {
		t.Helper()
		exec(ctx, db, "UPDATE user_llm_quotas SET daily_token_limit=NULL,monthly_token_limit=NULL WHERE user_id=$1", user)
		exec(ctx, db, "UPDATE user_llm_quotas SET "+column+"=16 WHERE user_id=$1", user)
		w := call("POST", chat, chatOp, `{}`, subject, "", 429)
		var d account.LLMQuotaDenial
		if json.Unmarshal(w.Body.Bytes(), &d) != nil || d.Code != "LLM_TOKEN_QUOTA_EXCEEDED" || d.Window != window || d.UsedTokens == nil || *d.UsedTokens != 16 || d.LimitTokens == nil || *d.LimitTokens != 16 {
			t.Fatal("bad quota denial")
		}
	}
	assertDenial("daily_token_limit", "daily")
	assertDenial("monthly_token_limit", "monthly")
	exec(ctx, db, "UPDATE user_llm_quotas SET enabled=false WHERE user_id=$1", user)
	if !strings.Contains(call("POST", chat, chatOp, `{}`, subject, "", 403).Body.String(), "LLM_ACCESS_DISABLED") {
		t.Fatal("disabled policy not enforced")
	}
	if calls.Load() != 4 {
		t.Fatal("quota denial reached upstream")
	}
	call("POST", chat, chatOp, `{}`, "fixture-other", "", 200)
	if !exists(ctx, db, "SELECT 1 FROM llm_usage_records WHERE user_id=$1 AND total_tokens=5", other) {
		t.Fatal("user isolation failed")
	}
	call("POST", chat, chatOp, `{"user":"multimodal","messages":[{"role":"user","content":[{"type":"text","text":"Describe this image"},{"type":"image_url","image_url":{"url":"`+imageDataURL+`"}}]}]}`, "fixture-other", "", 200)
	// Missing deployment configuration reports 503 for authorized clients.
	a.llm = nil
	call("GET", models, modelOp, "", subject, "", 503)
	call("POST", chat, chatOp, `{}`, "fixture-other", "", 503)
}

// Flush actual SSE data before the upstream has completed, not just at EOF.
func TestManagedLLMStreamingFlush(t *testing.T) {
	first := make(chan struct{})
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[]}\n\n")
		w.(http.Flusher).Flush()
		close(first)
		<-release
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, err := http.Get(up.URL)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		(&Service{}).streamLLM(w, r, resp, &llmCallRecord{model: managedModel{key: "fixture-secret"}})
	}))
	defer proxy.Close()
	defer close(release)
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-first
	want := "data: {\"choices\":[]}\n\n"
	got := make([]byte, len(want))
	if _, err = io.ReadFull(resp.Body, got); err != nil || string(got) != want {
		t.Fatalf("first chunk not flushed: %q %v", got, err)
	}
}

func installTestBaseline(db *sql.DB) error {
	b, err := os.ReadFile("../server/migrations/001_initial.sql")
	if err != nil {
		return err
	}
	_, err = db.Exec(string(b))
	return err
}

func TestAuditProviderHTTPSPolicy(t *testing.T) {
	for _, c := range []struct {
		url   string
		valid bool
	}{
		{"https://example.test/v1", true}, {"http://127.0.0.1:9999/v1", true}, {"http://localhost:9999", true}, {"http://[::1]:9999", true},
		{"http://example.test/v1", false}, {"http://192.0.2.1", false}, {"http://127.0.0.2", false}, {"http://localhost.example.test", false}, {"http://[2001:db8::1]", false}, {"ftp://example.test", false}, {"https://example.test?query=1", false},
	} {
		if validProviderURL(c.url) != c.valid {
			t.Fatalf("%s expected valid=%t", c.url, c.valid)
		}
		path := filepath.Join(t.TempDir(), "models.json")
		must(os.WriteFile(path, []byte(fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"$FIXTURE_KEY","models":[{"id":"model"}]}}}`, c.url)), 0600))
		proxy := loadLLMProxy(path, "", func(string) string { return "fixture-key" })
		if (len(proxy.models) > 0) != c.valid {
			t.Fatalf("legacy file did not enforce URL policy: %s", c.url)
		}
	}
}

func loadLLMProxy(path, defaultModel string, getenv func(string) string) *llmProxy {
	var c piCatalog
	data, err := os.ReadFile(path)
	must(err)
	must(json.Unmarshal(data, &c))
	keys := map[string]string{}
	for slug, p := range c.Providers {
		keys[slug] = getenv(strings.TrimPrefix(p.APIKey, "$"))
	}
	return buildLLMProxy(c, defaultModel, keys)
}
