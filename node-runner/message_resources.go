package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/filerecv"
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
			case "retire_worker_session":
				if d.queue == nil || d.queue.retireSession(m) != nil {
					reply.Error = "INTERRUPTED"
				} else {
					reply.Resource = &protocol.ResourceRPC{Op: m.Resource.Op, Identity: m.Resource.Identity}
				}
			case "put_artifact", "read_artifact":
				reply.Error = d.config.sessionStore().Artifact(m, &reply, nil)
			case "session_cache_size", "clear_session_cache":
				size, err := d.config.sessionStore().Cache(m)
				if err == nil && m.Resource.Op == "clear_session_cache" && d.config.toolbox != nil {
					d.config.toolbox.chat.invalidate(m.BotID, m.SessionID)
				}
				if err != nil {
					reply.Error = "INTERRUPTED"
				} else {
					reply.Resource = &protocol.ResourceRPC{Op: m.Resource.Op, Identity: m.Resource.Identity, SizeBytes: size}
				}
			case "read_upload":
				data, err := d.config.sessionStore().ReadUploadChunk(m)
				if err != nil {
					reply.Error = "ACCESS_REVOKED"
				} else {
					reply.Data = data
				}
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

// Pin each directory and reject links, including links to sibling scopes.
func resourceParent(c config, req *protocol.ResourceRPC) (*os.Root, string, error) {
	base, path := req.Root, req.Path
	if !filepath.IsAbs(base) || filepath.Clean(base) != base || unsafeRepo(c, base) || unsafeRepo(c, path) || filepath.Clean(path) != path {
		return nil, "", os.ErrPermission
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) || protectedTaskPath(rel) {
		return nil, "", os.ErrPermission
	}
	if c.blockedFolder(path) || req.Activity == "" && (filepath.Dir(path) != base || !c.selectedFile(path, nil)) {
		return nil, "", os.ErrPermission
	}
	actual, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, "", err
	}
	info, e := os.Lstat(base)
	if e != nil || !info.IsDir() || actual != base {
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

func (d *deviceOperations) resourceSource(m protocol.Message, out *protocol.Message) string {
	r, c := m.Resource, d.config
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
	if err != nil || !st.Mode().IsRegular() || !filerecv.AllowedName(name) {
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
		return r.Activity != "" || c.selectedFile(r.Path, opened)
	}
	if !allowed() {
		return "ACCESS_REVOKED"
	}
	stamp, size := filerecv.Stamp(f)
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
		sum, chunks, err := filerecv.Digest(f, size)
		if err != nil {
			return "FILE_CHANGED"
		}
		out.Resource = &protocol.ResourceRPC{Identity: stamp, Chunks: chunks}
		out.Transfer = &protocol.Transfer{FileName: name, FileSize: size, SHA256: sum}
	case "reveal":
		if c.files == nil || !validID.MatchString(m.RequestID) {
			return "ACCESS_REVOKED"
		}
		out.Resource = &protocol.ResourceRPC{Identity: stamp}
	case "stat": // Local ticket redemption only; no content or new ticket.
	case "read":
		if r.Offset < 0 || r.Offset >= size || r.Offset%protocol.ResourceChunk != 0 {
			return "FILE_CHANGED"
		}
		out.Data = make([]byte, min(int64(protocol.ResourceChunk), size-r.Offset))
		if _, err = f.ReadAt(out.Data, r.Offset); err != nil {
			return "FILE_CHANGED"
		}
	case "remove":
		if m.Transfer == nil || !filerecv.Valid(*m.Transfer) || m.Transfer.FileName != name || m.Transfer.FileSize != size || !removeVerified(d.ctx, root, name, f, r, *m.Transfer, allowed) {
			return "SOURCE_RETAINED"
		}
		out.Transfer = m.Transfer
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
	if now, _ := filerecv.Stamp(f); now != stamp {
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
		stamp, n := filerecv.Stamp(f)
		return allowed() && stamp == r.Identity && n == t.FileSize && ctx.Err() == nil && time.Now().UnixMilli() < r.Deadline
	}
	sum, _, err := filerecv.Digest(f, t.FileSize)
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
	sum, _, err = filerecv.Digest(f, t.FileSize)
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
	active map[string]*filerecv.Receiver
}

func (d *deviceOperations) resourceTarget(m protocol.Message, out *protocol.Message) string {
	t := m.Transfer
	if t == nil || !filerecv.Valid(*t) || (t.ChatSessionID != "" && (t.ChatSessionID != m.SessionID || t.TargetNodeID != d.config.NodeID)) || !filerecv.AllowedName(t.FileName) || t.FileSize > protocol.MaxCloudUploadBytes || !validID.MatchString(m.SessionID) {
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
		var err error
		if t.ChatSessionID != "" {
			r, err = d.config.receiveFile(*t)
		} else {
			dir := d.config.ReceivedDir
			if !filepath.IsAbs(dir) || unsafeRepo(d.config, dir) || os.MkdirAll(dir, 0700) != nil {
				return "ACCESS_REVOKED"
			}
			dir, err = validateSafePath(d.config.StateDir, dir)
			if err != nil {
				return "ACCESS_REVOKED"
			}
			r, err = filerecv.New(dir, *t)
		}
		if err != nil {
			return "INTERRUPTED"
		}
		if s.active == nil {
			s.active = map[string]*filerecv.Receiver{}
		}
		s.active[t.ID] = r
		// Bound orphan lifetime even on a lost abort or a dropped connection.
		d.wg.Go(func() {
			select {
			case <-d.ctx.Done():
			case <-time.After(5 * time.Minute):
			case <-r.Done():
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
	if r == nil || !r.Matches(*t) {
		return "INTERRUPTED"
	}
	if m.Resource.Op == "write" {
		if m.Resource.Offset != r.Written() || r.WriteChunk(m.Data) != nil {
			return "INTERRUPTED"
		}
		out.Resource = &protocol.ResourceRPC{Offset: r.Written()}
		return ""
	}
	defer d.endReceive(r)
	if m.Resource.Op == "abort" {
		return ""
	}
	if m.Resource.Op != "commit" || d.ctx.Err() != nil {
		return "INTERRUPTED"
	}
	saved, err := r.Publish(false)
	if errors.Is(err, os.ErrExist) {
		return "CONFLICT"
	}
	if err != nil {
		return "INTERRUPTED"
	}
	if !r.Verified() {
		return "DELIVERY_UNKNOWN"
	}
	if t.ChatSessionID != "" {
		t.SavedPath = saved
	}
	out.Transfer = t
	return ""
}

func (d *deviceOperations) endReceive(r *filerecv.Receiver) {
	delete(d.resources.active, r.ID())
	r.Close()
}
