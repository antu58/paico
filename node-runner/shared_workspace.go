package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/antu58/skiff/packages/storageusage"
)

// CLI output stays on the host's temporary filesystem until Core admits
// its measured size. The same working path is reused when a native CLI resumes.
type sharedWorkspace struct {
	work, saved   string
	previousBytes int64
}

func prepareSharedWorkspace(ctx context.Context, c config, id string) (sharedWorkspace, error) {
	w := sharedWorkspace{
		work:  filepath.Join(os.TempDir(), "skiff-worker-turns", c.UserID, id),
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
	if c.shared.box == nil {
		if err := os.RemoveAll(w.work); err != nil {
			return w, err
		}
		if err := os.MkdirAll(w.work, 0700); err != nil {
			return w, err
		}
	}
	var err error
	w.previousBytes, err = storageusage.FileBytes(ctx, w.saved)
	if err == nil {
		err = os.CopyFS(w.work, os.DirFS(w.saved))
	}
	if err != nil && c.shared.box == nil {
		_ = os.RemoveAll(w.work)
	}
	return w, err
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
	if err := os.CopyFS(next, os.DirFS(w.work)); err != nil {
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
	return c.publishWorker(ctx, token, changes)
}
