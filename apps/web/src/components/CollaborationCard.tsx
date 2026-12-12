import { useState } from "react";
import { Bot as BotIcon, Check, Minus, X } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, CollaborationStatus } from "../api/models";
import type { Lang } from "../preferences";
import { Avatar } from "./ui";
import { DialogActions, Modal } from "./overlays";

const labels: Record<CollaborationStatus, Record<Lang, string>> = {
  queued: {zh: "排队中", en: "Queued"},
  running: {zh: "进行中", en: "Running"},
  waiting_user: {zh: "去确认", en: "Review"},
  completed: {zh: "已完成", en: "Completed"},
  failed: {zh: "失败", en: "Failed"},
  canceled: {zh: "已取消", en: "Canceled"},
};

export function TaskStatus({status, label}: {status: CollaborationStatus; label: string}) {
  return <span className="task-status" data-status={status}>
    {status === "completed" ? <Check size={14} aria-hidden/> :
     status === "canceled" ? <Minus size={13} aria-hidden/> :
     <i className="task-status-mark" aria-hidden/>}{label}
  </span>;
}

export function SessionSource({sourceId, bots, lang}: {sourceId?: string | null; bots: readonly Bot[]; lang: Lang}) {
  const source = sourceId && bots.find(b => b.bot_id === sourceId);
  if (!source) return null;
  return <small className="session-source">{lang === "zh" ? "来自 " : "From "}{memberDisplayName(source, lang)}</small>;
}

export function CollaborationCard({order, bot, lang, select, cancel}: {
  order: Collaboration;
  bot?: Bot;
  lang: Lang;
  select: (session: string) => void;
  cancel: (id: string) => Promise<boolean>;
}) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const zh = lang === "zh";
  const name = bot ? memberDisplayName(bot, lang) : (zh ? "派派" : "Pai");
  const cancelLabel = zh ? "取消协作" : "Cancel collaboration";
  const canCancel = ["queued", "running", "waiting_user"].includes(order.status);
  const note = order.status === "failed" ? order.result_summary || order.error_message :
    order.status === "completed" ? order.result_summary : order.progress_note;
  async function confirmCancel() {
    if (busy) return;
    setBusy(true);
    try { if (await cancel(order.id)) setConfirming(false); }
    finally { setBusy(false); }
  }
  return <div className="collaboration-card" data-status={order.status}>
    <button className="collaboration-open" type="button" onClick={() => select(order.target_session_id)}>
      <span className="collaboration-header">
        {bot ? <Avatar bot={bot} size={24}/> : <BotIcon size={18} aria-hidden/>}
        <strong className="collaboration-name">{name}</strong>
        <span className="collaboration-title" title={order.title}>{order.title}</span>
        <TaskStatus status={order.status} label={labels[order.status][lang]}/>
      </span>
      {note && <span className="collaboration-note">{note}</span>}
    </button>
    {canCancel && <button type="button" className="collaboration-cancel" title={cancelLabel}
      aria-label={cancelLabel} onClick={() => setConfirming(true)}><X size={13}/></button>}
    {canCancel && confirming && <Modal title={zh ? "取消这项协作？" : "Cancel this collaboration?"}
      closeLabel={zh ? "关闭" : "Close"} close={() => setConfirming(false)} dismissible={!busy}>
      <p>{zh ? "接单会话和相关设备任务也会停止。" : "The receiving chat and its linked device tasks will stop."}</p>
      <DialogActions>
        <button className="secondary" disabled={busy} onClick={() => setConfirming(false)}>{zh ? "保留协作" : "Keep collaboration"}</button>
        <button className="danger" disabled={busy} onClick={() => void confirmCancel()}>{cancelLabel}</button>
      </DialogActions>
    </Modal>}
  </div>;
}
