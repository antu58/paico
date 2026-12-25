package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type fingerprint struct {
	Mode fs.FileMode
	Sum  [sha256.Size]byte
	Link string
}
type tree map[string]fingerprint

type suspendedWorkspace struct {
	Binding, Mode string
	Base          tree
	Lower         tree `json:",omitempty"`
	Identity      [2]uint64
	ReviewEpoch   int64
}

// Copy through descriptors, never through a symlink supplied by a project.
// A fallback anywhere in a mixed tree downgrades the whole receipt.
func copyRegular(ctx context.Context, src *os.File, dst string, mode fs.FileMode) (bool, error) {
	if cloneFile(src, dst) {
		return true, os.Chmod(dst, mode.Perm())
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, err
	}
	_, err = io.Copy(out, contextReader{ctx, src})
	if err == nil {
		err = out.Chmod(mode.Perm())
	}
	return false, errors.Join(err, out.Close())
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func inspectEntry(ctx context.Context, root *os.Root, name, dst string, info fs.FileInfo, mode *string) (fingerprint, error) {
	f := fingerprint{Mode: info.Mode()}
	switch {
	case f.Mode.IsDir():
		if dst != "" {
			return f, os.Mkdir(dst, 0700)
		}
	case f.Mode.IsRegular() && f.Mode&(fs.ModeSetuid|fs.ModeSetgid) == 0:
		src, err := root.OpenFile(name, os.O_RDONLY|nonBlock, 0)
		if err != nil {
			return f, err
		}
		defer src.Close()
		if actual, e := src.Stat(); e != nil || !os.SameFile(actual, info) {
			return f, os.ErrInvalid
		}
		if dst != "" {
			cloned, e := copyRegular(ctx, src, dst, f.Mode)
			if e != nil {
				return f, e
			}
			if !cloned {
				*mode = "copy_fallback"
			} else if *mode == "" {
				*mode = cloneMode
			}
			// Fingerprint precisely the bytes the worker sees, even if a user
			// writes the source while we are cloning.
			src, err = os.Open(dst)
			if err != nil {
				return f, err
			}
			defer src.Close()
		}
		h := sha256.New()
		if _, err = io.Copy(h, contextReader{ctx, src}); err != nil {
			return f, err
		}
		h.Sum(f.Sum[:0])
	case f.Mode&fs.ModeSymlink != 0:
		link, err := root.Readlink(name)
		if err != nil || filepath.IsAbs(link) || !filepath.IsLocal(filepath.Join(filepath.Dir(name), link)) {
			return f, errWorkspaceUnsafe
		}
		if _, err = root.Stat(name); err != nil && !os.IsNotExist(err) {
			return f, errWorkspaceUnsafe
		}
		f.Link = link
		if dst != "" {
			return f, os.Symlink(link, dst)
		}
	default:
		return f, errWorkspaceUnsafe
	}
	return f, nil
}

// Do not exclude ignored files or dependency caches. Bound the traversal,
// including on sparse inputs, and reject devices, sockets and named pipes.
func scanWorkspace(ctx context.Context, src, dst string) (tree, string, error) {
	root, err := os.OpenRoot(src)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	entries := tree{}
	mode := ""
	var dirs []string
	var size int64
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		name := filepath.FromSlash(path)
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		size += info.Size()
		if len(entries) >= 250000 || size > 32<<30 || strings.Count(path, "/") >= 128 || !utf8.ValidString(path) {
			return errWorkspaceLimit
		}
		// A gitdir pointer can redirect writes out of an otherwise isolated tree.
		if strings.EqualFold(d.Name(), ".git") && !info.IsDir() {
			return errWorkspaceUnsafe
		}
		target := ""
		if dst != "" {
			target = filepath.Join(dst, name)
			if info.IsDir() {
				dirs = append(dirs, name)
			}
		}
		entries[name], err = inspectEntry(ctx, root, name, target, info, &mode)
		return err
	})
	if err == nil {
		for i := len(dirs) - 1; i >= 0; i-- {
			if err = os.Chmod(filepath.Join(dst, dirs[i]), entries[dirs[i]].Mode.Perm()); err != nil {
				break
			}
		}
	}
	if mode == "" {
		mode = "copy_fallback"
	}
	return entries, mode, err
}

type taskWorkspace struct {
	dir, source, mode string
	reviewEpoch       int64
	redact            func(string) string
	base, lower       tree
	original          fs.FileInfo
	unmount           func() error
}

func workspaceRoot(c config, id string) string { return filepath.Join(c.StateDir, "worker-work", id) }

func openTaskWorkspace(ctx context.Context, c config, id, source, binding string, resume bool) (*taskWorkspace, error) {
	root, err := privateStatePath(c.StateDir, workspaceRoot(c, id), true)
	if err != nil {
		return nil, err
	}
	w := &taskWorkspace{dir: filepath.Join(root, "merged"), source: source}
	w.original, err = os.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !w.original.IsDir() {
		return nil, grantRequired
	}
	if resume {
		b, e := readPrivateState(c.StateDir, filepath.Join(root, "baseline.json"), 128<<20)
		if e == nil {
			var saved suspendedWorkspace
			if json.Unmarshal(b, &saved) != nil || saved.Binding != binding || saved.Base == nil || existingProjectDir(w.dir) != w.dir {
				return nil, grantRequired
			}
			if saved.ReviewEpoch > 0 && saved.Identity != directoryIdentity(w.original) {
				return nil, grantRequired
			}
			w.base, w.mode, w.lower, w.reviewEpoch = saved.Base, saved.Mode, saved.Lower, saved.ReviewEpoch
			return w, nil
		}
		if !os.IsNotExist(e) {
			return nil, e
		}
	}
	// Never recurse into an unknown leftover mount from an interrupted run.
	if err = os.Mkdir(root, 0700); err != nil {
		return nil, err
	}
	if err = planWorkspace(ctx, source, root); err != nil {
		if cleanup := os.Remove(root); cleanup != nil {
			return nil, cleanup
		}
		return nil, err
	}
	if err = os.Mkdir(w.dir, 0700); err == nil {
		w.mode, w.unmount = mountWorkspace(ctx, source, w.dir)
		if w.unmount != nil {
			w.base, _, err = scanWorkspace(ctx, w.dir, "")
		} else {
			w.base, w.mode, err = scanWorkspace(ctx, source, w.dir)
		}
	}
	if err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func (w *taskWorkspace) close() error {
	if w.unmount != nil {
		if err := w.unmount(); err != nil {
			return err
		}
		w.unmount = nil
	}
	return removeSandboxTree(filepath.Dir(w.dir))
}

// A decision is not success. Retain only a private, unmounted snapshot,
// including the original fingerprints, never a live reference to the grant.
func (w *taskWorkspace) suspend(ctx context.Context, c config, binding string) error {
	root := filepath.Dir(w.dir)
	if w.unmount != nil {
		next := filepath.Join(root, "pending")
		if err := os.Mkdir(next, 0700); err != nil {
			return err
		}
		snapshot, mode, err := scanWorkspace(ctx, w.dir, next)
		if err != nil {
			return err
		}
		if w.reviewEpoch > 0 {
			w.lower = tree{}
			for _, p := range workspaceDiff(w.base, snapshot) {
				if w.lowerOnly(p, snapshot) {
					w.lower[p] = snapshot[p]
				}
			}
		}
		if err = w.unmount(); err != nil {
			return err
		}
		w.unmount = nil
		if err = os.Remove(w.dir); err != nil {
			return err
		}
		if err = os.Rename(next, w.dir); err != nil {
			return err
		}
		w.mode = mode
	}
	b, err := json.Marshal(suspendedWorkspace{Binding: binding, Mode: w.mode, Base: w.base, Lower: w.lower, Identity: directoryIdentity(w.original), ReviewEpoch: w.reviewEpoch})
	if err != nil {
		return err
	}
	return writePrivateFile(c.StateDir, filepath.Join(root, "baseline.json"), b)
}

func discardSuspended(c config, id string) {
	root := workspaceRoot(c, id)
	if _, err := readPrivateStateBounded(c.StateDir, filepath.Join(root, "baseline.json"), 0, true); err == nil {
		_ = removeSandboxTree(root)
	}
}
