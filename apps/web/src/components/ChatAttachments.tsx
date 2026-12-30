import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { FileCode2, FileText, Image as ImageIcon, RefreshCw, LoaderCircle, X } from "lucide-react";
import type { Attachment, SkiffApi } from "../api/models";
import type { AttachmentDraft } from "../api/attachmentDrafts";
import { formatStorage } from "../api/storage";
import { imageMimeTypes, maxMessageImageBytes } from "../api/attachments";
import { DialogSurface } from "./overlays";
import {inlineImageLimit, mediaCache, useMediaValue, type MediaScope} from "../api/mediaCache";
import { ResourceVideo } from "./ResourceVideo";
import { DownloadMenu, Filename, ImagePreview, TextPreview, PreviewSurface } from "./PreviewSurface";
import { PdfPreview } from "./FilePreview";

type ContentApi = Pick<SkiffApi,"attachmentContent">;
export const ChatImageApi = createContext<{owner:string;api:ContentApi} | null>(null);

type MessageScope=MediaScope & {attachments?:Attachment[]};
export const MessageMedia=createContext<MessageScope|undefined>(undefined);

function download(url:string,name:string){
  const link=document.createElement("a");
  link.href=url;link.download=name;link.click();
}

export function ReloadPicture({zh,error}:{zh:boolean;error:string}){
  if(error==="loading")return <span className="reload-picture" role="status">
    <LoaderCircle className="attachment-spinner" size={17}/>{zh?"正在加载…":"Loading…"}</span>;
  const offline=error==="NODE_OFFLINE",missing=error==="NOT_FOUND"||error==="FILE_CHANGED";
  return <span className="reload-picture" role="status"><ImageIcon size={23} strokeWidth={1.5}/>
    {offline?(zh?"来源电脑离线，稍后再试":"Source computer offline. Try later."):missing?(zh?"找不到原图":"Original unavailable"):
      error==="manual"?(zh?"点击重新加载":"Tap to reload"):null}
    {error!=="manual" && !missing && <small>{zh?"重试":"Retry"}</small>}
  </span>;
}

type PhotoProps={attachment?:Pick<Attachment,"id"|"filename"> & {size_bytes?:number};file?:File;api:ContentApi;compact?:boolean};
export function AttachmentImage(props:PhotoProps) {
  const scope=useContext(MessageMedia);
  const owner=useContext(ChatImageApi)?.owner;
  const epoch=useMediaValue("revision");
  if(scope && scope.owner!==owner)return null;
  return <Photo key={scope?epoch+":"+(props.attachment?.id??""):"draft"} {...props} scope={scope}/>;
}

function Photo({attachment,file,api,compact,scope}:PhotoProps & {scope?:MessageScope}){
  const [url,setURL]=useState<string>();
  const [error,fail]=useState("");
  const [attempt,request]=useState(0);
  const [open,setOpen]=useState(false);
  const target=useRef<HTMLButtonElement>(null);
  const id=attachment?.id,name=attachment?.filename||file?.name||"图片";
  const zh=document.documentElement.lang!=="en";
  const [detected,setDetected]=useState<number>();
  const size=detected??attachment?.size_bytes??scope?.attachments?.find(a=>a.id===id)?.size_bytes??0;
  const large=!file && size>inlineImageLimit,visible=!large||open;
  useEffect(()=>{
    if(!visible)return;
    const controller=new AbortController();
    const {signal}=controller;
    async function load(){
      fail("");
      try{
        const read=async()=>{
          if(size>maxMessageImageBytes)throw Error("TOO_LARGE");
          if(!large){
            const image=await api.attachmentContent(id!,signal,"inline");
            signal.throwIfAborted();
            if(!imageMimeTypes.has(image.type))throw Error("UNSUPPORTED");
            return image;
          }
          const parts:Blob[]=[];
          for(let start=0;start<size;start+=1024**2){
            const end=Math.min(start+1024**2,size)-1;
            const part=await api.attachmentContent(id!,signal,{start,end,size});
            signal.throwIfAborted();
            if(part.size!==end-start+1||!imageMimeTypes.has(part.type))throw Error("UNSUPPORTED");
            parts.push(part);
          }
          return new Blob(parts,{type:parts[0].type});
        };
        const blob=file??(mediaCache&&scope?await mediaCache.load(scope,"a/"+id,read,large||attempt>0):await read());
        if(signal.aborted)return;
        if(!blob){fail("manual");return;}
        if(!imageMimeTypes.has(blob.type))throw Error("UNSUPPORTED");
        setURL(URL.createObjectURL(blob));
      } catch(e){
        if(signal.aborted)return;
        const error=e as Error & {size?:number};
        if(error.message==="TOO_LARGE" && error.size)setDetected(error.size);
        else fail(error.message||"INTERRUPTED");
        setOpen(false);
      }
    }
    let observer:IntersectionObserver|undefined;
    if(!large && id && scope && !attempt && typeof IntersectionObserver!=="undefined"){
      observer=new IntersectionObserver(rows=>{
        if(rows.some(row=>row.isIntersecting)){observer?.disconnect();void load();}
      });
      observer.observe(target.current!);
    }else if(id||file)void load();
    return ()=>{observer?.disconnect();controller.abort();};
  },[api,id,file,attempt,visible,size]);
  useEffect(()=>()=>{if(url)URL.revokeObjectURL(url);},[url]);
  const label=error==="manual"?(zh?"点击重新加载 ":"Reload image "):error?(zh?"重试图片 ":"Retry image "):(zh?"预览图片 ":"Preview image ");
  return <>
    <button ref={target} type="button" className={"attachment-image"+(compact?" compact":"")} aria-label={label+name}
      title={name} disabled={!large&&!url&&!error} onClick={event=>{
        event.preventDefault();
        if(error&&!large)request(n=>n+1);else setOpen(true);
      }}>
      {error?<ReloadPicture zh={zh} error={error}/>:large?
        <span className="reload-picture"><ImageIcon size={23}/>{zh?"点击查看大图":"Open large image"}</span>:url?<img src={url} alt={name} onError={()=>{
        setURL(undefined);
        if(scope && id)mediaCache?.discard(scope,"a/"+id);
        fail("UNSUPPORTED");
      }}/>:
        attempt?<ReloadPicture zh={zh} error="loading"/>:<span className="attachment-placeholder"><LoaderCircle className="attachment-spinner" size={17}/></span>}
    </button>
    {(url||large&&open) && !error && <ImagePreview src={url} title={name} zh={zh} thumbnailOpen={open}
      close={()=>{setOpen(false);if(large)setURL(undefined);}}
      actions={url && <DownloadMenu zh={zh} onDownload={()=>download(url,name)}/>}/>}

  </>;
}

export function AttachmentFile({attachment,api,onError,zh=true}:{attachment:Attachment;api:ContentApi;onError:(message:string)=>void;zh?:boolean}) {
  const [open,setOpen]=useState(false);
  const [text,setText]=useState<string>();
  const [downloading,busy]=useState(false);
  const job=useRef<AbortController|undefined>(undefined);
  const {filename:name,size_bytes:size,id}=attachment;
  const pdf=/\.pdf$/i.test(name),video=/\.(mp4|mov|webm)$/i.test(name);
  const readable=attachment.mime_type.startsWith("text/") || /\.(txt|md|html?|json|csv|log)$/i.test(name);
  const scope=useContext(MessageMedia);
  const read=async(start:number,end:number,signal:AbortSignal)=>{
    const blob=await api.attachmentContent(id,signal,{start,end,size});
    return {bytes:new Uint8Array(await blob.arrayBuffer()),type:blob.type};
  };
  useEffect(()=>{
    if(!open)return;
    const controller=new AbortController();
    const {signal}=controller;
    if(!pdf&&!video&&readable){
      const get=async()=>{
        const range=size>1024*1024?{start:0,end:1024*1024-1,size}:undefined;
        const load=async()=>{
          const b=await api.attachmentContent(id,signal,range);
          return !range && /\.html?$/i.test(name)?b.slice(0,b.size,"text/html"):b;
        };
        const blob=mediaCache && scope && !range && /\.html?$/i.test(name)
          ?await mediaCache.load(scope,"a/"+id,load,true):await load();
        const value=await blob?.text();
        if(!signal.aborted)setText(value?.includes("\0")?"":value);
      };
      void get().catch(error=>{if(!signal.aborted){setOpen(false);onError(String(error));}});
    }
    return ()=>{controller.abort();job.current?.abort();};
  },[open,id]);
  const close=()=>{setOpen(false);setText(undefined);};
  const fail=()=>{close();onError(zh?"无法预览文件":"Preview unavailable");};
  async function save(){
    if(job.current)return;
    const controller=new AbortController();
    job.current=controller;busy(true);
    try{
      const blob=await api.attachmentContent(id,controller.signal);
      if(controller.signal.aborted)return;
      const url=URL.createObjectURL(blob);
      download(url,name);setTimeout(()=>URL.revokeObjectURL(url),1000);
    }catch{if(!controller.signal.aborted)onError(zh?"下载失败":"Download failed");}
    finally{job.current=undefined;busy(false);}
  }
  const props={title:name,filename:true,zh,close,actions:<DownloadMenu zh={zh} busy={downloading} onDownload={()=>void save()}/>};
  return <>
    <button type="button" className="attachment-file file-link" onClick={()=>setOpen(true)} aria-label={(zh?"预览文件 ":"Preview file ")+name}>
      <FileText size={17}/><Filename name={name}/><small>{formatStorage(size)}</small>
    </button>
    {open && (pdf?<PdfPreview {...props} size={size} read={read} fail={fail}/>
      :video?<PreviewSurface {...props}><ResourceVideo size={size} read={read} fail={fail} zh={zh}/></PreviewSurface>
      :text!==undefined?<TextPreview {...props} text={text} truncated={size>1024*1024}/>
      :<PreviewSurface {...props}>{readable?(zh?"读取中…":"Loading…"):(zh?"下载后查看此文件":"Download to view this file")}</PreviewSurface>)}
  </>;
}

export function ClearedFile({name,mime,zh}:{name:string;mime?:string;zh:boolean}) {
  const Icon=mime?.startsWith("image/")||/\.(png|jpe?g|webp|gif|heic|avif)$/i.test(name) ? ImageIcon :
    /\.(html?|js|ts|sh|py|css|sql|json)$/i.test(name) ? FileCode2 : FileText;
  return <div className="attachment-file cleared-file">
    <span className="cleared-file-icon"><Icon size={19} strokeWidth={1.6} aria-hidden/></span>
    <span className="attachment-file-details">
      <strong><Filename name={name}/></strong>
      <small>{zh?"文件已清理":"File cleared"}</small>
    </span>
  </div>;
}

export function MessageAttachments({attachments,api,onError,zh=true}:{attachments?:Attachment[];zh?:boolean;api:ContentApi;onError:(message:string)=>void}) {
  if (!attachments?.length) return null;
  const photos=attachments.filter(a=>!a.cleared&&a.kind==="image");
  return <div className="message-attachments">
    {!!photos.length&&<div className="message-photos">{photos.map(a=>
      <AttachmentImage key={a.id} attachment={a} api={api}/>)}</div>}
    {attachments.filter(a=>a.cleared||a.kind!=="image").map(attachment=>attachment.cleared
    ? <ClearedFile key={attachment.id} name={attachment.filename} mime={attachment.mime_type} zh={zh}/>
    : <AttachmentFile zh={zh} key={attachment.id} attachment={attachment} api={api} onError={onError}/>)}</div>;
}

export function TextDraftIcon({name,zh,file,api,id}:{name:string;zh:boolean;file?:File;api?:ContentApi;id?:string}) {
  const [open,setOpen]=useState(false);
  const [text,setText]=useState<string>();
  useEffect(()=>{
    if(!open)return;
    const controller=new AbortController();
    const read=async()=>{
      const blob=file??await api!.attachmentContent(id!,controller.signal);
      const value=await blob.text();
      if(!controller.signal.aborted)setText(value);
    };
    void read().catch(()=>{if(!controller.signal.aborted)setText(zh?"读取失败，请关闭后重试。":"Could not read file. Close and retry.");});
    return ()=>controller.abort();
  },[open,file,api,id,zh]);
  const close=()=>{setOpen(false);setText(undefined);};
  return <>
    <button type="button" className="draft-file-icon" aria-label={(zh?"预览 ":"Preview ")+name} onClick={()=>setOpen(true)}><FileText size={20}/></button>
    {open&&<DialogSurface className="paste-preview" label={name} close={close}>
      <div className="preview-toolbar"><Filename name={name}/><button type="button" aria-label={zh?"关闭预览":"Close preview"} onClick={close}><X size={16}/></button></div>
      <pre dir="auto">{text??(zh?"读取中…":"Loading…")}</pre>
    </DialogSurface>}
  </>;
}

export function DraftAttachments({drafts,api,disabled,remove,lang="zh",children}:{drafts:AttachmentDraft[];api:ContentApi;disabled?:boolean;remove:(draft:AttachmentDraft)=>void;lang?:"zh"|"en";children?:ReactNode}) {
  const zh=lang==="zh";
  if (!drafts.length&&!children) return null;
  return <div className="draft-attachments" aria-label={zh?"待发送附件":"Attachments to send"}>{drafts.map(draft=>{
    const image=!draft.attachment?.deleting&&(draft.attachment?.kind==="image"||(!draft.attachment&&draft.file&&imageMimeTypes.has(draft.file.type)));
    const pending=(!draft.attachment&&!draft.retry)||draft.removing;
    return <div className={image?"draft-attachment draft-image":"draft-attachment"} key={draft.key}>
      {image?<AttachmentImage attachment={draft.attachment} file={draft.file} api={api} compact/>:draft.filename.endsWith(".txt")&&(draft.file||draft.attachment)?
        <TextDraftIcon file={draft.file} api={api} id={draft.attachment?.id} name={draft.filename} zh={zh}/>:<span className="draft-file-icon"><FileText size={20}/></span>}
      {!image&&<span className="attachment-file-details"><strong><Filename name={draft.filename}/></strong><small>{pending&&<LoaderCircle className="attachment-spinner" size={12} aria-label={draft.removing?(zh?"正在取消":"Canceling"):(zh?"正在上传":"Uploading")}/>} {draft.retry&&(zh?"失败 · ":"Failed · ")}{draft.attachment?.deleting?(zh?"等待删除":"Pending removal"):formatStorage(draft.size_bytes)}</small></span>}
      {draft.retry&&<button type="button" className="icon-button" disabled={disabled} aria-label={(zh?"重试上传 ":"Retry upload ")+draft.filename} onClick={()=>void draft.retry?.()}><RefreshCw size={16}/></button>}
      <button type="button" className="icon-button draft-attachment-remove" title={zh?"移除附件":"Remove attachment"} aria-label={`${zh?"移除附件":"Remove attachment"} ${draft.filename}`} disabled={disabled||draft.removing} onClick={()=>remove(draft)}><X size={15}/></button>
    </div>;
  })}{children}</div>;
}
