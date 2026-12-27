import { useEffect, useMemo, useRef, useState } from "react";
import nap from "../../../../packages/jelly-avatar/motion/nap.webp";
import ponder from "../../../../packages/jelly-avatar/motion/ponder.webp";
import work from "../../../../packages/jelly-avatar/motion/work.webp";
import { ellaAvatarId, jellyImage } from "../api/avatars";
import type { Bot, Session } from "../api/models";
import { Avatar } from "./ui";

const clips = {nap, ponder, work};
type Clip = keyof typeof clips;

function activity(sessions: Session[], owner: string, bot: string) {
  let thinking = false;
  for (const s of sessions) {
    if (s.bot_id !== bot || (s.user_id && s.user_id !== owner) || s.deleting_at) continue;
    const a = s.runtime_activity;
    if (s.background_running || a?.running_workers || a?.active_collaborations) return "work";
    if (a?.active_turn || s.active_turn_id || s.replying) thinking = true;
  }
  return thinking ? "ponder" : undefined;
}

export function PaiMotion({bot, owner, sessions, offline}: {
  bot: Bot; owner: string; sessions: Session[]; offline: boolean;
}) {
  const host = useRef<HTMLSpanElement>(null);
  const [visible,setVisible] = useState(false);
  const [sleeping,setSleeping] = useState(false);
  const [loaded,setLoaded] = useState<Clip>();
  const original = useMemo(()=>bot.kind === "secretary" && (bot.avatar === ellaAvatarId ||
    (bot.avatar?.startsWith("jelly:1:6068DE:0:-3300:-1600:") && !!jellyImage(bot.avatar,true))),[bot.kind,bot.avatar]);
  const eligible = original && !offline && navigator.hardwareConcurrency > 2;
  const busy = eligible && activity(sessions,owner,bot.bot_id);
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
    // Count one full cycle from the first decoded frame, even on a cold cache.
    if (sleeping && loaded !== "nap") return;
    if (!sleeping && loaded) {setLoaded(undefined);return;}
    const timer = setTimeout(()=>setSleeping(!sleeping),sleeping ? 8000 : 60000);
    return ()=>clearTimeout(timer);
  },[visible,eligible,busy,sleeping,loaded]);

  return <span className="pai-motion" ref={host}>
    {(!clip || loaded !== clip) && <Avatar bot={bot} size={54}/>}
    {clip && <img key={clip} alt="" draggable={false} data-motion={clip} src={clips[clip]}
      hidden={loaded !== clip} onLoad={()=>setLoaded(clip)} onError={()=>{setLoaded(undefined);setSleeping(false);}}/>}
  </span>;
}
