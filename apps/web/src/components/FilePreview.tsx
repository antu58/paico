import {memo, useLayoutEffect, useRef, useState} from "react";
import Markdown from "react-markdown";
import {ChevronLeft, ChevronRight} from "lucide-react";
import type {PDFDocumentProxy, RenderTask} from "pdfjs-dist";
import workerUrl from "pdfjs-dist/build/pdf.worker.mjs?worker&url";
import {previewKind, type ResourceFile} from "../api/messageResources";
import type {ResourceClient} from "../api/resourceRequests";
import {ImagePreview, PreviewSurface, TextPreview, ZoomControls} from "./PreviewSurface";
import {ResourceVideo} from "./ResourceVideo";

type Props = {
  id:string; file:ResourceFile; title:string; client:ResourceClient; local:boolean; zh:boolean;
  actions?:React.ReactNode; reason:(code:string)=>string; close:()=>void;
};

export const FileMarkdown=memo(function FileMarkdown({text}:{text:string}) {
  return <div className="markdown">
    <Markdown skipHtml disallowedElements={["a","img"]} unwrapDisallowed>{text}</Markdown>
  </div>;
});

// The surrounding card is keyed by account, conversation, revision and device access.
export function FilePreview({id,file,title,client,local,zh,reason,close,actions}: Props) {
  const [data,setData]=useState<{text?:string;image?:string;truncated:boolean}>();
  const [failure,fail]=useState("");
  const kind=previewKind(file);
  const t=(cn:string,en:string)=>zh ? cn : en;
  const read=(start:number,end:number,signal:AbortSignal)=>client.range(id,file,start,end,signal);
  useLayoutEffect(()=>{
    if (!kind || kind==="pdf" || kind==="video" || failure) return;
    const controller=new AbortController();
    let image:string|undefined;
    const valid=()=>!controller.signal.aborted && client.current();
    void client.preview(id,file,controller.signal).then(result=>{
      if (!valid()) return;
      if (result.image) image=URL.createObjectURL(result.image);
      setData({image,text:result.text,truncated:result.truncated});
    }).catch(e=>{if(valid())fail(e.message || "INTERRUPTED");});
    return ()=>{
      controller.abort();
      if(image) URL.revokeObjectURL(image);
    };
  },[failure]);
  const surface={title,zh,close,filename:true,actions};
  const loading=<span role="status">{t("读取中…","Loading…")}</span>;
  return <div className="resource-preview file-preview">
    {!kind ? <PreviewSurface {...surface}><span>{t("下载后查看此文件","Download to view this file")}</span></PreviewSurface>
      : failure ? <PreviewSurface {...surface}><span role="alert">{reason(failure)}</span></PreviewSurface>
      : kind==="pdf" ? <PdfPreview {...surface} size={file.size_bytes} read={read} fail={fail}/>
      : kind==="image" ? <ImagePreview {...surface} src={data?.image} onError={()=>fail("UNSUPPORTED")}/>
      : data?.text && !data.truncated && /\.html?$/i.test(title) ? <TextPreview {...surface} text={data.text}/>
      : <PreviewSurface {...surface}>
        {kind==="video" ? <ResourceVideo size={file.size_bytes} read={read} fail={fail} zh={zh}/> :
          !data ? loading : <>
            {data.truncated && <div className="file-truncated" role="status">{local
              ? t("已截断，仅展示前 1 MiB，请打开原件查看完整文件","Truncated to the first 1 MiB. Open the original to see the full file.")
              : t("已截断，仅展示前 1 MiB，可下载查看完整文件","Truncated to the first 1 MiB. Download to see the full file.")}</div>}
            {kind==="markdown" && data.text
              ? <FileMarkdown text={data.text}/>
              : <pre>{data.text || t("空文件","Empty file")}</pre>}
          </>}
      </PreviewSurface>}
  </div>;
}

type PdfProps = Pick<Props,"title"|"zh"|"close"> & {
  actions?: React.ReactNode;
  size:number; fail:(code:string)=>void;
  read:(start:number,end:number,signal:AbortSignal)=>Promise<{bytes:Uint8Array}>;
};

export function PdfPreview({read,size,fail,...surface}:PdfProps) {
  const [doc,setDoc]=useState<PDFDocumentProxy>();
  const [page,setPage]=useState(1);
  const [zoom,setZoom]=useState(1);
  const [ready,setReady]=useState(false);
  const canvas=useRef<HTMLCanvasElement>(null);
  const {zh}=surface;
  useLayoutEffect(()=>{
    const controller=new AbortController();
    const {signal}=controller;
    let release:(()=>void)|undefined;
    const reject=()=>{if(!signal.aborted)fail("UNSUPPORTED");};
    void import("pdfjs-dist").then(async pdf=>{
      if(signal.aborted)return;
      pdf.GlobalWorkerOptions.workerSrc=workerUrl;
      const range=new pdf.PDFDataRangeTransport(size,null);
      range.requestDataRange=(begin,end)=>{
        void read(begin,end-1,signal).then(({bytes})=>{
          if(!signal.aborted)range.onDataRange(begin,bytes);
        }).catch(e=>{if(!signal.aborted)fail(e.message || "INTERRUPTED");});
      };
      // Terminate a pending range reader directly. A parser waiting on an
      // aborted range cannot finish the document shutdown handshake.
      const worker=new pdf.PDFWorker({verbosity:0});
      release=()=>worker.destroy();
      const task=pdf.getDocument({worker,range,disableStream:true,disableAutoFetch:true,rangeChunkSize:256*1024,
        useWasm:false,enableXfa:false,verbosity:0});
      const document=await task.promise;
      if(signal.aborted)return;
      release=()=>void task.destroy().finally(()=>worker.destroy());
      setDoc(document);
    }).catch(reject);
    return ()=>{controller.abort();release?.();};
  },[]);
  useLayoutEffect(()=>{
    if(!doc)return;
    const node=canvas.current!;
    let disposed=false,render:RenderTask|undefined;
    setReady(false);
    void doc.getPage(page).then(async sheet=>{
      if(disposed)return;
      const base=sheet.getViewport({scale:1});
      const scale=Math.min(1600*zoom/base.width,4096/Math.max(base.width,base.height));
      const viewport=sheet.getViewport({scale});
      node.width=viewport.width;
      node.height=viewport.height;
      render=sheet.render({canvas:node,viewport,annotationMode:0});
      await render.promise;
      sheet.cleanup();
      if(!disposed)setReady(true);
    }).catch(()=>{if(!disposed)fail("UNSUPPORTED");});
    return ()=>{disposed=true;render?.cancel();node.width=node.height=0;};
  },[doc,page,zoom]);
  return <PreviewSurface {...surface} actions={<>{surface.actions}<ZoomControls zoom={zoom} setZoom={setZoom} zh={zh}/></>}>
    {doc && <div className="file-pages">
      <button aria-label={zh?"上一页":"Previous page"} disabled={page===1} onClick={()=>setPage(page-1)}><ChevronLeft size={16}/></button>
      <span>{page} / {doc.numPages}</span>
      <button aria-label={zh?"下一页":"Next page"} disabled={page===doc.numPages} onClick={()=>setPage(page+1)}><ChevronRight size={16}/></button>
    </div>}
    {!ready && <span role="status">{zh?"读取中…":"Loading…"}</span>}
    <canvas ref={canvas} hidden={!ready} style={{width:zoom*100+"%"}}/>
  </PreviewSurface>;
}
