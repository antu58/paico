import { CardHistory } from "./Handoff";
import type { SkiffApi } from "../api/models";
import { memberDisplayName } from "../api/memberNames";
import { useRef, useState, type ReactNode } from "react";
import { X, CheckCircle2, Clock, LoaderCircle, MessageSquare, PauseCircle, Play, Trash2 } from "lucide-react";
import type { Action, ScheduledTask, Workspace } from "../api/models";
import { formatScheduleDate, formatScheduleFrequency, scheduleFailure } from "../api/schedules";
import type { Lang } from "../preferences";
import type { Mutate } from "./BotView";
import { TaskPane, useTaskList, type TaskListPosition } from "./Tasks";
import { RiverEmpty } from "./RiverEmpty";
import { IconButton, Modal, Toggle } from "./ui";

function running(task: ScheduledTask) {
  return Boolean(task.running_at) || task.last_run_status === "running";
}

function ScheduleStatus({task, lang}: {task: ScheduledTask; lang: Lang}) {
  const zh = lang === "zh";
  if (running(task)) return <span className="schedule-status running"><LoaderCircle size={15} strokeWidth={1.8} />{zh ? "运行中" : "Running"}</span>;
  if (task.status === "completed") return <span className="schedule-status completed"><CheckCircle2 size={15} strokeWidth={1.8} />{zh ? "已完成" : "Completed"}</span>;
  if (!task.enabled) return <span className="schedule-status paused"><PauseCircle size={15} strokeWidth={1.8} />{zh ? "已暂停" : "Paused"}</span>;
  return <span className="schedule-status active"><span className="schedule-active-dot" />{zh ? "已启用" : "Enabled"}</span>;
}

function ScheduleDetail({task, api, lang, mutate, openSession, confirmDelete, close}: {
  api?:SkiffApi; task: ScheduledTask; lang: Lang; mutate: Mutate;
  openSession: () => void; confirmDelete: () => void; close:()=>void;
}) {
  const zh = lang === "zh";
  const [busy, setBusy] = useState(false);
  const lock = useRef(false);
  const run = async (action: Action) => {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    try { await mutate(action); }
    finally { lock.current = false; setBusy(false); }
  };
  const frequency = formatScheduleFrequency(task, lang);
  const showTimezone = task.timezone && task.schedule_kind !== "interval" && !frequency.includes(task.timezone);
  const completed = task.schedule_kind === "once" && task.status === "completed";
  return <article className="task-detail schedule-row">
    <header><Clock size={15}/>{zh?"定时":"Schedule"}
      <IconButton label={zh?"关闭":"Close"} onClick={close}><X size={17}/></IconButton>
    </header>
    <h2>{task.content}</h2>
    <div className="task-properties schedule-row-state">
        <ScheduleStatus task={task} lang={lang} />
        {!completed && <Toggle checked={task.enabled} disabled={busy || (!task.enabled && running(task))}
          label={zh ? (task.enabled ? "暂停定时任务" : "启用定时任务") : (task.enabled ? "Pause schedule" : "Enable schedule")}
          onChange={enabled => void run({type:"schedule.toggle", schedule_id:task.id, enabled})} />}
      <span>{task.executor_bot_name}</span>
    </div>
    <dl className="schedule-facts">
      <div><dt>{zh ? "重复" : "Repeat"}</dt><dd>{frequency}{showTimezone && <small>{task.timezone}</small>}</dd></div>
      <div><dt>{zh ? "下次执行" : "Next run"}</dt><dd>{formatScheduleDate(task.next_run_at, task.timezone, lang)}{task.next_run_at && task.schedule_kind === "interval" && task.timezone && <small>{task.timezone}</small>}</dd></div>
      <div><dt>{zh ? "创建派派" : "Created by"}</dt><dd>{task.creator_bot_name || "—"}</dd></div>
    </dl>
    {!running(task) && task.last_error?.trim() && <div className="schedule-last-error">
      <p><strong>{zh ? "最近失败" : "Last failure"}</strong> {scheduleFailure(task.last_error, lang)}</p>
      <details key={task.last_error}>
        <summary>{zh ? "查看详情" : "Details"}</summary>
        <div>{task.last_error}</div>
      </details>
    </div>}
    <footer className="schedule-row-actions">
      <button type="button" className="schedule-action" disabled={busy || running(task)} onClick={() => void run({type:"schedule.run", schedule_id:task.id})}><Play size={15} strokeWidth={1.8} />{zh ? "立即执行一次" : "Run now"}</button>
      {task.session_id && <button type="button" className="schedule-action" onClick={openSession}><MessageSquare size={15} strokeWidth={1.8} />{zh ? "查看会话" : "View chat"}</button>}
      <button type="button" className="schedule-action schedule-delete" disabled={busy} onClick={confirmDelete}><Trash2 size={15} strokeWidth={1.8} />{zh ? "删除" : "Delete"}</button>
    </footer>
    {api && task.task_id && <CardHistory task={task.task_id} lang={lang} api={api} revision={task.last_run_status}/>}
  </article>;
}

function DeleteScheduleDialog({task, lang, mutate, close}: {
  task: ScheduledTask; lang: Lang; mutate: Mutate; close: () => void;
}) {
  const zh = lang === "zh";
  const [busy, setBusy] = useState(false);
  const lock = useRef(false);
  const remove = async () => {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    try {
      if (await mutate({type:"schedule.delete",schedule_id:task.id})) close();
    } finally { lock.current = false; setBusy(false); }
  };
  return <Modal title={zh ? "删除定时任务？" : "Delete scheduled task?"} close={close} closeLabel={zh ? "关闭" : "Close"} dismissible={!busy}
    className="schedule-delete-modal"
    footer={<>
      <button type="button" className="secondary ghost" disabled={busy} onClick={close}>{zh ? "取消" : "Cancel"}</button>
      <button type="button" className="danger" disabled={busy} onClick={() => void remove()}>{busy && <LoaderCircle size={14} className="schedule-spinner" />}{zh ? "删除" : "Delete"}</button>
    </>}>
    <p className="schedule-delete-content">{task.content}</p>
    <p>{zh ? "删除后不再自动执行，已有会话将保留。此操作无法撤销。" : "The task will no longer run automatically. Existing chats will be kept. This cannot be undone."}</p>
  </Modal>;
}

export type SchedulePosition=TaskListPosition<"all"|"active"|"paused"|"completed">;

export function SchedulesPage({state,api,lang,mutate,openSession,back,position,mobileBack,offlineNotice}: {
  api:SkiffApi; state: Workspace; lang: Lang; mutate: Mutate; openSession: (task: ScheduledTask) => void;
  back:()=>void; position:React.RefObject<SchedulePosition|null>; mobileBack?:()=>void; offlineNotice?:ReactNode;
}) {
  const zh=lang==="zh";
  const view=useTaskList(position,"all");
  const {query,filter,selected,showDetail}=view;
  const options={all:zh?"全部":"All",active:zh?"已启用":"Enabled",paused:zh?"已暂停":"Paused",completed:zh?"已完成":"Completed"};
  const [deleting, setDeleting] = useState<string>();
  const pending = state.schedules.find(task => task.id === deleting);
  const active = state.schedules.filter(task => task.enabled && task.status === "active").length;
  const task=state.schedules.find(t=>t.id===selected);
  const name=(id:string|null, fallback:string)=>{
    const bot=state.bots.find(b=>b.bot_id===id);
    return bot?memberDisplayName(bot,lang):fallback;
  };
  const needle=query.trim().toLowerCase();
  const rows=state.schedules.filter(t=>(filter==="all"||t.status===filter)&&t.content.toLowerCase().includes(needle));
  return <>
    <TaskPane timed switchView={back} back={mobileBack} {...{view,lang,options,offlineNotice}}
      placeholder={zh?"搜索定时任务":"Search schedules"}
      action={<span className="schedule-quota" title={zh?"活跃任务配额":"Active schedule quota"}>{zh?"活跃":"Active"} <strong>{active} / {state.schedule_limits.max_active}</strong></span>}
      detail={task?<ScheduleDetail key={task.id} api={api} lang={lang} mutate={mutate}
        task={{...task,creator_bot_name:name(task.creator_bot_id,task.creator_bot_name),executor_bot_name:name(task.executor_bot_id,task.executor_bot_name)}}
        openSession={()=>openSession(task)} confirmDelete={()=>setDeleting(task.id)} close={()=>showDetail(undefined)}/>
        :!mobileBack&&<RiverEmpty scene="lookout" title={rows.length?(zh?"选择一个任务":"Select a task"):(zh?"未选择任务":"No task selected")}/>}>
      {rows.length?<ul className="structured-task-list">
        {rows.map(t=><li className="structured-task" key={t.id} data-schedule-id={t.id} aria-current={selected===t.id}>
          <div className="macro-row">
            <button className="structured-task-link structured-task-clickable" onClick={()=>showDetail(t.id)}>
              <Clock size={16} className="task-mark"/><strong title={t.content}>{t.content}</strong>
            </button>
            <div className="task-meta"><span>{formatScheduleFrequency(t,lang)}</span><ScheduleStatus task={t} lang={lang}/></div>
          </div>
        </li>)}
      </ul>:state.schedules.length?<RiverEmpty scene="drift" title={zh?"没有匹配的任务":"No matching tasks"}>
        <button className="secondary" onClick={()=>{view.setQuery("");view.setFilter("all")}}>{zh?"清除搜索和筛选":"Clear search and filters"}</button>
      </RiverEmpty>:<div className="schedules-empty">
        <Clock size={30} strokeWidth={1.35} aria-hidden="true"/>
        <p>{zh?"暂无定时任务，可在对话中让派派为你创建":"No scheduled tasks yet. Ask a Pai in chat to create one."}</p>
      </div>}
    </TaskPane>
    {pending && <DeleteScheduleDialog key={pending.id} task={pending} lang={lang} mutate={mutate} close={() => setDeleting(undefined)} />}
  </>;
}
