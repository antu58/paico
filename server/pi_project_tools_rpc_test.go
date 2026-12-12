package main

// Optional real Pi RPC smoke test. A dedicated runtime container executes the
// extension against the same application and isolated database as the HTTP turn.
import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func TestPiProjectToolsRPC(t *testing.T) {
	image, dsn := os.Getenv("SKIFF_TEST_PI_IMAGE"), os.Getenv("SKIFF_TEST_DATABASE_URL")
	if image == "" || dsn == "" {
		t.Skip("set SKIFF_TEST_PI_IMAGE and isolated PostgreSQL URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "pi_project_" + id()
	execSQL := func(s string) { _, err := admin.Exec(s); must(err) }
	execSQL("CREATE SCHEMA " + schema)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	must(migrate(db))
	avatars := newAvatarStore()
	avatars.catalog = testAvatarCatalog(t)
	root := t.TempDir()
	secret := id() + id()
	a := &app{db: db, root: root, runtimeSecret: secret, avatars: avatars, calls: map[string]callContext{}, nodes: map[string]*nodeConn{}, gatewayIP: "192.0.2.1", issuer: "https://identity.test"}
	connectTestResource(t, a)
	p := actor{UserID: a.initUser(ctx, "rpc-owner"), Subject: "rpc-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", p.UserID).Scan(&bot))
	callback := httptest.NewUnstartedServer(a.handler())
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	must(err)
	callback.Listener.Close()
	callback.Listener = listener
	callback.Start()
	defer callback.Close()
	providerListener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	providerPort := providerListener.Addr().(*net.TCPAddr).Port
	must(providerListener.Close())
	origin := fmt.Sprintf("http://127.0.0.1:%d/v1", providerPort)
	model := filepath.Join(t.TempDir(), "models.json")
	must(os.WriteFile(model, []byte(fmt.Sprintf(`{"providers":{"skiff-fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture-only","models":[{"id":"skiff-test","name":"Fixture","reasoning":false,"input":["text"],"contextWindow":32000,"maxTokens":4096}]}}}`, origin)), 0600))
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("PI_MODELS_FILE", model)
	t.Setenv("PI_DEFAULT_MODEL", "skiff-fixture/skiff-test")
	startTestResource(t, a)
	a.resource.executorURL = strings.Replace(a.resource.url, "127.0.0.1", "host.docker.internal", 1)
	name := "skiff-item148-rpc-" + id()[:8]
	// Use the real runtime's CLI process-group and Linux sandbox path with a
	// deterministic external executable. No vendor login or network is needed.
	agents := t.TempDir()
	must(os.MkdirAll(filepath.Join(agents, "bin"), 0700))
	must(os.MkdirAll(filepath.Join(agents, "home"), 0700))
	must(os.WriteFile(filepath.Join(agents, "bin", "agy"), []byte(`#!/usr/bin/env node
const fs=require("node:fs"),path=require("node:path");
const emit=e=>console.log(JSON.stringify(e));
const prompt=process.argv.at(-1),ref="queue-fixture-external";
emit({event:"init",conversation_id:ref});
if(prompt.endsWith("external stop fixture")){
  emit({event:"step_update",step_update:{step_index:1,step_type:"CORTEX_STEP_TYPE_NOTIFY_USER",text_delta:"外部部分回复"}});
  process.on("SIGTERM",()=>{});setInterval(()=>{},1000);
}else{
  const dir=path.join(process.env.HOME,".gemini","antigravity-cli","sessions");
  fs.mkdirSync(dir,{recursive:true});fs.writeFileSync(path.join(dir,"session.jsonl"),"fixture history");
  const result=prompt.endsWith("RPC handoff to Agy")?(prompt.includes("历史上下文结束")&&prompt.includes("Pi native continuation verified")?"Agy handoff verified":"Agy handoff missing"):"外部后续完成";
  emit({event:"result",result:{status:"SUCCESS",conversation_id:ref,response:result}});
}
`), 0700))
	docker := func(args ...string) string {
		t.Helper()
		b, err := osexec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s failed: %v", args[0], err)
		}
		return strings.TrimSpace(string(b))
	}
	defer osexec.Command("docker", "rm", "-f", name).Run()
	docker("run", "--rm", "-d", "--name", name, "--user", "0:0", "-p", "127.0.0.1::8090", "-v", root+":/data/bot-workspaces", "-v", agents+":/data/cloud-agents", "-e", "CLOUD_AGENTS_DIR=/data/cloud-agents", "-e", "BOT_WORKSPACES_DIR=/data/bot-workspaces", "-e", "BOT_RUNTIME_SECRET="+secret, "-e", "SKIFF_CALLBACK_URL=http://host.docker.internal:"+strings.Split(listener.Addr().String(), ":")[1], image)
	a.runtimeURL = "http://" + docker("port", name, "8090")
	defer func() {
		if t.Failed() {
			logs, _ := osexec.Command("docker", "logs", name).CombinedOutput()
			t.Logf("fixture runtime logs: %s", logs)
		}
	}()
	// Docker publishes the port before Node begins listening. Wait for the
	// real runtime health endpoint instead of racing the first model call.
	for deadline := time.Now().Add(15 * time.Second); ; {
		health, err := (&http.Client{Timeout: time.Second}).Get(a.runtimeURL + "/healthz")
		if err == nil {
			health.Body.Close()
			if health.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("Pi runtime did not become ready")
		}
		time.Sleep(100 * time.Millisecond)
	}
	fixture, err := os.ReadFile("../deploy/local/pi-provider-fixture.mjs")
	must(err)
	proc := osexec.CommandContext(ctx, "node", "--input-type=module", "-")
	// The upstream runs beside the resource service. The marker lets the
	// test send a foreground turn while scheduled inference is in flight.
	provider := strings.Replace(string(fixture), `const prompt=content(lastUser?.content);`, `const prompt=content(lastUser?.content);
  if(prompt==="RPC delayed schedule"){console.log("SCHEDULE_WAIT");await new Promise(resolve=>setTimeout(resolve,2500));}`, 1)
	provider = strings.Replace(provider, `if(last?.role==="tool") {`, `if(prompt==="RPC foreground stop"){
    send(chunk({content:"真实部分回复"}));
    await new Promise(resolve=>res.once("close",resolve));
    console.log("STOP_CLOSED");return;
  }else if(prompt.startsWith("整理本派派个人记忆。")){
    const names=(body.tools||[]).map(t=>t.function.name).sort();
    const expected=["memory",...(prompt.includes("update_session_title")?["update_session_title"]:[])].map(s=>"mcp__skiff__"+s).sort();
    if(JSON.stringify(names)!==JSON.stringify(expected)){send(chunk({content:"incorrect tools"}));send(chunk({},"stop"));}
    else if(last?.role==="tool"){send(chunk({content:"整理完成"}));send(chunk({},"stop"));}
    else{
      let action="remember",args={fact:"整理测试约定"};
      if(prompt.includes("本批次主动保存要点")){
        if(prompt.includes("忘记周报偏好及weekly主题")){action="forget";args={fact:"周报列出决策",topic:"weekly",delete_topic:true};}
        else if(prompt.includes("把周报偏好更正为周报列出决策")){action="forget";args={fact:"周报优先写结论 (详见 memory/weekly.md)",replacement:"周报列出决策"};}
        else if(prompt.includes("周报优先写结论，先总结交付，再列需要的决策")){args={fact:"周报优先写结论",topic:"weekly",detail:"先总结交付，再列需要的决策"};}
        else if(prompt.includes("RPC 跨工程路径约定")){const fact="RPC 跨工程路径约定 /Users/alice/work ~/demo D:\\Projects\\demo /api/v1/tasks api_key 读环境变量";args={fact,topic:"engineering",detail:fact};}
      }
      send(chunk({tool_calls:[{index:0,id:"upkeep_fact",type:"function",function:{name:"mcp__skiff__memory",arguments:JSON.stringify({action,...args})}}]}));send(chunk({},"tool_calls"));
    }
  }else if(prompt.includes("RPC memory notice probe")){
    send(chunk({content:prompt.split("SKIFF_TEST_TOOL")[0]||"fresh memory"}));send(chunk({},"stop"));
  }else if(prompt==="RPC updated scheduled task"){
    const writes={skills:["create","mount"],pais:["update_self"],projects:["update"],devices:["disable_agent"],sessions:["rename"],schedules:["create"]};
    const permitted=(body.tools||[]).some(({function:f})=>writes[f.name.replace("mcp__skiff__","")]?.some(a=>f.parameters.properties.action.enum.includes(a)));
    send(chunk({content:permitted?"scheduled writes unexpectedly exposed":"fixture worker completed"}));send(chunk({},"stop"));
  }else if(prompt.startsWith("协作来信")&&prompt.includes("WORKSPACE_OWNER_SKILL_CHECK")){
    const actions=name=>(body.tools||[]).find(t=>t.function.name==="mcp__skiff__"+name)?.function.parameters.properties.action.enum||[];
    const visible=actions("skills").includes("mount")&&actions("skills").includes("unmount")&&actions("collaborations").includes("reply")&&
      ![["pais","update_self"],["skills","update"],["skills","delete"],["devices","rename"],["projects","update"],["schedules","create"]].some(([n,a])=>actions(n).includes(a));
    if(!visible){send(chunk({content:"incorrect workspace scope"}));send(chunk({},"stop"));}
    else if(last?.role==="tool"){send(chunk({content:content(last.content)}));send(chunk({},"stop"));}
    else{const skill_id=prompt.match(/WORKSPACE_OWNER_SKILL_CHECK ([a-f0-9]{32})/)[1];
      send(chunk({tool_calls:[{index:0,id:"mounted_fixture",type:"function",function:{name:"mcp__skiff__skills",arguments:JSON.stringify({action:"mount",skill_id})}}]}));send(chunk({},"tool_calls"));}
  }else if(prompt.endsWith("RPC handoff to Pi")){
    const ok=prompt.includes("历史上下文结束")&&prompt.includes("外部后续完成")&&messages.filter(m=>m.role==="user").length===1;
    send(chunk({content:ok?"Pi handoff verified":"Pi handoff missing or stale native history"}));send(chunk({},"stop"));
  }else if(prompt==="RPC continue Pi"){
    const prior=messages.filter(m=>m.role==="user"&&content(m.content).includes("历史上下文结束")).length;
    send(chunk({content:prior===1?"Pi native continuation verified":"Pi history repeated or absent"}));send(chunk({},"stop"));
  }else if(prompt.endsWith("RPC switch back to Pi")){
    const ok=prompt.includes("历史上下文结束")&&prompt.includes("Agy handoff verified")&&messages.filter(m=>m.role==="user").length===1;
    send(chunk({content:ok?"Pi new generation verified":"Pi stale generation"}));send(chunk({},"stop"));
  }else if(prompt.includes("fixture_hot_catalog")){
    const expected=body.model==="hot-first"?"Bearer fixture-hot-key-1":"Bearer fixture-hot-key-2";
    const answer=body.model+":"+(req.headers.authorization===expected?"valid":"invalid");
    send(chunk({content:answer}));send(chunk({},"stop"));
  }else if(prompt.includes("Project discovery fixture") && !(last?.role==="tool" && content(last.content).includes("proposal_id"))){
    const lookup=last?.role!=="tool";
    const name="projects";
    const args=lookup?{action:"list",code:"P-002"}:{action:"propose_relation",relation_action:"link_existing",code:"P-002",relation_description:"测试",context_note:"开发机：/work/rpc（工程代码）",remember_skipped_location:true};
    const match=body.tools?.find(t=>t.function?.name==="mcp__skiff__"+name);
    if(!prompt.includes("/work/rpc")||!lookup&&!content(last.content).includes("/work/previous")){send(chunk({content:"Missing location evidence"}));send(chunk({},"stop"));}
    else if(!match){send(chunk({content:"missing: "+name}));send(chunk({},"stop"));}
    else{send(chunk({tool_calls:[{index:0,id:"discovery_"+name,type:"function",function:{name:match.function.name,arguments:JSON.stringify(args)}}]}));send(chunk({},"tool_calls"));}
  }else if(last?.role==="tool") {`, 1)
	provider = `import { projectTaskResponse } from "./testdata/project-active-task-model.mjs";` + "\n" + provider
	provider = strings.Replace(provider, `if(prompt==="RPC foreground stop")`, `const taskResponse=projectTaskResponse({prompt,last,body,messages,content});
  if(taskResponse){send(chunk(taskResponse[0]));send(chunk({},taskResponse[1]));}
  else if(prompt==="RPC foreground stop")`, 1)
	proc.Stdin = strings.NewReader(strings.Replace(provider, "server.listen(19891,", fmt.Sprintf("server.listen(%d,", providerPort), 1))
	stdout, err := proc.StdoutPipe()
	must(err)
	must(proc.Start())
	defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
	scan := bufio.NewScanner(stdout)
	if !scan.Scan() || !strings.HasPrefix(scan.Text(), "READY ") {
		t.Fatal("fixture readiness failed")
	}
	var session string
	var lastCard *questionCard
	call := func(tool string, args map[string]any) string {
		t.Helper()
		params, err := json.Marshal(map[string]any{"name": tool, "args": args})
		must(err)
		payload, err := json.Marshal(map[string]any{"message": "SKIFF_TEST_TOOL " + string(params), "session_id": session})
		must(err)
		r := httptest.NewRequest("POST", "/", strings.NewReader(string(payload))).WithContext(context.WithValue(ctx, contextKey{}, p))
		r.SetPathValue("id", bot)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.plainChat)).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s status %d: %s", tool, w.Code, w.Body.String())
		}
		var reply struct {
			Text    string        `json:"text"`
			Session string        `json:"session_id"`
			Card    *questionCard `json:"question_card"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &reply))
		session = reply.Session
		lastCard = reply.Card
		t.Logf("%s: %s", tool, reply.Text)
		return reply.Text
	}
	if s := call("pais", map[string]any{"action": "update_self", "name": "RPC 成员", "summary": "RPC 简介", "persona": "RPC 后台人设"}); !strings.Contains(s, "HTTP 200") {
		t.Fatal(s)
	}
	if s := call("projects", map[string]any{"action": "create", "name": "RPC 项目", "description": "初始描述", "context_note": "# 初始共享档案\n目录 /docs", "relation_description": "研发"}); !strings.Contains(s, "P-001") {
		t.Fatal(s)
	}
	if s := call("projects", map[string]any{"action": "list", "code": "P-001"}); !strings.Contains(s, "RPC 项目") {
		t.Fatal(s)
	}
	if s := call("projects", map[string]any{"action": "update", "code": "P-001", "name": "RPC 新名称", "description": "最新描述", "context_note": "# 新档案\n测试地址 https://example.test", "relation_description": "部署"}); !strings.Contains(s, "P-001") || !strings.Contains(s, "RPC 新名称") {
		t.Fatal(s)
	}
	if s := call("projects", map[string]any{"action": "list", "code": "P-001"}); !strings.Contains(s, "example.test") || !strings.Contains(s, "部署") {
		t.Fatal(s)
	}
	// The real Pi MCP must expose the owner-only search and return its
	// actual structured result from the same persisted database.
	if s := call("search_workspace", map[string]any{"query": "新档案", "scope": "projects", "limit": 3}); !strings.Contains(s, "HTTP 200") || !strings.Contains(s, "P-001") || !strings.Contains(s, "context_note") {
		t.Fatal(s)
	}
	original := session
	session = ""
	probe := func() string {
		return call("memory", map[string]any{"action": "list_topics", "probe": "RPC memory notice probe"})
	}
	if got := probe(); got != "fresh memory" {
		t.Fatalf("new session notice: %s", got)
	}
	other := session
	session = original
	stopMemorySaves := a.startMemorySaves(ctx)
	defer stopMemorySaves()
	// The genuine Pi foreground extension exposes only the lightweight save,
	// while the independent background turn can use the direct editors.
	for _, tool := range []string{"remember_fact", "forget_fact"} {
		if got := call(tool, map[string]any{"fact": "周报优先写结论"}); got != "tool missing: "+tool {
			t.Fatalf("foreground write tool exposed: %s", got)
		}
	}
	save := func(note, action string, count int) {
		t.Helper()
		if got := call("memory", map[string]any{"action": "save", "note": note, "save_action": action, "topic": "weekly"}); !strings.Contains(got, "HTTP 200") || !strings.Contains(got, "queued") || !strings.Contains(got, "async") {
			t.Fatal(got)
		}
		queueEventually(t, func() bool {
			var n int
			must(db.QueryRowContext(ctx, "SELECT count(*) FROM bot_memory_events WHERE user_id=$1 AND bot_id=$2 AND source_session_id=$3 AND action='upkeep'", p.UserID, bot, original).Scan(&n))
			return n == count && !exists(ctx, db, "SELECT 1 FROM bot_memory_upkeep_leases WHERE user_id=$1 AND bot_id=$2", p.UserID, bot)
		})
	}
	save("周报优先写结论，先总结交付，再列需要的决策", "remember", 1)
	if got := call("memory", map[string]any{"action": "list_topics"}); !strings.Contains(got, "weekly") {
		t.Fatal(got)
	}
	if got := call("memory", map[string]any{"action": "read_topic", "topic": "memory/weekly.md"}); !strings.Contains(got, "先总结交付") {
		t.Fatal(got)
	}
	save("把周报偏好更正为周报列出决策", "update", 2)
	save("忘记周报偏好及weekly主题", "forget", 3)
	const engineering = `RPC 跨工程路径约定 /Users/alice/work ~/demo D:\Projects\demo /api/v1/tasks api_key 读环境变量`
	save(engineering, "remember", 4)
	if got := memoryContents(t, filepath.Join(root, p.UserID, "bots", bot, "MEMORY.md")); !strings.Contains(got, engineering) {
		t.Fatal("real Pi save_memory did not preserve engineering memory")
	}
	if got := call("memory", map[string]any{"action": "read_topic", "topic": "engineering"}); !strings.Contains(got, "/Users/alice/work") || !strings.Contains(got, "/api/v1/tasks") || !strings.Contains(got, "api_key 读环境变量") {
		t.Fatal("real Pi read_memory_topic lost engineering text", got)
	}
	if got := probe(); got != "fresh memory" {
		t.Fatalf("source received its own notice: %s", got)
	}
	session = other
	if got := probe(); !strings.Contains(got, "更新主题 memory/weekly.md") || !strings.Contains(got, "更正：") || !strings.Contains(got, "遗忘：") || !strings.Contains(got, "/Users/alice/work") || !strings.Contains(got, "/api/v1/tasks") {
		t.Fatal(got)
	}
	if got := probe(); got != "fresh memory" {
		t.Fatalf("repeated notice: %s", got)
	}
	session = ""
	if got := probe(); got != "fresh memory" {
		t.Fatalf("new session received history: %s", got)
	}
	session = original
	a.upkeepMember(ctx, memoryUpkeepConfig(), p.UserID, bot)
	if got := probe(); !strings.Contains(got, "整理测试约定") {
		t.Fatalf("real Pi upkeep did not write a fact: %s", got)
	}
	profilePatch := httptest.NewRequest("PATCH", "/", strings.NewReader(`{"name":"RPC 主人新名称","summary":"RPC 主人更新简介"}`)).WithContext(context.WithValue(ctx, contextKey{}, p))
	profilePatch.SetPathValue("id", bot)
	profileResponse := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") })).ServeHTTP(profileResponse, profilePatch)
	if profileResponse.Code != 200 {
		t.Fatal(profileResponse.Body.String())
	}
	if got := probe(); !strings.Contains(got, "RPC 主人新名称") || !strings.Contains(got, "RPC 主人更新简介") {
		t.Fatalf("profile notice missing: %s", got)
	}
	if got := probe(); got != "fresh memory" {
		t.Fatalf("repeated profile notice: %s", got)
	}
	answer := func(choice string) {
		t.Helper()
		if lastCard == nil || lastCard.Relation == nil {
			t.Fatal("missing persisted confirmation card")
		}
		payload, err := json.Marshal(map[string]string{"proposal_id": lastCard.Relation.ProposalID, "choice": choice})
		must(err)
		r := httptest.NewRequest("POST", "/", strings.NewReader(string(payload))).WithContext(context.WithValue(ctx, contextKey{}, p))
		r.SetPathValue("id", session)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(a.answerProjectRelation)).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", choice, w.Code, w.Body.String())
		}
		t.Logf("%s: %s", choice, w.Body.String())
	}
	call("projects", map[string]any{"action": "propose_relation", "relation_action": "link_existing", "code": "P-001", "relation_description": "研发与部署"})
	answer("link_existing")
	call("projects", map[string]any{"action": "propose_relation", "relation_action": "link_existing", "code": "P-001", "name": "第二项目", "relation_description": "测试", "context_note": "# 共享说明\n原电脑： /work/previous（设计）"})
	answer("create_and_link")
	call("projects", map[string]any{"action": "propose_relation", "relation_action": "unlink", "code": "P-002"})
	answer("unlink")
	memory, err := os.ReadFile(filepath.Join(root, p.UserID, "bots", bot, "MEMORY.md"))
	must(err)
	if strings.Count(string(memory), "- [P-001]") != 1 || !strings.Contains(string(memory), "最新描述") || !strings.Contains(string(memory), "研发与部署") || !strings.Contains(string(memory), "[P-002] 已不再参与") {
		t.Fatal(string(memory))
	}
	soul, err := os.ReadFile(filepath.Join(root, p.UserID, "bots", bot, "SOUL.md"))
	must(err)
	if !strings.Contains(string(soul), "RPC 后台人设") {
		t.Fatal(string(soul))
	}
	if s := call("schedules", map[string]any{"action": "create", "schedule_kind": "interval", "interval_seconds": 43200, "content": "RPC scheduled task"}); !strings.Contains(s, "HTTP 201") {
		t.Fatal(s)
	}
	var schedule scheduledTask
	must(json.Unmarshal(one(ctx, db, scheduleSelect, p.UserID), &schedule))
	if schedule.SessionID == nil || *schedule.SessionID != session {
		t.Fatal("same-Pai schedule did not bind issuing conversation", schedule)
	}
	if s := call("schedules", map[string]any{"action": "list"}); !strings.Contains(s, schedule.ID) {
		t.Fatal(s)
	}
	if s := call("schedules", map[string]any{"action": "update", "schedule_id": schedule.ID, "content": "RPC updated scheduled task"}); !strings.Contains(s, "HTTP 200") {
		t.Fatal(s)
	}
	d := a.scheduler()
	var dedicated string
	for range 2 {
		tx(ctx, db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.requestScheduleRun(ctx, t, p.UserID, schedule.ID, false)
		})
		job := d.claim(ctx, scheduleCandidate{UserID: p.UserID, ID: schedule.ID}, true)
		if job == nil {
			t.Fatal("schedule not claimed")
		}
		d.runJob(ctx, *job)
		current := scheduleFor(ctx, db, p.UserID, schedule.ID)
		if current.LastRunStatus != "succeeded" || current.SessionID == nil {
			t.Fatalf("real scheduled Pi turn failed: %+v", current)
		}
		if dedicated != "" && dedicated != *current.SessionID {
			t.Fatal("real scheduled Pi turn did not reuse its session")
		}
		dedicated = *current.SessionID
	}
	if !exists(ctx, db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='fixture worker completed' GROUP BY session_id HAVING count(*)=2`, dedicated) {
		t.Fatal("scheduled Pi replies not persisted")
	}
	entries, err := os.ReadDir(filepath.Join(a.chatRuntimePath(p, bot, dedicated), "sessions"))
	must(err)
	if len(entries) != 1 {
		t.Fatalf("scheduled Pi transcript not reused: %+v", entries)
	}
	if s := call("schedules", map[string]any{"action": "update", "schedule_id": schedule.ID, "content": "RPC delayed schedule"}); !strings.Contains(s, "HTTP 200") {
		t.Fatal(s)
	}
	tx(ctx, db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.requestScheduleRun(ctx, t, p.UserID, schedule.ID, false)
	})
	job := d.claim(ctx, scheduleCandidate{UserID: p.UserID, ID: schedule.ID}, true)
	if job == nil {
		t.Fatal("delayed schedule not claimed")
	}
	ran := make(chan struct{})
	go func() { defer close(ran); d.runJob(ctx, *job) }()
	if !scan.Scan() || scan.Text() != "SCHEDULE_WAIT" {
		t.Fatal("scheduled fixture did not start")
	}
	// The bound conversation is intentionally busy. Another conversation
	// must still remain independent of background inference.
	boundSession := session
	session = ""
	if s := call("schedules", map[string]any{"action": "list"}); !strings.Contains(s, schedule.ID) {
		t.Fatal(s)
	}
	session = boundSession
	select {
	case <-ran:
		t.Fatal("foreground chat waited for background inference")
	default:
	}
	<-ran
	if s := scheduleFor(ctx, db, p.UserID, schedule.ID); s.LastRunStatus != "succeeded" {
		t.Fatalf("delayed scheduled turn: %+v", s)
	}
	if s := call("schedules", map[string]any{"action": "delete", "schedule_id": schedule.ID}); !strings.Contains(s, "HTTP 200") {
		t.Fatal(s)
	}
	// Exercise the real Pi extension and reference snapshots against the
	// platform catalogue, then rotate the model and credential on the same RPC
	// conversation. No production model/provider is used.
	a.initRecommendedSkills(ctx)
	if s := call("skills", map[string]any{"action": "list_recommended", "query": "okf-consume"}); !strings.Contains(s, "okf-consume") || !strings.Contains(s, "HTTP 200") {
		t.Fatal(s)
	}
	if s := call("skills", map[string]any{"action": "install_recommended", "slug": "okf-consume", "mount_self": true}); !strings.Contains(s, "HTTP 201") {
		t.Fatal(s)
	}
	var copied string
	must(db.QueryRow("SELECT skill_id FROM skill_versions WHERE user_id=$1 AND source_ref='recommended:okf-consume'", p.UserID).Scan(&copied))
	if s := call("skills", map[string]any{"action": "list_mounted"}); !strings.Contains(s, copied) || strings.Contains(s, "project-bootstrap") {
		t.Fatal(s)
	}
	refPath := filepath.Join(a.chatRuntimePath(p, bot, session), "skill-cache", copied, "1", "references", "trust.md")
	if b, err := os.ReadFile(refPath); err != nil || len(b) == 0 {
		t.Fatal("runtime reference missing", err)
	}
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("k", 32))
	// Exercise the native MCP bridge and both persisted deliveries with the
	// real Pi runtime and the local provider fixture.
	recipient := id()
	exec(ctx, db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'RPC reviewer','fixture','fixture.webp')", p.UserID, recipient)
	a.ensureBotFiles(p.UserID, recipient, "RPC reviewer", "", "")
	if got := call("skills", map[string]any{"action": "create", "name": "RPC custom", "content": "initial RPC skill"}); !strings.Contains(got, "HTTP 201") {
		t.Fatal(got)
	}
	var custom string
	must(db.QueryRow("SELECT id FROM skills WHERE user_id=$1 AND name='RPC custom'", p.UserID).Scan(&custom))
	if got := call("collaborations", map[string]any{"action": "send", "to_bot_id": recipient, "kind": "ask", "title": "Review the plan", "body": "WORKSPACE_OWNER_SKILL_CHECK " + custom}); !strings.Contains(got, "HTTP 202") {
		t.Fatal("real Pi dispatch", got)
	}
	dispatcher := a.collaborationDispatcher()
	for _, kind := range []string{"request", "receipt"} {
		job := dispatcher.claim(ctx)
		if job == nil || job.Kind != kind || (kind == "receipt" && job.Session != session) {
			t.Fatalf("unexpected Pi delivery %s: %+v", kind, job)
		}
		dispatcher.runJob(ctx, job)
	}
	if !exists(ctx, db, "SELECT 1 FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", p.UserID, recipient, custom) {
		t.Fatal("real Pi owner-derived collaboration did not mount its own skill")
	}
	if got := call("skills", map[string]any{"action": "update", "skill_id": custom, "content": "shared RPC edit"}); !strings.Contains(got, "HTTP 202") {
		t.Fatal(got)
	}
	var proposal string
	must(db.QueryRow("SELECT workspace_action_state->>'proposal_id' FROM bot_sessions WHERE id=$1", session).Scan(&proposal))
	confirmReq := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"worker_id": proposal, "question_id": proposal, "option_id": "confirm"})))).WithContext(context.WithValue(ctx, contextKey{}, p))
	confirmReq.SetPathValue("id", session)
	confirmRes := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(a.answerWorkerDecision)).ServeHTTP(confirmRes, confirmReq)
	if confirmRes.Code != 200 || !exists(ctx, db, "SELECT 1 FROM skill_versions WHERE skill_id=$1 AND version=2 AND content='shared RPC edit'", custom) {
		t.Fatalf("real Pi confirmation: %d %s", confirmRes.Code, confirmRes.Body.String())
	}
	if got := call("collaborations", map[string]any{"action": "list", "direction": "sent"}); !strings.Contains(got, "completed") {
		t.Fatal(got)
	}
	workerID := id()
	exec(ctx, db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status,session_id)
		VALUES($1,$2,$3,$4,'cloud','pi','Review the attachments','running',$5)`, p.UserID, workerID, bot, p.Subject, session)
	if got := call("device_tasks", map[string]any{"action": "list", "session_id": session, "active_only": true}); !strings.Contains(got, workerID) || !strings.Contains(got, `"status":"running"`) {
		t.Fatal("real Pi progress query while Worker is active", got)
	}
	if got := call("device_tasks", map[string]any{"action": "inspect", "worker_id": workerID}); !strings.Contains(got, workerID) || !strings.Contains(got, `"live_source":"database"`) || !strings.Contains(got, `"status":"running"`) {
		t.Fatal("real Pi live progress fallback", got)
	}
	exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='Project discovery fixture: 开发机：/work/rpc（工程代码）。Attachment review complete.' WHERE user_id=$1 AND id=$2", p.UserID, workerID)
	drainDomainEvents(ctx, a)
	wake := dispatcher.claim(ctx)
	if wake == nil || wake.Kind != "worker_receipt" || wake.Session != session {
		t.Fatalf("unexpected Worker wake: %+v", wake)
	}
	dispatcher.runJob(ctx, wake)
	if !exists(ctx, db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND turn_id=$2
		AND role='assistant' AND status='sent' AND content<>'' AND reply_to_message_id IS NULL`, session, wake.Turn) {
		t.Fatal("real Pi did not deliver the Worker receipt to the original conversation")
	}
	// A device receipt is not a direct workbench request; it can discover
	// information but must wait for the owner's direct configuration request.
	if exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND project_relation_state IS NOT NULL", session) {
		t.Fatal("background receipt opened a configuration card")
	}
	call("projects", map[string]any{"action": "propose_relation", "relation_action": "link_existing", "code": "P-002", "relation_description": "测试", "context_note": "开发机：/work/rpc（工程代码）", "remember_skipped_location": true})
	answer("link_existing")
	if !exists(ctx, db, "SELECT 1 FROM projects WHERE user_id=$1 AND code='P-002' AND context_note=$2", p.UserID, "# 共享说明\n原电脑： /work/previous（设计）\n\n开发机：/work/rpc（工程代码）") {
		t.Fatal("confirmed discovery did not append location to shared Markdown")
	}
	t.Run("ProjectActiveTaskRouting", func(t *testing.T) { testProjectActiveTaskRoutingRPC(t, ctx, a, p, bot, recipient) })
	adminCall := func(method, path, body string, status int) map[string]any {
		return platformObject(t, callPlatform(t, a, method, "/api/v1/admin/llm"+path, "", body, true, status))
	}
	providerID := adminCall("POST", "/providers", fmt.Sprintf(`{"slug":"hot","name":"Hot","base_url":%q,"api_key":"fixture-hot-key-1"}`, origin), 201)["id"].(string)
	adminCall("POST", "/models", fmt.Sprintf(`{"provider_id":%q,"upstream_id":"hot-first","name":"First","is_default":true}`, providerID), 201)
	if got := call("fixture_hot_catalog", map[string]any{}); got != "hot-first:valid" {
		t.Fatalf("real Pi hot model: %s", got)
	}
	adminCall("PATCH", "/providers/"+providerID, `{"api_key":"fixture-hot-key-2"}`, 200)
	adminCall("POST", "/models", fmt.Sprintf(`{"provider_id":%q,"upstream_id":"hot-second","name":"Second","is_default":true}`, providerID), 201)
	if got := call("fixture_hot_catalog", map[string]any{}); got != "hot-second:valid" {
		t.Fatalf("real Pi rotated model: %s", got)
	}
	disk, err := os.ReadFile(filepath.Join(a.chatRuntimePath(p, bot, session), "agent", "models.json"))
	must(err)
	if strings.Contains(string(disk), "fixture-hot-key") || !strings.Contains(string(disk), "$SKIFF_LLM_TOKEN") {
		t.Fatal("runtime model file leaked credential or missing environment reference")
	}

	// Stop a genuine Pi JSONL RPC prompt while its upstream model SSE is
	// still open. The device worker and active collaboration are entirely
	// independent from the generating foreground turn.
	queueSession := a.createChatSession(ctx, db, p, bot, "foreground stop RPC")
	api := foregroundTestAPI{t, a, p, bot, queueSession}
	working := id()
	exec(ctx, db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status,session_id)
		VALUES($1,$2,$3,$4,'cloud','pi','background work','running',$5)`, p.UserID, working, bot, p.Subject, queueSession)
	done := api.asyncSend("RPC foreground stop")
	var oldTurn string
	queueEventually(t, func() bool {
		return db.QueryRowContext(ctx, `SELECT active_turn_id FROM bot_sessions WHERE id=$1 AND active_turn_id IS NOT NULL`, queueSession).Scan(&oldTurn) == nil
	})
	api.waitPartial(oldTurn, "真实部分回复")
	var liveToken string
	a.callsMu.Lock()
	for token, cap := range a.calls {
		if cap.Actor.UserID == p.UserID && cap.Session == queueSession && cap.Turn == oldTurn {
			liveToken = token
			break
		}
	}
	a.callsMu.Unlock()
	if liveToken == "" {
		t.Fatal("missing live scoped capability")
	}
	req := httptest.NewRequest("POST", "/internal/tools/send_to_bot", strings.NewReader(fmt.Sprintf(`{"to_bot_id":%q,"kind":"ask","title":"Independent collaboration","body":"Keep working"}`, recipient)))
	req.Header.Set("Authorization", "Bearer "+liveToken)
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	if w.Code != 202 {
		t.Fatalf("collaboration admission during real Pi: %d %s", w.Code, w.Body)
	}
	var collab struct {
		Collaboration struct {
			ID string `json:"id"`
		} `json:"collaboration"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &collab))
	queued := api.queued("RPC queued continuation", nil)
	stop := runForegroundTestQueue(a)
	defer stop()
	result := api.call(a.stopChatSession, "POST", queueSession, "{}", "", 200)
	if result["stopped_turn_id"] != oldTurn || result["interrupted_message_id"] == "" {
		t.Fatal(result)
	}
	if !scan.Scan() || scan.Text() != "STOP_CLOSED" {
		t.Fatal("real Pi model connection did not close after RPC abort")
	}
	assertAsyncCode(t, done, 409)
	api.waitReply(queued, "fixture worker completed")
	if !exists(ctx, db, `SELECT 1 FROM session_messages u JOIN session_messages r ON r.reply_to_message_id=u.id
		WHERE u.turn_id=$1 AND u.status='sent' AND r.interrupted AND r.content='真实部分回复'`, oldTurn) {
		t.Fatal("real Pi partial assistant was not durably fenced")
	}
	if !exists(ctx, db, `SELECT 1 FROM workers WHERE id=$1 AND status='running'`, working) ||
		!exists(ctx, db, `SELECT 1 FROM bot_collaborations WHERE id=$1 AND status IN ('queued','running')`, collab.Collaboration.ID) {
		t.Fatal("foreground stop canceled background work")
	}
	// Run the external CLI in a container-local workspace. Docker Desktop's
	// macOS file-sharing mounts do not permit Landlock-executed scripts;
	// production uses a Linux volume. Use the unchanged runtime image.
	stop()
	externalName := "skiff-queue-external-" + id()[:8]
	defer osexec.Command("docker", "rm", "-f", externalName).Run()
	docker("run", "--rm", "-d", "--name", externalName, "--user", "0:0", "-p", "127.0.0.1::8090", "-v", agents+":/data/cloud-agents", "-e", "CLOUD_AGENTS_DIR=/data/cloud-agents", "-e", "BOT_WORKSPACES_DIR=/data/bot-workspaces", "-e", "BOT_RUNTIME_SECRET="+secret, "-e", "SKIFF_CALLBACK_URL=http://host.docker.internal:"+strings.Split(listener.Addr().String(), ":")[1], image)
	a.runtimeURL = "http://" + docker("port", externalName, "8090")
	defer func() {
		if t.Failed() {
			logs, _ := osexec.Command("docker", "logs", externalName).CombinedOutput()
			t.Logf("external fixture runtime logs: %s", logs)
		}
	}()
	// Wait for a healthy listener before sending the first turn.
	queueEventually(t, func() bool {
		response, err := http.Get(a.runtimeURL + "/healthz")
		if err != nil {
			return false
		}
		defer response.Body.Close()
		return response.StatusCode == 200
	})
	stopExternalQueue := runForegroundTestQueue(a)
	defer stopExternalQueue()
	a.cloudAgentsMu.Lock()
	a.cloudAgents = cloudAgentSnapshot{reachable: true, scannedAt: time.Now(), checkedAt: time.Now(), probes: map[string]protocol.AgentProbeStatus{"agy": {Found: true, Available: true, DefaultModel: "fixture", DefaultThinking: "low"}}}
	a.chatDefaults = platformChatDefaults{Engine: "agy"}
	a.cloudAgentsMu.Unlock()
	externalSession := a.createChatSession(ctx, db, p, recipient, "external stop")
	exec(ctx, db, `UPDATE bot_sessions SET chat_engine='agy',chat_model='fixture',chat_thinking='low' WHERE id=$1`, externalSession)
	external := foregroundTestAPI{t, a, p, recipient, externalSession}
	externalDone := external.asyncSend("external stop fixture")
	var externalTurn string
	queueEventually(t, func() bool {
		return db.QueryRowContext(ctx, `SELECT active_turn_id FROM bot_sessions WHERE id=$1 AND active_turn_id IS NOT NULL`, externalSession).Scan(&externalTurn) == nil
	})
	external.waitPartial(externalTurn, "外部部分回复")
	queuedExternal := external.queued("external continuation", nil)
	externalStop := external.call(a.stopChatSession, "POST", externalSession, "{}", "", 200)
	if externalStop["stopped_turn_id"] != externalTurn || externalStop["interrupted_message_id"] == "" {
		t.Fatal(externalStop)
	}
	assertAsyncCode(t, externalDone, 409)
	external.waitReply(queuedExternal, "外部后续完成")
	if !exists(ctx, db, `SELECT 1 FROM session_messages WHERE turn_id=$1 AND interrupted AND content='外部部分回复'`, externalTurn) {
		t.Fatal("external partial lost")
	}
	docker("exec", externalName, "test", "!", "-e", "/data/bot-workspaces/"+p.UserID+"/bots/"+recipient+"/rpc/"+digest("plain-chat|"+p.Subject+"|"+externalSession)+"/ext-home")

	// Actual packaged Pi and CLI, sharing one logical session but not native
	// history directories. Verify one-shot injection at the model provider,
	// not only in the Core-to-runtime request.
	switchEngine := func(engine string) {
		t.Helper()
		r := httptest.NewRequest("PATCH", "/api/v1/admin/cloud-chat-defaults", strings.NewReader(string(mustJSON(map[string]string{"engine": engine}))))
		r.RemoteAddr = a.gatewayIP + ":1234"
		r.Header.Set("X-Gateway-Authenticated", "true")
		r.Header.Set("X-User-Is-Admin", "true")
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("platform switch: %d %s", w.Code, w.Body)
		}
	}
	say := func(message, expected string) {
		t.Helper()
		out := external.send(message, "queue", nil, 200)
		if out["text"] != expected {
			t.Fatalf("%s: %v", message, out)
		}
		if !exists(ctx, db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND engine_handoff IS NULL", externalSession) {
			t.Fatal("handoff not consumed")
		}
	}
	switchEngine("pi")
	say("RPC handoff to Pi", "Pi handoff verified")
	say("RPC continue Pi", "Pi native continuation verified")
	switchEngine("agy")
	say("RPC handoff to Agy", "Agy handoff verified")
	switchEngine("pi")
	say("RPC switch back to Pi", "Pi new generation verified")
	for _, g := range []int{1, 3} {
		docker("exec", externalName, "test", "-d", "/data/bot-workspaces/"+p.UserID+"/bots/"+recipient+"/rpc/"+chatRuntimeKey(p, externalSession, g)+"/sessions")
	}
}
