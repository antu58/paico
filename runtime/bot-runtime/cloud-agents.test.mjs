import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, writeFile, readFile, rm, realpath, symlink, link, truncate } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { argumentsFor } from "./external-cli.mjs";
import { agyOmittedThinking, agySession, agyUnified, agyAuthWatcher, agentEnv, agentConfiguration, resolveAgent, probe, redactor, agyQuota, parseAgyQuota, agentLocation, cachedAgyFamilies } from "./cloud-agents.mjs";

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
  const env={...allowed,GEMINI_API_KEY:"fixture-key",ANTHROPIC_API_KEY:"other-engine",
    BOT_RUNTIME_SECRET:"runtime",SKIFF_CALLBACK_URL:"callback",DATABASE_URL:"db",REDIS_PASSWORD:"redis",
    CONNECTOR_ENCRYPTION_KEY:"connector",FILE_ACCESS_KEY:"file",CUSTOM_PROXY:"custom",http_proxy_extra:"extra"};
  assert.deepEqual(agentEnv("agy","/home","/bin",env),{
    HOME:"/home",PATH:"/bin",LANG:"C.UTF-8",LC_ALL:"C.UTF-8",TERM:"dumb",NO_COLOR:"1",
    GEMINI_API_KEY:"fixture-key",...allowed
  });
  const invalid={HTTP_PROXY:"bad\nvalue",HTTPS_PROXY:"bad\rvalue",ALL_PROXY:"bad\0value",NO_PROXY:"",
    http_proxy:"bad\nvalue",https_proxy:"bad\rvalue",all_proxy:"bad\0value",no_proxy:" \t"};
  assert.deepEqual(agentEnv("agy","/home","/bin",invalid),agentEnv("agy","/home","/bin",{}));
});

test("proxy secrets include credentialed URLs and their encoded and decoded password fragments",async()=>{
  const home=await mkdtemp(join(tmpdir(),"skiff-proxy-secrets-"));
  try{
    const HTTP_PROXY="http://ops:topsecret@proxy.internal:7890";
    const https_proxy="https://op%73:se%40cret@proxy.internal:7891";
    const all_proxy="socks5://login-only@proxy.internal:7892";
    const {secrets}=await agentConfiguration("agy",{home},{HTTP_PROXY,https_proxy,all_proxy,NO_PROXY:"localhost,.internal"});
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
    await executable("agy",[
      'case "$1" in',
      '--version) echo "agy 3.4.5";;',
      'models) printf "gpt-fixture\\tSafe Model\\ngpt-topsecret\\tLeaked password\\ngpt-proxy\\t%s\\n" "$HTTP_PROXY";;',
      'usage) printf "%s\\tWeekly Limit Remaining\\t80%%\\t2099-01-01T00:00:00Z\\n" "$HTTP_PROXY";;',
      'esac'
    ].join("\n"));
    const location=await agentLocation(process.env);
    const config=await agentConfiguration("agy",location,process.env);
    const agy=await probe("agy",location,true,config,config.secrets,process.env);
    const scan={probes:[agy.p],quotas:{agy:await agyQuota(agy.executable,location,agy.clean,process.env)}};
    assert.equal(agy.p.available,true);
    assert.ok(scan.probes[0].models.some(m=>m.id==="gpt-fixture"));
    assert.equal(scan.probes[0].models.find(m=>m.id==="gpt-proxy").name,"gpt-proxy");
    assert.equal(scan.quotas.agy,null);
    for(const sensitive of [proxy,https,"ops:topsecret","topsecret","ops:1.2.3","1.2.3"])
      assert.ok(!JSON.stringify(scan).includes(sensitive));
  }finally{
    for(const key of Object.keys(process.env))if(!Object.hasOwn(old,key))delete process.env[key];
    Object.assign(process.env,old);
    await rm(root,{recursive:true,force:true});
  }
});

test("quota parsers reject invalid and expired windows",()=>{
  const now=Date.parse("2026-12-08T00:00:00Z");
  assert.equal(parseAgyQuota("g\tWeekly Limit Remaining\t101%\t2099-01-01T00:00:00Z",now),null);
  assert.equal(parseAgyQuota("g\tFive Hour Limit Remaining\t10%\t2026-12-07T00:00:00Z",now),null);
});

test("Chinese separators and trailing prose survive path redaction",()=>{
  const clean=redactor([],["/private/pai"]);
  const mixed="`skiff`/轻舟、Macbook 'pai'/派派 \"v1\"/版本";
  assert.equal(clean(mixed),mixed);
  for(const end of "，。、；：（）【】“”‘’！？《》后")
    for(const path of ["/work/demo","C:\\work\\demo","file:///work/demo"])
      assert.equal(clean(path+end+"继续说明"),"[redacted-path]"+end+"继续说明");
  for(const path of ["/etc/passwd","/root/.ssh/id_rsa","/Users/张三/repo","C:\\Users\\张三\\repo","/中文目录/abc","/Users/张 三/My Work/repo"]){
    assert.equal(clean("路径为"+path+"核对完成，继续。"),"路径为[redacted-path]核对完成，继续。");
    assert.equal(clean(path,{preserveProjectPaths:true}),path);
  }
  assert.equal(clean("目录/private/pai/登录 目录/bin完成，继续",{preserveProjectPaths:true}),"目录[redacted-path]完成，继续");
  assert.equal(clean("目录：`/work/demo`/轻舟"),"目录：`[redacted-path]`/轻舟");
  assert.equal(clean("/private/pai/cli/auth.json",{preserveProjectPaths:true}),"[redacted-path]");
});
