import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowLeftRight, Bot as BotIcon, ChevronRight, Focus, Laptop, Network } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, HandoffCard, ReceiptSource, Session, SkiffApi, Task } from "../api/models";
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
  const heading=verb+" "+who+(summary?" · "+summary:"");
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
  const summary = (!compact || session.collaboration_id || session.handoff_preview) && markdownSummary(session.last_message_preview);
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

export type ActivityTarget = {
  id:string; tasks: Task[]; taskId?: string; revision?: number;
  load?: SkiffApi["listWorkspaceTasks"];
  open: (task:Task,id:string)=>void;
};

// A dispatch notice can have a different message ID from the activity it describes.
export function handoffActivity(task:Task,id:string) {
  const matches=task.activities.filter(a=>a.id===id);
  const a=matches[0];
  return id.trim() && matches.length===1 && (a.activity_id??a.id)===id && (a.task_id??task.id)===task.id &&
    ["device_run","collaboration","receipt"].includes(a.activity_type) ? a : undefined;
}

export function ActivityDisclosure({peer,lang,children,activity,locate,openPeer,stopButton,className="",id}: {
  peer: ReturnType<typeof line> & {bot?: Bot; device?: boolean}; lang: Lang; children: ReactNode;
  activity?: ActivityTarget; locate?: () => void; openPeer?: () => void; stopButton?: ReactNode; className?: string; id?: string;
}) {
  const {verb,who,heading,summary}=peer;
  const Icon=peer.system?Network:peer.device?Laptop:BotIcon;
  const [expanded, setExpanded] = useState(false);
  const [past,setPast]=useState<Task>();
  const {id:activityId,tasks,taskId,load,revision}=activity??{};
  const matches=expanded && tasks ? tasks.filter(t=>taskId?t.id===taskId:t.activities.some(a=>a.id===activityId)) : [];
  const task=matches.length===1?matches[0]:undefined;
  useEffect(()=>{
    if (!expanded || matches.length || !taskId || !activityId?.trim() || !load) return;
    const request=new AbortController();
    void load(request.signal,taskId).then(({tasks})=>{
      if (!request.signal.aborted) setPast(tasks.find(t=>t.id===taskId));
    }).catch(()=>{if (!request.signal.aborted) setPast(undefined)});
    return ()=>{request.abort();setPast(undefined)};
  },[expanded,matches.length,taskId,activityId,load,revision]);
  const target=matches.length?task:past?.id===taskId?past:undefined;
  const openActivity=expanded && activity && target && handoffActivity(target,activity.id)
    ? ()=>activity.open(target,activity.id) : undefined;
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
      <span className="activity-heading" title={heading}>
        <span className="activity-direction">{verb}</span>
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
      {(locate || openActivity || openPeer || stopButton) && <div className="activity-actions">
        {locate && <button type="button" className="activity-locate" onClick={locate}>
          <Focus size={15} aria-hidden/>{lang==="zh"?"定位原消息":"Locate original message"}
        </button>}
        {openActivity && <button type="button" className="activity-task" onClick={openActivity}>
          {lang==="zh"?"查看动态详情":"View activity details"}<ChevronRight size={14} aria-hidden/>
        </button>}
        {openPeer && <button type="button" className="collaboration-open" onClick={openPeer}>
          {lang==="zh"?"切到"+who:"Switch to "+who}<ArrowLeftRight size={14} aria-hidden/>
        </button>}
        {stopButton}
      </div>}
    </div>}
  </div>;
}

export function CollaborationCard({order, bot, lang, select, activity}: {
  order: Collaboration;
  bot?: Bot;
  lang: Lang;
  select: (session: string) => void;
  activity?: ActivityTarget;
}) {
  const zh = lang === "zh";
  const name = bot ? memberDisplayName(bot, lang) : (zh ? "派派" : "Pai");
  return <ActivityDisclosure peer={{...line(lang,"out",name,order.title),bot}}
    id={order.id} lang={lang} activity={activity} openPeer={()=>select(order.target_session_id)}>
    {markdownSummary(order.title)}
  </ActivityDisclosure>;
}
