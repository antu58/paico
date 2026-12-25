package main

import (
	"context"
	"crypto/sha256"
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

var (
	errWorkspaceLimit  = errors.New("workspace limit")
	errWorkspaceUnsafe = errors.New("unsafe workspace entry")
)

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
