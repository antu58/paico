import http from "node:http";
import { LoginManager } from "./user-cli.mjs";
const userCLI = new LoginManager();
import { spawn } from "node:child_process";
import { mkdir, open, unlink, readdir, lstat, rm, rename, mkdtemp, cp, realpath, utimes } from "node:fs/promises";
import { constants, unlinkSync, createReadStream, createWriteStream } from "node:fs";
import { pipeline } from "node:stream/promises";
import { once } from "node:events";
import { join, dirname, relative, basename } from "node:path";
import { createHash, timingSafeEqual } from "node:crypto";
import { validatedImages, promptBytes, chatCatalog, maxMessageBody, maxChatBody, maxRPCRecord } from "./attachments.mjs";
import { readChecked, pinnedDirectory } from "./files.mjs";
import { loadRuntimeCatalog } from "./llm-catalog.mjs";
import { engines as externalEngines, probeCloudAgents, redactor } from "./cloud-agents.mjs";
import { assistantTextStream, chatStreamResponse, redactedTextProjection } from "./chat-stream.mjs";
import { externalChat, publishExternalHistory } from "./external-chat.mjs";
import { botTurnRules, syncBotContext, withoutCapability, preserveOwnerProjectPaths, conversationScope, privateMemory } from "./bot-context.mjs";
import { startSkiffMCP } from "./skiff-mcp.mjs";

const configuredRoot = process.env.BOT_WORKSPACES_DIR || process.env.WORKSPACE_ROOT || "/data/bot-workspaces";
await mkdir(configuredRoot,{recursive:true,mode:0o700});
const root=await realpath(configuredRoot);
const secret = process.env.BOT_RUNTIME_SECRET || process.env.PI_RUNTIME_SECRET || "";
if (secret.length < 32) throw new Error("BOT_RUNTIME_SECRET required");
const idle = Number(process.env.PI_IDLE_SECONDS || 120) * 1000;
const timeout = Number(process.env.PI_TURN_SECONDS || 480) * 1000;
const mcp=await startSkiffMCP({ttl:timeout+60000,paths:[root]});
const sessions = new Map();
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
  if(control?.transportAborted)throw chatInterrupted();
}
function stopChat(control){
  control.abortController.abort();
  if(control.mcpToken)mcp.revokeGrant(control.mcpToken);
  // Pi's session grant is reusable, but the interrupted turn lease is not.
  if(control.rpc){
    mcp.deactivateTurn(control.rpc.mcpToken);
    control.rpc.abort();
  }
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
async function fileGrowth(file,content) {
  const info=await lstat(file).catch(err=>{if(err.code==="ENOENT")return null;throw err});
  if(info&&(!info.isFile()||info.nlink!==1))throw new Error("Invalid runtime file");
  return Math.max(0,Buffer.byteLength(content)-(info?.size||0));
}
const sameFile=(a,b)=>a&&b&&a.dev===b.dev&&a.ino===b.ino&&b.isFile()&&b.nlink===1;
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
async function checkedTruncate(file,size){
  const info=await lstat(file);
  const fh=await open(file,constants.O_WRONLY|constants.O_NOFOLLOW|(constants.O_NONBLOCK||0));
  try{
    if(!sameFile(info,await fh.stat()))throw new Error("Runtime file identity changed");
    await fh.truncate(size);await fh.sync();
  }finally{await fh.close()}
}
// Pi appends its own JSONL history. Preserve the previous lengths so failed
// turns and unexpectedly large responses cannot leave duplicate inputs or an
// over-quota transcript when the server retries the original message.
async function fileSizes(dir,files=new Map()) {
  for(const entry of await readdir(dir,{withFileTypes:true}).catch(err=>{if(err.code==="ENOENT")return [];throw err})){
    if(entry.name==="audiences"&&entry.isDirectory()&&basename(dirname(dir))==="rpc")continue;
    const path=join(dir,entry.name);
    if(entry.isDirectory())await fileSizes(path,files);
    else if(entry.isFile())files.set(path,(await lstat(path)).size);
  }
  return files;
}
async function rollbackGrowth(dir,before) {
  for(const [file,size] of await fileSizes(dir)){
    if(!before.has(file))await rm(file,{force:true});
    else if(size>before.get(file))await checkedTruncate(file,before.get(file));
  }
}
// Pi 1.8 filters --continue by the cwd recorded in the native JSONL header.
// The Bot cwd moved into bot-workspace, and scheduled copies temporarily use
// a different path. Rebase just that header; stream the complete remaining
// history unchanged and preserve recency ordering.
async function rebasePiHistory(userID,sessionDir,from,to){
  for(const entry of await readdir(sessionDir,{withFileTypes:true}).catch(error=>{if(error.code==="ENOENT")return [];throw error})){
    if(!entry.isFile()||!entry.name.endsWith(".jsonl"))continue;
    const file=join(sessionDir,entry.name),info=await lstat(file);
    const fh=await open(file,constants.O_RDONLY|constants.O_NOFOLLOW|constants.O_NONBLOCK);
    let header,newline;
    try{
      if(!sameFile(info,await fh.stat()))throw new Error("Invalid Pi history");
      const buffer=Buffer.alloc(Math.min(info.size,64<<10));
      const {bytesRead}=await fh.read(buffer,0,buffer.length,0);
      newline=buffer.subarray(0,bytesRead).indexOf(10);
      if(newline<0)continue;
      try{header=JSON.parse(buffer.subarray(0,newline).toString("utf8"))}catch{continue}
    }finally{await fh.close()}
    if(header?.type!=="session"||!from.includes(header.cwd)||header.cwd===to)continue;
    const replacement=JSON.stringify({...header,cwd:to})+"\n";
    const temp=file+".cwd.tmp";
    // This replacement is private. Charge the net change at publication,
    // not the entire old transcript a second time.
    try{
      await checkedWrite(userID,temp,replacement,{mode:0o600,flag:"wx"});
      if(info.size>newline+1)await pipeline(createReadStream(file,{start:newline+1}),createWriteStream(temp,{flags:"a"}));
      await utimes(temp,info.atime,info.mtime);
      await rename(temp,file);
    }finally{await rm(temp,{force:true})}
  }
}
async function quotaPrompt(userID,dir,rpc,message,before,images=[],recordResult=null,mapReply=null,onFrame=null,control=null,staged) {
  try {
    await checkQuota(userID,promptBytes(message,images),control?.signal);
    checkChatAbort(control);
    let reply=await rpc.prompt(message,images,onFrame,staged);
    checkChatAbort(control);
    if(mapReply)reply=mapReply(reply);
    await checkQuota(userID,0,control?.signal);
    checkChatAbort(control);
    if(recordResult)await recordResult(reply);
    checkChatAbort(control);
    return reply;
  } catch(error){
    if(control?.signal.aborted){
      rpc.abort();
      await rpc.exited;
      // Acknowledged, settled Pi aborts have a native transcript. Keep it
      // only if it is safely within quota. For a wedged process, restore the
      // previous lengths; never let an incomplete JSONL tail survive.
      let keepHistory=false;
      if(rpc.gracefullyAborted)try{
        await checkQuota(userID,0,AbortSignal.timeout(300));keepHistory=true;
      }catch{}
      if(!keepHistory)await rollbackGrowth(dir,before);
      else control.keepHistory=true;
      checkChatAbort(control);
    }
    // Check even failed model turns: Pi may already have appended input.
    let quota=error.quota?error:null;
    if(!quota)try{await checkQuota(userID)}catch(e){if(e.quota)quota=e}
    // The subprocess must stop before restoring the persisted history; an
    // in-memory Pi session can otherwise carry the rejected input forward.
    rpc.close();
    await rpc.exited;
    await rollbackGrowth(dir,before);
    throw quota||error;
  }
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
async function runtimeGrowth(dir, catalog, skills, system, cap) {
  let bytes=0;
  if(catalog)bytes+=await fileGrowth(join(dir,"agent","models.json"),catalog);
  if(system!=null)bytes+=await fileGrowth(join(dir,"system.md"),system);
  if(cap!=null)bytes+=await fileGrowth(join(dir,".skiff-turn-capability"),cap);
  for(const s of skills||[]){
    assertID(s.skill_id);
    if(!Number.isSafeInteger(s.version)||s.version<1||sha(s.content)!==s.content_hash)throw new Error("invalid skill snapshot");
    const cache=join(dir,await skillCacheName(dir,s),s.skill_id,String(s.version));
    bytes+=await fileGrowth(join(cache,"SKILL.md"),s.content);
    if((s.references||[]).length>128)throw new Error("too many skill references");
    for(const ref of s.references||[]){
      // Validate before joining a manifest path. Actual byte/hash verification
      // happens immediately before materialization.
      if(typeof ref.path!=="string"||/[\\:\x00\r\n]/.test(ref.path)||ref.path.split("/").some(p=>!p||p.startsWith("."))||!Number.isSafeInteger(ref.size)||ref.size<0||ref.size>1048576)throw new Error("invalid skill reference");
      const dest=join(cache,ref.path);
      const info=await lstat(dest).catch(err=>{if(err.code==="ENOENT")return null;throw err});
      if(info&&!info.isFile())throw new Error("invalid skill reference");
      bytes+=Math.max(0,ref.size-(info?.size||0));
    }
  }
  return bytes;
}
function skillContext(skills) {
  return (skills||[]).map(s=>"\n<skill id=\""+s.skill_id+"\" version=\""+s.version+"\">\n"+s.content+"\n</skill>").join("");
}
class RPC {
  constructor(dir, options) {
    this.last=Date.now(); this.busy=false; this.dead=false; this.pending=null;
    this.signature=options.signature;
    this.mcpToken=options.mcpToken;
    this.mcpConfig=options.mcpToken?join(dir,"agent","mcp.json"):null;
    const args=["--mode","rpc","--no-extensions","--no-prompt-templates","--no-skills","--no-builtin-tools","--no-approve","--agent-dir",join(dir,"agent"),"--session-dir",options.sessionDir||join(dir,"sessions")];
    // --no-extensions also disables bundled extensions; explicitly select
    // only Pi's official MCP integration, never arbitrary installed plugins.
    args.push("--extension","builtin:mcp");
    if (options.continue) args.push("--continue");
    if (options.model) args.push("--model",options.model);
    if (options.thinking) args.push("--thinking",options.thinking);
    args.push("--append-system-prompt",options.system);
    for (const file of options.skills) args.push("--skill",file);
    // Explicit allowlist; no server runtime secret reaches the Pi subprocess.
    const env={PATH:process.env.PATH,HOME:dir,PI_CODING_AGENT_DIR:join(dir,"agent")};
    env.SKIFF_MCP_TOKEN=options.mcpToken;
    Object.assign(env,options.keys,options.toolEnv);
    this.child=spawn("pi",args,{cwd:options.cwd||dir,env,stdio:["pipe","pipe","pipe"]});
    this.exited=new Promise(resolve=>this.child.once("close",resolve));
    this.child.stderr.resume();
    this.child.stdin.on("error",()=>this.close("Pi input closed"));
    this.child.once("error",()=>this.close("Pi process start failed"));
    this.child.once("exit",()=>this.close("Pi process exited"));
    let buffer="";
    this.child.stdout.setEncoding("utf8");
    const onLine=line=>{
      let event; try {event=JSON.parse(line)} catch {return}
      const p=this.pending;if (!p) return;
      if(this.aborting){
        // Do not publish text once the server has fenced the turn. Pi 1.8
        // responds to abort only after becoming idle, including retries.
        if(event.type==="agent_settled")p.settled=event.aborted===true;
        if(event.type==="response"&&event.id==="abort"&&event.command==="abort"){
          this.gracefullyAborted=event.success===true&&p.settled===true;
          this.close("Pi turn aborted",750);
        }
        return;
      }
      if (p.command==="get_state") {
        if(event.type==="response" && event.id==="state" && event.command==="get_state"){
          if(!event.success)this.settle(new Error("Pi model state unavailable"));
          else this.settle(null,event.data?.model?.input?.includes("image")===true);
        }
        return;
      }
      // The RPC response may contain thinking/tool deltas. The projector
      // deliberately exposes only ordinary assistant text to the chat stream.
      p.onEvent?.(event);
      if (event.type==="response" && event.command==="prompt" && event.success===false) {
        this.settle(new Error("Pi rejected prompt; check runtime model credentials"));
      } else if (event.type==="response" && event.command==="prompt" && event.data?.disposition==="handled") {
        this.settle(new Error("Pi handled prompt without a model response"));
      } else if (event.type==="agent_end") {
        p.last=[...(event.messages||[])].reverse().find(m=>m.role==="assistant");
      } else if (event.type==="agent_settled") {
        const msg=p.last;
        if(event.aborted||msg?.stopReason==="error"||msg?.stopReason==="aborted") this.settle(new Error("Pi model request failed"));
        else {
          const text=(msg?.content||[]).filter(x=>x.type==="text").map(x=>x.text).join("\n");
          if (!text.trim()) this.settle(publicError("empty_reply","模型未返回答复")); else this.settle(null,{text});
        }
      }
    };
    // Strict JSONL: split only on LF (U+2028/U+2029 inside JSON are valid).
    this.child.stdout.on("data",chunk=>{
      buffer+=chunk;
      let pos;
      while((pos=buffer.indexOf("\n"))>=0){
        if(pos>maxRPCRecord){buffer="";this.close("Pi protocol record too large");return}
        onLine(buffer.slice(0,pos));buffer=buffer.slice(pos+1);
      }
      if(buffer.length>maxRPCRecord){buffer="";this.close("Pi protocol record too large")}
    });
  }
  settle(err,value) {
    const p=this.pending;if (!p)return;
    this.pending=null;clearTimeout(p.timer);
    this.busy=false;this.last=Date.now();
    if(err)p.reject(err);else p.resolve(value);
  }
  close(reason="Pi stopped",killDelay=2000) {
    if(this.dead)return;this.dead=true;
    if(this.mcpToken){
      mcp.revokeGrant(this.mcpToken);
      try{unlinkSync(this.mcpConfig)}catch{}
    }
    this.settle(reason==="Pi turn timed out"?publicError("model_timeout","模型响应超时"):new Error(reason));this.child.kill("SIGTERM");
    const child=this.child;setTimeout(()=>{if(child.exitCode===null&&child.signalCode===null)child.kill("SIGKILL")},killDelay).unref();
  }
  abort() {
    if(this.dead||this.aborting)return;
    this.aborting=true;
    if(!this.pending||this.pending.command==="get_state"){
      this.close("Pi turn aborted",750);return;
    }
    const p=this.pending;
    p.onEvent=null;clearTimeout(p.timer);
    // Give the official RPC a short grace period to finish its JSONL write.
    // Always rebuild after cancel so late native events cannot land in the
    // next turn's projector or carry stale capabilities into another prompt.
    p.timer=setTimeout(()=>this.close("Pi abort acknowledgement timed out",750),750);
    this.child.stdin.write(JSON.stringify({id:"abort",type:"abort"})+"\n");
  }
  async supportsImages() {
    if(this.dead||this.busy)throw new Error("Pi session busy or unavailable");
    this.busy=true;
    return new Promise((resolve,reject)=>{
      const timer=setTimeout(()=>this.close("Pi model state timed out"),30000);
      this.pending={command:"get_state",resolve,reject,timer};
      this.child.stdin.write(JSON.stringify({id:"state",type:"get_state"})+"\n");
    });
  }
  async prompt(message, images, onFrame=null, staged) {
    if(this.dead||this.busy)throw new Error("Pi session busy or unavailable");
    this.busy=true;
    return new Promise((resolve,reject)=>{
      const timer=setTimeout(()=>this.close("Pi turn timed out"),timeout);
      this.pending={resolve,reject,timer,onEvent:onFrame?assistantTextStream(onFrame):null};
      this.child.stdin.write(JSON.stringify({id:"turn",type:"prompt",message,...(images?.length?{images}:{})})+"\n",staged);
      images.length=0;
    });
  }
}
// Keep the original cancellation/cleanup key. A restricted audience never
// reuses legacy owner results, native sessions, or a CLI's external ref.
const historyScope=Symbol("historyScope");
function scopeChat(body,endpoint){
  body.background=endpoint!=="/chat";
  const scope=conversationScope(body);
  if(privateMemory(scope))return;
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
async function chat(body, staging, control=null, onFrame=null, staged) {
  const userID=assertID(body.user_id);
  const turnID=body.turn_id==null?null:assertID(body.turn_id);
  const resultID=body.message_id==null?turnID:assertID(body.message_id);
  const images=validatedImages(body.images);
  delete body.images;
  const incoming=promptBytes(body.message,images);
  const {dir,cacheKey}=staging;
  if(active.has(cacheKey))throw new Error("Pi session busy");
  active.add(cacheKey);
  const cap=join(dir,".skiff-turn-capability");
  let externalMcpToken,piMcpToken;
  try{
  if(body.engine&&body.engine!=="pi"){
    if(!externalEngines.includes(body.engine))throw publicError("chat_engine_unavailable","不支持的云端智能体");
    checkChatAbort(control);
    externalMcpToken=mcp.issueGrant({...body,background:staging.background});
    control.mcpToken=externalMcpToken;
    await closeCachedRPC(cacheKey);
    await ensureDescendant(dirname(dir),basename(dir));
    return await externalChat(body,control,{
      dir,root,images,staged,turnID:resultID,timeout,scheduled:staging?.scheduled,
      checkAbort:()=>checkChatAbort(control),checkQuota:bytes=>checkQuota(userID,bytes,control.signal),
      ensureDescendant,runtimeRead,
      checkedWrite:(path,content,options)=>checkedWrite(userID,path,content,{...options,signal:control.signal}),
      skillFiles:(path,skills)=>skillFiles(userID,path,skills,control.signal),
      onDelta:control.onDelta,onFrame:control.onFrame,
      mcpURL:mcp.url,mcpToken:externalMcpToken,setMCPRedactor:clean=>mcp.setRedactor(externalMcpToken,clean),
    });
  }
  // The server retries the same persisted user message, not a new upload.
  // A quota-accounted per-turn result also covers a lost HTTP response after
  // Pi committed its transcript. No attachment bytes are stored twice here.
  const resultFile=resultID?join(dir,".skiff-turn-result-"+resultID+".json"):null;
  if(resultID){
    const result=await runtimeRead(resultFile).then(body=>JSON.parse(body.toString("utf8"))).catch(err=>{if(err.code==="ENOENT")return null;throw err});
    checkChatAbort(control);
    if(result?.turn_id===resultID && typeof result.reply?.text==="string")return result.reply;
  }
  const config=loadRuntimeCatalog(body);
  const requestedModel=typeof body.model==="string"?body.model.trim():"";
  const model=config.select(requestedModel);
  const requestedThinking=typeof body.thinking==="string"?body.thinking.trim():"";
  const thinking=["off","minimal","low","medium","high","xhigh","max"].includes(requestedThinking)?requestedThinking:"";
  const catalog=chatCatalog(config.catalog,model);
  const catalogHash=sha(JSON.stringify([config.version,body.fuel_base_url,body.fuel_token]));
  const signature=sha(JSON.stringify([body[historyScope],model,thinking,body.name,body.persona,body.soul,body.memory,body.permission,body.webhook_permission,body.project,body.project_id,body.external,body.im_connector,body.has_connectors,body.has_received_collaborations,body.owner_memory_write,body.owner_worker_memory_save,body.memory_append_only,body.search_restricted,body.root_origin,body.workspace_write_mode,body.is_secretary,body.task_write_allowed,body.skills,catalogHash]));
  const previous=sessions.get(cacheKey);
  if(previous?.busy)throw new Error("Pi session busy");
  if(previous && (previous.dead||previous.signature!==signature))await closeCachedRPC(cacheKey);
  let rpc=sessions.get(cacheKey);
  const system=rpc?null:botTurnRules(body,staging?.scheduled)+"\nFollow PaiCo's Pai workspace rules in AGENTS.md and read SOUL.md and MEMORY.md for your current Pai identity and authorized context.\n"+withoutCapability(body,body.soul??("Name: "+body.name+"\nPersona:\n"+body.persona))+"\nMemory:\n"+withoutCapability(body,body.memory)+skillContext(body.skills);
  await checkQuota(userID,incoming+await runtimeGrowth(dir,catalog,body.skills,system,null),control?.signal);
  checkChatAbort(control);
  await ensureDescendant(dirname(dir),basename(dir));
  const write=(file,content,options)=>checkedWrite(userID,file,content,{...options,signal:control?.signal});
  const botDir=await syncBotContext(body,{dir,ensureDescendant,checkedWrite:write});
  await mkdir(join(dir,"agent"),{recursive:true,mode:0o700});
  await mkdir(join(dir,"sessions"),{recursive:true,mode:0o700});
  if(catalog)await write(join(dir,"agent","models.json"),catalog,{mode:0o600});
    const files=await skillFiles(userID,dir,body.skills,control?.signal);
    let before;
    if(!rpc){
      const sessionDir=join(dir,"sessions");
      const hasSessions=(await readdir(sessionDir)).some(x=>x.endsWith(".jsonl"));
      if(hasSessions)await rebasePiHistory(userID,sessionDir,[staging.target,join(staging.target,"bot-workspace")],botDir);
      const systemFile=join(dir,"system.md");
      await write(systemFile,system,{mode:0o600});
      const mcpConfig=join(dir,"agent","mcp.json");
      await write(mcpConfig,JSON.stringify({mcpServers:{skiff:{url:mcp.url,headers:{Authorization:"Bearer ${SKIFF_MCP_TOKEN}"},exposure:"direct"}}}),{mode:0o600});
      before=await fileSizes(dir);
      checkChatAbort(control);
      const token=mcp.issueSessionGrant({...body,background:staging.background});
      try{
        rpc=new RPC(dir,{signature,continue:hasSessions,cwd:botDir,mcpToken:token,model,thinking,system:systemFile,skills:files,keys:config.keys});
      }catch(error){mcp.revokeGrant(token);await rm(mcpConfig,{force:true});throw error}
      sessions.set(cacheKey,rpc);
    }
    if(control)control.rpc=rpc;
    checkChatAbort(control);
    if(images.length && !await rpc.supportsImages())throw new Error("Configured model does not support image attachments");
    checkChatAbort(control);
    const recordResult=resultID?async reply=>{
      const temp=resultFile+".tmp";
      const content=JSON.stringify({turn_id:resultID,reply});
      await write(temp,content,{mode:0o600});
      checkChatAbort(control);
      await rename(temp,resultFile);
    }:null;
    piMcpToken=rpc.mcpToken;
    mcp.activateTurn(piMcpToken,{turnID,serverCallbackToken:body.token});
    const secrets=[piMcpToken,body.token,secret,process.env.SKIFF_CALLBACK_URL,...Object.values(config.keys||{}),...Object.entries(process.env).filter(([name])=>/(?:SECRET|PASSWORD|TOKEN|_KEY|DATABASE_URL|SKIFF_CALLBACK_URL|^FILE_)/i.test(name)).map(([,value])=>value)];
    const clean=redactor(secrets,[root]);
    mcp.setRedactor(piMcpToken,clean);
    const cleanReply=value=>clean(value,{preserveProjectPaths:preserveOwnerProjectPaths(body)});
    const projection=onFrame?redactedTextProjection(onFrame,cleanReply,()=>[...secrets,root]):null;
    return await quotaPrompt(userID,dir,rpc,body.message,before||await fileSizes(dir),images,recordResult,reply=>{projection?.update(reply.text,true);return {...reply,text:cleanReply(reply.text)}},projection?.consume,control,staged);
  } finally {
    if(externalMcpToken)mcp.revokeGrant(externalMcpToken);
    if(piMcpToken)mcp.deactivateTurn(piMcpToken);
    if(control){
      if(control.signal.aborted&&control.rpc){
        control.rpc.abort();
        await control.rpc.exited;
      }
      delete control.mcpToken;delete control.rpc
    }
    await unlink(cap).catch(()=>{});
    active.delete(cacheKey);
  }
}

async function closeCachedRPC(key) {
  const rpc=sessions.get(key);
  if(!rpc)return;
  sessions.delete(key);
  const exited=rpc.child.pid&&rpc.child.exitCode===null&&rpc.child.signalCode===null
    ?once(rpc.child,"close").catch(()=>{}):Promise.resolve();
  rpc.close();
  await exited;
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
  if(background&&(!upkeep&&body.permission!=="plain_chat" || body.images?.length || (body.webhook_permission!=null&&!["analyze_only","auto_dispatch"].includes(body.webhook_permission))))throw new Error("Invalid background turn");
  if(collaboration){
    assertID(body.turn_id);
    if(body.external||body.project||body.project_id||body.webhook_permission)throw new Error("Invalid collaboration turn");
  }
  const cacheKey=userID+"/"+bot+"/"+key;
  const stageKey=cacheKey+"/staged";
  const external=body.engine&&body.engine!=="pi";
  const target=join(root,...historyPath(userID,bot,key,body));
  if(active.has(cacheKey))throw new Error("Pi session busy");
  active.add(cacheKey);
  let staging;
  try {
    checkChatAbort(control);
    await closeCachedRPC(cacheKey);
    const validate=async()=>{
      if(!background)return;
      const validateTool=collaboration?"collaboration_turn_valid":"schedule_turn_valid";
      const valid=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/tools/"+validateTool,{
        method:"POST",headers:{"Authorization":"Bearer "+token,"Content-Type":"application/json"},
        body:"{}",signal:deadlineSignal(10000,control?.signal),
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
      return await chat(body,{dir,cacheKey:stageKey,target:dir,scheduled:false,background},control,null);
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
    let reply,abort;
    try{
      reply=await chat(body,{dir,cacheKey:stageKey,target,scheduled:background&&!collaboration,background},control,onFrame,staged);
    }catch(error){
      if(background||!control?.keepHistory)throw error;
      // Only the native, settled abort transcript may survive explicit stop.
      abort=error;
    }
    const commitControl=abort?null:control;
    await closeCachedRPC(stageKey);
    if(!external)await rebasePiHistory(userID,join(dir,"sessions"),[join(dir,"bot-workspace")],join(target,"bot-workspace"));
    const stagedFiles=await fileSizes(dir);
    if(abort)for(const file of stagedFiles.keys())if(!relative(dir,file).startsWith("sessions/"))stagedFiles.delete(file);
    await leaseQuota(userID,async()=>{
      await validate();
      checkChatAbort(commitControl);
      const current=await fileSizes(target);
      const destination=file=>join(target,relative(dir,file));
      const growth=[...stagedFiles].reduce((sum,[file,size])=>sum+size-(current.get(destination(file))||0),0);
      await checkQuota(userID,Math.max(0,growth),commitControl?.signal);
      checkChatAbort(commitControl);
      // Replace files atomically rather than moving the live directory away:
      // a process crash cannot make an existing transcript disappear.
      const metadata=[];
      for(const file of stagedFiles.keys()){
        const rel=relative(dir,file),dest=destination(file);
        if(rel.startsWith(".skiff-turn-result-")){metadata.push([file,dest]);continue}
        if(external){
          if(rel.startsWith("external-history/"))continue;
          if(rel==="external-chat.json"){
            metadata.push([file,dest]);continue;
          }
          await ensureDescendant(target,...relative(target,dirname(dest)).split("/").filter(Boolean));
        }else await mkdir(dirname(dest),{recursive:true,mode:0o700});
        await rename(file,dest);
      }
      if(external){
        // Result caches become visible only after native history and its
        // reference are installed, not halfway through the staging commit.
        metadata.sort(([a],[b])=>Number(a.includes(".skiff-turn-result-"))-Number(b.includes(".skiff-turn-result-")));
        await publishExternalHistory(target,join(dir,"external-history"),metadata,bytes=>checkQuota(userID,bytes,control?.signal));
      }else for(const [file,dest] of metadata)await rename(file,dest);
    },commitControl?.signal);
    if(abort)throw abort;
    return reply;
  } finally {
    try{
      await closeCachedRPC(stageKey);
      if(staging)await rm(staging,{recursive:true,force:true});
    }finally{active.delete(cacheKey)}
  }
}

setInterval(()=>{
  for(const [key,rpc] of sessions)if(!active.has(key)&&!rpc.busy&&(rpc.dead||Date.now()-rpc.last>idle)){rpc.close();sessions.delete(key)}
  const now=Date.now();
  for(const [key,expiresAt] of canceledTurns)if(expiresAt<=now)canceledTurns.delete(key);
},Math.min(idle,10000)).unref();
const server=http.createServer(async(req,res)=>{
  if(req.method==="GET"&&req.url==="/healthz"){output(res,200,{ok:true,sessions:sessions.size});return}
  if(!authorized(req)){output(res,401,{error:"unauthorized"});return}
  if(req.url.startsWith("/internal/user-cli/")){
    try{
      const {body}=await readBody(req,16384,true);
      output(res,200,await userCLI.handle(req.method,req.url.slice("/internal/user-cli".length),body));
    }catch(e){output(res,e.status||400,{error:"Login unavailable"})}
    return;
  }
  const upkeep=req.url==="/memory-upkeep";
  const background=upkeep||req.url==="/scheduled-chat"||req.url==="/collaboration-chat";
  const conversation=req.url==="/chat"||background;
  if(req.method!=="POST"||!conversation&&!["/chat/abort","/cloud-agents/probe"].includes(req.url)){output(res,404,{error:"not found"});return}
  let control,staged,disconnected=false,stream=false;
  const started=Date.now();
  let requestID="";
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
        if(/^[a-f0-9]{32}$/.test(body.turn_id))requestID=body.turn_id;
        const options={background,collaboration,staged};
        if((body.permission==="memory_upkeep")!==upkeep)throw new Error("Invalid upkeep capability");
        if(upkeep&&!body.turn_id)throw new Error("Missing upkeep turn");
        scopeChat(body,req.url);
        // External webhook output is exposed only after final redaction.
        const rawFrames=body.webhook_permission?null:chatFrames;
        const external=!!body.engine&&body.engine!=="pi";
        // Legacy Pi calls have no abortable turn ID or unique chat session.
        if(!external&&!collaboration&&!body.turn_id)
          return background?stagedChat(body,null,rawFrames,options):serializeUser(userID,()=>stagedChat(body,null,rawFrames,options));
        assertID(body.bot_id);assertID(body.token,64);
        const key=userID+":"+assertID(body.session_key,64);
        const turnID=body.turn_id==null?null:assertID(body.turn_id);
        if(body.message_id!=null)assertID(body.message_id);
        if(external&&!externalEngines.includes(body.engine))throw publicError("chat_engine_unavailable","不支持的云端智能体");
        if(wasCanceled(key,turnID))throw chatCanceled();
        const previous=runningChats.get(key);
        if(previous&&!previous.signal.aborted)throw new Error("Chat session busy");
        let finish;
        const abortController=new AbortController();
        control={turnID,explicitCanceled:false,transportAborted:disconnected,started:false,abortController,signal:abortController.signal,done:new Promise(resolve=>{finish=resolve})};
        runningChats.set(key,control);
        // Delayed redaction timers or CLI output cannot emit an old fragment
        // once abort has marked its exact control canceled.
        const frames=rawFrames?frame=>{if(!control.signal.aborted)rawFrames(frame)}:null;
        control.onFrame=frames;
        if(external&&(req.headers.accept||"").split(",").some(value=>value.trim().split(";")[0]==="text/event-stream")){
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
          return await (background?execute():serializeUser(userID,execute));
        }catch(error){
          checkChatAbort(control);
          if(!external||error.publicCode||error.quota)throw error;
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
        ["storage_busy","storage_unavailable","model_timeout","empty_reply","session_unavailable","chat_canceled","chat_external_failed"].includes(error.publicCode)?error.publicCode:"runtime_failed";
      console.error(JSON.stringify({event:"chat_failure",class:category,request_id:requestID,elapsed_ms:Date.now()-started,attempt:1}));
    }
    if(res.destroyed)return;
    if(stream){
      sendEvent({type:"error",...(error.quota||{code:error.publicCode||"chat_external_failed",error:String(error.message).slice(0,400)})});
      res.end();
    }
    else if(chatFrames&&res.headersSent){
      const status=error.quota?413:error.publicCode?422:503;
      const body=error.quota||{...(error.publicCode?{code:error.publicCode}:{}),error:String(error.message).slice(0,400)};
      res.end(JSON.stringify({type:"error",status,body})+"\n");
    }
    else if(error.quota)output(res,413,error.quota);
    else if(error.publicCode)output(res,422,{code:error.publicCode,error:String(error.message).slice(0,400)});
    else output(res,503,{error:String(error.message).slice(0,400)});
  }finally{
    // Cached replies, validation errors and cancellation can skip staging.
    staged?.();
  }
});
server.requestTimeout=0;
server.listen(Number(process.env.PI_PORT||8090),"0.0.0.0");
