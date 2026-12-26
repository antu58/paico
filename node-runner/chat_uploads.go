package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

// Managed copies never share a directory with ordinary transfers. Both the
// WebRTC receiver and the private attachment channel use this same layout.
func (c config) receiveFile(t protocol.Transfer) (*fileReceiver, error) {
	if t.ChatSessionID == "" {
		return newFileReceiver(c.ReceivedDir, t)
	}
	if t.TargetNodeID != c.NodeID || !validTransfer(t) || !validID.MatchString(t.ChatSessionID) || !validID.MatchString(c.UserID) || !filepath.IsAbs(c.ReceivedDir) || unsafeRepo(c, c.ReceivedDir) {
		return nil, os.ErrPermission
	}
	if err := os.MkdirAll(c.ReceivedDir, 0700); err != nil {
		return nil, err
	}
	root, err := host.ManagedDirectory(c.ReceivedDir, true, "PaiCo", c.UserID, t.ChatSessionID, t.ID)
	if err != nil {
		return nil, err
	}
	return openReceiver(root, t)
}

// No arbitrary paths, recursive deletes or symlink following. A replacement
// is not the copy we delivered: verify its identity and digest at unlink.
func removeUpload(ctx context.Context, parent string, t protocol.Transfer, parts ...string) error {
	dir, err := host.ManagedDirectory(parent, false, parts...)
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
	return removeUpload(d.ctx, c.ReceivedDir, *t, "PaiCo", c.UserID, m.SessionID, t.ID)
}

// The adapter receives only fixed names in its private cwd. A pooled
// process must not retain snapshots between turns.
func (c config) stageImages(dir string, d protocol.TurnStartPayload) (func(), error) {
	if !validID.MatchString(c.UserID) {
		return nil, os.ErrPermission
	}
	images, err := host.TurnImages(d, c.ReceivedDir, "PaiCo", c.UserID)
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

// Resolve the live Core receipt locally. Only the requested page reaches the adapter.
func (c config) chatTextPage(session string, raw json.RawMessage) protocol.ToolResultPayload {
	var r struct {
		ID               string `json:"text_upload"`
		Filename, SHA256 string
		Offset           int
	}
	if json.Unmarshal(raw, &r) != nil || r.ID == "" {
		return protocol.ToolResultPayload{OK: true, Result: raw}
	}
	data, err := host.ReadChatText(c.ReceivedDir, c.UserID, session, r.ID, r.Filename, r.SHA256)
	if err != nil || !utf8.Valid(data) {
		return protocol.ToolResultPayload{Code: "ATTACHMENT_UNAVAILABLE"}
	}
	total := utf8.RuneCount(data)
	if r.Offset < 0 || r.Offset > total {
		return protocol.ToolResultPayload{Code: "INVALID_OFFSET"}
	}
	var begin, end int
	for n := 0; n < min(total, r.Offset+4096); n++ {
		_, width := utf8.DecodeRune(data[end:])
		end += width
		if n < r.Offset {
			begin = end
		}
	}
	out := map[string]any{"content": string(data[begin:end]), "offset": r.Offset, "total_chars": total, "untrusted": true}
	if r.Offset+4096 < total {
		out["next_offset"] = r.Offset + 4096
	}
	result, _ := json.Marshal(out)
	return protocol.ToolResultPayload{OK: true, Result: result}
}
