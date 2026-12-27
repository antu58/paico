import { useLayoutEffect, useRef, useState } from "react";
import { Bot as BotIcon, ChevronDown, ChevronRight, Laptop, LoaderCircle, X } from "lucide-react";
import type { Bot } from "../api/models";
import { DialogSurface } from "./overlays";
import { Avatar } from "./ui";

type BackgroundActivity = {
  kind: "device" | "collaboration";
  name: string;
  status: string;
  peer?: Bot;
  title: string;
  open?: () => void;
};

export type Activity = {
  id: string;
  stop: () => Promise<unknown>;
} & BackgroundActivity;

type QueueEntry = {
  id: string;
  title: string;
  source?: React.ReactNode;
  pending: boolean;
  action?: (type: "session.queue.cancel" | "session.queue.interrupt") => void;
};

export function ActivityBar({items, queue, lang, disabled, children, phone}: {
  phone: boolean;
  children?: React.ReactNode;
  items: Activity[];
  queue: QueueEntry[];
  lang: "zh" | "en";
  disabled: boolean;
}) {
  const zh = lang === "zh";
  const labels = {
    queue: zh ? "排队中" : "Queued",
    device: zh ? "设备运行中" : "Devices running",
    collaboration: zh ? "协作中" : "Collaborating",
  };
  type Panel = keyof typeof labels;
  const [active, select] = useState<Panel | null>(queue.length ? "queue" : null);
  const [sheet, setSheet] = useState(false);
  const [pending, setPending] = useState(new Set<string>());
  const previous = useRef(new Set<string>());
  const rows = phone ? [] : items.filter(i => i.kind === active);
  const expanded = active === "queue" ? queue.length > 0 : rows.length > 0;
  useLayoutEffect(() => {
    if (!phone || !items.length) setSheet(false);
    if (queue.some(q => !previous.current.has(q.id))) select("queue");
    else if (active && !expanded) select(null);
    previous.current = new Set(queue.map(q => q.id));
  }, [active, expanded, queue, phone, items.length]);

  function stop(item: Activity) {
    const id = item.kind + ":" + item.id;
    const label = item.kind === "device" ? (zh ? `停止 ${item.name} 执行` : `Stop ${item.name} execution`)
      : (zh ? `停止与${item.name}的协作` : `Stop collaboration with ${item.name}`);
    return <button type="button" className="runtime-stop" title={label} aria-label={label} disabled={disabled || pending.has(id)}
      onClick={async () => {
        setPending(old => new Set(old).add(id));
        try { await item.stop(); }
        finally { setPending(old => { const next = new Set(old); next.delete(id); return next; }); }
      }}><span aria-hidden /></button>;
  }

  return <div className="session-runtime">
    {phone && sheet && items.length > 0 && <RunningSheet zh={zh} close={() => setSheet(false)}>
      {(["device", "collaboration"] as const).map(kind => {
        const group = items.filter(item => item.kind === kind);
        if (!group.length) return null;
        const device = kind === "device";
        return <section key={kind}>
          <h3>{device ? (zh ? "设备执行" : "Device execution") : (zh ? "派派协作" : "Pai collaboration")}</h3>
          <div className="running-card">{group.map(item => {
            const status = item.status === "queued" ? labels.queue : device ? (zh ? "执行中" : "Running") : labels.collaboration;
            return <div key={item.id} className="running-worker-row" data-kind={kind}>
              <button type="button" className="running-link" disabled={!item.open} onClick={() => { setSheet(false); item.open?.(); }}>
                {device ? <Laptop size={24} aria-hidden/> : item.peer ? <Avatar bot={item.peer} size={24}/> : <BotIcon size={24} aria-hidden/>}
                <span><span className="running-title">{item.title}</span><small>{item.name} · {status}</small></span>
                <ChevronRight size={14} aria-hidden/>
              </button>
              {stop(item)}
            </div>;
          })}</div>
        </section>;
      })}
    </RunningSheet>}
    {expanded && <div className="runtime-panel">
      {rows.map(item => {
        const title = <><strong>{item.name}</strong> · {item.title}</>;
        return <div className="running-worker-row" data-kind={item.kind} key={item.id}>
          <LoaderCircle className="worker-decision-spinner" size={12} aria-hidden/>
          {item.open ? <button type="button" className="runtime-title" title={item.name + " · " + item.title} onClick={item.open}>{title}</button>
            : <span className="runtime-title">{title}</span>}
          {stop(item)}
        </div>;
      })}
      {active === "queue" && queue.map(q => <div className="queued-turn" data-message-id={q.id} key={q.id}>
        <span aria-hidden>↳</span>{q.source}<span className="runtime-title" title={q.title}>{q.title}</span>
        {q.action && <div className="queue-actions">
          <button disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.interrupt")}>{zh?"引导":"Steer"}</button>
          <button aria-label={zh?"取消排队":"Cancel queued message"} disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.cancel")}><X size={14}/></button>
        </div>}
      </div>)}
    </div>}
    <div className="runtime-tabs">
      {children}
      {(Object.keys(labels) as Panel[]).map(kind => {
        const count = kind === "queue" ? queue.length : items.filter(i => i.kind === kind).length;
        if (!count) return null;
        const opensSheet = phone && kind !== "queue";
        return <button type="button" key={kind} className="running-bookmark" data-kind={kind}
          aria-haspopup={opensSheet ? "dialog" : undefined}
          onMouseDown={event => { if (opensSheet && document.activeElement instanceof HTMLTextAreaElement) event.preventDefault(); }}
          aria-expanded={opensSheet ? undefined : active === kind} onClick={() => {
            if (opensSheet) setSheet(true);
            else select(active === kind ? null : kind);
          }}>
          {kind !== "queue" && <LoaderCircle className="worker-decision-spinner" size={12} aria-hidden/>}
          {labels[kind]} · {count}<ChevronDown className="runtime-chevron" size={11} aria-hidden/>
        </button>;
      })}
    </div>
  </div>;
}

function RunningSheet({zh, close, children}: {zh: boolean; close: () => void; children: React.ReactNode}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const start = useRef(0);
  const title = zh ? "正在运行" : "Running";
  return <DialogSurface className="running-sheet" surfaceRef={dialog} label={title} close={close}>
    <header onPointerDown={event => {
      if (!event.isPrimary || event.button !== 0 || (event.target as Element).closest("button")) return;
      event.currentTarget.setPointerCapture(event.pointerId);
      start.current = event.clientY;
    }} onPointerMove={event => {
      if (event.currentTarget.hasPointerCapture(event.pointerId))
        dialog.current!.style.translate = "0 " + Math.max(0, event.clientY - start.current) + "px";
    }} onPointerUp={event => {
      if (!event.currentTarget.hasPointerCapture(event.pointerId)) return;
      if (event.clientY - start.current >= 60) close();
      else if (start.current - event.clientY >= 40) dialog.current!.classList.add("expanded");
    }} onLostPointerCapture={() => { if (dialog.current) dialog.current.style.translate = ""; }}>
      <h2>{title}</h2>
      <button type="button" aria-label={zh ? "关闭" : "Close"} onClick={close}><X size={18}/></button>
    </header>
    <div className="running-groups">{children}</div>
  </DialogSurface>;
}
