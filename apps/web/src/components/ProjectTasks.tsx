import { useEffect, useRef, useState } from "react";
import { Circle, CircleDot, CircleHelp, CircleX, CircleCheck, CircleMinus, ChevronDown, ChevronRight, Ellipsis, Monitor, Users, Pencil, Check, X, RotateCcw, CircleDashed, Play, Plus, Search, Folder } from "lucide-react";
import type { Project, ProjectActivity, ProjectTask, SkiffApi, Workspace } from "../api/models";
import { nodeNameForId } from "../api/nodeNames";
import { memberDisplayName } from "../api/memberNames";
import type { Mutate } from "./BotView";
import { Modal, Field } from "./ui";
import { DialogActions, Popover } from "./overlays";

type Lang="zh"|"en";
type OpenTask=(bot:string,session:string)=>void;
const statuses={
  planned:{icon:CircleDashed,zh:"计划中",en:"Planned"},
  todo:{icon:Circle,zh:"待办",en:"Todo"}, doing:{icon:CircleDot,zh:"进行中",en:"In progress"},
  "needs-you":{icon:CircleHelp,zh:"待确认",en:"Needs you"}, blocked:{icon:CircleMinus,zh:"受阻",en:"Blocked"},
  done:{icon:CircleCheck,zh:"已完成",en:"Done"}, canceled:{icon:CircleX,zh:"已取消",en:"Canceled"},
};
const active=(t:ProjectTask)=>t.status!=="done"&&t.status!=="canceled";
const activityStatuses:Record<string,[string,string]>={
  queued:["排队中","Queued"], running:["执行中","Running"], waiting_user:["待确认","Needs you"], "needs-you":["待确认","Needs you"],
  succeeded:["已完成","Completed"], completed:["已完成","Completed"], done:["已完成","Completed"],
  failed:["失败","Failed"], canceled:["已取消","Canceled"], cancelled:["已取消","Canceled"],
  allowed:["已允许","Allowed"], denied:["已拒绝","Denied"], expired:["已超时失效","Expired"], confirmed:["已确认","Confirmed"],
  delivered:["已送达","Delivered"], blocked:["受阻","Blocked"],
};
export function hasStructuredTasks(project:Project,state:Workspace){
  return project.tasks!==undefined||project.activities!==undefined||state.tasks!==undefined||state.activities!==undefined;
}
function projectWork(project: Project, state: Workspace) {
  const tasks = (project.tasks ?? state.tasks ?? []).filter(t => t.project_id === project.project_id && active(t));
  const activities = project.activities ?? state.activities?.filter(a => a.project_id === project.project_id && !a.task_id) ?? [];
  const activityCount = activities.length + tasks.reduce((n,t) => n + (t.activities?.length ?? 0), 0);
  return {tasks, activities, activityCount};
}

export function ProjectSummary({project, state, lang}: {project: Project; state: Workspace; lang: Lang}) {
  const zh = lang === "zh";
  const {tasks, activityCount} = projectWork(project, state);
  const rows = hasStructuredTasks(project,state) ? tasks : project.active_tasks ?? [];
  const counts = new Map<string, number>();
  for (const {status} of rows) counts.set(status, (counts.get(status) ?? 0) + 1);
  const priority = ["blocked", "needs-you", "waiting_user", "doing", "running", "todo", "queued", "planned"] as const;
  return <div className="project-summary">
    {!rows.length && <span>{zh ? "无进行中任务" : "No active tasks"}</span>}
    {priority.map(status => {
      const n = counts.get(status);
      const label = status === "running" || status === "queued" || status === "waiting_user"
        ? activityStatuses[status][zh ? 0 : 1] : statuses[status][lang];
      return n && <span key={status} data-status={status}>{n} {label}</span>;
    })}
    {activityCount > 0 && <span>{activityCount} {zh ? "条动态" : activityCount === 1 ? "activity" : "activities"}</span>}
  </div>;
}

function memberName(state:Workspace,id:string|null|undefined,fallback:string|null|undefined,lang:Lang){
  const bot=state.bots.find(b=>b.bot_id===id);return bot?memberDisplayName(bot,lang):fallback||"";
}
function ActivityList({activities,state,lang,openTask}:{activities:ProjectActivity[];state:Workspace;lang:Lang;openTask?:OpenTask}){
  if(!activities.length)return null;
  const zh=lang==="zh";
  return <div className="project-activity-list">
    <div className="project-task-label">{zh?"动态":"Activity"}</div>
    <ul>{activities.map(a=>{
      const Icon=a.activity_type==="device_run"?Monitor:a.activity_type==="collaboration"?Users:CircleHelp;
      const name=a.activity_type==="device_run"?nodeNameForId(state.nodes,a.node_id??undefined,a.node_alias||a.node_name||"",lang)
        :a.activity_type==="collaboration"?memberName(state,a.target_bot_id,a.target_bot_name,lang):zh?"需要你确认":"Your confirmation";
      const label=name||(a.activity_type==="device_run"?zh?"设备执行":"Device run":zh?"派派协作":"Collaboration");
      const status=activityStatuses[a.status]?.[zh?0:1]|| (zh?"已更新":"Updated");
      const summary=a.activity_type==="needs_you"&&!a.decision_kind?null:a.summary;
      const content=<><Icon size={13} aria-hidden="true"/><span className="project-activity-copy"><strong>{label}</strong>{summary&&<small title={summary}>{summary}</small>}</span><small className="project-activity-status" data-status={a.status}>{status}</small></>;
      return <li key={a.activity_type+":"+a.id}>{openTask&&a.bot_id&&a.session_id?<button className="project-activity-row" onClick={()=>openTask(a.bot_id!,a.session_id!)}>{content}</button>:<div className="project-activity-row">{content}</div>}</li>;
    })}</ul>
  </div>;
}
type TaskViewProps={summarize?:boolean;state:Workspace;lang:Lang;openTask:OpenTask;mutate:Mutate};
function TaskCard({task,state,lang,openTask,mutate,openProject,summarize}:TaskViewProps & {task:ProjectTask;openProject?:(id:string)=>void}){
  const zh=lang==="zh", status=statuses[task.status], Icon=status?.icon||Circle;
  const anchor=useRef<HTMLButtonElement>(null),[menu,setMenu]=useState(false),[dialog,setDialog]=useState<"edit"|"cancel"|"link"|null>(null);
  const [project,setProject]=useState(task.project_id??"");
  const [title,setTitle]=useState(task.title),[summary,setSummary]=useState(task.summary||""),[busy,setBusy]=useState(false);
  const submitting=useRef(false);
  const submit=async(action:Parameters<Mutate>[0])=>{
    if(submitting.current)return;
    submitting.current=true;
    setBusy(true);
    try{if(await mutate(action))setDialog(null);}finally{submitting.current=false;setBusy(false);}
  };
  const name=memberName(state,task.bot_id,task.bot_name,lang);
  const contents=<><Icon className="project-task-mark" size={15}/><span className="project-task-copy">
    <span className="project-task-heading">{task.code&&<code className="task-code">{task.code}</code>}<strong title={task.title}>{task.title}</strong></span>
    <span className="project-task-meta"><span>{status?.[lang]|| (zh?"未知":"Unknown")}</span>{name&&<><span>·</span><span title={name}>{name}</span></>}</span>
    {(task.summary||task.description)&&<span className="project-task-description" title={task.summary||task.description}>{task.summary||task.description}</span>}
  </span></>;
  return <li className="structured-task" data-task-id={task.id} data-task-code={task.code} data-status={task.status}>
    <div className="structured-task-head">
      {task.bot_id&&task.session_id?<button className="structured-task-link structured-task-clickable" onClick={()=>openTask(task.bot_id!,task.session_id!)}>{contents}</button>:<div className="structured-task-link">{contents}</div>}
      {openProject&&task.project_id&&<button className="task-project" title={task.project_name??undefined} onClick={()=>openProject(task.project_id!)}>{task.project_code} · {task.project_name}</button>}
      {task.status==="planned"&&<button className="task-start" disabled={busy} title={zh?"开始执行":"Start task"} aria-label={zh?"开始执行":"Start task"}
        onClick={()=>void submit({type:"task.start",task_id:task.id})}><Play size={13}/><span>{zh?"开始执行":"Start task"}</span></button>}
      <button className="icon-button task-more" ref={anchor} disabled={busy} aria-label={(zh?"任务操作":"Task actions")+" · "+task.title} aria-haspopup="true" aria-expanded={menu} onClick={()=>setMenu(v=>!v)}><Ellipsis size={17}/></button>
    </div>
    {!summarize && <ActivityList activities={task.activities||[]} state={state} lang={lang} openTask={openTask}/>}
    {menu&&<Popover anchor={anchor} label={zh?"任务操作":"Task actions"} close={()=>setMenu(false)} placement="below" className="agent-menu task-action-menu">
      {active(task)?<>
      {(task.project_id||state.projects.length>0)&&<button onClick={()=>{setMenu(false);setProject(task.project_id??"");setDialog("link")}}><Folder size={15}/>{zh?"关联项目":"Link project"}</button>}
      <button onClick={()=>{setMenu(false);void submit({type:"task.complete",task_id:task.id});}}><Check size={15}/>{zh?"标记完成":"Mark complete"}</button>
      <button onClick={()=>{setMenu(false);setTitle(task.title);setSummary(task.summary||"");setDialog("edit");}}><Pencil size={15}/>{zh?"编辑标题/摘要":"Edit title / summary"}</button>
      <button className="danger" onClick={()=>{setMenu(false);setDialog("cancel");}}><X size={15}/>{zh?"取消任务":"Cancel task"}</button>
      </>:<button disabled={busy} onClick={()=>{setMenu(false);void submit({type:"task.reopen",task_id:task.id});}}><RotateCcw size={15}/>{zh?"重新打开":"Reopen"}</button>}
    </Popover>}
    {dialog==="link"&&<Modal close={()=>setDialog(null)} dismissible={!busy} closeLabel={zh?"关闭":"Close"} title={zh?"关联项目":"Link project"}
      onSubmit={e=>{e.preventDefault();void submit({type:"task.edit",task_id:task.id,patch:{project_id:project||null}})}}>
      <Field label={task.code+" · "+task.title}><select value={project} onChange={e=>setProject(e.target.value)}>
        <option value="">{zh?"无项目":"No project"}</option>
        {state.projects.map(p=><option key={p.project_id} value={p.project_id}>{[p.code,p.name].filter(Boolean).join(" · ")}</option>)}
      </select></Field>
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={()=>setDialog(null)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||project===(task.project_id??"")}>{zh?"保存":"Save"}</button></DialogActions>
    </Modal>}
    {dialog==="edit"&&<Modal close={()=>setDialog(null)} dismissible={!busy} closeLabel={zh?"关闭":"Close"} title={zh?"编辑任务":"Edit task"}
      onSubmit={e=>{e.preventDefault();if(title.trim())void submit({type:"task.edit",task_id:task.id,patch:{title:title.trim(),summary:summary.trim()}});}}>
      <Field label={zh?"标题":"Title"}><input value={title} onChange={e=>setTitle(e.target.value)} required maxLength={120}/></Field>
      <Field label={zh?"进展摘要":"Progress summary"}><textarea rows={3} value={summary} onChange={e=>setSummary(e.target.value)} maxLength={4000}/></Field>
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={()=>setDialog(null)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||!title.trim()}>{zh?"保存":"Save"}</button></DialogActions>
    </Modal>}
    {dialog==="cancel"&&<Modal close={()=>setDialog(null)} dismissible={!busy} title={zh?"取消任务？":"Cancel task?"} closeLabel={zh?"关闭":"Close"}>
      <p>{zh?"任务将移入历史。仍在设备上运行的执行任务不会停止。":"The task will move to history. Existing device runs will not stop."}</p>
      <DialogActions><button className="secondary" disabled={busy} onClick={()=>setDialog(null)}>{zh?"返回":"Go back"}</button><button className="danger" disabled={busy} onClick={()=>void submit({type:"task.cancel",task_id:task.id})}>{zh?"取消任务":"Cancel task"}</button></DialogActions>
    </Modal>}
  </li>;
}

export function NewPlan({project,lang,mutate}:{project:Project;lang:Lang;mutate:Mutate}){
  const zh=lang==="zh", label=zh?"新建计划":"New plan";
  const [open,setOpen]=useState(false),[title,setTitle]=useState(""),[description,setDescription]=useState("");
  const [busy,setBusy]=useState(false);
  return <>
    <button className="secondary" onClick={()=>{setTitle("");setDescription("");setOpen(true);}}><Plus size={14}/>{label}</button>
    {open&&<Modal title={label} close={()=>setOpen(false)} closeLabel={zh?"关闭":"Close"} dismissible={!busy} onSubmit={async e=>{
      e.preventDefault();
      if(!title.trim()||busy)return;
      setBusy(true);
      try {
        if(await mutate({type:"task.create",project_id:project.project_id,title:title.trim(),description:description.trim()}))setOpen(false);
      } finally {setBusy(false);}
    }}>
      <Field label={zh?"标题":"Title"}><input autoFocus required maxLength={120} value={title} onChange={e=>setTitle(e.target.value)}/></Field>
      <Field label={zh?"描述":"Description"}><textarea rows={3} maxLength={8000} value={description} onChange={e=>setDescription(e.target.value)}/></Field>
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={()=>setOpen(false)}>{zh?"取消":"Cancel"}</button>
        <button className="primary" disabled={busy||!title.trim()}>{zh?"创建":"Create"}</button></DialogActions>
    </Modal>}
  </>;
}

export function UnassignedTasks(props:TaskViewProps){
  const tasks=props.state.tasks?.filter(t=>!t.project_id&&active(t));
  if(!tasks?.length)return null;
  return <section className="structured-tasks unassigned-tasks">
    <div className="project-task-label">{props.lang==="zh"?"无项目任务":"Tasks without a project"}</div>
    <TaskGroups {...props} tasks={tasks} compact summarize/>
  </section>;
}

function TaskGroups({tasks,compact,openProject,...props}:TaskViewProps & {tasks:ProjectTask[];compact?:boolean;openProject?:(id:string)=>void}){
  const zh=props.lang==="zh";
  const current=tasks.filter(t=>t.status!=="planned");
  const plans=tasks.filter(t=>t.status==="planned").sort((a,b)=>a.created_at.localeCompare(b.created_at)||a.id.localeCompare(b.id));
  const group=(rows:ProjectTask[],label:string)=>rows.length>0&&<>
    {!compact&&<div className="project-task-label">{label}</div>}
    <ul className="structured-task-list" aria-label={label}>{rows.map(task=><TaskCard {...props} openProject={openProject} task={task} key={task.id}/>)}</ul>
  </>;
  return <>
    {group(current,current.length && !active(current[0]) ? (zh?"历史任务":"Past tasks") : (zh?"进行中 / 待处理":"In progress / pending"))}
    {group(plans,statuses.planned[props.lang])}
  </>;
}

export function WorkspaceTasks({openProject, listWorkspaceTasks, historyRevision, ...props}:TaskViewProps & {
  openProject:(id:string)=>void; listWorkspaceTasks:SkiffApi["listWorkspaceTasks"]; historyRevision:number;
}){
  const zh = props.lang === "zh";
  const labels = {
    active: zh ? "未完成" : "Open",
    in_progress: zh ? "进行中 / 待处理" : "In progress / pending",
    planned: statuses.planned[props.lang],
    history: zh ? "历史" : "History",
  };
  const [query,setQuery] = useState(""), [filter,setFilter] = useState<keyof typeof labels>("active");
  const [history,setHistory] = useState<ProjectTask[]>(), [failed,setFailed] = useState(false);
  const [retry,setRetry] = useState(0);
  const {tasks:current, projects} = props.state;
  useEffect(() => {
    if (filter !== "history") return;
    const controller = new AbortController();
    setFailed(false);
    listWorkspaceTasks(controller.signal).then(result => {
      if (!controller.signal.aborted) setHistory(result.tasks.filter(t => !active(t)));
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [filter, listWorkspaceTasks, historyRevision, current, projects, retry]);
  const open = (current ?? projects.flatMap(p => p.tasks ?? [])).filter(active);
  const openIDs = new Set(open.map(t => t.id));
  const rows = filter === "history" ? (history ?? []).filter(t => !openIDs.has(t.id))
    : open.filter(t => filter === "active" || (filter === "planned") === (t.status === "planned"));
  const needle = query.trim().toLowerCase();
  const tasks = rows.filter(t => [t.code,t.title,t.project_name,t.project_code].some(s => s?.toLowerCase().includes(needle)));
  const placeholder=zh?"搜索编号、标题或项目":"Search code, title or project";
  return <div className="workspace-tasks structured-tasks">
    <div className="task-toolbar">
      <div className="task-filters">{(["active","in_progress","planned","history"] as const).map(key=>
        <button key={key} aria-pressed={filter===key} onClick={()=>setFilter(key)}>{labels[key]}</button>)}</div>
      <label className="task-search"><Search size={15}/><input type="search" aria-label={placeholder} placeholder={placeholder} value={query} onChange={e=>setQuery(e.target.value)}/></label>
    </div>
    {filter === "history" && failed ? <button className="secondary" onClick={() => setRetry(v => v+1)}>
      {zh ? "无法加载历史任务，重试" : "Could not load history. Retry"}
    </button> : filter === "history" && !history ? <p className="projects-empty">{zh ? "加载中…" : "Loading…"}</p> :
    tasks.length?<TaskGroups {...props} tasks={tasks} compact={filter!=="active"} openProject={openProject}/>:<p className="projects-empty">{needle?(zh?"没有匹配的任务":"No matching tasks"):(zh?"暂无任务":"No tasks")}</p>}
  </div>;
}

export function ProjectTasks({project,state,lang,openTask,mutate,listProjectTasks,historyRevision,compact=false,openAll,focusCode}:{
  project:Project;state:Workspace;lang:Lang;openTask:OpenTask;mutate:Mutate;
  listProjectTasks:SkiffApi["listProjectTasks"];historyRevision:number;compact?:boolean;openAll?:()=>void;focusCode?:string;
}){
  const zh=lang==="zh", [expanded,setExpanded]=useState(false),[history,setHistory]=useState<ProjectTask[]>(),[failed,setFailed]=useState(false);
  const source=project.tasks??state.tasks;
  const {tasks, activities, activityCount} = projectWork(project, state);
  const container=useRef<HTMLDivElement>(null);
  const pendingFocus=useRef(focusCode);
  useEffect(()=>{
    if(!pendingFocus.current)return;
    const card=Array.from(container.current?.querySelectorAll<HTMLElement>("[data-task-code]")??[]).find(c=>c.dataset.taskCode===pendingFocus.current);
    if(!card){setExpanded(true);return;}
    pendingFocus.current=undefined;
    card.scrollIntoView?.({block:"center"});
    card.querySelector<HTMLButtonElement>("button")?.focus({preventScroll:true});
  },[history,tasks]);
  useEffect(()=>{
    if(!expanded)return;
    const controller=new AbortController();
    setFailed(false);
    listProjectTasks(project.project_id,controller.signal).then(result=>{
      if(!controller.signal.aborted)setHistory(result.tasks.filter(t=>!active(t)));
    }).catch(()=>{if(!controller.signal.aborted)setFailed(true);});
    return()=>controller.abort();
  },[expanded,project.project_id,source,project.activities,historyRevision,listProjectTasks]);
  const visible=compact?[...tasks.filter(t=>t.status!=="planned"),...tasks.filter(t=>t.status==="planned")].slice(0,2):tasks;
  const more = tasks.length - visible.length;
  const past=history?.filter(t=>!tasks.some(activeTask=>activeTask.id===t.id));
  return <div className="structured-tasks" ref={container}>
    {visible.length?<TaskGroups tasks={visible} summarize={compact} compact={compact} state={state} lang={lang} openTask={openTask} mutate={mutate}/>:!compact&&<span className="section-empty">{zh?"暂无未完成任务":"No open tasks"}</span>}
    {compact ? (more > 0 || activityCount > 0) && (
      <button className="project-task-overflow" onClick={openAll}>
        {[
          more && (zh ? `还有 ${more} 项任务` : `${more} more`),
          activityCount && (zh ? `${activityCount} 条动态` : `${activityCount} ${activityCount === 1 ? "activity" : "activities"}`),
        ].filter(Boolean).join(" · ")}
      </button>
    ) : <ActivityList activities={activities} state={state} lang={lang} openTask={openTask}/>}
    <button className="project-task-history" aria-expanded={expanded} onClick={()=>setExpanded(v=>!v)}>{expanded?<ChevronDown size={14}/>:<ChevronRight size={14}/>} {zh?"历史任务":"Past tasks"}</button>
    {expanded&&(failed?<small className="task-inline-error" role="alert">{zh?"无法加载历史任务，请重试。":"Could not load past tasks. Try again."}</small>:past===undefined?<small className="section-empty">{zh?"加载中…":"Loading…"}</small>:past.length?<ul className="structured-task-list">{past.map(t=><TaskCard key={t.id} task={t} state={state} lang={lang} openTask={openTask} mutate={mutate}/>)}</ul>:<small className="section-empty">{zh?"暂无历史任务":"No past tasks"}</small>)}
  </div>;
}
