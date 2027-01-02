import { useLayoutEffect, useRef, useState } from "react";
import { ChevronRight, Ellipsis, Layers, Paperclip, Reply, X } from "lucide-react";

type QueueEntry = {
  id: string;
  title: string;
  source?: React.ReactNode;
  pending: boolean;
  quoted?: boolean;
  attachments?: number;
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
  const [open,setOpen] = useState<string>();
  const previous = useRef(new Set<string>());
  useLayoutEffect(() => {
    if (open && !queue.some(q=>q.id===open)) setOpen(undefined);
    if (queue.length<=1) setExpanded(true);
    else if (queue.some(q => !previous.current.has(q.id))) setExpanded(true);
    previous.current = new Set(queue.map(q => q.id));
  }, [queue,open]);

  const many=queue.length>1;
  return <div className="session-runtime">
    {children && <div className="runtime-tabs">{children}</div>}
    {queue.length>0 && <div className="runtime-panel" onMouseDown={e=>e.preventDefault()}
      onKeyDown={e=>{if(e.key==="Escape")setOpen(undefined);}}>
      {many && <button type="button" className="queue-heading" data-kind="queue" aria-expanded={expanded}
        onClick={()=>{setOpen(undefined);setExpanded(!expanded);}}>
        <Layers size={16} aria-hidden/>{zh?"排队中":"Queued"} · {queue.length}
        <ChevronRight size={16} className="runtime-chevron" aria-hidden/>
      </button>}
      {(!many || expanded) && <div className="queue-list">{queue.map((q,i)=>
        <div className="queued-turn" data-message-id={q.id} key={q.id}>
          {many ? <span className="queue-index">{i+1}</span> : <Layers size={16} aria-label={zh?"排队中":"Queued"}/>}
          {q.source}
          {q.quoted && <Reply size={14} aria-hidden/>}
          {!!q.attachments && <span className="queue-files"><Paperclip size={13}/>{q.attachments}</span>}
          <span className="runtime-title" title={q.title}>{q.title}</span>
          {q.action && <div className="queue-actions">
            <button type="button" className="queue-more" aria-label={zh?"第"+(i+1)+"条排队操作":"Queued message "+(i+1)+" actions"}
              aria-expanded={open===q.id} disabled={disabled || q.pending} onClick={()=>setOpen(open===q.id?undefined:q.id)}>
              {open===q.id?<X size={16}/>:<Ellipsis size={18}/>}
            </button>
            {open===q.id && <>
              <button type="button" disabled={disabled || q.pending} onClick={()=>{setOpen(undefined);q.action?.("session.queue.interrupt");}}>{zh?"引导":"Steer"}</button>
              <button type="button" className="queue-withdraw" disabled={disabled || q.pending} onClick={()=>{setOpen(undefined);q.action?.("session.queue.cancel");}}>{zh?"撤回":"Withdraw"}</button>
            </>}
          </div>}
        </div>)}</div>}
    </div>}
  </div>;
}
