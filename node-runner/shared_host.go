package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/storageusage"
)

var errStorageExceeded = errors.New("CLOUD_STORAGE_QUOTA_EXCEEDED")

var hostHTTP = &http.Client{Transport: &http.Transport{}, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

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
