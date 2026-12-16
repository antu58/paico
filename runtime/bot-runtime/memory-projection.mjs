import { createHash } from "node:crypto";
import { lstat, readFile, readdir } from "node:fs/promises";
import { join } from "node:path";
import { conversationScope, privateMemory, withoutCapability } from "./bot-context.mjs";

const hash=s=>createHash("sha256").update(s).digest("hex");
const fingerprint=value=>hash(JSON.stringify(value));
export const checkpointID=c=>fingerprint(c);

// Only independently verifiable local transcripts qualify. A session ID,
// directory, result cache or provider's "resume" flag alone is not evidence.
// Compact/rollback records break the chain until a subsequent full snapshot.
export async function nativeMemoryProof(root,engine,ref,prompt,previous){
  if(!ref||!["codex","claude"].includes(engine))return;
  try{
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
