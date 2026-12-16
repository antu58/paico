import { Bot as BotIcon, Check, Minus } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, CollaborationStatus } from "../api/models";
import type { Lang } from "../preferences";
import { Avatar } from "./ui";
import { markdownSummary } from "./markdownSummary";

const labels: Record<CollaborationStatus, Record<Lang, string>> = {
  queued: {zh: "排队中", en: "Queued"},
  running: {zh: "进行中", en: "Running"},
  waiting_user: {zh: "去确认", en: "Review"},
  completed: {zh: "已完成", en: "Completed"},
  failed: {zh: "失败", en: "Failed"},
  canceled: {zh: "已取消", en: "Canceled"},
};

export function TaskStatus({status, lang, device = false}: {status: string; lang: Lang; device?: boolean}) {
  const normalized = cardStatus(status);
  const label = normalized === "unknown" ? (lang === "zh" ? "未知状态" : "Unknown status") :
    device && normalized === "waiting_user" ? (lang === "zh" ? "等待你确认" : "Waiting for you") :
    device && normalized === "running" && lang === "zh" ? "执行中" : labels[normalized][lang];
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

export function CollaborationCard({order, bot, lang, select}: {
  order: Collaboration;
  bot?: Bot;
  lang: Lang;
  select: (session: string) => void;
}) {
  const zh = lang === "zh";
  const name = bot ? memberDisplayName(bot, lang) : (zh ? "派派" : "Pai");
  const note = markdownSummary(order.status === "failed" ? order.result_summary || order.error_message :
    order.status === "completed" ? order.result_summary : order.progress_note);
  return <div className="collaboration-card" data-status={order.status}>
    <button className="collaboration-open" type="button" onClick={() => select(order.target_session_id)}>
      <span className="collaboration-header">
        {bot ? <Avatar bot={bot} size={24}/> : <BotIcon size={18} aria-hidden/>}
        <strong className="collaboration-name">{name}</strong>
        <span className="collaboration-title" title={order.title}>{order.title}</span>
        {!(order.status === "running" && note) && <TaskStatus status={order.status} lang={lang}/>}
      </span>
      {note && <span className="collaboration-note">{note}</span>}
    </button>
  </div>;
}
