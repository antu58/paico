package main

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// Use the registered tenant's real container lock and reporting sequence.
// Never construct a tenant or choose a host directory from an HTTP request.
type cloudUploads struct {
	secret  string
	tenants sync.Map // user ID -> uploadTenant
}

type uploadTenant struct {
	cfg   config
	token string
}

func (h *cloudUploads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if len(h.secret) < 32 || len(r.Header.Values("Authorization")) != 1 || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.secret)) {
		w.WriteHeader(401)
		return
	}
	q := r.URL.Query()
	user, session, name := q.Get("user_id"), q.Get("session_id"), q.Get("filename")
	if !validID.MatchString(user) || !validID.MatchString(session) || !protocol.ValidUploadName(name) || r.ContentLength <= 0 {
		w.WriteHeader(400)
		return
	}
	if r.ContentLength > protocol.MaxCloudUploadBytes {
		w.WriteHeader(413)
		return
	}
	v, ok := h.tenants.Load(user)
	if !ok {
		w.WriteHeader(503)
		return
	}
	t := v.(uploadTenant)
	box := t.cfg.shared.box
	// A legacy job-local runner has no shared account workspace. Never
	// acknowledge files that would be invisible to the next dispatched job.
	if box == nil || box.user != user {
		w.WriteHeader(503)
		return
	}
	// A live turn publishes a complete workspace snapshot and may itself be
	// waiting for Core's write lease. Do not wait, race it or lose an upload.
	if !box.mu.TryLock() {
		w.WriteHeader(429)
		return
	}
	defer box.mu.Unlock()
	if box.uncertain {
		w.WriteHeader(503)
		return
	}
	result, err := t.store(r, session, name, nil)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ENOSPC):
			w.WriteHeader(507)
		case errors.Is(err, io.ErrUnexpectedEOF):
			w.WriteHeader(400)
		default:
			w.WriteHeader(503)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(result)
}

// Each component must be a real directory, not even a symlink to a sibling
// session. Pin the final directory for link/unlink operations. Only the
// supervisor can mutate these trees while the account turn lock is held.
func uploadDirectory(parent, session string) (*os.Root, error) {
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir := ""
	for _, part := range []string{"workspace", "uploads", session} {
		dir = filepath.Join(dir, part)
		if err := root.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, errors.New("invalid upload directory")
		}
	}
	return root.OpenRoot(dir)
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
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	dir, err := uploadDirectory(s.root, session)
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
		view, e := uploadDirectory(box.dir, session)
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
	return protocol.CloudUpload{VirtualPath: "/uploads/" + session + "/" + final, Filename: final, SizeBytes: r.ContentLength}, nil
}
