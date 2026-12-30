package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func piFixture(t *testing.T) (config, protocol.TurnStartPayload) {
	t.Helper()
	node, err := exec.LookPath("node")
	if runtime.GOOS == "windows" || err != nil {
		t.Skip("POSIX Node 24 fixture")
	}
	if v, _ := exec.Command(node, "--version").Output(); !strings.HasPrefix(string(v), "v24.") {
		t.Skip("Node 24")
	}
	home := isolatedAgentHome(t)
	b := newToolbox(home)
	if err := os.Mkdir(b.engine("pi-agent", b.root).home, 0700); err != nil {
		t.Fatal(err)
	}
	module, _ := filepath.Abs("../runtime/bot-runtime/host.mjs")
	c := config{StateDir: home, UserID: "owner", HostNode: node, HostModule: module, toolbox: b, discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{{Engine: "pi-agent", Version: "1.11.0", Runnable: true, Available: true, Found: true, Managed: true, SupportsChat: true}}}}
	writeManagedFixture(t, b, "pi-agent", fmt.Sprintf(`#!%s
const fs=require('node:fs'), arg=process.argv[2];
if(['--version','--help'].includes(arg)) {
 fs.appendFileSync(%q,arg+'\n'); console.log(arg==='--version'?'1.11.0':%q);
} else {
 const send=x=>console.log(JSON.stringify(x));
 const end=()=>send({type:'message_end',message:{role:'assistant',stopReason:'stop',usage:{input:5,cacheRead:3,cacheWrite:2,output:4},content:[{type:'text',text:String(process.pid)}]}});
 if(process.argv[3]!=='rpc')end();else {
 let dirty=false;
 require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
 const {id,type,message}=JSON.parse(line);
 send({id,type:'response',command:type,success:true,data:type==='new_session'?{cancelled:false}:{disposition:'started'}});
 if(type==='new_session'){dirty=false;return}
 if(type!=='prompt'||dirty||!process.argv.includes('--no-tools')||!process.argv.includes('--no-session'))process.exit(2);
 if(message.split("fixed-agent").length!==2||message.split("fixed-soul").length!==2||message.includes("committed-page"))process.exit(3);
 if(message.includes('large-probe')){
   if(!['HEAD','MIDDLE','TAIL'].every(s=>message.includes(s)))process.exit(4);
   const user={role:'user',content:[{type:'text',text:message}]};
   send({type:'message_start',message:user});send({type:'message_end',message:user});end();
   send({type:'agent_end',messages:[user]});send({type:'agent_settled',aborted:false});return
 }
 dirty=true;
 const url=message.match(/http:\/\/127[.]0[.]0[.]1:[0-9]+/);
 if(url){require('node:http').get(url[0],res=>{
   res.on('end',()=>{end();send({type:'agent_end'});send({type:'agent_settled',aborted:false})});res.resume()
 });return}
 if(message.includes('stall-fixture')){fs.writeFileSync(process.env.HOME+'/waiting','');return}
 if(message.includes('die-fixture'))process.exit(1);
 end();send({type:'agent_end'});send({type:'agent_settled',aborted:false});
 });
 }
}`, node, filepath.Join(home, "calls"), strings.Join(chatRequirements["pi-agent"].options, "\n")))
	t.Cleanup(func() { b.pi.invalidate("", "") })
	return c, protocol.TurnStartPayload{BotID: "pai", SessionID: "main", TurnEngine: protocol.TurnEngine{Engine: "pi-agent"}, Origin: "owner_workbench", MemoryRules: "fixed-agent", Soul: "fixed-soul", MemoryMode: "read_write", Input: []byte(`{"message":"ok"}`), AllowedTools: []string{}}
}
func piRun(t *testing.T, c config, d protocol.TurnStartPayload) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := c.runChat(ctx, d, "committed-page", nil, func(string) {}, nil)
	if err != nil || result == "" {
		t.Fatalf("run: %v %q", err, result)
	}
	return result
}

func TestChatFrameLimit(t *testing.T) {
	c, d := piFixture(t)
	d.SessionID = ""
	c.HostModule = filepath.Join(c.StateDir, "host.mjs")
	for _, tc := range []struct{ row, reason string }{
		{"JSON.stringify({type:'finish',text:'\\\\'.repeat(131071)})", ""},
		{"'x'.repeat(2<<20)", "frame_too_large"},
		{"'{'", "invalid_frame"},
	} {
		writeAgentFixture(t, c.StateDir, "host.mjs", "process.stdin.once('data',()=>console.log("+tc.row+"))", 0600)
		text, err := c.runChat(t.Context(), d, "", nil, func(string) {}, nil)
		if tc.reason == "" {
			if err != nil || text != strings.Repeat("\\", 131071) {
				t.Errorf("private pipe rejected a legal answer: %v", err)
			}
		} else if f, ok := err.(host.RuntimeFailure); !ok || f.Diagnostics == nil || f.Diagnostics.Reason != tc.reason {
			t.Errorf("expected %s, got %v", tc.reason, err)
		}
	}
}

func TestPiChatProbeCache(t *testing.T) {
	c, d := piFixture(t)
	var wg sync.WaitGroup
	for i := range 4 {
		turn := d
		turn.SessionID = fmt.Sprint(i)
		wg.Go(func() { piRun(t, c, turn) })
	}
	wg.Wait()
	calls, _ := os.ReadFile(filepath.Join(c.StateDir, "calls"))
	if string(calls) != "--version\n--help\n" {
		t.Errorf("probe calls: %s", calls)
	}
	writeManagedFixture(t, c.toolbox, "pi-agent", "#!/bin/sh\necho 1.10.0\n")
	if _, err := c.runChat(t.Context(), d, "", nil, nil, nil); err == nil {
		t.Fatal("old version reused")
	}
}
func TestPiHostUsage(t *testing.T) {
	c, d := piFixture(t)
	for range 2 {
		var u protocol.TokenUsage
		if _, err := c.runChat(t.Context(), d, "committed-page", &u, func(string) {}, nil); err != nil || u.Input != 10 || u.Cached != 3 || u.Output != 4 {
			t.Fatal(u, err)
		}
	}
}

func TestPiHostPool(t *testing.T) {
	c, d := piFixture(t)
	(*c.discovery.probes)[0].Models = []protocol.AgentModelCapability{{ID: "model", ModelOption: protocol.ModelOption{SupportsChat: true}, SupportedThinkingLevels: []string{"high"}}}
	a := piRun(t, c, d)
	d.MessageID = "next"
	if a != piRun(t, c, d) {
		t.Fatal("cold second turn")
	}
	other := d
	other.SessionID = "topic"
	b := piRun(t, c, other)
	if b == a || piRun(t, c, d) != a {
		t.Fatal("session isolation")
	}
	third := d
	third.BotID = "another"
	if piRun(t, c, third) == a || piRun(t, c, other) == b {
		t.Fatal("LRU")
	}
	for _, change := range []func(){
		func() { d.MemoryMode = "read_only" }, func() { d.AllowedTools = []string{"read_memory_index"} },
		func() { d.Model = "model" }, func() { d.Thinking = "high" },
		func() { d.EngineGeneration++ }, func() { c.UserID = "other" },
		func() { c.toolbox.pi.invalidate(d.BotID, d.SessionID) },
	} {
		before := piRun(t, c, d)
		change()
		if before == piRun(t, c, d) {
			t.Fatal("reused across changed boundary")
		}
	}
	for _, msg := range []string{"die-fixture", "stall-fixture", "cancel-stall-fixture"} {
		before := piRun(t, c, d)
		bad := d
		bad.Input = []byte(fmt.Sprintf(`{"message":%q}`, msg))
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		if msg == "cancel-stall-fixture" {
			waiting := filepath.Join(c.StateDir, "cli-home", "waiting")
			if err := os.Remove(waiting); err != nil {
				t.Fatal(err)
			}
			go func() {
				for ctx.Err() == nil {
					if _, err := os.Stat(waiting); err == nil {
						cancel()
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
		}
		_, err := c.runChat(ctx, bad, "committed-page", nil, func(string) { t.Error("streamed failure") }, nil)
		if msg == "cancel-stall-fixture" && ctx.Err() != context.Canceled {
			t.Error("missed explicit interruption")
		}
		cancel()
		if err == nil || piRun(t, c, d) == before {
			t.Fatal("failed process reused")
		}
	}
	c.toolbox.pi.invalidate("", "")
	t.Setenv("PAICO_PI_IDLE_TTL", "100ms")
	before := piRun(t, c, d)
	until := time.Now().Add(3 * time.Second)
	for {
		dirs, _ := filepath.Glob(filepath.Join(c.StateDir, ".pai-*"))
		if len(dirs) == 0 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("idle process not reaped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if before == piRun(t, c, d) {
		t.Fatal("expired process reused")
	}
}

func TestPiInterruptHTTP(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			c, d := piFixture(t)
			entered, closed := make(chan struct{}), make(chan time.Time, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if streaming {
					fmt.Fprint(w, "data: first\n\n")
					w.(http.Flusher).Flush()
				}
				close(entered)
				<-r.Context().Done()
				closed <- time.Now()
			}))
			defer upstream.Close()
			defer upstream.CloseClientConnections()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			d.Input = []byte(fmt.Sprintf(`{"message":%q}`, upstream.URL))
			done := make(chan error, 1)
			go func() { _, err := c.runChat(ctx, d, "committed-page", nil, func(string) {}, nil); done <- err }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatal("request never reached upstream", err)
			case <-time.After(5 * time.Second):
				t.Fatal("no request")
			}
			start := time.Now()
			cancel()
			select {
			case at := <-closed:
				t.Log("HTTP disconnected after", at.Sub(start))
			case <-time.After(2 * time.Second):
				t.Fatal("old upstream still connected")
			}
			if err := <-done; err == nil {
				t.Fatal("canceled inference succeeded")
			}
			d.Input = []byte(`{"message":"successor"}`)
			piRun(t, c, d)
		})
	}
}

func TestPiPreferenceChange(t *testing.T) {
	c, d := piFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
			t.Error("preference change canceled the active request")
		}
	}))
	defer upstream.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	old := d
	old.Input = []byte(fmt.Sprintf(`{"message":%q}`, upstream.URL))
	done := make(chan string, 1)
	go func() {
		reply, err := c.runChat(ctx, old, "committed-page", nil, func(string) {}, nil)
		if err != nil {
			t.Errorf("old turn: %v", err)
		}
		done <- reply
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("missing first request")
	}
	c.toolbox.pi.invalidate(d.BotID, "")
	close(release)
	first := <-done
	d.EngineGeneration++
	second := piRun(t, c, d)
	if first == "" || first == second || piRun(t, c, d) != second {
		t.Fatal("old reply lost or process reused after changing model")
	}
}

func TestPiWeb(t *testing.T) {
	c, _ := piFixture(t)
	c.web = c.openPiWeb(t.Context())
	if c.web == nil {
		t.Fatal("Pi web unavailable")
	}
	bad := c
	bad.HostModule = filepath.Join(t.TempDir(), "host.mjs")
	if bad.openPiWeb(t.Context()) != nil {
		t.Fatal("reported missing web plugin as available")
	}
	home := c.toolbox.engine("pi-agent", c.toolbox.root).home
	writeAgentFixture(t, home, ".pi/agent/settings.json", `{"packages":["existing"]}`, 0600)
	for _, login := range []bool{true, false} {
		args := []string{}
		if !login {
			args = executionArguments(protocol.Job{Engine: "pi-agent"}, engine{})
		}
		args, env := c.piWeb(args, nil)
		if !strings.Contains(strings.Join(args, " "), "--extension "+filepath.Join(filepath.Dir(c.HostModule), "web", "device.mjs")) || !strings.Contains(strings.Join(env, " "), "PAICO_WEB_NODE="+c.HostNode) {
			t.Fatal(args, env)
		}
		if !strings.Contains(strings.Join(args, " "), "web_search,fetch_content") {
			t.Fatal(args)
		}
	}
	data, err := os.ReadFile(filepath.Join(home, ".pi/agent/settings.json"))
	if err != nil || string(data) != `{"packages":["existing"]}` {
		t.Fatal("settings changed")
	}
}

func TestSessionCacheChatProcess(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	c := config{StateDir: filepath.Join(t.TempDir(), "PaiCo data", strings.Repeat("a", 64)), HostNode: node, UserID: strings.Repeat("a", 32), NodeID: "desk"}
	if err := os.MkdirAll(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	var d protocol.TurnStartPayload
	d.BotID, d.SessionID, d.CacheID = strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	c.HostModule = filepath.Join(c.StateDir, "simulate.mjs")
	if err := os.WriteFile(c.HostModule, []byte(`import fs from "node:fs";
import os from "node:os";
import {execFileSync} from "node:child_process";
// Native adapters canonicalize the path before opening their state.
execFileSync(process.execPath,["--version"],{windowsHide:true,cwd:fs.realpathSync.native(".")});
fs.mkdirSync("profile");
fs.writeFileSync("profile/auth.json","synthetic");
fs.writeFileSync("page.html","page");
fs.writeFileSync(os.tmpdir()+"/example.py","script");
if(process.argv.includes("--pi-rpc")){console.log("ready");process.stdin.resume()}`), 0600); err != nil {
		t.Fatal(err)
	}
	var previous string
	for range 2 {
		proc, err := c.startChat(engine{}, d, false)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-proc.done:
		case <-time.After(8 * time.Second):
			proc.cancel()
			t.Fatal("host did not finish")
		}
		folder, err := c.sessionStore().Directory(d.BotID, d.SessionID, d.CacheID, false, "tmp")
		if err != nil {
			t.Fatal(err)
		}
		defer folder.Close()
		saved := filepath.Join(folder.Name(), filepath.Base(proc.dir))
		if saved == previous {
			t.Fatal("CLI snapshot directory shared with another process")
		}
		if _, err := os.Stat(filepath.Join(saved, "profile")); !os.IsNotExist(err) {
			t.Fatal("private login profile retained in session cache")
		}
		previous = saved
		if data, err := folder.ReadFile("example.py"); err != nil || string(data) != "script" {
			t.Fatal("script missing", err)
		}
		if data, err := os.ReadFile(filepath.Join(saved, "page.html")); err != nil || string(data) != "page" {
			t.Fatal("web page missing", err)
		}
		if links, err := filepath.Glob(filepath.Join(c.StateDir, ".pai-*")); err != nil || len(links) != 0 {
			t.Fatal("process work directory leaked", links, err)
		}
	}
	m := protocol.Message{UserID: c.UserID, NodeID: c.NodeID, BotID: d.BotID, SessionID: d.SessionID, Resource: &protocol.ResourceRPC{Op: "session_cache_size", Identity: d.CacheID}}
	if size, err := c.sessionStore().Cache(m); size != 14 || err != nil {
		t.Fatal("wrong host usage", size, err)
	}
	m.Resource.Op = "clear_session_cache"
	if _, err := c.sessionStore().Cache(m); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(previous); !os.IsNotExist(err) {
		t.Fatal("temporary files remain after clearing")
	}
	// An idle pooled process can outlive the cache generation.
	proc, err := c.startChat(engine{}, d, true)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.cancel()
	if string(<-proc.frames) != "ready" {
		t.Fatal("pooled host did not start")
	}
	if _, err := c.sessionStore().Cache(m); err != nil {
		t.Fatal(err)
	}
	proc.in.Close()
	<-proc.done
	if _, err := os.Stat(proc.dir); !os.IsNotExist(err) {
		t.Fatal("cleared work directory retained after host exit")
	}
}

func TestContextStartup(t *testing.T) {
	c, d := piFixture(t)
	d.ContextWindow = 1 << 20
	pid := piRun(t, c, d)
	d.History = []json.RawMessage{json.RawMessage(`{"role":"user","content":"HEAD` + strings.Repeat("字", 400000) + `MIDDLE` + strings.Repeat("图", 400000) + `TAIL"}`)}
	d.Input = json.RawMessage(`{"message":"large-probe"}`)
	if piRun(t, c, d) != pid {
		t.Fatal("large startup bypassed warm Pi")
	}
	aux := d
	aux.History = nil
	aux.Input = json.RawMessage(`{"message":"select"}`)
	aux.Origin = protocol.ContextSelectOrigin
	if piRun(t, c, aux) == pid || piRun(t, c, d) != pid {
		t.Fatal("isolated selection displaced the foreground process")
	}
}
