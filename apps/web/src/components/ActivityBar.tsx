import { useLayoutEffect, useRef, useState } from "react";
import { ChevronDown, X } from "lucide-react";

type QueueEntry = {
  id: string;
  title: string;
  source?: React.ReactNode;
  pending: boolean;
  action?: (type: "session.queue.cancel" | "session.queue.interrupt") => void;
};

export function ActivityBar({queue, lang, disabled, children}: {
  children?: React.ReactNode;
  queue: QueueEntry[];
  lang: "zh" | "en";
  disabled: boolean;
}) {
  const zh = lang === "zh";
  const [expanded, setExpanded] = useState(queue.length > 0);
  const previous = useRef(new Set<string>());
  useLayoutEffect(() => {
    if (!queue.length) setExpanded(false);
    else if (queue.some(q => !previous.current.has(q.id))) setExpanded(true);
    previous.current = new Set(queue.map(q => q.id));
  }, [queue]);

  return <div className="session-runtime">
    {expanded && queue.length > 0 && <div className="runtime-panel">
      {queue.map(q => <div className="queued-turn" data-message-id={q.id} key={q.id}>
        <span aria-hidden>↳</span>{q.source}<span className="runtime-title" title={q.title}>{q.title}</span>
        {q.action && <div className="queue-actions">
          <button disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.interrupt")}>{zh?"引导":"Steer"}</button>
          <button aria-label={zh?"取消排队":"Cancel queued message"} disabled={disabled || q.pending} onClick={()=>q.action?.("session.queue.cancel")}><X size={14}/></button>
        </div>}
      </div>)}
    </div>}
    <div className="runtime-tabs">
      {children}
      {queue.length > 0 && <button type="button" className="running-bookmark" data-kind="queue"
        onMouseDown={event => event.preventDefault()} aria-expanded={expanded}
        onClick={() => setExpanded(!expanded)}>
        {zh ? "排队中" : "Queued"} · {queue.length}<ChevronDown className="runtime-chevron" size={11} aria-hidden/>
      </button>}
    </div>
  </div>;
}
