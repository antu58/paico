import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowDownLeft, ArrowLeftRight, ArrowUpRight, Bot as BotIcon, ChevronRight, Laptop, Network } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, HandoffCard, ReceiptSource, Session } from "../api/models";
import { sessionDisplayTitle } from "../api/sessions";
import type { Lang } from "../preferences";
import { Avatar } from "./ui";
import { markdownSummary } from "./markdownSummary";

export function durationLabel(seconds:number,zh:boolean) {
  const units=zh?[" 小时"," 分"," 秒"]:["h","m","s"];
  return [Math.floor(seconds/3600),Math.floor(seconds/60)%60,seconds%60]
    .map((n,i)=>n?n+units[i]:"").filter(Boolean).join(" ");
}

type Direction = "out"|"in"|ReceiptSource;

function line(lang:Lang, direction:Direction, name:string, title?:string|null) {
  const zh=lang==="zh", incoming=direction!=="out";
  const system=direction==="dispatch" || direction==="unknown";
  const who=direction==="dispatch" ? zh?"调度系统":"Dispatch"
    : direction==="unknown" ? zh?"反馈":"Feedback" : name;
  const verb=direction==="unknown" ? zh?"收到":"Received" : incoming ? zh?"来自":"From" : zh?"发给":"To";
  const summary=[system && name,markdownSummary(title)].filter(Boolean).join(" · ");
  const heading=(incoming?"↙ ":"↗ ")+verb+" "+who+(summary?" · "+summary:"");
  return {incoming,system,verb,who,summary,heading};
}

export function handoffPeer(card:HandoffCard,lang:Lang,bots:readonly Bot[],current?:string) {
  const receipt=card.kind==="receipt";
  const device=card.from_kind==="device" || card.to_kind==="device";
  const incoming=device ? card.from_kind==="device" : receipt ? card.from_bot_id!==current || !current :
    Boolean(current && card.to_bot_id===current);
  const id=incoming?card.from_bot_id:card.to_bot_id;
  const bot=device?undefined:bots.find(b=>b.bot_id===id && !b.deleting_at);
  const name=bot?memberDisplayName(bot,lang):(incoming?card.from_name:card.to_name) ||
    (device ? lang==="zh"?"设备":"Device" : lang==="zh"?"派派":"Pai");
  return {...line(lang,!incoming?"out":receipt?card.receipt_source??"unknown":"in",name,card.title),bot,device};
}

export function SessionPreview({session, bots, lang, compact}: {session:Session; bots: readonly Bot[]; lang: Lang; compact?:boolean}) {
  const last = session.messages.at(-1);
  const card = !last?.content.trim() && last?.task_card;
  const summary = (!compact || session.collaboration_id || card) && markdownSummary(session.last_message_preview);
  let label: string;
  if (card) {
    label = handoffPeer(card,lang,bots,session.bot_id).heading;
  } else if (summary && summary !== sessionDisplayTitle(session,lang).trim()) {
    label = summary;
  } else {
    const source = session.source_bot_id && bots.find(b => b.bot_id === session.source_bot_id);
    if (!source) return null;
    label = (lang === "zh" ? "来自 " : "From ") + memberDisplayName(source, lang);
  }
  return <small className="session-source" title={compact ? undefined : label}>{label}</small>;
}

export function ActivityDisclosure({peer,lang,children,openTask,openPeer,stopButton,className="",id}: {
  peer: ReturnType<typeof line> & {bot?: Bot; device?: boolean}; lang: Lang; children: ReactNode;
  openTask?: () => void; openPeer?: () => void; stopButton?: ReactNode; className?: string; id?: string;
}) {
  const {incoming,verb,who,heading,summary}=peer;
  const Arrow=incoming?ArrowDownLeft:ArrowUpRight;
  const Icon=peer.system?Network:peer.device?Laptop:BotIcon;
  const [expanded, setExpanded] = useState(false);
  const card = useRef<HTMLDivElement>(null);
  const before = useRef<number>(null);
  function toggle() {
    before.current = card.current?.getBoundingClientRect().height ?? null;
    setExpanded(!expanded);
  }
  useLayoutEffect(()=>{
    const el = card.current;
    if (!el || before.current == null) return;
    if (expanded) el.scrollIntoView?.({block:"nearest",behavior:"instant"});
    if (!el.animate || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const motion = el.animate([{height:before.current+"px"},{height:el.offsetHeight+"px"}],{duration:180,easing:"ease-out"});
    before.current = null;
    return ()=>motion.cancel();
  },[expanded]);
  return <div ref={card} className={"collaboration-card activity-card " + className} data-card-id={id}>
    <button type="button" className="activity-toggle" aria-expanded={expanded} aria-label={heading} onClick={toggle}>
      <span className="activity-heading" title={heading} data-incoming={incoming}>
        <span className="activity-direction"><Arrow size={16} aria-hidden/>{verb}</span>
        <span className="activity-peer">
          {peer.bot && !peer.system ? <Avatar bot={peer.bot} size={20}/> : <Icon size={18} aria-hidden/>}
          <strong>{who}</strong>
        </span>
        {summary && <span className="activity-subject">{summary}</span>}
      </span>
      <ChevronRight size={14} aria-hidden/>
    </button>
    {expanded && <div className="activity-content">
      {children}
      {(openTask || openPeer || stopButton) && <div className="activity-actions">
        {openPeer && <button type="button" className="collaboration-open" onClick={openPeer}>
          {lang==="zh"?"切到"+who:"Switch to "+who}<ArrowLeftRight size={14} aria-hidden/>
        </button>}
        {openTask && <button type="button" className="activity-task" onClick={openTask}>
          {lang==="zh"?"查看任务详情":"View task details"}<ChevronRight size={14} aria-hidden/>
        </button>}
        {stopButton}
      </div>}
    </div>}
  </div>;
}

export function CollaborationCard({order, bot, lang, select, openTask}: {
  order: Collaboration;
  bot?: Bot;
  lang: Lang;
  select: (session: string) => void;
  openTask?: () => void;
}) {
  const zh = lang === "zh";
  const name = bot ? memberDisplayName(bot, lang) : (zh ? "派派" : "Pai");
  return <ActivityDisclosure peer={{...line(lang,"out",name,order.title),bot}}
    id={order.id} lang={lang} openTask={openTask} openPeer={()=>select(order.target_session_id)}>
    {markdownSummary(order.title)}
  </ActivityDisclosure>;
}
