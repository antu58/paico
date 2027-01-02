import { useLayoutEffect, useRef, type PointerEvent, type ReactNode } from "react";
import { desktop } from "../desktop";
import { DialogSurface, topDialog, useMediaQuery } from "./overlays";
import "./message-task.css";

export function MessageTaskDialog({label, close, menu, children}: {
  label:string; close:()=>void; menu:boolean; children:ReactNode;
}) {
  const narrow=useMediaQuery("(max-width: 767px)");
  const sheet=!desktop && narrow;
  const surface=useRef<HTMLDialogElement>(null);
  const drag=useRef<{id:number; y:number} | null>(null);
  useLayoutEffect(()=>{
    if (!sheet) {
      drag.current=null;
      surface.current?.style.removeProperty("translate");
    }
  },[sheet]);

  // The editor is a separate dialog portal. Both surfaces need the visible
  // keyboard bounds while WebKit pans without resizing the layout viewport.
  useLayoutEffect(()=>{
    const viewport=window.visualViewport;
    if (!viewport || desktop) return;
    const style=document.documentElement.style;
    const fit=()=>{
      const keyboard=viewport.scale===1 && innerHeight-viewport.height>80;
      style.setProperty("--task-visible-top",keyboard ? viewport.offsetTop+"px" : "");
      style.setProperty("--task-visible-height",keyboard ? viewport.height+"px" : "");
    };
    fit();
    viewport.addEventListener("resize",fit);
    viewport.addEventListener("scroll",fit);
    return ()=>{
      viewport.removeEventListener("resize",fit);
      viewport.removeEventListener("scroll",fit);
      style.removeProperty("--task-visible-top");
      style.removeProperty("--task-visible-height");
    };
  },[]);

  function release(event:PointerEvent) {
    const start=drag.current, dialog=surface.current;
    if (!dialog || start?.id!==event.pointerId) return;
    drag.current=null;
    dialog.style.removeProperty("translate");
    if (event.type==="pointerup" && event.clientY-start.y>=Math.min(80,dialog.offsetHeight/4)
      && !menu && topDialog()===dialog) close();
  }
  return <DialogSurface className={"modal message-task"+(sheet?" message-task-sheet":"")}
    surfaceRef={surface} label={label} close={close} dismissible={!menu}>
    {sheet && <div className="message-task-grip" aria-hidden
      onPointerDown={event=>{
        if (menu || !event.isPrimary || event.button!==0) return;
        event.currentTarget.setPointerCapture(event.pointerId);
        drag.current={id:event.pointerId,y:event.clientY};
      }}
      onPointerMove={event=>{
        const start=drag.current;
        if (start?.id===event.pointerId && surface.current)
          surface.current.style.translate="0 "+Math.max(0,event.clientY-start.y)+"px";
      }}
      onPointerUp={release} onPointerCancel={release} onLostPointerCapture={release}/>}
    {children}
  </DialogSurface>;
}
