package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// Real server REST + WS, real PostgreSQL schema, actual Go receiver process.
func TestP2PTransferEndToEnd(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL")
	}
	mode := os.Getenv("SKIFF_TEST_TURN_MODE")
	relay := mode == "relay"
	withTURN := relay || mode == "all"
	t.Setenv("SKIFF_STUN_URLS", "")
	if !withTURN {
		t.Setenv("SKIFF_TURN_URLS", "")
	} else if path := os.Getenv("SKIFF_TEST_TURN_CA"); path != "" {
		// Run the opt-in TLS test in isolation with GODEBUG=x509usefallbackroots=1.
		data, err := os.ReadFile(path)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(data) {
			t.Fatal("invalid test CA")
		}
		x509.SetFallbackRoots(roots)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "p2p_test_" + id()
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	user, subject := id(), "p2p-fixture"
	bus := &eventbus.Memory{}
	a := &app{db: db, root: root, nodes: map[string]*nodeConn{}, liveBus: bus}

	execDB := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	execDB("INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	execDB("INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_file_transfer) VALUES($1,'offline',$2,'Offline','desktop',true)", user, subject)
	person := actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}
	mux := http.NewServeMux()
	for _, rt := range a.routes() {
		if strings.HasPrefix(rt.Path, "/api/v1/transfers") || rt.Op == "getSessionHistory" || rt.Op == "clearSessionHistory" || rt.Op == "nodeSocket" || rt.Op == "renewNodeConnection" || strings.HasPrefix(rt.Path, "/api/v1/notifications") {
			mux.HandleFunc(rt.Method+" "+rt.Path, rt.Handler)
		}
	}
	server := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-p2p-token" && r.Header.Get("Authorization") != "Bearer test-p2p-rotated" {
			w.WriteHeader(401)
			return
		}
		actor := person
		if r.URL.Path == "/ws/node" && r.Header.Get("Authorization") == "Bearer test-p2p-token" {
			actor.Expires = time.Now().Add(4 * time.Second)
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, actor)))
	})))
	defer server.Close()
	// Exercise the actual independent SSE service, including committed outbox
	// notifications and ephemeral progress/Toast events.
	streamCtx, closeStream := context.WithCancel(ctx)
	defer closeStream()
	hub := &notification.Hub{}
	go hub.Run(streamCtx, bus)
	go eventbus.RunOutbox(streamCtx, db, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal("SSE hub not ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	notificationServer := httptest.NewServer(notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return user, time.Now().Add(2 * time.Minute), true }, MaxLifetime: 2 * time.Minute}.Handler())
	defer notificationServer.Close()
	req, _ := http.NewRequestWithContext(streamCtx, "GET", notificationServer.URL+"/notifications/stream", nil)
	stream, err := notificationServer.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != 200 {
		t.Fatalf("SSE status: %d", stream.StatusCode)
	}
	events := make(chan eventbus.Event, 512)
	go func() {
		defer close(events)
		reader := bufio.NewScanner(stream.Body)
		reader.Buffer(make([]byte, 4096), 128<<10)
		for reader.Scan() {
			if !strings.HasPrefix(reader.Text(), "data: ") {
				continue
			}
			var e eventbus.Event
			if json.Unmarshal([]byte(strings.TrimPrefix(reader.Text(), "data: ")), &e) == nil && e.Type != "" {
				select {
				case events <- e:
				case <-streamCtx.Done():
					return
				}
			}
		}
	}()
	awaitEvents := func(key string, check func(eventbus.Event, map[string]any) bool) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("SSE closed")
				}
				if e.ResourceID != key {
					continue
				}
				var data map[string]any
				if json.Unmarshal(e.Payload, &data) == nil && check(e, data) {
					return
				}
			case <-timeout:
				t.Fatalf("SSE missing event for %s", key)
			}
		}
	}
	callAPI := func(method, path string, body any, want int, result any) {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-p2p-token")
		req.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d want %d", method, path, res.StatusCode, want)
		}
		if result != nil {
			if err = json.NewDecoder(res.Body).Decode(result); err != nil {
				t.Fatal(err)
			}
		}
	}
	call := func(method, path string, body any, want int, result any) {
		t.Helper()
		callAPI(method, "/api/v1/transfers"+path, body, want, result)
	}
	payload := bytes.Repeat([]byte("P2P fixture bytes\x00\xff"), 180000)
	metadata := map[string]any{"target_node_id": "offline", "file_name": "fixture.bin", "file_size": len(payload), "sha256": digest(string(payload))}
	var rejected map[string]any
	call("POST", "", metadata, 409, &rejected)
	if rejected["code"] != "NODE_OFFLINE" {
		t.Fatalf("offline: %v", rejected)
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	binary := filepath.Join(tmp, "node-runner")
	build := osexec.CommandContext(ctx, "go", "build", "-race", "-o", binary, "../node-runner")
	if relay {
		build = osexec.CommandContext(ctx, "go", "test", "-c", "-race", "-o", binary, "../node-runner")
	}
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build runner: %v %s", err, output)
	}
	received := filepath.Join(tmp, "Downloads")
	configPath := filepath.Join(tmp, "runner.json")
	node, err := osexec.LookPath("node")
	must(err)
	// This transport fixture never executes chat or loads external model SDKs.
	module := filepath.Join(tmp, "host.mjs")
	must(os.WriteFile(module, []byte("process.exit(process.argv[2]==='--check'?0:1)"), 0600))
	deviceType := "desktop"
	if os.Getenv("SKIFF_TEST_P2P_HEADLESS") == "1" {
		deviceType = "server"
	}
	state := filepath.Join(tmp, "node-state", user)
	configData, _ := json.Marshal(map[string]any{"server": server.URL, "host_node": node, "host_module": module, "user_id": user, "node_id": "receiver", "name": "Receiver", "device_type": deviceType, "state_dir": state, "received_dir": received, "engines": map[string]any{}, "allowed_repos": []string{}})
	if err = os.WriteFile(configPath, configData, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := osexec.CommandContext(ctx, binary, "-config", configPath)
	// Stub every auto-detected CLI: never access the host account or real
	// agent authentication profiles while running this actual binary.
	fakeHome := filepath.Join(tmp, "home")
	fakeBin := filepath.Join(fakeHome, "bin")
	if err := os.MkdirAll(fakeBin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"codex", "claude", "claude", "agy", "zcode"} {
		if err := os.WriteFile(filepath.Join(fakeBin, engine), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd.Env = []string{"HOME=" + fakeHome, "PATH=" + fakeBin + ":/usr/bin:/bin", "SKIFF_TOKEN=test-p2p-token", "SKIFF_STUN_URLS=", "SKIFF_RECEIVED_DIR=" + received}
	if relay {
		cmd.Args = []string{binary, "-test.run=^TestRelayReceiverProcess$"}
		cmd.Env = append(cmd.Env, "SKIFF_TEST_RECEIVER_CONFIG="+configPath, "SKIFF_TEST_TURN_CA="+os.Getenv("SKIFF_TEST_TURN_CA"), "GODEBUG=x509usefallbackroots=1")
	}
	logFile, err := os.Create(filepath.Join(tmp, "runner.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		if err := cmd.Wait(); err != nil {
			b, _ := os.ReadFile(logFile.Name())
			t.Logf("runner exit: %v %s", err, b)
		}
	}()
	for !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='receiver' AND online", user) {
		select {
		case <-ctx.Done():
			t.Fatal("runner not online")
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !exists(ctx, db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='receiver' AND device_type=$2", user, deviceType) {
		t.Fatal("receiver registered as a different device type")
	}
	t.Log("receiver", deviceType)
	var generation, receiverName string
	must(db.QueryRowContext(ctx, "SELECT connection_id, name FROM agent_nodes WHERE user_id=$1 AND id='receiver'", user).Scan(&generation, &receiverName))
	if receiverName == "" {
		t.Fatal("missing registered receiver name")
	}
	if _, err = stdin.Write([]byte(`{"token":"test-p2p-rotated"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	for !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='receiver' AND connection_id=$2 AND connection_expires_at>now()+interval '30 seconds'", user, generation) {
		select {
		case <-ctx.Done():
			t.Fatal("hot token renewal failed")
		case <-time.After(25 * time.Millisecond):
		}
	}
	metadata["target_node_id"] = "receiver"
	send := func(useMDNS bool) protocol.Transfer {
		t.Helper()
		var transfer protocol.Transfer
		call("POST", "", metadata, 201, &transfer)
		settings := webrtc.SettingEngine{}
		settings.SetIncludeLoopbackCandidate(true)
		if useMDNS {
			settings.SetICEMulticastDNSMode(ice.MulticastDNSModeQueryAndGather)
		}
		config := webrtc.Configuration{}
		if relay {
			config.ICETransportPolicy = webrtc.ICETransportPolicyRelay
		}
		if withTURN {
			if len(transfer.ICEServers) == 0 {
				t.Fatal("missing TURN credentials")
			}
			for _, s := range transfer.ICEServers {
				config.ICEServers = append(config.ICEServers, webrtc.ICEServer{URLs: s.URLs, Username: s.Username, Credential: s.Credential})
			}
			var active []protocol.Transfer
			call("GET", "", nil, 200, &active)
			if len(active) == 0 || len(active[0].ICEServers) == 0 || active[0].ICEServers[0].Username == transfer.ICEServers[0].Username {
				t.Fatal("active list did not refresh credentials")
			}
		}
		pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(config)
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		ch, err := pc.CreateDataChannel("skiff-file", nil)
		if err != nil {
			t.Fatal(err)
		}
		opened := make(chan struct{})
		ch.OnOpen(func() { close(opened) })
		candidates := make(chan protocol.Signal, 128)
		pc.OnICECandidate(func(c *webrtc.ICECandidate) {
			if c != nil {
				raw, _ := json.Marshal(c.ToJSON())
				candidates <- protocol.Signal{Type: "ice_candidate", Candidate: raw}
			}
		})
		offer, err := pc.CreateOffer(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = pc.SetLocalDescription(offer); err != nil {
			t.Fatal(err)
		}
		path := "/" + transfer.ID
		call("POST", path+"/signals", protocol.Signal{Type: "offer", SDP: offer.SDP}, 204, nil)
		// Safari sends an end-of-gathering sentinel and may send candidates
		// with unsupported extensions. Neither should kill the transfer.
		call("POST", path+"/signals", protocol.Signal{Type: "ice_candidate", Candidate: json.RawMessage(`{"candidate":""}`)}, 204, nil)
		call("POST", path+"/signals", protocol.Signal{Type: "ice_candidate", Candidate: json.RawMessage(`{"candidate":"candidate:broken"}`)}, 204, nil)
		after := int64(0)
		pending := []webrtc.ICECandidateInit{}
		deadline := time.Now().Add(30 * time.Second)
		mdnsSent := false
	negotiation:
		for time.Now().Before(deadline) {
			select {
			case <-opened:
				break negotiation
			case c := <-candidates:
				mdnsSent = mdnsSent || bytes.Contains(c.Candidate, []byte(".local"))
				call("POST", path+"/signals", c, 204, nil)
			case <-time.After(50 * time.Millisecond):
				var messages []struct {
					Seq    int64
					Signal protocol.Signal
				}
				call("GET", fmt.Sprintf("%s/signals?after=%d", path, after), nil, 200, &messages)
				for _, m := range messages {
					after = m.Seq
					switch m.Signal.Type {
					case "answer":
						if err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: m.Signal.SDP}); err != nil {
							t.Fatal(err)
						}
						for _, c := range pending {
							if err = pc.AddICECandidate(c); err != nil {
								t.Fatal(err)
							}
						}
						pending = nil
					case "ice_candidate":
						var c webrtc.ICECandidateInit
						json.Unmarshal(m.Signal.Candidate, &c)
						if pc.RemoteDescription() == nil {
							pending = append(pending, c)
						} else if err = pc.AddICECandidate(c); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		}
		if useMDNS && !mdnsSent {
			t.Fatal("mDNS protected candidate not exercised")
		}
		if ch.ReadyState() != webrtc.DataChannelStateOpen {
			t.Fatal("real ICE handshake timed out")
		}
		pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
		if err != nil || pair == nil {
			t.Fatal("missing nominated pair")
		}
		if relay && (pair.Local.Typ != webrtc.ICECandidateTypeRelay || pair.Remote.Typ != webrtc.ICECandidateTypeRelay) {
			t.Fatal("relay-only test selected a direct candidate")
		}
		if withTURN && !relay && (pair.Local.Typ != webrtc.ICECandidateTypeHost || pair.Remote.Typ != webrtc.ICECandidateTypeHost) {
			t.Fatal("local peers with TURN configured did not prefer host candidates")
		}
		t.Logf("selected ICE %s ↔ %s", pair.Local.Typ, pair.Remote.Typ)
		meta, _ := json.Marshal(map[string]any{"type": "metadata", "file_name": transfer.FileName, "file_size": transfer.FileSize, "sha256": transfer.SHA256})
		if err = ch.SendText(string(meta)); err != nil {
			t.Fatal(err)
		}
		for offset := 0; offset < len(payload); offset += 64 << 10 {
			for ch.BufferedAmount() > 512<<10 {
				if time.Now().After(deadline) {
					t.Fatal("backpressure timeout")
				}
				time.Sleep(time.Millisecond)
			}
			if err = ch.Send(payload[offset:min(offset+(64<<10), len(payload))]); err != nil {
				t.Fatal(err)
			}
		}
		if err = ch.SendText(`{"type":"end"}`); err != nil {
			t.Fatal(err)
		}
		for time.Now().Before(deadline) {
			call("GET", path, nil, 200, &transfer)
			if transfer.Status == "completed" {
				if transfer.BytesTransferred == nil || *transfer.BytesTransferred != transfer.FileSize {
					t.Fatal("completion did not report 100%")
				}
				progress, complete := false, false
				awaitEvents(transfer.ID, func(e eventbus.Event, p map[string]any) bool {
					if e.Type == "transfer.updated" {
						if _, ok := p["ice_servers"]; ok {
							t.Fatal("credentials in SSE event")
						}
						for _, field := range []string{"id", "source_node_id", "target_node_id", "source_name", "target_name", "file_name", "file_size", "status", "bytes_transferred", "saved_path", "error_message", "created_at", "updated_at"} {
							if _, ok := p[field]; !ok {
								t.Fatalf("transfer payload missing %s", field)
							}
						}
						if p["status"] == "transferring" {
							if n, ok := p["bytes_transferred"].(float64); ok && n > 0 && n < float64(transfer.FileSize) {
								progress = true
							}
						} else if p["status"] == "completed" && p["bytes_transferred"] == float64(transfer.FileSize) {
							complete = true
						}
					}
					if e.Type == "toast" {
						if !progress || !complete || p["kind"] != "transfer.completed" || p["target_name"] != receiverName || p["saved_path"] != transfer.SavedPath || p["title"] != "已发送「"+transfer.FileName+"」到 "+receiverName {
							t.Fatalf("wrong Toast/progress: progress=%v completed=%v", progress, complete)
						}
						return true
					}
					return false
				})
				return transfer
			}
			if transfer.Status == "failed" {
				t.Fatal("receiver failed")
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("completion timed out")
		return transfer
	}
	first := send(false)
	second := send(!withTURN)
	if first.SavedPath != filepath.Join(received, "fixture.bin") || second.SavedPath != filepath.Join(received, "fixture (1).bin") {
		t.Fatalf("collision: %s %s", first.SavedPath, second.SavedPath)
	}
	for _, path := range []string{first.SavedPath, second.SavedPath} {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, payload) || digest(string(got)) != first.SHA256 {
			t.Fatalf("contents differ: %s %v", path, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("server files: %v %v", entries, err)
	}
	t.Logf("verified two %d-byte files; SHA-256 %s; cloud +0, server root empty", len(payload), first.SHA256)
	if withTURN {
		return
	}
	// The same real Pion channel isolates chat copies from normal downloads.
	bot, session := id(), id()
	execDB("INSERT INTO bots(user_id,id,name,host_node_id,avatar_file_id,avatar_filename) VALUES($1,$2,'Test','receiver','seed','seed.webp')", user, bot)
	execDB("INSERT INTO bot_sessions(user_id,id,bot_id) VALUES($1,$2,$3)", user, session, bot)
	metadata["bot_id"], metadata["session_id"] = id(), session
	call("POST", "", metadata, 404, &rejected)
	metadata["bot_id"] = bot
	binaryPayload := payload
	payload = []byte("HEAD\r\n" + strings.Repeat("界😀", 32000) + "MID" + strings.Repeat("文\n", 32000) + "TAIL ")
	metadata["file_name"], metadata["file_size"], metadata["sha256"] = "Paste-test.txt", len(payload), digest(string(payload))
	copy := send(false)
	if !strings.HasPrefix(copy.SavedPath, filepath.Join(state, "hosts")+string(filepath.Separator)) || !strings.Contains(filepath.ToSlash(copy.SavedPath), "/"+bot+"/sessions/"+session+"/") {
		t.Fatal("unscoped chat file")
	}
	if data, e := os.ReadFile(copy.SavedPath); e != nil || !bytes.Equal(data, payload) || copy.SHA256 != digest(string(data)) || copy.TargetNodeID != "receiver" {
		t.Fatal("invalid chat copy")
	}
	ref := localFileRef{NodeID: "receiver", Name: first.FileName, Path: first.SavedPath, SizeBytes: first.FileSize, Source: "reference"}
	execDB(`INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','',$3)`, id(), session, string(mustJSON(map[string]any{"local_files": []localFileRef{ref}})))
	a.deleteSession(ctx, person, session, nil)
	if _, e := os.Stat(copy.SavedPath); !os.IsNotExist(e) || exists(ctx, db, "SELECT FROM chat_uploads WHERE id=$1", copy.ID) {
		t.Fatalf("managed copy not retired: %v", e)
	}
	// Archive is read-only. An explicit clear measures the real generation,
	// including generated files, while a transfer in progress must block it.
	mainID := id()
	execDB("INSERT INTO bot_sessions(user_id,id,bot_id,is_main) VALUES($1,$2,$3,true)", user, mainID, bot)
	session = id()
	execDB("INSERT INTO bot_sessions(user_id,id,bot_id) VALUES($1,$2,$3)", user, session, bot)
	metadata["session_id"] = session
	path := "/api/v1/sessions/" + session + "/history"
	var preview struct{ Version string }
	var started protocol.Transfer
	call("POST", "", metadata, 201, &started)
	callAPI("GET", path, nil, 200, &preview)
	callAPI("DELETE", path+"?version="+preview.Version, nil, 409, nil)
	call("POST", "/"+started.ID+"/fail", map[string]bool{"canceled": true}, 200, nil)
	managed := send(false)
	generationRoot := filepath.Dir(filepath.Dir(managed.SavedPath))
	must(os.MkdirAll(filepath.Join(generationRoot, "tmp"), 0700))
	const generated = "<p>demo</p>"
	must(os.WriteFile(filepath.Join(generationRoot, "tmp", "demo.html"), []byte(generated), 0600))
	execDB("INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','保留正文')", id(), session)
	a.changeTopic(ctx, person, session, true, nil)
	var cleared struct{ Pending bool }
	if deviceType == "desktop" {
		// The desktop uses its local control pipe, never a caller-supplied node ID.
		files := func(version string) struct {
			Size           int64 `json:"size_bytes"`
			Version, Error string
		} {
			t.Helper()
			request := id()
			data := mustJSON(map[string]any{"files": map[string]string{"id": request, "action": "session", "session_id": session, "version": version}})
			_, err := stdin.Write(append(data, '\n'))
			must(err)
			var result struct {
				Size           int64 `json:"size_bytes"`
				Version, Error string
			}
			queueEventually(t, func() bool {
				lines, _ := os.ReadFile(logFile.Name())
				for _, line := range strings.Split(string(lines), "\n") {
					if body, ok := strings.CutPrefix(line, "SKIFF_SESSION_FILES "+request+" "); ok && json.Unmarshal([]byte(body), &result) == nil {
						return true
					}
				}
				return false
			})
			return result
		}
		stats := files("")
		if stats.Size != int64(len(payload)+len(generated)) || stats.Version == "" {
			t.Fatal("wrong local stats", stats.Size, stats.Error)
		}
		if files(id()).Error == "" {
			t.Fatal("stale confirmation accepted")
		}
		if r := files(stats.Version); r.Error != "" {
			t.Fatal("local cleanup failed", r.Error)
		}
		if _, err := os.Stat(generationRoot); !os.IsNotExist(err) || !exists(ctx, db, "SELECT FROM bot_sessions s JOIN session_messages m ON s.id=m.session_id WHERE s.id=$1 AND s.closed_at IS NOT NULL AND m.content='保留正文'", session) {
			t.Fatal("local cleanup damaged archive or left files")
		}
		if files(stats.Version).Error == "" {
			t.Fatal("confirmation replay accepted")
		}
	} else {
		callAPI("GET", path, nil, 200, &preview)
		callAPI("DELETE", path+"?version="+preview.Version, nil, 200, &cleared)
		if _, err := os.Stat(generationRoot); !os.IsNotExist(err) || cleared.Pending {
			t.Fatal("headless cleanup failed")
		}
	}
	payload = binaryPayload
	metadata["file_name"], metadata["file_size"], metadata["sha256"] = "fixture.bin", len(payload), digest(string(payload))
	if data, e := os.ReadFile(first.SavedPath); e != nil || !bytes.Equal(data, payload) {
		t.Fatal("reference deleted")
	}
	delete(metadata, "bot_id")
	delete(metadata, "session_id")
	var failure protocol.Transfer
	call("POST", "", metadata, 201, &failure)
	// A valid SDP offer with no viable ICE candidates cannot connect.
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	_, _ = pc.CreateDataChannel("skiff-file", nil)
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", "/"+failure.ID+"/signals", protocol.Signal{Type: "offer", SDP: offer.SDP}, 204, nil)
	deadline := time.Now().Add(32 * time.Second)
	failed := false
	for time.Now().Before(deadline) {
		var record struct {
			Status string
			Error  string `json:"error_message"`
		}
		call("GET", "/"+failure.ID, nil, 200, &record)
		if record.Status == "failed" {
			if record.Error != protocol.TransferFailure {
				t.Fatalf("wrong failure: %+v", record)
			}
			if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='receiver' AND online AND connection_id=$2", user, generation) {
				t.Fatal("runner did not stay on the same connection after original token expiry")
			}
			t.Logf("Pion ↔ node-runner: %d bytes twice, SHA-256 and collision verified; cloud +0; ICE timeout failed", len(payload))
			failed = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !failed {
		t.Fatal("ICE timeout did not fail")
	}
	assertFailure := func(transfer protocol.Transfer, reason string) {
		t.Helper()
		awaitEvents(transfer.ID, func(e eventbus.Event, p map[string]any) bool {
			if e.Type != "notification.created" {
				return false
			}
			if p["kind"] != "transfer.failed" || p["resource_type"] != "transfer" || p["resource_id"] != transfer.ID || p["resource_name"] != transfer.FileName || p["message"] != reason || p["error_code"] != "TRANSFER_FAILED" || p["retry_action"] != "" || p["message_en"] == "" {
				t.Fatalf("notification: %v", p)
			}
			return true
		})
		if !exists(ctx, db, "SELECT 1 FROM user_notifications WHERE user_id=$1 AND resource_id=$2 AND kind='transfer.failed' AND status='pending' AND retry_payload='{}'", user, transfer.ID) {
			t.Fatal("notification not persisted")
		}
		callAPI("POST", "/api/v1/notifications/"+transfer.ID+"/retry", nil, 400, nil)
		callAPI("POST", "/api/v1/notifications/"+transfer.ID+"/dismiss", nil, 200, nil)
		if !exists(ctx, db, "SELECT 1 FROM user_notifications WHERE user_id=$1 AND resource_id=$2 AND status='dismissed'", user, transfer.ID) {
			t.Fatal("notification not dismissed")
		}
	}
	assertFailure(failure, protocol.TransferFailure)
	var clientFailure, emptyBodyFailure, canceled, timeout, disconnected protocol.Transfer
	call("POST", "", metadata, 201, &clientFailure)
	call("POST", "/"+clientFailure.ID+"/fail", map[string]any{"reason": protocol.TransferPermissionFailure}, 200, nil)
	assertFailure(clientFailure, protocol.TransferPermissionFailure)
	call("POST", "", metadata, 201, &clientFailure)
	call("POST", "/"+clientFailure.ID+"/fail", map[string]any{"reason": "Direct connection failed. Check both networks and retry."}, 200, nil)
	assertFailure(clientFailure, protocol.TransferFailure)
	call("POST", "", metadata, 201, &emptyBodyFailure)
	call("POST", "/"+emptyBodyFailure.ID+"/fail", nil, 200, nil)
	assertFailure(emptyBodyFailure, protocol.TransferFailure)

	call("POST", "", metadata, 201, &canceled)
	var canceledRecord transferEntry
	call("POST", "/"+canceled.ID+"/fail", map[string]any{"canceled": true}, 200, &canceledRecord)
	if canceledRecord.ErrorMessage != "已取消传输" || canceledRecord.Status != "failed" {
		t.Fatalf("user canceled: %+v", canceledRecord)
	}
	awaitEvents(canceled.ID, func(e eventbus.Event, p map[string]any) bool {
		if e.Type == "notification.created" {
			t.Fatal("canceled transfer created SSE notice")
		}
		return e.Type == "transfer.updated" && p["status"] == "failed" && p["error_message"] == "已取消传输"
	})
	if exists(ctx, db, "SELECT 1 FROM user_notifications WHERE user_id=$1 AND resource_id=$2", user, canceled.ID) {
		t.Fatal("user cancellation created notification")
	}
	call("POST", "", metadata, 201, &timeout)
	a.cleanTransfers(time.Now().Add(46 * time.Second))
	assertFailure(timeout, protocol.TransferFailure)
	call("POST", "", metadata, 201, &disconnected)
	a.failNodeTransfers(user, "receiver")
	assertFailure(disconnected, protocol.TransferFailure)
	session = id()
	execDB("INSERT INTO bot_sessions(user_id,id,bot_id) VALUES($1,$2,$3)", user, session, bot)
	metadata["bot_id"], metadata["session_id"] = bot, session
	offline := send(false)
	metadata["session_id"] = mainID
	mainFile := send(false)
	worker := id()
	execDB("INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,status,session_id,session_ref) VALUES($1,$2,$3,'receiver','claude','fixture','succeeded',$4,'native')", user, worker, bot, mainID)
	archive := filepath.Join(state, "worker-sessions", worker)
	must(os.MkdirAll(archive, 0700))
	must(os.WriteFile(filepath.Join(archive, "transcript.json"), []byte("{}"), 0600))
	must(os.WriteFile(archive+".json", []byte("{}"), 0600))
	mainPath := "/api/v1/sessions/" + mainID + "/history"
	ref.Path, ref.Source = mainFile.SavedPath, "transferred"
	execDB(`INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','原文',$3)`, id(), mainID, string(mustJSON(map[string]any{"local_files": []localFileRef{ref}})))
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, "receiver")]
	a.nodesMu.Unlock()
	_ = n.ws.Close()
	queueEventually(t, func() bool {
		return exists(ctx, db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='receiver' AND NOT online", user)
	})
	callAPI("GET", mainPath, nil, 200, &preview)

	callAPI("DELETE", mainPath+"?version="+preview.Version, nil, 200, &cleared)
	if !cleared.Pending || exists(ctx, db, `SELECT FROM session_messages WHERE session_id=$1`, mainID) {
		t.Fatal("main history was not cleared before reconnect")
	}
	a.deleteSession(ctx, person, session, nil)
	if !exists(ctx, db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='receiver' AND bot_id LIKE $2", user, bot+":"+session+":%") {
		t.Fatal("lost offline cleanup")
	}
	queueEventually(t, func() bool {
		return !exists(ctx, db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='receiver' AND bot_id LIKE $2", user, bot+":"+session+":%")
	})
	queueEventually(t, func() bool {
		return !exists(ctx, db, "SELECT FROM host_bot_cleanup WHERE user_id=$1 AND node_id='receiver' AND bot_id LIKE $2", user, bot+":"+mainID+":%")
	})
	for _, retired := range []string{offline.SavedPath, mainFile.SavedPath, archive, archive + ".json"} {
		if _, e := os.Stat(retired); !os.IsNotExist(e) {
			t.Fatal("reconnect left a chat copy")
		}
	}
	if data, e := os.ReadFile(first.SavedPath); e != nil || !bytes.Equal(data, payload) {
		t.Fatal("offline cleanup touched the normal transfer")
	}
}
