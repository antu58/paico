import { useCallback, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { Bell, LoaderCircle } from "lucide-react";
import type { AttentionEntry } from "../api/attention";
import type { UserNotification } from "../api/models";
import { notificationCopy } from "../api/notifications";
import { UpdateCard, useAppUpdate } from "./AppUpdate";
import { RailMenu } from "./RailMenu";
import { RiverEmpty } from "./RiverEmpty";
import { Modal } from "./overlays";

import { useToast } from "./Toast";

export type NotificationCenterProps = {
  lang: "zh" | "en";
  standalone?:boolean;
  open: boolean;
  setOpen: (open:boolean)=>void;
  page?:{ref:RefObject<HTMLElement|null>;scrollTop:number};
  notifications: readonly UserNotification[];
  decisions?:AttentionEntry[];
  openDecision?:(entry:AttentionEntry)=>void;
  deletingBots: ReadonlySet<string>;
  action: (notification: UserNotification, action: "retry" | "dismiss") => Promise<void>;
};

export function NotificationCenter({ lang, standalone, open, setOpen, page, notifications, deletingBots, action, decisions=[],openDecision }: NotificationCenterProps) {
  const zh = lang === "zh";
  const label = zh ? "通知中心" : "Notifications";
  const [selection,select] = useState<string>();
  const [busy, setBusy] = useState<Record<string, "retry" | "dismiss">>({});
  const {show} = useToast();
  const locks = useRef(new Set<string>());
  const pending = notifications.filter(n => n.status === "pending");
  const showUpdate = useCallback(()=>{select("update");setOpen(true)},[setOpen]);
  const update = useAppUpdate(page ? undefined : showUpdate);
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
  function entry(n:UserNotification) {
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
  }
  const current=pending.find(n=>"notice:"+n.id===selection);
  const release=update && candidate && <UpdateCard state={update} zh={zh}/>;
  const detail = current ? entry(current) : selection==="update" && release;
  useLayoutEffect(() => {
    if (!open) select(undefined);
    else if (selection && !detail) setOpen(false);
  },[selection, open, !!detail, setOpen]);
  const content=count===0 ? <RiverEmpty scene="drift" title={zh?"暂无待处理通知":"No pending notifications"}/> : <>
    {standalone ? release : candidate && <button className="notification-item" onClick={()=>select("update")}>
      <strong>{zh?"客户端更新":"Client update"}</strong><span>{candidate.label}</span>
    </button>}
    {decisions.map(item=><button className="notification-item" key={item.key} onClick={()=>{setOpen(false);openDecision?.(item)}}>
      <strong>{zh?"待你处理":"Needs You"}</strong><span>{item.title}</span>
    </button>)}
    {standalone ? pending.map(entry) : pending.map(n=>{
      const {title,message}=notificationCopy(n,lang);
      return <button className="notification-item" key={n.id} onClick={()=>select("notice:"+n.id)}>
        <strong>{title}</strong><span>{message}</span>
      </button>
    })}
  </>;
  if(standalone)return <section className="notification-page" ref={page?.ref} tabIndex={-1}>
    <h1>{zh?"通知":"Notifications"}</h1><div className="notification-items">{content}</div>
  </section>;
  const icon=<span className="notification-bell"><Bell size={19} strokeWidth={1.5}/>{count>0&&<span className="notification-dot" aria-label={zh?"有待处理通知":"Pending notifications"}/>}</span>;
  const description=count ? (zh ? String(count)+" 条待处理通知" : String(count)+" pending notifications") : undefined;
  const className="icon-button notification-trigger";
  if(page)return <button type="button" className={className} aria-label={label} title={label} aria-description={description}
    aria-current="page" onClick={()=>page.ref.current?.focus({preventScroll:true})}>{icon}</button>;
  return <>
    <RailMenu label={label} icon={icon} className={className} title={label} description={description}
      menuClass="notification-center" open={open && !selection} setOpen={setOpen}>
      <header className="notification-heading">{label}</header>
      <div className="notification-items">{content}</div>
    </RailMenu>
    {open && detail && <Modal title={label} className="notification-center" closeLabel={zh?"关闭":"Close"}
      dismissible={!current || !busy[current.id]} close={()=>setOpen(false)}>{detail}</Modal>}
  </>;
}
