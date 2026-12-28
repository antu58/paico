import { devicePreviews } from "../api/attachmentDrafts";
import { Filename } from "./PreviewSurface";
import { ClearedFile, TextDraftIcon } from "./ChatAttachments";
import { File, Folder, FolderOpen, X } from "lucide-react";
import { formatStorage } from "../api/storage";
import type { LocalFileRef } from "../api/models";
import type { LocalFileDraft } from "../api/chatDrafts";

type Lang = "zh" | "en";

function sizeLabel(file: LocalFileRef, lang: Lang) {
  return file.is_directory ? (lang === "zh" ? "文件夹" : "Folder") : formatStorage(file.size_bytes);
}

function deviceName(file:LocalFileRef,lang:Lang){
  return file.device_name || (lang==="zh"?"设备":"Device");
}

function shortPath(path: string) {
  const windows = /^[a-z]:[\\/]/i.test(path);
  const separator = windows ? "\\" : "/";
  const root = windows ? path.slice(0, 2) + separator : separator;
  const parents = path.slice(root.length).split(windows ? /[\\/]/ : "/").filter(Boolean).slice(0, -1);
  return (parents.length > 2 ? "…" + separator : root) + parents.slice(-2).join(separator);
}

export function DraftLocalFiles({draft, lang, disabled, localNodeId}: {draft: LocalFileDraft; lang: Lang; disabled: boolean; localNodeId?: string}) {
  const zh=lang==="zh";
  return <>{draft.files.map(file=>{
    const Icon=file.is_directory?Folder:File;
    const local=localNodeId&&file.node_id===localNodeId;
    const remove=local?(zh?"移除本机文件":"Remove local file"):(zh?"移除文件":"Remove file");
    return <div className="draft-attachment draft-local-file" key={file.node_id+":"+file.path} title={file.path}>
      {devicePreviews.has(file)?<TextDraftIcon file={devicePreviews.get(file)} name={file.name} zh={zh}/>:<span className="draft-file-icon"><Icon size={17} aria-hidden="true"/></span>}
      <span className="attachment-file-details">
        <strong><Filename name={file.name}/></strong>
        <small>{sizeLabel(file,lang)}{local&&<span className="local-file-badge">{zh?"本机":"Local"}</span>}
          <bdi className="local-file-device" title={deviceName(file,lang)}>{deviceName(file,lang)}</bdi></small>
      </span>
      <button type="button" className="icon-button draft-attachment-remove" title={remove} aria-label={`${remove} ${file.name}`} disabled={disabled} onClick={()=>draft.remove(file.path,file.node_id)}><X size={15}/></button>
    </div>;
  })}</>;
}

export function MessageLocalFiles({files, lang, localNodeId, onError}: {files?: LocalFileRef[]; lang: Lang; localNodeId?: string; onError: (message: string) => void}) {
  if (!files?.length) return null;
  const zh=lang==="zh";
  const bridge=window.skiffDesktop;
  return <div className="message-attachments message-local-files">{files.map((file,index)=>{
    if(file.cleared)return <ClearedFile key={index} name={file.name} zh={zh}/>;
    const Icon=file.is_directory?Folder:File;
    const reveal=bridge?.isDesktop && file.node_id && file.node_id===localNodeId ? bridge.revealLocalFile : undefined;
    const details=<>
      <Icon size={18} aria-hidden="true"/>
      <span className="attachment-file-details">
        <strong><Filename name={file.name}/></strong>
        {file.node_id!=="cloud"&&<small className="local-file-path" dir="ltr" title={file.path}>{shortPath(file.path)}</small>}
        <small>{sizeLabel(file,lang)}{file.device_name&&<><span aria-hidden="true">·</span><bdi className="local-file-device" title={deviceName(file,lang)}>{deviceName(file,lang)}</bdi></>}</small>
      </span>
    </>;
    const key=file.node_id+":"+file.path;
    const className="attachment-file local-file-card";
    if (!reveal) return <div className={className} key={key} title={file.path}>{details}</div>;
    const label=zh?"定位本机文件":"Reveal local file";
    return <button type="button" className={className} key={key} aria-label={`${label} ${file.name}`} title={label} onClick={async()=>{
      try {await reveal(file.path,file.node_id!);}
      catch {onError(zh?"找不到此文件或文件夹。":"This file or folder couldn’t be found.");}
    }}>{details}<FolderOpen size={14} aria-hidden="true"/></button>;
  })}</div>;
}
