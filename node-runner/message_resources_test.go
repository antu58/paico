package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/filerecv"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Invoked by the isolated Core integration test. No CLI, discovery, personal
// state, credentials, arbitrary device operations or non-loopback network.
func TestSyntheticResourcePeer(t *testing.T) {
	raw := os.Getenv("PAICO_SYNTHETIC_PEER")
	if raw == "" {
		t.Skip("requires parent Core fixture")
	}
	var args struct{ URL, Root, User string }
	if json.Unmarshal([]byte(raw), &args) != nil || !validID.MatchString(args.User) {
		t.Fatal("invalid synthetic account")
	}
	u, err := url.Parse(args.URL)
	if err != nil || u.Scheme != "ws" || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(filepath.Base(args.Root), "paico-synthetic-") || filepath.Dir(args.Root) != filepath.Clean(os.TempDir()) {
		t.Fatal("invalid fixture")
	}
	for _, node := range []string{"source", "target"} {
		t.Run(node, func(t *testing.T) {
			t.Parallel()
			ws, _, err := (&websocket.Dialer{}).Dial(args.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			c := config{NodeID: node, DeviceType: "desktop", Name: node, UserID: args.User, ReceivedDir: filepath.Join(args.Root, "target"), StateDir: filepath.Join(args.Root, "state-"+node)}
			if err := os.Mkdir(c.StateDir, 0700); err != nil {
				t.Fatal(err)
			}
			c.files = newLocalFiles()
			if node == "source" {
				c.selectFiles([]string{filepath.Join(args.Root, node, "notes.txt")})
			}
			conn := testConnection(ws)
			if err = conn.Send(protocol.Message{Type: "register", HostProtocol: 1, NodeID: node, UserID: c.UserID, Name: node, MessageResources: true, SessionCache: true, ChatUploads: true, SessionArtifacts: true, Capabilities: c.capabilities()}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			d := newDeviceOperations(ctx, c, conn)
			defer func() { cancel(); d.wg.Wait() }()
			d.wg.Go(func() {
				tick := time.NewTicker(10 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-tick.C:
						_ = conn.Send(protocol.Message{Type: "heartbeat"})
					}
				}
			})
			for {
				var m protocol.Message
				if ws.ReadJSON(&m) != nil {
					return
				}
				// Exercise the real desktop request and response on this authenticated socket.
				if m.Type == protocol.SessionFilesResult || m.Type == protocol.ResourceRequest && m.Resource != nil && m.Resource.Op == "test_session_files" {
					if m.Type == protocol.SessionFilesResult {
						m.Type = protocol.ResourceResult
					} else {
						m.Type, m.Resource = protocol.SessionFiles, nil
					}
					if err = conn.Send(m); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if m.Type == protocol.ResourceRequest && m.Resource != nil {
					if m.Resource.Root != "" && m.Resource.Root != filepath.Join(args.Root, node) {
						t.Fatal("unexpected source scope")
					}
					if node == "target" && m.Resource.Op == "commit" {
						switch m.Transfer.FileName {
						case "corrupt.txt":
							// Damage staged bytes after the streaming digest, without changing size.
							d.resources.Lock()
							part := filepath.Join(c.ReceivedDir, ".skiff-"+m.Transfer.ID+".part")
							staged, err := os.OpenFile(part, os.O_WRONLY, 0)
							if err == nil {
								_, err = staged.WriteAt([]byte("!"), 0)
								staged.Close()
							}
							d.resources.Unlock()
							if err != nil {
								t.Fatal(err)
							}
						case "bad-ack.txt":
							reply := protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID}
							if code := d.resourceTarget(m, &reply); code != "" {
								t.Fatal(code)
							}
							reply.Transfer.SHA256 = hash([]byte("wrong receipt"))
							if err := conn.Send(reply); err != nil {
								t.Fatal(err)
							}
							continue
						}
					}
					d.handle(m)
				}
			}
		})
	}
}

func TestResourceSelectionIdentity(t *testing.T) {
	base := testDir(t, t.TempDir())
	d := deviceOperations{config: config{StateDir: t.TempDir(), files: newLocalFiles()}}
	file, sibling := filepath.Join(base, "chosen.txt"), filepath.Join(base, "other.txt")
	writeFixture(t, file, "selected")
	writeFixture(t, sibling, "other")
	d.config.selectFiles([]string{base, file})
	inspect := func(path, want string) {
		t.Helper()
		r := protocol.ResourceRPC{Op: "inspect", Root: base, Path: path}
		if got := d.resourceSource(protocol.Message{Resource: &r}, &protocol.Message{}); got != want {
			t.Fatalf("inspect %q: got %q, want %q", path, got, want)
		}
	}
	inspect(file, "")
	inspect(sibling, "ACCESS_REVOKED")
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, file, "selected")
	inspect(file, "ACCESS_REVOKED")
}

func TestResourceReveal(t *testing.T) {
	base := testDir(t, t.TempDir())
	d := &deviceOperations{config: config{StateDir: t.TempDir()}, ctx: t.Context()}
	d.config.files = newLocalFiles()
	path := filepath.Join(base, "movie.mp4")
	if err := os.WriteFile(path, []byte("movie"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, protocol.MaxCloudUploadBytes+1); err != nil {
		t.Fatal(err)
	}
	r := &protocol.ResourceRPC{Op: "inspect", Path: path, Root: base, Activity: "fixture"}
	var reply protocol.Message
	call := func(want string) {
		t.Helper()
		reply = protocol.Message{}
		if got := d.resourceSource(protocol.Message{RequestID: strings.Repeat("a", 32), Resource: r}, &reply); got != want {
			t.Fatalf("%s: %q, want %q", r.Op, got, want)
		}
	}
	call("")
	r.Op, r.Identity = "reveal", reply.Resource.Identity
	call("")
	if reply.Resource == nil || reply.Resource.Path != "" || len(reply.Data) > 0 {
		t.Fatal("path or data over network")
	}
	ticket := strings.Repeat("a", 32)
	second := strings.Repeat("b", 32)
	var another protocol.Message
	if got := d.resourceSource(protocol.Message{RequestID: second, Resource: r}, &another); got != "" {
		t.Fatal(got)
	}
	got := make(chan string, 2)
	for range 2 {
		go func() { got <- d.config.takeReveal(second) }()
	}
	if a, b := <-got, <-got; a+b != path {
		t.Fatal("second ticket was lost or reused")
	}
	if d.config.takeReveal("wrong") != "" || d.config.takeReveal(ticket) != path || d.config.takeReveal(ticket) != "" {
		t.Fatal("reveal ticket binding or replay")
	}
	call("")
	expired := d.config.files.reveal[ticket]
	expired.expires = time.Now().Add(-time.Second)
	d.config.files.reveal[ticket] = expired
	if d.config.takeReveal(ticket) != "" {
		t.Fatal("revoked ticket")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	call("NOT_FOUND")
	if err := os.Symlink(path+".old", path); err == nil {
		call("ACCESS_REVOKED")
	}
	r.Path = filepath.Join(filepath.Dir(base), "outside")
	call("ACCESS_REVOKED")
}

func TestResourceSourceIdentity(t *testing.T) {
	base := testDir(t, t.TempDir())
	d := &deviceOperations{config: config{StateDir: t.TempDir()}, ctx: t.Context()}
	d.config.files = newLocalFiles()
	name := "sample.txt"
	file := filepath.Join(base, name)
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("abc")
	req := &protocol.ResourceRPC{Op: "inspect", Root: base, Path: file, Activity: "fixture"}
	var out protocol.Message
	call := func(want string) {
		t.Helper()
		if got := d.resourceSource(protocol.Message{Resource: req, Transfer: out.Transfer}, &out); got != want {
			t.Fatalf("%s got %q want %q", req.Op, got, want)
		}
	}
	call("")
	req.Identity = out.Resource.Identity
	out.Transfer.ID = strings.Repeat("a", 32)
	req.Op = "remove"
	call("SOURCE_RETAINED") // no authorization deadline
	st, _ := os.Stat(file)
	write("xyz")
	_ = os.Chtimes(file, st.ModTime(), st.ModTime())
	req.Deadline = time.Now().Add(time.Minute).UnixMilli()
	call("SOURCE_RETAINED") // size and timestamp alone do not prove content
	if b, err := os.ReadFile(file); err != nil || string(b) != "xyz" {
		t.Fatal("modified source not preserved")
	}
	if os.Rename(file, file+".old") != nil {
		t.Fatal("rename")
	}
	write("abc")
	_ = os.Chtimes(file, st.ModTime(), st.ModTime())
	call("FILE_CHANGED") // same bytes, different inode
	if b, err := os.ReadFile(file); err != nil || string(b) != "abc" {
		t.Fatal("replacement deleted")
	}
	req.Op = "inspect"
	req.Path = filepath.Join(base, ".env")
	call("NOT_FOUND")
	req.Path = file
	if os.Symlink(file, file+".link") == nil {
		req.Path = file + ".link"
		call("ACCESS_REVOKED")
	}
	req.Path = filepath.Join(filepath.Dir(base), "sibling")
	call("ACCESS_REVOKED")
	req.Path = file
	if err := os.Truncate(file, protocol.MaxCloudUploadBytes+1); err != nil {
		t.Fatal(err)
	}
	call("TOO_LARGE")
}

func TestResourcePrivateNames(t *testing.T) {
	for _, name := range []string{"git-credentials", "NPMRC", "pypirc", "id_ecdsa", "ID_DSA", "bundle.PFX", "credentials.json", "private.key.", "keystore.jks", "id_ed25519_sk", "id_ecdsa_sk"} {
		if filerecv.AllowedName(name) {
			t.Errorf("accepted %s", name)
		}
	}
	if !filerecv.AllowedName("build.json") {
		t.Fatal("ordinary output denied")
	}
}
