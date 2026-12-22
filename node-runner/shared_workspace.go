package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"

	"github.com/antu58/paico/packages/storageusage"
)

// CLI output stays on the host's temporary filesystem until Core admits
// its measured size. The same working path is reused when a native CLI resumes.
type sharedWorkspace struct {
	work, saved, mode string
	previousBytes     int64
	unmount           func() error
	base              tree
}

func prepareSharedWorkspace(ctx context.Context, c config, id string) (sharedWorkspace, error) {
	w := sharedWorkspace{
		work:  filepath.Join(os.TempDir(), "skiff-worker-turns", c.UserID, id, "merged"),
		saved: filepath.Join(sharedJobDir(c, id), "workspace"),
	}
	if box := c.shared.box; box != nil {
		// Keep pre-upgrade worker turns resumable in their own legacy tree.
		// New tasks share the account workspace, independent of task cleanup.
		if _, err := os.Lstat(w.saved); os.IsNotExist(err) {
			w.saved = filepath.Join(c.shared.root, "workspace")
		}
		w.work = filepath.Join(box.dir, "workspace")
	}
	// Recover either side of an interrupted publish before opening the next turn.
	if _, err := os.Stat(w.saved + ".previous"); err == nil {
		if _, err = os.Stat(w.saved); errors.Is(err, os.ErrNotExist) {
			if err = os.Rename(w.saved+".previous", w.saved); err != nil {
				return w, err
			}
		} else if err != nil {
			return w, err
		} else if err = os.RemoveAll(w.saved + ".previous"); err != nil {
			return w, err
		}
	}
	if err := os.RemoveAll(w.saved + ".next"); err != nil {
		return w, err
	}
	if err := os.MkdirAll(w.saved, 0700); err != nil {
		return w, err
	}
	if info, err := os.Lstat(w.saved); err != nil || !info.IsDir() {
		return w, errors.New("invalid cloud workspace")
	}
	source := w.saved
	if b, e := readPrivateState(c.StateDir, filepath.Join(c.StateDir, "baseline.json"), 128<<20); e == nil {
		if json.Unmarshal(b, &w.base) != nil || w.base == nil {
			return w, os.ErrInvalid
		}
		source = filepath.Join(c.StateDir, "pending-work")
	} else if c.StateDir != "" && !os.IsNotExist(e) {
		return w, e
	}
	var err error
	w.previousBytes, err = storageusage.FileBytes(ctx, w.saved)
	if err != nil {
		return w, err
	}
	if c.shared.box == nil {
		if w.work, err = privateStatePath(os.TempDir(), w.work, true); err != nil {
			return w, err
		}
		if err = os.Mkdir(w.work, 0700); err != nil {
			return w, err
		}
		// A warm container already has a fixed, non-recursive bind mount.
		// A supervisor mount would not be visible in that namespace.
		w.mode, w.unmount = mountWorkspace(ctx, source, w.work)
	}
	var base tree
	if w.unmount != nil {
		base, _, err = scanWorkspace(ctx, w.work, "")
	} else {
		base, w.mode, err = scanWorkspace(ctx, source, w.work)
	}
	if w.base == nil {
		w.base = base
	}
	if err != nil && c.shared.box == nil {
		w.close()
	}
	return w, err
}

func (w *sharedWorkspace) close() {
	if w.work == "" || w.unmount != nil && w.unmount() != nil {
		return
	}
	_ = removeSandboxTree(filepath.Dir(w.work))
}

func (w *sharedWorkspace) suspend(ctx context.Context, c config) error {
	pending := filepath.Join(c.StateDir, "pending-work")
	next := filepath.Join(c.StateDir, "pending-next")
	if err := os.Mkdir(next, 0700); err != nil {
		return err
	}
	if _, _, err := scanWorkspace(ctx, w.work, next); err != nil {
		return err
	}
	if w.unmount != nil {
		if err := w.unmount(); err != nil {
			return err
		}
		w.unmount = nil
	}
	if err := os.RemoveAll(pending); err != nil {
		return err
	}
	if err := os.Rename(next, pending); err != nil {
		return err
	}
	b, err := json.Marshal(w.base)
	if err != nil {
		return err
	}
	return writePrivateFile(c.StateDir, filepath.Join(c.StateDir, "baseline.json"), b)
}

func (w sharedWorkspace) check(ctx context.Context, c config, token string, growth int64) error {
	n, err := storageusage.FileBytes(ctx, w.work)
	if err != nil {
		return err
	}
	return c.shared.check(ctx, c, token, max(0, n-w.previousBytes+growth))
}

func (w sharedWorkspace) publish(ctx context.Context, c config, token string) error {
	// Prepare the entire replacement outside both the billable tree and
	// the critical section, on the destination volume.
	next, err := os.MkdirTemp(filepath.Dir(c.shared.root), ".workspace-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(next)
	if _, _, err := scanWorkspace(ctx, w.work, next); err != nil {
		return err
	}
	changes := []workerChange{{next, w.saved}}
	if c.turnDir != "" {
		router := filepath.Join(c.turnDir, "router-bot")
		version, err := routerVersion(router)
		if err != nil {
			return err
		}
		if version != c.routerBase {
			changes = append(changes, workerChange{router, filepath.Join(c.shared.root, "router-bot")})
		}
	}
	current, _, e := scanWorkspace(ctx, w.saved, "")
	if e != nil || !maps.Equal(current, w.base) {
		return errCloudBusy
	}
	return c.publishWorker(ctx, token, changes)
}
