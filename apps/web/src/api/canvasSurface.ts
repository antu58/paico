import {mediaCache} from "./mediaCache";
import { authorizedFetch, getAuth } from "./auth";
import { readResourceBytes } from "./resourceRequests";
import { CanvasState, canvasJSON, type Saved, type Work } from "./canvasState";
import { permits, type CanvasClient, type Lease, type Raster, type Spec } from "./canvasHost";

// Explicit canvas declarations continue to use the closed display list.
type Block = {kind:"text"|"heading";text:string} | {kind:"button";text:string;state:object}
  | {kind:"range";key:string;min:number;max:number;value:number;text:string}
  | {kind:"image";asset:string;text:string};
type Asset = Raster & {data:string;sha256:string};
type ResponseData = Work & {schema:1;owner:string;session_id:string;size_bytes:number;sha256:string;
  mode:Spec["mode"];assets:Asset[];html?:string;surface:Block[];expires_at:string;state:object;edit_id:string;
  saved_at:string|null;state_rev:number;delivered_rev:number};
function check(value:unknown):asserts value { if (!value) throw Error("INVALID_CANVAS"); }
const digest=(value:string)=>typeof value==="string" && /^[a-f0-9]{64}$/.test(value);
const time=(value:string)=>{
  check(typeof value==="string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(value));
  const date=Date.parse(value);check(Number.isFinite(date));return date;
};

export function validateSurface(data:ResponseData,spec:Spec,owner:string,session:string,instance:string,started=Date.now()) {
  const declared=time(data.expires_at),now=Date.now();
  // Allow subsecond clock skew when checking the declaration, never when granting time.
  const expires=Math.min(declared,started+300000);
  check(expires>now && declared<=now+301000 && digest(data.sha256));
  const grant={schema:data.schema,mode:data.mode,owner:data.owner,session:data.session_id,message_id:data.message_id,
    version:data.version,size_bytes:data.size_bytes,assets:data.assets,instance,verified:true as const};
  check(permits(grant,spec,owner,session,instance));
  const {state_rev:rev,delivered_rev:delivered,edit_id}=data;
  const state=canvasJSON(JSON.stringify(data.state));
  check(Number.isSafeInteger(rev) && Number.isSafeInteger(delivered) && delivered>=0 && delivered<=rev);
  const at=data.saved_at===null ? undefined : time(data.saved_at);
  check(rev===0 ? edit_id==="" && at===undefined && state==="{}" :
    spec.mode==="isolated" && typeof edit_id==="string" && /^[\w-]{1,128}$/.test(edit_id) && at && at<=now+1000);
  const saved:Saved={message_id:spec.message_id,version:spec.version,state_rev:rev,delivered_rev:delivered,
    edit_id,state,saved_at:at && Math.min(now,at),expires_at:expires};
  check(Array.isArray(data.surface) && (spec.mode==="standalone" ? data.surface.length===0 : data.surface.length>0 && data.surface.length<=256));
  const images=new Set(spec.assets);
  let textBytes=0;
  for (const b of data.surface) {
    check(b && (b.text===undefined || typeof b.text==="string" && !b.text.includes("\0")));
    const only=(...fields:string[])=>Object.keys(b).every(k=>k==="kind" || k==="text" || fields.includes(k));
    textBytes+=new TextEncoder().encode(b.text??"").length;
    check(textBytes<=65536);
    if (b.kind==="text" || b.kind==="heading") check(only() && b.text?.trim());
    else if (b.kind==="image") check(only("asset") && spec.mode==="images" && images.delete(b.asset));
    else if (b.kind==="button") {
      check(only("state") && spec.mode==="isolated" && b.text?.trim());
      canvasJSON(JSON.stringify(b.state));
    } else if (b.kind==="range") {
      for (const k of ["min","max","value"] as const) if (b[k]===undefined) b[k]=0;
      check(only("min","max","value","key") && spec.mode==="isolated" && typeof b.key==="string" &&
        [b.min,b.max,b.value].every(n=>Number.isInteger(n)&&Math.abs(n)<=1e6) &&
        b.min<b.max && b.value>=b.min && b.value<=b.max);
      canvasJSON(JSON.stringify({[b.key]:b.value}));
    } else throw Error("INVALID_BLOCK");
  }
  check(!images.size);
  return {grant,saved,expires};
}

// Verify dimensions before decoding. Core strips metadata and re-encodes single frames.
async function raster(a:Asset) {
  check(digest(a.sha256) && typeof a.data==="string" && a.data.length===4*Math.ceil(a.size_bytes/3));
  const decoded=atob(a.data);
  check(btoa(decoded)===a.data);
  const bytes=Uint8Array.from(decoded,c=>c.charCodeAt(0));
  check(bytes.length===a.size_bytes);
  const hash=await crypto.subtle.digest("SHA-256",bytes);
  check(Array.from(new Uint8Array(hash),b=>b.toString(16).padStart(2,"0")).join("")===a.sha256);
  const v=new DataView(bytes.buffer);
  if (a.mime_type==="image/png") {
    check(v.getUint32(0)===0x89504e47 && v.getUint32(4)===0x0d0a1a0a && v.getUint32(12)===0x49484452 &&
      v.getUint32(16)===a.width && v.getUint32(20)===a.height);
    let i=8;
    for (;i<bytes.length;i+=12+v.getUint32(i)) {
      const kind=v.getUint32(i+4);
      check(kind!==0x6163544c && (i===8 || kind!==0x49484452) && (kind!==0x49454e44 || i+12===bytes.length));
    }
    check(i===bytes.length && v.getUint32(i-8)===0x49454e44);
  } else {
    check(v.getUint16(0)===0xffd8 && v.getUint16(bytes.length-2)===0xffd9);
    let i=2;
    while (v.getUint16(i)!==0xffc0) {
      check(v.getUint16(i)===0xffdb || v.getUint16(i)===0xffc4);
      i+=2+v.getUint16(i+2);
    }
    check(v.getUint16(i+5)===a.height && v.getUint16(i+7)===a.width);
  }
  const bitmap=await createImageBitmap(new Blob([bytes],{type:a.mime_type}));
  try {
    check(bitmap.width===a.width && bitmap.height===a.height);
    const c=document.createElement("canvas");
    c.width=a.width;c.height=a.height;
    const ctx=c.getContext("2d");check(ctx);ctx.drawImage(bitmap,0,0);
    return c;
  } finally { bitmap.close(); }
}

export function canvasPanel(blocks:Block[],pictures:Map<string,HTMLCanvasElement>,edit:(json:string)=>void) {
  const panel=document.createElement("div"),sync:Array<(value:Record<string,unknown>)=>void>=[];
  panel.className="canvas-panel";
  let value:Record<string,unknown>={};
  function restore(json:string) {
    value=JSON.parse(json);
    for (const apply of sync) apply(value);
  }
  function commit(event:Event,next:object) {
    if(!event.isTrusted || !panel.isConnected || document.hidden || panel.closest("[inert],[hidden]"))return;
    try {
      const json=canvasJSON(JSON.stringify(next));
      edit(json);restore(json);
    } catch {
      restore(JSON.stringify(value));
    }
  }
  for(const b of blocks) {
    if (b.kind==="image") {
      const image=pictures.get(b.asset)!;
      image.setAttribute("role","img");image.setAttribute("aria-label",b.text||"");
      panel.append(image);
    } else if (b.kind==="range") {
      const label=document.createElement("label"),range=document.createElement("input"),out=document.createElement("output");
      label.textContent=b.text||b.key;
      range.type="range";range.min=String(b.min);range.max=String(b.max);
      range.setAttribute("aria-label",b.text||b.key);
      sync.push(state=>{
        const current=state[b.key];
        range.value=String(typeof current==="number" && Number.isInteger(current) && current>=b.min && current<=b.max ? current : b.value);
        out.textContent=range.value;
      });
      range.oninput=e=>commit(e,{...value,[b.key]:range.valueAsNumber});
      label.append(range,out);panel.append(label);
    } else if (b.kind==="button") {
      const button=document.createElement("button");
      button.type="button";button.textContent=b.text;
      sync.push(state=>button.setAttribute("aria-pressed",String(Object.entries(b.state).every(([k,v])=>
        JSON.stringify(state[k])===JSON.stringify(v)))));
      button.onclick=e=>commit(e,b.state);
      panel.append(button);
    } else {
      const text=document.createElement(b.kind==="heading"?"strong":"p");
      text.textContent=b.text;panel.append(text);
    }
  }
  return {panel,restore};
}

async function exchange(base:string,work:Work & {reply_id?:string},signal:AbortSignal,body?:object) {
  const url=base.replace(/\/$/,"")+"/api/v1/message-resources/"+encodeURIComponent(work.message_id)+"/versions/"+work.version+"/canvas"+
    (work.reply_id&&!body?"?reply_id="+encodeURIComponent(work.reply_id):"");
  const response=await authorizedFetch(url,{signal,cache:"no-store",credentials:"omit",redirect:"error",
    referrerPolicy:"no-referrer",...(body?{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)}:{})},!body);
  if (response.status!==200 || response.redirected) {
    void response.body?.cancel();
    throw Error([401,403,404,410].includes(response.status)?"ACCESS_REVOKED":response.status===409?"CONFLICT":"OFFLINE");
  }
  const raw=new TextDecoder("utf-8",{fatal:true}).decode(await readResourceBytes(response,body?4096:6*1024*1024,signal));
  const keys:Set<string>[]=[];
  for(const [token] of raw.matchAll(/"(?:[^"\\]|\\.)*"(?:\s*:)?|[{}]/g)) {
    if(token==="{")keys.push(new Set());
    else if(token==="}")keys.pop();
    else if(token.endsWith(":")){
      const key=JSON.parse(token.slice(0,-1)),set=keys.at(-1)!;
      check(!set.has(key));set.add(key);
    }
  }
  return JSON.parse(raw);
}

export function coreCanvas(base:string,owner:string,session:string,current:()=>boolean,latest:(work:Work)=>boolean,digests=new Map<string,string>()):CanvasClient {
  // Limit the number of concurrent reads and decodes, including invalidations.
  let reading=0;
  const waiting:Array<()=>void>=[];
  async function limited<T>(read:()=>Promise<T>) {
    if(reading>=2)await new Promise<void>(resolve=>waiting.push(resolve));
    else reading++;
    try {return await read();}
    finally {const next=waiting.shift();if(next)next();else reading--;}
  }
  const active=new Map<string,{version:number;image:boolean;refresh:()=>void;revoke:()=>void;warn:(message:string)=>void}>();
  const state=new CanvasState(owner,session,current,async (edit,signal)=>{
    const key=edit.message_id,instance=active.get(key);
    check(instance && current() && instance.version===edit.version);
    try {
      return await exchange(base,edit,AbortSignal.any([signal,AbortSignal.timeout(5000)]),{base_rev:edit.base_rev,edit_id:edit.edit_id,state:edit.state});
    } catch(error) {
      if (active.get(key)===instance && !signal.aborted) {
        if ((error as Error).message==="ACCESS_REVOKED")instance.revoke();
        else if ((error as Error).message==="CONFLICT")instance.refresh();
      }
      throw error;
    }
  },(issue,id)=>{if(id)active.get(id)?.warn(issue);},latest);
  return {
    state,
    refresh(id,version){
      for(const [key,item] of active) if (!id || key===id && item.version===version) item.refresh();
    },
    dispose(){state.close();for(const item of active.values())item.revoke();},
    async authorize(spec,instance,signal,revoke,reopen){
      const id=spec.message_id;
      let timer:ReturnType<typeof setTimeout>,readingNow=false,invalidated=false;
      const read=()=>limited(async()=>{
        check(current() && latest(spec) && !signal.aborted);
        const generation=mediaCache?.revision();
        const started=Date.now();
        const data:ResponseData=await exchange(base,spec,AbortSignal.any([signal,AbortSignal.timeout(5000)]));
        const validated=validateSurface(data,spec,owner,session,instance,started);
        if (spec.mode==="standalone") {
          check(typeof data.html==="string" && !data.assets.length);
          const bytes=new TextEncoder().encode(data.html);
          check(bytes.length===spec.size_bytes && bytes.length<=65536);
          const hash=await crypto.subtle.digest("SHA-256",bytes);
          check(Array.from(new Uint8Array(hash),b=>b.toString(16).padStart(2,"0")).join("")===data.sha256);
          // The lease and verified digest are always fresh. Only source bytes may be reused.
          if(mediaCache && current() && latest(spec) && !signal.aborted && generation===mediaCache.revision() && mediaCache.active(owner,session))
            await mediaCache.load({owner,session,created:""},"v/"+id+"/"+spec.version,async()=>new Blob([bytes],{type:"text/html"}),true);
        }
        const pictures=new Map<string,HTMLCanvasElement>();
        for (const asset of data.assets) {
          check(current() && !signal.aborted);
          pictures.set(asset.id,await raster(asset));
        }
        check(current() && latest(spec) && !signal.aborted);
        return {data,pictures,...validated};
      });
      const {data,pictures,grant,saved,expires}=await read();
      if (spec.mode==="images")check([...active.values()].filter(item=>item.image).length<2);
      const key=id+"/"+spec.version;
      check(!digests.has(key) || digests.get(key)===data.sha256);
      digests.set(key,data.sha256);
      const source={},origin="core-surface-v1";
      let seq=0,send:Parameters<Lease["present"]>[1];
      let pending:string|undefined,frame:ReturnType<typeof setTimeout>|undefined;
      function drain(){
        clearTimeout(frame);
        frame=undefined;
        const json=pending;
        pending=undefined;
        if(json && current() && !signal.aborted)send({source,origin,instance,version:spec.version,seq:++seq,
          change:"public-user",data:JSON.stringify({type:"state",json})});
      }
      const view=canvasPanel(data.surface,pictures,json=>{
        pending=json;
        frame??=setTimeout(drain,40);
      });
      let disconnect: (()=>void)|undefined, ready:Promise<void>|undefined, seek:Lease["seek"];
      if(spec.mode==="standalone"){
        const frame=document.createElement("iframe");
        frame.title="HTML";
        frame.className="artifact-page";
        frame.setAttribute("sandbox","allow-scripts");
        frame.referrerPolicy="no-referrer";
        frame.allow="camera 'none'; microphone 'none'; geolocation 'none'; clipboard-read 'none'; clipboard-write 'none'; payment 'none'; usb 'none'";
        const port=new MessageChannel();
        seek=minute=>port.port1.postMessage(minute);
        ready=new Promise(resolve=>{
          port.port1.onmessage=({data})=>{
            if (signal.aborted) return;
            if (data==="ready") resolve();
            else revoke();
          };
          disconnect=()=>{port.port1.close();port.port2.close();resolve();};
        });
        frame.addEventListener("load",()=>{
          if(!signal.aborted)frame.contentWindow?.postMessage(data.html,"*",[port.port2]);
        },{once:true});
        frame.src="/assets/artifact.html";
        view.panel.replaceChildren(frame);
      }
      const expire=(date:number)=>{
        clearTimeout(timer);
        const end=Math.min(date,getAuth()?.expiresAt??0);
        check(current() && !signal.aborted && end>Date.now());
        saved.expires_at=end;
        timer=setTimeout(revoke,end-Date.now());
      };
      const notice=document.createElement("div");
      notice.setAttribute("role","status");
      const slot={
        version:spec.version,revoke,image:spec.mode==="images",
        warn(issue:string){
          const zh=document.documentElement.lang.startsWith("zh");
          notice.textContent=issue==="conflict"?(zh?"另一端已修改作品。":"Edited on another device."):
            (zh?"作品调整尚未同步":"Changes have not synced");
          if(issue==="conflict"){
            for(const control of view.panel.querySelectorAll("button,input"))control.setAttribute("disabled","");
            const reload=document.createElement("button");
            reload.type="button";
            reload.textContent=zh?"放弃本地修改并重新载入":"Discard local changes and reload";
            reload.onclick=event=>{if(event.isTrusted){revoke();reopen?.();}};
            notice.append(reload);
          }
          view.panel.append(notice);
        },
        refresh(){
          if(signal.aborted)return;
          if(readingNow){invalidated=true;return;}
          readingNow=true;
          void read().then(next=>{
            if (invalidated || signal.aborted)return;
            check(next.data.sha256===data.sha256);
            if (!notice.querySelector("button"))notice.remove();
            expire(next.expires);
            next.saved.expires_at=saved.expires_at;
            if(spec.mode==="isolated"){drain();state.receive(next.saved);}
          }).catch(()=>{if(!signal.aborted)revoke();}).finally(()=>{
            readingNow=false;
            if(invalidated){invalidated=false;slot.refresh();}
          });
        }
      };
      expire(expires);
      active.set(id,slot);
      return {grant,saved,source,origin,seek,theme(){},restore:view.restore,pending:()=>pending!==undefined,async flush(){drain();},
        present(node,receive){send=receive;node.replaceChildren(view.panel);return ready;},
        close(){disconnect?.();clearTimeout(timer);clearTimeout(frame);if(active.get(id)===slot)active.delete(id);view.panel.remove();}
      };
    }
  };
}
