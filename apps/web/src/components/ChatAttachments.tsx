import { useEffect, useState, type ReactNode } from "react";
import { Download, FileCode2, FileText, Image as ImageIcon, RefreshCw, LoaderCircle, X } from "lucide-react";
import type { Attachment, SkiffApi } from "../api/models";
import type { AttachmentDraft } from "../api/attachmentDrafts";
import { formatStorage } from "../api/storage";
import { imageMimeTypes } from "../api/attachments";
import { DialogSurface } from "./overlays";
import { Filename, ImagePreview } from "./PreviewSurface";

type ContentApi = Pick<SkiffApi,"attachmentContent">;

export function useAttachmentImage(api: ContentApi, attachment?: Attachment, file?: File) {
  const [image,setImage]=useState<{url:string;key:string|File}|undefined>();
  const [failed,setFailed]=useState(false);
  const [attempt,setAttempt]=useState(0);
  const key=attachment?.id||file;
  useEffect(()=>{
    setImage(undefined);setFailed(false);
    const controller=new AbortController();
    let objectUrl: string | undefined;
    const setBlob=(blob:Blob)=>{
      if(controller.signal.aborted||!key)return;
      objectUrl=URL.createObjectURL(blob);
      setImage({url:objectUrl,key});
    };
    if(attachment?.kind==="image") {
      void api.attachmentContent(attachment.id,controller.signal).then(setBlob).catch(()=>{
        if(!controller.signal.aborted)setFailed(true);
      });
    } else if(file&&imageMimeTypes.has(file.type))setBlob(file);
    return ()=>{controller.abort();if(objectUrl)URL.revokeObjectURL(objectUrl);};
  },[api,attachment?.id,file,attempt]);
  return { url: !failed&&image?.key===key?image?.url:undefined, failed, markFailed:()=>setFailed(true), retry:()=>setAttempt(a=>a+1) };
}

export function AttachmentImage({attachment,file,api,compact=false}:{attachment?:Attachment;file?:File;api:ContentApi;compact?:boolean}) {
  const {url,failed,markFailed,retry}=useAttachmentImage(api,attachment,file);
  const [open,setOpen]=useState(false);
  const name=attachment?.filename||file?.name||"图片";
  return <>
    <button type="button" className={"attachment-image"+(compact?" compact":"")} aria-label={failed?`重试图片 ${name}`:`预览图片 ${name}`} title={failed?"图片加载失败，点击重试":name} disabled={!url&&!failed} onClick={()=>failed?retry():setOpen(true)}>
      {url?<img src={url} alt={name} onError={markFailed}/>:<span className="attachment-placeholder">{failed?<><RefreshCw size={16}/><small>加载失败 · 重试</small></>:<LoaderCircle className="attachment-spinner" size={17}/>}</span>}
    </button>
    {url && <ImagePreview key={url} src={url} title={name} zh={document.documentElement.lang!=="en"} thumbnailOpen={open} close={()=>setOpen(false)}/>}
  </>;
}

export function AttachmentFile({attachment,api,onError}:{attachment:Attachment;api:ContentApi;onError:(message:string)=>void}) {
  const [loading,setLoading]=useState(false);
  async function download() {
    if(loading)return;
    setLoading(true);
    try {
      const data=await api.attachmentContent(attachment.id);
      const url=URL.createObjectURL(data);
      const link=document.createElement("a");
      link.href=url;
      // Always download arbitrary files; do not navigate to an executable HTML/SVG blob.
      link.download=attachment.filename;
      document.body.append(link);link.click();link.remove();
      setTimeout(()=>URL.revokeObjectURL(url),1000);
    } catch (error) {onError(error instanceof Error?error.message:String(error));}
    finally {setLoading(false);}
  }
  return <button className="attachment-file" type="button" disabled={loading} onClick={()=>void download()} aria-label={`下载文件 ${attachment.filename}`} title={attachment.filename}>
    <FileText size={19}/><span className="attachment-file-details"><strong><Filename name={attachment.filename}/></strong><small>{formatStorage(attachment.size_bytes)}</small></span>{loading?<LoaderCircle className="attachment-spinner" size={15}/>:<Download size={15}/>}
  </button>;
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
  return <div className="message-attachments">{attachments.map(attachment=>attachment.cleared
    ? <ClearedFile key={attachment.id} name={attachment.filename} mime={attachment.mime_type} zh={zh}/>
    : attachment.kind==="image"
    ? <AttachmentImage key={attachment.id} attachment={attachment} api={api}/>
    : <AttachmentFile key={attachment.id} attachment={attachment} api={api} onError={onError}/>)}</div>;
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
