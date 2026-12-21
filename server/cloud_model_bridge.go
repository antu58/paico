package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/server/secrets"
)

// Only an OAuth writeback may outlive its parent request. The child never gets
// Core's bearer, the login capability, or the decryption key for a custom URL.
type modelLease struct {
	User, Account, Binding, Model string
	Login, Save, Test             bool
	forwarded                     atomic.Bool
	version                       atomic.Int64
	quotaVersion                  *atomic.Int64
	mu                            sync.Mutex
	packet, written               [sha256.Size]byte
	staged                        string
	aborting                      bool
}

func (a *app) issueModelLease(l *modelLease) string {
	token := id() + id()
	a.modelLeases.Store(token, l)
	return token
}

// Distinct, single-use AEAD keys for each direction of each lease. No
// credential is embedded in chat input, grants, logs or the public login DTO.
func (a *app) modelPacket(ticket, operation string) cipher.AEAD {
	k := sha256.Sum256([]byte("paico/runtime/v1:" + operation + ":" + ticket + ":" + a.runtimeSecret))
	block, err := aes.NewCipher(k[:])
	must(err)
	box, err := cipher.NewGCMWithRandomNonce(block)
	must(err)
	return box
}

func (a *app) modelBridge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireRuntimeCredential(r)
	op := r.PathValue("op")
	ticket := r.Header.Get("X-Model-Lease")
	raw, ok := a.modelLeases.Load(ticket)
	require(ok, 403, cliUnavailable)
	l := raw.(*modelLease)
	google := l.Login && l.Account == googleID
	if google || l.Save {
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	switch {
	case google:
		require(op == "stage" || op == "login" || op == "status" || op == "rollback", 403, cliUnavailable)
	case l.Login:
		require(op == "login" && a.modelLeases.CompareAndDelete(ticket, l), 403, cliUnavailable)
	case l.Save:
		require(op == "refresh" || op == "reauth", 403, cliUnavailable)
	default:
		require(op == "material", 403, cliUnavailable)
	}
	var plain []byte
	if op == "refresh" || op == "login" && !google {
		var packet []byte
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
		require(err == nil && json.Unmarshal(raw, &packet) == nil, 400, cliUnavailable)
		plain, err = a.modelPacket(ticket, op).Open(nil, nil, packet, nil)
		defer clear(plain)
		require(err == nil && json.Valid(plain), 400, cliUnavailable)
		if l.Save {
			sum := sha256.Sum256(packet)
			require(l.packet == [sha256.Size]byte{} || l.packet == sum, 403, cliUnavailable)
			l.packet = sum
		}
	} else if op == "reauth" {
		require(l.packet == [sha256.Size]byte{} && a.modelLeases.CompareAndDelete(ticket, l), 403, cliUnavailable)
	}
	ctx := r.Context()

	// Verify membership before opening the transaction. Only publish the
	// forwarding version after the same account revision has been checked.
	var verified int64
	if op == "material" && keyID.MatchString(l.Account) {
		rec, ok := loadAccount(ctx, a.db, l.User, l.Account, false)
		require(ok && rec.Enabled && rec.Binding == l.Binding && l.version.Load() == 0, 409, invalidSelection)
		if rec.discovered() {
			require(a.userManaged() && !l.Test, 409, invalidSelection)
			models := a.models(ctx, rec, true)
			require(slices.ContainsFunc(models, func(m modelOption) bool { return m.ID == l.Model }), 409, invalidSelection)
			verified = rec.Version
		}
	}
	var out any = struct{}{}
	var warm accountRecord
	tx(ctx, a.db, func(t *sql.Tx) {
		// Called back while an owner request may already hold the projection
		// gate. Fence the mode switch at the database boundary, not recursively.
		exec(ctx, t, `SELECT pg_advisory_xact_lock_shared(4075140)`)
		require(l.Save || op == "status" || op == "rollback" || exists(ctx, t, `SELECT FROM platform_settings WHERE key='user_managed_models' AND value::boolean`), 409, invalidSelection)
		userLock(ctx, t, l.User)
		if google || op == "refresh" {
			current, _ := a.modelLeases.Load(ticket)
			require(current == l, 403, cliUnavailable)
		}
		require(exists(ctx, t, "SELECT FROM users WHERE id=$1 AND deleted_at IS NULL", l.User), 404, notFoundAccount)
		if google {
			p := readCLI(ctx, t, l.User)
			binding := r.Header.Get("X-Google-Binding")
			require(validID.MatchString(binding) && binding != l.Binding, 400, invalidSelection)
			if op == "stage" {
				require(l.staged == "" && p.GoogleBinding == l.Binding, 409, invalidSelection)
				requireGoogleIdle(ctx, t, l.User)
				l.staged = binding
				a.accountQuotas.Delete(cloudRevision(l.User, googleID, l.Binding, 0))
				exec(ctx, t, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences,'{google_pending}',to_jsonb($2::text)) WHERE id=$1`, l.User, binding)
			} else {
				require(l.staged == binding, 409, invalidSelection)
				pending := p.GoogleBinding == l.Binding && p.GooglePending == binding
				if op == "status" {
					// A final negative verdict fences even a late commit. Keep
					// dispatch blocked until Runtime restores the previous home.
					require(pending || p.GoogleBinding == binding, 409, invalidSelection)
					l.aborting = pending
					out = map[string]bool{"committed": !pending}
					return
				}
				require(pending, 409, invalidSelection)
				if op == "rollback" {
					exec(ctx, t, `UPDATE users SET cloud_preferences=cloud_preferences-'google_pending' WHERE id=$1`, l.User)
				} else {
					require(!l.aborting, 409, invalidSelection)
					exec(ctx, t, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences-'google_pending','{google_binding}',to_jsonb($2::text)) WHERE id=$1`, l.User, binding)
				}
			}
			notifyCLI(ctx, t, l.User)
			return
		}
		rec, found := loadAccount(ctx, t, l.User, l.Account, true)
		require(rec.Binding == l.Binding && (found && rec.Enabled || l.Login), 409, invalidSelection)
		if op == "material" {
			current, _ := a.modelLeases.Load(ticket)
			require(current == l && l.version.Load() == 0, 409, cliUnavailable)
			result := map[string]any{"provider": rec.Provider, "protocol": rec.protocol(), "version": 1}
			if rec.protocol() == "" {
				b := rec.open(t)
				defer clear(b)
				result["sealed"] = a.modelPacket(ticket, op).Seal(nil, nil, b, nil)
			} else if rec.discovered() {
				require(verified == rec.Version, 409, invalidSelection)
			} else {
				require(rec.Model == l.Model, 409, invalidSelection)
			}
			if loginFor(l.Account).provider != "" {
				// Independent, single-effect writeback. Never accepted for
				// material, proxy traffic or login, even while the parent is live.
				save := &modelLease{User: l.User, Account: l.Account, Binding: l.Binding, Save: true}
				save.version.Store(rec.Version)
				if l.Account == codexAccount && l.Model != "" {
					l.quotaVersion = &atomic.Int64{}
					l.quotaVersion.Store(rec.Version)
					save.quotaVersion = l.quotaVersion
					a.quotaSlot(cloudRevision(l.User, l.Account, l.Binding, rec.Version))
				}
				key := a.issueModelLease(save)
				time.AfterFunc(35*time.Second, func() { a.modelLeases.Delete(key) })
				result["writeback"] = key
			}
			require(l.version.CompareAndSwap(0, rec.Version), 409, cliUnavailable)
			out = result
			return
		}
		require(loginFor(l.Account).provider != "" && l.Account != googleID, 403, cliUnavailable)
		// Match the exact encrypted row, not just version+1: another
		// writeback may have won that CAS. This also covers an ambiguous COMMIT.
		if op == "refresh" && rec.Version == l.version.Load()+1 && l.written == sha256.Sum256(rec.Ciphertext) {
			return
		}
		require(l.Login || l.Save && rec.Version == l.version.Load(), 409, cliUnavailable)
		if found && (l.Login || op == "reauth") {
			a.revokePiExecution(ctx, t, rec)
		}
		a.accountQuotas.Delete(cloudRevision(l.User, l.Account, rec.Binding, rec.Version))
		if op == "reauth" {
			// OAuth has no manual disable. Persist the invalid grant until login.
			changed(ctx, t, "UPDATE cloud_model_accounts SET enabled=false WHERE user_id=$1 AND id=$2 AND version=$3", l.User, l.Account, rec.Version)
			notifyCLI(ctx, t, l.User)
			return
		}
		if l.Login {
			rec.Provider = loginFor(l.Account).provider
			rec.Enabled = true
			rec.Binding = id()
		}
		rec.save(ctx, t, plain)
		if l.Login {
			warm.Owner, warm.ID, warm.Provider = l.User, l.Account, rec.Provider
			warm.Binding, warm.Version = rec.Binding, rec.Version
		}
		if l.Save {
			l.written = sha256.Sum256(rec.Ciphertext)
			if l.quotaVersion != nil {
				l.quotaVersion.Store(rec.Version)
				a.quotaSlot(cloudRevision(l.User, l.Account, l.Binding, rec.Version))
			}
		}
		notifyCLI(ctx, t, l.User)
	})
	if warm.ID != "" {
		a.modelCatalog(warm, false)
	}
	if l.Login && op != "status" || op == "reauth" {
		a.workspaceCLI.invalidate(l.User)
	}
	jsonOut(w, 200, out)
}
func requireGoogleIdle(ctx context.Context, t *sql.Tx, user string) {
	require(!exists(ctx, t, "SELECT FROM workers WHERE user_id=$1 AND node_id='cloud' AND engine='agy' AND auth_kind='cli_login' AND status IN "+collaborationActive, user), 409, "CLOUD_EXECUTION_ACTIVE")
}

// A fresh transport and a single RoundTrip for each directory or stream.
// No redirect handling, proxy fallback or reuse of a previous resolution.
func (a *app) modelRoundTrip(req *http.Request) (*http.Response, error) {
	if a.modelTransport != nil {
		return a.modelTransport.RoundTrip(req)
	}
	tr := publicTransport()
	tr.DisableKeepAlives = true
	tr.ResponseHeaderTimeout = 90 * time.Second
	return tr.RoundTrip(req)
}

// Only Pi's two fixed streaming POST shapes can leave Core. Each new
// connection resolves all addresses and dials a checked IP without proxies.
func (a *app) forwardModel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ticket, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		ticket = r.Header.Get("x-api-key")
	}
	raw, ok := a.modelLeases.Load(ticket)
	require(ok, 403, cliUnavailable)
	l := raw.(*modelLease)
	require(!l.Login && l.version.Load() > 0 && a.userManaged() && keyID.MatchString(l.Account), 403, cliUnavailable)
	var body map[string]json.RawMessage
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	require(err == nil && json.Unmarshal(b, &body) == nil, 400, cliUnavailable)
	var model string
	require(json.Unmarshal(body["model"], &model) == nil && model == l.Model && string(body["stream"]) == "true", 400, invalidSelection)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
	defer cancel()
	require(len(r.Header.Values("Authorization"))+len(r.Header.Values("X-Api-Key")) == 1, 400, invalidSelection)
	var rec accountRecord
	var value []byte
	tx(ctx, a.db, func(t *sql.Tx) {
		var ok bool
		rec, ok = loadAccount(ctx, t, l.User, l.Account, true)
		require(ok && rec.Enabled && rec.Binding == l.Binding && rec.Version == l.version.Load() && (rec.discovered() || rec.Model == model) && rec.protocol() != "", 409, invalidSelection)
		value = rec.open(t)
	})
	defer clear(value)
	path := "/chat/completions"
	anthropic := rec.protocol() == "anthropic-messages"
	if anthropic {
		path = "/v1/messages"
	}
	require(anthropic != bearer && (r.URL.RawQuery == "" || anthropic && r.URL.RawQuery == "beta=true") && r.URL.Path == "/internal/v1/cloud-proxy"+path, 400, invalidSelection)
	require(!l.Test || l.forwarded.CompareAndSwap(false, true), 409, cliUnavailable)
	req, err := http.NewRequestWithContext(ctx, "POST", rec.endpoint()+path, bytes.NewReader(mustJSON(body)))
	require(err == nil, 400, invalidSelection)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if anthropic {
		req.Header.Set("x-api-key", string(value))
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+string(value))
	}
	resp, err := a.modelRoundTrip(req)
	require(err == nil, 503, cliUnavailable)
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	require(resp.StatusCode == 200 && err == nil && media == "text/event-stream", 503, cliUnavailable)
	a.proxyStream(w, ticket, resp.Body, value, anthropic)
}

func (a *app) proxyStream(w http.ResponseWriter, ticket string, body io.Reader, value []byte, anthropic bool) {
	if !forwardStream(w, body, value, anthropic, 32<<20) {
		// A provider/SDK retry cannot turn an unsafe partial reply into success.
		a.modelLeases.Delete(ticket)
	}
}

func (a *app) testModel(w http.ResponseWriter, r *http.Request, user, key string) {
	rec, ok := loadAccount(r.Context(), a.db, user, key, false)
	require(ok && keyID.MatchString(key), 404, notFoundAccount)
	require(rec.Enabled && !rec.discovered(), 409, invalidSelection)
	_, busy := a.modelTests.LoadOrStore(user, true)
	require(!busy, 429, "CLOUD_TEST_LIMIT")
	time.AfterFunc(30*time.Second, func() { a.modelTests.Delete(user) })
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	ticket := a.issueModelLease(&modelLease{User: user, Account: key, Binding: rec.Binding, Model: rec.Model, Test: true})
	defer a.modelLeases.Delete(ticket)
	code := a.cliCall(ctx, user, "POST", "/test", map[string]string{"account_id": key, "model": rec.Model, "lease": ticket}, nil)
	require(code == 200, code, "CLOUD_TEST_FAILED: 模型测试失败")
	w.WriteHeader(204)
}

func cloudStoreAvailable() bool {
	store, err := secrets.Open(nil)
	return err == nil && store.Capabilities().Driver == "local"
}
