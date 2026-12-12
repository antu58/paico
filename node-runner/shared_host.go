package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/packages/storageusage"
)

var errStorageExceeded = errors.New("CLOUD_STORAGE_QUOTA_EXCEEDED")

var hostHTTP = &http.Client{Transport: &http.Transport{}, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

const sharedHealthFreshness = 15 * time.Second

// A successful authenticated Core inventory refresh proves that the shared
// supervisor is running, even on a fresh installation with no users yet.
// Expire readiness if a refresh stalls, rather than reporting an alive PID.
type sharedHostHealth struct{ lastSuccess atomic.Pointer[time.Time] }

func (h *sharedHostHealth) markReady(now time.Time) { h.lastSuccess.Store(&now) }
func (h *sharedHostHealth) markUnavailable()        { h.lastSuccess.Store(nil) }
func (h *sharedHostHealth) ready(now time.Time) bool {
	last := h.lastSuccess.Load()
	return last != nil && now.Sub(*last) < sharedHealthFreshness
}
func (h *sharedHostHealth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/healthz" {
		http.NotFound(w, r)
		return
	}
	if !h.ready(time.Now()) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func hostCall(ctx context.Context, method, url, token string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := hostHTTP
	if strings.HasSuffix(url, "/storage/lease") {
		client = &http.Client{Transport: hostHTTP.Transport, Timeout: 15 * time.Second, CheckRedirect: hostHTTP.CheckRedirect}
	}
	resp, err := client.Do(req)
	if err != nil {
		// Storage check errors can reach a task result. Transport errors
		// embed private service origins and internal request URLs.
		return errors.New("cloud node request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 && strings.HasSuffix(url, "/storage/lease") {
		return errCloudBusy
	}
	if resp.StatusCode == 413 {
		return errStorageExceeded
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("cloud node request returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Shared external adapters are explicitly configured against the existing
// read-only operator-provisioned CLI mount, never the physical-device PATH
// fallback. Preserve local operator overrides and the platform admission
// check/sandbox at execution. Paths remain valid config even when an
// administrator has not yet installed a CLI in the mount.
func sharedHostEngines() map[string]engine {
	engines := configuredAgents(config{})
	engines["pi"] = engine{Executable: "pi"}
	for _, name := range externalEngines {
		if _, ok := engines[name]; !ok {
			engines[name] = engine{Executable: filepath.Join("/data/cloud-agents/bin", name)}
		}
	}
	return engines
}

// Every virtual node uses the same register, heartbeat, queue and job loop as a computer.
func runSharedHost(ctx context.Context) error {
	server := strings.TrimRight(os.Getenv("CORE_SERVICE_URL"), "/")
	resource := strings.TrimRight(os.Getenv("RESOURCE_SERVICE_URL"), "/")
	for _, base := range []string{server, resource} {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("Core and resource origins required")
		}
	}
	secret := os.Getenv("CLOUD_NODE_SECRET")
	_ = os.Unsetenv("CLOUD_NODE_SECRET")
	root := os.Getenv("WORKER_WORKSPACES_DIR")
	if len(secret) < 32 || !filepath.IsAbs(root) {
		return errors.New("shared node credential and absolute Worker root required")
	}
	health := &sharedHostHealth{}
	listener, err := net.Listen("tcp4", "127.0.0.1:8091")
	if err != nil {
		return fmt.Errorf("shared node health listener: %w", err)
	}
	check := &http.Server{Handler: health, ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second}
	defer check.Close()
	go func() {
		if err := check.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("shared node health listener stopped: %v", err)
		}
	}()
	running := map[string]context.CancelFunc{}
	var wg sync.WaitGroup
	defer func() {
		for _, cancel := range running {
			cancel()
		}
		wg.Wait()
	}()
	for ctx.Err() == nil {
		var users map[string]string
		if err := hostCall(ctx, "GET", server+"/internal/cloud-node/users", secret, nil, &users); err != nil {
			health.markUnavailable()
			log.Print("cloud host registration unavailable")
		} else {
			for u, stop := range running {
				if _, ok := users[u]; !ok {
					stop()
					delete(running, u)
				}
			}
			for user, token := range users {
				if _, ok := running[user]; ok || !validID.MatchString(user) {
					continue
				}
				dir := filepath.Join(root, user)
				if err := os.MkdirAll(dir, 0700); err != nil {
					return err
				}
				child, cancel := context.WithCancel(ctx)
				running[user] = cancel
				cfg := config{Server: server, NodeID: "cloud", Name: "云电脑", UserID: user, DeviceType: "server", StateDir: dir, DisableTerminal: true, Engines: sharedHostEngines(), shared: &sharedTenant{root: dir, resource: resource}}
				wg.Go(func() {
					samples := &nodeTelemetry{}
					for child.Err() == nil {
						if err := cfg.shared.report(child, cfg, token); err == nil {
							err = connect(child, cfg, token, samples)
							if child.Err() == nil {
								log.Printf("cloud node disconnected: %v", err)
							}
						}
						select {
						case <-child.Done():
							return
						case <-time.After(2 * time.Second):
						}
					}
				})
			}
			health.markReady(time.Now())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}

type sharedTenant struct {
	root, resource string
	reportMu       sync.Mutex
}

func (s *sharedTenant) report(ctx context.Context, c config, token string) error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	return s.reportLocked(ctx, c, token)
}
func (s *sharedTenant) reportLocked(ctx context.Context, c config, token string) error {
	n, err := storageusage.FileBytes(ctx, s.root)
	if err != nil {
		return err
	}
	return hostCall(ctx, "POST", c.Server+"/internal/cloud-node/storage/report", token, map[string]int64{"revision": time.Now().UnixNano(), "file_bytes": n}, &protocol.CloudStorage{})
}
func (s *sharedTenant) check(ctx context.Context, c config, token string, bytes int64) error {
	if err := s.report(ctx, c, token); err != nil {
		return err
	}
	return hostCall(ctx, "POST", c.Server+"/internal/cloud-node/storage/check", token, map[string]int64{"incoming_bytes": bytes}, &protocol.CloudStorage{})
}
func sharedJobDir(c config, id string) string   { return filepath.Join(c.shared.root, "jobs", id) }
func sharedStateDir(c config, id string) string { return filepath.Join(sharedJobDir(c, id), "state") }

// Memory belongs to the device/account, not the transient job state.
func routerStateDir(c config) string {
	if c.turnDir != "" {
		return c.turnDir
	}
	if c.shared != nil {
		return c.shared.root
	}
	return c.StateDir
}

func prepareSharedHome(c config, engine string) (string, error) {
	home := filepath.Join(c.StateDir, "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		return "", err
	}
	// Copy only the selected CLI's operator-provisioned login files.
	paths := map[string][]string{"gemini": {".gemini/oauth_creds.json", ".gemini/google_accounts.json", ".gemini/settings.json"}, "zcode": {".zcode/auth.json", ".zcode/v2/credentials.json", ".zcode/config.json"}, "agy": {".gemini/antigravity-cli/antigravity-oauth-token", ".gemini/oauth_creds.json", ".gemini/credentials.json", ".gemini/settings.json"}, "codex": {".codex/auth.json", ".codex/config.toml"}, "claude": {".claude/.credentials.json", ".claude.json"}}
	for _, rel := range paths[engine] {
		src := filepath.Join(os.Getenv("HOME"), rel)
		f, err := os.Open(src)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
		f.Close()
		if err != nil || len(b) > 2<<20 {
			return "", errors.New("invalid CLI login profile")
		}
		dst := filepath.Join(home, rel)
		if _, err = os.Lstat(dst); err == nil {
			continue
		}
		if _, err = privateStatePath(home, dst, true); err != nil {
			return "", err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		_, err = out.Write(b)
		closeErr := out.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return home, nil
}
func sharedCommand(ctx context.Context, c config, exe string, args, files []string, workspace, sessionDir, piProfile string) *exec.Cmd {
	rules := []string{"rw", workspace, "ro", c.StateDir, "rw", filepath.Join(c.StateDir, "home"), "rx", "/opt/skiff", "rx", "/data/cloud-agents/bin"}
	router := filepath.Join(routerStateDir(c), "router-bot")
	// Keep the rules and the rest of the router directory read-only. The
	// topic directory is the only subtree writable by the sandboxed agent.
	rules = append(rules, "ro", router, "rw", filepath.Join(router, "memory"))
	if piProfile != "" {
		rules = append(rules, "rw", piProfile)
	} else {
		// External CLIs retain their native file behavior. Pi uses the
		// supervisor's narrow atomic index writer instead.
		rules = append(rules, "rw", filepath.Join(router, "MEMORY.md"))
	}
	if sessionDir != "" {
		rules = append(rules, "rw", sessionDir)
	}
	for _, f := range files {
		rules = append(rules, "ro", filepath.Dir(f))
	}
	rules = append(rules, "--", exe)
	return exec.CommandContext(ctx, "/usr/local/bin/skiff-sandbox", append(rules, args...)...)
}

func (q *workerQueue) cleanSharedWorkspace(ctx context.Context, m protocol.Message, token string) error {
	q.mu.Lock()
	if q.running[m.WorkerID] != nil {
		q.mu.Unlock()
		return nil
	}
	dir := sharedStateDir(q.config, m.WorkerID)
	if m.RemoveWorkspace {
		dir = sharedJobDir(q.config, m.WorkerID)
	}
	err := os.RemoveAll(dir)
	// Before the volume split these directories held per-task temporary state.
	for _, root := range []string{"workers", "router-bot/sessions"} {
		if err == nil {
			legacy := filepath.Join(q.config.shared.root, "legacy", root, m.WorkerID)
			path, resolveErr := privateStatePath(q.config.shared.root, legacy, false)
			if resolveErr == nil {
				err = os.RemoveAll(path)
			} else if !os.IsNotExist(resolveErr) {
				err = resolveErr
			}
		}
	}
	q.mu.Unlock()
	if err != nil {
		return err
	}
	if err = q.config.shared.report(ctx, q.config, token); err != nil {
		return err
	}
	return q.conn.send(protocol.Message{Type: "worker_workspace_cleaned", WorkerID: m.WorkerID, RemoveWorkspace: m.RemoveWorkspace})
}

// Give the Pi file writer a turn-scoped loopback capability for admission
// and atomic publication of the single persistent memory index.
func (s sharedWorkspace) writeAdmission(ctx context.Context, c config, token string) (string, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	var key [32]byte
	rand.Read(key[:])
	path := "/" + hex.EncodeToString(key[:])
	srv := &http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == path+"/memory-index" {
			var edit struct {
				Expected string  `json:"expected"`
				Content  *string `json:"content"`
			}
			// JSON escaping can expand each byte to six bytes.
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*(64<<10)+1024))
			dec.DisallowUnknownFields()
			if dec.Decode(&edit) != nil || edit.Content == nil || len(*edit.Content) > 64<<10 || len(edit.Expected) != 2*sha256.Size || dec.Decode(new(any)) != io.EOF {
				http.Error(w, "invalid memory index", 400)
				return
			}
			requestCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(r.Context(), cancel)
			defer stop()
			writeSharedMemoryIndex(requestCtx, c, s, token, edit.Expected, *edit.Content, w)
			return
		}
		var delta int64
		if r.Method != "POST" || r.URL.Path != path || json.NewDecoder(http.MaxBytesReader(w, r.Body, 32)).Decode(&delta) != nil || delta < 0 {
			http.NotFound(w, r)
			return
		}
		if err := s.check(ctx, c, token, delta); err != nil {
			http.Error(w, "storage unavailable or quota exceeded", 413)
			return
		}
		w.WriteHeader(204)
	})}
	go srv.Serve(ln)
	return "http://" + ln.Addr().String() + path, func() { _ = srv.Close() }, nil
}

// Cloud Pi can atomically replace the persistent memory index without
// granting write access to its parent directory (and managed rules).
func writeSharedMemoryIndex(ctx context.Context, c config, s sharedWorkspace, token, expected, content string, w http.ResponseWriter) {
	if !safeRouterMemoryText(content, token) {
		http.Error(w, "device memory must not contain credentials", 400)
		return
	}
	state := routerStateDir(c)
	file := filepath.Join(state, "router-bot", "MEMORY.md")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, "invalid memory index", 409)
		return
	}
	data, err := readPrivateState(state, file, 64<<10)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != expected {
		http.Error(w, "memory index changed", 409)
		return
	}
	if err = s.check(ctx, c, token, max(0, int64(len(content)-len(data)))); err != nil {
		http.Error(w, "storage unavailable or quota exceeded", 413)
		return
	}
	routerMemoryMu.Lock()
	defer routerMemoryMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err = replaceRouterIndex(file, info, content); err != nil {
		http.Error(w, "memory index changed", 409)
		return
	}
	w.WriteHeader(204)
}
