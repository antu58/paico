//go:build linux || darwin

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const sessionFile = ".session"
const pendingSession = sessionFile + ".new"

type sessionStore struct {
	*os.File
	scope string
}

var loginRequired = errors.New("登录已失效或缺失，请使用 -session login")
var corruptSession = errors.New("登录文件损坏，请使用 -session login 重新验证")
var unsafeSession = errors.New("登录目录或文件不安全、不可写或已被占用")

// Walk from root without following links. Keep the directory locked and use
// its descriptor for every operation, including cleanup after a killed writer.
func openSession(c config) (*sessionStore, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, unsafeSession
	}
	defer func() {
		if fd >= 0 {
			unix.Close(fd)
		}
	}()
	parts := strings.Split(strings.TrimPrefix(c.StateDir, "/"), "/")
	for i, name := range parts {
		next, e := unix.Openat(fd, name, flags, 0)
		if e == unix.ENOENT && i == len(parts)-1 && unix.Mkdirat(fd, name, 0700) == nil {
			if unix.Fsync(fd) != nil {
				return nil, unsafeSession
			}
			next, e = unix.Openat(fd, name, flags, 0)
		}
		if e != nil {
			return nil, unsafeSession
		}
		unix.Close(fd)
		fd = next
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil {
			return nil, unsafeSession
		}
		owner := int(st.Uid) == os.Geteuid()
		if i == len(parts)-1 {
			if !owner || st.Mode&07777 != 0700 {
				return nil, unsafeSession
			}
		} else if !owner && st.Uid != 0 || st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0 {
			return nil, unsafeSession
		}
	}
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, unsafeSession
	}
	s := &sessionStore{os.NewFile(uintptr(fd), c.StateDir), hash([]byte(c.Server + "\x00" + c.UserID + "\x00" + c.NodeID))}
	fd = -1
	if err = s.remove(pendingSession); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func privateSession(st *unix.Stat_t) bool {
	return int(st.Uid) == os.Geteuid() && st.Mode == unix.S_IFREG|0600 && st.Nlink == 1
}
func (s *sessionStore) check(name string) error {
	var st unix.Stat_t
	err := unix.Fstatat(int(s.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT {
		return loginRequired
	}
	if err != nil || !privateSession(&st) {
		return unsafeSession
	}
	return nil
}
func (s *sessionStore) remove(name string) error {
	if err := s.check(name); err == loginRequired {
		return nil
	} else if err != nil {
		return err
	}
	if unix.Unlinkat(int(s.Fd()), name, 0) != nil || s.Sync() != nil {
		return unsafeSession
	}
	return nil
}
func (s *sessionStore) clear() error { return s.remove(sessionFile) }

type sessionRecord struct{ Scope, Refresh string }

func (s *sessionStore) load() (string, error) {
	if err := s.check(sessionFile); err != nil {
		return "", err
	}
	fd, err := unix.Openat(int(s.Fd()), sessionFile, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", unsafeSession
	}
	f := os.NewFile(uintptr(fd), sessionFile)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || !privateSession(&st) {
		return "", unsafeSession
	}
	var r sessionRecord
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return "", unsafeSession
	}
	if len(data) > 65536 || json.Unmarshal(data, &r) != nil || r.Refresh == "" || len(r.Refresh) > 32768 {
		return "", corruptSession
	}
	if r.Scope != s.scope {
		return "", errors.New("登录与当前网关、账号或节点不匹配，请检查配置或重置")
	}
	return r.Refresh, nil
}

func (s *sessionStore) save(refresh string) error {
	if err := s.check(sessionFile); err != nil && err != loginRequired {
		return err
	}
	dir := int(s.Fd())
	fd, err := unix.Openat(dir, pendingSession, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return unsafeSession
	}
	f := os.NewFile(uintptr(fd), pendingSession)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || !privateSession(&st) {
		f.Close()
		unix.Unlinkat(dir, pendingSession, 0)
		return unsafeSession
	}
	err = json.NewEncoder(f).Encode(sessionRecord{s.scope, refresh})
	if errors.Join(err, f.Sync(), f.Close()) != nil || unix.Renameat(dir, pendingSession, dir, sessionFile) != nil {
		unix.Unlinkat(dir, pendingSession, 0)
		return unsafeSession
	}
	return s.Sync()
}
