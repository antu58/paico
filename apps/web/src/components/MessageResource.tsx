import { useLayoutEffect, useRef, useState } from "react";
import { ArrowRightLeft, ChevronDown, CodeXml, Download, Eye, FileText, Files, X } from "lucide-react";
import { formatStorage } from "../api/cloudStorage";
import type { Node } from "../api/models";
import type { ResourceCard, ResourceFile, TransferStatus } from "../api/messageResources";
import { actions, previewLimit, type Action, type ResourceClient, type ResourceEntry } from "../api/resourceRequests";
import { Modal } from "./overlays";
import { useToast } from "./Toast";
import "./MessageResource.css";

const errors = new Map([
  ["NODE_OFFLINE", ["设备离线", "Device offline"]],
  ["FILE_CHANGED", ["文件已改动", "File changed"]],
  ["BUSY", ["设备忙，请稍后重试", "Device busy. Try again later."]],
  ["CLOUD_STORAGE_QUOTA_EXCEEDED", ["个人云空间不足", "Not enough personal cloud storage"]],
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

function Filename({name}: {name: string}) {
  const dot = name.lastIndexOf(".");
  const split = dot > 0 && name.length - dot <= 12 ? dot : name.length;
  return <bdi className="resource-name" title={name}><span>{name.slice(0, split)}</span>{name.slice(split)}</bdi>;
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

export function MessageResource({card, body, client, update, zh, nodes}: {
  card: ResourceCard; body: string; client: ResourceClient; update: (next: ResourceCard) => void; zh: boolean; nodes: Node[];
}) {
  const {show} = useToast();
  const [open, setOpen] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [version, setVersion] = useState<number>();
  const [view, setView] = useState<Preview>();
  const [expanded, setExpanded] = useState(false);
  const [issues, setIssues] = useState(new Map<ResourceEntry, string>());
  const [busy, setBusy] = useState("");
  const active = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => active.current?.abort(), []);

  const t = (cn: string, en: string) => zh ? cn : en;
  const reason = (code: string) => errors.get(code)?.[zh ? 0 : 1] ?? t("操作失败，请重试", "Failed. Try again.");
  const offline = (file: ResourceFile) => nodes.some(n => n.node_id === file.node_id && !n.online);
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

  const files = card.kind === "files" ? card.items : [];
  const current = card.kind === "artifact" ? card.versions.find(v => v.version === version) ?? card.versions.at(-1)! : undefined;
  const single = files.length === 1;
  const devices = [...new Set(files.map(f => f.device_name))];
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
  const entry = (file: ResourceEntry) => <div className="resource-row" key={"id" in file ? file.id : file.version}>
    <div className="resource-meta">{!single && <Filename name={safeFilename(file.name)}/>}
      <small>{"id" in file && !single && <>{file.device_name} · {offline(file) && reason("NODE_OFFLINE") + " · "}</>}{formatStorage(file.size_bytes)}</small>
      {issues.has(file) && <small className="resource-error">{issues.get(file)}</small>}
    </div>
    <button disabled={!!busy} aria-label={t("预览 ","Preview ") + file.name} title={t("预览","Preview")} onClick={() => inspect(file)}><Eye size={17}/></button>
    <button disabled={!!busy} aria-label={t("下载 ","Download ") + file.name} title={t("下载","Download")} onClick={() => download([file])}><Download size={17}/></button>
  </div>;
  const Icon = single ? FileText : Files;
  return <section className="message-resource" aria-busy={!!busy}>
    {card.kind === "files" ? <>
      <button className="resource-summary" aria-expanded={open} onClick={() => {
        if (open) { active.current?.abort(); closeView(); }
        setOpen(!open);
      }}>
        <Icon size={17}/><span className="resource-meta">
          {single ? <Filename name={safeFilename(files[0].name)}/> : t(`${files.length} 个文件`,`${files.length} files`)}
          <small>{devices.length > 2 ? t(devices.length + " 台设备", devices.length + " devices") : devices.join(" · ")}
            {files.some(offline) && " · " + reason("NODE_OFFLINE")}</small>
        </span><ChevronDown size={16}/>
      </button>
      {open && files.map(entry)}
      {open && !single && <button className="secondary" disabled={!!busy} onClick={() => download(files)}>{t("全部下载","Download all")}</button>}
    </> : <>
      <div className="resource-row"><CodeXml size={17}/><strong>{card.title && card.title !== body ? card.title : t("作品","Artifact")}</strong>
        <select value={current!.version} disabled={!!busy || card.versions.length === 1} aria-label={t("版本","Version")} onChange={event => {
          const chosen = card.versions[event.target.selectedIndex];
          setVersion(chosen.version);
          void inspect(chosen);
        }}>{card.versions.map(v => <option key={v.version} value={v.version}>v{v.version}</option>)}</select>
      </div>{entry(current!)}
    </>}
    {busy && <div className="resource-row"><small role="status">{busy}</small>
      <button onClick={() => active.current?.abort()}>{t("取消","Cancel")}</button></div>}
    {view && <div className="resource-preview">
      <div className="resource-row"><small>{view.image ? t("图片","Image") : t("纯文本预览","Plain text preview")}{files.length > 1 && " · " + safeFilename(view.file.name)}</small>
        <button aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>{expanded ? t("收起","Collapse") : t("展开","Expand")}</button>
        <button aria-label={t("关闭预览","Close preview")} onClick={closeView}><X size={16}/></button></div>
      <div className={expanded ? "resource-full" : "resource-compact"} tabIndex={0}>
        {view.image ? <img src={view.image} alt={view.file.name}/> : <pre>{view.text || t("空文件","Empty file")}</pre>}
      </div>
    </div>}
  </section>;
}
