import {sha256} from "@noble/hashes/sha256";
import {bytesToHex} from "@noble/hashes/utils";
import {useSyncExternalStore} from "react";
import {desktop} from "../desktop";
import type {Session} from "./models";

const MiB=1024**2;
export const inlineImageLimit=2*MiB;
export type MediaScope={owner:string;session:string;position?:number;created:string};
type Copy={key:string;session:string;source?:string;grants?:string[];created?:string;through?:number;blob:Blob;used:number};
type Cutoff={time:number;positions:[string,number][]};

function small(blob:Blob) {
  return blob.size>0 && (blob.type==="text/html" ? blob.size<=MiB :
    blob.size<=inlineImageLimit && /^image\/(png|jpe?g|webp|gif|bmp|heic|heif|avif)$/.test(blob.type));
}

// Only the desktop owns a cache. The Web renderer releases media with its view.
// The persisted cutoff contains positions, never filenames, URLs or content.
export class MediaCache {
  private owner="";
  private name="";
  private db?:IDBDatabase;
  private channel?:BroadcastChannel;
  private rows=new Map<string,Session>();
  private sources?:Set<string>;
  private revoked=new Set<string>();
  private copies=new Map<string,Copy>();
  private positions=new Map<string,number>();
  private cleared=0;
  private size=0;
  private epoch=0;
  private ready=Promise.resolve();
  private listeners=new Set<()=>void>();
  constructor(private limit=64*MiB){}
  ownedBy=(owner:string)=>this.owner===owner;
  active=(owner:string,session:string)=>this.owner===owner && this.rows.has(session);
  bytes=()=>this.size;
  revision=()=>this.epoch;
  subscribe=(fn:()=>void)=>{this.listeners.add(fn);return ()=>{this.listeners.delete(fn);};};
  private notify(invalidate=false){
    if(invalidate)this.epoch++;
    for(const fn of this.listeners)fn();
  }
  private restore(name:string){
    return new Promise<void>(resolve=>{
      const open=indexedDB.open(name,1);
      open.onupgradeneeded=()=>open.result.createObjectStore("copies",{keyPath:"key"});
      open.onerror=open.onblocked=()=>resolve();
      open.onsuccess=()=>{
        const db=open.result;
        db.onversionchange=()=>db.close();
        if(this.name!==name){db.close();resolve();return;}
        this.db=db;
        const request=db.transaction("copies").objectStore("copies").getAll();
        request.onerror=()=>resolve();
        request.onsuccess=()=>{
          if(db===this.db){
            const rows:Copy[]=request.result;
            for(const copy of rows.sort((a,b)=>a.used-b.used))this.add(copy);
            this.reconcile();
          }
          resolve();
        };
      };
    });
  }
  async bind(owner:string,sessions:Session[],server="",sources?:Set<string>){
    const name="paico.media."+bytesToHex(sha256(JSON.stringify([server,owner])));
    if(!owner)return this.forget();
    if(name!==this.name){
      void this.forget();
      this.name=name;
      this.owner=owner;
      try {
        const saved=globalThis.localStorage?.getItem(name);
        if(saved)this.mark(JSON.parse(saved));
      } catch { /* blocked or obsolete storage */ }
      if(typeof window!=="undefined" && window.BroadcastChannel){
        this.channel=new window.BroadcastChannel(name);
        this.channel.onmessage=({data})=>data ? this.mark(data) : this.reset(false);
      }
      if(typeof indexedDB!=="undefined")this.ready=this.restore(name);
    }
    const old=this.rows;
    this.rows=new Map(sessions.filter(s=>!s.deleting_at).map(s=>[s.session_id,s]));
    const denied=new Set<string>();
    for(const row of sessions){
      const scope={owner,session:row.session_id,created:""};
      for(const message of row.messages){
        for(const a of message.attachments??[])if(a.cleared||a.deleting)denied.add(this.key(scope,"a/"+a.id));
        const cards=message.resource_links??[];
        for(const card of message.resource_card?[message.resource_card,...cards]:cards){
          if(card.kind==="files")for(const file of card.items)if(file.status)denied.add(this.key(scope,"f/"+card.id+"/"+file.id));
          if(card.kind==="artifact")for(const v of card.versions)
            if(v.status||card.status && !card.versions.some(v=>v.status))denied.add(this.key(scope,"v/"+card.id+"/"+v.version));
        }
      }
    }
    const changed=[...old].some(([id,s])=>this.rows.get(id)?.history_cleared_through!==s.history_cleared_through ||
      !this.rows.has(id) || this.rows.get(id)?.created_at!==s.created_at) ||
      !!sources && !!this.sources && [...this.sources].some(id=>!sources.has(id)) ||
      [...denied].some(key=>!this.revoked.has(key));
    this.sources=sources;
    this.revoked=denied;
    // Revoke before yielding, including while the desktop database opens.
    this.reconcile(changed);
    await this.ready;
  }
  private reconcile(changed=false){
    const sources=this.sources;
    for(const copy of this.copies.values()){
      const row=this.rows.get(copy.session);
      if(!row || row.created_at!==copy.created || copy.through!==row.history_cleared_through ||
        this.revoked.has(copy.key) || sources && (copy.source?!sources.has(copy.source):copy.grants?.some(id=>!sources.has(id)))){
        this.remove(copy);
        changed=true;
      }
    }
    for(const key of this.positions.keys())if(!this.rows.has(key))this.positions.delete(key);
    this.notify(changed);
  }
  private remove(copy:Copy){
    this.size-=copy.blob.size;
    this.copies.delete(copy.key);
    this.db?.transaction("copies","readwrite").objectStore("copies").delete(copy.key);
  }
  private add(copy:Copy){
    this.copies.set(copy.key,copy);
    this.size+=copy.blob.size;
    while(this.size>this.limit || this.copies.size>256)this.remove(this.copies.values().next().value!);
  }
  private mark(cutoff:Cutoff){
    this.cleared=cutoff.time;
    this.positions=new Map(cutoff.positions);
    this.copies.clear();
    this.size=0;
    this.db?.transaction("copies","readwrite").objectStore("copies").clear();
    try {globalThis.localStorage?.setItem(this.name,JSON.stringify(cutoff));} catch { /* in-memory cutoff */ }
    this.notify(true);
  }
  async clear(sessions:Session[]){
    const name=this.name;
    await this.ready;
    if(!name || this.name!==name)return 0;
    const bytes=this.size;
    const cutoff:Cutoff={time:Date.now(),positions:sessions.map(s=>[s.session_id,s.revision??0])};
    this.mark(cutoff);
    this.channel?.postMessage(cutoff);
    return bytes;
  }
  // A desktop process can exit before logout finishes. Check the current
  // owner again after enumeration so a concurrent sign-in keeps its store.
  async forget(){
    this.reset();
    if(!globalThis.indexedDB?.databases)return;
    for(const {name} of await indexedDB.databases().catch(()=>[])){
      if(!name || name===this.name || !/^paico\.media\.[a-f0-9]{64}$/.test(name))continue;
      indexedDB.deleteDatabase(name);
      try {globalThis.localStorage?.removeItem(name);} catch { /* storage blocked */ }
    }
  }
  reset(broadcast=true){
    if(!this.name)return;
    if(broadcast)this.channel?.postMessage(null);
    this.channel?.close();
    this.channel=undefined;
    this.db?.close();
    this.db=undefined;
    if(typeof indexedDB!=="undefined")indexedDB.deleteDatabase(this.name);
    try {globalThis.localStorage?.removeItem(this.name);} catch { /* blocked storage */ }
    this.name=this.owner="";
    this.cleared=this.size=0;
    this.positions.clear();
    this.copies.clear();
    this.rows.clear();
    this.sources=undefined;
    this.revoked.clear();
    this.ready=Promise.resolve();
    this.notify(true);
  }
  private key(scope:MediaScope,id:string){return JSON.stringify([scope.session,id]);}
  discard(scope:MediaScope,id:string){
    if(this.owner!==scope.owner)return;
    const copy=this.copies.get(this.key(scope,id));
    if(copy){this.remove(copy);this.notify();}
  }
  has(scope:MediaScope,id:string){return this.owner===scope.owner && this.copies.has(this.key(scope,id));}
  manual(scope:MediaScope,id:string) {
    if(!this.cleared || this.has(scope,id))return false;
    const position=this.positions.get(scope.session);
    return position && scope.position ? scope.position<=position : !(Date.parse(scope.created)>this.cleared);
  }
  async load(scope:MediaScope,id:string,fetch:()=>Promise<Blob>,manual=false,source?:string){
    const epoch=this.epoch,key=this.key(scope,id);
    const check=()=>{
      if(epoch!==this.epoch || this.owner!==scope.owner || !this.rows.has(scope.session) || this.revoked.has(key) ||
        source && this.sources && !this.sources.has(source))
        throw new DOMException("Media access changed","AbortError");
    };
    await this.ready;
    check();
    const hit=this.copies.get(key);
    if(hit){
      this.copies.delete(key);
      this.copies.set(key,hit);
      hit.used=Date.now();
      this.db?.transaction("copies","readwrite").objectStore("copies").put(hit);
      return hit.blob;
    }
    if(!manual && this.manual(scope,id))return;
    let blob:Blob;
    try { blob=await fetch(); }
    catch(e){
      if(epoch===this.epoch && (e as Error).message==="ACCESS_REVOKED")this.reset();
      throw e;
    }
    check();
    if(small(blob) && !this.copies.has(key)){
      const row=this.rows.get(scope.session)!;
      const grants=!source && this.sources?[...this.sources]:undefined;
      const copy:Copy={key,session:scope.session,source,grants,blob,used:Date.now(),created:row.created_at,through:row.history_cleared_through};
      this.db?.transaction("copies","readwrite").objectStore("copies").put(copy);
      this.add(copy);
      this.notify();
    }
    return blob;
  }
}

export const mediaCache=desktop?.isDesktop ? new MediaCache() : undefined;
const zero=()=>0;
const idle=()=>zero;
export function useMediaValue(key:"bytes"|"revision"){
  return useSyncExternalStore(mediaCache?.subscribe??idle,mediaCache?.[key]??zero);
}
