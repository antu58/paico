package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/antu58/paico/packages/filerecv"
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func (c config) sessionStore() host.SessionStore {
	return host.SessionStore{State: c.StateDir, Service: c.Server, User: c.UserID, Node: c.NodeID}
}

// Managed copies never share a directory with ordinary transfers. Both the
// WebRTC receiver and the private attachment channel use this same layout.
func (c config) receiveFile(t protocol.Transfer) (*filerecv.Receiver, error) {
	if t.ChatSessionID == "" {
		return filerecv.New(c.ReceivedDir, t)
	}
	if t.TargetNodeID != c.NodeID || !filerecv.Valid(t) {
		return nil, os.ErrPermission
	}
	root, err := c.sessionStore().Directory(t.ChatBotID, t.ChatSessionID, t.ChatCacheID, true, t.ID)
	if err != nil {
		return nil, err
	}
	return filerecv.Open(root, t)
}

// No arbitrary paths, recursive deletes or symlink following. A replacement
// is not the copy we delivered: verify its identity and digest at unlink.
func (c config) removeUpload(ctx context.Context, t protocol.Transfer) error {
	dir, err := c.sessionStore().Directory(t.ChatBotID, t.ChatSessionID, t.ChatCacheID, false, t.ID)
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
	stamp, _ := filerecv.Stamp(f)
	if stamp == "" || !removeVerified(ctx, dir, t.FileName, f, &protocol.ResourceRPC{Identity: stamp, Deadline: time.Now().Add(30 * time.Second).UnixMilli()}, t, func() bool { return true }) {
		return os.ErrPermission
	}
	return nil
}

func (d *deviceOperations) deleteUpload(m protocol.Message) error {
	t, c := m.Transfer, d.config
	if t == nil || m.Resource == nil || m.UserID != c.UserID || !filerecv.Valid(*t) || !validID.MatchString(c.UserID) || !validID.MatchString(m.SessionID) || t.ChatSessionID != m.SessionID || t.TargetNodeID != c.NodeID || t.SavedPath != "" || m.Resource.Path != "" || m.Resource.Root != "" {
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
	return c.removeUpload(d.ctx, *t)
}

// The adapter receives only fixed names in its private cwd. A pooled
// process must not retain snapshots between turns.
func (c config) stageImages(dir string, d protocol.TurnStartPayload) (func(), error) {
	if !validID.MatchString(c.UserID) {
		return nil, os.ErrPermission
	}
	images, err := c.sessionStore().TurnImages(d)
	if err != nil {
		return nil, err
	}
	var files []string
	clean := func() {
		for _, file := range files {
			os.Remove(file)
		}
	}
	for i, img := range images {
		path := filepath.Join(dir, fmt.Sprintf("image-%d.%s", i, strings.TrimPrefix(img.MimeType, "image/")))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			clean()
			return nil, err
		}
		files = append(files, path)
		_, err = f.Write(img.Data)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			clean()
			return nil, os.ErrInvalid
		}
	}
	return clean, nil
}
