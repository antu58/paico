import type { Session } from "../api/models";
import { sidebarSessionStatus } from "../api/sessions";

/** One compact status indicator, ordered by attention, activity and unread state. */
export function SessionStatusRing({ session, hideRunning, compact, lang = "zh" }: {
  session: Pick<Session, "status" | "needs_you" | "unread_count" | "collaboration_needs_you" | "collaboration_unread" | "background_running" | "active_turn_id">;
  hideRunning?: boolean;
  compact?: boolean;
  lang?: "zh" | "en";
}) {
  const status = sidebarSessionStatus(session);
  if (hideRunning && status === "running") return null;
  const labels = {
    running: { zh: "进行中", en: "Running" },
    attention: { zh: "需要你", en: "Needs you" },
    "complete-unread": { zh: "完成（未读）", en: "Completed (unread)" },
    "complete-read": { zh: "已完成", en: "Completed" },
  };
  const label = labels[status][lang];
  return (
    <svg className={`session-status-ring ${status}`} data-status={status} width="15" height="15" viewBox="0 0 16 16" role="img" aria-label={label}>
      <title>{label}</title>
      {status==="running" && session.unread_count>0 && <>
        <desc>{lang==="zh"?"有未读消息":"Unread messages"}</desc>
        {!compact && <circle cx="8" cy="8" r="2" fill="var(--status-complete)"/>}
      </>}
      {compact && status==="complete-unread" ? <circle cx="8" cy="8" r="3.75" fill="currentColor"/> :
       compact && status==="attention" ? <g fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round">
         <circle cx="8" cy="8" r="6.5"/><path d="M8 4.8v3.5M8 11h0"/>
       </g> : <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" strokeWidth="1.7" pathLength="100" strokeDasharray={status === "running" ? "68 32" : status === "attention" ? "75 25" : undefined} strokeLinecap="round" transform="rotate(-90 8 8)" />}
    </svg>
  );
}
