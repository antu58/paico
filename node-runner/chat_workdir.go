package main

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

var chatLockName = regexp.MustCompile(`^(\.pai-[A-Z2-7]{26,})\.lock$`)

// Bind the directory to this installation and the exact recovery record.
// A replaced directory or changed record is never authority to remove files.
func (c config) chatMarker(name string, record []byte) string {
	scope, _ := json.Marshal([]string{c.Server, c.UserID, c.NodeID, name})
	return ".owner-" + hash(append(scope, record...))
}

// Windows limits CreateProcessW's cwd. Codex resolves junctions before
// opening SQLite, so use a real short path. Keep its lock outside the cwd
// until the profile is gone and the original generation owns the files.
func (c config) shortChat(d protocol.TurnStartPayload) (string, *os.File, error) {
	state, err := os.OpenRoot(c.StateDir)
	if err != nil {
		return "", nil, err
	}
	defer state.Close()
	name := ".pai-" + rand.Text()
	lock, err := state.OpenFile(name+".lock", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", nil, err
	}
	record, _ := json.Marshal([3]string{d.BotID, d.SessionID, d.CacheID})
	if err = tryCacheLock(lock); err == nil {
		_, err = lock.Write(record)
	}
	if err == nil {
		err = state.Mkdir(name, 0700)
	}
	if err == nil {
		err = state.WriteFile(filepath.Join(name, c.chatMarker(name, record)), nil, 0600)
		if err != nil {
			state.Remove(name)
		}
	}
	if err != nil {
		lock.Close()
		state.Remove(name + ".lock")
		return "", nil, err
	}
	return filepath.Join(c.StateDir, name), lock, nil
}

func retryChatCleanup(clean func() error) error {
	err := clean()
	for delay := 25 * time.Millisecond; err != nil && err != os.ErrInvalid && delay <= 200*time.Millisecond; delay *= 2 {
		time.Sleep(delay)
		err = clean()
	}
	return err
}

func (c config) releaseShortChat(state *os.Root, name string, lock *os.File) {
	record, err := io.ReadAll(io.NewSectionReader(lock, 0, 1024))
	var ids [3]string
	if err != nil || json.Unmarshal(record, &ids) != nil {
		lock.Close()
		return
	}
	marker := c.chatMarker(name, record)
	err = retryChatCleanup(func() error {
		dir, err := openCacheDir(state, name)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info, e := dir.Lstat(marker); e != nil || !info.Mode().IsRegular() {
			dir.Close()
			return os.ErrInvalid
		}
		err = dir.RemoveAll("profile")
		dir.Close()
		if err != nil {
			return err
		}
		if ids[2] == "" {
			return state.RemoveAll(name)
		}
		// Never recreate a generation cleared while the host was idle.
		tmp, err := c.sessionStore().Directory(ids[0], ids[1], ids[2], false, "tmp")
		if os.IsNotExist(err) {
			return state.RemoveAll(name)
		}
		if err != nil {
			return err
		}
		defer tmp.Close()
		rel, err := filepath.Rel(c.StateDir, tmp.Name())
		if err != nil {
			return err
		}
		if err = state.Rename(name, filepath.Join(rel, name)); err != nil {
			return err
		}
		tmp.Remove(filepath.Join(name, marker))
		tmp.Remove(name) // Only if empty.
		return nil
	})
	lock.Close()
	if err == os.ErrInvalid {
		return
	}
	if err != nil {
		log.Print("chat cleanup: retry pending on next start")
		return
	}
	state.Remove(name + ".lock")
}

func (c config) recoverShortChats() {
	state, err := os.OpenRoot(c.StateDir)
	if err != nil {
		return
	}
	defer state.Close()
	entries, err := fs.ReadDir(state.FS(), ".")
	if err != nil {
		log.Print("chat cleanup: cannot list work directories")
		return
	}
	for _, entry := range entries {
		match := chatLockName.FindStringSubmatch(entry.Name())
		if match == nil || !entry.Type().IsRegular() {
			continue
		}
		if info, e := state.Lstat(match[1]); e == nil && !info.IsDir() {
			continue
		}
		if lock, err := lockStateFile(state, entry.Name()); err == nil {
			c.releaseShortChat(state, match[1], lock)
		}
	}
}
