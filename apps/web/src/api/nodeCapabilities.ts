import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { previewUploadName } from "./deviceFiles";
import {sameSnapshot} from "./workspaceSync";
import type { WorkspaceEvent } from "./notifications";
import { authorizedFetch } from "./auth";

export type Transfer = {
  id: string;
  source_node_id: string | null;
  target_node_id: string;
  source_name?: string;
  target_name?: string;
  file_name: string;
  file_size: number;
  sha256: string;
  status: "connecting" | "transferring" | "completed" | "failed";
  saved_path: string;
  error_message: string;
  created_at: string;
  updated_at?: string;
  bytes_transferred?: number;
  ice_servers?: RTCIceServer[];
};
type Signal = {type:"offer"|"answer"|"ice_candidate";sdp?:string;candidate?:RTCIceCandidateInit};
type SignalRecord = {seq:number;signal:Signal};
type ChatScope = {bot_id:string;session_id:string};
type CreateTransfer = Pick<Transfer,"target_node_id"|"file_name"|"file_size"|"sha256"> & {source_node_id?:string};
export type SessionKind = "terminal" | "desktop";
export const p2pFailure = "点对点连接失败，请检查双方网络后重试。";
const chunkSize = 64 << 10;
const defaultStun = ["stun:stun.miwifi.com:3478","stun:stun.cloudflare.com:3478"];
export class CanceledTransferError extends Error {
  readonly canceled = true;
  constructor() { super("已取消传输"); }
}
export function isCanceledTransfer(error:unknown):boolean {
  return Boolean(error && typeof error === "object" && "canceled" in error && error.canceled);
}
function normalizeCandidate(candidate:RTCIceCandidateInit):RTCIceCandidateInit|undefined {
  if(!candidate.candidate?.trim())return;
  return {candidate:candidate.candidate,sdpMid:candidate.sdpMid,sdpMLineIndex:candidate.sdpMLineIndex,...(candidate.usernameFragment?{usernameFragment:candidate.usernameFragment}:{})};
}
export const stunUrls = (): string[] => {
  const value=import.meta.env.VITE_STUN_URLS;
  return value===undefined ? defaultStun : String(value).split(",").map(s=>s.trim()).filter(s=>s.startsWith("stun:"));
};
const wait = (ms:number) => new Promise<void>(resolve=>setTimeout(resolve,ms));
const json = (data:unknown):RequestInit => ({method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(data)});
export async function fileHash(file:Blob,signal?:AbortSignal):Promise<string> {
  const digest=sha256.create();
  for(let offset=0;offset<file.size;offset+=1<<20) {
    signal?.throwIfAborted();
    digest.update(new Uint8Array(await file.slice(offset,offset+(1<<20)).arrayBuffer()));
  }
  return bytesToHex(digest.digest());
}
export function createNodeCapabilitiesApi(mode:"preview"|"remote",base:string) {
  const records=new Map<string,Transfer>();
  const recentSends=new Map<string,Transfer>();
  const previewPaths=new Set<string>();
  const listeners=new Set<()=>void>();
  const wakeups=new Map<string,()=>void>();
  const sends=new Set<AbortController>();let epoch=0;
  const changed=()=>listeners.forEach(f=>f());
  const active=(r:Transfer)=>r.status==="connecting"||r.status==="transferring";
  function remember(r:Transfer){if(active(r)){const old=records.get(r.id);const next={...old,...r,status:old?.status==="transferring"?old.status:r.status,bytes_transferred:old?.bytes_transferred==null&&r.bytes_transferred==null?undefined:Math.max(old?.bytes_transferred||0,r.bytes_transferred||0)};if(!old||!sameSnapshot(old,next)){records.set(r.id,next);changed();}}else if(records.delete(r.id))changed();wakeups.get(r.id)?.();}

  const remote=mode==="remote";
  const prefix="/api/v1/transfers";
  async function request(path:string,options:RequestInit={}) {
    const timeout=AbortSignal.timeout(5000);
    const result=await authorizedFetch(base.replace(/\/$/,"")+path,{...options,
      signal:options.signal?AbortSignal.any([options.signal,timeout]):timeout,
      headers:options.headers});
    if(!result.ok) {
      const data=await result.json().catch(()=>({}));
      throw Error(data.error||"请求失败 ("+result.status+")");
    }
    return result;
  }
  async function get(id:string,signal?:AbortSignal):Promise<Transfer>{
    if(remote)return (await request(prefix+"/"+id,{signal})).json();
    const record=records.get(id);if(!record)throw Error("传输任务不存在");return record;
  }
  async function create(data:CreateTransfer,signal?:AbortSignal):Promise<Transfer>{
    if(remote)return (await request(prefix,{...json(data),signal})).json();
    const record:Transfer={...data,id:crypto.randomUUID(),source_node_id:data.source_node_id||null,status:"connecting",saved_path:"",error_message:"",created_at:new Date().toISOString()};
    records.set(record.id,record);return record;
  }
  async function send(file:File,target:string,source:string|undefined,abort:AbortSignal,update:(r:Transfer,bytes?:number)=>void,chat?:ChatScope):Promise<Transfer>{
    const local=new AbortController();sends.add(local);const started=epoch;abort=AbortSignal.any([local.signal,abort]);
    try {
      const result=await sendActive(file,target,source,abort,(r,bytes)=>{if(epoch===started)update(r,bytes);},started,chat);
      if(epoch!==started)throw new CanceledTransferError();
      return result;
    }catch(error){if(abort.aborted)throw new CanceledTransferError();throw error;}finally{sends.delete(local);}
  }
  async function sendActive(file:File,target:string,source:string|undefined,abort:AbortSignal,update:(r:Transfer,bytes?:number)=>void,started:number,chat?:ChatScope):Promise<Transfer>{
    const hash=await fileHash(file,abort);
    abort.throwIfAborted();
    let record=await create({...chat,target_node_id:target,source_node_id:source,file_name:file.name,file_size:file.size,sha256:hash},abort);
    function report(r:Transfer,bytes?:number){if(epoch!==started)return;const next={...r,bytes_transferred:bytes??r.bytes_transferred};remember(next);if(!active(next)){recentSends.set(target,next);changed();}update(next,bytes);}
    report(record,0);
    if(!remote) {
      try {
        await wait(400);abort.throwIfAborted();
        record={...record,status:"transferring"};report(record,0);
        for(const fraction of [.25,.5,.75,1]) {await wait(300);abort.throwIfAborted();report(record,Math.ceil(file.size*fraction));}
        await wait(300);abort.throwIfAborted();
        const saved_path="/Downloads/"+previewUploadName(file.name,name=>previewPaths.has(target+"/Downloads/"+name));
        previewPaths.add(target+saved_path);
        record={...record,status:"completed",saved_path,bytes_transferred:file.size};
        report(record,file.size);return record;
      }catch(error){if(records.delete(record.id))changed();throw error;}
    }
    const path=prefix+"/"+record.id;
    let pc:RTCPeerConnection|undefined;
    let channel:RTCDataChannel|undefined;
    let failed=false, acknowledged=false;
    let pendingWake=true,resolveWake:(()=>void)|undefined;
    const wake=()=>{pendingWake=true;resolveWake?.();};
    wakeups.set(record.id,wake);
    const nextEvent=async(deadline:number)=>{if(pendingWake){pendingWake=false;return;}await new Promise<void>(resolve=>{let timer:ReturnType<typeof setTimeout>;const done=()=>{clearTimeout(timer);abort.removeEventListener("abort",done);resolveWake=undefined;resolve();};resolveWake=done;timer=setTimeout(done,Math.min(300,Math.max(0,deadline-Date.now())));abort.addEventListener("abort",done,{once:true});if(abort.aborted)done();});pendingWake=false;};
    try {
      pc=new RTCPeerConnection({iceServers:record.ice_servers??stunUrls().map(url=>({urls:url})),iceTransportPolicy:"all"});
      channel=pc.createDataChannel("skiff-file",{ordered:true});
      channel.binaryType="arraybuffer";
      channel.bufferedAmountLowThreshold=256<<10;
      channel.onerror=()=>{failed=true;wake();};
      channel.onopen=wake;
      channel.onclose=()=>{if(!acknowledged)failed=true;wake();};
      channel.onmessage=event=>{
        if(typeof event.data!=="string")return;
        try { const control=JSON.parse(event.data); if(control.type==="completed")acknowledged=true; } catch {failed=true;}
        wake();
      };
      const candidates:RTCIceCandidateInit[]=[];
      pc.onicecandidate=e=>{if(e.candidate){const candidate=normalizeCandidate(e.candidate);if(candidate){candidates.push(candidate);wake();}}};
      pc.onconnectionstatechange=wake;
      pc.oniceconnectionstatechange=wake;
      const check=()=>{
        abort.throwIfAborted();
        if(failed||["failed","closed"].includes(pc!.connectionState)||["failed","closed"].includes(pc!.iceConnectionState))throw Error(p2pFailure);
      };
      const addCandidate=async(candidate:RTCIceCandidateInit)=>{
        const clean=normalizeCandidate(candidate);
        if(clean)try{await pc!.addIceCandidate(clean);}catch{/* A single incompatible candidate is not a failed connection. */}
      };
      const emit=async(s:Signal)=>{await request(path+"/signals",{...json(s),signal:abort});};
      const deadline=Date.now()+25000;
      const offer=await pc.createOffer();
      await pc.setLocalDescription(offer);
      await emit({type:"offer",sdp:offer.sdp});
      let cursor=0;
      const pending:RTCIceCandidateInit[]=[];
      while(channel.readyState!=="open"){
        check();
        if(Date.now()>=deadline)throw Error(p2pFailure);
        for(const candidate of candidates.splice(0))await emit({type:"ice_candidate",candidate});
        const messages:SignalRecord[]=await (await request(path+"/signals?after="+cursor,{signal:abort})).json();
        for(const {seq,signal} of messages){
          cursor=seq;
          if(signal.type==="answer"&&signal.sdp&&!pc.remoteDescription){
            await pc.setRemoteDescription({type:"answer",sdp:signal.sdp});
            for(const c of pending.splice(0))await addCandidate(c);
          }else if(signal.type==="ice_candidate"&&signal.candidate){
            if(pc.remoteDescription)await addCandidate(signal.candidate);
            else pending.push(signal.candidate);
          }
        }
        const current=await get(record.id,abort);
        if(current.status==="failed")throw Error(current.error_message||p2pFailure);
        if((channel.readyState as RTCDataChannelState)!=="open")await nextEvent(deadline);
      }
      check();
      record={...record,status:"transferring"};report(record,0);
      channel.send(JSON.stringify({type:"metadata",file_name:file.name,file_size:file.size,sha256:hash}));
      for(let offset=0;offset<file.size;offset+=chunkSize){
        const idleDeadline=Date.now()+30000;
        while(channel.bufferedAmount>512<<10){
          check();
          if(Date.now()>idleDeadline)throw Error(p2pFailure);
          // bufferedAmountLowThreshold keeps the queue bounded. The timeout
          // also handles implementations that omit the low-buffer event.
          await new Promise<void>(resolve=>{
            const done=()=>{clearTimeout(timer);channel!.removeEventListener("bufferedamountlow",done);resolve();};
            const timer=setTimeout(done,100);
            channel!.addEventListener("bufferedamountlow",done,{once:true});
          });
        }
        check();
        const data=await file.slice(offset,offset+chunkSize).arrayBuffer();
        check();channel.send(data);record={...record,bytes_transferred:offset+data.byteLength};report(record,record.bytes_transferred);
      }
      channel.send(JSON.stringify({type:"end"}));
      const completionDeadline=Date.now()+60000;
      while(Date.now()<completionDeadline) {
        abort.throwIfAborted();
        const current=await get(record.id,abort);
        if(current.status==="completed"){report(current,file.size);return current;}
        if(current.status==="failed")throw Error(current.error_message||p2pFailure);
        if(!acknowledged)check();
        await nextEvent(completionDeadline);
      }
      throw Error(p2pFailure);
    }catch(error){
      const canceled=abort.aborted;
      const reason=error instanceof Error && /[\u3400-\u9fff]/.test(error.message) ? error.message : p2pFailure;
      // The fail request has its own timeout, not the already-aborted send signal.
      let final:Transfer|undefined;
      try {final=await(await request(path+"/fail",json(canceled?{canceled:true}:{reason,canceled:false}))).json();}catch{/* The server expires interrupted sessions. */}
      if(final?.status==="completed"){report(final,file.size);return final;}
      if(canceled){if(records.delete(record.id))changed();throw new CanceledTransferError();}
      const failure=final?.error_message || reason;
      report({...record,...final,status:"failed",error_message:failure});
      throw Error(failure,{cause:error});
    }finally{wakeups.delete(record.id);channel?.close();pc?.close();}
  }
  return {
    async list(nodeId?:string):Promise<Transfer[]>{
      return Array.from(records.values()).filter(r=>!nodeId||r.target_node_id===nodeId||r.source_node_id===nodeId).reverse();
    },
    get,send,
    latestSentFor(nodeId:string){return recentSends.get(nodeId);},
    dismissLatestSent(nodeId:string){if(recentSends.delete(nodeId))changed();},
    rememberReceived(record:Transfer){remember(record);},
    subscribe(listener:()=>void){listeners.add(listener);return()=>{listeners.delete(listener);};},
    activeFor(nodeId:string){return [...records.values()].filter(r=>r.target_node_id===nodeId||r.source_node_id===nodeId);},
    onEvent(event:WorkspaceEvent){if(event.type==="transfer.updated"){const r=event.payload as unknown as Transfer;if(r.id&&r.file_name)remember(r);}wakeups.get(event.resource_id)?.();},
    async resyncActive(){if(!remote)return;const started=epoch;try{const list:Transfer[]=await(await request(prefix)).json();if(epoch!==started)return;const ids=new Set(list.filter(active).map(r=>r.id));let removed=false;for(const [id] of records)if(!ids.has(id)&&!wakeups.has(id)){records.delete(id);removed=true;}list.filter(active).forEach(remember);if(removed)changed();}catch{/* SSE reconnect will retry. */}for(const wake of wakeups.values())wake();},
    clear(){epoch++;sends.forEach(c=>c.abort());const had=records.size>0||recentSends.size>0;records.clear();recentSends.clear();previewPaths.clear();if(had)changed();},
    async socket(nodeId:string,kind:SessionKind,login?:string):Promise<WebSocket>{
      const {ticket}=await(await request("/api/v1/nodes/"+encodeURIComponent(nodeId)+"/session-ticket",json({kind}))).json();
      const url=new URL(base.replace(/\/$/,"")+"/ws/"+kind+"/"+encodeURIComponent(nodeId),location.origin);
      url.protocol=url.protocol==="https:"?"wss:":"ws:";
      url.searchParams.set("ticket",ticket);
      if(login)url.searchParams.set("login",login);
      return new WebSocket(url,kind==="desktop"?["binary"]:[]);
    }
  };
}
