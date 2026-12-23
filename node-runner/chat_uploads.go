package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Managed copies never share a directory with ordinary transfers. Both the
// WebRTC receiver and the private attachment channel use this same layout.
func (c config) receiveFile(t protocol.Transfer) (*fileReceiver, error) {
	if t.ChatSessionID == "" {
		return newFileReceiver(c.ReceivedDir, t)
	}
	if c.shared != nil || t.TargetNodeID != c.NodeID || !validTransfer(t) || !validID.MatchString(t.ChatSessionID) || !validID.MatchString(c.UserID) || !filepath.IsAbs(c.ReceivedDir) || unsafeRepo(c, c.ReceivedDir) {
		return nil, os.ErrPermission
	}
	if err := os.MkdirAll(c.ReceivedDir, 0700); err != nil {
		return nil, err
	}
	root, err := managedDirectory(c.ReceivedDir, true, "PaiCo", c.UserID, t.ChatSessionID, t.ID)
	if err != nil {
		return nil, err
	}
	return openReceiver(root, t)
}

// No arbitrary paths, recursive deletes or symlink following. A replacement
// is not the copy we delivered: verify its identity and digest at unlink.
func removeUpload(ctx context.Context, parent string, t protocol.Transfer, parts ...string) error {
	dir, err := managedDirectory(parent, false, parts...)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Lstat(t.FileName)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != t.FileSize {
		return os.ErrPermission
	}
	f, err := dir.Open(t.FileName)
	if err != nil {
		return err
	}
	defer f.Close()
	stamp, _ := resourceStamp(f)
	if stamp == "" || !removeVerified(ctx, dir, t.FileName, f, &protocol.ResourceRPC{Identity: stamp, Deadline: time.Now().Add(30 * time.Second).UnixMilli()}, t, func() bool { return true }) {
		return os.ErrPermission
	}
	return nil
}

func (d *deviceOperations) deleteUpload(m protocol.Message) error {
	t, c := m.Transfer, d.config
	if t == nil || m.Resource == nil || m.UserID != c.UserID || !validTransfer(*t) || !validID.MatchString(c.UserID) || !validID.MatchString(m.SessionID) || t.ChatSessionID != m.SessionID || t.TargetNodeID != c.NodeID || t.SavedPath != "" || m.Resource.Path != "" || m.Resource.Root != "" {
		return os.ErrPermission
	}
	// A session can disappear while WebRTC is still publishing its file.
	d.mu.Lock()
	active := d.transfers[t.ID]
	d.mu.Unlock()
	if active != nil {
		active.cancel()
		<-active.done
	}
	d.resources.Lock()
	defer d.resources.Unlock()
	if d.resources.active[t.ID] != nil {
		return os.ErrExist
	}
	s := c.shared
	if s == nil {
		return removeUpload(d.ctx, c.ReceivedDir, *t, "PaiCo", c.UserID, m.SessionID, t.ID)
	}
	box := s.box
	if box == nil || box.user != c.UserID || !box.mu.TryLock() {
		return errCloudBusy
	}
	defer box.mu.Unlock()
	if box.uncertain {
		return errCloudBusy
	}
	release, err := c.storageLease(d.ctx, d.resourceToken)
	if err != nil {
		return err
	}
	defer release()
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	parts := []string{"workspace", "uploads", m.SessionID, t.ID}
	if box.id != "" {
		if err = removeUpload(d.ctx, box.dir, *t, parts...); err != nil {
			return err
		}
	}
	if err = removeUpload(d.ctx, s.root, *t, parts...); err != nil {
		return err
	}
	return s.reportLocked(d.ctx, c, d.resourceToken)
}
