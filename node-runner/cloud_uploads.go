package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

type uploadTenant struct {
	cfg   config
	token string
}

// Each component must be a real directory, not even a symlink to a sibling
// session. Pin the final directory for link/unlink operations. Only the
// supervisor can mutate these trees while the account turn lock is held.
func managedDirectory(parent string, create bool, parts ...string) (*os.Root, error) {
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	base, err := os.Lstat(parent)
	pinned, statErr := root.Stat(".")
	if err != nil || statErr != nil || !base.IsDir() || !os.SameFile(base, pinned) {
		root.Close()
		return nil, os.ErrPermission
	}
	for _, part := range parts {
		if create {
			if err = root.Mkdir(part, 0700); err != nil && !os.IsExist(err) {
				root.Close()
				return nil, err
			}
		}
		info, e := root.Lstat(part)
		if e != nil || !info.IsDir() {
			root.Close()
			if e != nil {
				return nil, e
			}
			return nil, os.ErrPermission
		}
		next, e := root.OpenRoot(part)
		root.Close()
		if e != nil {
			return nil, e
		}
		root = next
	}
	return root, nil
}

func uploadCandidate(name string, index int) string {
	if index == 0 {
		return name
	}
	ext := filepath.Ext(name)
	if ext == name || len(ext) > 230 {
		ext = ""
	}
	stem, suffix := strings.TrimSuffix(name, ext), fmt.Sprintf(" (%d)%s", index, ext)
	for len(stem)+len(suffix) > 255 {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	return stem + suffix
}

func placeUpload(dir *os.Root, name string, body io.Reader, size int64, rename bool) (string, error) {
	tmp := ".upload-" + rand.Text()
	file, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer dir.Remove(tmp)
	n, err := io.Copy(file, io.LimitReader(body, size+1))
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	for i := range 10000 {
		candidate := uploadCandidate(name, i)
		err = dir.Link(tmp, candidate)
		if err == nil {
			return candidate, nil
		}
		if !rename || !os.IsExist(err) {
			return "", err
		}
	}
	return "", err
}

func (t uploadTenant) store(r *http.Request, session, name string, transfer *protocol.Transfer) (result protocol.CloudUpload, err error) {
	s := t.cfg.shared
	parts := []string{"workspace", "uploads", session}
	if transfer != nil && transfer.ChatSessionID != "" {
		if !validID.MatchString(session) || transfer.ChatSessionID != session || !validTransfer(*transfer) {
			return result, os.ErrPermission
		}
		parts = append(parts, transfer.ID)
		release, e := t.cfg.storageLease(r.Context(), t.token)
		if e != nil {
			return result, e
		}
		defer release()
		if e = s.check(r.Context(), t.cfg, t.token, r.ContentLength); e != nil {
			return result, e
		}
	}
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	dir, err := managedDirectory(s.root, true, parts...)
	if err != nil {
		return result, err
	}
	defer dir.Close()
	final, err := placeUpload(dir, name, r.Body, r.ContentLength, transfer == nil)
	if err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			_ = dir.Remove(final)
		}
	}()
	if transfer != nil && !verifiedResource(dir, transfer) {
		return result, errors.New("destination readback failed")
	}
	// Warm sandboxes use a separate writable copy; a hard link to the
	// billable tree would let an unadmitted turn edit committed bytes.
	if box := s.box; box.id != "" {
		view, e := managedDirectory(box.dir, true, parts...)
		if e != nil {
			return result, e
		}
		defer view.Close()
		src, e := dir.Open(final)
		if e != nil {
			return result, e
		}
		defer src.Close()
		if _, e = placeUpload(view, final, src, r.ContentLength, false); e != nil {
			return result, e
		}
		defer func() {
			if err != nil {
				_ = view.Remove(final)
			}
		}()
	}
	if err = s.reportLocked(r.Context(), t.cfg, t.token); err != nil {
		return result, err
	}
	return protocol.CloudUpload{VirtualPath: "/" + strings.Join(parts[1:], "/") + "/" + final, Filename: final, SizeBytes: r.ContentLength}, nil
}
