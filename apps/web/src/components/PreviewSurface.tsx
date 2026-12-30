import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, Download, MoreHorizontal, Minus, Plus, X } from "lucide-react";
import { createPortal } from "react-dom";
import { Popover, registerDialog } from "./overlays";
import { desktop } from "../desktop";
import "./PreviewSurface.css";

export function DownloadMenu({zh,onDownload,busy,children}:{zh:boolean;onDownload:()=>void;busy?:boolean;children?:ReactNode}){
  const [open,setOpen]=useState(false);
  const anchor=useRef<HTMLButtonElement>(null);
  const more=zh?"更多":"More";
  return <><button type="button" aria-label={more} aria-expanded={open} ref={anchor} disabled={busy} onClick={()=>setOpen(!open)}>
    <MoreHorizontal size={19}/></button>
    {open && <Popover label={more} anchor={anchor} placement="below" className="agent-menu" close={()=>setOpen(false)}>
      <button type="button" onClick={()=>{setOpen(false);onDownload();}}><Download size={16}/>{zh?"下载":"Download"}</button>
      {children && <div onClick={()=>setOpen(false)}>{children}</div>}
    </Popover>}
  </>;
}

export function Filename({name}: {name: string}) {
  const dot = name.lastIndexOf(".");
  const split = dot > 0 && name.length - dot <= 12 ? dot : name.length;
  return <bdi className="resource-name" title={name}><span>{name.slice(0, split)}</span>{name.slice(split)}</bdi>;
}

type SurfaceProps = {
  filename?: boolean;
  title: string;
  zh: boolean;
  actions?: ReactNode;
  close: () => void;
  className?: string;
  back?:boolean;
  children: ReactNode;
};

export function PreviewSurface({title,filename,zh,actions,close,children,back=true,className=""}: SurfaceProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(()=>{
    const panel=dialog.current!;
    panel.showModal();
    const unregister=registerDialog(panel);
    return ()=>{ unregister(); panel.close(); };
  },[]);
  const viewer = <dialog ref={dialog} className={"preview-surface "+className+(desktop?.windowChrome?.immersive?" preview-desktop":"")} aria-label={title}
    onCancel={event=>{event.preventDefault();event.stopPropagation();close();}}>
    <div className="preview-toolbar">
      {back && <button type="button" aria-label={zh?"返回对话":"Back to chat"} title={zh?"返回对话":"Back to chat"} onClick={close}><ArrowLeft size={20}/></button>}
      {filename ? <Filename name={title}/> : <bdi>{title}</bdi>}
      {actions}
      {!back && <button type="button" aria-label={zh ? "关闭预览" : "Close preview"} onClick={close}><X size={17}/></button>}
    </div>
    <div className="preview-body" tabIndex={0}>{children}</div>
  </dialog>;
  return className==="attachment-preview-modal" ? createPortal(viewer,document.body) : viewer;
}

// An inert template never loads resources in the app document. Also strip
// navigation before rendering in a scriptless, opaque origin with no network.
export function StaticPage({html,title}:{html:string;title:string}) {
  const page=document.createElement("template");
  page.innerHTML=html;
  page.content.querySelectorAll("meta,base,script,iframe,object,embed,link,animate,set,animateTransform,input[type=file]").forEach(node=>node.remove());
  page.content.querySelectorAll("a,area").forEach(node=>{node.removeAttribute("href");node.removeAttribute("xlink:href");});
  const policy=`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">`;
  return <iframe sandbox="" referrerPolicy="no-referrer" title={title} className="artifact-page" srcDoc={policy+page.innerHTML}/>;
}

export function TextPreview({text,truncated,staticOnly,...props}:Omit<SurfaceProps,"children">&{text:string;truncated?:boolean;staticOnly?:boolean}) {
  const [source,setSource]=useState(false);
  const html=!truncated&&/\.html?$/i.test(props.title);
  return <PreviewSurface {...props} actions={<>
    {staticOnly && !source && <small role="status">{props.zh?"静态预览":"Static preview"}</small>}
    {html && <button type="button" onClick={()=>setSource(!source)}>{source?(props.zh?"预览":"Preview"):(props.zh?"源码":"Source")}</button>}
    {props.actions}
  </>}>
    {truncated&&<small role="status">{props.zh?"仅展示前 1 MiB":"Showing the first 1 MiB"}</small>}
    {html&&!source?<StaticPage title={props.title} html={text}/>:<pre>{text}</pre>}
  </PreviewSurface>;
}

export function ZoomControls({zoom,setZoom,zh}:{zoom:number;setZoom:(n:number)=>void;zh:boolean}) {
  return <>
    <button type="button" aria-label={zh ? "缩小" : "Zoom out"} disabled={zoom===1} onClick={()=>setZoom(zoom/2)}><Minus size={16}/></button>
    <button type="button" aria-label={zh ? "放大" : "Zoom in"} disabled={zoom===8} onClick={()=>setZoom(zoom*2)}><Plus size={16}/></button>
  </>;
}

// Chat thumbnails open directly in the same full-window viewer. Keep the
// scale with the owning thumbnail so reopening does not discard user zoom.
export function ImagePreview({src, title, zh, close, thumbnailOpen, filename, onError, actions, turn}: {
  src:string|undefined; title:string; zh:boolean; close:()=>void; thumbnailOpen?:boolean; filename?:boolean; onError?:()=>void;actions?:ReactNode;turn?:(step:number)=>void;
}) {
  const [zoom, setZoom] = useState(1);
  const raster=useRef<HTMLImageElement>(null);
  const start=useRef(0);
  useLayoutEffect(()=>{
    const image=raster.current;
    if (!image || !filename || zoom===1) return;
    const viewport=image.parentElement!;
    const center=()=>{
      viewport.scrollLeft=(viewport.scrollWidth-viewport.clientWidth)/2;
      viewport.scrollTop=(viewport.scrollHeight-viewport.clientHeight)/2;
    };
    const observer=new ResizeObserver(center);
    observer.observe(viewport);
    center();
    return ()=>observer.disconnect();
  },[zoom,filename]);
  if (thumbnailOpen === false) return null;
  if (!src) return <PreviewSurface back={!!actions} actions={actions} title={title} filename={filename} zh={zh} close={close}>
    <span role="status">{zh ? "读取中…" : "Loading…"}</span>
  </PreviewSurface>;
  const controls=<><ZoomControls zoom={zoom} setZoom={setZoom} zh={zh}/>{actions}</>;
  const image = <img ref={raster} className="preview-raster" src={src} alt={title} onError={onError} draggable={false}
    style={zoom===1 ? undefined : {width:zoom*100+"%",height:zoom*100+"%"}}
    onTouchStart={e=>{start.current=e.touches[0].clientX;}}
    onTouchEnd={e=>{
      const dx=e.changedTouches[0].clientX-start.current;
      if(zoom===1 && Math.abs(dx)>48)turn?.(dx<0?1:-1);
    }}
    onDoubleClick={()=>setZoom(zoom===1 ? 2 : 1)}/>;
  return <PreviewSurface title={title} filename={filename} zh={zh} actions={controls} back={!!actions} close={close}
    className={thumbnailOpen?"attachment-preview-modal":""}>{image}</PreviewSurface>;
}
