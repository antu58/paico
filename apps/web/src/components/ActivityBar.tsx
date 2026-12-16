import { useEffect, useRef, useState } from "react";
import { ChevronUp, Square } from "lucide-react";
import { Popover } from "./overlays";

export type Activity = {
  kind: "reply" | "device" | "collaboration";
  id: string;
  title: string;
  open?: () => void;
  stop: () => Promise<unknown>;
};

export function ActivityBar({items, lang, stopAll, disabled}: {
  items: Activity[];
  lang: "zh" | "en";
  stopAll: () => Promise<unknown>;
  disabled: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const [pending, setPending] = useState(new Set<string>());
  const anchor = useRef<HTMLButtonElement>(null);
  const zh = lang === "zh";
  const types = zh ? {reply:"回复", device:"设备", collaboration:"协作"}
    : {reply:"Reply", device:"Device", collaboration:"Collaboration"};
  const multiple = items.length > 1;
  useEffect(() => {
    if (!multiple) setExpanded(false);
  }, [multiple]);
  if (!items.length) return null;
  const summary = multiple ? (zh ? items.length + " 项活动进行中" : items.length + " activities") : items[0].title;
  const key = (item: Activity) => item.kind + ":" + item.id;
  function stopButton(item?: Activity) {
    const id = item ? key(item) : "all";
    const title = !item ? (zh ? "全部停止" : "Stop all")
      : item.kind === "collaboration" ? (zh ? "发送终止" : "Send stop") : (zh ? "停止" : "Stop");
    return <button type="button" className="runtime-stop" disabled={disabled || pending.has("all") || pending.has(id)}
      onClick={async () => {
        setPending(old => new Set(old).add(id));
        try { await (item ? item.stop() : stopAll()); }
        finally { setPending(old => { const next = new Set(old); next.delete(id); return next; }); }
      }}>
      <Square size={9} fill="currentColor" aria-hidden/>{title}
    </button>;
  }
  return <div className="session-runtime">
    {multiple || items[0].open ? <button type="button" ref={anchor} className="running-bookmark"
      aria-expanded={multiple ? expanded : undefined}
      onClick={() => multiple ? setExpanded(!expanded) : items[0].open?.()}>
      <span title={summary}>{summary}</span>{multiple && <ChevronUp size={14}/>}
    </button> : <span role="status">{summary}</span>}
    {stopButton(multiple ? undefined : items[0])}
    {multiple && expanded && <Popover label={summary} anchor={anchor} placement="above-center"
      className="running-sessions-popover" close={() => setExpanded(false)}>
      {items.map(item => <div className="running-worker-row" data-kind={item.kind} key={key(item)}>
        <small>{types[item.kind]}</small>
        {item.open ? <button type="button" className="running-session-text" onClick={() => {
          setExpanded(false); item.open?.();
        }}><strong title={item.title}>{item.title}</strong></button> : <span className="running-session-text"><strong>{item.title}</strong></span>}
        {stopButton(item)}
      </div>)}
    </Popover>}
  </div>;
}
