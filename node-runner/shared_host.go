package main

import (
	"bytes"
	"context"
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
	"syscall"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/storageusage"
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

// Only retain the validator after successfully decoding a complete inventory.
// A transport or decoding failure forces a full reconciliation on recovery.
func fetchSharedUsers(ctx context.Context, server, secret, tag string) (map[string]string, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", server+"/internal/cloud-node/users", nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	resp, err := hostHTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && tag != "" {
		return nil, tag, nil
	}
	var users map[string]string
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&users) != nil || users == nil {
		return nil, "", errors.New("invalid inventory")
	}
	return users, resp.Header.Get("ETag"), nil
}

// Shared external adapters are explicitly configured against the existing
// read-only operator-provisioned CLI mount, never the physical-device PATH
// fallback. Preserve local operator overrides and the platform admission
// check/sandbox at execution. Paths remain valid config even when an
// administrator has not yet installed a CLI in the mount.
func sharedHostEngines() map[string]engine {
	engines := configuredAgents(config{})
	for _, name := range externalEngines {
		if _, ok := engines[name]; !ok {
			bin := name
			if name == "cursor" {
				bin = "cursor-agent"
			}
			engines[name] = engine{Executable: filepath.Join(containerBin, bin)}
		}
	}
	return engines
}

// Every virtual node uses the same register, heartbeat, queue and job loop as a computer.
func runSharedHost(ctx context.Context) error {
	server := strings.TrimRight(os.Getenv("CORE_SERVICE_URL"), "/")
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("core origin required")
	}
	secret := os.Getenv("CLOUD_NODE_SECRET")
	_ = os.Unsetenv("CLOUD_NODE_SECRET")
	root := os.Getenv("WORKER_WORKSPACES_DIR")
	if len(secret) < 32 || !filepath.IsAbs(root) {
		return errors.New("shared node credential and absolute Worker root required")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	containers, err := containerSettings(root)
	if err != nil {
		return err
	}
	if containers != nil {
		if err := containers.recover(ctx); err != nil {
			return err
		}
		defer containers.close()
	}
	health := &sharedHostHealth{}
	uploads := &cloudUploads{secret: secret}
	mux := http.NewServeMux()
	mux.Handle("/healthz", health)
	mux.Handle("POST /internal/cloud-uploads", uploads)
	listener, err := net.Listen("tcp4", ":8091")
	if err != nil {
		return fmt.Errorf("shared node health listener: %w", err)
	}
	check := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 80 * time.Second, IdleTimeout: 30 * time.Second}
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
	tag := ""
	for ctx.Err() == nil {
		var users map[string]string
		users, tag, err = fetchSharedUsers(ctx, server, secret, tag)
		if err != nil {
			health.markUnavailable()
			log.Print("cloud host registration unavailable")
		} else if users == nil {
			health.markReady(time.Now())
		} else {
			for u, stop := range running {
				if _, ok := users[u]; !ok {
					stop()
					uploads.tenants.Delete(u)
					delete(running, u)
				}
			}
			for user, token := range users {
				if _, ok := running[user]; ok || !validID.MatchString(user) {
					continue
				}
				dir := filepath.Join(root, user)
				if err := ensureRouterDirectory(dir); err != nil {
					return err
				}
				child, cancel := context.WithCancel(ctx)
				running[user] = cancel
				cfg := config{Server: server, NodeID: "cloud", Name: "云电脑", UserID: user, DeviceType: "server", StateDir: dir, DisableTerminal: true, Engines: sharedHostEngines(), shared: &sharedTenant{root: dir, box: containers.forUser(user)}}
				uploads.tenants.Store(user, uploadTenant{cfg, token})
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
	root     string
	box      *userContainer
	reportMu sync.Mutex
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
	// Copilot, Cursor and Kimi refresh from the same cliProfiles allowlist
	// as personal login, using the isolated profile reader and writer.
	if engine == "agy" {
		if err := removeProfile(c.StateDir, engine); err != nil {
			return "", err
		}
		if err := copyCLIProfile(os.Getenv("HOME"), home, engine); err != nil {
			_ = removeProfile(c.StateDir, engine)
			return "", err
		}
		return home, nil
	}
	if isolatedCLI(engine) {
		if err := copyCLIProfile(os.Getenv("HOME"), home, engine); err != nil {
			return "", err
		}
		return home, nil
	}
	paths := cliProfiles[engine]
	switch engine {
	case "zcode":
		paths = []string{".zcode/auth.json", ".zcode/v2/credentials.json", ".zcode/config.json"}
	}
	for _, rel := range paths {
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

func sharedCommand(ctx context.Context, c config, exe string, args, files []string, workspace string) *exec.Cmd {
	rules := []string{"rw", workspace, "ro", c.StateDir, "rw", filepath.Join(c.StateDir, "home"), "rx", "/opt/skiff", "rx", "/data/cloud-agents/bin"}
	router := filepath.Join(routerStateDir(c), "router-bot")
	rules = append(rules, "ro", router, "rw", filepath.Join(router, "memory"))
	rules = append(rules, "rw", filepath.Join(router, "MEMORY.md"))
	for _, f := range files {
		rules = append(rules, "ro", filepath.Dir(f))
	}
	rules = append(rules, "--", exe)
	cmd := exec.CommandContext(ctx, "/usr/local/bin/skiff-sandbox", append(rules, args...)...)
	configureProcess(cmd)
	// Let the supervisor escalate and reap descendants in other groups;
	// the generic process-group SIGKILL would kill the supervisor first.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	return cmd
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
