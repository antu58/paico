import {useSyncExternalStore} from "react";
import {desktop} from "../desktop";
import type {MediaBridge,MediaCopy,MediaMark} from "../media-store";
import type {Session} from "./models";

const MiB=1024**2;
export const inlineImageLimit=2*MiB;
export type MediaScope={owner:string;session:string;position?:number;created:string};
type Copy=MediaCopy & {blob?:Blob};

function small(blob:Blob) {
  return blob.size>0 && (blob.type==="text/html" ? blob.size<=MiB :
    blob.size<=inlineImageLimit && /^image\/(png|jpe?g|webp|gif|bmp|heic|heif|avif)$/.test(blob.type));
}

// Only remove pre-release cache keys accessible to this desktop origin.
async function removeLegacy(){
  const legacy=/^paico\.media\.[a-f0-9]{64}$/;
  try {
    for(const key of Object.keys(localStorage))if(legacy.test(key))localStorage.removeItem(key);
    for(const {name} of await indexedDB.databases())if(name && legacy.test(name))indexedDB.deleteDatabase(name);
  } catch { /* Storage may be disabled. */ }
}

// Only the desktop owns a cache. The Web renderer releases media with its view.
export class MediaCache {
  private owner="";
  private server="";
  private id="";
  private binding=0;
  private rows=new Map<string,Session>();
  private sources?:Set<string>;
  private revoked=new Set<string>();
  private copies=new Map<string,Copy>();
  private positions=new Map<string,MediaMark>();
  private cleared=0;
  private size=0;
  private epoch=0;
  private ready=Promise.resolve();
  private listeners=new Set<()=>void>();
  constructor(private limit=64*MiB,private disk:MediaBridge|undefined=desktop?.media){}
  ownedBy=(owner:string)=>this.owner===owner;
  active=(owner:string,session:string)=>this.owner===owner && this.rows.has(session);
  bytes=()=>this.size;
  revision=()=>this.epoch;
  subscribe=(fn:()=>void)=>{this.listeners.add(fn);return ()=>{this.listeners.delete(fn);};};
  private notify(invalidate=false){
    if(invalidate)this.epoch++;
    for(const fn of this.listeners)fn();
  }
  private async restore(){
    const opening=this.binding;
    const saved=await this.disk?.open(this.server,this.owner).catch(()=>undefined);
    if(!saved || opening!==this.binding)return;
    this.id=saved.id;
    this.cleared=saved.index.time;
    this.positions=new Map(saved.index.positions);
    for(const copy of saved.index.copies)this.add(copy);
    await this.reconcile();
  }
  private async save(bytes?:Uint8Array){
    if(!this.id || !this.disk)return;
    const index={time:this.cleared,positions:[...this.positions],copies:[...this.copies.values()]};
    await this.disk.save(this.id,index,bytes).catch(()=>console.warn("Could not save desktop media cache"));
  }
  async bind(owner:string,sessions:Session[],server="",sources?:Set<string>){
    if(!owner)return this.forget();
    const opening=owner!==this.owner || server!==this.server;
    if(opening){
      this.reset();
      this.owner=owner;
      this.server=server;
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
    // Revoke before yielding, including while the desktop index opens.
    const update=this.reconcile(changed);
    if(opening && this.disk)this.ready=this.restore();
    await update;
    await this.ready;
  }
  private async reconcile(changed=false){
    const count=this.copies.size,marks=this.positions.size;
    const sources=this.sources;
    for(const copy of this.copies.values()){
      const row=this.rows.get(copy.session);
      if(!row || row.created_at!==copy.created || copy.through!==row.history_cleared_through ||
        this.revoked.has(copy.key) || sources && (copy.source?!sources.has(copy.source):copy.grants?.some(id=>!sources.has(id)))){
        this.remove(copy);
        changed=true;
      }
    }
    for(const [key,mark] of this.positions){
      const row=this.rows.get(key);
      if(!row || row.created_at!==mark.created || row.history_cleared_through!==mark.through)this.positions.delete(key);
    }
    if(!this.positions.size)this.cleared=0;
    this.notify(changed);
    if(count!==this.copies.size || marks!==this.positions.size)await this.save();
  }
  private remove(copy:Copy){
    this.size-=copy.size;
    this.copies.delete(copy.key);
  }
  private add(copy:Copy){
    this.copies.set(copy.key,copy);
    this.size+=copy.size;
    while(this.size>this.limit || this.copies.size>256)this.remove(this.copies.values().next().value!);
  }
  async clear(sessions:Session[]){
    const ready=this.ready;
    await ready;
    if(!this.owner || this.ready!==ready)return 0;
    const bytes=this.size;
    this.cleared=Date.now();
    this.positions=new Map(sessions.filter(s=>this.rows.has(s.session_id)).map(s=>[s.session_id,
      {position:s.revision??0,created:s.created_at,through:s.history_cleared_through}]));
    this.copies.clear();
    this.size=0;
    this.notify(true);
    await this.save();
    return bytes;
  }
  reset(){
    if(this.owner)void this.forget();
  }
  async forget(){
    const pending=this.disk?.forget().catch(()=>console.warn("Could not clear desktop media cache"));
    if(!this.owner)return pending;
    this.binding++;
    this.id=this.server=this.owner="";
    this.cleared=this.size=0;
    this.positions.clear();
    this.copies.clear();
    this.rows.clear();
    this.sources=undefined;
    this.revoked.clear();
    this.ready=Promise.resolve();
    this.notify(true);
    await pending;
  }
  private key(scope:MediaScope,id:string){return JSON.stringify([scope.session,id]);}
  discard(scope:MediaScope,id:string){
    if(this.owner!==scope.owner)return;
    const copy=this.copies.get(this.key(scope,id));
    if(copy){this.remove(copy);void this.save();this.notify();}
  }
  has(scope:MediaScope,id:string){return this.owner===scope.owner && this.copies.has(this.key(scope,id));}
  manual(scope:MediaScope,id:string) {
    if(!this.cleared || this.has(scope,id))return false;
    const mark=this.positions.get(scope.session);
    if(!mark)return false;
    const {position}=mark;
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
      let blob=hit.blob;
      if(!blob && this.id && this.disk){
        const bytes=await this.disk.read(this.id,key).catch(()=>null);
        check();
        if(bytes)blob=new Blob([bytes],{type:hit.type});
      }
      if(blob && this.copies.size===1)return blob;
      if(this.copies.get(key)===hit){
        this.remove(hit);
        if(blob)this.add(hit);
        else this.notify();
        await this.save();
        check();
      }
      if(blob)return blob;
    }
    if(!manual && this.manual(scope,id))return;
    let blob:Blob;
    try { blob=await fetch(); }
    catch(e){
      if(epoch===this.epoch && (e as Error).message==="ACCESS_REVOKED")this.reset();
      throw e;
    }
    check();
    if(small(blob) && !this.copies.has(key) && blob.size<=this.limit){
      const bytes=this.id?new Uint8Array(await blob.arrayBuffer()):undefined;
      check();
      if(this.copies.has(key))return blob;
      const row=this.rows.get(scope.session)!;
      const grants=!source && this.sources?[...this.sources]:undefined;
      this.add({key,session:scope.session,source,grants,type:blob.type,size:blob.size,
        created:row.created_at,through:row.history_cleared_through,...(bytes?{}:{blob})});
      this.notify();
      await this.save(bytes);
      check();
    }
    return blob;
  }
}

export const mediaCache=desktop?.isDesktop ? new MediaCache() : undefined;
if(mediaCache)void removeLegacy();
const zero=()=>0;
const idle=()=>zero;
export function useMediaValue(key:"bytes"|"revision"){
  return useSyncExternalStore(mediaCache?.subscribe??idle,mediaCache?.[key]??zero);
}
