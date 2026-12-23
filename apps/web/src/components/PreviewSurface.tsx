import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Maximize2, Minimize2, Minus, Plus, X } from "lucide-react";
import { DialogSurface, registerDialog } from "./overlays";
import { desktop } from "../desktop";
import "./PreviewSurface.css";

type SurfaceProps = {
  title: string;
  zh: boolean;
  actions?: ReactNode;
  close?: () => void;
  children: ReactNode;
};

function Toolbar({title, zh, actions, toggle, close, full}: Omit<SurfaceProps, "children"> & {
  toggle: () => void; full: boolean;
}) {
  const label = full ? (zh ? "退出全屏" : "Exit full screen") : (zh ? "全屏" : "Full screen");
  return <div className="preview-toolbar">
    <bdi>{title}</bdi>
    {actions}
    <button type="button" aria-label={label} title={label} onClick={toggle}>
      {full ? <Minimize2 size={17}/> : <Maximize2 size={17}/>}
    </button>
    {!full && close && <button type="button" aria-label={zh ? "关闭预览" : "Close preview"} onClick={close}><X size={16}/></button>}
  </div>;
}

const surface = "preview-surface" + (desktop?.windowChrome?.immersive ? " preview-desktop" : "");

// Promote the same subtree to the native top layer. Moving a portal or
// rebuilding the preview here would reset embedded surfaces and their focus.
export function PreviewSurface({children, ...props}: SurfaceProps) {
  const [full, setFull] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const slot = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const inline = useRef({top:0, left:0});
  useLayoutEffect(()=>{ if(full) return registerDialog(dialog.current!); },[full]);
  function toggle() {
    const panel = dialog.current!, viewport = body.current!, anchor = slot.current!;
    if (panel.open) {
      panel.close();
      anchor.style.height = "";
    } else {
      inline.current = {top:viewport.scrollTop, left:viewport.scrollLeft};
      anchor.style.height = anchor.getBoundingClientRect().height + "px";
      panel.showModal();
    }
    viewport.scrollTop = inline.current.top;
    viewport.scrollLeft = inline.current.left;
    setFull(panel.open);
  }
  return <div ref={slot}>
    <dialog ref={dialog} className={surface} role={full ? "dialog" : "group"} aria-label={props.title}
      onCancel={event=>{event.preventDefault(); event.stopPropagation(); if (full) toggle();}}>
      <Toolbar {...props} full={full} toggle={toggle}/>
      <div className="preview-body" ref={body} tabIndex={0}>{children}</div>
    </dialog>
  </div>;
}

export function ZoomControls({zoom,setZoom,zh}:{zoom:number;setZoom:(n:number)=>void;zh:boolean}) {
  return <>
    <button type="button" aria-label={zh ? "缩小" : "Zoom out"} disabled={zoom===1} onClick={()=>setZoom(zoom/2)}><Minus size={16}/></button>
    <button type="button" aria-label={zh ? "放大" : "Zoom in"} disabled={zoom===8} onClick={()=>setZoom(zoom*2)}><Plus size={16}/></button>
  </>;
}

// Chat thumbnails open directly in the same full-window viewer. Keep the
// scale with the owning thumbnail so reopening does not discard user zoom.
export function ImagePreview({src, title, zh, close, thumbnailOpen}: {
  src:string; title:string; zh:boolean; close:()=>void; thumbnailOpen?:boolean;
}) {
  const [zoom, setZoom] = useState(1);
  if (thumbnailOpen === false) return null;
  const actions=<ZoomControls zoom={zoom} setZoom={setZoom} zh={zh}/>;
  const image = <img className="preview-raster" src={src} alt={title} draggable={false}
    style={zoom===1 ? undefined : {width:zoom*100+"%",height:zoom*100+"%"}}
    onDoubleClick={()=>setZoom(zoom===1 ? 2 : 1)}/>;
  return thumbnailOpen
    ? <DialogSurface className={surface+" attachment-preview-modal"} label={title} close={close}>
        <Toolbar title={title} zh={zh} actions={actions} full toggle={close}/>
        <div className="preview-body" tabIndex={0}>{image}</div>
      </DialogSurface>
    : <PreviewSurface title={title} zh={zh} actions={actions} close={close}>{image}</PreviewSurface>;
}
