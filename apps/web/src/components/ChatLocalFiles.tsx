import { File, Folder, FolderOpen, X } from "lucide-react";
import { formatStorage } from "../api/cloudStorage";
import type { LocalFileRef } from "../api/models";
import type { LocalFileDraft } from "../api/chatDrafts";

type Lang = "zh" | "en";

function sizeLabel(file: LocalFileRef, lang: Lang) {
  return file.is_directory ? (lang === "zh" ? "文件夹" : "Folder") : formatStorage(file.size_bytes);
}

function shortPath(path: string) {
  const windows = /^[a-z]:[\\/]/i.test(path);
  const separator = windows ? "\\" : "/";
  const root = windows ? path.slice(0, 2) + separator : separator;
  const parents = path.slice(root.length).split(windows ? /[\\/]/ : "/").filter(Boolean).slice(0, -1);
  return (parents.length > 2 ? "…" + separator : root) + parents.slice(-2).join(separator);
}

export function DraftLocalFiles({draft, lang, disabled}: {draft: LocalFileDraft; lang: Lang; disabled: boolean}) {
  const zh=lang==="zh";
  return <>{draft.files.map(file=>{
    const Icon=file.is_directory?Folder:File;
    const remove=zh?"移除本机文件":"Remove local file";
    return <div className="draft-attachment draft-local-file" key={file.path}>
      <span className="draft-file-icon"><Icon size={17} aria-hidden="true"/></span>
      <span className="attachment-file-details">
        <strong title={file.name}><bdi>{file.name}</bdi></strong>
        <small>{sizeLabel(file,lang)}<span className="local-file-badge">{zh?"本机":"Local"}</span></small>
      </span>
      <button type="button" className="icon-button draft-attachment-remove" title={remove} aria-label={`${remove} ${file.name}`} disabled={disabled} onClick={()=>draft.remove(file.path)}><X size={15}/></button>
    </div>;
  })}</>;
}

export function MessageLocalFiles({files, lang, localNodeId, onError}: {files?: LocalFileRef[]; lang: Lang; localNodeId?: string; onError: (message: string) => void}) {
  if (!files?.length) return null;
  const zh=lang==="zh";
  const bridge=window.skiffDesktop;
  return <div className="message-attachments message-local-files">{files.map(file=>{
    const Icon=file.is_directory?Folder:File;
    const reveal=bridge?.isDesktop && file.node_id && file.node_id===localNodeId ? bridge.revealLocalFile : undefined;
    const details=<>
      <Icon size={18} aria-hidden="true"/>
      <span className="attachment-file-details">
        <strong title={file.name}><bdi>{file.name}</bdi></strong>
        <small className="local-file-path" dir="ltr" title={file.path}>{shortPath(file.path)}</small>
        <small>{sizeLabel(file,lang)}{file.device_name&&<><span aria-hidden="true">·</span><bdi className="local-file-device" title={file.device_name}>{file.device_name}</bdi></>}</small>
      </span>
    </>;
    const key=file.path;
    const className="attachment-file local-file-card";
    if (!reveal) return <div className={className} key={key}>{details}</div>;
    const label=zh?"定位本机文件":"Reveal local file";
    return <button type="button" className={className} key={key} aria-label={`${label} ${file.name}`} title={label} onClick={async()=>{
      try {await reveal(file.path,file.node_id!);}
      catch {onError(zh?"找不到此文件或文件夹。":"This file or folder couldn’t be found.");}
    }}>{details}<FolderOpen size={14} aria-hidden="true"/></button>;
  })}</div>;
}
