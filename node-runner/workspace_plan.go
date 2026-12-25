package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

var (
	errWorkspaceLimit   = errors.New("workspace limit")
	errWorkspaceSpecial = errors.New("workspace special file")
	errWorkspaceUnsafe  = errors.New("unsafe workspace entry")
)

func workspaceCode(err error) string {
	switch {
	case errors.Is(err, grantRequired):
		return "folder_grant_required"
	case errors.Is(err, fs.ErrPermission):
		return "workspace_permission_denied"
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return "invalid_directory"
	case errors.Is(err, syscall.EXDEV):
		return "workspace_cross_volume"
	case errors.Is(err, errWorkspaceLimit):
		return "workspace_limit"
	case errors.Is(err, errWorkspaceSpecial):
		return "workspace_special_file"
	case errors.Is(err, errWorkspaceUnsafe):
		return "workspace_unsafe"
	default:
		return "workspace_prepare_failed"
	}
}

// Direct writes require both a private managed profile and a native write
// sandbox. Never turn an access error or an unsafe link into a bypass.
func (e engine) allowsDirect(source, delivery string, err error) bool {
	if delivery != "" {
		return false
	}
	if err != errWorkspaceLimit && err != errWorkspaceSpecial && err != syscall.EXDEV {
		return false
	}
	private := existingProjectDir(os.Getenv("PAICO_MANAGED_HOME"))
	home, homeErr := os.UserHomeDir()
	if homeErr != nil || private == "" || e.home != "" && existingProjectDir(e.home) != private || private == existingProjectDir(home) || inside(source, private) || inside(private, source) {
		return false
	}
	return e.managed == "codex" || e.managed == "agy" || e.managed == "claude" || e.managed == "gemini" && runtime.GOOS == "darwin"
}

// Compare the mount before enumerating it. Read metadata in bounded batches
// before copying or hashing any content, including on very wide directories.
var checkWorkspaceVolume = func(source, work string) error {
	if !strings.EqualFold(filepath.VolumeName(source), filepath.VolumeName(work)) {
		return syscall.EXDEV
	}
	src, err := os.Stat(source)
	if err != nil {
		return err
	}
	dst, err := os.Stat(work)
	if err != nil {
		return err
	}
	if differentVolume(src, dst) {
		return syscall.EXDEV
	}
	return nil
}

func planWorkspace(ctx context.Context, source, work string) error {
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	// Even when we skip traversal, never honor a root gitdir pointer.
	if git, err := root.Lstat(".git"); err == nil {
		if !git.IsDir() {
			return errWorkspaceUnsafe
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := checkWorkspaceVolume(source, work); err != nil {
		return err
	}
	origin, err := root.Stat(".")
	if err != nil {
		return err
	}
	left, bytes := 20000, int64(512<<20)
	var walk func(string, int) error
	walk = func(path string, depth int) error {
		dir, err := root.OpenFile(path, os.O_RDONLY|nonBlock, 0)
		if err != nil {
			return err
		}
		defer dir.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			batch, err := dir.ReadDir(128)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			for _, entry := range batch {
				name := filepath.Join(path, entry.Name())
				info, err := root.Lstat(name)
				if err != nil {
					return err
				}
				if strings.EqualFold(entry.Name(), ".git") && !info.IsDir() {
					return errWorkspaceUnsafe
				}
				if differentVolume(origin, info) {
					return syscall.EXDEV
				}
				if info.Mode()&(fs.ModeSocket|fs.ModeNamedPipe) != 0 {
					return errWorkspaceSpecial
				}
				if left == 0 || info.Size() > bytes || depth >= 128 {
					return errWorkspaceLimit
				}
				left--
				bytes -= info.Size()
				if info.IsDir() {
					if err = walk(name, depth+1); err != nil {
						return err
					}
				}
			}
		}
	}
	return walk(".", 0)
}
