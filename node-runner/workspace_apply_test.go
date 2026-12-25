//go:build darwin || linux

package main

import (
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAudit866ApplyCAS(t *testing.T) {
	for _, kind := range []string{"conflict", "replaced", "revoked", "damaged", "expired", "epoch", "version", "git", "discard"} {
		t.Run(kind, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", `echo after > file
 echo other > another
 if [ -d .git ]; then echo forbidden > .git/index; fi
 echo '{"type":"worker_result","summary":"done"}'`)
			j = reviewJob(t, j)
			if kind == "git" {
				testDir(t, filepath.Join(j.Path, ".git"))
				writeFixture(t, filepath.Join(j.Path, ".git/index"), "original")
			}
			file := filepath.Join(j.Path, "file")
			writeFixture(t, file, "before")
			conn, frames := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			var r workspaceReceipt
			if json.Unmarshal(m.Payload, &r) != nil || m.Status != "succeeded" || r.Review == nil {
				t.Fatal("missing review", m.Status)
			}
			v, epoch, want := r.Review.Version, int64(1), "before"
			dir := filepath.Join(c.StateDir, "worker-reviews", j.ID)
			switch kind {
			case "conflict":
				want = "editor"
				writeFixture(t, file, want)
			case "replaced":
				if err := os.Rename(j.Path, j.Path+"-old"); err != nil {
					t.Fatal(err)
				}
				testDir(t, j.Path)
				writeFixture(t, file, want)
			case "revoked":
				if err := c.changeFolders(nil, j.Path); err != nil {
					t.Fatal(err)
				}
			case "damaged":
				writeFixture(t, filepath.Join(dir, "files", "file"), "tampered")
			case "expired":
				expireReviews(c, time.Now().Add(8*24*time.Hour))
			case "epoch":
				epoch++
			case "version":
				v = strings.Repeat("0", 64)
			case "discard":
				if _, err := reviewAction(t.Context(), c, j.ID, v, epoch, "discard"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := reviewAction(t.Context(), c, j.ID, v, epoch, "apply"); err == nil {
				t.Fatal("unsafe apply", kind)
			}
			checkFixture(t, file, want)
			if _, err := os.Stat(filepath.Join(j.Path, "another")); !os.IsNotExist(err) {
				t.Fatal("partial write")
			}
			if kind == "git" {
				checkFixture(t, filepath.Join(j.Path, ".git/index"), "original")
			}
			if kind == "conflict" {
				if _, err := reviewAction(t.Context(), c, j.ID, v, epoch, "inspect"); err != nil {
					t.Fatal("conflict evidence lost")
				}
			}
			if kind == "discard" {
				payload, _ := json.Marshal(r.Review)
				m := protocol.Message{Type: protocol.ReviewRequest, WorkerID: j.ID, NodeID: c.NodeID, UserID: c.UserID, RequestID: j.ID, ConnectionID: "reconnected", Payload: payload, Status: "apply"}
				if got := reviewReply(t.Context(), c, "reconnected", m); got.Error != "already_discarded" {
					t.Fatal("disposition lost on reconnect", got.Error)
				}
			}
			if kind == "discard" || kind == "expired" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("package retained")
				}
			}
		})
	}
}

func TestAudit866ReviewOnlyLower(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "exit 0")
	j = reviewJob(t, j)
	root := testDir(t, workspaceRoot(c, j.ID))
	merged := testDir(t, filepath.Join(root, "merged"))
	upper := testDir(t, filepath.Join(root, "upper"))
	testDir(t, filepath.Join(j.Path, "external"))
	writeFixture(t, filepath.Join(j.Path, "external/file"), "base")
	base, _, err := scanWorkspace(t.Context(), j.Path, merged)
	if err != nil {
		t.Fatal(err)
	}
	orig, err := os.Stat(j.Path)
	if err != nil {
		t.Fatal(err)
	}
	w := taskWorkspace{dir: merged, source: j.Path, original: orig, base: base, unmount: func() error { return os.RemoveAll(merged + "/mine") }, reviewEpoch: 1}
	for _, path := range []string{merged, j.Path} {
		if err := os.RemoveAll(filepath.Join(path, "external")); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{upper, merged} {
		writeFixture(t, filepath.Join(path, "mine"), "added")
	}
	var r workspaceReceipt
	if err = w.commit(t.Context(), c, j.ID, j.Path, j.Path, c.grant(j.Path), &r); err != nil || r.Review == nil || len(r.Review.Changes) != 1 || r.Review.Changes[0].Path != "mine" {
		t.Fatal("lower leaked", err, r.Review)
	}
	if err = w.suspend(t.Context(), c, "review"); err != nil {
		t.Fatal(err)
	}
	resumed, err := openTaskWorkspace(t.Context(), c, j.ID, j.Path, "review", true)
	if err != nil {
		t.Fatal(err)
	}
	resumed.reviewEpoch = 1
	r = workspaceReceipt{}
	if err = resumed.commit(t.Context(), c, strings.Repeat("a", 32), j.Path, j.Path, c.grant(j.Path), &r); err != nil || r.Review == nil || len(r.Review.Changes) != 1 {
		t.Fatal("suspended lower leaked", err, r.Review)
	}
}
