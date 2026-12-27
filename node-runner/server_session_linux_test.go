package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestServerSessionProcess(t *testing.T) {
	if _, err := os.Stat("/testbin/runner"); err != nil {
		t.Skip("requires isolated Linux runner builds")
	}
	home := t.TempDir()
	user := strings.Repeat("a", 32)
	code := ""
	for range 6 {
		code += string('0' + rand.Text()[0]%10)
	}
	var mu sync.Mutex
	var refresh, access, state, redirect, challenge, authCode string
	var secrets = []string{code}
	var codes, rotations int
	var offline, invalid, revoked bool
	var registrations, logouts int
	registered := make(chan struct{}, 8)
	rotated := make(chan struct{}, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/oauth2/authorize":
			challenge = r.FormValue("code_challenge")
			state = r.FormValue("state")
			redirect = r.FormValue("redirect_uri")
			send(map[string]string{"login_challenge": rand.Text()})
		case "/login/codes":
			codes++
			send(struct{}{})
		case "/login":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["verification_code"] != code {
				t.Error("code mismatch")
			}
			authCode = rand.Text()
			secrets = append(secrets, authCode)
			send(map[string]any{"redirect_uri": redirect, "response_parameters": map[string]string{"state": state, "code": authCode}})
		case "/oauth2/token":
			if r.FormValue("grant_type") == "refresh_token" {
				if offline {
					offline = false
					w.WriteHeader(503)
					send(map[string]string{"error": refresh})
					return
				}
				if invalid || refresh == "" || r.FormValue("refresh_token") != refresh {
					if !invalid {
						t.Error("stale refresh")
					}
					w.WriteHeader(400)
					send(map[string]string{"error": "invalid_grant"})
					return
				}
				rotations++
				rotated <- struct{}{}
			} else {
				digest := sha256.Sum256([]byte(r.FormValue("code_verifier")))
				if r.FormValue("grant_type") != "authorization_code" || r.FormValue("code") != authCode || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge {
					t.Error("PKCE")
				}
			}
			refresh, access = rand.Text(), rand.Text()
			secrets = append(secrets, refresh, access)
			send(map[string]any{"access_token": access, "refresh_token": refresh, "expires_in": 3})
		case "/api/me":
			send(map[string]string{"user_id": user})
		case "/api/logout":
			logouts++
			send(struct{}{})
		case "/ws/node":
			if r.Header.Get("Authorization") != "Bearer "+access {
				t.Error("wrong bearer")
			}
			ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			var m protocol.Message
			if ws.ReadJSON(&m) != nil || m.NodeID != "stable" || m.UserID != user || m.Type != "register" || m.HostProtocol != protocol.HostProtocol {
				t.Error("identity")
				ws.Close()
				return
			}
			if revoked {
				ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "DEVICE_REVOKED"), time.Now().Add(time.Second))
				ws.Close()
				return
			}
			registrations++
			ws.WriteJSON(protocol.Message{Type: "registered", NodeID: m.NodeID, UserID: user, HostProtocol: protocol.HostProtocol, ConnectionID: strings.Repeat("b", 32)})
			if registrations == 1 {
				ws.Close()
				return
			}
			registered <- struct{}{}
			go func() {
				defer ws.Close()
				for {
					if _, _, err := ws.ReadMessage(); err != nil {
						return
					}
				}
			}()
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	cfg := filepath.Join(home, "node.json")
	raw, _ := json.Marshal(config{Server: server.URL, UserID: user, NodeID: "stable", StateDir: filepath.Join(home, "state"), DeviceType: "server", HostNode: "/usr/local/bin/node", HostModule: "/testbin/host.mjs"})
	os.WriteFile(cfg, raw, 0600)
	bin := filepath.Join(home, "runner")
	install := func(src string) {
		b, e := os.ReadFile(src)
		if e != nil || os.WriteFile(bin, b, 0700) != nil {
			t.Fatal("install")
		}
	}
	install("/testbin/runner")
	offlineFirst := true
	var run func(string, bool, bool)
	run = func(action string, online, success bool) {
		t.Helper()
		args := []string{"-config", cfg}
		if action != "" {
			args = append(args, "-session", action)
		}
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"HOME=" + home, "PATH=/bin:/usr/bin"}
		if action == "login" {
			cmd.Stdin = strings.NewReader("node@example.invalid\n" + code + "\n")
		}
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if cmd.Start() != nil {
			t.Fatal("start")
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		defer cmd.Process.Kill()
		wait := func(ch chan struct{}) {
			select {
			case <-ch:
			case <-done:
				t.Fatal("early exit")
			case <-time.After(15 * time.Second):
				t.Fatal("timeout")
			}
		}
		if online {
			wait(registered)
			if offlineFirst {
				offlineFirst = false
				run("reset", false, false)
				wait(rotated)
				wait(rotated)
				wait(rotated)
			}
			cmd.Process.Signal(os.Interrupt)
		}
		select {
		case err := <-done:
			mu.Lock()
			defer mu.Unlock()
			for _, s := range secrets {
				if strings.Contains(out.String(), s) {
					t.Fatal("secret in output")
				}
			}
			if (err == nil) != success {
				t.Fatalf("unexpected result for %q", action)
			}
		case <-time.After(12 * time.Second):
			t.Fatal("exit timeout")
		}
	}
	set := func(flag *bool, v bool) { mu.Lock(); defer mu.Unlock(); *flag = v }
	run("login", false, true)
	path := filepath.Join(home, "state", sessionFile)
	mu.Lock()
	raw, readErr := os.ReadFile(path)
	if readErr != nil || strings.Contains(string(raw), code) || strings.Contains(string(raw), access) || !strings.Contains(string(raw), refresh) {
		t.Error("persisted fields")
	}
	mu.Unlock()
	set(&offline, true)
	run("", true, true)
	run("", true, true)
	t.Log("same-build restart after rotation succeeded")
	install("/testbin/replacement")
	run("", true, true)
	run("logout", false, true)
	run("", false, false)
	run("login", false, true)
	set(&invalid, true)
	run("", false, false)
	set(&invalid, false)
	run("login", false, true)
	run("reset", false, true)
	run("", false, false)
	run("login", false, true)
	set(&revoked, true)
	run("", false, false)
	set(&revoked, false)
	run("", false, false)

	if os.WriteFile(path, []byte("{"), 0600) != nil {
		t.Fatal("corrupt fixture")
	}
	run("", false, false)
	run("login", false, true)
	run("reset", false, true)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("Host v1 registrations=%d identities=1 refreshes=%d logouts=%d", registrations, rotations, logouts)
	if codes != 5 || rotations < 5 || registrations != 4 || logouts != 1 || len(registered) != 0 {
		t.Fatal("unexpected login or rotation count")
	}
}
