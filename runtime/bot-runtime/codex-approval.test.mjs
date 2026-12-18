import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { once } from "node:events";
import { realpath, mkdir, mkdtemp, readFile, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { approvalConfig, codexSession } from "./codex-approval.mjs";
import { execAutoApproval, approvalDigest, startSkiffMCP } from "./skiff-mcp.mjs";
import { PassThrough } from "node:stream";
import { externalChat } from "./external-chat.mjs";

test("Codex never preapproves an unknown or ungranted write, even in full_auto",async t=>{
  const grant={allowed_tools:["create_project","list_project_tasks"]};
  assert.equal(execAutoApproval(grant,"use_action"),false);
  assert.equal(execAutoApproval({allowed_tools:["unknown"]},"use_action"),false);
  assert.equal(execAutoApproval({allowed_tools:["read_memory_index"]},"use_action"),true);
  const calls=[];
  const server=createServer(async(req,res)=>{
    let body="";
    for await(const chunk of req)body+=chunk;
    calls.push(JSON.parse(body));
    res.end('{"status":"denied"}');
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  const mcp=await startSkiffMCP({callback:"http://127.0.0.1:"+server.address().port,log(){}});
  t.after(async()=>{await mcp.close();server.close();server.closeAllConnections()});
  for(const mode of ["prompt","full_auto"]){
    const child={stdin:new PassThrough()},messages=[];
    child.stdin.on("data",b=>messages.push(JSON.parse(b)));
    const session=codexSession({...mcp.turnContext(mcp.issueGrant(grant)),mode,seconds:2,startTurn(){}},{reference(){}},child,()=>assert.fail());
    const send=session.onMessage;
    send({id:1,result:{}});send({id:2,result:{thread:{id:"t"}}});send({id:3,result:{turn:{id:"r"}}});
    const scope={threadId:"t",turnId:"r"};
    const start=(action,input,id="x")=>send({method:"item/started",params:{...scope,item:{type:"mcpToolCall",id,server:"skiff",tool:"use_action",arguments:{action,input}}}});
    const request=(id,itemId="x")=>send({method:"mcpServer/elicitation/request",id,params:{...scope,itemId,mode:"form",serverName:"skiff",requestedSchema:{type:"object",properties:{}}}});
    for(const [action,input] of [["unknown",{}],["skills.delete",{skill_id:"id",extra:true}],["skills.mount",{skill_id:"id"}]]){
      start(action,input,action);request(40,action);assert.equal(messages.at(-1).error.code,-32602);
    }
    start("projects.create",{name:"test"});request(41,"unbound");assert.ok(messages.at(-1).error);
    request(42);
    for(let i=0;i<100&&!messages.some(m=>m.id===42);i++)await delay(10);
    assert.equal(messages.at(-1).result.action,mode==="prompt"?"decline":"accept");
    request(43);assert.ok(messages.at(-1).error);
    if(mode==="full_auto"){
      send({method:"mcpServer/elicitation/request",id:44,params:{...scope,mode:"form",serverName:"other",requestedSchema:{type:"object",properties:{}}}});
      assert.equal(messages.at(-1).error.code,-32602);
    }
    session.close();
  }
  assert.equal(calls.length,1);
  const [{item_digest,args_digest,...request}]=calls;
  assert.match(item_digest,/^[a-f0-9]{64}$/);
  assert.match(args_digest,/^[a-f0-9]{64}$/);
  assert.deepEqual(request,{operation:"tool",target:"skiff",action:"projects.create",timeout_seconds:2});
});

test("app-server item, canonical arguments and one-shot MCP dispatch are inseparable",async t=>{
  const approvals=[],calls=[];
  const server=createServer(async(req,res)=>{
    let body="";for await(const chunk of req)body+=chunk;
    if(req.url==="/internal/v1/approvals"){
      approvals.push(JSON.parse(body));
      res.end(JSON.stringify({status:"allowed",approval_id:"a".repeat(32)}));
    }else{
      calls.push({headers:req.headers,data:JSON.parse(body)});
      res.end("{}");
    }
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  const callback="http://127.0.0.1:"+server.address().port;
  const mcp=await startSkiffMCP({callback,log(){}});
  const grant={token:"b".repeat(64),turn_id:"local",allowed_tools:["update_project_task","create_pai"]};
  const token=mcp.issueGrant(grant);
  const child={stdin:new PassThrough()},messages=[];
  child.stdin.on("data",b=>messages.push(JSON.parse(b)));
  const session=codexSession({...mcp.turnContext(token),developer:"kernel",mode:"prompt",seconds:3,startTurn(){}},
    {reference(){}},child,()=>assert.fail());
  t.after(async()=>{session.close();await mcp.close();server.closeAllConnections();server.close()});
  const send=session.onMessage;
  send({id:1,result:{}});assert.equal(messages.at(-1).params.developerInstructions,"kernel");
  send({id:2,result:{thread:{id:"thread"}}});send({id:3,result:{turn:{id:"turn"}}});
  const scope={threadId:"thread",turnId:"turn"};
  const item={id:"item",type:"mcpToolCall",server:"skiff",tool:"tasks",arguments:{action:"update",task:"T-064",status:"done"}};
  const start=()=>send({method:"item/started",params:{...scope,item}});
  const request=(id,extra={})=>send({method:"mcpServer/elicitation/request",id,params:{...scope,...extra,serverName:"skiff",mode:"form",message:"untrusted",requestedSchema:{type:"object",properties:{}}}});
  start();
  request(10,{turnId:"other"});assert.ok(messages.at(-1).error);
  request(11,{threadId:"other"});assert.ok(messages.at(-1).error);
  // In Codex 0.177.4 this envelope does not contain an itemId.
  request(12);
  for(let i=0;i<100&&!messages.some(m=>m.id===12);i++)await delay(10);
  assert.equal(messages.at(-1).result.action,"accept");
  const invoke=async task=>{
    const r=await fetch(mcp.url,{method:"POST",headers:{Authorization:"Bearer "+token},
      body:JSON.stringify({jsonrpc:"2.0",id:1,method:"tools/call",params:{name:"tasks",arguments:{status:"done",task,action:"update"}}})});
    return (await r.json()).result.isError;
  };
  assert.ok(await invoke("T-065"));
  assert.equal(await invoke("T-064"),false);
  assert.ok(await invoke("T-064"));
  start();request(13,{itemId:item.id});assert.ok(messages.at(-1).error);
  assert.equal(approvals.length,1);assert.equal(calls.length,1);
  assert.equal(calls[0].headers["x-skiff-approval"],"a".repeat(32));
  assert.equal(calls[0].headers["x-skiff-item"],approvals[0].item_digest);
  assert.equal(approvalDigest("tasks.update",calls[0].data.input),approvals[0].args_digest);
  assert.ok(!JSON.stringify(approvals).includes("T-064"));

  const input={name:"小澄",summary:"设计伙伴",persona:"private notes"};
  const args={action:"pais.create",input};
  send({method:"item/started",params:{...scope,item:{...item,id:"pai",tool:"use_action",arguments:args}}});
  request(14,{itemId:"pai"});
  for(let i=0;i<100&&!messages.some(m=>m.id===14);i++)await delay(10);
  assert.equal(messages.at(-1).result.action,"accept");
  const r=await fetch(mcp.url,{method:"POST",headers:{Authorization:"Bearer "+token},
    body:JSON.stringify({jsonrpc:"2.0",id:2,method:"tools/call",params:{name:"use_action",arguments:args}})});
  assert.equal((await r.json()).result.isError,false);
  assert.equal(approvals.length,2);
  assert.equal(approvals[1].name,input.name);
  assert.equal(approvals[1].summary,input.summary);
  assert.ok(!JSON.stringify(approvals).includes(input.persona));
  assert.equal(calls[1].headers["x-skiff-item"],approvals[1].item_digest);
});

// The real app-server 0.177.4 v2 request/response envelopes, with no login or model.
function fixture(scenario,outbound=false){return `#!/usr/bin/env node
const assert=require('node:assert/strict'),fs=require('node:fs');
const scenario=${JSON.stringify(scenario)},auto=scenario==='auto'||${outbound};
assert.deepEqual(process.argv.slice(2,4),['app-server','--stdio']);
const write=x=>console.log(JSON.stringify(x)),threadId='thread-123456',turnId='turn-123456';
require('node:readline').createInterface({input:process.stdin}).on('line',async line=>{
 const {id,method,params,result}=JSON.parse(line);
 if(method==='initialize')return write({id,result:{userAgent:'fixture'}});
 if(method==='initialized')return;
 if(method==='thread/start'){
   assert.equal(params.approvalPolicy,auto?'never':'on-request');assert.equal(params.approvalsReviewer,'user');
   return write({id,result:{thread:{id:threadId}}});
 }
 if(method==='turn/start'){
   assert.equal(params.threadId,threadId);assert.equal(params.input[0].type,'text');
   write({id,result:{turn:{id:turnId,status:'inProgress'}}});
   if(scenario==='stream')write({method:'item/agentMessage/delta',params:{threadId,turnId,itemId:'a',delta:'partial '.repeat(2000)}});
   if(['direct','collaboration','receipt','ingress'].includes(scenario)){
     const url=JSON.parse(process.argv.find(x=>x.startsWith('mcp_servers.skiff.url=')).split('=')[1]);
     for(const args of [{op:'find',query:'fixture'},{op:'add',text:'sample'},{op:'update',id:'entry',rev:1,text:'new'}]){
       const item={type:'mcpToolCall',server:'skiff',id:args.op,tool:'memory',arguments:args};
       write({method:'item/started',params:{threadId,turnId,item}});
       const invoke=async()=>{
         const r=await fetch(url,{method:'POST',headers:{Authorization:'Bearer '+process.env.SKIFF_MCP_TOKEN},
           body:JSON.stringify({jsonrpc:'2.0',id:1,method:'tools/call',params:{name:'memory',arguments:args}})});
         return (await r.json()).result.isError;
       };
       const denied=args.op!=='find'&&(scenario==='ingress'||scenario==='receipt'&&args.op==='update');
       assert.equal(await invoke(),denied);
       if(!denied)assert.ok(await invoke());
       write({method:'item/completed',params:{threadId,turnId,item}});
     }
     write({method:'item/completed',params:{threadId,turnId,item:{type:'agentMessage',id:'a',text:'accept'}}});
     return write({method:'turn/completed',params:{threadId,turn:{id:turnId,status:'completed'}}});
   }
   if(${outbound}){
     const url=JSON.parse(process.argv.find(x=>x.startsWith('mcp_servers.skiff.url=')).split('=')[1]);
     const call={action:'connectors.send',input:{connector_id:'a'.repeat(32),text:'test'}};
     fetch(url,{method:'POST',headers:{Authorization:'Bearer '+process.env.SKIFF_MCP_TOKEN},
       body:JSON.stringify({jsonrpc:'2.0',id:1,method:'tools/call',params:{name:'use_action',arguments:call}})});
     return;
   }
   write({method:'item/commandExecution/requestApproval',id:40,params:{threadId,turnId,itemId:'c',kind:'command',startedAtMs:Date.now(),command:'private fixture details',cwd:process.cwd()}});
   if(scenario==='exit')setTimeout(()=>process.exit(7),350);
   return;
 }
 assert.equal(id,40);assert.equal(result.decision,scenario==='deny'?'decline':'accept');
 const path=process.env.CODEX_HOME+'/sessions';fs.mkdirSync(path,{recursive:true});fs.writeFileSync(path+'/record.jsonl','{}');
 write({method:'item/completed',params:{threadId,turnId,item:{type:'agentMessage',id:'a',text:result.decision}}});
 write({method:'turn/completed',params:{threadId,turn:{id:turnId,status:'completed'}}});
});
`}

// The CLI sees only its loopback MCP grant. Deliberately ignore an error and
// keep running: expiry must stop the process, not rely on a cooperative model.
function bridgeFixture(auto,stream){return `#!/usr/bin/env node
const args=process.argv.slice(2);
const {url,headers}=JSON.parse(require("node:fs").readFileSync(args[args.indexOf("--mcp-config")+1],"utf8")).mcpServers.skiff;
if(${stream})console.log(JSON.stringify({type:"assistant",message:{content:[{type:"text",text:"partial ".repeat(2000)}]}}));
const call=${JSON.stringify(auto?{action:"connectors.send",input:{connector_id:"a".repeat(32),text:"test"}}:{action:"projects.create",input:{name:"New"}})};
fetch(url,{method:"POST",headers,body:JSON.stringify({jsonrpc:"2.0",id:1,method:"tools/call",params:{name:"use_action",arguments:call}})})
  .then(()=>setTimeout(()=>process.exit(1),20000));
`}

const reviewModes=[["codex","prompt"],["claude","prompt"],["codex","full_auto"],["claude","full_auto"]];

for(const [engine,mode] of reviewModes)for(const status of [200,409])
test(engine+" "+mode+" Core "+status+" approval timeout survives HTTP and an already-open NDJSON response",{timeout:15000},async t=>{
  const root=await mkdtemp(join(await realpath(tmpdir()),"approval-http-")),agents=join(root,"agents");
  const token="f".repeat(64),secret="fixture-runtime-secret".repeat(3);
  let requests=0;
  const callback=createServer(async(req,res)=>{
    let raw="";for await(const chunk of req)raw+=chunk;
    assert.notEqual(req.url,"/internal/tools/use_action");
    if(req.url==="/internal/v1/approvals"){
      requests++;
      assert.equal(req.headers.authorization,"Bearer "+token);
      if(engine==="claude"||mode==="full_auto")assert.equal(JSON.parse(raw).action,mode==="prompt"?"projects.create":"connectors.send");
      else assert.equal(JSON.parse(raw).operation,"command");
      await delay(250);
      res.statusCode=status;
      res.end(JSON.stringify(status===409?{code:"APPROVAL_EXPIRED",error:"approval expired"}:{status:"expired"}));
    }else res.end(JSON.stringify({lease:"fixture"}));
  });
  const reservation=createServer();
  for(const server of [callback,reservation]){server.listen(0,"127.0.0.1");await once(server,"listening")}
  const port=reservation.address().port,url="http://127.0.0.1:"+port;
  await new Promise(resolve=>reservation.close(resolve));
  const child=spawn(process.execPath,[fileURLToPath(new URL("./service.mjs",import.meta.url))], {stdio:"ignore",env:{
    ...process.env,WORKSPACE_ROOT:root,CLOUD_AGENTS_DIR:agents,BOT_RUNTIME_SECRET:secret,BOT_RUNTIME_PORT:String(port),
    SKIFF_CALLBACK_URL:"http://127.0.0.1:"+callback.address().port,CLOUD_CLI_APPROVAL_MODE:mode,
  }});
  t.after(async()=>{
    if(child.exitCode===null){child.kill();await once(child,"exit")}
    callback.close();callback.closeAllConnections();await rm(root,{recursive:true,force:true});
  });
  for(const dir of ["home","bin"])await mkdir(join(agents,dir),{recursive:true});
  for(let n=0;n<100;n++){
    if(await fetch(url+"/healthz").then(r=>r.ok,()=>false))break;
    await delay(25);
  }
  for(const scenario of ["timeout","stream"]){
    await writeFile(join(agents,"bin",engine),engine==="codex"?fixture(scenario,mode==="full_auto"):bridgeFixture(mode==="full_auto",scenario==="stream"),{mode:0o700});
    const body={engine,allowed_tools:["create_project","send_connector_message"],permission:"plain_chat",task_write_allowed:true,root_origin:"owner_workbench",workspace_write_mode:"direct",
      user_id:"a".repeat(32),bot_id:"b".repeat(32),turn_id:"c".repeat(32),session_key:(scenario==="stream"?"1":"2").repeat(64),token,message:"test"};
    if(scenario==="timeout"&&engine==="claude"){
      const large=await fetch(url+"/chat",{method:"POST",headers:{Authorization:"Bearer "+secret},
        body:JSON.stringify({...body,message:"x".repeat(132<<10)})});
      assert.equal(large.status,422);
      assert.deepEqual(await large.json(),{code:"cli_input_too_large",error:"单次输入过长，请分段发送"});
      assert.equal(requests,0);
    }
    const res=await fetch(url+"/chat",{method:"POST",headers:{Authorization:"Bearer "+secret,Accept:scenario==="stream"?"application/x-ndjson":"application/json"},body:JSON.stringify(body)});
    if(scenario==="stream"){
      const frames=(await res.text()).trim().split("\n").map(line=>JSON.parse(line));
      assert.ok(frames.length>1);
      assert.equal(frames.at(-1).type,"error");
      assert.equal(frames.at(-1).status,409);
      assert.equal(frames.at(-1).body.code,"APPROVAL_EXPIRED");
    }else{
      assert.equal(res.status,409);
      assert.equal((await res.json()).code,"APPROVAL_EXPIRED");
    }
  }
  assert.equal(requests,2);
});

// Exercise the actual grant separately from the service process. In prompt
// mode this also takes Codex's item-bound MCP path, not its command path.
test("Core approval conflict revokes only an expired turn and never executes the action",async t=>{
  let expired=false,reviews=0,actions=0;
  const core=createServer(async(req,res)=>{
    for await(const _ of req){}
    if(req.url==="/internal/v1/approvals")reviews++;else actions++;
    res.statusCode=409;
    res.end(JSON.stringify(expired?{code:"APPROVAL_EXPIRED"}:{code:"DUPLICATE_APPROVAL_ITEM",error:"approval expired"}));
  });
  core.listen(0,"127.0.0.1");await once(core,"listening");
  const callback="http://127.0.0.1:"+core.address().port;
  const mcp=await startSkiffMCP({callback,log(){}});
  t.after(async()=>{await mcp.close();core.closeAllConnections();core.close()});
  for(const [engine,mode] of reviewModes)for(expired of [false,true]){
    const grant={turn_id:"turn",allowed_tools:["send_connector_message","update_project_task"]};
    const token=mcp.issueGrant(grant),ctx=mcp.turnContext(token),native=engine==="codex";
    const result={reference(){}};
    let stopped=false,revoked=false,session;
    ctx.requireReviews({mode,seconds:2},native,()=>{revoked=true;stopped=true});
    const params={name:"use_action",arguments:mode==="prompt"?{action:"tasks.update",input:{task_code:"T-001",status:"done"}}:
      {action:"connectors.send",input:{connector_id:"a".repeat(32),text:"test"}}};
    if(native){
      session=codexSession({...ctx,mode,seconds:2,startTurn(){}},result,{stdin:new PassThrough()},()=>{stopped=true});
      const send=session.onMessage;
      send({id:1,result:{}});send({id:2,result:{thread:{id:"thread"}}});send({id:3,result:{turn:{id:"turn"}}});
      send({method:"item/started",params:{threadId:"thread",turnId:"turn",item:{id:"item",type:"mcpToolCall",server:"skiff",tool:params.name,arguments:params.arguments}}});
    }
    const rpc=method=>fetch(mcp.url,{method:"POST",headers:{Authorization:"Bearer "+token},
      body:JSON.stringify({jsonrpc:"2.0",id:1,method,params})});
    const {result:reply}=await (await rpc("tools/call")).json();
    assert.equal(reply.isError,true);
    assert.match(reply.content[0].text,expired?/409: APPROVAL_EXPIRED/:/403:/);
    assert.equal(stopped,expired);
    assert.equal(revoked,expired);
    if(native&&mode==="prompt")assert.equal(!!result.expiredApproval,expired);
    assert.equal((await rpc("tools/list")).status,expired?401:200);
    session?.close();mcp.revokeGrant(token);
  }
  assert.equal(reviews,8);assert.equal(actions,0);
});

test("only prompt and full_auto are valid",()=>{
  assert.deepEqual(approvalConfig({}),{mode:"prompt",seconds:150});
  assert.throws(()=>approvalConfig({CLOUD_CLI_APPROVAL_MODE:"agent"}));
});

for(const scenario of ["allow","deny","timeout","exit","auto","direct","collaboration","receipt","ingress"])test(`sandbox Codex approval: ${scenario}`,{timeout:10000},async t=>{
  const root=await mkdtemp(join(await realpath(tmpdir()),"approval-")),agents=join(root,"agents");
  const ensureDescendant=async(...parts)=>{const path=join(...parts);await mkdir(path,{recursive:true});return path};
  await ensureDescendant(agents,"home");await ensureDescendant(agents,"bin");
  await writeFile(join(agents,"bin","codex"),fixture(scenario),{mode:0o700});
  const scopes={
    direct:{workspace_write_mode:"direct"},
    collaboration:{workspace_write_mode:"continuation",background:true},
    receipt:{workspace_write_mode:"continuation",background:true,owner_worker_receipt:true},
    ingress:{workspace_write_mode:"ingress",root_origin:"external_im",ingress_mode:"require_approval",memory_mode:"read_only"},
  };
  const scope=scopes[scenario],calls=[];
  let requests=0,expired=false;
  const callback=createServer(async(req,res)=>{
    requests++;let data="";for await(const part of req)data+=part;
    assert.equal(req.headers.authorization,"Bearer fixture");
    if(scope){
      assert.equal(req.url,"/internal/tools/use_action");
      const {action,input}=JSON.parse(data);assert.equal(action,"memory");
      calls.push(input.op);return res.end("{}");
    }
    assert.equal(req.url,"/internal/v1/approvals");
    assert.deepEqual(JSON.parse(data),{operation:"command",target:"workspace",timeout_seconds:1});
    if(scenario==="exit"){res.on("close",()=>{expired=true});return}
    await delay(scenario==="timeout"?1000:50);
    expired=scenario==="timeout";
    res.end(JSON.stringify({status:expired?"expired":scenario==="allow"?"allowed":"denied"}));
  });
  callback.listen(0,"127.0.0.1");await once(callback,"listening");
  const env={CLOUD_AGENTS_DIR:agents,SKIFF_CALLBACK_URL:`http://127.0.0.1:${callback.address().port}`,CLOUD_CLI_APPROVAL_MODE:scenario==="auto"?"full_auto":"prompt",CLOUD_CLI_APPROVAL_SECONDS:"1"};
  const prior={...process.env};Object.assign(process.env,env);
  t.after(async()=>{for(const k of Object.keys(env))if(k in prior)process.env[k]=prior[k];else delete process.env[k];callback.close();callback.closeAllConnections();await rm(root,{recursive:true,force:true})});
  const body={engine:"codex",permission:"plain_chat",task_write_allowed:true,turn_id:"turn",token:"fixture",skills:[],message:"test",
    root_origin:"owner_workbench",memory_audience:"owner_workbench",allowed_tools:scope?["read_memory_index","save_memory"]:[],...scope};
  const mcp=await startSkiffMCP({callback:env.SKIFF_CALLBACK_URL,log(){}});
  t.after(()=>mcp.close());
  const mcpToken=mcp.issueGrant(body);
  body.allowed_tools.length=0; // neither approval nor dispatch may reread the mutable request
  const result=externalChat(body,{},{
    dir:root,root,images:[],timeout:5000,ensureDescendant,checkedWrite:writeFile,skillFiles:async()=>[],
    checkAbort(){},checkQuota(){},mcpURL:mcp.url,mcpToken,...mcp.turnContext(mcpToken),setMCPRedactor(){},
  });
  if(["exit","timeout"].includes(scenario)){
    await assert.rejects(result,{publicCode:scenario==="timeout"?"approval_expired":"chat_external_failed"});
    for(let i=0;!expired&&i<50;i++)await delay(10);
    assert.ok(expired);
  }else assert.equal((await result).text,scenario==="deny"?"decline":"accept");
  if(scope)assert.deepEqual(calls,scenario==="ingress"?["find"]:scenario==="receipt"?["find","add"]:["find","add","update"]);
  else assert.equal(requests,scenario==="auto"?0:1);
  if(process.platform==="linux")for(const pid of (await readdir("/proc")).filter(s=>/^\d+$/.test(s))){
    const status=await readFile(`/proc/${pid}/status`,"utf8").catch(()=>"");
    if(status.includes(`PPid:\t${process.pid}\n`))assert.doesNotMatch(status,/^State:\s+Z/m);
  }
});
