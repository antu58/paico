package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

const reviewTTL = 7 * 24 * time.Hour

var errReviewConflict = errors.New("workspace conflict")

// The digest kept by Core pins the original directory, grant and base, not
// just the delivered bytes. Text previews are never in the terminal frame.
type reviewManifest struct {
	Diff                       string
	Review                     protocol.WorkspaceReview
	Target, Source, Generation string
	Identity                   [2]uint64
	Base, After                tree
	Paths                      []string
}

func reviewEntry(t tree, p string) *protocol.WorkspaceEntry {
	f, ok := t[p]
	if !ok {
		return nil
	}
	entry := &protocol.WorkspaceEntry{Mode: uint32(f.Mode)}
	if f.Mode.IsRegular() {
		entry.SHA256 = hex.EncodeToString(f.Sum[:])
	} else if f.Link != "" {
		entry.SHA256 = hash([]byte(f.Link))
	}
	return entry
}

// Use only small text whose digest matches the recorded side of the diff.
// An external edit can suppress a preview but never become the baseline.
func reviewLines(root *os.Root, path string, t tree, redact func(string) string) ([]string, bool) {
	f, ok := t[path]
	if !ok {
		return nil, true
	}
	if !f.Mode.IsRegular() {
		return nil, false
	}
	file, err := root.OpenFile(path, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32<<10 {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(file, 32<<10+1))
	if err != nil || sha256.Sum256(b) != f.Sum || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return nil, false
	}
	return strings.Split(redact(string(b)), "\n"), true
}

func (w *taskWorkspace) seal(ctx context.Context, c config, id, target, generation string, src, dst *os.Root, after tree, changes []string, receipt *workspaceReceipt) error {
	base, err := json.Marshal(w.base)
	if err != nil {
		return err
	}
	m := reviewManifest{Target: target, Source: w.source, Generation: generation, Identity: directoryIdentity(w.original), Base: w.base, Paths: changes, After: tree{}}
	m.Review = protocol.WorkspaceReview{ID: id, Epoch: w.reviewEpoch, Baseline: hash(base), ExpiresAt: time.Now().Add(reviewTTL).Unix(), Changes: []protocol.WorkspaceChange{}}
	for _, p := range changes {
		if v, ok := after[p]; ok {
			m.After[p] = v
		}
		name := p
		if w.redact != nil {
			name = w.redact(name)
		}
		m.Review.Changes = append(m.Review.Changes, protocol.WorkspaceChange{Path: redactProgressText(name), Before: reviewEntry(w.base, p), After: reviewEntry(after, p)})
		if w.redact == nil || len(m.Diff) >= 32<<10 || strings.Contains("/"+filepath.ToSlash(p), "/.") {
			continue
		}
		old, ok := reviewLines(dst, p, w.base, w.redact)
		if !ok {
			continue
		}
		next, ok := reviewLines(src, p, after, w.redact)
		if !ok {
			continue
		}
		start := 1
		for len(old) > 0 && len(next) > 0 && old[0] == next[0] {
			old, next = old[1:], next[1:]
			start++
		}
		for len(old) > 0 && len(next) > 0 && old[len(old)-1] == next[len(next)-1] {
			old, next = old[:len(old)-1], next[:len(next)-1]
		}
		if len(old)+len(next) == 0 {
			continue
		}
		var diff strings.Builder
		fmt.Fprintf(&diff, "@@ %q :%d @@\n", name, start)
		for _, line := range old {
			fmt.Fprintln(&diff, "-"+line)
		}
		for _, line := range next {
			fmt.Fprintln(&diff, "+"+line)
		}
		m.Diff += protocol.BoundProgressText(diff.String(), 32<<10-len(m.Diff), false)
	}
	if b, err := json.Marshal(m.Review); err != nil || len(b) > 1<<20 {
		return errWorkspaceLimit
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	dir, err := privateStatePath(c.StateDir, filepath.Join(c.StateDir, "worker-reviews", id), true)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err = stageChanges(ctx, tmp, src, after, changes); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "manifest.json"), data, 0400); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Rename(tmp, dir); err != nil {
		return err
	}
	m.Review.Version = hash(data)
	receipt.Review = &m.Review
	return nil
}

// A lost RPC reply can be reconciled after reconnect without replaying a
// mutation. Keep only a short receipt, not files or absolute paths.
func reviewReceipt(c config, id, version string, epoch int64) string {
	return filepath.Join(c.StateDir, "worker-reviews", ".receipt-"+hash([]byte(fmt.Sprint(id, ":", version, ":", epoch))))
}

func reviewAction(ctx context.Context, c config, id, version string, epoch int64, action string) (*protocol.WorkspaceReview, error) {
	if !validID.MatchString(id) || epoch <= 0 {
		return nil, os.ErrInvalid
	}
	dir := filepath.Join(c.StateDir, "worker-reviews", id)
	manifest := filepath.Join(dir, "manifest.json")
	data, err := readPrivateState(c.StateDir, manifest, 128<<20)
	var m reviewManifest
	if err != nil || hash(data) != version || json.Unmarshal(data, &m) != nil || m.Review.ID != id || m.Review.Epoch != epoch {
		return nil, os.ErrInvalid
	}
	m.Review.Version = version
	err = c.withWorkspace(ctx, m.Generation, m.Target, m.Source, func(dst *os.Root, info fs.FileInfo) error {
		if m.Identity == [2]uint64{} || directoryIdentity(info) != m.Identity {
			return grantRequired
		}
		if time.Now().Unix() >= m.Review.ExpiresAt {
			return os.ErrInvalid
		}
		if _, err := os.Lstat(manifest); err != nil {
			return err
		}
		finish := func(status string) error {
			if err := writePrivateFile(c.StateDir, reviewReceipt(c, id, version, epoch), []byte(status)); err != nil {
				return err
			}
			return os.RemoveAll(dir)
		}
		if action == "discard" {
			return finish("already_discarded")
		}
		src, err := os.OpenRoot(filepath.Join(dir, "files"))
		if err != nil {
			return err
		}
		defer src.Close()
		for _, p := range m.Paths {
			if action == "apply" {
				for _, part := range strings.Split(filepath.ToSlash(filepath.Join(m.Source, p)), "/") {
					if strings.EqualFold(part, ".git") {
						return errWorkspaceUnsafe
					}
				}
			}
			if f, ok := m.After[p]; ok {
				if f.Mode.IsDir() {
					if info, e := src.Lstat(p); e != nil || !info.IsDir() {
						return os.ErrInvalid
					}
				} else if !matchesEntry(ctx, src, p, f, true) {
					return os.ErrInvalid
				}
			}
		}
		if action == "inspect" {
			m.Review.Diff = m.Diff
			return nil
		}
		if action != "apply" {
			return os.ErrInvalid
		}
		// Claim before touching the source. A crash cannot re-authorize a replay.
		claim := filepath.Join(dir, "applying")
		if err = os.Rename(manifest, claim); err != nil {
			return err
		}
		w := taskWorkspace{base: m.Base, reviewEpoch: epoch}
		if err = w.merge(ctx, c, id, src, dst, m.After, m.Paths, &workspaceReceipt{}); err != nil {
			return errors.Join(err, os.Rename(claim, manifest))
		}
		return finish("already_applied")
	})
	if err != nil {
		return nil, err
	}
	return &m.Review, nil
}

func reviewReply(ctx context.Context, c config, generation string, m protocol.Message) protocol.Message {
	reply := protocol.Message{Type: protocol.ReviewResult, RequestID: m.RequestID, WorkerID: m.WorkerID, Error: "review_rejected"}
	var pin protocol.WorkspaceReview
	if generation == "" || m.ConnectionID != generation || m.UserID != c.UserID || m.NodeID != c.NodeID || !validID.MatchString(m.RequestID) || json.Unmarshal(m.Payload, &pin) != nil || pin.ID != m.WorkerID {
		return reply
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	review, err := reviewAction(ctx, c, pin.ID, pin.Version, pin.Epoch, m.Status)
	if err != nil {
		if b, e := readPrivateState(c.StateDir, reviewReceipt(c, pin.ID, pin.Version, pin.Epoch), 32); e == nil && (string(b) == "already_applied" || string(b) == "already_discarded") {
			reply.Error = string(b)
		}
	}
	if errors.Is(err, errReviewConflict) {
		reply.Error = "workspace_conflict"
	}
	if err == nil {
		reply.Error = ""
		reply.Status = m.Status
		reply.Payload, _ = json.Marshal(review)
	}
	return reply
}

func expireReviews(c config, now time.Time) {
	root, err := privateStatePath(c.StateDir, filepath.Join(c.StateDir, "worker-reviews", "_"), false)
	if err != nil {
		return
	}
	root = filepath.Dir(root)
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && (validID.MatchString(entry.Name()) || strings.HasPrefix(entry.Name(), ".stage-") || strings.HasPrefix(entry.Name(), ".receipt-")) && now.Sub(info.ModTime()) >= reviewTTL {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}
