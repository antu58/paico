import type { SidebarSessionStatus } from "../api/sessions";

// The row button announces the same status. Keep its title aligned even when blank.
export function SessionStatusRing({ status }: { status: SidebarSessionStatus }) {
  if (status === "complete-read") return <span className="session-status-ring" aria-hidden/>;
  return (
    <svg className={`session-status-ring ${status}`} data-status={status} width="15" height="15" viewBox="0 0 16 16" aria-hidden>
      {status === "complete-unread" ? <circle cx="8" cy="8" r="3.75" fill="currentColor"/> :
       status === "attention" ? <g fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round">
         <circle cx="8" cy="8" r="6.5"/><path d="M8 4.8v3.5M8 11h0"/>
       </g> : <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" strokeWidth="1.7"
         pathLength="100" strokeDasharray="68 32" strokeLinecap="round" transform="rotate(-90 8 8)" />}
    </svg>
  );
}
