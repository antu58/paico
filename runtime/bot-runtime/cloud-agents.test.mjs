import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, writeFile, readFile, rm, realpath, symlink, link, truncate } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { argumentsFor } from "./external-cli.mjs";
import { agySession, agyUnified, agyAuthWatcher, agentEnv, agentConfiguration, resolveAgent, probe, redactor, probeCloudAgents, parseCodexRateLimit, parseAgyQuota, recordCodexUsage, agentLocation, cachedAgyFamilies } from "./cloud-agents.mjs";

test("Agy unified credentials require a trusted regular pair and an exactly empty marker",async t=>{
  const home=await realpath(await mkdtemp(join(tmpdir(),"paico-pair-")));
  t.after(()=>rm(home,{recursive:true,force:true}));
  const main=join(home,agyUnified),marker=join(home,agySession);
  const body=JSON.stringify({unified:true,auth_method:"consumer",token:{access_token:"private-access",refreshToken:"private-refresh"}});
  const scan=(personal=true)=>agentConfiguration("agy",{home,personal},{});
  const denied=async()=>{
    const {files,unified}=await scan();
    assert.equal(files.size,0);assert.equal(unified,"invalid");
  };
  await mkdir(dirname(main),{recursive:true});
  await writeFile(join(home,".gemini/settings.json"),"");
  await writeFile(marker,"");await denied();
  await rm(marker);await writeFile(main,body);await denied();
  await writeFile(marker," ");await denied();
  await writeFile(marker,"");
  for(const invalid of [""," ","{}","{","[]"]){await writeFile(main,invalid);await denied()}
  await truncate(main,(2<<20)+1);await denied();
  await writeFile(main,body);
  const {files,secrets,unified}=await scan();
  assert.equal(unified,"paired");assert.equal(files.get(agyUnified),body);assert.equal(files.get(agySession),"");
  assert.equal(files.size,2);assert.equal((await scan(false)).files.size,0);
  assert.doesNotMatch(redactor(secrets)(body+" private-access private-refresh"),/private|refreshToken/);
  for(const [file,value] of [[main,body],[marker,""]]){
    const target=join(home,"target");
    await rm(file);await writeFile(target,value);
    await symlink(target,file);await denied();await rm(file);
    await link(target,file);await denied();await rm(file);
    await mkdir(file);await denied();await rm(file,{recursive:true});
    await rm(target);await writeFile(file,value);
  }
  for(const parent of [dirname(main),dirname(dirname(main))]){
    await rm(parent,{recursive:true});
    await symlink(home,parent);await denied();
  }
});
test("Agy prompt detection excludes arbitrary text, URLs, and JSON output",()=>{
  const agyAuthPrompt=value=>agyAuthWatcher()(value);
  const split=agyAuthWatcher();
  assert.ok(!split("ignored\nWaiting for auth"));assert.ok(split("entication"));
  for(const value of ["Authentication required","\nWaiting for authentication (timeout 60s)","\r\x1b[31mAuthentication required:"])
    assert.ok(agyAuthPrompt(value));
  for(const value of ["Authorization failed","example: Authentication required","https://example.invalid/login",'{"response":"Waiting for authentication"}'])
    assert.ok(!agyAuthPrompt(value));
});

test("agent environment allows only the configured engine keys and eight valid proxy variables",()=>{
  const allowed={
    HTTP_PROXY:"http://ops:topsecret@proxy.internal:7890",
    HTTPS_PROXY:"https://proxy.internal:7891",
    ALL_PROXY:"socks5://proxy.internal:7892",
    NO_PROXY:"localhost,127.0.0.1",
    http_proxy:"http://proxy.internal:8000",
    https_proxy:"https://proxy.internal:8001",
    all_proxy:"socks5://proxy.internal:8002",
    no_proxy:".internal"
  };
  const env={...allowed,OPENAI_API_KEY:"fixture-key",ANTHROPIC_API_KEY:"other-engine",
    BOT_RUNTIME_SECRET:"runtime",SKIFF_CALLBACK_URL:"callback",DATABASE_URL:"db",REDIS_PASSWORD:"redis",
    CONNECTOR_ENCRYPTION_KEY:"connector",FILE_ACCESS_KEY:"file",CUSTOM_PROXY:"custom",http_proxy_extra:"extra"};
  assert.deepEqual(agentEnv("codex","/home","/bin",env),{
    HOME:"/home",PATH:"/bin",LANG:"C.UTF-8",LC_ALL:"C.UTF-8",TERM:"dumb",NO_COLOR:"1",
    OPENAI_API_KEY:"fixture-key",...allowed
  });
  const invalid={HTTP_PROXY:"bad\nvalue",HTTPS_PROXY:"bad\rvalue",ALL_PROXY:"bad\0value",NO_PROXY:"",
    http_proxy:"bad\nvalue",https_proxy:"bad\rvalue",all_proxy:"bad\0value",no_proxy:" \t"};
  assert.deepEqual(agentEnv("codex","/home","/bin",invalid),agentEnv("codex","/home","/bin",{}));
});

test("proxy secrets include credentialed URLs and their encoded and decoded password fragments",async()=>{
  const home=await mkdtemp(join(tmpdir(),"skiff-proxy-secrets-"));
  try{
    const HTTP_PROXY="http://ops:topsecret@proxy.internal:7890";
    const https_proxy="https://op%73:se%40cret@proxy.internal:7891";
    const all_proxy="socks5://login-only@proxy.internal:7892";
    const {secrets}=await agentConfiguration("codex",{home},{HTTP_PROXY,https_proxy,all_proxy,NO_PROXY:"localhost,.internal"});
    const clean=redactor(secrets);
    for(const value of [HTTP_PROXY,https_proxy,all_proxy,"ops:topsecret","topsecret","ops:se@cret","se@cret","op%73:se%40cret","se%40cret","login-only"]){
      assert.ok(secrets.has(value));
      assert.equal(clean("echo "+value),"echo [redacted]");
    }
    assert.equal(clean("localhost,.internal"),"localhost,.internal");
    assert.equal(redactor()("http://other:unknown@host:7890 and socks5://other%40user:p%40ss@host"),"http://[redacted]@host:7890 and socks5://[redacted]@host");
    assert.equal(redactor()("https://o'ps:sec'ret@proxy.internal"),"https://[redacted]@proxy.internal");
    assert.equal(redactor()("https://host/path@name"),"https://host/path@name");
  }finally{await rm(home,{recursive:true,force:true})}
});

test("account probe checks generic Cursor identity and never advertises credentials as models",async t=>{
  const home=await realpath(await mkdtemp(join(tmpdir(),"paico-account-probe-")));
  t.after(()=>rm(home,{recursive:true,force:true}));
  const location={home,paths:[home],personal:true};
  const file=async(name,body)=>{
    const path=join(home,name);
    await mkdir(dirname(path),{recursive:true});
    await writeFile(path,body,{mode:0o700});
  };
  await file("agent","#!/bin/sh\necho 'unrelated agent'\n");
  assert.equal(await resolveAgent("cursor",location),null);
  await file("agent",`#!/bin/sh
case "$1" in
 --help) test -z "$CURSOR_API_KEY" && echo 'Cursor Agent CLI';;
 --version) echo 'Cursor 2026.12.13';;
 --list-models) echo 'auto - Auto';echo 'private-fixture - invalid';;
esac`);
  await file(".config/cursor/auth.json",JSON.stringify({accessToken:"private-fixture"}));
  await file("copilot",`#!/bin/sh
case "$1" in
 --help) echo '--model <model> Set a model (choices: "gpt-mini", "claude-opus")';;
 --version) echo 'Copilot 1.2.3';;
esac`);
  await file(".copilot/hosts.json",JSON.stringify({"github.com":{oauth_token:"private-fixture"}}));
  await file("kimi","#!/bin/sh\necho 'Kimi 1.0.0'\n");
  await file(".kimi/config.json",JSON.stringify({providers:{kimi:{oauth:{key:"oauth/kimi-code",storage:"file"}}}}));
  const scan=async engine=>{
    const cfg=await agentConfiguration(engine,location,{});
    const {p}=await probe(engine,location,true,cfg,cfg.secrets,{});
    assert(!JSON.stringify(p).includes("private-fixture"));
    return p;
  };
  assert.deepEqual((await scan("cursor")).models.map(m=>m.id),["auto"]);
  assert.deepEqual((await scan("copilot")).models.map(m=>m.id),["claude-opus","gpt-mini"]);
  assert.equal((await scan("kimi")).available,false);
  await file(".kimi-code/credentials.json",JSON.stringify({refresh_token:"private-fixture"}));
  assert.equal((await scan("kimi")).default_model,"default");
  await file("cursor-agent","#!/bin/sh\nexit 1\n");
  assert.equal((await resolveAgent("cursor",location)).file,join(home,"cursor-agent"));
  for(const engine of ["cursor","kimi","copilot"]){
    const args=argumentsFor({engine,model:"chosen",thinking:"xhigh"},"session","prompt","/workspace");
    assert(args.includes("chosen")&&args.includes("session")&&!args.includes("xhigh"));
  }
});

test("external probe discovery, shared quota windows, cache and explicit rescan",async()=>{
  const root=await realpath(await mkdtemp(join(tmpdir(),"skiff-cloud-agents-")));
  const home=join(root,"home"),bin=join(root,"bin"),local=join(home,".local","bin"),npm=join(home,".npm-global","bin");
  const old={...process.env};
  const wallClock=Date.now;
  let offset=0;
  Date.now=()=>wallClock()+offset;
  const put=async(path,content,mode=0o600)=>{await mkdir(dirname(path),{recursive:true});await writeFile(path,content,{mode})};
  const executable=(base,name,content)=>put(join(base,name),"#!/bin/sh\n"+content,0o700);
  const status=scan=>scan.probes.map(p=>[p.engine,p.status]);
  const token="fixture-private-token";
  try{
    Object.assign(process.env,{CLOUD_AGENTS_DIR:root,PATH:"/bin",BOT_RUNTIME_SECRET:"fixture-runtime-secret"});
    for(const key of ["OPENAI_API_KEY","ANTHROPIC_API_KEY","ANTHROPIC_AUTH_TOKEN","GEMINI_API_KEY","GOOGLE_API_KEY","ZCODE_API_KEY"])delete process.env[key];
    await mkdir(home,{recursive:true});
    await executable(bin,"codex",'printf "codex 1.2.3\\n"\n');
    await executable(local,"codex",'printf "codex 9.9.9\\n"\n');
    await executable(local,"claude",'printf "claude 2.0.1\\n"\n');
    await executable(npm,"agy",`case "$1" in
--version) echo "agy 1.5.25";;
models) echo m >> "$HOME/models-count"; printf 'gemini-pro-high\\tGemini Pro (High) (default)\\ngemini-pro-LOW\\tGemini Pro (low)\\nclaude-fixture-max\\tClaude Fixture (MAX)\\ngemini-pro-orchestrator-high\\tOrchestrator (High)\\ngpt-fixture\\tGPT Test\\n/secret/path\\tBad\\ngpt-leak\\t${token}\\n';;
usage) echo u >> "$HOME/usage-count"; printf 'Gemini Models\\tWeekly Limit Remaining\\t75%%\\t2099-01-01T00:00:00Z\\nClaude and GPT models\\tFive Hour Limit Remaining\\t80%%\\t1970-01-01T00:00:00Z\\nGemini Models\\tFive Hour Limit Remaining\\t10%%\\t2000-01-01T00:00:00Z\\n';;
esac
`);
    await put(join(home,".gemini","antigravity-cli","antigravity-oauth-token"),token);
    await put(join(home,".gemini","settings.json"),JSON.stringify({model:"gpt-fixture",thinking:"high"}));
    await put(join(home,".gemini","antigravity-cli","settings.json"),JSON.stringify({model:{name:"gemini-pro-high",effort:"low"}}));
    await put(join(home,".codex","auth.json"),JSON.stringify({tokens:{access_token:token}}));
    await put(join(home,".codex","config.toml"),'model = "gpt-test"\nmodel_reasoning_effort = "high"');
    await put(join(home,".codex","models_cache.json"),JSON.stringify({models:[{slug:"gpt-test"},{slug:"gpt-other"}, {slug:token},{slug:"/data/cloud-agents"}]}));
    const timestamp=new Date().toISOString();
    await put(join(home,".codex","sessions","2026","fixture.jsonl"),JSON.stringify({timestamp,type:"event_msg",payload:{type:"token_count",rate_limits:{primary:{used_percent:33,window_minutes:300,resets_at:Math.floor(Date.now()/1000)+3600}}}})+"\n");
    const first=await probeCloudAgents(true);
    assert.deepEqual(status(first),[["codex","available"],["claude","unavailable"],["agy","available"],["zcode","not_installed"]]);
    assert.equal(first.probes[0].version,"1.2.3");
    assert.equal(first.probes[0].default_model,"gpt-test");
    assert.equal(first.probes[0].default_thinking,"high");
    assert.deepEqual(first.probes[0].models.map(m=>m.id),["gpt-other","gpt-test"]);
    const agy=first.probes[2];
    assert.equal(agy.default_model,"gemini-pro");
    assert.equal(agy.default_thinking,"high");
    assert.deepEqual(agy.models.find(m=>m.id==="gemini-pro"),{id:"gemini-pro",name:"Gemini Pro",is_default:true,supported_thinking_levels:["low","high"],default_thinking:"high"});
    assert.deepEqual(agy.models.find(m=>m.id==="claude-fixture"),{id:"claude-fixture",name:"Claude Fixture",is_default:false,supported_thinking_levels:["max"],default_thinking:"max"});
    assert.deepEqual(agy.models.find(m=>m.id==="gemini-pro-orchestrator-high"),{id:"gemini-pro-orchestrator-high",name:"Orchestrator (High)",is_default:false,supported_thinking_levels:[],default_thinking:""});
    assert.deepEqual(agy.models.find(m=>m.id==="gpt-fixture").supported_thinking_levels,["low","medium","high","xhigh","max"]);
    const location=await agentLocation(),{files}=await agentConfiguration("agy",location);
    const families=cachedAgyFamilies(join(npm,"agy"),location,files,process.env);
    assert.ok(families);
    const flags=(model,thinking,cached=families)=>argumentsFor({engine:"agy",model,thinking},"","fixture","/workspace",cached).slice(4,-1);
    for(const [model,thinking,raw,effort] of [
      ["gemini-pro","high","gemini-pro-high","high"],
      ["gemini-pro","low","gemini-pro-LOW","low"],
      ["gemini-pro","","gemini-pro-high","high"],
      ["gemini-pro-high","","gemini-pro-high","high"],
      ["gemini-pro-high","high","gemini-pro-high","high"],
      ["gemini-pro-high","low","gemini-pro-LOW","low"],
      ["gemini-pro-high","medium","gemini-pro-high","high"],
      ["claude-fixture","max","claude-fixture-max","max"],
      ["gpt-fixture","medium","gpt-fixture","medium"],
      ["gemini-pro-orchestrator-high","high","gemini-pro-orchestrator-high",""],
    ])assert.deepEqual(flags(model,thinking),["--model",raw,...(effort?["--effort",effort]:[])]);
    assert.deepEqual(flags("gemini-pro","high",null),["--model","gemini-pro","--effort","high"]);
    assert.deepEqual(flags("gemini-pro-high","",null),["--model","gemini-pro-high","--effort","high"]);
    assert.equal(first.quotas.codex.scope,"shared");
    assert.equal(first.quotas.codex.windows[0].used_percent,33);
    assert.equal(first.quotas.agy.scope,"shared");
    assert.deepEqual(first.quotas.agy.windows.map(w=>[w.group,w.name,w.used_percent]),[["Gemini Models","7天窗口",25],["Claude and GPT models","5小时窗口",20]]);
    assert.equal(first.quotas.agy.windows[1].resets_at,undefined);
    const serialized=JSON.stringify(first);
    for(const sensitive of [root,token,"/secret/path","/data/cloud-agents",process.env.BOT_RUNTIME_SECRET])assert.ok(!serialized.includes(sensitive),sensitive);
    await put(join(home,".claude",".credentials.json"),JSON.stringify({claudeAiOauth:{accessToken:"claude-secret-token"}}));
    await put(join(home,".claude","settings.json"),JSON.stringify({model:"opus",effortLevel:"max"}));
    await executable(bin,"zcode",'echo "zcode 3.2.1"\n');
    await put(join(home,".zcode","config.json"),JSON.stringify({apiKey:"zcode-private",model:"z-model",thinking:"high",models:["z-model","z-other"]}));
    assert.deepEqual(await probeCloudAgents(),first);
    assert.equal(await readFile(join(home,"models-count"),"utf8"),"m\n");
    const second=await probeCloudAgents(true);
    assert.deepEqual(status(second),[["codex","available"],["claude","available"],["agy","available"],["zcode","available"]]);
    assert.equal(second.probes[1].default_model,"opus");
    assert.equal(second.probes[3].default_thinking,"high");
    assert.equal(await readFile(join(home,"models-count"),"utf8"),"m\nm\n");
    assert.equal(await readFile(join(home,"usage-count"),"utf8"),"u\nu\n");
    assert.ok(!JSON.stringify(second).includes("zcode-private"));
    // An ordinary refresh after one minute reuses the five-minute model
    // cache, but a credential fingerprint change refreshes it immediately.
    offset+=61000;
    await probeCloudAgents();
    assert.equal(await readFile(join(home,"models-count"),"utf8"),"m\nm\n");
    assert.equal(await readFile(join(home,"usage-count"),"utf8"),"u\nu\nu\n");
    await put(join(home,".gemini","antigravity-cli","antigravity-oauth-token"),"refreshed-token");
    offset+=61000;
    await probeCloudAgents();
    assert.equal(await readFile(join(home,"models-count"),"utf8"),"m\nm\nm\n");
  }finally{
    Date.now=wallClock;
    for(const key of Object.keys(process.env))if(!Object.hasOwn(old,key))delete process.env[key];
    Object.assign(process.env,old);
    await rm(root,{recursive:true,force:true});
  }
});

test("probes receive proxy variables but never expose credentials in metadata or failures",async()=>{
  const root=await realpath(await mkdtemp(join(tmpdir(),"skiff-proxy-probe-")));
  const home=join(root,"home"),bin=join(root,"bin"),old={...process.env};
  const proxy="http://ops:topsecret@proxy.internal:7890",https="https://ops:1.2.3@proxy.internal:7891";
  const verifyEnv=[
    '[ "$HTTP_PROXY" = "'+proxy+'" ]',
    '[ "$https_proxy" = "'+https+'" ]',
    '[ -z "${HTTPS_PROXY+x}" ]',
    '[ -z "${BOT_RUNTIME_SECRET+x}" ]',
    '[ -z "${SKIFF_CALLBACK_URL+x}" ]'
  ].join(" && ")+" || exit 7\n";
  const executable=(name,body)=>writeFile(join(bin,name),"#!/bin/sh\n"+verifyEnv+body,{mode:0o700});
  try{
    Object.assign(process.env,{CLOUD_AGENTS_DIR:root,PATH:"/bin",HTTP_PROXY:proxy,https_proxy:https,HTTPS_PROXY:"invalid\nproxy",
      BOT_RUNTIME_SECRET:"fixture-runtime-secret",SKIFF_CALLBACK_URL:"private-callback",OPENAI_API_KEY:"fixture-openai-key",ANTHROPIC_API_KEY:"fixture-anthropic-key",GEMINI_API_KEY:"fixture-gemini-key"});
    await mkdir(home);await mkdir(bin);
    await executable("codex",'echo "$https_proxy codex 2.3.4 $HTTP_PROXY"\n');
    await executable("claude",': > "$HOME/probe-failed"; echo "$HTTP_PROXY"; echo "$https_proxy" >&2; exit 1\n');
    await executable("agy",[
      'case "$1" in',
      '--version) echo "agy 3.4.5";;',
      'models) printf "gpt-fixture\\tSafe Model\\ngpt-topsecret\\tLeaked password\\ngpt-proxy\\t%s\\n" "$HTTP_PROXY";;',
      'usage) printf "%s\\tWeekly Limit Remaining\\t80%%\\t2099-01-01T00:00:00Z\\n" "$HTTP_PROXY";;',
      'esac'
    ].join("\n"));
    const scan=await probeCloudAgents(true);
    assert.equal(scan.probes[0].available,true);
    assert.equal(scan.probes[0].version,"2.3.4");
    assert.equal(scan.probes[1].available,false);
    assert.equal(scan.probes[1].version,"");
    assert.equal(await readFile(join(home,"probe-failed"),"utf8"),"");
    assert.equal(scan.probes[2].available,true);
    assert.ok(scan.probes[2].models.some(m=>m.id==="gpt-fixture"));
    assert.equal(scan.probes[2].models.find(m=>m.id==="gpt-proxy").name,"gpt-proxy");
    assert.equal(scan.quotas.agy,undefined);
    for(const sensitive of [proxy,https,"ops:topsecret","topsecret","ops:1.2.3","1.2.3"])
      assert.ok(!JSON.stringify(scan).includes(sensitive));
  }finally{
    for(const key of Object.keys(process.env))if(!Object.hasOwn(old,key))delete process.env[key];
    Object.assign(process.env,old);
    await rm(root,{recursive:true,force:true});
  }
});

test("isolated Codex turns publish only validated shared quota metadata",async()=>{
  const root=await realpath(await mkdtemp(join(tmpdir(),"skiff-codex-quota-")));
  try{
    const isolated=join(root,"worker-home"),shared=join(root,"cloud-agents"),home=join(shared,"home");
    const path=join(isolated,".codex","sessions","fixture.jsonl");
    await mkdir(dirname(path),{recursive:true});await mkdir(home,{recursive:true});
    const timestamp=new Date().toISOString();
    await writeFile(path,JSON.stringify({timestamp,type:"event_msg",payload:{type:"token_count",secret:"private-transcript",rate_limits:{primary:{used_percent:41,window_minutes:300,resets_at:Math.floor(Date.now()/1000)+3600}}}}));
    await recordCodexUsage(isolated,{dir:shared,home});
    const data=await readFile(join(home,".codex","sessions",".skiff-cloud-quota.jsonl"),"utf8");
    assert.ok(!data.includes("private-transcript"));
    assert.equal(parseCodexRateLimit(data).quota.windows[0].used_percent,41);
  }finally{await rm(root,{recursive:true,force:true})}
});

test("quota parsers reject invalid and expired windows and preserve latest empty Codex event",()=>{
  const now=Date.parse("2026-12-08T00:00:00Z");
  const event={timestamp:new Date(now-2000).toISOString(),type:"event_msg",payload:{type:"token_count",rate_limits:{primary:{used_percent:20,window_minutes:300,resets_at:now/1000-1}}}};
  assert.deepEqual(parseCodexRateLimit(JSON.stringify(event),now),{at:now-2000,quota:null});
  assert.equal(parseCodexRateLimit('{"rate_limits":{}}',now),null);
  assert.equal(parseAgyQuota("g\tWeekly Limit Remaining\t101%\t2099-01-01T00:00:00Z",now),null);
  assert.equal(parseAgyQuota("g\tFive Hour Limit Remaining\t10%\t2026-12-07T00:00:00Z",now),null);
});
