import { useContext, useLayoutEffect, useRef, useState, useReducer, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ResourceLinks } from "./ui";
import { Zip, ZipPassThrough } from "fflate";
import { Archive, ArrowRightLeft, ArrowUpRight, ChevronLeft, ChevronRight, CodeXml, Eye, FolderOpen, Maximize2 } from "lucide-react";
import { formatStorage } from "../api/storage";
import { canvasSpec, type CanvasClient } from "../api/canvasHost";
import { CanvasResource } from "./CanvasResource";
import type { Message, Node } from "../api/models";
import { previewKind, type ResourceCard, type ResourceFile, type ResourceVersion, type TransferStatus } from "../api/messageResources";
import { actions, previewLimit, type Action, type ResourceClient, type ResourceEntry } from "../api/resourceRequests";
import { Modal } from "./overlays";
import { DownloadMenu, Filename, ImagePreview, TextPreview, PreviewSurface } from "./PreviewSurface";
import { useToast } from "./Toast";
import {inlineImageLimit, mediaCache, useMediaValue} from "../api/mediaCache";
import { ClearedFile, MessageMedia, ReloadPicture } from "./ChatAttachments";
import { FileMarkdown, FilePreview } from "./FilePreview";
import { TimelinePart, TimelineControls, usePlayback, type Playback } from "./MediaTimeline";
import "./MessageResource.css";

const errors = new Map([
  ["NODE_OFFLINE", ["设备离线", "Device offline"]],
  ["FILE_CHANGED", ["文件已改动", "File changed"]],
  ["BUSY", ["设备忙，请稍后重试", "Device busy. Try again later."]],
  ["CLOUD_STORAGE_QUOTA_EXCEEDED", ["个人云空间不足，请清理文件后重试", "Personal cloud storage is full. Delete files and try again."]],
  ["NOT_FOUND", ["文件已失效", "File unavailable"]],
  ["ACCESS_REVOKED", ["访问权限已撤销", "Access revoked"]],
  ["TOO_LARGE", ["文件过大", "File too large"]],
  ["UNSUPPORTED", ["不支持此预览", "Preview unavailable"]],
  ["CONFLICT", ["状态已变化，请核对后再试", "Status changed. Review and try again."]],
  ["INTERRUPTED", ["传输中断", "Transfer interrupted"]],
  ["CANCELED", ["已取消", "Canceled"]],
  ["SOURCE_RETAINED", ["已送达，源文件保留", "Delivered, original retained"]],
  ["DELIVERY_UNKNOWN", ["送达未确认，请先核对接收目录", "Delivery unconfirmed. Check the receiving folder first."]],
]);

export function safeFilename(name: string) {
  const clean = name.normalize("NFKC").replace(/[\\/:*?"<>|\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]/g, "_")
    .replace(/^[. ]+|[. ]+$/g, "").replace(/^(con|prn|aux|nul|com\d|lpt\d)(\.|$)/i, "_$&");
  const chars = Array.from(clean || "file");
  return chars.length <= 56 ? chars.join("") : [...chars.slice(0, 34), "…", ...chars.slice(-20)].join("");
}

function save(name: string, data: BlobPart[]) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob(data, {type: "application/octet-stream"}));
  a.download = safeFilename(name);
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

type Props={
  canvas?: {message:Message; client?:CanvasClient; owner:string; session:string};
  localNodeId?:string; offline?:boolean;
  card?: ResourceCard; links?:ResourceCard[]; children?:ReactNode;
  client: ResourceClient; update:(next:ResourceCard)=>void; zh:boolean; nodes:Node[];
};

export function MessageResource(props:Props) {
  const {card,links,nodes}=props;
  const epoch=useMediaValue("revision");
  if(card?.kind==="transfer")return <Transfer {...props} card={card}/>;
  const cards=card?[card]:links??[];
  const devices=new Set(cards.flatMap(c=>c.kind==="files"?c.items.map(f=>f.node_id):[]));
  const key=JSON.stringify([epoch,cards,props.offline,props.localNodeId,
    nodes.filter(n=>devices.has(n.node_id)).map(n=>[n.node_id,n.online,n.owned])]);
  return <LinkedReply key={key} {...props} cards={cards}/>;
}

type Photo={card:ResourceCard;file:ResourceFile;offline?:boolean;src?:string;error?:string;load:(manual?:boolean)=>void};

// All visible depictions of a frame share one authenticated read. URLs and
// pending reads live only as long as this answer and its access to the device.
function LinkedReply(props:Props & {cards:ResourceCard[]}) {
  const {card,cards,children,zh,client,canvas}=props;
  const scope=useContext(MessageMedia);
  const playback=usePlayback(zh);
  const [,redraw]=useReducer(n=>n+1,0);
  const cache=useRef(new Map<string,{controller:AbortController;src?:string;error?:string}>());
  useLayoutEffect(()=>()=>{
    for(const item of cache.current.values()){
      item.controller.abort();
      if(item.src)URL.revokeObjectURL(item.src);
    }
    cache.current.clear();
  },[]);
  const entries=new Map<string,{card:ResourceCard;file:ResourceEntry;cleared:boolean;offline?:boolean}>();
  const photos=new Map<string,Photo>();
  for(const c of cards){
    const path="/api/v1/message-resources/"+c.id;
    if(c.kind==="files")for(const file of c.items){
      const node=props.nodes.find(n=>n.node_id===file.node_id);
      const key="f/"+c.id+"/"+file.id;
      const missing=scope && mediaCache?.manual(scope,key);
      const revoked=node?.owned===false;
      const offline=revoked || ((props.offline || node?.online===false) && !(scope && mediaCache?.has(scope,key)));
      entries.set(path+"/files/"+file.id,{card:c,file,cleared:file.status==="cleared",offline});
      if(file.status!=="cleared" && file.size_bytes<=inlineImageLimit && previewKind(file)==="image")photos.set(file.id,{
        card:c,file,offline,error:missing?"manual":undefined,...cache.current.get(file.id),load(manual=false){
          const previous=cache.current.get(file.id);
          if(!client.current() || previous && (!manual || !previous.error) || !manual && missing)return;
          const controller=new AbortController();
          const item:{controller:AbortController;src?:string;error?:string}={controller,error:manual?"loading":undefined};
          cache.current.set(file.id,item);
          const {signal}=controller;
          const read=async()=>{
            if(offline)throw Error(revoked?"ACCESS_REVOKED":"NODE_OFFLINE");
            const data=await client.preview(c.id,file,signal);
            signal.throwIfAborted();
            if(!data.image)throw Error("UNSUPPORTED");
            return data.image;
          };
          if(manual)redraw();
          const load=mediaCache&&scope?mediaCache.load(scope,key,read,manual,file.node_id):read();
          void load.then(image=>{
            if(signal.aborted || !client.current())return;
            if(image){item.src=URL.createObjectURL(image);item.error=undefined;}
            else item.error="manual";
            redraw();
          }).catch(e=>{if(!signal.aborted && client.current()){item.error=e.message;redraw();}});
        }
      });
    }
    if(c.kind==="artifact"){
      const file=c.versions.at(-1)!;
      entries.set(path+"/versions/"+file.version,{card:c,file,cleared:c.status==="cleared"||file.status==="cleared",offline:props.offline});
    }
  }
  const gallery=Array.from(photos.values()).filter(p=>!p.offline);
  function render(url:string,label:ReactNode,image:boolean) {
    const [path,part]=url.split("#");
    const entry=entries.get(path);
    if(!entry)return <span>{label}</span>;
    const {file,card,cleared,offline}=entry;
    if(cleared){
      const previous=card.kind==="artifact"&&!card.status&&card.versions.filter(v=>!v.status).at(-1);
      return <div key={url}><ClearedFile name={file.name} mime={file.mime_type} zh={zh}/>
        {previous && <Reference {...props} card={card} entry={previous} gallery={gallery} offline={offline}
          label={(zh?"查看 ":"View ")+"v"+previous.version}/>}</div>;
    }
    const photo=image && "id" in file?photos.get(file.id):undefined;
    const series="version" in file && file.timeline && canvas && canvasSpec(canvas.message,card.id)?.mode==="standalone"
      ?playback(path,file.timeline,id=>photos.has(id)):undefined;
    let poster=false;
    if(series && part && (image?/^(cover|chart|poster)$/:/^(time|table|gallery|at=\d+)$/).test(part)) {
      const nearest=series.points.filter(p=>p.image).reduce((a,b)=>Math.abs(a.minute-series.minute)<=Math.abs(b.minute-series.minute)?a:b);
      const frame=photos.get(nearest.image!)!;
      if(part==="gallery")return <Reference {...props} card={frame.card} entry={frame.file} photo={frame}
        gallery={gallery} label={label} textLink offline={frame.offline} onOpen={()=>series.set({playing:false})}/>;
      const picture=part==="cover"
        ? <Reference {...props} card={frame.card} entry={frame.file} photo={frame} gallery={gallery} offline={frame.offline}
            label={label} caption={false} onOpen={()=>series.set({playing:false})}/>
        : <Picture photo={frame} zh={zh} alt={nearest.label??frame.file.name}/>;
      const thumb=part==="chart"?<Reference {...props} card={card} entry={file} label={picture} gallery={gallery} offline={offline} playback={series} thumb/>:picture;
      const view=<TimelinePart state={series} part={part} image={thumb} label={label}/>;
      if(part!=="poster")return view;
      label=view;
      poster=true;
    }
    return <Reference key={url} {...props} card={card} entry={file} label={label||file.name}
      offline={offline} photo={photo} gallery={gallery} playback={series} poster={poster}/>;
  }
  // Historical rows use the same links and viewer. Only transfers keep a confirmation card.
  if(card)return <div className="legacy-results">{Array.from(entries.keys(),url=>render(url,null,false))}</div>;
  return <ResourceLinks.Provider value={render}>{children}</ResourceLinks.Provider>;
}

function Picture({photo,alt,zh}:{photo:Photo;alt:string;zh:boolean}){
  const box=useRef<HTMLSpanElement>(null);
  const [failed,fail]=useState(false);
  useLayoutEffect(()=>{
    fail(false);
    if(!box.current || photo.offline || photo.src || typeof IntersectionObserver==="undefined")return;
    const observer=new IntersectionObserver(entries=>{
      if(!entries.some(row=>row.isIntersecting))return;
      observer.disconnect();
      photo.load();
    });
    observer.observe(box.current);
    return ()=>observer.disconnect();
  },[photo.file.id]);
  const error=photo.error || (photo.offline?"NODE_OFFLINE":failed?"UNSUPPORTED":"");
  return <span className="media-picture" ref={box}>
    {error?<ReloadPicture zh={zh} error={error}/>:
      photo.src?<img src={photo.src} alt={alt} onError={()=>fail(true)}/>:<span aria-label={alt}/>}
  </span>;
}

function Transfer({card,client,update,zh}:Props & {card:Extract<ResourceCard,{kind:"transfer"}>}) {
  const {show} = useToast();
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState("");
  const active = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => active.current?.abort(), []);

  const t = (cn: string, en: string) => zh ? cn : en;
  const reason = (code: string) => errors.get(code)?.[zh ? 0 : 1] ?? t("操作失败，请重试", "Failed. Try again.");

  async function run(label: string, work: (signal: AbortSignal) => Promise<void>) {
    if (active.current || !client.current()) return;
    active.current = new AbortController();
    const {signal} = active.current;
    setBusy(label);
    try { await work(signal); }
    catch (e) {
      if (!signal.aborted && client.current()) show(reason((e as Error).message), {tone:"error"});
    } finally {
      active.current = null;
      setBusy("");
    }
  }
  const moving = card.operation === "move";
  const operation = moving ? t("移动", "Move") : t("复制", "Copy");
  const status: Record<TransferStatus,string> = {
    pending:t("待确认","Pending"), running:t("传输中","Transferring"), completed:t("已完成","Completed"),
    failed:t("失败","Failed"), partial:t("部分失败","Partially failed"), canceled:t("已取消","Canceled"),
  };
  const items = card.items.filter(item => card.status !== "pending" || item.status === "pending");
  const destination = card.target_name + t(" · 接收目录", " · Receiving folder");
  const submit = (action: Action) => run(t("提交中…","Submitting…"), async signal => {
    const {next, conflict} = await client.transfer(card, action, signal);
    if (signal.aborted || !client.current()) return;
    if (conflict) show(reason(conflict), {tone:"error"});
    update(next);
  });
  return <section className="message-resource transfer-resource" aria-busy={!!busy}>
    <div className="resource-row"><ArrowRightLeft size={16}/><strong>{operation} → {destination}</strong>
      <small role="status">{busy || status[card.status]}</small></div>
    {items.map(item => <div key={item.id} className="resource-row">
      <div className="resource-meta"><Filename name={item.name}/><small>{item.device_name} · {formatStorage(item.size_bytes)}</small>
        {item.status === "running" && item.size_bytes > 0 &&
          <progress aria-label={item.name} value={item.bytes_done ?? 0} max={item.size_bytes}/>}
      </div>
      <small className={item.error_code === "SOURCE_RETAINED" ? "resource-retained" :
        item.error_code || item.status === "failed" ? "resource-error" : ""}>
        {item.error_code ? reason(item.error_code) : item.status === "running"
          ? formatStorage(item.bytes_done ?? 0) + " / " + formatStorage(item.size_bytes) : status[item.status]}</small>
    </div>)}
    <div className="resource-actions">{actions(card).map(action =>
      <button key={action} disabled={!!busy} className={action === "confirm" ? "primary" : action === "retry" ? "secondary" : ""}
        onClick={() => action === "confirm" && moving ? setConfirm(true) : void submit(action)}>
        {action === "confirm" ? (moving ? t("确认移动","Confirm move") : t("确认复制","Confirm copy"))
          : action === "retry" ? t("重试","Retry") : t("取消","Cancel")}
      </button>)}</div>
    {confirm && <Modal title={t("确认移动","Confirm move")} close={() => setConfirm(false)} closeLabel={t("关闭","Close")}
      footer={<div className="actions"><button onClick={() => setConfirm(false)}>{t("取消","Cancel")}</button>
        <button className="danger" onClick={() => {setConfirm(false); void submit("confirm");}}>{operation}</button></div>}>
      <p>{t("文件送达并校验通过后，将删除对应的源文件。","Each original will be deleted after its copy is delivered and verified.")}</p>
      <div className="resource-review">{destination}{items.map(item => <div key={item.id}>{item.device_name} · {item.name}</div>)}</div>
    </Modal>}
  </section>;
}

type RevealBridge = Required<Pick<NonNullable<typeof window.skiffDesktop>,"revealResourceFile">>;
function localBridge(file:ResourceFile, localNodeId?:string) {
  const bridge = window.skiffDesktop;
  if (bridge?.isDesktop && localNodeId?.trim() && file.node_id === localNodeId &&
      typeof bridge.revealResourceFile === "function") return bridge as RevealBridge;
}

function Reference({entry,card:initialCard,client,canvas,zh,localNodeId,offline,label,photo,gallery,caption=true,playback,poster,thumb,textLink,onOpen}: Props & {
  entry:ResourceEntry;card:ResourceCard;label:ReactNode;photo?:Photo;gallery:Photo[];caption?:boolean;
  playback?:Playback;poster?:boolean;thumb?:boolean;textLink?:boolean;onOpen?:()=>void;
}) {
  const [slide,move]=useState<string>();
  const current=gallery.find(p=>p.file.id===slide)??photo;
  const card=current?.card??initialCard;
  const [selected,select]=useState<ResourceVersion>();
  const [fresh,refresh]=useState<ResourceFile>();
  const file=current?.file??selected??fresh??entry;
  const [open,setOpen]=useState(false);
  const [error,fail]=useState("");
  const [busy,setBusy]=useState(false);
  const {show}=useToast();
  const t=(cn:string,en:string)=>zh?cn:en;
  const reason=(code:string)=>errors.get(code)?.[zh?0:1]??t("操作失败，请重试","Failed. Try again.");
  const name=safeFilename(file.name);
  const local="id" in file && localBridge(file,localNodeId);
  const download=useRef<AbortController|null>(null);
  const close=()=>{setOpen(false);move(undefined);download.current?.abort();};
  useLayoutEffect(()=>()=>{
    download.current?.abort();
  },[]);
  useLayoutEffect(()=>{
    if(!open)return;
    window.dispatchEvent(new Event("skiff:file-preview"));
    window.addEventListener("skiff:file-preview",close);
    return ()=>window.removeEventListener("skiff:file-preview",close);
  },[open]);
  useLayoutEffect(()=>{
    if(offline || !("id" in entry) || entry.preview_kind!=null || !client.current())return;
    const controller=new AbortController();
    const {signal}=controller;
    void client.files(card.id,card.rev,signal).then(next=>{
      if(signal.aborted || !client.current())return;
      const match=next.items.find(f=>f.id===entry.id && f.node_id===entry.node_id && f.name===entry.name && f.size_bytes===entry.size_bytes);
      if(match)refresh(match);
    }).catch(e=>{if(!signal.aborted && client.current())fail(e.message);});
    return ()=>controller.abort();
  },[card.id,card.rev,offline]);
  const turn=(step:number)=>{
    if(busy || !current || gallery.length<2)return;
    const next=gallery[(gallery.indexOf(current)+step+gallery.length)%gallery.length];
    next.load(true);
    fail("");
    move(next.file.id);
  };
  useLayoutEffect(()=>{
    if(!open || !current || gallery.length<2)return;
    const key=(e:KeyboardEvent)=>{
      if(e.key==="ArrowLeft" || e.key==="ArrowRight"){e.preventDefault();turn(e.key==="ArrowLeft"?-1:1);}
    };
    window.addEventListener("keydown",key);
    return ()=>window.removeEventListener("keydown",key);
  },[open,current,busy]);
  const files=card.kind==="files" ? card.items.filter(f=>f.status!=="cleared") : [];
  async function saveFiles(items:ResourceEntry[]){
    if(!client.current() || download.current)return;
    const controller=new AbortController();
    const {signal}=controller;
    download.current=controller;
    setBusy(true);
    try {
      const parts:Blob[]=[];
      const archive=items.length>1 && new Zip((error,bytes)=>{
        if(error)throw error;
        parts.push(new Blob([bytes]));
      });
      let count=0;
      let failure="";
      for(const [index,item] of items.entries()){
        let bytes:Uint8Array<ArrayBuffer>;
        try { bytes=await client.bytes(card.id,item,signal); }
        catch(e){
          if(signal.aborted || !client.current())return;
          failure=reason((e as Error).message);
          continue;
        }
        if(signal.aborted || !client.current())return;
        if(!archive)return save(item.name,[bytes]);
        const entry=new ZipPassThrough((index+1)+"-"+safeFilename(item.name));
        archive.add(entry);
        entry.push(bytes,true);
        count++;
      }
      if(archive && count){
        archive.end();
        save("files.zip",parts);
      }
      if(failure)show(!archive?failure:t(`已读取 ${count} 项，${items.length-count} 项失败`,
        `${count} ready, ${items.length-count} failed`),{tone:"error",detail:archive?failure:undefined});
    }catch(e){
      if(!signal.aborted && client.current())show(reason((e as Error).message),{tone:"error"});
    }finally{
      if(download.current===controller){
        download.current=null;
        setBusy(false);
      }
    }
  }
  const button=<button type="button" className={photo&&!textLink?"inline-result-image":poster?"media-page-link":thumb?"media-thumb":"inline-result-link"}
    data-resource-id={initialCard.id} data-version={"version" in file?file.version:undefined} aria-expanded={open}
    aria-label={t("预览 ","Preview ")+safeFilename(entry.name)} onClick={event=>{
      event.preventDefault();event.stopPropagation();
      if(photo?.error==="loading")return;
      if(photo?.error || photo?.offline){photo.load(true);return;}
      if(offline||!client.current())return show(reason("NODE_OFFLINE"),{tone:"error"});
      onOpen?.();
      photo?.load(true);
      setOpen(true);
    }}>
    {photo&&!textLink?<><Picture photo={photo} zh={zh} alt={typeof label==="string"?label:name}/><Maximize2 size={16} aria-hidden/>
      {caption && <small className="media-caption">{label}</small>}</>:<>{label}{!poster && !thumb && <ArrowUpRight size={15} aria-hidden/>}</>}
    {error && <small role="alert">{reason(error)}</small>}</button>;
  if(!open)return button;
  const actions=<>
    {current && gallery.length>1 && [<ChevronLeft size={18}/>,<ChevronRight size={18}/>].map((icon,i)=>
      <button className="image-step" type="button" disabled={busy} aria-label={i?t("下一张","Next image"):t("上一张","Previous image")} key={i} onClick={()=>turn(i?1:-1)}>{icon}</button>)}
    {"id" in file && <small className="preview-origin">{file.device_name} · {formatStorage(file.size_bytes)}</small>}
    {card.kind==="artifact" && card.versions.length>1 && "version" in file &&
      <select aria-label={t("版本","Version")} value={file.version} disabled={busy}
        onChange={e=>select(card.versions.find(v=>v.version===Number(e.target.value)))}>
        {card.versions.map(v=><option key={v.version} value={v.version} disabled={!!v.status}>v{v.version}{v.status?t(" · 已清理"," · Cleared"):""}</option>)}
      </select>}
    {local && "id" in file && <button type="button" aria-label={t("在文件夹中打开","Show in folder")} onClick={async()=>{
      if(!client.current())return;
      try { await local.revealResourceFile(card.id,file.id,file.node_id); }
      catch(e){
        const code=(e as Error).message;
        if(client.current())show(code==="NOT_LOCAL" ? t("文件不在本机","File is not on this device") :
          code==="NOT_FOUND" ? t("文件已移动或删除","File moved or deleted") :
          code==="INTERRUPTED" ? t("打开文件夹时中断","Opening the folder was interrupted") : reason(code),{tone:"error"});
      }
    }}><FolderOpen size={18}/></button>}
    <DownloadMenu zh={zh} busy={busy} onDownload={()=>void saveFiles([file])}>
      {files.length>1 && <button type="button" onClick={()=>void saveFiles(files)}>
        <Archive size={17}/>{t("全部下载","Download all")}</button>}
    </DownloadMenu>
  </>;
  const surface={title:name,zh,close,actions};
  return <>{button}{createPortal("id" in file ? current
    ? current.error || error ? <PreviewSurface {...surface}><span role="alert">{reason(current.error||error)}</span></PreviewSurface>
      : <ImagePreview key={file.id} {...surface} src={current.src} filename onError={()=>fail("UNSUPPORTED")} turn={gallery.length>1?turn:undefined}/>
    : <FilePreview {...surface} id={card.id} file={file} local={!!local} client={client} reason={reason}/>
    : <WorkPreview {...surface} playback={file===entry?playback:undefined} key={file.version} id={card.id} version={file} client={client} canvas={canvas} reason={reason}/>,document.body)}</>;
}

function WorkPreview({id,version,client,canvas,reason,playback,...surface}:Pick<Props,"client"|"canvas"|"zh">&{
  id:string;version:ResourceVersion;playback?:Playback;reason:(code:string)=>string;title:string;close:()=>void;actions:ReactNode;
}){
  const scope=useContext(MessageMedia);
  const spec=canvas && canvasSpec(canvas.message,id);
  const interactive=canvas?.client && spec?.version===version.version;
  const [source,setSource]=useState(false);
  const [text,setText]=useState<string>();
  const [error,fail]=useState("");
  useLayoutEffect(()=>{
    if(interactive&&!source)return;
    const controller=new AbortController();
    const {signal}=controller;
    const load=async()=>{
      if(version.size_bytes>previewLimit)throw Error("TOO_LARGE");
      const read=()=>client.bytes(id,version,signal);
      const bytes=mediaCache && version.mime_type==="text/html" && scope
        ?await mediaCache.load(scope,"v/"+id+"/"+version.version,
          async()=>new Blob([await read()],{type:version.mime_type}),true).then(blob=>blob?.arrayBuffer())
        :await read();
      if(!signal.aborted && client.current())setText(new TextDecoder("utf-8",{fatal:true}).decode(bytes));
    };
    void load().catch(e=>{if(!signal.aborted&&client.current())fail(e.message);});
    return ()=>controller.abort();
  },[interactive,source]);
  const {zh}=surface;
  if(interactive && canvas?.client)return <CanvasResource {...surface} spec={spec} client={canvas.client}
    owner={canvas.owner} session={canvas.session} minute={playback?.minute}
    controls={playback && <TimelineControls state={playback}/>} actions={<>
      <button type="button" onClick={()=>setSource(!source)} aria-label={source?(zh?"预览":"Preview"):(zh?"查看源码":"View source")}>
        {source?<Eye size={18}/>:<CodeXml size={18}/>}</button>
      {surface.actions}</>} source={source ? (error?reason(error):text??(zh?"读取中…":"Loading…")):undefined}>
      <span role="alert">{zh?"预览载入失败":"Preview failed"}</span>
    </CanvasResource>;
  if(text===undefined)return <PreviewSurface {...surface}>{error?<span role="alert">{reason(error)}</span>:<span role="status">{zh?"读取中…":"Loading…"}</span>}</PreviewSurface>;
  if(version.mime_type==="text/markdown")return <PreviewSurface {...surface}><FileMarkdown text={text}/></PreviewSurface>;
  return <TextPreview {...surface} text={text} staticOnly={spec?.mode==="standalone"}/>;
}
