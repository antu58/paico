import { Check, Loader2 } from "lucide-react";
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
  const label = saving
    ? (lang === "zh" ? "正在保存记忆…" : "Saving memory…")
    : (lang === "zh" ? "已保存记忆" : "Memory saved");
  const summary = !saving ? status.summary : undefined;
  const ariaLabel = summary
    ? (lang === "zh" ? `${label}：${summary}` : `${label}: ${summary}`)
    : label;

  return (
    <span
      className={`memory-save-hint memory-save-hint-${status.status}${status.exiting ? " is-exiting" : ""}`}
      role="status"
      aria-live="polite"
      aria-atomic="true"
      aria-label={ariaLabel}
      title={summary}
      data-memory-save-status={status.status}
    >
      {saving
        ? <Loader2 size={12} strokeWidth={2} className="memory-save-spinner" aria-hidden="true" />
        : <Check size={12} strokeWidth={2.2} className="memory-save-check" aria-hidden="true" />}
      <span>{label}</span>
    </span>
  );
}
