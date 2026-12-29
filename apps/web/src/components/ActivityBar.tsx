import { useLayoutEffect, useRef, useState } from "react";
import { ChevronDown, LoaderCircle, X } from "lucide-react";
import type { Bot } from "../api/models";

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

export function ActivityBar({items, queue, lang, disabled, children}: {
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
  const [pending, setPending] = useState(new Set<string>());
  const previous = useRef(new Set<string>());
  const rows = items.filter(i => i.kind === active);
  const expanded = active === "queue" ? queue.length > 0 : rows.length > 0;
  useLayoutEffect(() => {
    if (queue.some(q => !previous.current.has(q.id))) select("queue");
    else if (active && !expanded) select(null);
    previous.current = new Set(queue.map(q => q.id));
  }, [active, expanded, queue]);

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
        return <button type="button" key={kind} className="running-bookmark" data-kind={kind}
          onMouseDown={event => event.preventDefault()} aria-expanded={active === kind}
          onClick={() => select(active === kind ? null : kind)}>
          {kind !== "queue" && <LoaderCircle className="worker-decision-spinner" size={12} aria-hidden/>}
          {labels[kind]} · {count}<ChevronDown className="runtime-chevron" size={11} aria-hidden/>
        </button>;
      })}
    </div>
  </div>;
}
