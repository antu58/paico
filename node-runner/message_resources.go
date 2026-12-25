package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Chunk requests share the bounded device RPC lane, never the socket reader.
func (d *deviceOperations) handleResource(m protocol.Message) {
	select {
	case d.probeReaders <- struct{}{}:
		d.wg.Go(func() {
			defer func() { <-d.probeReaders }()
			reply := protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID}
			switch m.Resource.Op {
			case "delete_upload":
				if err := d.deleteUpload(m); err != nil {
					reply.Error = "INTERRUPTED"
				} else {
					reply.Transfer = m.Transfer
				}
			case "inspect", "read", "remove", "reveal":
				reply.Error = d.resourceSource(m, &reply)
			default:
				reply.Error = d.resourceTarget(m, &reply)
			}
			if d.ctx.Err() == nil {
				_ = d.conn.Send(reply)
			}
		})
	default:
		_ = d.conn.Send(protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Error: "BUSY"})
	}
}

func allowedResourceName(name string) bool {
	n := strings.ToLower(name)
	return protocol.ValidUploadName(name) && !strings.HasPrefix(n, ".") && !strings.Contains(n, ":") && !strings.HasSuffix(n, ".pem") && !strings.HasSuffix(n, ".key") && !strings.HasSuffix(n, ".p12") && n != "id_rsa" && n != "id_ed25519" && n != "credentials" && n != "skiff.local.json"
}

// Pin each directory and reject links, including links to sibling scopes.
func resourceParent(c config, req *protocol.ResourceRPC) (*os.Root, string, error) {
	base, path := req.Root, req.Path
	if c.shared != nil {
		if base != "/" || !strings.HasPrefix(path, "/") || filepath.Clean(path) != path {
			return nil, "", os.ErrPermission
		}
		base = filepath.Join(c.shared.root, "workspace")
		path = filepath.Join(base, strings.TrimPrefix(path, "/"))
	} else if !filepath.IsAbs(base) || filepath.Clean(base) != base || unsafeRepo(c, base) || unsafeRepo(c, path) || filepath.Clean(path) != path {
		return nil, "", os.ErrPermission
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) || protectedTaskPath(rel) {
		return nil, "", os.ErrPermission
	}
	if c.shared == nil && (c.blockedFolder(path) || req.Activity == "" && (filepath.Dir(path) != base || !c.selectedFile(path, nil))) {
		return nil, "", os.ErrPermission
	}
	actual, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, "", err
	}
	info, e := os.Lstat(base)
	if e != nil || !info.IsDir() || c.shared == nil && actual != base {
		return nil, "", os.ErrPermission
	}
	root, err := os.OpenRoot(actual)
	if err != nil {
		return nil, "", err
	}
	if opened, e := root.Stat("."); e != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, "", os.ErrPermission
	}
	for _, part := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
		if part == "." {
			continue
		}
		st, e := root.Lstat(part)
		if e != nil || !st.IsDir() || strings.HasPrefix(part, ".") {
			root.Close()
			if e != nil {
				return nil, "", e
			}
			return nil, "", os.ErrPermission
		}
		next, e := root.OpenRoot(part)
		root.Close()
		if e != nil {
			return nil, "", e
		}
		if child, err := next.Stat("."); err != nil || !os.SameFile(st, child) {
			next.Close()
			return nil, "", os.ErrPermission
		}
		root = next
	}
	return root, filepath.Base(rel), nil
}

func resourceStamp(f *os.File) (string, int64) {
	st, err := f.Stat()
	dev, ino := resourceIdentity(f)
	if err != nil || !st.Mode().IsRegular() || ino == 0 {
		return "", 0
	}
	return hash([]byte(fmt.Sprintf("%d:%d:%d:%d", dev, ino, st.Size(), st.ModTime().UnixNano()))), st.Size()
}

func resourceDigest(f *os.File, size int64) (string, []string, error) {
	h := sha256.New()
	var chunks []string
	buf := make([]byte, transferChunk)
	for offset := int64(0); offset < size; offset += transferChunk {
		b := buf[:min(int64(len(buf)), size-offset)]
		if _, err := f.ReadAt(b, offset); err != nil {
			return "", nil, err
		}
		h.Write(b)
		chunks = append(chunks, hash(b))
	}
	return hex.EncodeToString(h.Sum(nil)), chunks, nil
}

func (d *deviceOperations) resourceSource(m protocol.Message, out *protocol.Message) string {
	r, c := m.Resource, d.config
	if c.shared != nil {
		box := c.shared.box
		if box == nil || box.user != c.UserID || !box.mu.TryLock() {
			return "BUSY"
		}
		defer box.mu.Unlock()
		if box.uncertain {
			return "BUSY"
		}
	}
	root, name, err := resourceParent(c, r)
	if os.IsNotExist(err) {
		return "NOT_FOUND"
	}
	if err != nil {
		return "ACCESS_REVOKED"
	}
	defer root.Close()
	st, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return "NOT_FOUND"
	}
	if err != nil || !st.Mode().IsRegular() || !allowedResourceName(name) {
		return "ACCESS_REVOKED"
	}
	f, err := root.Open(name)
	if err != nil {
		return "ACCESS_REVOKED"
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return "FILE_CHANGED"
	}
	allowed := func() bool {
		return c.shared != nil || r.Activity != "" || c.selectedFile(r.Path, opened)
	}
	if !allowed() {
		return "ACCESS_REVOKED"
	}
	stamp, size := resourceStamp(f)
	if stamp == "" {
		return "ACCESS_REVOKED"
	}
	if size > protocol.ResourceFileLimit(name) || r.Op == "remove" && size > protocol.MaxCloudUploadBytes {
		return "TOO_LARGE"
	}
	if r.Op != "inspect" && r.Identity != stamp {
		return "FILE_CHANGED"
	}
	switch r.Op {
	case "inspect":
		sum, chunks, err := resourceDigest(f, size)
		if err != nil {
			return "FILE_CHANGED"
		}
		out.Resource = &protocol.ResourceRPC{Identity: stamp, Chunks: chunks}
		out.Transfer = &protocol.Transfer{FileName: name, FileSize: size, SHA256: sum}
	case "reveal":
		if c.shared != nil || c.files == nil || !validID.MatchString(m.RequestID) {
			return "ACCESS_REVOKED"
		}
		out.Resource = &protocol.ResourceRPC{Identity: stamp}
	case "stat": // Local ticket redemption only; no content or new ticket.
	case "read":
		if r.Offset < 0 || r.Offset >= size || r.Offset%transferChunk != 0 {
			return "FILE_CHANGED"
		}
		out.Data = make([]byte, min(int64(transferChunk), size-r.Offset))
		if _, err = f.ReadAt(out.Data, r.Offset); err != nil {
			return "FILE_CHANGED"
		}
	case "remove":
		if m.Transfer == nil || !validTransfer(*m.Transfer) || m.Transfer.FileName != name || m.Transfer.FileSize != size || !removeVerified(d.ctx, root, name, f, r, *m.Transfer, allowed) {
			return "SOURCE_RETAINED"
		}
		out.Transfer = m.Transfer
		if c.shared != nil {
			_ = c.shared.report(d.ctx, c, d.resourceToken)
		}
		return ""
	default:
		return "ACCESS_REVOKED"
	}
	if !allowed() {
		out.Data = nil
		out.Resource = nil
		out.Transfer = nil
		return "ACCESS_REVOKED"
	}
	if now, _ := resourceStamp(f); now != stamp {
		out.Data = nil
		return "FILE_CHANGED"
	}
	if r.Op == "reveal" {
		c.files.Lock()
		now := time.Now()
		var oldest string
		for key, entry := range c.files.reveal {
			if !now.Before(entry.expires) {
				delete(c.files.reveal, key)
				continue
			}
			if oldest == "" || entry.expires.Before(c.files.reveal[oldest].expires) {
				oldest = key
			}
		}
		if len(c.files.reveal) >= 64 {
			delete(c.files.reveal, oldest)
		}
		c.files.reveal[m.RequestID] = localReveal{now.Add(15 * time.Second), *r}
		c.files.Unlock()
	}
	return ""
}

// Capture, then verify again under a private name. A concurrent replacement
// must never be unlinked. Restoration uses Link so it cannot replace a new file.
func removeVerified(ctx context.Context, root *os.Root, name string, f *os.File, r *protocol.ResourceRPC, t protocol.Transfer, allowed func() bool) bool {
	valid := func() bool {
		stamp, n := resourceStamp(f)
		return allowed() && stamp == r.Identity && n == t.FileSize && ctx.Err() == nil && time.Now().UnixMilli() < r.Deadline
	}
	sum, _, err := resourceDigest(f, t.FileSize)
	if err != nil || sum != t.SHA256 || !valid() {
		return false
	}
	dir := ".paico-move-" + t.ID
	if root.Mkdir(dir, 0700) != nil {
		return false
	}
	defer root.Remove(dir)
	captured := filepath.Join(dir, name)
	if root.Rename(name, captured) != nil {
		return false
	}
	orig, origErr := f.Stat()
	sum, _, err = resourceDigest(f, t.FileSize)
	st, e := root.Lstat(captured)
	if origErr == nil && e == nil && os.SameFile(st, orig) && err == nil && sum == t.SHA256 && valid() && root.Remove(captured) == nil {
		return true
	}
	if root.Link(captured, name) == nil {
		_ = root.Remove(captured)
	}
	return false
}

type resourceReceivers struct {
	sync.Mutex
	active map[string]*fileReceiver
}

func (d *deviceOperations) resourceTarget(m protocol.Message, out *protocol.Message) string {
	t := m.Transfer
	if t == nil || !validTransfer(*t) || (t.ChatSessionID != "" && (t.ChatSessionID != m.SessionID || t.TargetNodeID != d.config.NodeID)) || !allowedResourceName(t.FileName) || t.FileSize > protocol.MaxCloudUploadBytes || !validID.MatchString(m.SessionID) {
		return "ACCESS_REVOKED"
	}
	s := &d.resources
	s.Lock()
	defer s.Unlock()
	r := s.active[t.ID]
	if m.Resource.Op == "begin" {
		if r != nil || len(s.active) >= 2 {
			return "BUSY"
		}
		dir := d.config.ReceivedDir
		if d.config.shared != nil {
			var err error
			dir, err = os.MkdirTemp("", "paico-receive-")
			if err != nil {
				return "INTERRUPTED"
			}
		} else {
			if !filepath.IsAbs(dir) || unsafeRepo(d.config, dir) || os.MkdirAll(dir, 0700) != nil {
				return "ACCESS_REVOKED"
			}
			var err error
			dir, err = validateSafePath(d.config.StateDir, dir)
			if err != nil {
				return "ACCESS_REVOKED"
			}
		}
		var err error
		if d.config.shared == nil && t.ChatSessionID != "" {
			r, err = d.config.receiveFile(*t)
		} else {
			r, err = newFileReceiver(dir, *t)
		}
		if err != nil {
			if d.config.shared != nil {
				os.Remove(dir)
			}
			return "INTERRUPTED"
		}
		if s.active == nil {
			s.active = map[string]*fileReceiver{}
		}
		r.done = make(chan struct{})
		s.active[t.ID] = r
		// Bound orphan lifetime even on a lost abort or a dropped connection.
		d.wg.Go(func() {
			select {
			case <-d.ctx.Done():
			case <-time.After(5 * time.Minute):
			case <-r.done:
				return
			}
			s.Lock()
			defer s.Unlock()
			if s.active[t.ID] == r {
				d.endReceive(r)
			}
		})
		return ""
	}
	if r == nil || r.transfer.ChatSessionID != t.ChatSessionID || r.transfer.FileName != t.FileName || r.transfer.SHA256 != t.SHA256 || r.transfer.FileSize != t.FileSize {
		return "INTERRUPTED"
	}
	if m.Resource.Op == "write" {
		if m.Resource.Offset != r.written || r.write(m.Data) != nil {
			return "INTERRUPTED"
		}
		out.Resource = &protocol.ResourceRPC{Offset: r.written}
		return ""
	}
	defer d.endReceive(r)
	if m.Resource.Op == "abort" {
		return ""
	}
	if m.Resource.Op != "commit" || d.ctx.Err() != nil {
		return "INTERRUPTED"
	}
	saved, err := r.publish(false)
	if errors.Is(err, os.ErrExist) {
		return "CONFLICT"
	}
	if err != nil {
		return "INTERRUPTED"
	}
	if d.config.shared == nil {
		if !verifiedResource(r.root, t) {
			return "DELIVERY_UNKNOWN"
		}
	} else {
		defer r.root.Remove(t.FileName)
		f, err := r.root.Open(t.FileName)
		if err != nil {
			return "INTERRUPTED"
		}
		defer f.Close()
		box := d.config.shared.box
		if box == nil || box.user != d.config.UserID || !box.mu.TryLock() {
			return "BUSY"
		}
		defer box.mu.Unlock()
		if box.uncertain {
			return "BUSY"
		}
		req := (&http.Request{Body: io.NopCloser(f), ContentLength: t.FileSize}).WithContext(d.ctx)
		uploaded, err := (uploadTenant{d.config, d.resourceToken}).store(req, m.SessionID, t.FileName, t)
		if errors.Is(err, errStorageExceeded) {
			return "CLOUD_STORAGE_QUOTA_EXCEEDED"
		}
		saved = uploaded.VirtualPath
		if os.IsExist(err) {
			return "CONFLICT"
		}
		if err != nil {
			return "DELIVERY_UNKNOWN"
		}
	}
	if t.ChatSessionID != "" {
		t.SavedPath = saved
	}
	out.Transfer = t
	return ""
}

// Read back the published file, not the sender's metadata or a staging copy.
func verifiedResource(root *os.Root, t *protocol.Transfer) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	if runtime.GOOS != "windows" && dir.Sync() != nil {
		return false
	}
	f, err := root.Open(t.FileName)
	if err != nil {
		return false
	}
	defer f.Close()
	sum, _, err := resourceDigest(f, t.FileSize)
	st, e := f.Stat()
	saved, se := root.Lstat(t.FileName)
	return err == nil && e == nil && se == nil && os.SameFile(saved, st) && st.Size() == t.FileSize && sum == t.SHA256
}

func (d *deviceOperations) endReceive(r *fileReceiver) {
	delete(d.resources.active, r.transfer.ID)
	close(r.done)
	r.close()
	if d.config.shared != nil {
		_ = os.Remove(r.root.Name())
	}
}
