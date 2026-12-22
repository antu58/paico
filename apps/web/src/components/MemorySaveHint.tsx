import { Check, Info, Loader2 } from "lucide-react";
import type { MemorySaveStatus } from "../api/memorySaveStatus";
import type { Lang } from "../preferences";

export function MemorySaveHint({
  status,
  lang,
}: {
  status: MemorySaveStatus;
  lang: Lang;
}) {
  const saving = status.status === "saving";
  const zh = lang === "zh";
  const count = status.count ?? 1;
  const saved = zh ? `已保存 ${count} 条长期记忆` : `${count} long-term ${count === 1 ? "memory" : "memories"} saved`;
  const label = saving ? (zh ? "正在保存记忆…" : "Saving memory…")
    : status.status === "noop" ? (zh ? "长期记忆未变化" : "No memory changes")
    : status.status === "rejected" ? (zh ? "长期记忆未写入" : "Memory not saved. Check the save conditions.")
    : status.operation === "forget" ? count === 1 ? (zh ? "已移除长期记忆" : "Memory removed")
      : (zh ? `已移除 ${count} 条长期记忆` : `${count} memories removed`)
    : status.operation === "update" ? count === 1 ? (zh ? "已更新长期记忆" : "Memory updated")
      : (zh ? `已更新 ${count} 条长期记忆` : `${count} memories updated`) : saved;


  return (
    <span
      className={`memory-save-hint memory-save-hint-${status.status}${status.exiting ? " is-exiting" : ""}`}
      role="status"
      aria-live="polite"
      aria-atomic="true"
      aria-label={label}
      data-memory-save-status={status.status}
    >
      {saving
        ? <Loader2 size={12} strokeWidth={2} className="memory-save-spinner" aria-hidden="true" />
        : status.status !== "saved" ? <Info size={12} aria-hidden="true" /> : <Check size={12} strokeWidth={2.2} className="memory-save-check" aria-hidden="true" />}
      <span>{label}</span>
    </span>
  );
}
