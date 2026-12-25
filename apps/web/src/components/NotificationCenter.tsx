import { useLayoutEffect, useRef, useState, type RefObject } from "react";
import { Bell, LoaderCircle, X } from "lucide-react";
import type { AttentionEntry } from "../api/attention";
import type { UserNotification } from "../api/models";
import { notificationCopy } from "../api/notifications";
import { UpdateCard, useAppUpdate } from "./AppUpdate";
import { Popover } from "./overlays";

import { useToast } from "./Toast";

export type NotificationCenterProps = {
  lang: "zh" | "en";
  standalone?:boolean;
  open: boolean;
  setOpen: (open:boolean)=>void;
  page?:{ref:RefObject<HTMLElement|null>;scrollTop:number};
  placement?: "above" | "below";
  notifications: readonly UserNotification[];
  decisions?:AttentionEntry[];
  openDecision?:(entry:AttentionEntry)=>void;
  deletingBots: ReadonlySet<string>;
  action: (notification: UserNotification, action: "retry" | "dismiss") => Promise<void>;
};

export function NotificationCenter({ lang, standalone, open, setOpen, page, placement="below", notifications, deletingBots, action, decisions=[],openDecision }: NotificationCenterProps) {
  const zh = lang === "zh";
  const label = zh ? "通知中心" : "Notifications";
  const anchor = useRef<HTMLButtonElement>(null);
  const [busy, setBusy] = useState<Record<string, "retry" | "dismiss">>({});
  const {show} = useToast();
  const locks = useRef(new Set<string>());
  const pending = notifications.filter(n => n.status === "pending");
  const update = useAppUpdate(page ? undefined : setOpen);
  useLayoutEffect(()=>{
    const list=page?.ref.current;
    if(!standalone || !list || !page)return;
    list.scrollTop=page.scrollTop;
    return ()=>{page.scrollTop=list.scrollTop};
  },[standalone,page]);
  const candidate = update?.release ?? update?.manual;
  const count=pending.length+decisions.length+Number(Boolean(candidate));
  async function submit(n: UserNotification, kind: "retry" | "dismiss") {
    if (locks.current.has(n.id)) return;
    locks.current.add(n.id);
    setBusy(prev => ({...prev, [n.id]: kind}));
    try {
      await action(n, kind);
    } catch {
      show(zh ? "无法更新通知，请重试。" : "Could not update the notification. Try again.", {tone:"error"});
    } finally {
      locks.current.delete(n.id);
      setBusy(prev => { const next = {...prev}; delete next[n.id]; return next; });
    }
  }
  const content=<>
      {count === 0 ? <p className="notification-empty">{zh ? "暂无待处理通知" : "No pending notifications"}</p> : <div className="notification-items">
        {update && candidate && <UpdateCard state={update} zh={zh}/>}
        {decisions.map(entry=><button className="notification-item" key={entry.key} onClick={()=>{setOpen(false);openDecision?.(entry)}}>
          <strong>{zh?"待你处理":"Needs You"}</strong><span>{entry.title}</span>
        </button>)}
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
          </article>;
        })}
      </div>}
  </>;
  if(standalone)return <section className="notification-page" ref={page?.ref} tabIndex={-1}>
    <h1>{zh?"通知":"Notifications"}</h1>{content}
  </section>;
  return <>
    <button type="button" ref={anchor} className="icon-button notification-trigger" aria-label={label} aria-description={count ? (zh ? `${count} 条待处理通知` : `${count} pending notifications`) : undefined} title={label} aria-expanded={page ? undefined : open} aria-current={page && "page"} onClick={() => page ? page.ref.current?.focus({preventScroll:true}) : setOpen(!open)}>
      <span className="notification-bell"><Bell size={19} strokeWidth={1.5} />{count > 0 && <span className="notification-dot" aria-label={zh ? "有待处理通知" : "Pending notifications"} />}</span>
    </button>
    {!page && open && <Popover anchor={anchor} label={label} placement={placement} className="notification-center" close={() => setOpen(false)}>
      <header className="notification-heading"><strong>{label}</strong><button type="button" className="icon-button" aria-label={zh ? "关闭通知中心" : "Close notifications"} onClick={() => { setOpen(false); anchor.current?.focus(); }}><X size={15} strokeWidth={1.5}/></button></header>
      {content}
    </Popover>}
  </>;
}
