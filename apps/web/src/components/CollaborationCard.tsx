import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Bot as BotIcon, Check, ChevronDown, ChevronRight, Minus } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, CollaborationStatus } from "../api/models";
import type { Lang } from "../preferences";
import { Avatar } from "./ui";
import { markdownSummary } from "./markdownSummary";

const labels: Record<CollaborationStatus, Record<Lang, string>> = {
  queued: {zh: "排队中", en: "Queued"},
  running: {zh: "协作中", en: "Collaborating"},
  waiting_user: {zh: "去确认", en: "Review"},
  completed: {zh: "已完成", en: "Completed"},
  failed: {zh: "失败", en: "Failed"},
  canceled: {zh: "已取消", en: "Canceled"},
};

export function TaskStatus({status, lang, device = false}: {status: string; lang: Lang; device?: boolean}) {
  const normalized = cardStatus(status);
  const label = normalized === "unknown" ? (lang === "zh" ? "未知状态" : "Unknown status") :
    device && normalized === "waiting_user" ? (lang === "zh" ? "等待你确认" : "Waiting for you") :
    device && normalized === "running" ? (lang === "zh" ? "执行中" : "Running") : labels[normalized][lang];
  return <span className="task-status" data-status={normalized}>
    {normalized === "completed" ? <Check size={14} aria-hidden/> :
     normalized === "canceled" ? <Minus size={13} aria-hidden/> :
     <i className="task-status-mark" aria-hidden/>}{label}
  </span>;
}

export function cardStatus(status: string): CollaborationStatus | "unknown" {
  switch (status) {
    case "succeeded": return "completed";
    case "cancelled": return "canceled";
    case "queued": case "running": case "waiting_user": case "completed": case "failed": case "canceled":
      return status;
    default: return "unknown";
  }
}

export function SessionSource({sourceId, bots, lang}: {sourceId?: string | null; bots: readonly Bot[]; lang: Lang}) {
  const source = sourceId && bots.find(b => b.bot_id === sourceId);
  if (!source) return null;
  return <small className="session-source">{lang === "zh" ? "来自 " : "From "}{memberDisplayName(source, lang)}</small>;
}

export function ActivityDisclosure({icon, heading, status, lang, children, device, openTask, stopButton, className="", id, progress}: {
  icon: ReactNode; heading: string; status: string; lang: Lang; children: ReactNode; device?: boolean;
  openTask?: () => void; stopButton?: ReactNode; className?: string; id?: string; progress?: number;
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
  return <div ref={card} className={"collaboration-card activity-card " + className} data-card-id={id} data-status={cardStatus(status)}>
    <button type="button" className="activity-toggle" aria-expanded={expanded} onClick={toggle}>
      {icon}
      <span className="activity-heading" title={heading}>{heading}</span>
      <TaskStatus {...{status,lang,device}}/>
      <ChevronDown size={14} aria-hidden/>
    </button>
    {progress != null && status==="running" && <progress className="progress" max={100} value={progress}
      aria-label={lang==="zh"?"任务进度":"Task progress"}>{progress}%</progress>}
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
  return <ActivityDisclosure icon={bot ? <Avatar bot={bot} size={16}/> : <BotIcon size={16} aria-hidden/>}
    heading={[(zh?"交办给 ":"Delegated to ")+name,title].filter(Boolean).join(" · ")}
    id={order.id} status={order.status} lang={lang} openTask={openTask}>
    <strong>{title}</strong>
    {note && <span>{note}</span>}
    <button className="collaboration-open" type="button" onClick={() => select(order.target_session_id)}>
      {zh?"查看协作会话":"View conversation"}
    </button>
  </ActivityDisclosure>;
}
