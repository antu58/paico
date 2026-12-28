import { useEffect, useMemo, useRef, useState } from "react";
import { PaiFrames } from "./paiFrames";
import { paiPortrait } from "../api/avatars";
import type { Bot, Session, Workspace } from "../api/models";
import { persistedTurn, visibleChat, type LiveChats } from "../api/chatStreams";
import { Avatar } from "./ui";

type Clip = "nap" | "ponder" | "work";

function activity(sessions: Session[], state: Workspace, bot: string, streams?: LiveChats) {
  const owner = state.account?.user_id;
  const owns = (s:Session) => s.bot_id === bot && (!s.user_id || s.user_id === owner) && !s.deleting_at;
  // A collaboration can precede hydration of its topic. A known mismatch always wins.
  const accepts = (id?: string | null) => !id || ![state.sessions,sessions].some(rows=>rows.some(s=>s.session_id===id && !owns(s)));
  if (state.schedules.some(s=>s.running_at && s.executor_bot_id===bot && (!s.user_id || s.user_id===owner) && accepts(s.session_id)) ||
      state.collaborations?.some(c=>(c.status==="queued" || c.status==="running") &&
        ((c.to_bot_id===bot && accepts(c.target_session_id)) ||
         (c.from_bot_id===bot && c.expect_reply!==false && accepts(c.origin_session_id))))) return "work";
  let thinking = false;
  for (const s of sessions) {
    if (!owns(s)) continue;
    if (s.runtime_activity?.active_collaborations) return "work";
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
  return thinking ? "ponder" : undefined;
}

async function load(name: string, signal: AbortSignal) {
  const url = new URL(`../../../../packages/jelly-avatar/motion/${name}.pma`,import.meta.url);
  const response = await fetch(url,{signal});
  if (!response.ok) throw Error("Missing portrait");
  return response.arrayBuffer();
}

function AnimatedPortrait({bot,clip,color,ornament,finish}: {
  bot: Bot; clip: Clip; color: string; ornament: string; finish: (value: false)=>void;
}) {
  const target = useRef<HTMLCanvasElement>(null);
  const [ready,setReady] = useState(false);
  useEffect(()=>{
    const cancel = new AbortController();
    const {signal} = cancel;
    let timer: number | undefined;
    const stop = () => {
      if (signal.aborted) return;
      setReady(false);
      finish(false);
    };
    Promise.all([load(clip,signal),ornament==="0" ? undefined : load("ornament-"+ornament,signal)]).then(([body,patch])=>{
      const canvas = target.current;
      if (!canvas || signal.aborted) return;
      const frames = new PaiFrames(body,color,ornament,patch);
      const output = canvas.getContext("2d");
      if (!output) return stop();
      canvas.width = frames.width;
      canvas.height = frames.height;
      const pixels = output.createImageData(frames.width,frames.height);
      let index = 0, deadline = 0;
      const draw = () => {
        if (signal.aborted) return;
        if (index === frames.count) {
          if (clip==="nap") return stop();
          index = 0;
        }
        try {
          const delay = frames.frame(index++,pixels.data);
          output.putImageData(pixels,0,0);
          if (!deadline) {
            setReady(true);
            deadline = performance.now();
          }
          const now = performance.now();
          deadline = Math.max(now,deadline+delay);
          timer = window.setTimeout(draw,Math.ceil(deadline-now));
        } catch { stop(); }
      };
      draw();
    }).catch(stop);
    return ()=>{cancel.abort();window.clearTimeout(timer);};
  },[clip,color,ornament,finish]);

  return <>
    {!ready && <Avatar bot={bot} size={54}/>}
    <canvas ref={target} hidden={!ready} data-motion={clip} aria-hidden="true"/>
  </>;
}

export function PaiMotion({bot, state, sessions, streams, offline}: {
  bot: Bot; state: Workspace; sessions: Session[]; streams?: LiveChats; offline: boolean;
}) {
  const host = useRef<HTMLSpanElement>(null);
  const [visible,setVisible] = useState(false);
  const [sleeping,setSleeping] = useState(false);
  const {animate,color,ornament} = useMemo(()=>paiPortrait(bot),[bot.avatar,bot.avatar_filename,bot.kind]);
  const eligible = animate && !offline && navigator.hardwareConcurrency > 2;
  const busy = eligible && visible && activity(sessions,state,bot.bot_id,streams);
  const clip = eligible && visible && (busy || (sleeping && "nap"));

  useEffect(()=>{
    if (!eligible) return;
    const reduced = matchMedia("(prefers-reduced-motion: reduce)");
    let onscreen = typeof IntersectionObserver === "undefined";
    const update = () => setVisible(onscreen && !reduced.matches && !document.hidden && !document.documentElement.dataset.modalOpen);
    const observer = onscreen ? undefined : new IntersectionObserver(entries=>{
      onscreen = !!entries.at(-1)?.isIntersecting;
      update();
    });
    observer?.observe(host.current!);
    const modal = new MutationObserver(update);
    modal.observe(document.documentElement,{attributes:true,attributeFilter:["data-modal-open"]});
    reduced.addEventListener("change",update);
    document.addEventListener("visibilitychange",update);
    update();
    return ()=>{
      observer?.disconnect();
      modal.disconnect();
      reduced.removeEventListener("change",update);
      document.removeEventListener("visibilitychange",update);
    };
  },[eligible]);

  useEffect(()=>{
    if (!visible || !eligible || busy) {setSleeping(false);return;}
    if (sleeping) return;
    const timer = setTimeout(()=>setSleeping(true),60000);
    return ()=>clearTimeout(timer);
  },[visible,eligible,busy,sleeping,color,ornament]);

  return <span className="pai-motion" ref={host}>
    {clip ? <AnimatedPortrait key={clip+color+ornament} bot={bot} clip={clip}
      color={color} ornament={ornament} finish={setSleeping}/> : <Avatar bot={bot} size={54}/>}
  </span>;
}
