import { randomUUID } from "node:crypto";

// Only Core's committed cursor and our own session metadata participate.
// A request for a cold snapshot is returned before any CLI/tool can run.
const boot=randomUUID();
export function memoryProjection(body,state){
  const sync=body.memory_sync;
  if(!sync)return {mode:"full"};
  if(!sync.boot||!/^\d+$/.test(sync.current)||!Number.isSafeInteger(sync.generation))throw new Error("Invalid memory version");
  const scope={boot,core:sync.boot,generation:sync.generation,model:(body.model||"").trim(),audience:body.history_audience||""};
  const version={...scope,seq:sync.current};
  if(typeof body.memory==="string")return {mode:"full",version};
  if(!state?.ref||state.ref!==body.external_session_id||state.engine!==body.engine||!state.version||
     state.version.seq!==sync.seen||Object.keys(scope).some(key=>state.version[key]!==scope[key]))return {mode:"need_full"};
  return body.memory_delta?{mode:"delta",delta:body.memory_delta,version}:{mode:"none",version};
}

// Patches are in ascending, previous-page coordinates. Apply from the end
// to keep positions stable and replace the read-only snapshot atomically.
export function applyMemoryDelta(page,delta){
  const lines=page.split("\n");
  let end=lines.length;
  for(const {at,remove,lines:added} of [...delta].reverse()){
    if(!Number.isSafeInteger(at)||at<0||!Number.isSafeInteger(remove)||remove<0||at+remove>end||
       !Array.isArray(added)||!added.every(line=>typeof line==="string"&&!line.includes("\n")))throw new Error("Invalid memory patch");
    lines.splice(at,remove,...added);
    end=at;
  }
  return lines.join("\n");
}
