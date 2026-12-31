package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	process "os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type resourceFixture struct {
	*collaborationFixture
	root, activity string
}

func syntheticResources(t *testing.T) *resourceFixture {
	t.Helper()
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	c := testOwnerToolTurn(ctx, a, p, bot)
	c.SourceMessageID = id()
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'请预览并传输这些示例文件','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
	c.issueTools(map[string]any{})
	token := digest(id())
	a.calls[token] = c
	f := withResourcePeers(&collaborationFixture{t: t, a: a, ctx: ctx, p: p, origin: c.Session, turn: c.Turn, sender: token})
	f.activity = reauditInsertWorker(a, p, bot, "source", "codex", "succeeded", c.Session)
	exec(ctx, a.db, "UPDATE workers SET local_path=$2,root_origin='owner_workbench' WHERE id=$1", f.activity, f.path("source", ""))
	return f
}

func withResourcePeers(collaboration *collaborationFixture) *resourceFixture {
	f := &resourceFixture{collaborationFixture: collaboration}
	t, a, p := f.t, f.a, f.p
	var err error
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	must(err)
	f.root, err = os.MkdirTemp(tmp, "paico-synthetic-")
	must(err)
	t.Cleanup(func() { _ = os.RemoveAll(f.root) })
	for _, node := range []string{"source", "target"} {
		must(os.Mkdir(f.path(node, ""), 0700))
	}
	for _, name := range []string{"report.txt", "chart.csv", "draft.md", "notes.txt"} {
		must(os.WriteFile(f.path("source", name), []byte("示例文件 "+name+"\n"+strings.Repeat("x", 70000)), 0600))
	}
	must(os.WriteFile(f.path("target", "chart.csv"), []byte("original"), 0600))
	// Separate unprivileged loopback node connection. Never expose the node route through the UI preview.
	addr := "/" + id()
	var connections sync.WaitGroup
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != addr || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		connections.Add(1)
		defer connections.Done()
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	t.Cleanup(func() { srv.Close(); connections.Wait() })
	cmd := process.Command("go", "test", "../node-runner", "-run", "^TestSyntheticResourcePeer$", "-count=1", "-timeout=9m")
	if os.Getenv("PAICO_SYNTHETIC_CONTAINER") == "1" {
		cmd = process.Command("/tmp/node-runner.test", "-test.run=^TestSyntheticResourcePeer$", "-test.timeout=9m")
	}
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "TMPDIR=" + tmp, "GOPROXY=off", "PAICO_SYNTHETIC_PEER=" + string(mustJSON(map[string]string{"URL": "ws" + strings.TrimPrefix(srv.URL, "http") + addr, "User": p.UserID, "Root": f.root}))}
	cmd.Stderr = os.Stderr
	cmd.Stdout = os.Stdout
	must(cmd.Start())
	t.Cleanup(func() {
		a.nodesMu.Lock()
		for _, n := range a.nodes {
			_ = n.ws.Close()
		}
		a.nodesMu.Unlock()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(time.Minute)
	for {
		a.nodesMu.Lock()
		ready := a.nodes[nodeKey(p.UserID, "source")] != nil && a.nodes[nodeKey(p.UserID, "target")] != nil
		a.nodesMu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic devices unavailable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return f
}
func (f *resourceFixture) path(node, name string) string { return filepath.Join(f.root, node, name) }
func (f *resourceFixture) action(kind string, args map[string]any, status int, op ...string) string {
	f.t.Helper()
	m := f.tool(f.sender, "use_action", map[string]any{"action": "resources." + kind, "input": args}, status, op...)
	key, _ := m["message_id"].(string)
	return key
}
func (f *resourceFixture) files(mode string, names ...string) resourceCard {
	f.t.Helper()
	paths := []string{}
	for _, name := range names {
		paths = append(paths, f.path("source", name))
	}
	args := map[string]any{"device": "source", "activity": f.activity, "paths": paths}
	kind := "files"
	if mode != "" {
		kind = "transfer"
		args["title"] = "示例文件"
		args["operation"] = mode
		args["target"] = "target"
	}
	return f.get(f.action(kind, args, 200))
}
func (f *resourceFixture) get(key string) resourceCard {
	f.t.Helper()
	w := callPlatform(f.t, f.a, "GET", resourceAPI+key, "getMessageResource", "", false, 200)
	var card resourceCard
	must(json.Unmarshal(w.Body.Bytes(), &card))
	return card
}
func (f *resourceFixture) control(card resourceCard, action string, status int) resourceCard {
	f.t.Helper()
	w := callPlatform(f.t, f.a, "POST", resourceAPI+card.ID+"/"+action, "controlMessageTransfer", fmt.Sprintf(`{"rev":%d}`, card.Rev), false, status)
	var result resourceCard
	must(json.Unmarshal(w.Body.Bytes(), &result))
	return result
}
func (f *resourceFixture) wait(card resourceCard, status string) resourceCard {
	f.t.Helper()
	reauditWait(f.t, f.a, `SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{resource_card,status}'<>'running'`, card.ID)
	got := f.get(card.ID)
	if got.Status != status || got.Rev <= card.Rev {
		f.t.Fatalf("expected %s after rev %d: %+v", status, card.Rev, got)
	}
	return got
}
func (f *resourceFixture) artifact() string {
	args := map[string]any{"name": "design.html", "content": "<h1>v1</h1>"}
	op := digest(id())
	key := f.action("artifact", args, 200, op)
	if f.action("artifact", args, 200, op) != key {
		f.t.Fatal("replayed creation")
	}
	args["message_id"], args["expected_version"], args["content"] = key, 1, "<h1>v2</h1><script>throw 1</script>"
	if f.action("artifact", args, 200) != key {
		f.t.Fatal("update changed ID")
	}
	f.action("artifact", args, 409)
	return key
}
func TestMessageResourceIntegration(t *testing.T) {
	f := syntheticResources(t)
	a := f.a
	f.action("files", map[string]any{"device": "source", "paths": []string{f.path("source", "draft.md")}}, 403)
	f.action("files", map[string]any{"device": "source", "paths": []string{f.path("target", "chart.csv")}, "activity": f.activity}, 403)
	files := f.files("", "report.txt", "chart.csv")
	read := func(i int, status int) *httptest.ResponseRecorder {
		return callPlatform(t, a, "GET", resourceAPI+files.ID+"/files/"+files.Items[i].ID, "readMessageFile", "", false, status)
	}
	for i, item := range files.Items {
		w := read(i, 200)
		b, err := os.ReadFile(f.path("source", item.Name))
		must(err)
		if w.Body.String() != string(b) || w.Body.Len() != int(item.Size) {
			t.Fatal("truncated")
		}
	}
	f.action("artifact", map[string]any{"name": "large.txt", "content": strings.Repeat("界", 22000)}, 413)
	f.action("artifact", map[string]any{"name": "large.sh", "content": "not run"}, 400)
	key := f.artifact()
	artifact := f.get(key)
	if len(artifact.Versions) != 2 || artifact.Rev != 2 {
		t.Fatal(artifact)
	}
	for i, body := range []string{"<h1>v1</h1>", "<h1>v2</h1><script>throw 1</script>"} {
		w := callPlatform(t, a, "GET", resourceAPI+key+fmt.Sprintf("/versions/%d", i+1), "readArtifactVersion", "", false, 200)
		if artifact.Versions[i].Size != int64(len(body)) || w.Body.String() != body || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("unsafe artifact")
		}
	}
	msgs := callPlatform(t, a, "GET", "/api/v1/sessions/"+f.origin+"/messages", "listChatSessionMessages", "", false, 200).Body.String()
	if strings.Contains(msgs, files.ID) || strings.Contains(msgs, key) || !strings.Contains(msgs, "resource_card") || strings.Contains(msgs, "<script>") || strings.Contains(msgs, "resource_sources") || strings.Contains(msgs, f.root) || !strings.Contains(msgs, `"resource_card":null`) {
		t.Fatal("message projection")
	}
	other := actor{UserID: a.initUser(f.ctx, "synthetic-other"), Subject: "synthetic-other"}
	for _, endpoint := range []string{files.ID, files.ID + "/files/" + files.Items[0].ID, key + "/versions/1"} {
		r := httptest.NewRequest("GET", resourceAPI+endpoint, nil)
		parts := strings.Split(endpoint, "/")
		r.SetPathValue("id", parts[0])
		if len(parts) == 3 {
			r.SetPathValue(strings.TrimSuffix(parts[1], "s"), parts[2])
		}
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.messageResource)).ServeHTTP(w, r.WithContext(context.WithValue(f.ctx, contextKey{}, other)))
		if w.Code != 404 {
			t.Fatal("cross-account read", w.Code)
		}
	}
	cursor := workspaceCursorAt(f.ctx, a.db, f.p.UserID).encode()
	card := f.files("move", "report.txt", "chart.csv")
	origin := a.calls[f.sender]
	api := foregroundTestAPI{t, a, f.p, origin.Bot, f.origin}
	for _, resource := range []string{card.ID, files.ID, key} {
		api.replyTo(resource, id(), "confirm", 409)
	}
	reply := api.replyTo(origin.SourceMessageID, id(), "confirm", 202)["message_id"].(string)
	rows := api.history()
	if rows[reply]["quote"].(map[string]any)["message_id"] != origin.SourceMessageID || rows[card.ID]["reply_kind"] != nil || rows[card.ID]["resource_card"].(map[string]any)["status"] != "pending" || f.get(card.ID).Rev != card.Rev {
		t.Fatal("chat reply changed a transfer")
	}
	r := httptest.NewRequest("POST", resourceAPI+card.ID+"/confirm", strings.NewReader(`{"rev":1}`))
	r.SetPathValue("id", card.ID)
	r.SetPathValue("action", "confirm")
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.messageResource)).ServeHTTP(w, r.WithContext(context.WithValue(f.ctx, contextKey{}, other)))
	if w.Code != 404 || f.get(card.ID).Status != "pending" {
		t.Fatal("cross-account confirmation")
	}
	card = f.control(card, "cancel", 200)
	card = f.control(card, "retry", 200)
	if card.Status != "pending" {
		t.Fatal("move auto-confirmed")
	}
	f.control(card, "confirm", 200)
	f.control(card, "confirm", 409)
	batch := f.wait(card, "partial")
	if batch.Items[0].Retryable || batch.Items[0].Done != batch.Items[0].Size || batch.Items[1].Error != "CONFLICT" || !batch.Items[1].Retryable {
		t.Fatal(batch)
	}
	if _, e := os.Stat(f.path("source", "report.txt")); !os.IsNotExist(e) {
		t.Fatal("verified source not moved")
	}
	if b, _ := os.ReadFile(f.path("target", "chart.csv")); string(b) != "original" {
		t.Fatal("overwrote target")
	}
	if _, e := os.Stat(f.path("source", "chart.csv")); e != nil {
		t.Fatal("failed source removed")
	}
	read(0, 404)
	must(os.Remove(f.path("target", "chart.csv")))
	retry := f.control(batch, "retry", 200)
	f.control(batch, "retry", 409)
	if retry.Status != "pending" || retry.Items[0] != batch.Items[0] || retry.Items[1].Status != "pending" {
		t.Fatal(retry)
	}
	f.control(retry, "confirm", 200)
	done := f.wait(retry, "completed")
	f.control(done, "retry", 409)
	delta := callPlatform(t, a, "GET", "/api/v1/workspace/delta?since="+cursor, "workspaceDelta", "", false, 200).Body.String()
	if !strings.Contains(delta, card.ID) || !strings.Contains(delta, "completed") || strings.Contains(delta, "resource_sources") {
		t.Fatal("delta omitted updated transfer")
	}
	if !exists(f.ctx, a.db, `SELECT FROM event_outbox WHERE type='message.created' AND resource_id=$1 AND payload->>'session_id'=$2 AND payload->>'operation'='update'`, card.ID, f.origin) {
		t.Fatal("missing message invalidation")
	}
	// Stall the destination writer at the start of a real run. A rev-fenced
	// cancellation must beat all later acknowledgements and never publish.
	cancelCard := f.files("move", "notes.txt")
	target, _, _ := a.resourceNode(f.ctx, f.p, "target", "")
	func() {
		target.mu.Lock()
		defer target.mu.Unlock()
		f.control(cancelCard, "confirm", 200)
		reauditWait(t, a, `SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{resource_card,items,0,status}'='running'`, cancelCard.ID)
		canceled := f.control(f.get(cancelCard.ID), "cancel", 200)
		if canceled.Status != "canceled" || !canceled.Items[0].Retryable {
			t.Fatal(canceled)
		}
	}()
	copy := f.files("copy", "draft.md")
	exec(f.ctx, a.db, "UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id='source'", f.p.UserID)
	if !strings.Contains(read(1, 409).Body.String(), "NODE_OFFLINE") {
		t.Fatal("offline code")
	}
	f.control(copy, "confirm", 200)
	blocked := f.wait(copy, "failed")
	if !blocked.Items[0].Retryable || blocked.Items[0].Error != "NODE_OFFLINE" {
		t.Fatal(blocked)
	}
	exec(f.ctx, a.db, "UPDATE agent_nodes SET online=true WHERE user_id=$1 AND id='source'", f.p.UserID)
	resumed := f.control(blocked, "retry", 200)
	if resumed.Status != "running" {
		t.Fatal("copy retry requires an extra confirmation")
	}
	f.wait(resumed, "completed")
	if f.get(cancelCard.ID).Status != "canceled" {
		t.Fatal("late acknowledgement revived canceled generation")
	}
	if _, err := os.Stat(f.path("source", "notes.txt")); err != nil {
		t.Fatal("canceled source removed")
	}
	if _, err := os.Stat(f.path("target", "notes.txt")); !os.IsNotExist(err) {
		t.Fatal("canceled delivery published")
	}
	if _, err := os.Stat(f.path("source", "draft.md")); err != nil {
		t.Fatal("copy removed source")
	}
	must(os.WriteFile(f.path("source", "draft.md"), []byte("changed"), 0600))
	files = f.files("", "draft.md")
	must(os.WriteFile(f.path("source", "draft.md"), []byte("changed again"), 0600))
	read(0, 409)
	exec(f.ctx, a.db, `UPDATE workers SET status='failed' WHERE id=$1`, f.activity)
	read(0, 403)
	local := localFileRef{NodeID: "source", DeviceName: "source", Path: f.path("source", "notes.txt"), Name: "notes.txt"}
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('local_files',$2::jsonb) WHERE role='user' AND session_id=$1`, f.origin, string(mustJSON([]localFileRef{local})))
	files = f.get(f.action("files", map[string]any{"device": "source", "paths": []string{local.Path}}, 200))
	read(0, 200)
	exec(f.ctx, a.db, `UPDATE session_messages SET queue_input=queue_input-'local_files' WHERE role='user' AND session_id=$1`, f.origin)
	read(0, 403)
}

func TestMessageResourcePolicy(t *testing.T) {
	direct := callContext{Permission: "plain_chat", Session: id(), Turn: id(), RootOrigin: originOwner, WorkspaceWriteMode: "direct"}
	for _, tc := range []struct {
		kind    string
		allowed bool
	}{{"owner", true}, {"device", true}, {"collaboration", false}, {"external", false}, {"ingress", false}, {"scheduled", false}, {"stale", false}} {
		c := direct
		switch tc.kind {
		case "device", "collaboration":
			c.WorkspaceWriteMode = "continuation"
			c.Collaboration = true
			c.DeviceReceipt = tc.kind == "device"
		case "external":
			c.External = true
		case "ingress":
			c.IngressID = id()
			c.WorkspaceWriteMode = "ingress"
			c.TrustMode = fullTrust
			c.SourceMessageID = c.IngressID
		case "scheduled":
			c.DeviceReceipt = true
			c.WorkspaceWriteMode = "continuation"
			c.Scheduled = true
			c.RootOrigin = originSchedule
		case "stale":
			c.WorkspaceWriteMode = "none"
		}
		payload := map[string]any{}
		c.issueTools(payload)
		tools := payload["allowed_tools"].([]string)
		if slices.Contains(tools, "relink_resource") != (tc.kind == "owner") {
			t.Fatal(tc.kind, "wrong reuse grant")
		}
		if slices.Contains(tools, "publish_canvas") {
			t.Fatal(tc.kind, "canvas grant")
		}
		for _, name := range []string{"reference_files", "publish_artifact", "propose_transfer"} {
			if slices.Contains(tools, name) != tc.allowed {
				t.Fatal(tc.kind, name)
			}
		}
	}
}

func TestMessageMoveUnverified(t *testing.T) {
	f := syntheticResources(t)
	for _, name := range []string{"corrupt.txt", "bad-ack.txt"} {
		must(os.WriteFile(f.path("source", name), []byte("original"), 0600))
		card := f.files("move", name)
		f.control(card, "confirm", 200)
		failed := f.wait(card, "failed")
		if failed.Items[0].Error != "DELIVERY_UNKNOWN" || failed.Items[0].Retryable {
			t.Fatal(failed)
		}
		f.control(failed, "retry", 409)
		if b, err := os.ReadFile(f.path("source", name)); err != nil || string(b) != "original" {
			t.Fatalf("%s: source not preserved", name)
		}
		want := "original"
		if name == "corrupt.txt" {
			want = "!riginal"
		}
		if b, err := os.ReadFile(f.path("target", name)); err != nil || string(b) != want {
			t.Fatalf("%s: expected fault did not occur", name)
		}
	}
}

func TestMessageTransferRecovery(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	c := testOwnerToolTurn(ctx, a, p, bot)
	rec := resourceRecord{Card: resourceCard{ID: id(), Schema: 1, Kind: "transfer", Rev: 4, Status: "running", Operation: "copy", Items: []resourceItem{{ID: "a", Status: "completed"}, {ID: "b", Status: "running"}, {ID: "c", Status: "pending"}, {ID: "d", Status: "failed", Error: "SOURCE_RETAINED"}}}, Committing: "b"}
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'assistant','transfer',$3)`, rec.Card.ID, c.Session, string(mustJSON(rec)))
	tx(ctx, a.db, func(t *sql.Tx) { interruptMessageTransfers(ctx, t) })
	rec = loadResource(ctx, a.db, p, rec.Card.ID)
	if rec.Card.Status != "partial" || rec.Card.Rev != 5 || rec.Card.Items[1].Retryable || rec.Card.Items[1].Error != "DELIVERY_UNKNOWN" || !rec.Card.Items[2].Retryable {
		t.Fatal(rec.Card)
	}
	rec.control("retry", 5)
	if rec.Card.Status != "running" || rec.Card.Items[0].Status != "completed" || rec.Card.Items[1].Status != "failed" || rec.Card.Items[2].Status != "pending" || rec.Card.Items[3].Status != "failed" {
		t.Fatal("unsafe replay")
	}
}

func (f *resourceFixture) finishReply(text string) string {
	f.t.Helper()
	reply := id()
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		ok, stored := f.a.finishPlainChatMessageTx(f.ctx, t, f.p, f.origin, f.turn, reply, chatModelReply{Text: text}, true)
		if !ok || stored != reply {
			f.t.Fatal("missing final answer")
		}
	})
	return reply
}

func TestMessageResourcePreview(t *testing.T) {
	if os.Getenv("PAICO_RESOURCE_PREVIEW") != "1" {
		checkFilePreviews(t, syntheticResources(t))
		return
	}
	f := syntheticResources(t)
	f.files("", "draft.md", "notes.txt")
	f.artifact()
	batch := f.files("copy", "report.txt", "chart.csv")
	f.control(batch, "confirm", 200)
	f.wait(batch, "partial")
	f.files("move", "notes.txt")
	f.finishReply("请查看这份报告。")
	mux := http.NewServeMux()
	for _, rt := range f.a.routes() {
		if !strings.HasPrefix(rt.Path, resourceAPI) && rt.Op != "listChatSessionMessages" {
			continue
		}
		mux.HandleFunc(rt.Method+" "+rt.Path, func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Host, "127.0.0.1:") || r.Header.Get("Origin") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				http.NotFound(w, r)
				return
			}
			r.Header = http.Header{"Range": r.Header.Values("Range")}
			r.RemoteAddr = f.a.gatewayIP + ":1"
			for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": rt.Op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": f.a.issuer, "X-User-Subject": f.p.Subject, "X-User-Token-Expires-At": f.p.Expires.Format(time.RFC3339Nano)} {
				r.Header.Set(k, v)
			}
			f.a.auth(rt.Op, rt.Handler)(w, r)
		})
	}
	srv := httptest.NewServer(recoverHTTP(mux))
	defer srv.Close()
	t.Logf("Synthetic message snapshot (5 minutes): %s/api/v1/sessions/%s/messages", srv.URL, f.origin)
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	defer stop()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Minute):
	}
}

func TestCloudResourceScope(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	c := testOwnerToolTurn(ctx, a, p, bot)
	exec(ctx, a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud',$2,'Managed','cloud')", p.UserID, p.Subject)
	activity := reauditInsertWorker(a, p, bot, "cloud", "managed", "succeeded", c.Session)
	exec(ctx, a.db, "UPDATE workers SET local_path='/project',root_origin='owner_workbench' WHERE id=$1", activity)
	src := resourceSource{Activity: activity, Path: "/project/example.txt"}
	src.authorize(ctx, a.db, p, c.Session, "cloud")
	exec(ctx, a.db, "UPDATE workers SET local_path='' WHERE id=$1", activity)
	output := resourceSource{Activity: activity, Path: "/jobs/" + activity + "/result.txt"}
	output.authorize(ctx, a.db, p, c.Session, "cloud")
	if output.Root != "/jobs/"+activity {
		t.Fatal("missing activity directory")
	}
	if src.Root != "/project" {
		t.Fatalf("activity root widened to %q", src.Root)
	}
}

func TestQuotaTransfer(t *testing.T) {
	const code = "CLOUD_STORAGE_QUOTA_EXCEEDED"
	var item resourceItem
	item.finish(transferError(apiError{status: 413, message: code + ": resource unavailable"}))
	if item.Error != code || !item.Retryable {
		t.Fatalf("quota reported as %s", item.Error)
	}
}

func TestMessageResourceTimeline(t *testing.T) {
	f := syntheticResources(t)
	for _, name := range []string{"morning.png", "evening.png", "extra.png"} {
		must(os.WriteFile(f.path("source", name), []byte("not read when referenced"), 0600))
	}
	files := f.files("", "morning.png", "evening.png", "extra.png")
	a, b := files.Items[0].ID, files.Items[1].ID
	page := func(first, last string, end int) string {
		return fmt.Sprintf(`<main>Demo</main><script type="application/json" id="paico-timeline">{"unit":"kWh","initial":720,"points":[{"minute":360,"value":2,"image":"%s","label":"Morning"},{"minute":%d,"value":10,"image":"%s","label":"Evening"}]}</script>`, first, end, last)
	}
	save := func(content string, status int) map[string]any {
		return f.tool(f.sender, "use_action", map[string]any{"action": "resources.artifact", "input": map[string]any{"name": "sample.html", "content": content}}, status)
	}
	save(page(a, id(), 1080), 403)
	save(page(a, b, 360), 400)
	save(page(a, b, 1080)+`<img src="https://example.invalid/d.png">`, 400)
	out := save(page(a, b, 1080), 200)
	key, md := out["message_id"].(string), out["markdown"].(string)
	base := resourceAPI + key + "/versions/1"
	if !strings.Contains(md, base+"#cover)") || !strings.Contains(md, base+"#chart)") || !strings.Contains(md, base+")") {
		t.Fatal("missing native timeline or page link")
	}
	want := "Energy\n\n" + md + "\n\n" + files.links()[2].markdown()
	m := f.finishReply(want)
	row := one(f.ctx, f.a.db, projectedMessages+" WHERE m.id=$2", f.p.UserID, m)
	var got struct {
		Content string
		Links   []resourceCard `json:"resource_links"`
	}
	must(json.Unmarshal(row, &got))
	if got.Content != want || len(got.Links) != 2 || !strings.Contains(string(row), `"timeline":`) || strings.Contains(string(row), "<script") {
		t.Fatal("missing projection or hidden frames duplicated")
	}
	callPlatform(t, f.a, "GET", base+"/canvas?reply_id="+m, "readCanvas", "", false, 200)
	callPlatform(t, f.a, "GET", base+"/canvas?reply_id="+id(), "readCanvas", "", false, 403)
}

func TestMessageResourceMarkdownMixedLinks(t *testing.T) {
	card := resourceCard{ID: "r", Kind: "files", Items: []resourceItem{
		{ID: "image", Preview: "image", resourceFile: resourceFile{Name: "cover.png"}},
		{ID: "file", Preview: "text", resourceFile: resourceFile{Name: "notes.txt"}},
	}}
	links := card.links()
	body := links[0].markdown() + " [下载](" + links[0].url + ")\n\n" + links[1].markdown() + " ![错误格式](" + links[1].url + ")"
	body = "فارسی\u200cمتن " + body
	dirty := strings.ReplaceAll(body, "]("+resourceAPI, "](\u200c"+resourceAPI)
	if linkedReply(dirty, []resourceCard{card}) != body {
		t.Fatal("invisible destination prefix broke or duplicated a delivery")
	}
	if linkedReply(body, []resourceCard{card}) != body {
		t.Fatal("a second link to the same item suppressed the first one")
	}
}

func TestResourceLinkZeroWidth(t *testing.T) {
	card := resourceCard{ID: id(), Kind: "artifact", Versions: []artifactVersion{{Version: 1, resourceFile: resourceFile{Name: "file.txt"}}}}
	url := card.links()[0].url
	prose := "فارسی\u200cمتن [外链](https://example.org/\u200c" + url + ") "
	for target, clean := range map[string]string{
		" \u200c" + url:       " " + url,
		"<\ufeff" + url + ">": "<" + url + ">",
		url + "\u200b":        url,
		strings.Replace(url, "/versions/", "/versions/\u200c", 1): url,
		strings.Replace(url, "resources", "res\u200dources", 1):   url,
	} {
		body := prose + "[文件](" + target + ")"
		want := prose + "[文件](" + clean + ")"
		if got := linkedReply(body, []resourceCard{card}); got != want {
			t.Errorf("destination %q: got %q", target, got)
		}
	}
}

func TestMessageResourceMarkdown(t *testing.T) {
	f := syntheticResources(t)
	ctx, a := f.ctx, f.a
	must(os.WriteFile(f.path("source", "[image].png"), []byte("not pulled by registration"), 0600))
	files := f.files("", "report.txt", "[image].png")
	key := f.artifact()
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND unread_count=0`, f.origin)
	first := resourceAPI + files.ID + "/files/" + files.Items[0].ID
	image := resourceAPI + files.ID + "/files/" + files.Items[1].ID
	v2 := resourceAPI + key + "/versions/2"
	guessed := resourceAPI + id() + "/versions/1"
	content := "正文 [报告](" + first + ") 与 [未登记](" + guessed + ")\n\n~~~md\n[示例](" + v2 + ")\n~~~"
	read := func(reply string) string {
		m := one(ctx, a.db, projectedMessages+" WHERE m.id=$2", f.p.UserID, reply)
		var got struct {
			Content string
			Links   []resourceCard `json:"resource_links"`
		}
		must(json.Unmarshal(m, &got))
		if strings.Contains(string(m), f.root) || strings.Contains(string(m), "resource_sources") || strings.Contains(string(m), "result_refs") || len(got.Links) != 2 {
			t.Fatalf("unexpected public references %d", len(got.Links))
		}
		for _, c := range got.Links {
			switch c.ID {
			case key:
				if c.Rev != 2 || len(c.Versions) != 1 || c.Versions[0].Version != 2 {
					t.Fatal("wrong version")
				}
			case files.ID:
				if len(c.Items) != 2 {
					t.Fatal("missing file")
				}
			default:
				t.Fatal("guessed link became authorized")
			}
		}
		return got.Content
	}
	reply := f.finishReply(content)
	text := read(reply)
	if strings.Count(text, first) != 1 || strings.Count(text, v2) != 2 || strings.Count(text, `![\[image\].png](`+image+")") != 1 {
		t.Fatal("link fallback lost an image or duplicated the owner's link", text)
	}
	f.turn = id()
	c := a.calls[f.sender]
	c.Turn, c.SourceMessageID = f.turn, id()
	a.calls[f.sender] = c
	exec(ctx, a.db, `UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1`, f.origin, f.turn)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'Revise','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
	f.action("artifact", map[string]any{"name": "design.html", "message_id": key, "expected_version": 2, "content": "<p>v3</p>"}, 200)
	last := f.finishReply("")
	f.fact(`SELECT FROM session_messages WHERE id=$1 AND content=$2`, last, "[design.html]("+resourceAPI+key+"/versions/3)")
	if read(reply) != text {
		t.Fatal("revision rewrote earlier reply")
	}
}

func (f *resourceFixture) startSummary(c callContext) {
	f.turn = id()
	c.Turn, c.SourceMessageID = f.turn, id()
	f.a.calls[f.sender] = c
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1`, c.Session, c.Turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'summarize','{"owner_workbench":true}')`, c.SourceMessageID, c.Session, c.Turn)
}

func TestMessageResourceAutoLink(t *testing.T) {
	f := syntheticResources(t)
	c := f.a.calls[f.sender]
	key := f.artifact()
	f.finishReply("published")
	url := resourceAPI + key + "/versions/2"
	link := "[open](" + url + ")"
	check := func(body string, want bool) {
		t.Helper()
		f.startSummary(c)
		reply := f.finishReply(body)
		if want {
			f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.id=$2) r WHERE resource_links->0->>'id'=$3
				AND resource_links->0->>'rev'='2' AND strpos(content,$4)>0`, f.p.UserID, reply, key, url)
		} else {
			f.fact(`SELECT FROM session_messages WHERE id=$1 AND content=$2 AND NOT queue_input ? 'resource_refs'`, reply, body)
		}
	}
	check(link, true)
	check(url, true)
	check("原稿："+url+"。", true)
	check(resourceAPI+key, true)
	check("[open]("+resourceAPI+key+")", true)
	for name, body := range map[string]string{
		"bareID":             "原稿：" + key + "。",
		"underscorePath":     "/tmp/draft_v2(" + key + ").html",
		"externalUnderscore": "https://example.org/archive_v2(" + key + ")",
		"externalArray":      "https://example.org/list?ids[]=123," + key,
		"externalIndex":      "https://example.org/list?filter[id]=123," + key,
		"filename":           "文件名：draft(" + key + ").html",
		"inline":             "`" + url + "`",
		"filePath":           "/tmp/brief(" + key + ").html",
		"externalURL":        "https://example.org/documents(" + key + ")",
		"externalList":       "https://example.org/list?ids=123," + key,
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			check(body, false)
		})
		f.t = t
	}
	// A background review publishes only when the queued output is released.
	pending := id()
	exec(f.ctx, f.a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,$5)", f.p.UserID, c.Session, pending, id(), link)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
	f.fact(`SELECT FROM session_messages WHERE id=$1 AND content=$2 AND queue_input->'resource_refs'->>$3='2'`, pending, link, key)
	check("[not published]("+resourceAPI+key+"/versions/1)", false)
	check("~~~\n"+link+"\n~~~\n[external](https://example.org"+url+") /tmp/"+key, false)
	exec(f.ctx, f.a.db, "UPDATE session_intent_receipts SET result_id='retired-'||result_id WHERE session_id=$1 AND scope='session-cache'", c.Session)
	check(link, false)
	exec(f.ctx, f.a.db, "UPDATE session_intent_receipts SET result_id=substr(result_id,9) WHERE session_id=$1 AND scope='session-cache'", c.Session)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{resource_card,versions,1,status}','"cleared"') WHERE id=$1`, key)
	check(link, false)
}

func TestMessageResourceRelinkRevoked(t *testing.T) {
	for _, revoke := range []string{"pause", "delete"} {
		t.Run(revoke, func(t *testing.T) {
			f := syntheticResources(t)
			c := f.a.calls[f.sender]
			exec(f.ctx, f.a.db, "UPDATE bots SET host_node_id='source' WHERE id=$1", c.Bot)
			key := f.artifact()
			f.finishReply("published")
			exec(f.ctx, f.a.db, "UPDATE bots SET host_node_id='target' WHERE id=$1", c.Bot)
			f.startSummary(c)
			f.action("relink", map[string]any{"message_id": key, "version": 2}, 200)
			keep := f.artifact()
			if revoke == "delete" {
				callPlatform(t, f.a, "DELETE", "/api/v1/nodes/source", "deleteNode", "", false, 204)
			} else {
				deviceWorkRequest(t, f.a, f.p, "PUT", "/nodes/source/accepting-work", "setDeviceWork", `{"accepting_work":false}`, 200)
			}
			reply := f.finishReply("summary")
			f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.id=$2) r WHERE jsonb_array_length(resource_links)=1
				AND resource_links->0->>'id'=$3 AND strpos(content,$3)>0 AND strpos(content,$4)=0`, f.p.UserID, reply, keep, key)
			f.startSummary(c)
			stale := f.finishReply("[old](" + resourceAPI + key + "/versions/2)")
			f.fact(`SELECT FROM session_messages WHERE id=$1 AND NOT queue_input ? 'resource_refs'`, stale)
		})
	}
}

func TestMessageResourceRelink(t *testing.T) {
	f := syntheticResources(t)
	key := f.artifact()
	c := f.a.calls[f.sender]
	picture := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,message_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind)
	VALUES($1,$2,$3,$4,$5,$1,$1,$1,'chart.png','image/png',20,'image')`, picture, f.p.UserID, c.Bot, c.Session, c.SourceMessageID)
	work := map[string]any{"message_id": key, "version": 2}
	image := map[string]any{"attachment_id": picture}
	f.action("relink", work, 404) // not delivered yet
	f.finishReply("published")
	foreign := actor{Subject: id(), Expires: f.p.Expires}
	foreign.UserID = f.a.testOwner(t, foreign.Subject)
	var foreignBot string
	must(f.a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", foreign.UserID).Scan(&foreignBot))
	for _, other := range []callContext{testOwnerToolTurn(f.ctx, f.a, f.p, c.Bot), testOwnerToolTurn(f.ctx, f.a, foreign, foreignBot)} {
		other.SourceMessageID = id()
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,turn_id,content,queue_input) VALUES($1,$2,'user',$3,'another','{"owner_workbench":true}')`, other.SourceMessageID, other.Session, other.Turn)
		f.a.calls[f.sender] = other
		f.action("relink", work, 404)
		f.action("relink", image, 404)
		tx(f.ctx, f.a.db, func(t *sql.Tx) {
			_, refs := f.a.linkPublished(f.ctx, t, other.Actor.UserID, other.Session, "[private]("+resourceAPI+key+"/versions/2)", nil)
			if len(refs) > 0 {
				f.t.Fatal("automatic reference crossed owner or topic")
			}
		})
	}
	f.startSummary(c)
	f.action("relink", map[string]any{"message_id": key, "version": 1}, 404)
	f.action("relink", map[string]any{"message_id": key, "version": 3}, 404)
	f.action("relink", map[string]any{"attachment_id": picture, "message_id": key, "version": 2}, 400)
	got := f.collaborationFixture.action(f.sender, "resources.relink", image, 200)
	if got["markdown"] != "![chart.png](/api/v1/attachments/"+picture+"/content)" {
		t.Fatal("not a canonical attachment link")
	}
	exec(f.ctx, f.a.db, "UPDATE session_attachments SET deleting=true WHERE id=$1", picture)
	f.action("relink", image, 404)
	f.action("relink", map[string]any{"name": "design.html"}, 400)
	f.action("relink", map[string]any{"path": "/api/v1/attachments/" + picture + "/content"}, 400)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{resource_card,versions,1,status}','"cleared"') WHERE id=$1`, key)
	f.action("relink", work, 404)
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input#-'{resource_card,versions,1,status}' WHERE id=$1`, key)
	exec(f.ctx, f.a.db, `UPDATE session_intent_receipts SET result_id='retired-'||result_id WHERE session_id=$1 AND scope='session-cache'`, c.Session)
	f.action("relink", work, 403)
	exec(f.ctx, f.a.db, `UPDATE session_intent_receipts SET result_id=substr(result_id,9) WHERE session_id=$1 AND scope='session-cache'`, c.Session)
	if f.action("relink", work, 200) != key {
		t.Fatal("new work instead of original version")
	}
	reply := f.finishReply("summary")
	f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.id=$2) r WHERE resource_links->0->>'id'=$3 AND resource_links->0->>'rev'='2' AND content LIKE '%/versions/2)%'`, f.p.UserID, reply, key)
}

func TestOwnerAnswerOpenTask(t *testing.T) {
	for _, mode := range []string{"text", "artifact", "both", "pause", "cache", "join", "mixed", "explicit", "bare"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			d := f.a.collaborationDispatcher()
			f.send(f.sender, f.bots[1], nil, 202)
			req, _ := f.claim()
			d.saveOutcome(req, chatModelReply{Text: "reviewed"}, nil)
			f.idle()
			r, _ := f.claim()
			_, token, finish := f.a.startTestCard(t, r)
			f.action(token, "cards.send", map[string]any{"to": "owner", "task_id": req.Task, "description": "Which edition?"}, 200)
			finish("waiting")
			var q string
			must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1", req.Task).Scan(&q))
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			api.replyTo(q, id(), "Create this edition", 202)
			j, _ := f.claim()
			if j.Parent != r.ID {
				t.Fatal("not a nested owner receipt")
			}
			_, token, finish = f.a.startTestCard(t, j)
			text, key := "ready for review", ""
			if mode != "text" {
				key = f.action(token, "resources.artifact", map[string]any{"name": "draft.html", "content": "<p>draft</p>"}, 200)["message_id"].(string)
			}
			var cleared string
			if mode == "mixed" {
				cleared = f.action(token, "resources.artifact", map[string]any{"name": "old.html", "content": "<p>old</p>"}, 200)["message_id"].(string)
			}
			if mode == "cache" {
				text += " [manual](" + resourceAPI + key + "/versions/1)"
			}
			if mode == "artifact" {
				text = ""
				d.saveOutcome(j, chatModelReply{}, modelEmpty)
			} else {
				finish(text)
			}
			f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", req.Task)
			f.fact("SELECT FROM pending_outputs WHERE session_id=$1 AND turn_id=$2", f.origin, j.Turn)
			switch mode {
			case "mixed":
				changed(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{resource_card,versions,0,status}','"cleared"') WHERE id=$1`, cleared)
			case "pause":
				deviceWorkRequest(t, f.a, f.p, "PUT", "/nodes/fixture-host/accepting-work", "setDeviceWork", `{"accepting_work":false}`, 200)
			case "cache", "join":
				changed(f.ctx, f.a.db, `UPDATE session_intent_receipts SET result_id='retired-'||result_id WHERE session_id=$1 AND scope='session-cache' AND intent_key='fixture-host'`, f.origin)
			}
			turn := j.Turn
			if mode == "join" || mode == "explicit" || mode == "bare" {
				rf := &resourceFixture{collaborationFixture: f}
				rf.startSummary(f.a.calls[f.sender])
				url := resourceAPI + key + "/versions/1"
				front := "foreground"
				if mode == "explicit" {
					front += " [open](" + url + ")"
				}
				mid := rf.finishReply(front)
				turn, text = f.turn, front+"\n\n"+text
				if mode != "join" {
					f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input->'resource_refs'->>$2='1'
					 AND strpos(content,$3)>0 AND array_length(string_to_array(content,$4),1)=2`, mid, key, text, url)
					return
				}
			} else {
				d.releaseOutputs(f.ctx, time.Now().Add(time.Minute))
			}
			if mode == "pause" || mode == "cache" || mode == "join" {
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND content=$3 AND NOT queue_input ? 'resource_refs'`, f.origin, turn, text)
				return
			}
			f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.session_id=$2 AND m.turn_id=$3) r WHERE strpos(content,$4)>0
				AND ($5='' OR jsonb_array_length(resource_links)=1 AND resource_links->0->>'id'=$5 AND strpos(content,$5)>0)
				AND ($6='' OR strpos(content,$6)=0)`, f.p.UserID, f.origin, j.Turn, text, key, cleared)
			if key != "" {
				(&resourceFixture{collaborationFixture: f}).startSummary(f.a.calls[f.sender])
				f.action(f.sender, "resources.relink", map[string]any{"message_id": key, "version": 1}, 200)
			}
		})
	}
}

func TestOwnerAnswerArtifact(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	task := f.doing(f.sender)
	f.tool(f.sender, "ask_task", map[string]any{"task_id": task, "question": "Which?"}, 200)
	var q string
	must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1", task).Scan(&q))
	api.replyTo(q, id(), "Create a draft", 202)
	f.idle()
	j, _ := f.claim()
	data, token, finish := f.a.startTestCard(t, j)
	if !slices.Contains(data.AllowedTools, "publish_artifact") {
		t.Error("missing answer grant")
	}
	for _, field := range []string{"task", "session", "source"} {
		c := f.a.calls[token]
		switch field {
		case "task":
			c.TaskID = id()
		case "session":
			c.Session = id()
		case "source":
			c.SourceMessageID = id()
		}
		payload := map[string]any{}
		c.issueTools(payload)
		if slices.Contains(payload["allowed_tools"].([]string), "publish_artifact") {
			t.Fatal("grant escaped", field)
		}
	}
	for _, name := range []string{"reference_files", "read_context", "relink_resource", "propose_transfer"} {
		if slices.Contains(data.AllowedTools, name) {
			t.Fatal("unexpected grant", name)
		}
	}
	args := map[string]any{"name": "draft.html", "content": "<p>draft</p>"}
	key := f.action(token, "resources.artifact", args, 200)["message_id"].(string)
	args["message_id"], args["expected_version"] = key, 1
	f.action(token, "resources.artifact", args, 403)
	finish("created")
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input->'resource_refs' ? $2`, f.origin, key)
}

func TestOwnerAnswerFailure(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	task := f.doing(f.sender)
	f.tool(f.sender, "ask_task", map[string]any{"task_id": task, "question": "Which?"}, 200)
	var q string
	must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1", task).Scan(&q))
	api.replyTo(q, id(), "ok", 202)
	f.idle()
	j, _ := f.claim()
	get := hostRead(t, f.a)
	var before struct{ Cursor string }
	must(json.Unmarshal(get(f.p, "workspace?message_limit=30&history_id="+f.origin, 200), &before))
	f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{}, turnFailure{modelFailure: "cli_invalid_tool"})
	var delta struct {
		Sessions []struct {
			ID       string
			Changed  []string `json:"changed_message_ids"`
			Messages []input
		}
	}
	must(json.Unmarshal(get(f.p, "workspace/delta?message_limit=30&session_ids="+f.origin+"&since="+before.Cursor, 200), &delta))
	if len(delta.Sessions) != 1 || delta.Sessions[0].ID != f.origin || !slices.Contains(delta.Sessions[0].Changed, q) {
		t.Fatal("open question missing from changed message IDs")
	}
	if !slices.ContainsFunc(delta.Sessions[0].Messages, func(m input) bool {
		var card input
		return m.str("id") == q && m.str("card_status") == "confirmed" && json.Unmarshal(m["question_card"], &card) == nil && card.yes("receipt_failed")
	}) {
		t.Fatal("failure delta lost the confirmed answer or interruption")
	}
	f.fact(`SELECT FROM (`+projectedMessages+` WHERE m.id=$2) msg WHERE card_status='confirmed' AND question_card @> '{"receipt_failed":true}'`, f.p.UserID, q)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input#>>'{receipt_feedback,reply_to_message_id}'=$2 AND queue_input#>>'{receipt_feedback,activity_id}'=$3`, f.origin, q, j.ID)
	f.fact(`SELECT FROM (`+taskActivities+`) a WHERE id=$2 AND channel_status='receipt_error' AND message_id=$3 AND session_id=$4`, f.p.UserID, j.ID, q, f.origin)
}

func TestMessageResourceRelay(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	f.send(f.sender, f.bots[1], nil, 202)
	parent, receiver := f.claim()
	f.send(receiver, f.bots[2], nil, 202)
	a.collaborationDispatcher().saveOutcome(parent, chatModelReply{Text: "等下游"}, nil)
	child, _ := f.claim()
	data, token, finish := a.startTestCard(t, child)
	if !slices.Contains(data.AllowedTools, "publish_artifact") || slices.Contains(data.AllowedTools, "propose_transfer") || slices.Contains(data.AllowedTools, "reference_files") {
		t.Fatal("peer must only be able to save its selected work")
	}
	args := map[string]any{"name": "review.html", "content": "<b>Review</b>"}
	receipt := f.action(token, "resources.artifact", args, 200)
	key := receipt["message_id"].(string)
	args["message_id"], args["expected_version"] = key, 1
	f.action(token, "resources.artifact", args, 403)
	finish("复核意见已整理")
	relay, _ := f.claim()
	if relay.Parent != parent.ID || relay.From != "pai" {
		t.Fatal("wrong relay")
	}
	a.collaborationDispatcher().saveOutcome(relay, chatModelReply{Text: "见复核意见"}, nil)
	exec(ctx, a.db, `UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1`, f.origin)
	top, _ := f.claim()
	if top.Session != f.origin {
		t.Fatal("wrong owner session")
	}
	a.collaborationDispatcher().saveOutcome(top, chatModelReply{Text: "整理如下"}, nil)
	a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(time.Minute))
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input->'resource_refs' ? $2 AND content=$3`, f.origin, key, "整理如下\n\n"+receipt["markdown"].(string))
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id IN ($1,$2) AND queue_input ? 'resource_refs')`, parent.Session, child.Session)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'resource_refs' HAVING count(*)=1`, f.origin)
	var idReply string
	must(a.db.QueryRowContext(ctx, `SELECT id FROM session_messages WHERE session_id=$1 AND queue_input ? 'resource_refs'`, f.origin).Scan(&idReply))
	a.gatewayIP = "127.0.0.1"
	path := resourceAPI + key + "/versions/1/canvas?reply_id="
	output := platformObject(t, callPlatformAs(t, a, f.p.Subject, "GET", path+idReply, "readCanvas", "", false, 200))
	if output["session_id"] != f.origin {
		t.Fatal("read-only result was not scoped to the receiving answer")
	}
	callPlatformAs(t, a, f.p.Subject, "GET", path+id(), "readCanvas", "", false, 403)

}

func TestMessageResourceTimelineRelay(t *testing.T) {
	f := newCollaborationFixture(t)
	r := withResourcePeers(f)
	ctx, a := f.ctx, f.a
	a.gatewayIP = "127.0.0.1"
	f.send(f.sender, f.bots[1], nil, 202)
	parent, receiver := f.claim()
	f.send(receiver, f.bots[2], nil, 202)
	d := a.collaborationDispatcher()
	d.saveOutcome(parent, chatModelReply{Text: "waiting"}, nil)
	child, _ := f.claim()
	device := f.worker(child.Session, child.Bot, "source", "running")
	d.saveOutcome(child, chatModelReply{Text: "waiting"}, nil)
	exec(ctx, a.db, `UPDATE workers SET local_path=$2,status='succeeded',log_summary='images' WHERE id=$1`, device, r.path("source", ""))
	report, _ := f.claim()
	tools, token, finish := a.startTestCard(t, report)
	if report.Parent != child.ID || report.WorkerID != device || !slices.Contains(tools.AllowedTools, "reference_files") || slices.Contains(tools.AllowedTools, "propose_transfer") {
		t.Fatal("wrong nested device scope")
	}
	var paths []string
	for _, name := range []string{"dawn.jpg", "dusk.jpg"} {
		path := r.path("source", name)
		must(os.WriteFile(path, []byte(name), 0600))
		paths = append(paths, path)
	}
	args := map[string]any{"device": "source", "activity": id(), "paths": paths}
	f.action(token, "resources.files", args, 403)
	args["activity"] = device
	files := f.action(token, "resources.files", args, 200)
	key := files["message_id"].(string)
	var card resourceCard
	must(json.Unmarshal(callPlatformAs(t, a, f.p.Subject, "GET", resourceAPI+key, "getMessageResource", "", false, 200).Body.Bytes(), &card))
	html := fmt.Sprintf(`<b>Power</b><script type="application/json" id="paico-timeline">{"unit":"kW","initial":60,"points":[{"minute":0,"value":2,"image":"%s"},{"minute":120,"value":3,"image":"%s"}]}</script>`, card.Items[0].ID, card.Items[1].ID)
	work := f.action(token, "resources.artifact", map[string]any{"name": "index.html", "content": html}, 200)
	finish("ready")
	next, _ := f.claim()
	if !strings.Contains(next.Body, "#chart") || !strings.Contains(next.Body, "#cover") {
		t.Fatal("timed links missing in intermediate receipt")
	}
	d.saveOutcome(next, chatModelReply{Text: "review"}, nil)
	f.idle()
	top, _ := f.claim()
	if !strings.Contains(top.Body, "#chart") {
		t.Fatal("missing structured result at original caller")
	}
	d.saveOutcome(top, chatModelReply{Text: "summary"}, nil)
	d.releaseOutputs(ctx, time.Now().Add(time.Minute))
	var reply string
	must(a.db.QueryRowContext(ctx, `SELECT id FROM session_messages WHERE session_id=$1 AND queue_input->'resource_refs' ? $2 AND queue_input->'resource_refs' ? $3 AND content=$4`, f.origin, key, work["message_id"], "summary\n\n"+work["markdown"].(string)).Scan(&reply))
	callPlatformAs(t, a, f.p.Subject, "GET", resourceAPI+work["message_id"].(string)+"/versions/1/canvas?reply_id="+reply, "readCanvas", "", false, 200)
	if body := callPlatformAs(t, a, f.p.Subject, "GET", card.links()[0].url, "readMessageFile", "", false, 200).Body.String(); body != "dawn.jpg" {
		t.Fatal("missing original image")
	}
}

func TestArtifactOnRunner(t *testing.T) {
	f := syntheticResources(t)
	ctx, a, p := f.ctx, f.a, f.p
	exec(ctx, a.db, "UPDATE bots SET host_node_id='source' WHERE user_id=$1", p.UserID)
	args := map[string]any{"name": "photo.html", "content": "<p>sample</p>"}
	op := digest(id())
	key := f.action("artifact", args, 200, op)
	src := loadResource(ctx, a.db, p, key).Artifacts[1]
	files, err := filepath.Glob(filepath.Join(f.root, "state-source", "hosts", "*", src.Bot, "sessions", f.origin, src.Cache, "tmp", "*"))
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != src.File {
		t.Fatal("missing host file", err)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || string(b) != args["content"] {
		t.Fatal("wrong body", err)
	}
	// Replaying an admitted command returns exactly its saved result. A
	// subsequent read always checks the file, even if the device stayed online.
	if f.action("artifact", args, 200, op) != key {
		t.Fatal("changed identity")
	}
	url := resourceAPI + key + "/versions/1"
	callPlatform(t, a, "GET", url+"/canvas", "readCanvas", "", false, 200)
	must(os.WriteFile(files[0], []byte("<p>edited</p>"), 0600))
	callPlatform(t, a, "GET", url+"/canvas", "readCanvas", "", false, 409)
	callPlatform(t, a, "GET", url, "readArtifactVersion", "", false, 409)
	must(os.Remove(files[0]))
	callPlatform(t, a, "GET", url, "readArtifactVersion", "", false, 404)
}
