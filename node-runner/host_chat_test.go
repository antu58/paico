package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func chatHelpFixture(name string) string {
	return "  " + strings.Join(chatRequirements[name].options, "\n  ")
}

func TestHostChatCapabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	isolatedAgentHome(t)
	for name, version := range map[string]string{"codex": "0.180.0", "gemini": "0.75.1", "claude": "2.1.358"} {
		t.Run(name, func(t *testing.T) {
			box := newToolbox(t.TempDir())
			e := managedEngine(name, filepath.Join(box.root, name, "v-1"))
			if e.script != "" {
				t.Setenv("GEMINI_API_KEY", "synthetic")
				writeAgentFixture(t, filepath.Dir(e.script), filepath.Base(e.script), "// fixture", 0600)
			}
			probe := func(help string, fail bool) bool {
				body := `#!/bin/sh
case "$1" in */gemini.js) shift;; esac
case "$*" in
 --version) echo ` + version + `; exit;;
 'login status') echo 'API key configured - ***'; exit;;
 'auth status --json') echo '{"loggedIn":true}'; exit;;
 'exec --help'|--help) echo '` + help + `';;
 *) exit 1;;
esac
`
				if fail {
					body += "exit 1\n"
				}
				writeManagedFixture(t, box, name, body)
				p := box.probe(t.Context(), name, false, nil)
				if !p.Runnable || p.Status != "ready" || p.Version != version {
					t.Fatal("Worker readiness lost", p)
				}
				return p.SupportsChat
			}
			help := chatHelpFixture(name)
			if name == "claude" && probe(strings.Replace(help, "--setting-sources", "", 1), false) {
				t.Fatal("accepted missing --setting-sources")
			}
			if !probe(help, false) || probe(help, true) {
				t.Fatal("valid or failed capability probe misclassified")
			}
			for _, flag := range chatRequirements[name].options {
				missing := strings.Replace(help, flag, flag+"-obsolete", 1) + "\nexample " + flag
				if probe(missing, false) {
					t.Fatal("accepted missing", flag)
				}
			}
		})
	}
}

// Opt in only with freshly installed, isolated managed CLIs. The real adapter
// is exercised against synthetic loopback responses, never a vendor account.
func TestHostChatInstalled(t *testing.T) {
	state := os.Getenv("PAICO_TEST_CHAT_STATE")
	if state == "" {
		t.Skip("requires an isolated managed toolbox and Node 24")
	}
	if !filepath.IsAbs(state) {
		t.Fatal("absolute state_dir required")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PAICO_MANAGED_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	box := newToolbox(state)
	for _, name := range []string{"codex", "claude", "gemini", "pi-agent", "agy"} {
		t.Run(name, func(t *testing.T) {
			e, ok := box.resolve(name)
			if !ok {
				t.Fatal("missing managed CLI")
			}
			version := managedVersion(t.Context(), e)
			chat := e.supportsChat(t.Context(), version)
			t.Logf("version=%s chat=%t", version, chat)
			if version == "" || !chat {
				t.Fatal("unexpected chat admission")
			}
			if name == "agy" { // No vendor login or inference; TestAgyChat exercises the wire.
				return
			}
			if name == "codex" {
				// Only the local login-status contract is under test. Never call
				// the vendor or use this synthetic key for inference.
				writeAgentFixture(t, home, ".codex/auth.json", `{"OPENAI_API_KEY":"synthetic"}`, 0600)
				box.checked[name] = time.Now()
				p := box.probe(t.Context(), name, false, nil)
				if !p.SupportsChat || p.Status != "ready" || !p.Runnable {
					t.Fatal("local onboarding did not admit Codex", p.Status, p.Reason)
				}
				t.Log("local synthetic login: ready, supports_chat=true")
			}
			cmd := exec.CommandContext(t.Context(), "node", "../tests/fixtures/chat/restricted-cli.mjs", name, e.Executable, e.script)
			cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
			out, err := cmd.CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAgyChat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	home := isolatedAgentHome(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	module, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	box := newToolbox(home)
	cache := &agyModelsCache{}
	writeAgentFixture(t, home, ".gemini/antigravity-cli/antigravity-oauth-token", "fixture", 0600)
	body := `#!/bin/sh
case "$1" in
 --version) echo 'agy 1.6.6';; # legacy stream-json
 --help) printf '%s\n' --print --output-format --input-format --model --effort --disable-slash-commands --no-server --mode;;
 models) printf 'gemini-4-neon-low\tNeon Low\ngemini-4-neon-high\tNeon High\n';;
 *)
 case "$*" in *'--model gemini-4-neon-high --effort high'*) ;; *) exit 7;; esac
 read -r line
 case "$line" in *cancel*|*deadline*)
   echo '{"event":"result","result":{"status":"SUCCESS","response":"{\"tool\":\"tasks.list\",\"args\":{}}","num_turns":1}}'
   read -r receipt || exit 8
   echo $$ > "$HOME/agy-pid";;
 esac
 echo '{"event":"step_update","step_update":{"step_type":"CORTEX_STEP_TYPE_RUN_COMMAND","text_delta":"private"}}'
 echo '{"event":"step_update","step_update":{"step_type":"CORTEX_STEP_TYPE_THINKING","text_delta":"private"}}'
 echo '{"event":"step_update","step_update":{"step_type":"TEXT","tool_name":"read","text_delta":"private"}}'
 echo '{"event":"step_update","step_update":{"text_delta":"private"}}'
 echo '{"event":"step_update","step_update":{"step_type":"CORTEX_STEP_TYPE_PLANNER_RESPONSE","text_delta":"首"}}'
 case "$line" in *cancel*|*deadline*) exec /bin/sleep 30;; esac
 echo '{"event":"result","result":{"status":"SUCCESS","response":"首字","num_turns":1,"usage":{"input_tokens":30,"output_tokens":20,"thinking_tokens":15,"cache_read_tokens":70,"total_tokens":65}}}';;
esac
`
	writeManagedFixture(t, box, "agy", body)
	probe := func() protocol.AgentProbeStatus { return box.probe(t.Context(), "agy", false, cache) }
	p := probe()
	if !p.SupportsChat || len(p.Models) != 1 || !p.Models[0].SupportsChat || !p.Models[0].SupportsWorker {
		t.Fatal("missing Agy dual capability", p.Status, p.Reason)
	}
	c := config{UserID: "owner", StateDir: home, HostNode: node, HostModule: module, toolbox: box, agyModels: cache, discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{p}}}
	d := protocol.TurnStartPayload{BotID: "pai", SessionID: "one", TurnEngine: protocol.TurnEngine{Engine: "agy", Provider: "google", Model: "gemini-4-neon", Thinking: "high"}, Origin: "owner_workbench", Input: []byte(`{"message":"hello"}`), AllowedTools: []string{}}
	var frames []string
	var usage protocol.TokenUsage
	got, err := c.runChat(t.Context(), d, "", &usage, func(s string) { frames = append(frames, s) }, nil)
	if err != nil || got != "首字" || strings.Join(frames, "/") != "首/首字" || usage != (protocol.TokenUsage{Input: 100, Cached: 70, Output: 35}) {
		t.Fatalf("chat: %v frames=%v usage=%v", err, frames, usage)
	}
	t.Run("isolated snapshots", func(t *testing.T) {
		input := d
		input.Resources = []json.RawMessage{[]byte(`{"mime_type":"image/png"}`)}
		proc, err := c.startChat(engine{}, input, false)
		if err != nil {
			t.Fatal(err)
		}
		proc.cancel()
		<-proc.done
		if strings.HasPrefix(proc.dir, c.StateDir) {
			t.Fatal("Agy workspace exposes the host state path")
		}
		if _, err := os.Stat(proc.dir); !os.IsNotExist(err) {
			t.Fatal("Agy workspace not released", err)
		}
	})
	d.AllowedTools = []string{"list_tasks"}
	tool := func(call protocol.ToolCallPayload) (protocol.ToolResultPayload, error) {
		if call.Tool != "list_tasks" {
			t.Fatal("unexpected tool", call.Tool)
		}
		return protocol.ToolResultPayload{OK: true}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d.Input = []byte(`{"message":"cancel"}`)
	_, err = c.runChat(ctx, d, "", nil, func(s string) {
		if s == "首" {
			cancel()
		}
	}, tool)
	if err == nil || ctx.Err() != context.Canceled {
		t.Fatalf("cancel: %v %v", err, ctx.Err())
	}
	pid := filepath.Join(home, "agy-pid")
	assertMockExited(t, pid)
	if err := os.Remove(pid); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	d.Input = []byte(`{"message":"deadline"}`)
	_, err = c.runChat(ctx, d, "", nil, func(string) {}, tool)
	if err == nil || ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("deadline: %v %v", err, ctx.Err())
	}
	assertMockExited(t, pid)
	for _, flag := range []string{"--input-format", "--disable-slash-commands"} {
		writeManagedFixture(t, box, "agy", strings.Replace(body, flag+" ", "", 1))
		if p = probe(); p.SupportsChat || !p.Runnable {
			t.Errorf("missing %s must only disable chat", flag)
		}
	}
}

func TestChatPool(t *testing.T) {
	c, d := piFixture(t)
	t.Setenv("PAICO_MANAGED_HOME", c.StateDir)
	t.Setenv("PAICO_CHAT_IDLE_TTL", "2s")
	t.Setenv("PAICO_PI_IDLE_TTL", "1h")
	pi := piRun(t, c, d)
	writeManagedFixture(t, c.toolbox, "agy", "#!"+c.HostNode+"\n"+`
const fs=require('fs'), arg=process.argv[2];
if(arg==='--version')console.log('agy 1.6.7');
else if(arg==='--help')console.log('--input-format\n--output-format\n--model\n--effort\n--no-server\n--disable-slash-commands');
else if(arg==='acp'){
 const send=x=>console.log(JSON.stringify(x));
 const child=require('child_process').spawn('/bin/sleep',['30'],{detached:true,stdio:'ignore'});
 fs.writeFileSync(process.env.HOME+'/'+process.pid,String(child.pid));
 let n=0,session,cwd;
 require('readline').createInterface({input:process.stdin}).on('line',line=>{
  const {id,method,params}=JSON.parse(line);
  const respond=result=>send({id,result});
  if(method==='initialize')return respond({protocolVersion:1});
  if(method==='session/new'&&!session){
   if(cwd&&cwd!==params.cwd||fs.readdirSync(params.cwd).length)process.exit(4);
   cwd=params.cwd;
   fs.writeFileSync(cwd+'/marker','prior');
   return respond({sessionId:session='s'+(++n)});
  }
  if(!session||session!==params.sessionId)process.exit(2);
  if(method==='session/close'){session=null;return respond({})}
  if(method!=='session/prompt')process.exit(3);
  if(line.includes('denied'))return send({id,error:{code:-32000,message:'Authentication required'}});
  const emit=(sessionId,sessionUpdate,text)=>send({method:'session/update',params:{sessionId,update:{sessionUpdate,content:{type:'text',text}}}});
  emit('s0','agent_message_chunk','stale');
  emit(session,'agent_thought_chunk','private');
  emit(session,'agent_message_chunk',String(process.pid));
  if(!line.includes('stall'))respond({stopReason:'end_turn'});
 });
}else process.exit(4);`)
	p := (*c.discovery.probes)[0]
	p.Engine, p.Version = "agy", "1.6.7"
	*c.discovery.probes = append(*c.discovery.probes, p)
	a := d
	a.Engine, a.SessionID = "agy", "other"
	pid := piRun(t, c, a)
	if piRun(t, c, a) != pid || piRun(t, c, d) != pi {
		t.Fatal("two engines should stay hot")
	}
	assertGone := func(pid string) {
		t.Helper()
		assertMockExited(t, filepath.Join(c.StateDir, pid))
		if exec.Command("kill", "-0", pid).Run() == nil {
			t.Fatal("CLI survived")
		}
	}
	writeAgentFixture(t, c.StateDir, ".gemini/settings.json", "{}", 0600)
	next := piRun(t, c, a)
	if next == pid {
		t.Fatal("settings change reused old CLI")
	}
	assertGone(pid)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	a.Input = []byte(`{"message":"stall"}`)
	if _, err := c.runChat(ctx, a, "", nil, func(s string) {
		if s == next {
			cancel()
		}
	}, nil); err == nil || ctx.Err() != context.Canceled {
		t.Fatal("missed cancellation", err)
	}
	assertGone(next)
	a.Input = d.Input
	pid = piRun(t, c, a)
	a.Input = []byte(`{"message":"denied"}`)
	if _, err := c.runChat(t.Context(), a, "", nil, func(string) { t.Error("streamed failed request") }, nil); err == nil {
		t.Fatal("missing auth error")
	} else if f, ok := err.(host.RuntimeFailure); !ok || f.Code != "CLI_AUTH_REQUIRED" {
		t.Fatal("auth failure misclassified", err)
	}
	assertGone(pid)
	a.Input = d.Input
	t.Setenv("PAICO_CHAT_IDLE_TTL", "150ms")
	pid = piRun(t, c, a)
	until := time.Now().Add(3 * time.Second)
	for exec.Command("kill", "-0", pid).Run() == nil && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	assertGone(pid)
}

// Shared by the local probe and the Core → host → device integration.
func codexChatScript(node string) string {
	return `exec "` + node + `" -e '
const send=x=>console.log(JSON.stringify(x));
let threadId,first=process.argv[1];
require("readline").createInterface({input:process.stdin}).on("line",line=>{
 const {id,method,params}=JSON.parse(line);
 const reply=result=>send({id,result});
 if(method==="initialize")return reply({});
 if(method==="initialized")return;
 if(method==="thread/start"&&params.ephemeral&&!threadId)
   return reply({thread:{id:threadId="t"+id,ephemeral:true}});
 if(!threadId||params.threadId!==threadId)process.exit(2);
 if(method==="thread/unsubscribe"){threadId=null;return reply({status:"unsubscribed"})}
 if(method!=="turn/start")process.exit(3);
 reply({turn:{id:"r"}});
 const item={type:"agentMessage",id:"a",text:first||"done"};
 send({method:"item/completed",params:{threadId,turnId:"r",item}});
 send({method:"turn/completed",params:{threadId,turn:{id:"r",status:"completed"}}});
 if(first)first="accepted by Core";
});' "$answer"`
}

func TestCodexChatProbeCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	module, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	home := isolatedAgentHome(t)
	b := newToolbox(home)
	t.Cleanup(func() { b.chat.invalidate("", "") })
	file := filepath.Join(home, "calls")
	body := `#!/bin/sh
record() { echo "$1" >> "` + file + `"; }
case "$1" in
 --version) record version; echo 0.180.0;;
 login)
  record login
  if test -f "` + home + `/signed-out"; then echo 'Not logged in'; exit 1; fi
  echo 'Logged in using ChatGPT';;
 app-server)
  if test "$2" = --help; then
    record permission
    test -f "` + home + `/no-approval" || echo '--listen stdio://'
    exit
  fi
  record chat
  ` + codexChatScript(node) + ` ;;
 exec)
  test "$2" = --help || exit 1
  record help; echo '` + chatHelpFixture("codex") + `';;
 *) exit 1;;
esac
`
	writeManagedFixture(t, b, "codex", body)
	ctx := t.Context()
	count := func(name string) int {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), name+"\n")
	}
	staticProbes := func() int { return count("version") + count("help") }
	p := b.probe(ctx, "codex", false, nil)
	if !p.SupportsChat || len(p.Permissions) == 0 || staticProbes() != 2 {
		t.Fatal("cold probe did not establish all capabilities", p.Status, p.Reason, staticProbes())
	}
	c := config{UserID: "owner", StateDir: home, HostNode: node, HostModule: module, toolbox: b, discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{p}}}
	d := protocol.TurnStartPayload{BotID: "pai", SessionID: "one", TurnEngine: protocol.TurnEngine{Engine: "codex"}, Origin: "owner_workbench", MemoryMode: "read_write", Input: []byte(`{"message":"hello"}`), AllowedTools: []string{}}
	for range 2 {
		got, err := c.runChat(ctx, d, "", nil, func(string) {}, nil)
		if err != nil || got != "done" {
			t.Fatalf("chat failed: %v, %q", err, got)
		}
	}
	t.Logf("cold static calls 2, two warm turns %d, actual runs %d", staticProbes()-2, count("chat"))
	if staticProbes() != 2 || count("chat") != 1 {
		t.Error("restarted or re-probed unchanged app-server")
	}
	writeAgentFixture(t, home, "no-approval", "", 0600)
	next := b.probe(ctx, "codex", false, nil)
	if !next.SupportsChat || len(next.Permissions) > 0 || count("permission") != 2 {
		t.Fatal("permission reused")
	}
	writeAgentFixture(t, home, "signed-out", "", 0600)
	signedOut := b.probe(ctx, "codex", false, nil)
	if signedOut.Available || signedOut.SupportsChat || count("login") != 3 {
		t.Fatal("login reused")
	}
	if staticProbes() != 2 {
		t.Error("periodic scan repeated static tests")
	}
	c.discovery.probes = &[]protocol.AgentProbeStatus{signedOut}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("admitted after logout")
	}
	if err := os.Remove(filepath.Join(home, "signed-out")); err != nil {
		t.Fatal(err)
	}
	c.discovery.probes = &[]protocol.AgentProbeStatus{b.probe(ctx, "codex", false, nil)}
	// A new slot, even with identical content, must establish its own proof.
	before := staticProbes()
	exe := managedEngine("codex", filepath.Join(b.root, "codex", "v-2")).Executable
	writeAgentFixture(t, filepath.Dir(exe), filepath.Base(exe), body, 0700)
	writeAgentFixture(t, b.root, "codex/current", "v-2\nv-1", 0600)
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err != nil || staticProbes() != before+2 {
		t.Fatal("slot change did not invalidate proof", err)
	}
	if err := os.Chmod(exe, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("permission loss ignored")
	}
	writeAgentFixture(t, filepath.Dir(exe), "replacement", strings.Replace(body, "0.180.0", "0.178.0", 1), 0700)
	if err := os.Rename(filepath.Join(filepath.Dir(exe), "replacement"), exe); err != nil {
		t.Fatal(err)
	}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("replaced executable reused prior capabilities")
	}
}
