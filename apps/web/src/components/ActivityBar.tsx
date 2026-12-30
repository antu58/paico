import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronDown, LoaderCircle, Monitor, X } from "lucide-react";
import { DialogSurface } from "./overlays";
import type { Bot } from "../api/models";

type BackgroundActivity = {
  kind: "device" | "collaboration";
  name: string;
  status: string;
  peer?: Bot;
  title?: string;
  started?: number;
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

function DeviceTime({item,zh}:{item: Activity;zh:boolean}) {
  const [now,tick]=useState(Date.now);
  useEffect(()=>{
    if (!item.started) return;
    const timer=window.setTimeout(()=>tick(Date.now()),1000);
    return ()=>clearTimeout(timer);
  },[now,item.started]);
  if (!item.started) return <time>{item.status==="queued"?zh?"排队中":"Queued":"—"}</time>;
  const seconds=Math.max(0,Math.floor((now-item.started)/1000));
  const hours=Math.floor(seconds/3600);
  return <time>{[...(hours?[hours]:[]),Math.floor(seconds/60)%60,seconds%60].map(n=>String(n).padStart(2,"0")).join(":")}</time>;
}

export function ActivityBar({items, queue, lang, disabled, phone, children}: {
  phone?: boolean;
  children?: React.ReactNode;
  items: Activity[];
  queue: QueueEntry[];
  lang: "zh" | "en";
  disabled: boolean;
}) {
  const zh = lang === "zh";
  const count=items.filter(i=>i.kind==="device").length;
  const labels = {
    queue: zh ? "排队中" : "Queued",
    device: zh ? count+" 台设备在工作" : count+(count===1?" device":" devices")+" at work",
    collaboration: zh ? "协作中" : "Collaborating",
  };
  type Panel = keyof typeof labels;
  const [active, select] = useState<Panel | null>(queue.length ? "queue" : null);
  const [pending, setPending] = useState(new Set<string>());
  const previous = useRef(new Set<string>());
  const rows = items.filter(i => i.kind === active);
  const expanded = active === "queue" ? queue.length > 0 : rows.length > 0;
  useLayoutEffect(() => {
    if (active!=="device" && queue.some(q => !previous.current.has(q.id))) select("queue");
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
      }}><span aria-hidden />{item.kind==="device" && (zh?"停止":"Stop")}</button>;
  }

  return <div className="session-runtime">
    {expanded && active==="device" && <DialogSurface label={labels.device} close={()=>select(null)}
      className={"working-devices"+(phone?" phone":"")}>
      <header><h3>{labels.device}</h3>
        <button type="button" className="icon-button" aria-label={zh?"关闭":"Close"} onClick={()=>select(null)}><X size={18}/></button>
      </header>
      <div className="runtime-panel">
        {rows.map(item=><div className="running-worker-row" data-kind="device" key={item.id}>
          <Monitor size={19} aria-hidden/>
          {item.open ? <button type="button" className="runtime-title" onClick={()=>{select(null);item.open?.()}}>{item.name}</button>
            : <span className="runtime-title">{item.name}</span>}
          <DeviceTime item={item} zh={zh}/>
          {stop(item)}
        </div>)}
      </div>
    </DialogSurface>}
    {expanded && active!=="device" && <div className="runtime-panel">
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
          {labels[kind]}{kind!=="device" && " · "+count}<ChevronDown className="runtime-chevron" size={11} aria-hidden/>
        </button>;
      })}
    </div>
  </div>;
}
