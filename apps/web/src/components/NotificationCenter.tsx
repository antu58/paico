import { useEffect, useRef, useState } from "react";
import { AlertCircle, Bell, CircleCheck, LoaderCircle, X } from "lucide-react";
import type { UserNotification, NotificationToast } from "../api/models";
import { notificationCopy } from "../api/notifications";
import { Popover, Toast } from "./overlays";

export type NotificationCenterProps = {
  lang: "zh" | "en";
  placement?: "above" | "below";
  notifications: readonly UserNotification[];
  deletingBots: ReadonlySet<string>;
  action: (notification: UserNotification, action: "retry" | "dismiss") => Promise<void>;
};

export function NotificationCenter({ lang, placement="below", notifications, deletingBots, action }: NotificationCenterProps) {
  const zh = lang === "zh";
  const label = zh ? "通知中心" : "Notifications";
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<Record<string, "retry" | "dismiss">>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const locks = useRef(new Set<string>());
  const pending = notifications.filter(n => n.status === "pending");
  async function submit(n: UserNotification, kind: "retry" | "dismiss") {
    if (locks.current.has(n.id)) return;
    locks.current.add(n.id);
    setBusy(prev => ({...prev, [n.id]: kind}));
    setErrors(prev => ({...prev, [n.id]: ""}));
    try {
      await action(n, kind);
    } catch (e) {
      setErrors(prev => ({...prev, [n.id]: e instanceof Error ? e.message : String(e)}));
    } finally {
      locks.current.delete(n.id);
      setBusy(prev => { const next = {...prev}; delete next[n.id]; return next; });
    }
  }
  return <>
    <button type="button" ref={anchor} className="icon-button notification-trigger" aria-label={label} aria-description={pending.length ? (zh ? `${pending.length} 条待处理通知` : `${pending.length} pending notifications`) : undefined} title={label} aria-expanded={open} onClick={() => setOpen(v => !v)}>
      <span className="notification-bell"><Bell size={19} strokeWidth={1.5} />{pending.length > 0 && <span className="notification-dot" aria-label={zh ? "有待处理通知" : "Pending notifications"} />}</span>
    </button>
    {open && <Popover anchor={anchor} label={label} placement={placement} className="notification-center" close={() => setOpen(false)}>
      <header className="notification-heading"><strong>{label}</strong><button type="button" className="icon-button" aria-label={zh ? "关闭通知中心" : "Close notifications"} onClick={() => { setOpen(false); anchor.current?.focus(); }}><X size={15} strokeWidth={1.5}/></button></header>
      {pending.length === 0 ? <p className="notification-empty">{zh ? "暂无待处理通知" : "No pending notifications"}</p> : <div className="notification-items">
        {pending.map(n => {
          const submitting = busy[n.id];
          const {title, message} = notificationCopy(n, lang);
          const retrying = n.kind === "bot.delete" && deletingBots.has(n.resource_id);
          return <article className="notification-item" key={n.id}>
            <strong>{title}</strong>
            <p>{message}</p>
            <div className="notification-meta"><time dateTime={n.updated_at}>{new Date(n.updated_at).toLocaleString(zh ? "zh-CN" : "en-US", {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit"})}</time><span>·</span><span>{zh ? `尝试 ${n.attempts} 次` : `${n.attempts} ${n.attempts === 1 ? "attempt" : "attempts"}`}</span></div>
            <div className="notification-actions">
              {n.retry_action && <button className="secondary" disabled={Boolean(submitting) || retrying} onClick={() => void submit(n, "retry")}>{(submitting === "retry" || retrying) && <LoaderCircle size={13} className="notification-spinner" />}{zh ? "重试" : "Retry"}</button>}
              <button className="text-button" disabled={Boolean(submitting) || retrying} onClick={() => void submit(n, "dismiss")}>{submitting === "dismiss" && <LoaderCircle size={13} className="notification-spinner" />}{zh ? "忽略" : "Dismiss"}</button>
            </div>
            {errors[n.id] && <p role="alert" className="notification-error">{errors[n.id]}</p>}
          </article>;
        })}
      </div>}
    </Popover>}
  </>;
}

export type QueuedToast = NotificationToast & {eventId: string; error?: boolean};

export function NotificationToastQueue({ lang, queue, dismiss }: {lang: "zh" | "en"; queue: readonly QueuedToast[]; dismiss: (id: string) => void}) {
  const toast = queue[0];
  const dismissRef = useRef(dismiss);
  dismissRef.current = dismiss;
  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => dismissRef.current(toast.eventId), 2850);
    return () => clearTimeout(timer);
  }, [toast?.eventId]);
  if (!toast) return null;
  const {title, message} = notificationCopy(toast, lang);
  return <Toast key={toast.eventId} className={"notification-toast"+(toast.error?" transfer-error-toast":"")}>{toast.error?<AlertCircle size={18} strokeWidth={1.6}/>:<CircleCheck size={18} strokeWidth={1.6} />}<div><strong>{title}</strong>{message && message !== title && <small>{message}</small>}</div><button type="button" className="icon-button" aria-label={lang === "zh" ? "关闭提示" : "Dismiss toast"} onClick={() => dismiss(toast.eventId)}><X size={15} strokeWidth={1.5}/></button></Toast>;
}
