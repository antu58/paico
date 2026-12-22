import http from "node:http";
import { LoginManager } from "./user-cli.mjs";
import { DeviceToolManager } from "./device-tools.mjs";
const userCLI = new LoginManager();
const deviceTools=new DeviceToolManager(process.env,async user_id=>{
  const res=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/v1/device-tools/updated",{
    method:"POST",headers:{"Authorization":"Bearer "+secret,"Content-Type":"application/json"},
    body:JSON.stringify({user_id}),signal:AbortSignal.timeout(5000),redirect:"error"
  });
  await res.body?.cancel();
});
import { mkdir, open, readdir, lstat, rm, rename, mkdtemp, cp, realpath } from "node:fs/promises";
import { constants, unlinkSync, createReadStream, createWriteStream } from "node:fs";
import { pipeline } from "node:stream/promises";
import { join, dirname, relative, basename } from "node:path";
import { createHash, randomUUID, timingSafeEqual } from "node:crypto";
import { validatedImages, promptBytes, maxMessageBody, maxChatBody } from "./attachments.mjs";
import { readChecked, pinnedDirectory } from "./files.mjs";
import { probeCloudAgents } from "./cloud-agents.mjs";
import { EnvHttpProxyAgent, setGlobalDispatcher } from "undici";
import { noProxy } from "./web/extension.mjs";
import { testModel } from "./pi-rpc.mjs";
import { usageReporter } from "./token-usage.mjs";
import { chatStreamResponse } from "./chat-stream.mjs";
import { externalChat, publishExternalHistory } from "./external-chat.mjs";
import { conversationScope, privateMemory } from "./bot-context.mjs";
import { startSkiffMCP } from "./skiff-mcp.mjs";

// Pi's lazy Undici 8 import can replace Node's --use-env-proxy dispatcher.
setGlobalDispatcher(new EnvHttpProxyAgent({noProxy:noProxy(process.env)}));

const configuredRoot = process.env.BOT_WORKSPACES_DIR || process.env.WORKSPACE_ROOT || "/data/bot-workspaces";
await mkdir(configuredRoot,{recursive:true,mode:0o700});
const root=await realpath(configuredRoot);
const secret = process.env.BOT_RUNTIME_SECRET || "";
if (secret.length < 32) throw new Error("BOT_RUNTIME_SECRET required");
const timeout = Number(process.env.BOT_RUNTIME_TURN_SECONDS || 480) * 1000;
const mcp=await startSkiffMCP({ttl:timeout+60000,paths:[root]});
const active = new Set();
const userQueue = new Map();
// Register before entering the per-user queue. Abort must never acquire it.
const runningChats = new Map();
// A stop can arrive before a large request has been read or before Go even
// sends it. Remember that exact turn through the maximum runtime deadline.
const canceledTurns = new Map();
const canceledTurnTTL = Math.max(10*60*1000,timeout+60000);
const cancellationKey=(key,turnID)=>key+":"+turnID;
function rememberCancellation(key,turnID){
  if(turnID)canceledTurns.set(cancellationKey(key,turnID),Date.now()+canceledTurnTTL);
}
function wasCanceled(key,turnID){
  return turnID&&(canceledTurns.get(cancellationKey(key,turnID))||0)>Date.now();
}
const publicError=(publicCode,message)=>Object.assign(new Error(message),{publicCode});
const chatCanceled=()=>publicError("chat_canceled","用户取消对话");
const chatInterrupted=()=>publicError("chat_interrupted","对话连接已断开");
function checkChatAbort(control){
  if(control?.explicitCanceled)throw chatCanceled();
  if(control?.handoffExpired)throw publicError("model_timeout","Device handoff complete");
  if(control?.transportAborted)throw chatInterrupted();
}
function stopChat(control){
  control.abortController.abort();
  if(control.mcpToken)mcp.revokeGrant(control.mcpToken);
  control.external?.stop();
}
async function abortChat(body){
  const key=assertID(body.user_id)+":"+assertID(body.session_key,64);
  const turnID=body.turn_id==null?null:assertID(body.turn_id);
  rememberCancellation(key,turnID);
  const active=runningChats.get(key);
  const control=!turnID||active?.turnID===turnID?active:null;
  if(control){
    control.explicitCanceled=true;
    rememberCancellation(key,control.turnID);
    stopChat(control);
    if(control.started){
      let timer;
      try{
        await Promise.race([control.done,new Promise((_,reject)=>{timer=setTimeout(()=>reject(new Error("Chat cancellation timed out")),3000)})]);
      }finally{clearTimeout(timer)}
    }
  }
  return {ok:true,aborted:!!control};
}
const quotaCode = "CLOUD_STORAGE_QUOTA_EXCEEDED";
const sha = s => createHash("sha256").update(s).digest("hex");
const assertID = (s, n=32) => {
  if (typeof s !== "string" || s.length !== n || !/^[0-9a-f]+$/.test(s)) throw new Error("invalid ID");
  return s;
};
const authorized = req => {
  const supplied = Buffer.from(req.headers.authorization || "");
  const expected = Buffer.from("Bearer " + secret);
  return supplied.length === expected.length && timingSafeEqual(supplied, expected);
};
function output(res, status, value) {
  res.writeHead(status, {"Content-Type":"application/json","Cache-Control":"no-store"});
  res.end(JSON.stringify(value));
}
async function readBody(req, maxBytes, allowEmpty=false) {
  let length=0; const chunks=[];
  for await (const chunk of req) {
    length+=chunk.length;
    if (length>maxBytes) throw new Error("payload too large");
    chunks.push(chunk);
  }
  return {length,body:allowEmpty&&length===0?{}:JSON.parse(Buffer.concat(chunks).toString("utf8"))};
}
const deadlineSignal=(ms,signal)=>signal?AbortSignal.any([signal,AbortSignal.timeout(ms)]):AbortSignal.timeout(ms);
async function storageCall(action,body,signal){
  const url=process.env.SKIFF_CALLBACK_URL+"/internal/v1/cloud-storage/"+action;
  const unavailable=()=>publicError("storage_unavailable","云存储服务暂不可用");
  let response,data;
  try{
    response=await fetch(url,{
      method:"POST",headers:{"Authorization":"Bearer "+secret,"Content-Type":"application/json"},
      body:JSON.stringify(body),signal:deadlineSignal(action==="release"?10000:30000,signal)
    });
    if(action==="release"&&response.ok)return;
    if(response.ok||response.status===413)data=await response.json();
    else await response.body?.cancel();
  }catch(error){
    if(signal?.aborted)throw error;
    throw unavailable();
  }
  if(response.status===413&&data?.code===quotaCode){
    const error=new Error(data.error);error.quota=data;throw error;
  }
  if(response.status===429)throw publicError("storage_busy","云存储暂时繁忙，请稍后重试");
  if(!response.ok||!data||action==="lease"&&!data.lease)throw unavailable();
  return data;
}
async function checkQuota(userID,incoming=0,signal=null){
  await storageCall("check",{user_id:userID,incoming_bytes:incoming},signal);
}
async function leaseQuota(userID,fn,signal=null){
  // Core retries explicit contention. An ambiguous network failure must
  // never start a second lease. Always release independently of turn abort.
  const {lease}=await storageCall("lease",{user_id:userID},signal);
  try{return await fn()}finally{await storageCall("release",{lease,user_id:userID})}
}
const sameFile=(a,b)=>a&&b&&a.dev===b.dev&&a.ino===b.ino&&b.isFile()&&b.nlink===1;
async function fileGrowth(file,content) {
  const info=await lstat(file).catch(err=>{if(err.code==="ENOENT")return null;throw err});
  if(info&&(!info.isFile()||info.nlink!==1))throw new Error("Invalid runtime file");
  return Math.max(0,Buffer.byteLength(content)-(info?.size||0));
}
async function runtimeRead(file,max=64*1024*1024){
  const info=await lstat(file);
  if(await realpath(file)!==file)throw new Error("Invalid runtime file path");
  return readChecked(file,info,max,true);
}
async function checkedWrite(userID,file,content,options={}) {
  const info=await lstat(file).catch(e=>{if(e.code==="ENOENT")return null;throw e});
  if(info&&(!info.isFile()||info.nlink!==1))throw new Error("Invalid runtime file");
  if(info&&options.flag==="wx")throw Object.assign(new Error("Runtime file already exists"),{code:"EEXIST"});
  const growth=Math.max(0,Buffer.byteLength(content)-(info?.size||0));
  if(growth)await checkQuota(userID,growth,options.signal);
  const dir=await pinnedDirectory(dirname(file));
  try{
    const target=join(dir.anchor,basename(file));
    await dir.verify();
    const flags=constants.O_WRONLY|constants.O_NOFOLLOW|(constants.O_NONBLOCK||0)|(info?0:constants.O_CREAT|constants.O_EXCL);
    const fh=await open(target,flags,options.mode||0o600);
    try{
      const current=await fh.stat();
      if(!current.isFile()||current.nlink!==1||info&&!sameFile(info,current))throw new Error("Runtime file identity changed");
      await dir.verify();
      if(!sameFile(current,await lstat(target)))throw new Error("Runtime file identity changed");
      // No O_TRUNC before fstat: it would modify an unverified file.
      await fh.truncate(0);
      await fh.writeFile(content);
      await fh.sync();
    }finally{await fh.close()}
  }finally{await dir.close()}
}
async function fileSizes(dir,files=new Map()) {
  for(const entry of await readdir(dir,{withFileTypes:true}).catch(err=>{if(err.code==="ENOENT")return [];throw err})){
    if(entry.name==="audiences"&&entry.isDirectory()&&basename(dirname(dir))==="rpc")continue;
    const path=join(dir,entry.name);
    if(entry.isDirectory())await fileSizes(path,files);
    else if(entry.isFile())files.set(path,(await lstat(path)).size);
  }
  return files;
}
// Decode one potentially large body at a time. Bound the decoded backlog
// separately, including requests waiting on their own user's queue. Never
// wait for a different user's inference to free a slot.
let largeRequestTail=Promise.resolve(),stagingBytes=0;
async function readLargeChat(req) {
  const prior=largeRequestTail;
  let release;
  largeRequestTail=new Promise(resolve=>{release=resolve});
  await prior;
  try{
    const {body,length}=await readBody(req,maxChatBody);
    if(stagingBytes+length>2*maxChatBody)throw new Error("Chat upload staging busy");
    stagingBytes+=length;
    let pending=true;
    return {body,staged(){if(pending){stagingBytes-=length;pending=false}}};
  }finally{release()}
}
async function serializeUser(userID,fn){
  const prior=userQueue.get(userID)||Promise.resolve();
  let release;
  const done=new Promise(resolve=>{release=resolve});
  userQueue.set(userID,done);
  await prior;
  try{return await fn()}finally{release();if(userQueue.get(userID)===done)userQueue.delete(userID)}
}
async function ensureDescendant(base,...parts){
  let path=base;
  for(const part of parts){
    if(!part||part==="."||part===".."||part.includes("/")||part.includes("\\")||part.includes("\0"))throw new Error("Invalid runtime directory");
    path=join(path,part);
    await mkdir(path,{mode:0o700}).catch(error=>{if(error.code!=="EEXIST")throw error});
    const info=await lstat(path);
    if(!info.isDirectory()||info.isSymbolicLink())throw new Error("Invalid runtime directory");
  }
  return path;
}
// Keep existing version paths usable by suspended turns and native history.
// All newly materialized versions live in the private skill-cache.
async function skillCacheName(dir,s){
  const prior=await lstat(join(dir,"skills",s.skill_id,String(s.version))).catch(error=>{
    if(error.code==="ENOENT")return null;
    throw error;
  });
  return prior?"skills":"skill-cache";
}
async function skillFiles(userID,dir, skills,signal=null) {
  const files=[];
  for (const s of skills || []) {
    assertID(s.skill_id);
    if (!Number.isSafeInteger(s.version) || s.version<1 || sha(s.content)!==s.content_hash) throw new Error("invalid skill snapshot");
    const target=await ensureDescendant(dir,await skillCacheName(dir,s),s.skill_id,String(s.version));
    const file=join(target,"SKILL.md");
    // Runtime-controlled data, never copied into a repository.
    await checkedWrite(userID,file,s.content,{mode:0o400,flag:"wx",signal}).catch(async err => {
      if (err.code!=="EEXIST") throw err;
      if (sha(await runtimeRead(file))!==s.content_hash) throw new Error("skill snapshot mismatch");
    });
    for(const ref of s.references||[]){
      validateSkillReference(ref);
      const dest=join(target,ref.path);
      await ensureDescendant(target,...ref.path.split("/").slice(0,-1));
      // Reuse a verified immutable snapshot on resume, even if the source is retired.
      const existing=await lstat(dest).catch(e=>{if(e.code==="ENOENT")return null;throw e});
      if(existing){
        if(!existing.isFile()||existing.size!==ref.size||sha(await runtimeRead(dest,ref.size))!==ref.content_hash)throw new Error("skill reference snapshot mismatch");
        continue;
      }
      const body=await skillReference(userID,s,ref);
      await checkedWrite(userID,dest,body,{mode:0o400,flag:"wx",signal}).catch(async err=>{
        if(err.code!=="EEXIST"||sha(await runtimeRead(dest,ref.size))!==ref.content_hash)throw new Error("skill reference snapshot mismatch");
      });
    }
    files.push(file);
  }
  return files;
}
function validateSkillReference(ref){
  if(typeof ref.path!=="string"||ref.path.length>512||/[\\:\x00\r\n]/.test(ref.path)||ref.path.split("/").some(p=>!p||p.startsWith(".")||p.length>255)||ref.path.toLowerCase()==="skill.md"||!Number.isSafeInteger(ref.size)||ref.size<0||ref.size>1048576||!(/^[a-f0-9]{64}$/).test(ref.content_hash))
    throw new Error("invalid skill reference");
}
async function skillReference(userID,s,ref){
  validateSkillReference(ref);
  let file=root;
  const parts=[assertID(userID),"skill-files",assertID(s.skill_id),String(s.version),...ref.path.split("/")];
  for(let j=0;j<parts.length;j++){
    file=join(file,parts[j]);
    const info=await lstat(file);
    if(j===parts.length-1 ? !info.isFile()||info.size!==ref.size : !info.isDirectory())throw new Error("invalid skill reference path");
  }
  const body=await runtimeRead(file,ref.size);
  if(body.length!==ref.size||sha(body)!==ref.content_hash)throw new Error("invalid skill reference hash");
  return body;
}
const historyScope=Symbol("historyScope");
function scopeChat(body,endpoint){
  if(Object.hasOwn(body,"webhook_permission"))throw publicError("cli_action_denied","Webhook admission required");
  body.background=endpoint!=="/chat";
  const scope=conversationScope(body);
  if(privateMemory(scope)){
    if(scope.memoryMode==="read_only"&&(!/^[a-f0-9]{64}$/.test(body.audience_key)||body.history_audience!==body.audience_key))throw new Error("Missing private audience");
    if(/^[a-f0-9]{64}$/.test(body.audience_key)&&body.history_audience===body.audience_key)
      body[historyScope]=sha("owner:"+body.audience_key);
    return;
  }
  delete body.memory_sync;
  delete body.memory_delta;
  if(body.permission==="memory_upkeep")throw new Error("Invalid memory upkeep scope");
  body.memory="";
  const scoped=/^[a-f0-9]{64}$/.test(body.audience_key)&&body.history_audience===body.audience_key;
  if(!scoped)delete body.external_session_id;
  if(!scoped&&Number.isInteger(body.handoff_context_bytes)&&body.handoff_context_bytes>0){
    body.message=Buffer.from(body.message).subarray(body.handoff_context_bytes).toString("utf8");
    delete body.handoff_context_bytes;
  }
  body[historyScope]=sha(JSON.stringify([endpoint,scope,body.audience_key,body.owner_worker_memory_save]));
}
function historyPath(userID,bot,key,body){
  const parts=[userID,"bots",bot,"rpc",key];
  if(body[historyScope])parts.push("audiences",body[historyScope]);
  return parts;
}
async function postUsage(data){
  const res=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/v1/token-usage",{
    method:"POST",redirect:"error",signal:AbortSignal.timeout(3000),
    headers:{Authorization:"Bearer "+secret,"Content-Type":"application/json"},
    body:JSON.stringify(data)
  });
  await res.body?.cancel();
}

async function chat(body, staging, control=null, onFrame=null, staged) {
  const userID=assertID(body.user_id);
  const turnID=body.turn_id==null?null:assertID(body.turn_id);
  const resultID=body.message_id==null?turnID:assertID(body.message_id);
  const images=validatedImages(body.images);
  delete body.images;
  promptBytes(body.message,images);
  const {dir,cacheKey}=staging;
  if(active.has(cacheKey))throw new Error("CLI session busy");
  active.add(cacheKey);
  let externalMcpToken;
  try{
    checkChatAbort(control);
    externalMcpToken=mcp.issueGrant({...body,background:staging.background});
    control.mcpToken=externalMcpToken;
    const turnContext=mcp.turnContext(externalMcpToken);
    control.correlationID=turnContext.correlationID;
    turnContext.onHandoffTimeout(()=>{
      if(control.external?.awaitingApproval())return false;
      control.handoffExpired=true;
      stopChat(control);
    });
    await ensureDescendant(dirname(dir),basename(dir));
    const run_id=randomUUID().replaceAll("-","");
    return await externalChat(body,control,{
      usage:usageReporter(body,(usage,provider)=>postUsage({user_id:userID,bot_id:body.bot_id,engine:body.engine,provider,run_id,usage})),
      dir,root,images,staged,turnID:resultID,timeout,
      checkAbort:()=>checkChatAbort(control),checkQuota:bytes=>checkQuota(userID,bytes,control.signal),
      ensureDescendant,runtimeRead,
      checkedWrite:(path,content,options)=>checkedWrite(userID,path,content,{...options,signal:control.signal}),
      skillFiles:(path,skills)=>skillFiles(userID,path,skills,control.signal),
      onDelta:control.onDelta,onFrame:control.onFrame,
      ...turnContext,mcpURL:mcp.url,mcpToken:externalMcpToken,setMCPRedactor:clean=>mcp.setRedactor(externalMcpToken,clean),
    });
  } finally {
    if(externalMcpToken)mcp.revokeGrant(externalMcpToken);
    delete control.mcpToken;
    active.delete(cacheKey);
  }
}

let lastStagingCleanup=0;
async function cleanupScheduleStaging(stageRoot) {
  if(Date.now()-lastStagingCleanup<60000)return;
  lastStagingCleanup=Date.now();
  // The only entries here are private turn copies, never account data.
  // Remove abandoned copies after the longest bounded turn could finish.
  const cutoff=Date.now()-Math.max(20*60*1000,timeout*2+60000);
  for(const entry of await readdir(stageRoot,{withFileTypes:true})){
    if(!entry.isDirectory()||!entry.name.startsWith("turn-"))continue;
    const path=join(stageRoot,entry.name);
    const info=await lstat(path).catch(()=>null);
    if(info&&info.mtimeMs<cutoff)await rm(path,{recursive:true,force:true});
  }
}

// Inference always uses a private transcript. Staging must not change the
// turn's MCP authority, admission queue, abort semantics or history audience.
async function stagedChat(body,control,onFrame,{background,collaboration,staged}) {
  const userID=assertID(body.user_id),bot=assertID(body.bot_id),key=assertID(body.session_key,64);
  const token=assertID(body.token,64);
  const resultID=body.message_id??body.turn_id;
  const upkeep=body.permission==="memory_upkeep";
  if(background&&(!upkeep&&body.permission!=="plain_chat" || body.images?.length))throw new Error("Invalid background turn");
  if(collaboration){
    assertID(body.turn_id);
    if(body.external||body.project||body.project_id)throw new Error("Invalid collaboration turn");
  }
  const cacheKey=userID+"/"+bot+"/"+key;
  const stageKey=cacheKey+"/staged";
  const target=join(root,...historyPath(userID,bot,key,body));
  if(active.has(cacheKey))throw new Error("CLI session busy");
  active.add(cacheKey);
  let staging;
  try {
    checkChatAbort(control);
    const validate=async(commit=false)=>{
      if(!background)return;
      const validateTool=collaboration?"collaboration_turn_valid":"schedule_turn_valid";
      const valid=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/tools/"+validateTool,{
        method:"POST",headers:{"Authorization":"Bearer "+token,"Content-Type":"application/json"},
        body:JSON.stringify({commit}),signal:deadlineSignal(10000,control?.signal),
      });
      if(!valid.ok)throw publicError("session_unavailable","会话已不可用");
    };
    if(!upkeep)await validate();
    const stageRoot=join(root,".scheduled-turns");
    await mkdir(stageRoot,{recursive:true,mode:0o700});
    await cleanupScheduleStaging(stageRoot).catch(()=>{});
    staging=await mkdtemp(join(stageRoot,"turn-"));
    const dir=join(staging,"transcript");
    if(upkeep){
      // The private transcript is discarded even when the model changes nothing.
      return await chat(body,{dir,cacheKey:stageKey,target:dir,background},control,null);
    }
    await ensureDescendant(root,...historyPath(userID,bot,key,body));
    await cp(target,dir,{recursive:true,errorOnExist:true,force:false,filter:source=>{
      const file=basename(source);
      if(source===join(target,"audiences"))return false;
      // Prior turn result caches stay in the live directory. Only this
      // message's cache is relevant if its runtime response was retried.
      return ![".skiff-turn-capability","ext-home","external-history-next","external-history-prev","external-chat.json.tmp"].includes(file)&&!file.endsWith(".previous")&&(!file.startsWith(".skiff-turn-result-")||file===".skiff-turn-result-"+resultID+".json");
    }});
    // The staged turn uses its own read-only Bot context and native history.
    const reply=await chat(body,{dir,cacheKey:stageKey,background},control,onFrame,staged);
    if(reply.memory_need_full||reply.history_need_handoff)return reply;
    const stagedFiles=await fileSizes(dir);
    await leaseQuota(userID,async()=>{
      await validate(true);
      checkChatAbort(control);
      const current=await fileSizes(target);
      const destination=file=>join(target,relative(dir,file));
      const growth=[...stagedFiles].reduce((sum,[file,size])=>sum+size-(current.get(destination(file))||0),0);
      await checkQuota(userID,Math.max(0,growth),control?.signal);
      checkChatAbort(control);
      // Replace files atomically rather than moving the live directory away:
      // a process crash cannot make an existing transcript disappear.
      const metadata=[];
      for(const file of stagedFiles.keys()){
        const rel=relative(dir,file),dest=destination(file);
        if(rel.startsWith(".skiff-turn-result-")){metadata.push([file,dest]);continue}
        if(rel.startsWith("external-history/")||rel==="bot-workspace/MEMORY.md"&&body.memory_sync&&body.memory===undefined)continue;
        if(rel==="external-chat.json"){
          metadata.push([file,dest]);continue;
        }
        await ensureDescendant(target,...relative(target,dirname(dest)).split("/").filter(Boolean));
        await rename(file,dest);
      }
      // Result caches become visible only after native history and its
      // reference are installed, not halfway through the staging commit.
      metadata.sort(([a],[b])=>Number(a.includes(".skiff-turn-result-"))-Number(b.includes(".skiff-turn-result-")));
      await publishExternalHistory(target,join(dir,"external-history"),metadata,bytes=>checkQuota(userID,bytes,control?.signal));
    },control?.signal);
    return reply;
  } finally {
    try{
      if(staging)await rm(staging,{recursive:true,force:true});
    }finally{active.delete(cacheKey)}
  }
}

setInterval(()=>{
  const now=Date.now();
  for(const [key,expiresAt] of canceledTurns)if(expiresAt<=now)canceledTurns.delete(key);
},10000).unref();
const server=http.createServer(async(req,res)=>{
  if(req.method==="GET"&&req.url==="/healthz"){output(res,200,{ok:true,sessions:runningChats.size});return}
  if(!authorized(req)){output(res,401,{error:"unauthorized"});return}
  if(req.url.startsWith("/internal/user-cli/")){
    try{
      const {body}=await readBody(req,16384,true);
      const controller=new AbortController();
      res.on("close",()=>{if(!res.writableEnded)controller.abort()});
      if(req.method==="POST"&&req.url==="/internal/user-cli/test"){
        output(res,200,await testModel(body,controller.signal));return;
      }
      if(req.method==="POST"&&req.url==="/internal/user-cli/device-tools")output(res,200,await deviceTools.handle(body));
      else output(res,200,await userCLI.handle(req.method,req.url.slice("/internal/user-cli".length),body,controller.signal));
    }catch(e){output(res,[400,404,409,429].includes(e.status)?e.status:503,{error:"Login unavailable"})}
    return;
  }
  const upkeep=req.url==="/memory-upkeep";
  const background=upkeep||req.url==="/scheduled-chat"||req.url==="/collaboration-chat";
  const conversation=req.url==="/chat"||background;
  if(req.method!=="POST"||!conversation&&!["/chat/abort","/cloud-agents/probe"].includes(req.url)){output(res,404,{error:"not found"});return}
  let control,staged,disconnected=false,stream=false;
  const started=Date.now();
  const chatFrames=conversation&&req.headers.accept==="application/x-ndjson"?chatStreamResponse(res):null;
  const sendEvent=value=>{
    if(!res.destroyed&&!res.writableEnded)res.write("data: "+JSON.stringify(value)+"\n\n");
  };
  if(conversation){
    const premature=()=>{
      if(res.writableEnded)return;
      disconnected=true;
      if(control){
        control.transportAborted=true;
        stopChat(control);
      }
    };
    // IncomingMessage close is also emitted after normal body consumption.
    req.on("close",()=>{if(!req.complete)premature()});
    res.on("close",premature);
  }
  try {
    const run=async()=>{
      const declaredLength=Number(req.headers["content-length"]);
      const large=req.url==="/chat"&&(!Number.isFinite(declaredLength)||declaredLength>maxMessageBody);
      const upload=await (large?readLargeChat(req):readBody(req,maxMessageBody,req.url==="/cloud-agents/probe"));
      staged=upload.staged;
      const {body}=upload;
      if(req.url==="/cloud-agents/probe")return probeCloudAgents(body?.rescan===true).catch(()=>{throw new Error("Cloud agent probe unavailable")});
      if(req.url==="/chat/abort")return abortChat(body);
      if(conversation){
        const userID=assertID(body.user_id);
        const collaboration=req.url==="/collaboration-chat";
        const options={background,collaboration,staged};
        if((body.permission==="memory_upkeep")!==upkeep)throw new Error("Invalid upkeep capability");
        if(upkeep&&!body.turn_id)throw new Error("Missing upkeep turn");
        scopeChat(body,req.url);
        assertID(body.bot_id);assertID(body.token,64);
        const key=userID+":"+assertID(body.session_key,64);
        const turnID=body.turn_id==null?null:assertID(body.turn_id);
        if(body.message_id!=null)assertID(body.message_id);
        // Login probes, platform scans and chat dispatch share one registry.
        const lease=req.headers["x-model-lease"];
        if(body.engine!=="agy"&&!(body.engine==="pi"&&body.auth_kind==="cli_login"&&/^[0-9a-f]{64}$/.test(lease)))throw publicError("chat_engine_unavailable","不支持的云端智能体");
        if(wasCanceled(key,turnID))throw chatCanceled();
        const previous=runningChats.get(key);
        if(previous&&!previous.signal.aborted)throw new Error("Chat session busy");
        let finish;
        const abortController=new AbortController();
        control={turnID,lease,explicitCanceled:false,transportAborted:disconnected,started:false,abortController,signal:abortController.signal,done:new Promise(resolve=>{finish=resolve})};
        runningChats.set(key,control);
        // Delayed redaction timers or CLI output cannot emit an old fragment
        // once abort has marked its exact control canceled.
        const frames=chatFrames?frame=>{if(!control.signal.aborted)chatFrames(frame)}:null;
        control.onFrame=frames;
        if((req.headers.accept||"").split(",").some(value=>value.trim().split(";")[0]==="text/event-stream")){
          stream=true;
          if(!res.destroyed){
            res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-store","X-Accel-Buffering":"no"});
            res.flushHeaders();
          }
          control.onDelta=text=>{if(!control.signal.aborted)sendEvent({type:"delta",text})};
        }
        try{
          const execute=async()=>{
            if(previous)await previous.done;
            control.started=true;checkChatAbort(control);
            const reply=await stagedChat(body,control,frames,options);
            checkChatAbort(control);
            return reply;
          };
          return await (background||body.engine==="pi"?execute():serializeUser(userID,execute));
        }catch(error){
          checkChatAbort(control);
          if(error.publicCode||error.quota)throw error;
          // Never expose filesystem paths or provider diagnostics from the
          // external CLI setup, staging or storage lease.
          throw publicError("chat_external_failed","外部智能体未能完成对话，请检查引擎安装、登录与模型配置");
        }finally{
          if(runningChats.get(key)===control)runningChats.delete(key);
          finish();
        }
      }
    };
    const value=await run();
    if(!res.destroyed){
      if(stream){sendEvent({type:"done",...value});res.end()}
      else if(chatFrames&&res.headersSent)res.end(JSON.stringify({type:"result",body:value})+"\n");
      else output(res,200,value);
    }
  } catch(error) {
    if(conversation){
      const category=error.quota?"quota_exceeded":error.name==="TimeoutError"?"model_timeout":
        ["storage_busy","storage_unavailable","model_timeout","empty_reply","cli_action_denied","cli_incomplete","session_unavailable","chat_canceled","chat_external_failed","cli_auth_required","cli_not_found","cli_model_unavailable","cli_quota_exhausted","cli_input_too_large","model_image_unsupported","approval_expired"].includes(error.publicCode)?error.publicCode:"runtime_failed";
      console.error(JSON.stringify({event:"chat_failure",class:category,correlation_id:control?.correlationID??randomUUID(),elapsed_ms:Date.now()-started,attempt:1}));
    }
    if(res.destroyed)return;
    const expired=error.publicCode==="approval_expired";
    const status=error.quota?413:expired?409:error.publicCode?422:503;
    const code=expired?"APPROVAL_EXPIRED":error.publicCode;
    const body=error.quota||{...(code?{code}:{}),error:String(error.message).slice(0,400)};
    if(stream){
      sendEvent({type:"error",code:"chat_external_failed",...body});
      res.end();
    }else if(chatFrames&&res.headersSent){
      res.end(JSON.stringify({type:"error",status,body})+"\n");
    }else output(res,status,body);
  }finally{
    // Cached replies, validation errors and cancellation can skip staging.
    staged?.();
  }
});
server.requestTimeout=0;
server.listen(Number(process.env.BOT_RUNTIME_PORT||8090),"0.0.0.0");
