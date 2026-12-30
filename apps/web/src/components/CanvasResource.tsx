import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { channel, permits, type CanvasClient, type Lease, type Spec } from "../api/canvasHost";
import { topDialog } from "./overlays";
import { PreviewSurface, ZoomControls } from "./PreviewSurface";

// The authorizer owns the isolated page and its lifetime.
export function CanvasResource({spec,client,owner,session,zh,actions,close,children,title,source,minute,controls}:{
  spec:Spec; client:CanvasClient; owner:string; session:string; zh:boolean;
  minute?:number; controls?:ReactNode;
  actions:ReactNode; close:()=>void; children:ReactNode; title?:string; source?:string;
}) {
  const target=useRef<HTMLDivElement>(null);
  const finish=useRef<(()=>Promise<void>)|null>(null);
  const [zoom,setZoom]=useState(1);
  const [ready,setReady]=useState<Lease>();
  useLayoutEffect(()=>{if(minute!==undefined)ready?.seek?.(minute);},[ready,minute]);
  const [attempt,retry]=useState(0);
  const [failed,setFailed]=useState(false);
  const reload=()=>{setFailed(false);retry(n=>n+1);};
  const identity=JSON.stringify(spec);
  useLayoutEffect(()=>{
    setReady(undefined);
    const node=target.current;
    if (!node || !client.state.active(owner,session)) { setFailed(true); return; }
    const instance=crypto.randomUUID(), controller=new AbortController();
    const {signal}=controller;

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
      observer.disconnect();
      controller.abort();
      detach?.();
      finish.current=null;
      lease?.close();
    };
    const revoke=()=>{
      if (signal.aborted) return;
      client.state.revoke(spec.message_id);
      stop();
      setReady(undefined);
      setFailed(true);
    };
    const timeout=setTimeout(revoke,5000);
    const opening=Promise.resolve().then(()=>client.authorize(spec,instance,signal,revoke,reload)).then(async frame=>{
      if (signal.aborted) return frame.close();
      lease=frame;
      if (!client.state.active(owner,session) || !frame.source || !frame.origin ||
          !permits(frame.grant,spec,owner,session,instance)) return revoke();
      const visible=()=>!signal.aborted && client.state.active(owner,session) && !document.hidden &&
        !node.closest("[hidden],[inert]") && (!topDialog() || topDialog()!.contains(node)) &&
        !!node.getClientRects().length && node.getBoundingClientRect().bottom>0 &&
        node.getBoundingClientRect().top<innerHeight;
      if (spec.mode!=="isolated") client.state.revoke(spec.message_id);
      const handle=spec.mode==="isolated"
        ? client.state.open(spec,frame.saved,()=>frame.flush(),json=>frame.restore(json),frame.pending)
        : undefined;
      detach=handle?.detach;
      const receive=channel(frame,spec,instance,visible,height=>node.style.height=height+"px",json=>handle?.edit(json));
      observer.observe(document.documentElement,{attributes:true,attributeFilter:["data-theme"]});
      theme();
      await frame.present(node,event=>{try { receive(event); } catch { revoke(); }});
      clearTimeout(timeout);
      if (!signal.aborted) {
        if(handle) finish.current=async()=>{
          try {
            await frame.flush();
            if(!signal.aborted)handle.detach(true);
          } catch { revoke(); }
        };
        setReady(frame);
      }
    }).catch(revoke);
    if (spec.mode==="isolated")client.state.waitForGrant(opening,signal);
    const offline=()=>revoke();
    const refresh=()=>{
      if(document.hidden || !client.state.active(owner,session))return;
      if(signal.aborted)reload();
      else client.refresh?.(spec.message_id,spec.version);
    };
    window.addEventListener("online",refresh);
    window.addEventListener("offline",offline);
    document.addEventListener("visibilitychange",refresh);
    return ()=>{
      window.removeEventListener("offline",offline);
      window.removeEventListener("online",refresh);
      document.removeEventListener("visibilitychange",refresh);
      stop();
    };
  },[client,owner,session,identity,attempt]);
  const label=title ?? (spec.mode==="snapshot" ? (zh?"网页快照":"Page snapshot") : (zh?"作品":"Artifact"));
  // Drain the last coalesced edit while its authorized surface is still visible.
  const dismiss=async()=>{
    await finish.current?.();
    close();
  };
  return <PreviewSurface title={label} zh={zh} close={dismiss} actions={<>
    {actions}
    {spec.mode==="images" && <ZoomControls zoom={zoom} setZoom={setZoom} zh={zh}/>}
  </>}>
    {source!==undefined ? <pre>{source}</pre> : failed ? <>
      {children}
      <button type="button" className="secondary" onClick={reload}>{zh?"重新载入预览":"Reload preview"}</button>
    </> : !ready && <small role="status">{zh?"正在加载预览…":"Loading preview…"}</small>}
    <div key={identity+attempt} hidden={!ready || source!==undefined} ref={target} className={spec.mode==="standalone"?"preview-web":undefined} data-zoomed={zoom>1||undefined}
      style={{minHeight:96,overflow:"auto",...(zoom>1?{width:"min("+720*zoom+"px, "+100*zoom+"%)"}:{})}}/>
    {ready && source===undefined && controls}
  </PreviewSurface>;
}
