import type { CanvasState, Saved, Work } from "./canvasState";
import type { Message } from "./models";

export type Spec = Work & {reply_id?:string;mode:"standalone"|"isolated"|"images"|"snapshot"; assets:string[]; size_bytes:number};
export function canvasSpec(message:Message,id=message.message_id):Spec|undefined {
  const linked=id!==message.message_id;
  const card=linked ? message.resource_links?.find(c=>c.id===id) : message.resource_card;
  if (message.role!=="assistant" || message.status!=="sent" || message.interrupted ||
      message.task_card || message.secret_export_card || message.question_card || message.card_status ||
      message.engine_switch || message.reply_kind==="question" ||
      message.execution_route || message.source || (message.attachment_count??0)!==0 || message.attachments?.length || message.local_files?.length ||
      card?.kind!=="artifact" || card.status==="cleared" || card.id!==id) return;
  const last=card.versions.at(-1);
  if (!last || last.status || !Number.isSafeInteger(last.version) || last.version<1 || last.version>50 || !Number.isSafeInteger(last.size_bytes) || last.mime_type!=="text/html" || !/\.html?$/i.test(last.name) ||
      last.size_bytes<1 || last.size_bytes>65536) return;
  const c=last.canvas as Partial<Spec> & {schema?:number;complete?:boolean;kind?:string} | undefined;
  if (c?.schema!==1 || c.complete!==true || !Array.isArray(c.assets) || c.assets.length>4 ||
      !c.assets.every(id=>typeof id==="string" && /^[A-Za-z0-9_-]{1,96}$/.test(id)) ||
      new Set(c.assets).size!==c.assets.length) return;
  const mode=c.mode;
  if (!(mode==="snapshot" && c.kind==="snapshot" && !c.assets.length ||
        (mode==="isolated" || mode==="standalone") && c.kind==="html" && !c.assets.length ||
        mode==="images" && c.kind==="html" && c.assets.length)) return;
  if(linked && mode!=="standalone")return;
  return {...(linked?{reply_id:message.message_id}:{}),message_id:card.id,version:last.version,size_bytes:last.size_bytes,mode,assets:c.assets};
}

// These are authenticated host-side events. Provenance, gesture and privacy flags
// are sideband metadata and MUST NOT be copied from the author's JSON.
type FrameEvent = {
  source:object; origin:string; instance:string; version:number; seq:number;
  change?:"public-user"|"private"|"restore"; data:string;
};
// Returned out of band by the trusted authorizer, never by HTML or message metadata.
// Only stripped, re-encoded raster surfaces may be handed to an image-only renderer.
export type Raster = {id:string; mime_type:string; size_bytes:number; width:number; height:number};
export type Grant = Work & {
  schema:1; owner:string; session:string; instance:string; verified:true;
  mode:Spec["mode"]; size_bytes:number; assets:Raster[];
};
export function permits(g:Grant,spec:Spec,owner:string,session:string,instance:string) {
  if (!owner || !session || !instance || g?.schema!==1 || g.verified!==true || g.owner!==owner ||
      g.session!==session || g.instance!==instance || g.message_id!==spec.message_id ||
      g.version!==spec.version || g.mode!==spec.mode || g.size_bytes!==spec.size_bytes ||
      !Array.isArray(g.assets) || g.assets.length!==spec.assets.length) return false;
  let pixels=0;
  return g.assets.every((a,i)=>a?.id===spec.assets[i] && ["image/png","image/jpeg"].includes(a.mime_type) &&
    Number.isSafeInteger(a.size_bytes) && a.size_bytes>0 && a.size_bytes<=1048576 &&
    [a.width,a.height].every(n=>Number.isSafeInteger(n) && n>0 && n<=4096) &&
    (pixels+=a.width*a.height)<=8_000_000);
}
export type Lease = {
  grant:Grant;
  source:object; origin:string; saved:Saved;
  present:(target:HTMLElement,receive:(event:FrameEvent)=>void)=>void|Promise<void>;
  restore:(json:string)=>void;
  seek?:(minute:number)=>void;
  pending?:()=>boolean;
  flush:()=>Promise<void>;
  theme:(colors:Record<string,string>)=>void;
  close:()=>void;
};
export type CanvasClient = {
  state:CanvasState;
  refresh?:(id?:string,version?:number)=>void;
  dispose?:()=>void;
  // Only installed by a verified, isolated host after server negotiation.
  authorize:(spec:Spec,instance:string,signal:AbortSignal,revoke:()=>void,reload?:()=>void)=>Promise<Lease>;
};

export function channel(lease:Lease, spec:Spec, instance:string, visible:()=>boolean,
    resize:(h:number)=>void, edit:(json:string)=>void) {
  let seq=0, start=performance.now(), count=0;
  return (event:FrameEvent)=>{
    if (!visible() || !lease.source || lease.source!==event.source || !lease.origin ||
        lease.origin!==event.origin || event.instance!==instance || event.version!==spec.version ||
        !Number.isSafeInteger(event.seq) || event.seq<=seq) return;
    seq=event.seq;
    const now=performance.now();
    if (now-start>=1000) { start=now; count=0; }
    if (++count>30 || typeof event.data!=="string" || event.data.length>9216 || new TextEncoder().encode(event.data).length>9216) throw Error("TOO_LARGE");
    const data=JSON.parse(event.data);
    if (data?.type==="size" && Number.isSafeInteger(data.height) && data.height>0)
      resize(Math.min(4096,Math.max(96,data.height)));
    else if (data?.type==="state" && spec.mode==="isolated" && event.change==="public-user")
      edit(data.json);
  };
}
