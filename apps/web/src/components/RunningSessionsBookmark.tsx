import { useRef, useState } from "react";
import { Bot as BotIcon, Monitor } from "lucide-react";
import { memberDisplayName } from "../api/memberNames";
import type { Bot, Collaboration, ProjectTask, Worker, WorkerSummary } from "../api/models";
import { TaskStatus } from "./CollaborationCard";
import { Avatar } from "./ui";
import { WorkerCancelButton, type WorkerCancelAction } from "./WorkerCancelButton";
import { Popover } from "./overlays";

export function RunningSessionsBookmark({bots, summary, activeWorkers, workers, tasks, collaborations, lang, select, open:activate, cancellation}: {
  bots: readonly Bot[];
  summary?: string;
  activeWorkers: readonly WorkerSummary[];
  workers: readonly Worker[];
  tasks?: readonly ProjectTask[];
  collaborations: readonly Collaboration[];
  cancellation: WorkerCancelAction;
  lang: "zh" | "en";
  open?: (activity:string,task?:ProjectTask)=>void;
  select: (id: string) => void;
}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const linked=(id:string,taskId?:string)=>tasks?.find(t=>taskId?t.id===taskId:t.activities.some(a=>a.id===id));
  const statusOf=(task:ProjectTask) => ({
    planned:["待规划","Backlog"],todo:["待办","Todo"],doing:["进行中","In Progress"],"needs-you":["待你处理","Needs You"],
    blocked:["受阻","Blocked"],done:["已完成","Done"],canceled:["已取消","Canceled"],
  })[task.status][lang==="zh"?0:1];
  const count = activeWorkers.length + collaborations.length;
  const label = summary ?? (lang === "zh" ? `${count} 项进行中` : `${count} running`);
  const statusLabel = (queued: boolean) => queued ? (lang === "zh" ? "排队中" : "Queued") : (lang === "zh" ? "进行中" : "Running");
  return <>
    <button type="button" ref={anchor} className="running-bookmark" aria-expanded={open} aria-label={label} onClick={() => setOpen(v => !v)}>
      {label}
    </button>
    {open && <Popover label={label} anchor={anchor} placement="above-center" className="running-sessions-popover" close={() => setOpen(false)}>
      {activeWorkers.map((worker, index) => {
        const task=linked(worker.id,worker.task_id);
        const title = task?.title || workers.find(w => w.worker_id === worker.id)?.title || (lang === "zh" ? `任务 ${index + 1}` : `Task ${index + 1}`);
        const status = worker.status === "queued" ? "queued" : "running";
        return <div className="running-worker-row" key={worker.id}>
          <span className="running-activity-icon"><Monitor size={16} aria-hidden/></span>
          <button className="running-session-text" onClick={()=>{setOpen(false);activate?.(worker.id,task)}}><strong title={title}>{task&&<code className="task-code">{task.code}</code>} {title}</strong></button>
          <TaskStatus status={status} label={task?statusOf(task):statusLabel(status === "queued")}/>
          <WorkerCancelButton id={worker.id} lang={lang} action={cancellation}/>
        </div>;
      })}
      {collaborations.map(order => {
        const task=linked(order.id,order.task_id);
        const bot = bots.find(b => b.bot_id === order.to_bot_id);
        return <button type="button" className="running-session-item" key={order.id}
          onClick={() => {setOpen(false); activate?activate(order.id,task):select(order.target_session_id);}}>
          {bot ? <Avatar bot={bot} size={24}/> : <span className="running-activity-icon"><BotIcon size={16} aria-hidden/></span>}
          <span className="running-session-text">
            <strong title={order.title}>{task&&<code className="task-code">{task.code}</code>} {task?.title||order.title}</strong>
            <small>{bot ? memberDisplayName(bot, lang) : (lang === "zh" ? "派派" : "Pai")}</small>
          </span>
          <TaskStatus status={order.status} label={task?statusOf(task):statusLabel(order.status === "queued")}/>
        </button>;
      })}
    </Popover>}
  </>;
}
