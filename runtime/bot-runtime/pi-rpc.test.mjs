import test from "node:test";
import assert from "node:assert/strict";
import { once } from "node:events";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { createServer } from "node:http";
import { Readable } from "node:stream";
import { join } from "node:path";
import { readFile, rm, writeFile, readdir } from "node:fs/promises";
import { piModels, piHome, piInteraction, piCallback, serial } from "./pi-models.mjs";
import codexQuota from "./codex-quota.mjs";
import { piFrames, piRPC, piHistory } from "./pi-rpc.mjs";
import { LoginManager } from "./user-cli.mjs";
import { createCipheriv, createDecipheriv, createHash, randomBytes } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { startSkiffMCP } from "./skiff-mcp.mjs";

const user="e".repeat(32),account="key_"+user;
test("locked model catalogs need no provider or ambient login",async()=>{
  for(const pkg of ["pi-ai","pi-coding-agent"])
    assert.equal(JSON.parse(await readFile(new URL("./node_modules/@earendil-works/"+pkg+"/package.json",import.meta.url))).version,"1.10.0");
  for(const provider of ["openai-codex","anthropic","github-copilot","kimi-coding","xai","openrouter","deepseek","minimax","google","openai"]){
    const {models}=await piModels(user,provider);
    assert.ok(models.length,provider);
    for(const model of models){
      assert.ok(model.id&&(!model.thinking||model.thinking.length));
      assert.ok(Number.isSafeInteger(model.context_window)&&model.context_window>=4096,model.id);
      assert.equal(model.auto_thinking,model.thinking?.includes("medium")?"medium":model.thinking?.[0]||"off");
    }
  }
  await assert.rejects(piModels(user,"arbitrary"));
});

test("preset discovery is independent of user homes and the former placeholder lock",async()=>{
  const gate=Promise.withResolvers();
  const busy=serial(user+":key_"+"0".repeat(32),()=>gate.promise);
  try{
    const results=await Promise.race([
      Promise.all([piModels(user,"openai"),piModels("d".repeat(32),"openai"),piModels(user,"deepseek")]),
      delay(2000,null,{ref:false})
    ]);
    assert.ok(results,"preset lookup queued behind an account");
    assert.deepEqual(results[0],results[1]);
    assert.notDeepEqual(results[0],results[2]);
  }finally{gate.resolve();await busy}
});

test("Pi callbacks require the exact provider, state, loopback port/path and unique code",async()=>{
  const state="example";
  const cases=[
    ["openai-codex","browser","auth.openai.com","http://localhost:1455/auth/callback"],
    ["anthropic","browser","claude.ai","http://localhost:53692/callback"],
    ["anthropic","copy_code","claude.ai","https://platform.claude.com/oauth/code/callback"],
    ["openrouter","browser","openrouter.ai","http://127.0.0.1:30125/oauth/callback/464912f0-56f1-4e43-8550-229cef7f0111"]
  ];
  for(const [provider,method,host,redirect] of cases){
    const s={provider,method,controller:new AbortController(),ready(){}};
    const io=piInteraction(s);
    const router=provider==="openrouter";
    const path=provider!=="openrouter"?"/oauth/authorize":"/auth";
    const url="https://"+host+path+"?"+(router?"callback_url=":"state="+state+"&redirect_uri=")+encodeURIComponent(redirect);
    assert.throws(()=>io.notify({type:"auth_url",url:url.replace(host,host+".invalid")}));
    io.notify({type:"auth_url",url});
    const callback=method==="copy_code"?"test#example":redirect+"?code=test"+(router?"":"&state=example");
    assert.ok(piCallback(s.info,callback));
    for(const bad of [callback+"&code=other",callback+"#",callback.replace("test",""),callback.replace("example","wrong").replace("30125","30126"),"test"])
      assert.ok(!piCallback(s.info,bad));
    const prompt=io.prompt({type:"manual_code"});
    s.controller.abort();
    await assert.rejects(prompt);
  }
  for(const [provider,host] of [["openai-codex","auth.openai.com"],["github-copilot","github.com"],["kimi-coding","auth.kimi.com"],["xai","auth.x.ai"]]){
    const s={provider,method:"device_code",controller:new AbortController(),ready(){}};
    const io=piInteraction(s);
    assert.equal(await io.prompt({type:"select",options:[{id:"device_code"}]}),"device_code");
    await assert.rejects(io.prompt({type:"secret"}));
    io.notify({type:"device_code",verificationUri:"https://"+host+"/device",userCode:"SAMPLE"});
    assert.equal(s.info.public.user_code,"SAMPLE");
  }
});

test("608-1 Codex authorization accepts only known boolean flags, never credentials",()=>{
  const s={provider:"openai-codex",method:"browser",controller:new AbortController(),ready(){}};
  const io=piInteraction(s);
  const base="https://auth.openai.com/oauth/authorize?state=example&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback";
  const flag="&id_token_add_organizations=";
  const notify=url=>io.notify({type:"auth_url",url});
  notify(base+flag+"true");
  for(const suffix of ["","1","false","TRUE","fixture","true"+flag+"false","true&access_token=x","true&id_token=x","true&refresh%5Ftoken=x",
    "true&secret=x","true&password=x","true&code=x","true&api_key=x","true&client_secret=x","true&code_verifier=x",
    "true&next=https://other.invalid","true&codex_cli_simplified_flow=fixture","true&state=second"])
    assert.throws(()=>notify(base+flag+suffix));
  for(const bad of [base.replace("authorize","other"),base.replace(".com",".com.invalid"),base.replace("https:","http:"),base.replace("auth.","name@auth.")])
    assert.throws(()=>notify(bad+flag+"true"));
  assert.throws(()=>piInteraction({...s,method:"device_code"}).notify({type:"device_code",verificationUri:base+flag+"true",userCode:"SAMPLE"}));
});

test("608-2 Claude code switch only applies to the exact browser or copy endpoint",()=>{
  for(const method of ["browser","copy_code"]){
    const io=piInteraction({provider:"anthropic",method,controller:new AbortController(),ready(){}});
    const redirect=method==="browser"?"http://localhost:53692/callback":"https://platform.claude.com/oauth/code/callback";
    const base="https://claude.ai/oauth/authorize?state=example&redirect_uri="+encodeURIComponent(redirect);
    const notify=url=>io.notify({type:"auth_url",url});
    notify(base+"&code=true");
    for(const value of ["false","fixture","true&code=true","true&access_token=fixture"])assert.throws(()=>notify(base+"&code="+value));
    assert.throws(()=>notify(base.replace("authorize","other")+"&code=true"));
  }
});

test("608-3 pinned Pi SDK login, cancel and retry with synthetic endpoints for every Pi method",async t=>{
  const prior=process.env.SKIFF_CALLBACK_URL;
  t.after(()=>{if(prior===undefined)delete process.env.SKIFF_CALLBACK_URL;else process.env.SKIFF_CALLBACK_URL=prior});
  process.env.SKIFF_CALLBACK_URL="http://core.invalid";
  const {builtinProviders}=await import("@earendil-works/pi-ai/providers/all");
  const copilot=builtinProviders().find(p=>p.id==="github-copilot").getModels()[0].id;
  let commits=0,polls=0;
  const devices={
    "github.com/login/device/code":"github.com",
    "auth.kimi.com/api/oauth/device_authorization":"auth.kimi.com",
    "auth.x.ai/oauth2/device/code":"auth.x.ai"
  };
  t.mock.method(globalThis,"fetch",async (url,options)=>{
    const {hostname,pathname}=new URL(url);
    if(pathname==="/api/accounts/deviceauth/usercode")return Response.json({device_auth_id:"fixture",user_code:"DEMO-CODE",interval:1});
    const host=devices[hostname+pathname];
    if(pathname==="/api/accounts/deviceauth/token")return ++polls===1?new Response(null,{status:403}):
      Response.json({authorization_code:"fixture",code_verifier:"fixture"});
    if(pathname==="/internal/v1/cloud-model/login"&&hostname==="core.invalid"){commits++;return Response.json({})}
    if(pathname==="/api/v1/auth/keys")return Response.json({key:"synthetic-access"});
    if(pathname==="/copilot_internal/v2/token")return Response.json({token:"synthetic-access",expires_at:Date.now()/1000+3600});
    if(pathname==="/models")return Response.json({data:[{id:copilot,model_picker_enabled:true}]});
    if(["/oauth/token","/v1/oauth/token","/login/oauth/access_token","/api/oauth/token","/oauth2/token"].includes(pathname)){
      if(hostname==="auth.openai.com")assert.equal(new URLSearchParams(options.body).get("redirect_uri"),
        polls?"https://auth.openai.com/deviceauth/callback":"http://localhost:1455/auth/callback");
      const claims={"https://api.openai.com/auth":{chatgpt_account_id:"fixture"}};
      return Response.json({access_token:"synthetic-access."+btoa(JSON.stringify(claims))+".fixture",refresh_token:"fixture",expires_in:3600});
    }
    if(!host)throw new Error("Unexpected network");
    const uri="https://"+host+"/device";
    return Response.json({device_code:"fixture",user_code:"DEMO-CODE",verification_uri:uri,
      verification_uri_complete:uri+"?user_code=DEMO-CODE",expires_in:300,interval:1});
  });
  const manager=new LoginManager();
  const call=(method,path,body={})=>manager.handle(method,path,{user_id:user,...body});
  for(const [provider,method] of [
    ["openai-codex","browser"],["openai-codex","device_code"],["anthropic","browser"],["anthropic","copy_code"],
    ["github-copilot","device_code"],["kimi-coding","device_code"],["xai","device_code"],["openrouter","browser"]
  ]){
    const start=()=>call("POST","/login/start",{provider,method,lease:"b".repeat(64)});
    const before=commits;
    const first=await start();
    const closed=await call("POST","/login/"+first.session_id+"/cancel");
    assert.equal(closed.status,"canceled",provider);
    assert.ok(!closed.auth_url&&!closed.user_code);
    const s=await start();
    const path="/login/"+s.session_id;
    assert.equal(s.status,"pending",provider+" "+method);
    assert.equal(s.flow,method==="browser"?"callback_url":method);
    const params=new URL(s.auth_url).searchParams;
    if(method==="device_code"){
      assert.equal(s.user_code,"DEMO-CODE");
      if(provider==="openai-codex")assert.equal(s.auth_url,"https://auth.openai.com/codex/device");
      assert.equal(params.has("user_code"),["kimi-coding","xai"].includes(provider));
    }else{
      if(provider==="openai-codex"){
        assert.equal(params.get("id_token_add_organizations"),"true");
        assert.equal(params.get("redirect_uri"),"http://localhost:1455/auth/callback");
        assert.ok(Date.parse(s.expires_at) > Date.now()+60000);
        assert.equal((await call("GET",path)).flow,"callback_url");
      }
      if(provider==="anthropic")assert.equal(params.get("code"),"true");
      await assert.rejects(call("POST","/login/"+s.session_id+"/callback",{callback:"invalid"}));
      const callback=provider==="openrouter"?params.get("callback_url")+"?code=fixture":
        method==="copy_code"?"fixture#"+params.get("state"):params.get("redirect_uri")+"?code=fixture&state="+params.get("state");
      await call("POST",path+"/callback",{callback});
    }
    for(let n=0;n<200&&(await call("GET",path)).status==="pending";n++)await delay(50);
    const result=await call("GET",path);
    assert.equal(result.status,"completed",provider+" "+method);
    assert.equal(commits,before+1);
    assert.ok(!result.auth_url&&!result.user_code&&!JSON.stringify(result).includes("synthetic-access"));
  }
});

test("649-3 failed Pi exchange reports only its phase and permits a fresh device login",async t=>{
  const logs=[];
  t.mock.method(console,"warn",(...args)=>logs.push(args));
  t.mock.method(globalThis,"fetch",async url=>new URL(url).pathname==="/api/accounts/deviceauth/usercode"?
    Response.json({device_auth_id:"fixture",user_code:"DEMO-CODE",interval:5}):new Response("private-fixture",{status:400}));
  const manager=new LoginManager();
  const start=method=>manager.start(user,"openai-codex",method,"b".repeat(64));
  const session=await start("browser");
  const params=new URL(session.auth_url).searchParams;
  const path="/login/"+session.session_id;
  await manager.handle("POST",path+"/callback",{user_id:user,callback:params.get("redirect_uri")+"?code=sample&state="+params.get("state")});
  for(let i=0;i<100&&(await manager.handle("GET",path,{user_id:user})).status==="pending";i++)await delay(20);
  const failed=await manager.handle("GET",path,{user_id:user});
  assert.equal(failed.status,"failed");
  assert.ok(!failed.auth_url&&!failed.user_code);
  assert.deepEqual(logs,[["cli_login",{engine:"pi",stage:"exchange",exit_code:null,reason:"oauth_login_failed"}]]);
  const retry=await start("device_code");
  assert.equal(retry.flow,"device_code");
  await manager.handle("POST","/login/"+retry.session_id+"/cancel",{user_id:user});
});

test("ModelRuntime OpenRouter: manual loopback, one-shot sealed commit and isolated catalog",async t=>{
  const token="synthetic-login-canary",secret="synthetic-runtime".repeat(3),lease="b".repeat(64);
  const original=[process.env.BOT_RUNTIME_SECRET,process.env.SKIFF_CALLBACK_URL];
  const reset=(name,v)=>{if(v===undefined)delete process.env[name];else process.env[name]=v};
  t.after(()=>{reset("BOT_RUNTIME_SECRET",original[0]);reset("SKIFF_CALLBACK_URL",original[1])});
  process.env.BOT_RUNTIME_SECRET=secret;
  process.env.SKIFF_CALLBACK_URL="http://core.invalid";
  let commits=0,unexpected=false,saved;
  t.mock.method(globalThis,"fetch",async(url,options)=>{
    if(String(url)==="https://openrouter.ai/api/v1/auth/keys")return Response.json({key:token});
    if(String(url)==="http://core.invalid/internal/v1/cloud-model/login"){
      const packet=Buffer.from(JSON.parse(options.body),"base64");
      assert.ok(!options.body.includes(token));
      const key=createHash("sha256").update("paico/runtime/v1:login:"+lease+":"+secret).digest();
      const box=createDecipheriv("aes-256-gcm",key,packet.subarray(0,12));box.setAuthTag(packet.subarray(-16));
      saved=Buffer.concat([box.update(packet.subarray(12,-16)),box.final()]);
      assert.equal(JSON.parse(saved).access,token);
      commits++;
      return Response.json({});
    }
    if(String(url)==="http://core.invalid/internal/v1/cloud-model/material"){
      const key=createHash("sha256").update("paico/runtime/v1:material:"+options.headers["X-Model-Lease"]+":"+secret).digest();
      const nonce=randomBytes(12),box=createCipheriv("aes-256-gcm",key,nonce);
      const sealed=Buffer.concat([nonce,box.update(saved),box.final(),box.getAuthTag()]).toString("base64");
      return Response.json({version:1,provider:"openrouter",sealed});
    }
    unexpected=true;throw new Error("Unexpected network");
  });
  const manager=new LoginManager();
  const call=(method,path,body={})=>manager.handle(method,path,{user_id:user,...body});
  const start=()=>call("POST","/login/start",{provider:"openrouter",method:"browser",lease});
  const pending=await start();
  assert.equal(pending.flow,"callback_url");
  const path="/login/"+pending.session_id;
  const callback=new URL(pending.auth_url).searchParams.get("callback_url")+"?code=synthetic";
  await assert.rejects(call("POST",path+"/callback",{callback:callback+"&code=second"}));
  await assert.rejects(call("GET",path,{user_id:"1".repeat(32)}));
  await call("POST",path+"/callback",{callback});
  await assert.rejects(call("POST",path+"/callback",{callback}));
  for(let n=0;n<100&&(await call("GET",path)).status==="pending";n++)await delay(10);
  const completed=await call("GET",path);
  assert.equal(completed.status,"completed");
  assert.ok(!completed.auth_url&&!JSON.stringify(completed).includes(token));
  const result=await piModels(user,"openrouter","a".repeat(64),AbortSignal.timeout(2000));
  assert.ok(result.models.length&&!JSON.stringify(result).includes(token));
  const worker={user_id:user,account_id:"oauth_openrouter",model:result.models[0].id,lease:"c".repeat(64)};
  const prepare=body=>manager.handle("POST","/worker",body,AbortSignal.timeout(2000));
  assert.deepEqual(await prepare(worker),{thinking:result.models[0].auto_thinking});
  await assert.rejects(prepare({...worker,thinking:"invalid"}));
  const replacement=await start();
  const canceled=await call("POST","/login/"+replacement.session_id+"/cancel");
  assert.equal(canceled.status,"canceled");
  assert.equal(commits,1);assert.equal(unexpected,false);
});

test("locked Pi: tool-free Anthropic stream, refusal of images, and prompt cancellation", {timeout:15000},async t=>{
  const previous=process.env.SKIFF_CALLBACK_URL;
  const model="exact-model",key="synthetic-proxy-ticket";
  const home=await piHome(user,account);
  const {promise,resolve}=Promise.withResolvers();
  let calls=0;
  const server=createServer(async(req,res)=>{
    let raw="";for await(const chunk of req)raw+=chunk;
    if(++calls===2){resolve();return}
    assert.equal(req.url,"/internal/v1/cloud-proxy/v1/messages?beta=true");
    assert.equal(req.headers["x-api-key"],key);
    const input=JSON.parse(raw);
    assert.ok(input.stream&&!input.tools?.length&&input.model===model);
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    const emit=(type,data={})=>res.write("event: "+type+"\ndata: "+JSON.stringify({type,...data})+"\n\n");
    emit("message_start",{message:{id:"msg",model,role:"assistant",content:[],usage:{input_tokens:4,output_tokens:0}}});
    emit("content_block_start",{index:0,content_block:{type:"text",text:""}});
    emit("content_block_delta",{index:0,delta:{type:"text_delta",text:"OK"}});
    emit("content_block_stop",{index:0});
    emit("message_delta",{delta:{stop_reason:"end_turn"},usage:{output_tokens:1}});
    emit("message_stop");res.end();
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  process.env.SKIFF_CALLBACK_URL="http://127.0.0.1:"+server.address().port;
  t.after(async()=>{
    if(previous===undefined)delete process.env.SKIFF_CALLBACK_URL;else process.env.SKIFF_CALLBACK_URL=previous;
    server.closeAllConnections();server.close();await rm(home,{recursive:true,force:true});
  });
  const control=new AbortController();
  const reports=[];
  const run=(ref,images=[])=>piRPC({home,ref,model,prompt:"Reply OK.",images,control,
    ctx:{timeout:8000,mcpToolNames:[],usage:(u,provider,final)=>reports.push([u?.input,u?.output,provider,final])},
    account:{provider:"paico",protocol:"anthropic-messages",apiKey:key,thinking:"off"}});
  await assert.rejects(run(null,[{}]),{publicCode:"model_image_unsupported"});
  const reply=await run();
  assert.equal(reply.text,"OK");
  assert.deepEqual(reports,[[4,1,"paico",true]]);
  await rm(join(home,"agent"),{recursive:true,force:true});
  const pending=assert.rejects(run(reply.ref));
  await promise;control.abort();await pending;
  assert.equal(calls,2);
});

test("660 isolated Pi RPC loads only the explicit quota hook and never echoes raw provider data",{timeout:15000},async t=>{
  const provider="openai-codex",home=await piHome(user,"oauth_"+provider);
  const model=(await piModels(user,provider)).models[0].id;
  const claims={"https://api.openai.com/auth":{chatgpt_account_id:"synthetic-canary"}};
  const access="fixture."+Buffer.from(JSON.stringify(claims)).toString("base64url")+".fixture";
  let requests=0;
  const server=createServer((req,res)=>{
    requests++;
    res.writeHead(200,{"Content-Type":"text/event-stream","x-codex-primary-used-percent":"4","x-codex-primary-window-minutes":"300","x-private":"synthetic-canary"});
    const emit=(type,data)=>res.write("data: "+JSON.stringify({type,...data})+"\n\n");
    emit("codex.rate_limits",{private:"synthetic-canary",rate_limits:{primary:{window_minutes:300,used_percent:22}}});
    const item={type:"message",id:"msg",role:"assistant",content:[]};
    emit("response.output_item.added",{item});
    emit("response.content_part.added",{part:{type:"output_text",text:""}});
    emit("response.output_text.delta",{delta:"OK"});
    emit("response.output_item.done",{item:{...item,content:[{type:"output_text",text:"OK",annotations:[]}]}});
    emit("response.completed",{response:{status:"completed",usage:{input_tokens:2,output_tokens:1,total_tokens:3}}});
    res.end();
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  t.after(async()=>{server.closeAllConnections();server.close();await rm(home,{recursive:true,force:true})});
  const config=(name,data)=>writeFile(join(home,name+".json"),JSON.stringify(data),{mode:0o600});
  await config("settings",{transport:"sse",retry:{enabled:false}});
  await config("models",{providers:{[provider]:{baseUrl:"http://127.0.0.1:"+server.address().port}}});
  await config("auth",{[provider]:{type:"oauth",access,refresh:"fixture",expires:Date.now()+3600000}});
  const local=path=>fileURLToPath(new URL(path,import.meta.url));
  const child=spawn(local("./node_modules/.bin/pi"),["--mode","rpc","--offline","--agent-dir",home,"--no-session",
    "--provider",provider,"--model",model,"--no-tools","--no-mcp","--no-extensions","-e",local("./codex-quota.mjs"),
    "--no-context-files","--no-skills","--no-prompt-templates","--no-themes"],{cwd:home,env:{HOME:home,PATH:process.env.PATH,PI_OFFLINE:"1"},timeout:5000});
  t.after(()=>child.kill());
  child.stderr.resume();
  const closed=once(child,"close");
  child.stdin.write(JSON.stringify({type:"prompt",id:"turn",message:"Reply OK."})+"\n");
  let answer=false;
  for await(const event of piFrames(child.stdout)){
    if(event.success===false)child.stdin.end();
    assert.ok(!JSON.stringify(event).includes("synthetic-canary"));
    if(event.type==="message_end"&&event.message.role==="assistant")answer=event.message.content.some(p=>p.text==="OK");
    if(event.type==="agent_settled")child.stdin.end();
  }
  assert.equal((await closed)[0],0);
  assert.equal(requests,1);
  assert.ok(answer);
  const raw=await readFile(join(home,".codex-quota"),"utf8");
  assert.ok(!raw.includes("synthetic-canary"));
  assert.equal(JSON.parse(raw).windows[0].used_percent,22);
});

test("660 Codex passive quota: HTTP and WS, event priority, redaction and nonfatal errors",async t=>{
  const home=await piHome(user,"oauth_openai-codex"),previous=process.env.HOME;
  process.env.HOME=home;
  t.after(async()=>{process.env.HOME=previous;await rm(home,{recursive:true,force:true})});
  const hooks={};
  codexQuota({on:(name,fn)=>hooks[name]=fn});
  const path=join(home,".codex-quota");
  const header=(used,reset="")=>hooks.after_provider_response({headers:{
    "authorization":"fixture-canary","x-codex-primary-used-percent":used,"x-codex-primary-window-minutes":"300",
    ...(reset&&{"x-codex-primary-reset-at":reset})
  }});
  const event=(primary,provider="openai-codex")=>hooks.provider_stream_event({provider,data:{type:"codex.rate_limits",
    rate_limits:{primary},account_id:"fixture-canary",credits:{balance:"fixture-canary"}}});
  for(const raw of ["","101","-1","Infinity","1e2","0x01"])header(raw);
  header("0","1");event({used_percent:33,window_minutes:300},"anthropic");
  event({used_percent:null,window_minutes:300});
  await assert.rejects(readFile(path),{code:"ENOENT"});
  header("0");
  assert.deepEqual(JSON.parse(await readFile(path)).windows,[{name:"5小时窗口",used_percent:0}]);
  const reset_at=Math.floor(Date.now()/1000)+3600;
  event({used_percent:100,window_minutes:10080,reset_at});header("42");
  const raw=await readFile(path,"utf8");
  assert.ok(!raw.includes("fixture-canary"));
  assert.deepEqual(JSON.parse(raw).windows,[{name:"7天窗口",used_percent:100,resets_at:new Date(reset_at*1000).toISOString()}]);
  await rm(home,{recursive:true,force:true});
  assert.doesNotThrow(()=>event({used_percent:1,window_minutes:300}));
});

test("LF framing does not split UTF-8 or Unicode separators",async()=>{
  const raw=Buffer.from('{"text":"派\u2028派"}\r\n{"ok":true}\n');
  const input=Readable.from([...raw].map(n=>Buffer.from([n])));
  assert.deepEqual(await Array.fromAsync(piFrames(input)),[{text:"派\u2028派"},{ok:true}]);
  await assert.rejects(Array.fromAsync(piFrames(Readable.from([Buffer.from("{}")]))));
});

test("real Pi RPC: isolated direct MCP subset, exact resume, no credentials in history", {timeout:30000},async t=>{
  const previous=process.env.SKIFF_CALLBACK_URL;
  const requests=[];
  const server=createServer(async(req,res)=>{
    let raw="";for await(const chunk of req)raw+=chunk;
    requests.push({url:req.url,body:JSON.parse(raw)});
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    res.end('data: {"choices":[{"index":0,"delta":{"content":"你好\\u2028Pi"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  process.env.SKIFF_CALLBACK_URL="http://127.0.0.1:"+server.address().port;
  const mcp=await startSkiffMCP({callback:process.env.SKIFF_CALLBACK_URL,log(){}});
  const home=await piHome(user,account);
  t.after(async()=>{
    if(previous===undefined)delete process.env.SKIFF_CALLBACK_URL;else process.env.SKIFF_CALLBACK_URL=previous;
    await mcp.close();server.closeAllConnections();server.close();
    await rm(home,{recursive:true,force:true});
  });
  const model="exact-model",key="synthetic-pi-canary";
  async function run(ref){
    const mcpToken=mcp.issueGrant({engine:"pi",permission:"plain_chat",turn_id:"turn",root_origin:"owner_workbench",workspace_write_mode:"direct",allowed_tools:["lookup_nodes","read_memory_index","remember_fact","forget_fact"]});
    const ctx={...mcp.turnContext(mcpToken),mcpURL:mcp.url,mcpToken,timeout:12000};
    const controller=new AbortController();
    try{
      const reply=await piRPC({home,ref,model,prompt:"Reply OK.",images:[],control:controller,ctx,
        account:{provider:"paico",protocol:"openai-completions",apiKey:key,thinking:"off"}});
      assert.equal(reply.text,"你好\u2028Pi");
      const request=requests.at(-1);
      assert.equal(request.url,"/internal/v1/cloud-proxy/chat/completions");
      assert.equal(request.body.model,model);
      for(const tool of ["memory","memory_remember","memory_forget"])assert.ok(request.body.tools.some(t=>t.function.name==="mcp__skiff__"+tool));
      assert.deepEqual(request.body.tools.map(t=>t.function.name).sort(),[...ctx.mcpToolNames.map(n=>"mcp__skiff__"+n.replaceAll(".","_")),"web_search","fetch_content","get_search_content"].sort());
      const data=await readFile(await piHistory(home,reply.ref),"utf8");
      assert.ok(!data.includes(mcpToken)&&!data.includes(key));
      return reply.ref;
    }finally{mcp.revokeGrant(mcpToken);await rm(join(home,"agent"),{recursive:true,force:true})}
  }
  const ref=await run();
  assert.equal(await run(ref),ref);
  assert.equal(requests.length,2);
  await assert.rejects(run("00000000-0000-4000-9000-000000000000"));
  assert.equal(requests.length,2);
  const path=await piHistory(home,ref);
  await writeFile(path,'{"type":"session","id":"'+ref+'","cwd":"/wrong"}\n');
  await assert.rejects(run(ref));
  assert.equal((await readdir(join(home,"sessions"))).length,1);
});
