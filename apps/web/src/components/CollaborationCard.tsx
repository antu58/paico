import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, HandoffCard, ReceiptSource, Session } from "../api/models";
import { sessionDisplayTitle } from "../api/sessions";
import type { Lang } from "../preferences";
import { markdownSummary } from "./markdownSummary";

export function handoffText(lang:Lang, direction:"out"|"in"|ReceiptSource, name:string, title?:string|null) {
  const zh=lang==="zh";
  const action = direction==="out" ? zh?`→ 向 ${name} 发起请求`:`→ Request to ${name}`
    : direction==="in" ? zh?`← 收到 ${name} 的请求`:`← Request from ${name}`
    : direction==="reply" ? zh?`← 收到 ${name} 的回执`:`← Reply from ${name}`
    : direction==="dispatch" ? zh?"← 收到调度反馈":"← Dispatch feedback"
    : zh?"← 收到反馈":"← Feedback";
  return [action, direction==="dispatch" || direction==="unknown" ? name : "", markdownSummary(title)].filter(Boolean).join(" · ");
}

export function cardHeading(card:HandoffCard, lang:Lang, bots:readonly Bot[], current?:string) {
  const direction = card.kind==="receipt" ? card.receipt_source ?? "unknown" : card.to_bot_id && card.to_bot_id===current ? "in" : "out";
  const from=direction!=="out", id=from?card.from_bot_id:card.to_bot_id;
  const peer=id && bots.find(b=>b.bot_id===id);
  const device=(from?card.from_kind:card.to_kind)==="device";
  const name=peer?memberDisplayName(peer,lang):(from?card.from_name:card.to_name) ||
    (device ? lang==="zh"?"设备":"Device" : lang==="zh"?"派派":"Pai");
  return handoffText(lang,direction,name,card.title);
}

export function SessionPreview({session, bots, lang, compact}: {session:Session; bots: readonly Bot[]; lang: Lang; compact?:boolean}) {
  const last = session.messages.at(-1);
  const card = !last?.content.trim() && last?.task_card;
  const summary = (!compact || session.collaboration_id || card) && markdownSummary(session.last_message_preview);
  let label: string;
  if (card) {
    label = cardHeading(card,lang,bots,session.bot_id);
  } else if (summary && summary !== sessionDisplayTitle(session,lang).trim()) {
    label = summary;
  } else {
    const source = session.source_bot_id && bots.find(b => b.bot_id === session.source_bot_id);
    if (!source) return null;
    label = (lang === "zh" ? "来自 " : "From ") + memberDisplayName(source, lang);
  }
  return <small className="session-source" title={compact ? undefined : label}>{label}</small>;
}

export function ActivityDisclosure({heading, lang, children, openTask, stopButton, className="", id}: {
  heading: string; lang: Lang; children: ReactNode;
  openTask?: () => void; stopButton?: ReactNode; className?: string; id?: string;
}) {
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
    <button type="button" className="activity-toggle" aria-expanded={expanded} onClick={toggle}>
      <span className="activity-heading" title={heading}>{heading}</span>
      <ChevronDown size={14} aria-hidden/>
    </button>
    {expanded && <div className="activity-content">
      {children}
      {(openTask || stopButton) && <div className="activity-actions">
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
  const note = markdownSummary(order.status === "failed" ? order.result_summary || order.error_message :
    order.status === "completed" ? order.result_summary : order.progress_note);
  const title = markdownSummary(order.title);
  return <ActivityDisclosure heading={handoffText(lang,"out",name,title)}
    id={order.id} lang={lang} openTask={openTask}>
    <strong>{title}</strong>
    {note && <span>{note}</span>}
    <button className="collaboration-open" type="button" onClick={() => select(order.target_session_id)}>
      {zh?"查看协作会话":"View conversation"}
    </button>
  </ActivityDisclosure>;
}
