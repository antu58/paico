import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { once } from "node:events";
import { realpath, mkdir, mkdtemp, readFile, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { approvalConfig } from "./codex-approval.mjs";
import { externalChat } from "./external-chat.mjs";

// The real app-server 0.177.4 v2 request/response envelopes, with no login or model.
function fixture(scenario){return `#!/usr/bin/env node
const assert=require('node:assert/strict'),fs=require('node:fs');
const scenario=${JSON.stringify(scenario)},auto=scenario==='auto';
assert.deepEqual(process.argv.slice(2,4),['app-server','--stdio']);
const write=x=>console.log(JSON.stringify(x)),threadId='thread-123456',turnId='turn-123456';
require('node:readline').createInterface({input:process.stdin}).on('line',line=>{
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

test("only prompt and full_auto are valid",()=>{
  assert.deepEqual(approvalConfig({}),{mode:"prompt",seconds:150});
  assert.throws(()=>approvalConfig({CLOUD_CLI_APPROVAL_MODE:"agent"}));
});

for(const scenario of ["allow","deny","timeout","exit","auto"])test(`sandbox Codex approval: ${scenario}`,{timeout:10000},async t=>{
  const root=await mkdtemp(join(await realpath(tmpdir()),"approval-")),agents=join(root,"agents");
  const ensureDescendant=async(...parts)=>{const path=join(...parts);await mkdir(path,{recursive:true});return path};
  await ensureDescendant(agents,"home");await ensureDescendant(agents,"bin");
  await writeFile(join(agents,"bin","codex"),fixture(scenario),{mode:0o700});
  let requests=0,expired=false;
  const callback=createServer(async(req,res)=>{
    requests++;let data="";for await(const part of req)data+=part;
    assert.equal(req.url,"/internal/v1/approvals");assert.equal(req.headers.authorization,"Bearer fixture");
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
  const result=externalChat({engine:"codex",permission:"plain_chat",task_write_allowed:true,turn_id:"turn",token:"fixture",skills:[],message:"test"},{},{
    dir:root,root,images:[],timeout:5000,ensureDescendant,checkedWrite:writeFile,skillFiles:async()=>[],
    checkAbort(){},checkQuota(){},mcpURL:"http://localhost",mcpToken:"grant",mcpToolNames:[],setMCPRedactor(){},
  });
  if(["exit","timeout"].includes(scenario)){
    await assert.rejects(result);
    for(let i=0;!expired&&i<50;i++)await delay(10);
    assert.ok(expired);
  }else assert.equal((await result).text,scenario==="deny"?"decline":"accept");
  assert.equal(requests,scenario==="auto"?0:1);
  if(process.platform==="linux")for(const pid of (await readdir("/proc")).filter(s=>/^\d+$/.test(s))){
    const status=await readFile(`/proc/${pid}/status`,"utf8").catch(()=>"");
    if(status.includes(`PPid:\t${process.pid}\n`))assert.doesNotMatch(status,/^State:\s+Z/m);
  }
});
