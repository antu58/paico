package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/antu58/paico/packages/protocol"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type workspaceReceipt struct {
	Review    *protocol.WorkspaceReview `json:"review,omitempty"`
	Mode      string                    `json:"isolation_mode,omitempty"`
	Conflicts []string                  `json:"conflicts,omitempty"`
	Evidence  string                    `json:"evidence,omitempty"`
}

func workspaceDiff(before, after tree) []string {
	var paths []string
	for p, v := range before {
		if a, ok := after[p]; !ok || v != a {
			paths = append(paths, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	return paths
}

func matchesEntry(ctx context.Context, r *os.Root, path string, want fingerprint, present bool) bool {
	info, err := r.Lstat(path)
	if !present {
		return os.IsNotExist(err)
	}
	if err != nil || info.Mode() != want.Mode {
		return false
	}
	if want.Mode&os.ModeSymlink != 0 {
		link, e := r.Readlink(path)
		return e == nil && link == want.Link
	}
	got, err := inspectEntry(ctx, r, path, "", info, nil)
	return err == nil && got == want
}

func (w *taskWorkspace) conflicts(ctx context.Context, r *os.Root, changes []string, after tree) []string {
	var conflicts []string
	for _, p := range changes {
		v, exists := w.base[p]
		ok := true
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			if !w.base[dir].Mode.IsDir() {
				continue
			} // new/replaced ancestor checked separately
			if fi, e := r.Lstat(dir); e != nil || !fi.IsDir() {
				ok = false
				break
			}
		}
		if ok && !exists && filepath.Dir(p) != "." && !w.base[filepath.Dir(p)].Mode.IsDir() {
			continue
		}
		if !ok || !matchesEntry(ctx, r, p, v, exists) {
			conflicts = append(conflicts, p)
			continue
		}
		if v.Mode.IsDir() && !after[p].Mode.IsDir() {
			// Never delete a new, untracked child of a directory the worker removed.
			entries, err := fs.ReadDir(r.FS(), filepath.ToSlash(p))
			if err != nil {
				conflicts = append(conflicts, p)
				continue
			}
			for _, entry := range entries {
				path := filepath.Join(p, entry.Name())
				if _, ok := w.base[path]; !ok {
					conflicts = append(conflicts, path)
				}
			}
		}
	}
	return conflicts
}

func stageEntry(ctx context.Context, src *os.Root, path, dst string, want fingerprint) error {
	if want.Mode.IsDir() {
		return os.MkdirAll(dst, 0700)
	}
	info, err := src.Lstat(path)
	if err != nil {
		return err
	}
	mode := ""
	got, err := inspectEntry(ctx, src, path, dst, info, &mode)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("workspace changed after exit")
	}
	return nil
}

func (w *taskWorkspace) preserve(ctx context.Context, c config, id string, src *os.Root, after tree, changes []string, receipt *workspaceReceipt) error {
	parent, err := privateStatePath(c.StateDir, filepath.Join(c.StateDir, "worker-conflicts", id), true)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(parent), id+"-")
	if err != nil {
		return err
	}
	defer func() {
		if receipt.Evidence == "" {
			_ = os.RemoveAll(dir)
		}
	}()
	deleted, err := stageChanges(ctx, dir, src, after, changes)
	if err != nil {
		return err
	}
	b, err := json.Marshal(struct{ Conflicts, Changed, Deleted []string }{receipt.Conflicts, changes, deleted})
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0600); err != nil {
		return err
	}
	receipt.Evidence = filepath.Base(dir)
	return nil
}

func stageChanges(ctx context.Context, dir string, src *os.Root, after tree, changes []string) ([]string, error) {
	if err := os.Mkdir(filepath.Join(dir, "files"), 0700); err != nil {
		return nil, err
	}
	var deleted []string
	for _, p := range changes {
		if v, ok := after[p]; ok {
			target := filepath.Join(dir, "files", p)
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return nil, err
			}
			if err := stageEntry(ctx, src, p, target, v); err != nil {
				return nil, err
			}
		} else {
			deleted = append(deleted, p)
		}
	}
	return deleted, nil
}

// Live lower edits can also survive as ordinary copied files after suspension.
func (w *taskWorkspace) lowerOnly(name string, after tree) bool {
	if w.unmount == nil {
		v, ok := w.lower[name]
		return ok && v == after[name]
	}
	for p := name; p != "."; p = filepath.Dir(p) {
		upper := filepath.Join(filepath.Dir(w.dir), "upper", p)
		if _, err := os.Lstat(upper); !os.IsNotExist(err) {
			return false
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(upper), ".wh."+filepath.Base(p))); !os.IsNotExist(err) {
			return false
		}
		if _, exists := after[filepath.Dir(p)]; exists {
			break
		}
	}
	return true
}

func (w *taskWorkspace) commit(ctx context.Context, c config, id, target, approved, generation string, receipt *workspaceReceipt) error {
	if existingProjectDir(w.dir) != w.dir {
		return os.ErrInvalid
	}
	after, _, err := scanWorkspace(ctx, w.dir, "")
	if err != nil {
		return err
	}
	changes := workspaceDiff(w.base, after)
	if w.unmount != nil || w.lower != nil {
		changes = slices.DeleteFunc(changes, func(path string) bool { return w.lowerOnly(path, after) })
	}
	if len(changes) == 0 && w.reviewEpoch == 0 {
		return ctx.Err()
	}
	src, err := os.OpenRoot(w.dir)
	if err != nil {
		return err
	}
	defer src.Close()
	return c.withWorkspace(ctx, generation, target, approved, func(dst *os.Root, fi fs.FileInfo) error {
		if !os.SameFile(fi, w.original) {
			return grantRequired
		}
		if w.reviewEpoch > 0 {
			return w.seal(ctx, c, id, target, generation, src, dst, after, changes, receipt)
		}
		return w.merge(ctx, c, id, src, dst, after, changes, receipt)
	})
}

func (c config) withWorkspace(ctx context.Context, generation, target, approved string, fn func(*os.Root, fs.FileInfo) error) error {
	lock := c.workspaceLock(generation)
	if lock == nil {
		return grantRequired
	}
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	c.folders.RLock()
	defer c.folders.RUnlock()
	if c.grantLocked(approved) != generation || existingProjectDir(target) != approved || existingProjectDir(approved) != approved {
		return grantRequired
	}
	dst, err := os.OpenRoot(approved)
	if err != nil {
		return err
	}
	defer dst.Close()
	fi, err := dst.Stat(".")
	if err != nil {
		return grantRequired
	}
	return fn(dst, fi)
}

func (w *taskWorkspace) merge(ctx context.Context, c config, id string, src, dst *os.Root, after tree, changes []string, receipt *workspaceReceipt) error {
	var err error
	receipt.Conflicts = w.conflicts(ctx, dst, changes, after)
	if err = ctx.Err(); err != nil {
		return err
	}
	if len(receipt.Conflicts) == 0 {
		err = w.apply(ctx, src, dst, changes, after, receipt)
		if len(receipt.Conflicts) == 0 {
			return err
		}
	}
	if w.reviewEpoch > 0 {
		return errReviewConflict
	}
	if e := w.preserve(ctx, c, id, src, after, changes, receipt); e != nil {
		return e
	}
	return errors.New("workspace conflict")
}

// Stage on the destination volume. Exchanges keep a complete old file for
// rollback and let us verify the displaced bytes even across an editor save
// between validation and rename. Deletes never recursively unlink a directory.
func (w *taskWorkspace) apply(ctx context.Context, src, dst *os.Root, changes []string, after tree, receipt *workspaceReceipt) (err error) {
	tmp := ".paico-" + rand.Text()
	if err = dst.Mkdir(tmp, 0700); err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = dst.RemoveAll(tmp)
		}
	}()
	stage, err := dst.Open(tmp)
	if err != nil {
		return err
	}
	defer stage.Close()
	var undo []func() error
	defer func() {
		if err != nil {
			for _, restore := range slices.Backward(undo) {
				if e := restore(); e != nil {
					keepBackup = true
					err = errors.Join(err, e)
				}
			}
		}
	}()
	for i, p := range slices.Backward(changes) {
		if err = ctx.Err(); err != nil {
			return err
		}
		old, exists := w.base[p]
		next, keep := after[p]
		if !exists || keep && old.Mode.IsDir() == next.Mode.IsDir() {
			continue
		}
		if old.Mode.IsDir() {
			if err = dst.Remove(p); err != nil {
				return err
			}
			undo = append(undo, func() error { return dst.Mkdir(p, old.Mode.Perm()) })
		} else {
			back := filepath.Join(tmp, fmt.Sprintf("old%d", i))
			if err = dst.Rename(p, back); err != nil {
				return err
			}
			undo = append(undo, func() error {
				if _, e := dst.Lstat(p); !os.IsNotExist(e) {
					return os.ErrExist
				}
				return dst.Rename(back, p)
			})
			if !matchesEntry(ctx, dst, back, old, true) {
				receipt.Conflicts = []string{p}
				return os.ErrExist
			}
		}
	}
	for i, p := range changes {
		if err = ctx.Err(); err != nil {
			return err
		}
		next, keep := after[p]
		if !keep {
			continue
		}
		old, exists := w.base[p]
		if next.Mode.IsDir() {
			if !old.Mode.IsDir() {
				if err = dst.Mkdir(p, 0700); err != nil {
					return err
				}
				undo = append(undo, func() error { return dst.Remove(p) })
			} else {
				undo = append(undo, func() error { return dst.Chmod(p, old.Mode.Perm()) })
			}
			continue
		}
		name := fmt.Sprintf("new%d", i)
		if err = stageEntry(ctx, src, p, filepath.Join(stage.Name(), name), next); err != nil {
			return err
		}
		parent, e := dst.Open(filepath.Dir(p))
		if e != nil {
			return e
		}
		replace := exists && !old.Mode.IsDir()
		err = installFile(stage, parent, name, filepath.Base(p), replace)
		parent.Close()
		if err != nil {
			if os.IsExist(err) {
				receipt.Conflicts = []string{p}
			}
			return err
		}
		if replace {
			back := filepath.Join(tmp, name)
			undo = append(undo, func() error {
				if !matchesEntry(context.Background(), dst, p, next, true) {
					return os.ErrExist
				}
				return dst.Rename(back, p)
			})
			if !matchesEntry(ctx, dst, back, old, true) {
				receipt.Conflicts = []string{p}
				return os.ErrExist
			}
		} else {
			undo = append(undo, func() error {
				if !matchesEntry(context.Background(), dst, p, next, true) {
					return os.ErrExist
				}
				return dst.Remove(p)
			})
		}
	}
	for _, p := range slices.Backward(changes) {
		if v := after[p]; v.Mode.IsDir() {
			if err = dst.Chmod(p, v.Mode.Perm()); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (r workspaceReceipt) reason() string {
	if len(r.Conflicts) == 0 {
		return "无法安全回写工作文件夹"
	}
	text := "工作文件夹冲突，未覆盖原文件：" + strings.Join(r.Conflicts, "、")
	if r.Evidence != "" {
		text += "\n冲突副本：worker-conflicts/" + r.Evidence
	}
	return text
}
