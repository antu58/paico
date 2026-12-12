import { useRef, useState } from "react";
import { Bot as BotIcon, Monitor } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, ProjectTask, Worker, WorkerSummary } from "../api/models";
import { TaskStatus } from "./CollaborationCard";
import { SessionStatusRing } from "./SessionStatusRing";
import { Avatar } from "./ui";
import { WorkerCancelButton, type WorkerCancelAction } from "./WorkerCancelButton";
import { Popover } from "./overlays";

export function RunningSessionsBookmark({bots, activeWorkers, workers, tasks, collaborations, lang, select, cancellation}: {
  bots: readonly Bot[];
  activeWorkers: readonly WorkerSummary[];
  workers: readonly Worker[];
  tasks?: readonly ProjectTask[];
  collaborations: readonly Collaboration[];
  cancellation: WorkerCancelAction;
  lang: "zh" | "en";
  select: (id: string) => void;
}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const taskCode = (id:string) => {
    const code=tasks?.find(task=>task.activities.some(a=>a.id===id))?.code;
    return code?<code className="task-code">{code}</code>:null;
  };
  const count = activeWorkers.length + collaborations.length;
  const label = lang === "zh" ? `${count} 个正在运行中` : `${count} running`;
  const statusLabel = (queued: boolean) => queued ? (lang === "zh" ? "排队中" : "Queued") : (lang === "zh" ? "进行中" : "Running");
  return <>
    <button type="button" ref={anchor} className="running-bookmark" aria-expanded={open} aria-label={label} onClick={() => setOpen(v => !v)}>
      <SessionStatusRing session={{status:"running",needs_you:false,has_unread:false}} lang={lang} />
      <span>{label}</span>
    </button>
    {open && <Popover label={label} anchor={anchor} placement="above-center" className="running-sessions-popover" close={() => setOpen(false)}>
      {activeWorkers.map((worker, index) => {
        const title = workers.find(w => w.worker_id === worker.id)?.title || (lang === "zh" ? `任务 ${index + 1}` : `Task ${index + 1}`);
        const status = worker.status === "queued" ? "queued" : "running";
        return <div className="running-worker-row" key={worker.id}>
          <span className="running-activity-icon"><Monitor size={16} aria-hidden/></span>
          <span className="running-session-text"><strong title={title}>{taskCode(worker.id)} {title}</strong></span>
          <TaskStatus status={status} label={statusLabel(status === "queued")}/>
          <WorkerCancelButton id={worker.id} lang={lang} action={cancellation}/>
        </div>;
      })}
      {collaborations.map(order => {
        const bot = bots.find(b => b.bot_id === order.to_bot_id);
        return <button type="button" className="running-session-item" key={order.id}
          onClick={() => {setOpen(false); select(order.target_session_id);}}>
          {bot ? <Avatar bot={bot} size={24}/> : <span className="running-activity-icon"><BotIcon size={16} aria-hidden/></span>}
          <span className="running-session-text">
            <strong title={order.title}>{taskCode(order.id)} {order.title}</strong>
            <small>{bot ? memberDisplayName(bot, lang) : (lang === "zh" ? "派派" : "Pai")}</small>
          </span>
          <TaskStatus status={order.status} label={statusLabel(order.status === "queued")}/>
        </button>;
      })}
    </Popover>}
  </>;
}
