package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/storageusage"
)

var errCloudBusy = errors.New("云存储暂时繁忙，请稍后重试")
var errCloudUnavailable = errors.New("云存储服务暂不可用")

func storageReason(err error) string {
	if errors.Is(err, errStorageExceeded) || errors.Is(err, errCloudBusy) {
		return err.Error()
	}
	return errCloudUnavailable.Error()
}

func removeTurn(dir string) {
	// Skill snapshots are read-only to the sandbox. Restore directory
	// write access only on our private copy before unlinking its files.
	_ = filepath.WalkDir(filepath.Join(dir, "skill-cache"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

// Parallel workers use private session state and compare the device memory
// version before publishing a change to its index.
func (c *config) stageWorker(id string) error {
	stage, err := os.MkdirTemp(filepath.Dir(c.shared.root), ".worker-")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stage)
		}
	}()
	c.turnDir = stage
	c.workerID = id
	c.StateDir = filepath.Join(stage, "state")
	for _, src := range []string{sharedStateDir(*c, id), filepath.Join(c.shared.root, "router-bot")} {
		dst := filepath.Join(stage, filepath.Base(src))
		if err = os.Mkdir(dst, 0700); err != nil {
			return err
		}
		if info, e := os.Lstat(src); e == nil {
			if !info.IsDir() {
				return errors.New("invalid worker directory")
			}
			if err = os.CopyFS(dst, os.DirFS(src)); err != nil {
				return err
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	c.routerBase, err = routerVersion(filepath.Join(stage, "router-bot"))
	ok = err == nil
	return err
}

func routerVersion(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if path == dir && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("invalid device memory")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		fmt.Fprintf(h, "%q:", path[len(dir):])
		_, err = io.Copy(h, file)
		return err
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

type workerChange struct{ staged, dest string }

func (c config) storageLease(ctx context.Context, token string) (func(), error) {
	started := time.Now()
	url := c.Server + "/internal/cloud-node/storage/"
	var grant struct{ Lease string }
	if err := hostCall(ctx, "POST", url+"lease", token, struct{}{}, &grant); err != nil {
		return nil, err
	}
	if grant.Lease == "" {
		return nil, errCloudUnavailable
	}
	return func() {
		if hostCall(context.Background(), "POST", url+"release", token, map[string]string{"lease": grant.Lease}, &struct{}{}) != nil {
			log.Printf("event=worker_storage class=release_failed worker_id=%s elapsed_ms=%d attempt=1", c.workerID, time.Since(started).Milliseconds())
		}
	}, nil
}

// Serialize only the final measured replacement. Keep displaced directories
// outside the account until the report is acknowledged; roll back on failure.
func (c config) publishWorker(ctx context.Context, token string, changes []workerChange) (err error) {
	s := c.shared
	var incoming int64
	for _, change := range changes {
		n, e := storageusage.FileBytes(ctx, change.staged)
		if e != nil {
			return e
		}
		incoming += n
	}
	started := time.Now()
	release, err := c.storageLease(ctx, token)
	if err != nil {
		return err
	}
	defer release()
	url := c.Server + "/internal/cloud-node/storage/"
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	for _, change := range changes {
		if filepath.Base(change.dest) == "router-bot" {
			current, e := routerVersion(change.dest)
			if e != nil {
				return e
			}
			if current != c.routerBase {
				staged, e := routerVersion(change.staged)
				if e != nil {
					return e
				}
				if staged != current {
					return errors.New("concurrent device memory change")
				}
			}
		}
		n, e := storageusage.FileBytes(ctx, change.dest)
		if e != nil {
			return e
		}
		incoming -= n
	}
	if err = s.reportLocked(ctx, c, token); err != nil {
		return err
	}
	if err = hostCall(ctx, "POST", url+"check", token, map[string]int64{"incoming_bytes": max(0, incoming)}, &protocol.CloudStorage{}); err != nil {
		return err
	}
	for _, change := range changes {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = os.MkdirAll(change.dest, 0700); err != nil {
			return err
		}
		if err = exchangeWorkerDirs(change.staged, change.dest); err != nil {
			return err
		}
		defer func() {
			if err != nil && exchangeWorkerDirs(change.staged, change.dest) != nil {
				log.Printf("event=worker_storage class=rollback_failed worker_id=%s elapsed_ms=%d attempt=1", c.workerID, time.Since(started).Milliseconds())
			}
		}()
	}
	return s.reportLocked(ctx, c, token)
}
