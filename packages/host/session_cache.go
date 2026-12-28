package host

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/antu58/paico/packages/protocol"
)

// SessionStore is bound to the local installation, never to a path in a
// message, a saved_path receipt, a working copy or a transfer preference.
type SessionStore struct {
	State, Service, User, Node string
}

func (s SessionStore) scope(bot, session string) ([]string, error) {
	if !filepath.IsAbs(s.State) || !workerID.MatchString(s.User) || s.Node == "" ||
		!workerID.MatchString(bot) || !workerID.MatchString(session) {
		return nil, os.ErrPermission
	}
	return []string{"hosts", filepath.Base(hostRoot(s.State, s.Service, s.User, s.Node)), bot, "sessions", session}, nil
}

func (s SessionStore) Directory(bot, session, cache string, create bool, parts ...string) (*os.Root, error) {
	scope, err := s.scope(bot, session)
	if err != nil || !workerID.MatchString(cache) {
		return nil, os.ErrPermission
	}
	return ManagedDirectory(s.State, create, append(append(scope, cache), parts...)...)
}

// Cache only accepts a Core-issued generation. RemoveAll is relative to the
// pinned session, so links inside it never grant access to an external tree.
func (s SessionStore) Cache(m protocol.Message) (int64, error) {
	q := m.Resource
	scope, err := s.scope(m.BotID, m.SessionID)
	if err != nil || m.UserID != s.User || m.NodeID != s.Node || m.Transfer != nil || q == nil || q.Root != "" || q.Path != "" ||
		!workerID.MatchString(q.Identity) || (q.Op != "clear_session_cache" && q.Op != "session_cache_size") {
		return 0, os.ErrPermission
	}
	session, err := ManagedDirectory(s.State, false, scope...)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer session.Close()
	info, err := session.Lstat(q.Identity)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil || !info.IsDir() {
		return 0, os.ErrPermission
	}
	if q.Op == "clear_session_cache" {
		return 0, session.RemoveAll(q.Identity)
	}
	root, err := session.OpenRoot(q.Identity)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	if pinned, e := root.Stat("."); e != nil || !os.SameFile(info, pinned) {
		return 0, os.ErrPermission
	}
	var size int64
	err = fs.WalkDir(root.FS(), ".", func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		st, err := d.Info()
		if err == nil && st.Mode().IsRegular() {
			size += st.Size()
		}
		return err
	})
	return size, err
}
