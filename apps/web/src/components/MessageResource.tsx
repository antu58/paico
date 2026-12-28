import { useLayoutEffect, useRef, useState } from "react";
import { ArrowRightLeft, ChevronDown, CodeXml, Download, Eye, File, FileImage, FileText, FileVideo, Files, FolderOpen } from "lucide-react";
import { formatStorage } from "../api/storage";
import { canvasSpec, type CanvasClient } from "../api/canvasHost";
import { CanvasResource } from "./CanvasResource";
import type { Message, Node } from "../api/models";
import { previewKind, type ResourceCard, type ResourceFile, type TransferStatus } from "../api/messageResources";
import { actions, previewLimit, type Action, type ResourceClient, type ResourceEntry } from "../api/resourceRequests";
import { Modal } from "./overlays";
import { Filename, ImagePreview, PreviewSurface } from "./PreviewSurface";
import { useToast } from "./Toast";
import { ClearedFile } from "./ChatAttachments";
import { FilePreview } from "./FilePreview";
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

type Preview = {file: ResourceEntry; text?: string; image?: string};

// Only decode raster signatures. Markup, including disguised HTML/SVG,
// reaches the renderer solely as a literal text node.
async function preview(file: ResourceEntry, bytes: Uint8Array): Promise<Preview> {
  const png = [137,80,78,71,13,10,26,10].every((value, i) => bytes[i] === value);
  const jpeg = bytes[0] === 255 && bytes[1] === 216 && bytes[2] === 255;
  if (png || jpeg) {
    const image = new Blob([bytes], {type: png ? "image/png" : "image/jpeg"});
    if (png) {
      const header = new DataView(bytes.buffer, bytes.byteOffset, bytes.length);
      if (bytes.length < 24 || header.getUint32(16) > 4096 || header.getUint32(20) > 4096) throw Error("TOO_LARGE");
    }
    const bitmap = await createImageBitmap(image);
    try {
      if (Math.max(bitmap.width, bitmap.height) > 4096) throw Error("TOO_LARGE");
      const canvas = document.createElement("canvas");
      const scale = Math.min(1,1280 / Math.max(bitmap.width, bitmap.height));
      canvas.width = Math.max(1,Math.round(bitmap.width * scale));
      canvas.height = Math.max(1,Math.round(bitmap.height * scale));
      canvas.getContext("2d")!.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      return {file, image: canvas.toDataURL()};
    } finally { bitmap.close(); }
  }
  try {
    const text = new TextDecoder("utf-8", {fatal:true}).decode(bytes);
    if (!/[\x00-\x08\x0e-\x1f]/.test(text) && !text.startsWith("%PDF-")) return {file, text};
  } catch { /* Binary file. */ }
  throw Error("UNSUPPORTED");
}

export function MessageResource({card, canvas, body, client, update, zh, nodes, localNodeId, offline}: {
  canvas?: {message:Message; client?:CanvasClient; owner:string; session:string};
  localNodeId?:string; offline?:boolean;
  card: ResourceCard; body: string; client: ResourceClient; update: (next: ResourceCard) => void; zh: boolean; nodes: Node[];
}) {
  const {show} = useToast();
  const [confirm, setConfirm] = useState(false);
  const [version, setVersion] = useState<number>();
  const [view, setView] = useState<Preview>();
  const [collapsed, setCollapsed] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [issues, setIssues] = useState(new Map<ResourceEntry, string>());
  const [busy, setBusy] = useState("");
  const active = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => active.current?.abort(), []);

  const t = (cn: string, en: string) => zh ? cn : en;
  const reason = (code: string) => errors.get(code)?.[zh ? 0 : 1] ?? t("操作失败，请重试", "Failed. Try again.");

  const closeView = () => { setView(undefined); setExpanded(false); };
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
  if (card.kind === "transfer") {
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

  const failure = (file: ResourceEntry, code?: string) => setIssues(before => {
    const next = new Map(before);
    if (code) next.set(file, reason(code)); else next.delete(file);
    return next;
  });
  const inspect = (file: ResourceEntry) => run(t("读取中…","Loading…"), async signal => {
    closeView();
    failure(file);
    try {
      if (file.size_bytes > previewLimit) throw Error("TOO_LARGE");
      const result = await preview(file, await client.bytes(card.id, file, signal));
      if (!signal.aborted && client.current()) setView(result);
    } catch (e) {
      if (!signal.aborted && client.current()) failure(file, (e as Error).message || "unknown");
      throw e;
    }
  });
  const download = (entries: ResourceEntry[]) => run(t("下载中…","Downloading…"), async signal => {
    const batch = entries.length > 1;
    const zip = batch ? await import("fflate") : null;
    const parts: Blob[] = [];
    const archive = zip && new zip.Zip((error, bytes) => {
      if (error) throw error;
      parts.push(new Blob([bytes]));
    });
    let count = 0;
    for (const [index, file] of entries.entries()) {
      if (signal.aborted || !client.current()) return;
      if (batch) setBusy(t("读取中 ","Reading ") + (index+1) + "/" + entries.length);
      try {
        const bytes = await client.bytes(card.id, file, signal);
        if (signal.aborted || !client.current()) return;
        if (archive && zip) {
          const entry = new zip.ZipPassThrough((index+1) + "-" + safeFilename(file.name));
          archive.add(entry);
          entry.push(bytes,true);
        } else save(file.name, [bytes]);
        count++;
        failure(file);
      } catch (e) {
        if (signal.aborted || !client.current()) return;
        failure(file, (e as Error).message || "unknown");
        if (!batch) throw e;
      }
    }
    if (archive && count) {
      archive.end();
      save("files.zip", parts);
    }
    show(count === entries.length ? t("已请求下载","Download requested") :
      t(`已读取 ${count} 项，${entries.length-count} 项失败`,`${count} ready, ${entries.length-count} failed`),
      {tone: count === entries.length ? "success" : "error"});
  });
  const progress = busy && <div className="resource-row"><small role="status">{busy}</small>
    <button onClick={() => active.current?.abort()}>{t("取消","Cancel")}</button></div>;
  if (card.kind === "files") {
    const items=card.items.filter(file=>file.status!=="cleared");
    const cleared=card.items.filter(file=>file.status==="cleared");
    const access = items.map(item=>{
      const node = nodes.find(n=>n.node_id===item.node_id);
      return [item.id,item.preview_kind,node?.online,node?.owned];
    });
    return <>
    {cleared.length>0 && <div className="message-attachments">{cleared.map(file=>
      <ClearedFile key={file.id} name={file.name} mime={file.mime_type} zh={zh}/>)}</div>}
    {items.length>0 && <section className="message-resource file-resource" aria-busy={!!busy}>
      <FileList key={JSON.stringify([offline,access])} card={{...card,items}} client={client} zh={zh} localNodeId={localNodeId}
        nodes={nodes} offline={offline} busy={!!busy} issues={issues} download={download} reason={reason}
        cancel={()=>active.current?.abort()}/>
      {progress}
    </section>}</>;
  }
  const current = card.versions.find(v => v.version === version) ?? card.versions.at(-1)!;
  if(card.status==="cleared")return <ClearedFile name={current.name} mime={current.mime_type} zh={zh}/>;
  const spec = canvas?.client && canvasSpec(canvas.message);
  const canPreview = spec && spec.version === current.version;
  const html = current.mime_type === "text/html";
  const name = safeFilename(current.name);
  const source = t("查看源码","View source");
  const eye = t("预览","Preview");
  const saveLabel = t("下载","Download");
  const downloadButton = <button disabled={!!busy} aria-label={saveLabel+" "+name} title={saveLabel}
    onClick={()=>download([current])}><Download/></button>;
  const inspectButton = <button disabled={!!busy} aria-label={(html?source:eye)+" "+name} title={html?source:eye}
    onClick={()=>inspect(current)}>{html?<CodeXml/>:<Eye/>}</button>;
  const resume = () => { closeView(); setCollapsed(false); };
  const previewButton = <button disabled={!!busy} aria-label={eye+" "+name} title={eye} onClick={resume}><Eye/></button>;
  const fallback = <div className="artifact-actions">
    {html && !canPreview && <small>{t("无法安全预览","Safe preview unavailable.")}</small>}
    {canPreview && collapsed && previewButton}
    {inspectButton}{downloadButton}
  </div>;
  const versions = <label className="artifact-version">
        <select value={current.version} disabled={!!busy || card.versions.length === 1} aria-label={t("版本","Version")} onChange={event => {
          const chosen = card.versions[event.target.selectedIndex];
          setVersion(chosen.version);
          resume();
          if (chosen.version !== spec?.version && chosen.mime_type !== "text/html") void inspect(chosen);
        }}>{card.versions.map(v => <option key={v.version} value={v.version}>v{v.version}</option>)}</select>
        {card.versions.length > 1 && <ChevronDown aria-hidden/>}
      </label>;
  if (canPreview && spec.mode==="standalone" && canvas?.client) {
    const title = card.title && card.title !== current.name ? card.title : t("预览","Preview");
    const actions = <>
      {card.versions.length>1 && versions}
      {view ? previewButton : inspectButton}{downloadButton}
    </>;
    return <section className="inline-canvas" aria-busy={!!busy}>
      <CanvasResource spec={spec} client={canvas.client} owner={canvas.owner} session={canvas.session}
        zh={zh} title={title} actions={actions} source={view?.text}>
        <div className="preview-toolbar"><bdi>{title}</bdi>{actions}</div>
        {view ? <pre>{view.text}</pre> : <small role="status">{t("无法安全预览","Safe preview unavailable.")}</small>}
      </CanvasResource>
      {progress}
      {issues.has(current) && <small role="alert" className="resource-error">{issues.get(current)}</small>}
    </section>;
  }
  return <section className="message-resource artifact-resource" aria-busy={!!busy}>
    <div className="file-line">
      <FileText/>
      <div className="resource-meta">
        {card.title && card.title !== body && card.title !== current.name && <strong>{card.title}</strong>}
        <Filename name={name}/>
        <small>{formatStorage(current.size_bytes)}</small>
        {issues.has(current) && <small className="resource-error">{issues.get(current)}</small>}
      </div>
      {versions}
    </div>
    {progress}
    {view ? <div className={expanded ? "resource-preview" : "resource-preview resource-compact"}>
      {view.image
        ? <><div className="artifact-actions">{downloadButton}</div>
            <ImagePreview src={view.image} title={name} zh={zh} close={closeView}/></>
        : <PreviewSurface title={html?t("只读源码","Read-only source"):t("纯文本预览","Plain text preview")} zh={zh} close={closeView}
            actions={<>{canPreview && previewButton}{downloadButton}
              {!html && <button type="button" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>{expanded ? t("收起","Collapse") : t("展开","Expand")}</button>}
            </>}>
            <pre>{view.text || t("空文件","Empty file")}</pre>
          </PreviewSurface>}
    </div> : spec && canPreview && canvas?.client && !collapsed
      ? <CanvasResource spec={spec} client={canvas.client} owner={canvas.owner} session={canvas.session}
          zh={zh} close={()=>setCollapsed(true)} actions={<>{inspectButton}{downloadButton}</>}>
          <small role="status">{t("无法安全预览","Safe preview unavailable.")}</small>
          {fallback}
        </CanvasResource>
      : fallback}
  </section>;
}

type FilesCard = Extract<ResourceCard,{kind:"files"}>;
type RevealBridge = Required<Pick<NonNullable<typeof window.skiffDesktop>,"revealResourceFile">>;
function localBridge(file:ResourceFile, localNodeId?:string) {
  const bridge = window.skiffDesktop;
  if (bridge?.isDesktop && localNodeId?.trim() && file.node_id === localNodeId &&
      typeof bridge.revealResourceFile === "function") return bridge as RevealBridge;
}

function FileList({card,client,zh,localNodeId,nodes,offline,busy,issues,download,reason,cancel}:{
  card:FilesCard;client:ResourceClient;zh:boolean;localNodeId?:string;nodes:Node[];offline?:boolean;
  busy:boolean;issues:Map<ResourceEntry,string>;download:(entries:ResourceFile[])=>void;
  reason:(code:string)=>string;cancel:()=>void;
}) {
  const t = (cn:string,en:string)=>zh ? cn : en;
  const {show}=useToast();
  const [open,setOpen]=useState(card.items.length===1);
  const [fresh,setFresh]=useState<ResourceFile[]>();
  const [error,setError]=useState("");
  const [selected,select]=useState("");
  const [revealing,setRevealing]=useState(false);
  const trigger=useRef<HTMLButtonElement | null>(null);
  const mounted=useRef(false);
  const unavailable=offline || !client.current();
  const legacy=card.items.some(file=>file.preview_kind==null);
  const items=fresh ?? card.items;
  const devices=[...new Set(items.map(f=>f.device_name))];
  const down=(file:ResourceFile)=>unavailable || nodes.some(n=>n.node_id===file.node_id && !n.online);
  useLayoutEffect(()=>{
    mounted.current=true;
    return ()=>{mounted.current=false;cancel();};
  },[]);
  useLayoutEffect(()=>{
    if(!selected)return;
    const dismiss=()=>select("");
    window.dispatchEvent(new Event("skiff:file-preview"));
    window.addEventListener("skiff:file-preview",dismiss);
    return ()=>window.removeEventListener("skiff:file-preview",dismiss);
  },[selected]);
  useLayoutEffect(()=>{
    if (!open || !legacy || fresh || unavailable) return;
    const controller=new AbortController();
    const valid=()=>!controller.signal.aborted && client.current();
    setError("");
    void client.files(card.id,card.rev,controller.signal).then(next=>{
      if(!valid())return;
      // A refresh may authorize a legacy entry, never substitute another file or a new source.
      setFresh(card.items.map(file=>{
        if(file.preview_kind!=null)return file;
        const updated=next.items.find(row=>row.id===file.id && row.node_id===file.node_id &&
          row.name===file.name && row.size_bytes===file.size_bytes);
        return updated ? {...file,preview_kind:updated.preview_kind} : file;
      }));
    }).catch(e=>{if(valid())setError(e.message || "INTERRUPTED");});
    return ()=>controller.abort();
  },[open,legacy,unavailable,card.id,card.rev]);
  async function reveal(bridge:RevealBridge,file:ResourceFile) {
    if (!client.current() || revealing) return;
    setRevealing(true);
    try { await bridge.revealResourceFile(card.id,file.id,file.node_id); }
    catch (e) {
      if (!mounted.current || !client.current()) return;
      const code=(e as Error).message;
      if (["ACCESS_REVOKED","NODE_OFFLINE","FILE_CHANGED","NOT_FOUND"].includes(code)) select("");
      show(code==="NOT_LOCAL" ? t("文件不在本机","File is not on this device") :
        code==="NOT_FOUND" ? t("文件已移动或删除","File moved or deleted") :
        code==="INTERRUPTED" ? t("打开文件夹时中断","Opening the folder was interrupted") : reason(code),{tone:"error"});
    } finally { if(mounted.current) setRevealing(false); }
  }
  const preview=t("预览","Preview");
  return <>
    {card.items.length>1 && <button className="resource-summary" aria-expanded={open} onClick={()=>{
      if(open){cancel();select("");}
      setOpen(!open);
    }}>
      <Files size={19}/><span className="resource-meta">{t(items.length+" 个文件",items.length+" files")}
        <small>{devices.length>2 ? t(devices.length+" 台设备",devices.length+" devices") : devices.join(" · ")}
          {items.some(down) && " · "+reason("NODE_OFFLINE")}</small>
      </span><ChevronDown size={16}/>
    </button>}
    {open && items.map(file=>{
      const bridge=localBridge(file,localNodeId);
      const label=bridge ? t("在文件夹中打开","Show in folder") : t("下载","Download");
      const kind=previewKind(file);
      const name=safeFilename(file.name);
      const Icon=kind==="image" ? FileImage : kind==="video" ? FileVideo : kind ? FileText : File;
      const disabled=busy || revealing || down(file);
      return <div className="file-entry" key={file.id}>
        <div className="file-line">
          <Icon size={21}/>
          <div className="resource-meta"><Filename name={name}/>
            <small>{formatStorage(file.size_bytes)} · {file.device_name}{down(file) && " · "+reason("NODE_OFFLINE")}</small>
            {issues.has(file) && <small className="resource-error">{issues.get(file)}</small>}
          </div>
          <div className="file-actions">
            {kind && <button disabled={disabled} aria-label={preview+" "+name} title={preview} aria-expanded={selected===file.id}
              onClick={event=>{trigger.current=event.currentTarget;select(selected===file.id?"":file.id);}}><Eye size={17}/></button>}
            <button disabled={disabled} aria-label={label+" "+name} title={label}
              onClick={()=>{if(bridge)void reveal(bridge,file);else {select("");download([file]);}}}>
              {bridge ? <><FolderOpen size={16}/>{label}</> : <Download size={17}/>}
            </button>
          </div>
        </div>
        {selected===file.id && !down(file) && kind && <FilePreview id={card.id} file={file} title={name} client={client}
          local={!!bridge} zh={zh} reason={reason} close={()=>{select("");trigger.current?.focus({preventScroll:true});}}/>}
      </div>;
    })}
    {open && !unavailable && legacy && !fresh && !error && <small role="status">{t("读取中…","Loading…")}</small>}
    {open && error && <small role="alert" className="resource-error">{reason(error)}</small>}
    {open && items.length>1 && !items.some(f=>localBridge(f,localNodeId)) &&
      <button className="secondary" disabled={busy || unavailable} onClick={()=>{select("");download(items);}}>{t("全部下载","Download all")}</button>}
  </>;
}
