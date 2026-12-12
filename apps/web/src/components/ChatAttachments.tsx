import { useEffect, useState, type ReactNode } from "react";
import { Download, FileText, RefreshCw, LoaderCircle, X } from "lucide-react";
import type { Attachment, SkiffApi } from "../api/models";
import type { AttachmentDraft } from "../api/attachmentDrafts";
import { formatStorage } from "../api/cloudStorage";
import { imageMimeTypes } from "../api/attachments";
import { Modal } from "./overlays";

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
    {open&&url&&<Modal className="attachment-preview-modal" title={name} close={()=>setOpen(false)}><img className="attachment-full-image" src={url} alt={name}/></Modal>}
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
    <FileText size={19}/><span className="attachment-file-details"><strong>{attachment.filename}</strong><small>{formatStorage(attachment.size_bytes)}</small></span>{loading?<LoaderCircle className="attachment-spinner" size={15}/>:<Download size={15}/>}
  </button>;
}

export function MessageAttachments({attachments,api,onError}:{attachments?:Attachment[];api:ContentApi;onError:(message:string)=>void}) {
  if (!attachments?.length) return null;
  return <div className="message-attachments">{attachments.map(attachment=>attachment.kind==="image"
    ? <AttachmentImage key={attachment.id} attachment={attachment} api={api}/>
    : <AttachmentFile key={attachment.id} attachment={attachment} api={api} onError={onError}/>)}</div>;
}

export function DraftAttachments({drafts,api,disabled,remove,lang="zh",children}:{drafts:AttachmentDraft[];api:ContentApi;disabled?:boolean;remove:(draft:AttachmentDraft)=>void;lang?:"zh"|"en";children?:ReactNode}) {
  const zh=lang==="zh";
  if (!drafts.length&&!children) return null;
  return <div className="draft-attachments" aria-label={zh?"待发送附件":"Attachments to send"}>{drafts.map(draft=>{
    const image=!draft.attachment?.deleting&&(draft.attachment?.kind==="image"||(!draft.attachment&&draft.file&&imageMimeTypes.has(draft.file.type)));
    const pending=!draft.attachment||draft.removing;
    return <div className="draft-attachment" key={draft.key}>
      {image?<AttachmentImage attachment={draft.attachment} file={draft.file} api={api} compact/>:<span className="draft-file-icon"><FileText size={20}/></span>}
      <span className="attachment-file-details"><strong title={draft.filename}>{draft.filename}</strong><small>{pending&&<LoaderCircle className="attachment-spinner" size={12} aria-label={draft.removing?(zh?"正在取消":"Canceling"):(zh?"正在上传":"Uploading")}/>} {draft.attachment?.deleting?(zh?"等待删除":"Pending removal"):formatStorage(draft.size_bytes)}</small></span>
      <button type="button" className="icon-button draft-attachment-remove" title={zh?"移除附件":"Remove attachment"} aria-label={`${zh?"移除附件":"Remove attachment"} ${draft.filename}`} disabled={disabled||draft.removing} onClick={()=>remove(draft)}><X size={15}/></button>
    </div>;
  })}{children}</div>;
}
