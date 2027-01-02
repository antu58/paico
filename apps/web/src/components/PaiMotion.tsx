import { useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { paiPortrait } from "../api/avatars";
import type { Bot, Session, Workspace } from "../api/models";
import { persistedTurn, visibleChat, type LiveChats } from "../api/chatStreams";
import { isActiveWorker } from "../api/sessions";
import { Avatar } from "./ui";
import { animate, type Camera, type Mode, type Motion } from "./jelly/motion";
import { useMediaQuery } from "./overlays";

function activity(sessions: Session[], state: Workspace, bot: string, streams?: LiveChats):Mode {
  const owner = state.account?.user_id;
  const owns = (s:Session) => s.bot_id === bot && (!s.user_id || s.user_id === owner) && !s.deleting_at;
  // A collaboration can precede hydration of its topic. A known mismatch always wins.
  const accepts = (id?: string | null) => !id || ![state.sessions,sessions].some(rows=>rows.some(s=>s.session_id===id && !owns(s)));
  if (state.schedules.some(s=>s.running_at && s.executor_bot_id===bot && (!s.user_id || s.user_id===owner) && accepts(s.session_id)) ||
      state.collaborations?.some(c=>(c.status==="queued" || c.status==="running") &&
        ((c.to_bot_id===bot && accepts(c.target_session_id)) ||
         (c.from_bot_id===bot && c.expect_reply!==false && accepts(c.origin_session_id))))) return "work";
  let thinking = false, device = false;
  for (const s of sessions) {
    if (!owns(s)) continue;
    if (s.runtime_activity?.active_collaborations) return "work";
    if (s.runtime_activity?.running_workers) device=true;
    const live = streams && visibleChat(streams,s);
    const turn = live && !live.ended ? live.turn_id : s.active_turn_id;
    const last = streams?.get(s.session_id);
    if (!turn) {
      if (!live && (s.runtime_activity?.active_turn || s.replying)) thinking = true;
      continue;
    }
    if ((last?.turn_id===turn && last.ended) || last?.retired?.includes(turn) || persistedTurn(s,{turn_id:turn})) continue;
    const steps = s.messages.filter(m=>m.activity_turn_id===turn);
    // The same turn may still appear active after its device request was published.
    if (steps.some(m=>m.task_card?.kind==="request" && m.task_card.to_kind==="device")) continue;
    if (steps.some(m=>m.tool_steps?.at(-1)?.status==="running")) return "work";
    if (live?.turn_id===turn && live.text.trim()) continue;
    if (steps.some(m=>m.tool_steps?.length || (m.role==="assistant" && !m.task_card && !m.question_card && !m.execution_route && m.content.trim()))) return "work";
    if (live?.turn_id===turn && live.showedBody) continue;
    if (!live && s.turn_revision!=null && !s.history_pending && !s.messages.some(m=>m.role==="user" && m.turn_id===turn)) return "work";
    thinking = true;
  }
  if (thinking) return "ponder";
  if (device || state.workers.some(w=>w.bot_id===bot && isActiveWorker(w.status) && accepts(w.session_id))) return "still";
  return "idle";
}

function Portrait({bot,mode,camera,color,ornament,failed,control}:{
  bot:Bot; mode:Mode; camera?:Camera; color:string; ornament:number; failed:()=>void; control:RefObject<Motion|null>;
}) {
  const canvas=useRef<HTMLCanvasElement>(null);
  const [cover,setCover]=useState(false);
  const current=useRef({mode,camera});
  current.current={mode,camera};
  useEffect(()=>{control.current?.mode(mode,camera);},[mode,camera,control]);
  useEffect(()=>{
    const target=canvas.current!;
    const shell=window.skiffDesktop;
    let exposed=!shell?.isDesktop,background=false,onscreen=typeof IntersectionObserver==="undefined";
    let disposed=false,loading=false;
    let renderer:ReturnType<typeof import("./jelly/renderer").createRenderer>|undefined;
    let lost=false,covered=false;
    const fail=()=>{ if(!disposed && !lost)failed(); };
    const update=()=>control.current?.visible(!!renderer && onscreen && exposed && !background && !document.hidden && !document.documentElement.dataset.modalOpen);
    const pause=()=>{background=true;update();};
    const resume=()=>{background=false;update();};
    const observer=onscreen ? undefined : new IntersectionObserver(entries=>{
      onscreen=!!entries.at(-1)?.isIntersecting;
      update();
    });
    observer?.observe(target.parentElement!);
    const modal=new MutationObserver(update);
    modal.observe(document.documentElement,{attributes:true,attributeFilter:["data-modal-open"]});
    // Keep this canvas and clock. WebGL will only restore a canceled loss,
    // and every buffer, shader and uniform must be recreated on that event.
    const onLoss=(event:Event)=>{
      event.preventDefault();
      lost=covered=true;
      renderer?.dispose();renderer=undefined;
      update();setCover(true);
    };
    const start=()=>{
      if(!exposed || disposed || lost || loading || renderer)return;
      loading=true;
      void import("./jelly/renderer").then(({createRenderer})=>{
        loading=false;
        if(disposed || lost || !exposed)return;
        renderer=createRenderer(target,color,ornament);
        if(control.current)control.current.restored();
        else control.current=animate(current.current.mode,pose=>{
          renderer!.draw(pose);
          if(covered){covered=false;setCover(false);}
        },fail,current.current.camera);
        update();
      }).catch(fail);
    };
    const onRestore=()=>{
      if(!lost)return;
      lost=false;
      start();
    };
    target.addEventListener("webglcontextlost",onLoss);
    target.addEventListener("webglcontextrestored",onRestore);
    document.addEventListener("visibilitychange",update);
    window.addEventListener("pagehide",pause);
    window.addEventListener("pageshow",resume);
    const off=shell?.onPortraitVisibility?.(visible=>{
      exposed=visible;
      start();
      update();
    });
    start();
    return ()=>{
      disposed=true;
      off?.();
      observer?.disconnect();modal.disconnect();
      document.removeEventListener("visibilitychange",update);
      window.removeEventListener("pagehide",pause);
      window.removeEventListener("pageshow",resume);
      target.removeEventListener("webglcontextlost",onLoss);
      target.removeEventListener("webglcontextrestored",onRestore);
      control.current?.visible(false);control.current=null;
      renderer?.dispose();
    };
  },[color,ornament,control]);
  return <>
    <canvas ref={canvas} hidden={cover} data-motion={mode==="work"||mode==="ponder"?mode:undefined} aria-hidden="true"/>
    {cover && <Avatar bot={bot} size={54} variant="portrait"/>}
  </>;
}

export function PaiMotion({bot, state, sessions, streams, offline, control}: {
  bot: Bot; state: Workspace; sessions: Session[]; streams?: LiveChats; offline: boolean;
  control?:RefObject<Motion|null>;
}) {
  const local=useRef<Motion|null>(null);
  const [failed,setFailed]=useState("");
  const reduced=useMediaQuery("(prefers-reduced-motion: reduce)");
  const {animate:enabled,color,ornament,camera}=useMemo(()=>paiPortrait(bot),[bot.avatar,bot.avatar_filename,bot.kind]);
  const look=bot.bot_id+":"+color+":"+ornament;
  // An older desktop preload cannot distinguish a locked launch from a visible page.
  const supported=!window.skiffDesktop?.isDesktop || !!window.skiffDesktop.onPortraitVisibility;
  const live=enabled && supported && !offline && !reduced && failed!==look && navigator.hardwareConcurrency>2 &&
    typeof WebGLRenderingContext!=="undefined";
  return <span className="pai-motion">
    {live ? <Portrait key={look} bot={bot} camera={camera} color={color} ornament={Number(ornament)} control={control??local}
      mode={activity(sessions,state,bot.bot_id,streams)} failed={()=>setFailed(look)}/> : <Avatar bot={bot} size={54} variant="portrait"/>}
  </span>;
}
