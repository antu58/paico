package resource

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

const llmProxyUnavailable = "LLM_PROXY_UNAVAILABLE"

type llmProxy struct {
	version string
	models  map[string]managedModel
	list    protocol.LLMModelList
	client  *http.Client
}

type managedModel struct {
	public      protocol.LLMModel
	upstreamID  string
	endpoint    string
	key         string
	streamUsage bool
}

type piCatalog struct {
	Providers map[string]piProvider `json:"providers"`
}
type piProvider struct {
	BaseURL string `json:"baseUrl"`
	API     string `json:"api"`
	APIKey  string `json:"apiKey"`
	Compat  struct {
		SupportsUsageInStreaming *bool `json:"supportsUsageInStreaming"`
	} `json:"compat"`
	Models []piModel `json:"models"`
}
type piModel struct {
	ID                      string   `json:"id"`
	Name                    string   `json:"name"`
	ContextWindow           int      `json:"contextWindow"`
	MaxTokens               int      `json:"maxTokens"`
	Reasoning               bool     `json:"reasoning"`
	Input                   []string `json:"input"`
	SupportedThinkingLevels []string `json:"supportedThinkingLevels"`
	DefaultThinking         string   `json:"defaultThinking"`
}

var llmEnvName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func managedThinking(id string, reasoning bool, levels []string, preferred string) ([]string, string) {
	switch id {
	case "qwen3.8-flash", "qwen4-max", "deepseek-v4.1-flash", "glm-5.4":
		reasoning = true
	}
	allowed := []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	valid := []string{}
	for _, level := range levels {
		if slices.Contains(allowed, level) && !slices.Contains(valid, level) {
			valid = append(valid, level)
		}
	}
	if len(valid) == 0 {
		if reasoning {
			valid = []string{"off", "low", "medium", "high"}
		} else {
			valid = []string{"off"}
		}
	}
	if !slices.Contains(valid, preferred) {
		if slices.Contains(valid, "medium") {
			preferred = "medium"
		} else {
			preferred = valid[0]
		}
	}
	return valid, preferred
}

func buildLLMProxy(catalog piCatalog, defaultModel string, keys map[string]string) *llmProxy {
	p := &llmProxy{models: map[string]managedModel{}, list: protocol.LLMModelList{Object: "list", Data: []protocol.LLMModel{}}, client: &http.Client{
		Timeout:       300 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	for provider, config := range catalog.Providers {
		// Only providers that speak the exposed API are available to executors.
		if provider == "" || strings.Contains(provider, "/") || config.API != "openai-completions" {
			continue
		}
		key := keys[provider]
		if key == "" || strings.ContainsAny(key, "\r\n") {
			continue
		}
		u, err := url.Parse(config.BaseURL)
		if err != nil || !validProviderURL(config.BaseURL) {
			continue
		}
		endpoint := strings.TrimRight(u.String(), "/") + "/chat/completions"
		streamUsage := config.Compat.SupportsUsageInStreaming == nil || *config.Compat.SupportsUsageInStreaming
		for _, m := range config.Models {
			if strings.TrimSpace(m.ID) == "" || len(m.ID) > 512 || strings.ContainsAny(m.ID, "\r\n") {
				continue
			}
			public := protocol.LLMModel{ID: provider + "/" + m.ID, Object: "model", OwnedBy: provider, Name: m.Name, ContextWindow: m.ContextWindow, MaxTokens: m.MaxTokens, Reasoning: m.Reasoning, Input: m.Input}
			public.SupportedThinkingLevels, public.DefaultThinking = managedThinking(m.ID, m.Reasoning, m.SupportedThinkingLevels, m.DefaultThinking)
			public.Reasoning = slices.ContainsFunc(public.SupportedThinkingLevels, func(level string) bool { return level != "off" })
			if public.Name == "" {
				public.Name = m.ID
			}
			if public.ContextWindow <= 0 {
				public.ContextWindow = 32000
			}
			if public.MaxTokens <= 0 {
				public.MaxTokens = 4096
			}
			if len(public.Input) == 0 {
				public.Input = []string{"text"}
			}
			p.models[public.ID] = managedModel{public: public, upstreamID: m.ID, endpoint: endpoint, key: key, streamUsage: streamUsage}
		}
	}
	for _, model := range p.models {
		p.list.Data = append(p.list.Data, model.public)
	}
	sort.Slice(p.list.Data, func(i, j int) bool { return p.list.Data[i].ID < p.list.Data[j].ID })
	if _, ok := p.models[strings.TrimSpace(defaultModel)]; ok {
		p.list.DefaultModel = strings.TrimSpace(defaultModel)
	} else if len(p.list.Data) > 0 {
		p.list.DefaultModel = p.list.Data[0].ID
	}
	for i := range p.list.Data {
		m := &p.list.Data[i]
		if m.ID == p.list.DefaultModel {
			m.IsDefault = true
			p.list.DefaultThinking = m.DefaultThinking
			entry := p.models[m.ID]
			entry.public = *m
			p.models[m.ID] = entry
		}
	}
	return p
}

func (a *Service) llmSnapshot() *llmProxy { a.llmMu.RLock(); defer a.llmMu.RUnlock(); return a.llm }
func llmError(w http.ResponseWriter, status int, code, message string) {
	jsonOut(w, status, map[string]string{"code": code, "error": message})
}

func (a *Service) llmModels(w http.ResponseWriter, r *http.Request) {

	proxy := a.llmSnapshot()
	if proxy == nil || len(proxy.models) == 0 {
		llmError(w, 503, llmProxyUnavailable, "managed models are not configured")
		return
	}
	jsonOut(w, 200, proxy.list)
}

type llmTokenUsage struct {
	Prompt     *int64 `json:"prompt_tokens"`
	Completion *int64 `json:"completion_tokens"`
	Total      *int64 `json:"total_tokens"`
}

func getLLMUsage(payload []byte) *llmTokenUsage {
	var response struct {
		Usage *llmTokenUsage `json:"usage"`
	}
	if json.Unmarshal(payload, &response) != nil || response.Usage == nil {
		return nil
	}
	u := response.Usage
	for _, n := range []*int64{u.Prompt, u.Completion, u.Total} {
		if n != nil && *n < 0 {
			return nil
		}
	}
	if u.Total == nil && u.Prompt != nil && u.Completion != nil && *u.Prompt <= int64(^uint64(0)>>1)-*u.Completion {
		total := *u.Prompt + *u.Completion
		u.Total = &total
	}
	if u.Total == nil {
		return nil
	}
	return u
}

type llmCallRecord struct {
	user    string
	node    any
	source  string
	model   managedModel
	started time.Time
	usage   *llmTokenUsage
	status  string
	code    string
}

func (a *Service) recordLLMCall(c *llmCallRecord) {
	// A disconnected caller must not cancel accounting for a completed call.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var u llmTokenUsage
	if c.usage != nil {
		u = *c.usage
	}
	var code any
	if c.code != "" {
		code = c.code
	}
	_, err := a.db.ExecContext(ctx, `INSERT INTO llm_usage_records(id,user_id,node_id,source,provider,model,prompt_tokens,completion_tokens,total_tokens,status,error_code,latency_ms)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id(), c.user, c.node, c.source, c.model.public.OwnedBy, c.model.public.ID, u.Prompt, u.Completion, u.Total, c.status, code, time.Since(c.started).Milliseconds())
	if err != nil {
		log.Print("managed model accounting failed")
	}
}

func (a *Service) llmChatCompletions(w http.ResponseWriter, r *http.Request) {

	ctx, p := r.Context(), who(r)
	if _, ok := a.admitModel(w, r, p.UserID); !ok {
		return
	}
	proxy := a.llmSnapshot()
	if proxy == nil || len(proxy.models) == 0 {
		llmError(w, 503, llmProxyUnavailable, "managed models are not configured")
		return
	}
	// Multimodal data URIs expand binary image bytes by 4/3. Keep a bounded
	// request body independently of the much smaller ordinary API JSON limit.
	limit := int64(22 << 20)
	if p.Purpose == "bot_chat" {
		limit = 160 << 20
	} // Five 20 MiB images, base64 encoded, plus the Pi transcript.
	i := readInputLimit(w, r, limit)
	for _, field := range []string{"base_url", "baseUrl", "baseURL", "api_key", "apiKey", "url", "upstream_url", "upstream", "headers"} {
		if _, ok := i[field]; ok {
			llmError(w, 400, "LLM_INVALID_REQUEST", "upstream overrides are not supported")
			return
		}
	}
	var selected string
	if raw, ok := i["model"]; ok && json.Unmarshal(raw, &selected) != nil {
		llmError(w, 400, "LLM_INVALID_MODEL", "model must be a string")
		return
	}
	selected = strings.TrimSpace(selected)
	if selected == "" {
		selected = proxy.list.DefaultModel
	}
	model, ok := proxy.models[selected]
	if !ok {
		llmError(w, 400, "LLM_INVALID_MODEL", "model is not managed by this server")
		return
	}
	var stream bool
	if raw, ok := i["stream"]; ok && json.Unmarshal(raw, &stream) != nil {
		llmError(w, 400, "LLM_INVALID_REQUEST", "stream must be a boolean")
		return
	}
	if stream && model.streamUsage {
		options := input{}
		if raw, ok := i["stream_options"]; ok && (json.Unmarshal(raw, &options) != nil || options == nil) {
			llmError(w, 400, "LLM_INVALID_REQUEST", "stream_options must be an object")
			return
		}
		if _, ok := options["include_usage"]; !ok {
			options["include_usage"] = json.RawMessage("true")
		}
		i["stream_options"], _ = json.Marshal(options)
	}
	// Scope the optional attribution to the authenticated user's own node.
	record := llmCallRecord{user: p.UserID, source: "api", model: model, started: time.Now(), status: "failed"}
	if node := r.Header.Get("X-Skiff-Node-Id"); node != "" {
		if !validNode.MatchString(node) || !exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node) {
			llmError(w, 400, "LLM_INVALID_NODE", "node does not belong to the current user")
			return
		}
		record.node = node
		if exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND device_type IN ('cloud','desktop','server')", p.UserID, node) {
			record.source = "pi"
		}
	}
	i["model"], _ = json.Marshal(model.upstreamID)
	body, err := json.Marshal(i)
	must(err)
	defer a.recordLLMCall(&record)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, model.endpoint, bytes.NewReader(body))
	if err != nil {
		record.code = llmProxyUnavailable
		llmError(w, 503, record.code, "managed model is unavailable")
		return
	}
	request.Header.Set("Authorization", "Bearer "+model.key)
	request.Header.Set("Content-Type", "application/json")
	if stream {
		request.Header.Set("Accept", "text/event-stream")
	} else {
		request.Header.Set("Accept", "application/json")
	}
	response, err := proxy.client.Do(request)
	if err != nil {
		record.code = "LLM_UPSTREAM_UNAVAILABLE"
		if ctx.Err() != nil {
			record.status = "cancelled"
		}
		llmError(w, 502, record.code, "managed model request failed")
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// Never return upstream error bodies/headers: they may disclose internal
		// endpoint details or credentials. Preserve meaningful status classes.
		record.code = "LLM_UPSTREAM_ERROR"
		status := 502
		if response.StatusCode == 400 || response.StatusCode == 429 {
			status = response.StatusCode
		}
		llmError(w, status, record.code, "managed model rejected the request")
		return
	}
	if stream {
		a.streamLLM(w, r, response, &record)
		return
	}
	const maxResponse = 32 << 20
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(payload) > maxResponse || !json.Valid(payload) {
		record.code = "LLM_UPSTREAM_RESPONSE_INVALID"
		if ctx.Err() != nil {
			record.status = "cancelled"
		}
		llmError(w, 502, record.code, "invalid managed model response")
		return
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(payload, &envelope) != nil || len(envelope.Error) > 0 && string(envelope.Error) != "null" {
		record.code = "LLM_UPSTREAM_ERROR"
		llmError(w, 502, record.code, "managed model rejected the request")
		return
	}
	record.usage = getLLMUsage(payload)
	if record.usage == nil {
		record.status = "usage_unavailable"
	} else {
		record.status = "succeeded"
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(redactLLMKey(payload, model.key))
}

// Redact a reflected deployment key even from an otherwise successful response.
func redactLLMKey(payload []byte, key string) []byte {
	encoded, _ := json.Marshal(key)
	payload = bytes.ReplaceAll(payload, []byte(key), []byte("[redacted]"))
	return bytes.ReplaceAll(payload, encoded[1:len(encoded)-1], []byte("[redacted]"))
}

func (a *Service) streamLLM(w http.ResponseWriter, r *http.Request, response *http.Response, record *llmCallRecord) {
	flusher, ok := w.(http.Flusher)
	if !ok || !strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		record.code = "LLM_UPSTREAM_RESPONSE_INVALID"
		llmError(w, 502, record.code, "streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(response.StatusCode)
	flusher.Flush()
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 16<<10), 16<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if bytes.HasPrefix(line, []byte("data:")) {
			payload := bytes.TrimSpace(line[5:])
			if usage := getLLMUsage(payload); usage != nil {
				record.usage = usage
			}
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if json.Unmarshal(payload, &envelope) == nil && len(envelope.Error) > 0 && string(envelope.Error) != "null" {
				record.code = "LLM_UPSTREAM_ERROR"
				_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"managed model stream failed\",\"type\":\"LLM_UPSTREAM_ERROR\"}}\n\n")
				flusher.Flush()
				return
			}
		}
		if _, err := w.Write(append(redactLLMKey(line, record.model.key), '\n')); err != nil {
			record.status = "cancelled"
			record.code = "LLM_CLIENT_DISCONNECTED"
			return
		}
		flusher.Flush()
	}
	if r.Context().Err() != nil {
		record.status = "cancelled"
		record.code = "LLM_CLIENT_DISCONNECTED"
		return
	}
	if scanner.Err() != nil {
		record.code = "LLM_UPSTREAM_STREAM_FAILED"
		return
	}
	if record.usage == nil {
		record.status = "usage_unavailable"
	} else {
		record.status = "succeeded"
	}
}
