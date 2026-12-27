import { useEffect, useMemo, useRef, useState } from "react";
import nap from "../../../../packages/jelly-avatar/motion/nap.webp";
import ponder from "../../../../packages/jelly-avatar/motion/ponder.webp";
import work from "../../../../packages/jelly-avatar/motion/work.webp";
import { ellaAvatarId, jellyImage } from "../api/avatars";
import type { Bot, Session, Workspace } from "../api/models";
import { isActiveWorker } from "../api/sessions";
import { Avatar } from "./ui";

const clips = {nap, ponder, work};
type Clip = keyof typeof clips;

function activity(sessions: Session[], state: Workspace, bot: string) {
  const owner = state.account?.user_id;
  const owns = (s:Session) => s.bot_id === bot && (!s.user_id || s.user_id === owner) && !s.deleting_at;
  let thinking = false;
  for (const s of sessions) {
    if (!owns(s)) continue;
    const a = s.runtime_activity;
    if (s.background_running || a?.active_collaborations) return "work";
    // The server count also includes devices waiting for the owner to decide.
    if (a?.running_workers) {
      const waiting = state.workers.filter(w => w.session_id === s.session_id && w.status === "waiting_user").length;
      if (a.running_workers > waiting) return "work";
    }
    if (a?.active_turn || s.active_turn_id || s.replying) thinking = true;
  }
  // A workspace event can arrive before the topic directory contains its session.
  const accepts = (id?: string | null) => !id || ![state.sessions,sessions].some(rows=>rows.some(s=>s.session_id===id && !owns(s)));
  if (state.workers.some(w=>w.bot_id===bot && isActiveWorker(w.status) && accepts(w.session_id)) ||
      state.collaborations?.some(c=>(c.status==="queued" || c.status==="running") &&
        ((c.to_bot_id===bot && accepts(c.target_session_id)) ||
         (c.from_bot_id===bot && c.expect_reply!==false && accepts(c.origin_session_id))))) return "work";
  return thinking ? "ponder" : undefined;
}

// The atlas reserves red=0 for the tintable body. Eyes, computer and
// accessories are pre-rendered in the same scene and keep their own RGB.
function WorkPortrait({bot, color, ornament}: {bot: Bot; color: string; ornament: string}) {
  const target = useRef<HTMLCanvasElement>(null);
  const [ready,setReady] = useState(false);
  useEffect(()=>{
    const image = new Image();
    let timer: number | undefined;
    image.onload = () => {
      const atlas = document.createElement("canvas");
      atlas.width = image.width;
      atlas.height = image.height;
      const sheet = atlas.getContext("2d");
      const output = target.current?.getContext("2d");
      if (!sheet || !output || image.width !== 864 || image.height !== 432) return;
      sheet.drawImage(image,0,0);
      const pixels = sheet.getImageData(0,0,864,432);
      const data = pixels.data;
      const rgb = [0,2,4].map(i=>parseInt(color.slice(i,i+2),16));
      for (let i=0;i<data.length;i+=4) {
        if (!data[i+3] || data[i]) continue;
        const light = data[i+1]/128, shine = data[i+2];
        for (let k=0;k<3;k++) data[i+k] = Math.round(rgb[k]*light+shine);
      }
      sheet.putImageData(pixels,0,0);
      const start = performance.now();
      function draw() {
        const elapsed = performance.now()-start;
        const index = Math.floor(elapsed*12/1000);
        const frame = index%48;
        output!.clearRect(0,0,108,72);
        output!.drawImage(atlas,frame%8*108,Math.floor(frame/8)*72,108,72,0,0,108,72);
        timer = window.setTimeout(draw,Math.ceil((index+1)*1000/12-elapsed));
      }
      draw();
      setReady(true);
    };
    image.src = new URL(`../../../../packages/jelly-avatar/motion/work-${ornament}.webp`,import.meta.url).href;
    return ()=>{image.onload=null;window.clearTimeout(timer);};
  },[color,ornament]);
  return <>
    {!ready && <Avatar bot={bot} size={54}/>}
    <canvas ref={target} hidden={!ready} width={108} height={72} data-motion="work" aria-hidden="true"/>
  </>;
}

export function PaiMotion({bot, state, sessions, offline}: {
  bot: Bot; state: Workspace; sessions: Session[]; offline: boolean;
}) {
  const host = useRef<HTMLSpanElement>(null);
  const [visible,setVisible] = useState(false);
  const [sleeping,setSleeping] = useState(false);
  const [loaded,setLoaded] = useState<Clip>();
  const photo = useMemo(()=>jellyImage(bot.avatar,bot.kind==="secretary") ? bot.avatar!.split(":",4) : undefined,[bot.kind,bot.avatar]);
  const original = bot.kind === "secretary" && (bot.avatar === ellaAvatarId ||
    (!!photo && bot.avatar!.startsWith("jelly:1:6068DE:0:-3300:-1600:")));
  const eligible = (original || !!photo) && !offline && navigator.hardwareConcurrency > 2;
  const busy = eligible && activity(sessions,state,bot.bot_id);
  const clip = original && eligible && visible && (busy || (sleeping && "nap"));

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
    if (!original || !visible || !eligible || busy) {setSleeping(false);return;}
    // Count one full cycle from the first decoded frame, even on a cold cache.
    if (sleeping && loaded !== "nap") return;
    if (!sleeping && loaded) {setLoaded(undefined);return;}
    const timer = setTimeout(()=>setSleeping(!sleeping),sleeping ? 8000 : 60000);
    return ()=>clearTimeout(timer);
  },[original,visible,eligible,busy,sleeping,loaded]);

  return <span className="pai-motion" ref={host}>
    {!original && photo && visible && busy === "work"
      ? <WorkPortrait key={photo[2]+photo[3]} bot={bot} color={photo[2]} ornament={photo[3]}/>
      : (!clip || loaded !== clip) && <Avatar bot={bot} size={54}/>}
    {clip && <img key={clip} alt="" draggable={false} data-motion={clip} src={clips[clip]}
      hidden={loaded !== clip} onLoad={()=>setLoaded(clip)} onError={()=>{setLoaded(undefined);setSleeping(false);}}/>}
  </span>;
}
