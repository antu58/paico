import { useEffect, useState } from "react";
import { LoaderCircle, X } from "lucide-react";


export type Activity = {
  kind: "reply" | "device" | "collaboration";
  id: string;
  title: string;
  open?: () => void;
  stop: () => Promise<unknown>;
};

type QueueEntry = {
  id: string;
  title: string;
  source?: React.ReactNode;
  pending: boolean;
  action?: (type: "session.queue.cancel" | "session.queue.interrupt") => void;
};

export function ActivityBar({items, queue, lang, disabled}: {
  items: Activity[];
  queue: QueueEntry[];
  lang: "zh" | "en";
  disabled: boolean;
}) {
  const zh = lang === "zh";
  const reply = items.some(i => i.kind === "reply");
  const thinking = reply || queue.length > 0;
  const [active, select] = useState<Activity["kind"] | null>(thinking ? "reply" : null);
  const [pending, setPending] = useState(new Set<string>());
  useEffect(() => { select(thinking ? "reply" : null); }, [thinking]);
  const rows = items.filter(i => i.kind === active);
  const expanded = rows.length > 0 || (active === "reply" && queue.length > 0);
  useEffect(() => { if (active && !expanded) select(thinking ? "reply" : null); }, [active, expanded, thinking]);
  const labels = {
    reply: reply ? (zh ? "思考中" : "Thinking") + (queue.length ? " · " + queue.length + (zh ? " 排队" : " queued") : "")
      : (zh ? "队列 · " : "Queue · ") + queue.length,
    device: zh ? "设备" : "Devices",
    collaboration: zh ? "协作" : "Pais",
  };
  const stopLabels = zh ? {reply:"停止回复", device:"停止设备任务", collaboration:"向对端派派发送终止指令"}
    : {reply:"Stop reply", device:"Stop device task", collaboration:"Send stop request to the other Pai"};
  return <div className="session-runtime">
    {expanded && <div className="runtime-panel">
      {rows.map(item => {
        const id = item.kind + ":" + item.id;
        const label = stopLabels[item.kind];
        return <div className="running-worker-row" data-kind={item.kind} key={id}>
          {item.open ? <button type="button" className="runtime-title" title={item.title} onClick={item.open}>{item.title}</button>
            : <span className="runtime-title">{item.title}</span>}
          <button type="button" className="runtime-stop" title={label} aria-label={label} disabled={disabled || pending.has(id)}
            onClick={async () => {
              setPending(old => new Set(old).add(id));
              try { await item.stop(); }
              finally { setPending(old => { const next = new Set(old); next.delete(id); return next; }); }
            }}>
            <svg width="14" height="14" viewBox="0 0 14 14" aria-hidden>
              <circle cx="7" cy="7" r="6.3" fill="none" stroke="currentColor" strokeWidth="1.2"/>
              <rect x="4.5" y="4.5" width="5" height="5" rx="1" fill="currentColor"/>
            </svg>
          </button>
        </div>;
      })}
      {active === "reply" && queue.map(q => <div className="queued-turn" data-message-id={q.id} key={q.id}>
        <span aria-hidden>↳</span>{q.source}<span className="runtime-title" title={q.title}>{q.title}</span>
        {q.action && <div className="queue-actions">
          <button disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.interrupt")}>{zh?"引导":"Steer"}</button>
          <button aria-label={zh?"取消排队":"Cancel queued message"} disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.cancel")}><X size={14}/></button>
        </div>}
      </div>)}
    </div>}
    <div className="runtime-tabs">
      {(Object.keys(labels) as Activity["kind"][]).map(kind => {
        const count = items.filter(i => i.kind === kind).length;
        if (kind === "reply" ? !thinking : !count) return null;
        return <button type="button" key={kind} className="running-bookmark" data-kind={kind}
          aria-expanded={active === kind} onClick={() => select(active === kind ? null : kind)}>
          {count > 0 && <LoaderCircle className="worker-decision-spinner" size={12} aria-hidden/>}
          {labels[kind]}{kind !== "reply" && " " + count}
        </button>;
      })}
    </div>
  </div>;
}
