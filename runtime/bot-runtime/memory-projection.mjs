import { createHash } from "node:crypto";
import { lstat, readFile, readdir } from "node:fs/promises";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { agyHistoryFiles, sessionID } from "./external-cli.mjs";
import { conversationScope, privateMemory, withoutCapability } from "./bot-context.mjs";

const hash=s=>createHash("sha256").update(s).digest("hex");
const fingerprint=value=>hash(JSON.stringify(value));
export const checkpointID=c=>fingerprint(c);

// Agy 1.5.32: the transcript has no session ID. Bind it to the database's
// cascade_id and compare the indexed steps, including the native user and
// assistant payloads. CHECKPOINT (23) is a summary, not proof of retention.
// Unknown events, gaps, incomplete turns and recovery sidecars all fail closed.
const agyTypes=new Map([
  ["USER_INPUT",[14,"USER_EXPLICIT",["media"]]],
  ["PLANNER_RESPONSE",[15,"MODEL",["model","thinking","tool_calls","input_tokens","output_tokens","cache_read_tokens"]]],
  ["GENERIC",[132,"MODEL",["media"]]],
  ["SYSTEM_MESSAGE",[101,"SYSTEM",[]]],
]);
const agyFields=new Set(["type","source","status","step_index","created_at","content"]);
const agyBoundary=/compact|summar|truncat|roll.?back|checkpoint|(?:context|history).?(?:reset|clear|prun|trim)|revert|压缩|摘要|回滚|截断/i;

function agyRequest(content){
  const start="<USER_REQUEST>\n",end="\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n";
  const at=content.indexOf(end);
  if(!content.startsWith(start)||at<=start.length||content.lastIndexOf(end)!==at)return;
  const suffix=content.slice(at+end.length);
  if(!/^[\s\S]*\n<\/ADDITIONAL_METADATA>(?:\n<USER_SETTINGS_CHANGE>\n[\s\S]*\n<\/USER_SETTINGS_CHANGE>)?$/.test(suffix))return;
  if(agyBoundary.test(suffix)||suffix.includes("<USER_REQUEST>")||suffix.includes("</USER_REQUEST>"))return;
  return content.slice(start.length,at);
}

async function agyProof(root,ref,prompt,previous,reply){
  const pair=await agyHistoryFiles(root,ref);
  if(!pair?.ready)return;
  const dbPath=join(root,pair.db),logPath=join(root,pair.log);
  if((await lstat(dbPath)).size>32<<20)return;
  const raw=new TextDecoder("utf-8",{fatal:true,ignoreBOM:true}).decode(await readFile(logPath));
  if(!raw.endsWith("\n")||previous&&(raw.length<=previous.length||
     hash(raw.slice(0,previous.length))!==previous.transcript))return;
  const lines=raw.slice(0,-1).split("\n",30001);
  if(lines.length>30000||previous&&lines.length<=previous.count)return;
  // Immutable read-only access avoids creating -wal/-shm in published history.
  const {DatabaseSync}=await import("node:sqlite");
  const db=new DatabaseSync(pathToFileURL(dbPath).href+"?immutable=1&mode=ro",{readOnly:true});
  try{
    db.exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON");
    if(db.prepare("SELECT count(*) AS n FROM sqlite_schema WHERE type='table' AND name IN ('trajectory_meta','steps')").get().n!==2)return;
    const meta=db.prepare("SELECT cascade_id,trajectory_id FROM trajectory_meta LIMIT 2").all();
    if(meta.length!==1||meta[0].cascade_id!==ref||typeof meta[0].trajectory_id!=="string"||!sessionID.test(meta[0].trajectory_id))return;
    const chain=createHash("sha256").update(meta[0].trajectory_id);
    let count=0,request,answer,freshUsers=0,pendingTools=0;
    for(const step of db.prepare("SELECT idx,step_type,status,step_format,step_payload FROM steps ORDER BY idx").iterate()){
      // Agy 1.5.32: GENERIC (132) status 7 maps to ERROR, even if a
      // later planner response succeeds. Require both 3 and DONE per step.
      if(step.idx!==count||step.status!==3||step.step_format!==0||!(step.step_payload instanceof Uint8Array))return;
      const row=JSON.parse(lines[count]),schema=agyTypes.get(row.type);
      if(!schema||row.step_index!==count||schema[0]!==step.step_type||row.source!==schema[1]||row.status!=="DONE"||
         typeof row.created_at!=="string"||!Number.isFinite(Date.parse(row.created_at))||
         Object.keys(row).some(k=>!agyFields.has(k)&&!schema[2].includes(k)))return;
      const data=Buffer.from(step.step_payload.buffer,step.step_payload.byteOffset,step.step_payload.byteLength);
      const content=row.content;
      if(row.type==="USER_INPUT"){
        if(request&&!answer)return;
        request=agyRequest(content);
        if(!request||!data.includes(request))return;
        if(count>=(previous?.count??0))freshUsers++;
        answer=undefined;
      }else if(row.type==="PLANNER_RESPONSE"){
        if(!request||answer||pendingTools||typeof row.model!=="string"||!row.model)return;
        if(row.tool_calls!==undefined){
          if(!Array.isArray(row.tool_calls)||!row.tool_calls.length)return;
          pendingTools=row.tool_calls.length;
        }else{
          if(typeof content!=="string"||!content.trim()||!data.includes(content))return;
          answer=content;
        }
      }else if(row.type==="GENERIC"){
        if(!pendingTools||typeof content!=="string")return;
        pendingTools--;
      }else if(typeof content!=="string"||!content.includes("\n<SYSTEM_MESSAGE>\n")||
               !content.endsWith("\n</SYSTEM_MESSAGE>")||agyBoundary.test(content))return;
      // SQLite pages can change on append; prior logical steps must not.
      chain.update(fingerprint([count,step.step_type,hash(data)]));
      count++;
      if(count===previous?.count&&chain.copy().digest("hex")!==previous.chain)return;
    }
    if(count!==lines.length||!answer||previous&&freshUsers!==1||
       prompt!==undefined&&request!==prompt||reply!==undefined&&answer.trim()!==reply.trim())return;
    const transcript=hash(raw);
    return {hash:fingerprint([ref,hash(await readFile(dbPath)),transcript]),transcript,
      length:raw.length,count,chain:chain.digest("hex")};
  }finally{db.close()}
}

// Only independently verifiable local transcripts qualify. A session ID,
// directory, result cache or provider's "resume" flag alone is not evidence.
// Compact/rollback records break the chain until a subsequent full snapshot.
export async function nativeMemoryProof(root,engine,ref,prompt,previous,reply){
  if(!ref||!["codex","claude","agy"].includes(engine))return;
  try{
    if(engine==="agy")return await agyProof(root,ref,prompt,previous,reply);
    const base=join(root,engine==="codex"?".codex/sessions":".claude/projects");
    const paths=(await readdir(base,{recursive:true})).filter(p=>p.endsWith(ref+".jsonl"));
    if(paths.length!==1)return;
    const path=join(base,paths[0]),info=await lstat(path);
    if(!info.isFile()||info.nlink!==1||info.size>32<<20)return;
    const raw=await readFile(path,"utf8");
    let delivered=false,compacted=false,session=false,pos=0;
    if(previous&&(raw.length<=previous.length||hash(raw.slice(0,previous.length))!==previous.hash))return;
    for(const line of raw.split("\n")){
      const fresh=pos>=(previous?.length??0);
      pos+=line.length+1;
      if(!line)continue;
      const row=JSON.parse(line),item=engine==="codex"?row.payload:row.message;
      if(engine==="codex"?row.type==="session_meta"&&item?.id===ref:row.sessionId===ref)session=true;
      if(fresh&&/compact|rollback/i.test([row.type,row.subtype,item?.type].join(" "))){
        delivered=false;compacted=true;
      }
      if(fresh&&item?.role==="user"&&(item.content===prompt||Array.isArray(item.content)&&item.content.some(part=>part.text===prompt)))delivered=true;
    }
    if(session&&(!prompt||delivered))return {hash:hash(raw),length:raw.length,compacted};
  }catch{/* No proof: the next turn must rebuild. */}
}

function scope(body,ref){
  return fingerprint(["hot-v1",body.user_id,body.bot_id,body.session_key,body.memory_audience,
    body.history_audience,body.engine,body.model,ref,body.memory_sync.epoch]);
}

// Splices are relative to the previous visible MEMORY.md, not the physical
// file or an event summary. Never include removed text (or its fingerprint).
function changes(old,lines,keys){
  if(!old?.length||!keys.length||Math.abs(old.length-keys.length)>8)return;
  const rows=Array.from({length:old.length+1},()=>new Uint16Array(keys.length+1));
  for(let i=old.length-1;i>=0;i--)for(let j=keys.length-1;j>=0;j--)
    rows[i][j]=old[i]===keys[j]?1+rows[i+1][j+1]:Math.max(rows[i+1][j],rows[i][j+1]);
  if(old.length+keys.length-2*rows[0][0]>12)return;
  const splices=[];
  for(let i=0,j=0;i<old.length||j<keys.length;){
    if(old[i]===keys[j]){i++;j++;continue}
    const at=i,start=j;
    while((i<old.length||j<keys.length)&&old[i]!==keys[j]){
      if(i===old.length||j<keys.length&&rows[i][j+1]>rows[i+1][j])j++;else i++;
    }
    splices.push({line:at+1,remove:i-at,insert:lines.slice(start,j)});
  }
  const delta={previous_lines:splices};
  if(Buffer.byteLength(JSON.stringify(delta))<=3072)return delta;
}

export function memoryProjection(body,state,proof){
  const sync=body.memory_sync;
  if(!sync||!privateMemory(conversationScope(body))||body.permission==="memory_upkeep")return {mode:"full"};
  const value=withoutCapability(body,body.memory??"");
  const lines=value.split("\n"),keys=lines.length<=512?lines.map(hash):[];
  const view=hash(value),prior=state?.memory;
  const projection={mode:"full",checkpoint(ref,native){
    if(!ref||!native||projection.mode!=="full"&&native.compacted)return;
    return {key:scope(body,ref),watermark:sync.current,history:native.hash,view,lines:keys};
  }};
  if(!sync.ack||sync.gap||body.handoff_context_bytes||!prior||!proof||state.ref!==body.external_session_id||
    prior.key!==scope(body,state.ref)||prior.history!==proof.hash||prior.watermark!==sync.seen||
    checkpointID(prior)!==sync.ack)return projection;
  if(prior.view===view)projection.mode="none";
  else {
    const delta=changes(prior.lines,lines,keys);
    if(delta){projection.mode="delta";projection.delta=delta}
  }
  return projection;
}
