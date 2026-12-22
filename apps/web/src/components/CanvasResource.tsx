import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { canvasSpec, channel, permits, type CanvasClient, type Lease } from "../api/canvasHost";
import type { Message } from "../api/models";
import { topDialog } from "./overlays";
import { PreviewSurface } from "./PreviewSurface";

const active=new Set<string>();

// Keep the original resource as the only fallback. No srcdoc, HTML insertion,
// ambient window listener or native bridge is exposed to untrusted content.
export function CanvasResource({message,client,owner,session,zh,children}:{
  message:Message; client?:CanvasClient; owner:string; session:string; zh:boolean; children:ReactNode;
}) {
  const spec=client && canvasSpec(message);
  const target=useRef<HTMLDivElement>(null);
  const [ready,setReady]=useState(false);
  const [original,setOriginal]=useState(false);
  const identity=JSON.stringify(spec);
  useLayoutEffect(()=>{
    setReady(false);
    const node=target.current;
    if (!node || !spec || !client?.state.active(owner,session) || original || active.size>=2) return;
    const instance=crypto.randomUUID(), controller=new AbortController();
    const {signal}=controller;
    active.add(instance);
    let lease:Lease|undefined, detach:(()=>void)|undefined;
    const theme=()=>{
      const css=getComputedStyle(document.documentElement);
      lease?.theme(Object.fromEntries(["--bg","--text","--surface","--muted","--line","--composer-send-bg"]
        .map(key=>[key,css.getPropertyValue(key).trim()]).filter(([,v])=>/^#[0-9a-f]{6}$/i.test(v))));
    };
    const observer=new MutationObserver(theme);
    const stop=()=>{
      if (signal.aborted) return;
      clearTimeout(timeout);
      active.delete(instance);
      observer.disconnect();
      controller.abort();
      detach?.();
      lease?.close();
    };
    const revoke=()=>{
      if (signal.aborted) return;
      client.state.revoke(spec.message_id);
      stop();
      setReady(false);
    };
    const timeout=setTimeout(revoke,5000);
    void Promise.resolve().then(()=>client.authorize(spec,instance,signal,revoke)).then(frame=>{
      if (signal.aborted) return frame.close();
      lease=frame;
      clearTimeout(timeout);
      if (!client.state.active(owner,session) || !frame.source || !frame.origin ||
          !permits(frame.grant,spec,owner,session,instance)) return revoke();
      const visible=()=>!signal.aborted && client.state.active(owner,session) && !document.hidden &&
        !node.closest("[hidden],[inert]") && (!topDialog() || topDialog()!.contains(node)) &&
        !!node.getClientRects().length && node.getBoundingClientRect().bottom>0 &&
        node.getBoundingClientRect().top<innerHeight;
      if (spec.mode!=="isolated") client.state.revoke(spec.message_id);
      const handle=spec.mode==="isolated"
        ? client.state.open(spec,frame.saved,()=>frame.flush(),json=>frame.restore(json))
        : undefined;
      detach=handle?.detach;
      const receive=channel(frame,spec,instance,visible,height=>node.style.height=height+"px",json=>handle?.edit(json));
      observer.observe(document.documentElement,{attributes:true,attributeFilter:["data-theme"]});
      theme();
      frame.present(node,event=>{try { receive(event); } catch { revoke(); }});
      if (!signal.aborted) setReady(true);
    }).catch(revoke);
    return stop;
  },[client,owner,session,identity,original]);
  if (!spec || !client) return children;
  if (original) return <>{children}<button type="button" className="secondary" onClick={()=>setOriginal(false)}>
    {zh?"返回预览":"Back to preview"}
  </button></>;
  const title=spec.mode==="snapshot" ? (zh?"网页快照":"Page snapshot") : (zh?"作品":"Artifact");
  return <>
    {!ready && children}
    <section hidden={!ready} className="message-resource">
      <PreviewSurface title={title+" · v"+spec.version} zh={zh} actions={
        <button type="button" onClick={()=>setOriginal(true)}>{zh?"原件":"Original"}</button>}>
        <div ref={target} style={{minHeight:96,overflow:"auto"}}/>
      </PreviewSurface>
    </section>
  </>;
}
