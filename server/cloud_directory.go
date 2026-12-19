package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const (
	storeUnavailable     = "CLOUD_STORE_UNAVAILABLE: 密钥存储不可用"
	accountChanged       = "CLOUD_ACCOUNT_CHANGED: 账号已变化"
	directoryFailed      = "CLOUD_DIRECTORY_FAILED: 获取模型目录失败"
	directoryUnsupported = "CLOUD_DIRECTORY_UNSUPPORTED: 此接口不支持模型目录"
)

// Nonempty model IDs on older connections still pin exactly one model.
func (r accountRecord) discovered() bool { return r.Provider == "openai-completions" && r.Model == "" }
func (r accountRecord) revision() string { return cloudRevision(r.Owner, r.ID, r.Binding, r.Version) }
func validCloudKey(value string) bool {
	return len(value) >= 6 && len(value) <= 8192 && strings.IndexFunc(value, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func (a *app) discoverCloudModels(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Provider string          `json:"provider"`
		Base     string          `json:"base_url"`
		Key      json.RawMessage `json:"api_key"`
		ID       string          `json:"account_id"`
		Revision string          `json:"revision"`
	}
	readCLIInput(w, r, &in)
	require(in.Provider == "openai-completions", 400, invalidSelection)
	require(cloudStoreAvailable(), 503, storeUnavailable)
	value := ""
	if in.Key != nil {
		defer clear(in.Key)
		require(json.Unmarshal(in.Key, &value) == nil && validCloudKey(value), 400, "INVALID_CLOUD_ACCOUNT")
	}
	models := a.connectionModels(r.Context(), user, in.ID, in.Revision, normalizedBase(in.Base, invalidPublicBase), value)
	jsonOut(w, 200, map[string]any{"models": models})
}

// An edit can reuse a stored key only at the same provider and base path.
// Never keep a row lock across the outbound request or cache a draft secret.
func (a *app) connectionModels(ctx context.Context, user, key, revision, base, value string) []modelOption {
	require(a.cloudPublicText(base, true) && !cloudKeyMarker.MatchString(base) && !privateMemoryContent.MatchString(base), 400, "INVALID_CLOUD_ACCOUNT")
	if key != "" {
		require(keyID.MatchString(key), 404, notFoundAccount)
		tx(ctx, a.db, func(t *sql.Tx) {
			r, ok := loadAccount(ctx, t, user, key, true)
			require(ok && activeUser(ctx, t, user), 404, notFoundAccount)
			require(r.Enabled && r.revision() == revision, 409, accountChanged)
			old := r.open(t)
			defer clear(old)
			if value == "" {
				value = string(old)
			}
			require(r.Provider == "openai-completions" && r.URL == base || value != string(old), 400, "CLOUD_KEY_REQUIRED")
			require(!strings.Contains(strings.ToLower(base), strings.ToLower(string(old))), 400, "INVALID_CLOUD_ACCOUNT")
		})
	} else {
		require(revision == "", 400, invalidSelection)
	}
	require(validCloudKey(value) && !strings.Contains(strings.ToLower(base), strings.ToLower(value)), 400, "CLOUD_KEY_REQUIRED")
	models := a.fetchDirectory(ctx, base, value)
	if key != "" {
		current, found := loadAccount(ctx, a.db, user, key, false)
		require(found && current.Enabled && current.revision() == revision, 409, accountChanged)
	}
	return models
}

func (a *app) fetchDirectory(ctx context.Context, base, value string) []modelOption {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	require(err == nil, 400, invalidSelection)
	req.Header.Set("Authorization", "Bearer "+value)
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Accept", "application/json")
	transport := a.directoryTransport
	if transport == nil {
		tr := publicTransport()
		defer tr.CloseIdleConnections()
		transport = tr
	}
	// One RoundTrip. Never follow a redirect, switch endpoints or run inference.
	resp, err := transport.RoundTrip(req)
	require(err == nil, 503, directoryFailed)
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403:
		fail(403, "CLOUD_DIRECTORY_DENIED: 请检查密钥和目录权限")
	case 404, 405, 501:
		fail(422, directoryUnsupported)
	case 200:
	default:
		fail(503, directoryFailed)
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	defer clear(raw)
	require(err == nil && len(raw) <= limit, 503, directoryFailed)
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require(json.Unmarshal(raw, &result) == nil && result.Data != nil, 422, directoryUnsupported)
	seen := map[string]bool{}
	secret := strings.ToLower(value)
	var ids strings.Builder
	models := []modelOption{}
	for _, m := range result.Data {
		if !seen[m.ID] && protocol.ValidAgentModelID(m.ID) && a.cloudPublicText(m.ID, true) && !cloudKeyMarker.MatchString(m.ID) && !strings.Contains(strings.ToLower(m.ID), secret) {
			ids.WriteString(m.ID)
			seen[m.ID] = true
			models = append(models, modelOption{ID: m.ID})
		}
	}
	// Reject credentials split across otherwise valid identifiers.
	require(!strings.Contains(strings.ToLower(ids.String()), secret), 503, directoryFailed)
	return models
}
