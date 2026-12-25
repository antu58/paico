import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { RiverEmpty } from "./RiverEmpty";
import { ArrowLeft, Circle, CircleAlert, Contrast, CircleX, CircleCheck, CircleMinus, ChevronDown, ChevronRight, Ellipsis, Pencil, Check, X, RotateCcw, CircleDashed, Play, Plus, Search, History } from "lucide-react";
import type { TaskActivity, Task, SkiffApi, Workspace } from "../api/models";
import { nodeNameForId } from "../api/nodeNames";
import { memberDisplayName } from "../api/memberNames";
import type { Mutate } from "./BotView";
import { Avatar, IconButton, Modal, Field } from "./ui";
import { DialogActions, Popover } from "./overlays";

type Lang="zh"|"en";
type OpenTask=(bot:string,session:string,activity?:TaskActivity)=>void;
const statuses={
  planned:{icon:CircleDashed,zh:"待规划",en:"Backlog"},
  todo:{icon:Circle,zh:"待办",en:"Todo"}, doing:{icon:Contrast,zh:"进行中",en:"In Progress"},
  "needs-you":{icon:CircleAlert,zh:"待你处理",en:"Needs You"}, blocked:{icon:CircleMinus,zh:"受阻",en:"Blocked"},
  done:{icon:CircleCheck,zh:"已完成",en:"Done"}, canceled:{icon:CircleX,zh:"已取消",en:"Canceled"},
};
const activeGroups = ["needs-you","doing","todo","planned"] as const;
const groups = [...activeGroups, "done", "canceled"] as const;
const groupOf = (task:Task) => task.status === "blocked" ? "needs-you" : task.status;

export function taskAttention(tasks:Task[],lang:Lang) {
  return tasks.some(t=>groupOf(t)==="needs-you") ? statuses["needs-you"][lang] : undefined;
}

const active=(t:Task)=>t.status!=="done"&&t.status!=="canceled";
const activityStatuses:Record<string,[string,string]>={
  queued:["排队中","Queued"], running:["执行中","Running"], waiting_user:["待你处理","Needs You"], "needs-you":["待你处理","Needs You"],
  succeeded:["已完成","Completed"], completed:["已完成","Completed"], done:["已完成","Completed"],
  failed:["失败","Failed"], canceled:["已取消","Canceled"], cancelled:["已取消","Canceled"],
  allowed:["已允许","Allowed"], denied:["已拒绝","Denied"], expired:["已超时失效","Expired"], confirmed:["已确认","Confirmed"],
  delivered:["已送达","Delivered"], blocked:["受阻","Blocked"],
};
function memberName(state:Workspace,id:string|null|undefined,fallback:string|null|undefined,lang:Lang){
  const bot=state.bots.find(b=>b.bot_id===id);return bot?memberDisplayName(bot,lang):fallback||"";
}
function taskTime(value:string,lang:Lang,clock=false){
  const date=new Date(value), minutes=Math.floor((Date.now()-date.getTime())/60000);
  if (!Number.isFinite(minutes)) return "";
  if(clock) return date.toLocaleTimeString(lang,{hour:"2-digit",minute:"2-digit",hour12:false});
  if(minutes<1) return lang==="zh"?"刚刚":"Now";
  if(minutes<60) return minutes+(lang==="zh"?" 分钟前":"m ago");
  return [date.getMonth()+1,date.getDate()].map(x=>String(x).padStart(2,"0")).join("-");
}

function TimelineRow({summary, children, jump, lang}:{
  summary?:string;children:React.ReactNode;jump?:()=>void;lang:Lang
}) {
  const ref=useRef<HTMLSpanElement>(null);
  const [expanded,setExpanded]=useState(false);
  const [overflow,setOverflow]=useState(false);
  const zh=lang==="zh";
  const hint=zh?"查看原消息":"View original message";
  useEffect(()=>{
    const el=ref.current;
    if (!el) return;
    const measure=()=>setOverflow(el.scrollHeight>3*parseFloat(getComputedStyle(el).lineHeight)+1);
    measure();
    if (typeof ResizeObserver==="undefined") return;
    const observer=new ResizeObserver(measure);
    observer.observe(el);
    return ()=>observer.disconnect();
  },[summary,!!jump]);
  const content=<>{children}{summary&&<span ref={ref} className="timeline-body" data-expanded={expanded}>{summary}</span>}</>;
  return <>
    {jump?<button type="button" className="timeline-row" title={hint} aria-description={hint} onClick={jump}>{content}</button>
      :<div className="timeline-row">{content}</div>}
    {summary&&overflow&&<button type="button" className="timeline-toggle" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>
      {expanded?(zh?"收起":"Collapse"):(zh?"展开":"Expand")}
    </button>}
  </>;
}

function Timeline({task,state,lang,openTask}:{task:Task;state:Workspace;lang:Lang;openTask:OpenTask}){
  const zh=lang==="zh";
  const name=memberName(state,task.bot_id,task.bot_name,lang)||(zh?"你":"You");
  return <section className="task-timeline">
    <h3>{zh?"动态":"Activity"}</h3>
    <ol>
      <li data-tone="neutral"><div className="timeline-row">
        <span><strong>{name}</strong> {zh?"创建了任务":"created the task"}</span>
        <time>{taskTime(task.created_at,lang,true)}</time>
      </div></li>
      {[...task.activities].sort((a,b)=>Date.parse(a.updated_at)-Date.parse(b.updated_at)).map(a=>{
        const done=["done","succeeded","completed","confirmed","allowed","delivered"].includes(a.status);
        const waiting=["needs-you","waiting_user"].includes(a.status);
        const running=["queued","running"].includes(a.status);
        const tone=done?"completed":waiting?"waiting":a.status==="failed" || a.status==="running"?a.status:"neutral";
        const badge=done?(zh?"节点完成":"Completed"):waiting?(zh?"待确认":"Pending"):running?(zh?"处理中":"Processing"):activityStatuses[a.status]?.[zh?0:1]||(zh?"已更新":"Updated");
        const device=nodeNameForId(state.nodes,a.node_id??undefined,a.node_alias||a.node_name||"",lang)||(zh?"设备":"device");
        const target=memberName(state,a.target_bot_id,a.target_bot_name,lang)||(zh?"派派":"Pai");
        const action=a.activity_type==="device_run"?(zh?"使用 "+device+" 执行"+(a.action_title||"任务"):"ran "+(a.action_title||"a task")+" on "+device):
          a.activity_type==="collaboration"?(zh?"与 "+target+" 协作":"worked with "+target):waiting?(zh?"等待你的确认":"requested your confirmation"):(zh?"收到你的决定":"received your decision");
        const link=a.bot_id&&a.session_id&&(a.activity_type!=="needs_you"||a.id!==task.id);
        return <li key={a.activity_type+a.id} data-tone={tone}>
          <TimelineRow summary={a.summary!==a.action_title?a.summary:undefined} lang={lang}
            jump={link?()=>openTask(a.bot_id!,a.session_id!,a):undefined}>
            <span><strong>{memberName(state,a.bot_id,null,lang)||name}</strong> {action}
              {!(waiting&&a.activity_type==="needs_you")&&<> · <span>{badge}</span></>}
            </span>
            <span className="timeline-end">
              {link && waiting && <span>{zh?"去处理":"Review"}</span>}
              <time title={a.updated_at}>{taskTime(a.updated_at,lang,true)}</time>
              {link && <ChevronRight size={13} aria-hidden/>}
            </span>
          </TimelineRow>
        </li>;
      })}
    </ol>
  </section>;
}

type TaskViewProps={showDetail?:(id:string)=>void;selected?:string;state:Workspace;lang:Lang;openTask:OpenTask;mutate:Mutate};
export function TaskCard({task,state,lang,openTask,mutate,showDetail,selected,close}:TaskViewProps & {close?:()=>void;task:Task}){
  const zh=lang==="zh", status=statuses[task.status], Icon=status?.icon||Circle;
  const note=(task.status==="done"?task.completion_note:task.status==="canceled"?task.cancel_reason:undefined)?.trim();
  const anchor=useRef<HTMLButtonElement>(null),[menu,setMenu]=useState(false),[dialog,setDialog]=useState<"edit"|"cancel"|null>(null);
  const [editStatus,setEditStatus]=useState(task.status);
  const [description,setDescription]=useState(task.description);
  const dialogVersion=useRef(task.version);
  const edit=()=>{dialogVersion.current=task.version;setMenu(false);setDescription(task.description);setTitle(task.title);setSummary(task.summary||"");setEditStatus(task.status);setDialog("edit");};
  const [title,setTitle]=useState(task.title),[summary,setSummary]=useState(task.summary||""),[busy,setBusy]=useState(false);
  const EditIcon = statuses[editStatus]?.icon ?? Circle;
  const submitting=useRef(false);
  const submit=async(action:Extract<Parameters<Mutate>[0],{type:`task.${string}`;task_id:string}>)=>{
    if(submitting.current)return;
    submitting.current=true;
    setBusy(true);
    const version=dialog?dialogVersion.current:task.version;
    if(version!==undefined)action={...action,expected_version:version};
    try{if(await mutate(action))setDialog(null);}finally{submitting.current=false;setBusy(false);}
  };
  const name=memberName(state,task.bot_id,task.bot_name,lang);
  const bot=state.bots.find(b=>b.bot_id===task.bot_id);
  const more=<button className="icon-button task-more" ref={anchor} disabled={busy} aria-label={(zh?"任务操作":"Task actions")+" · "+task.title} aria-haspopup="true" aria-expanded={menu} onClick={()=>setMenu(v=>!v)}><Ellipsis size={17}/></button>;
  return <>
    {close?<article className="task-detail" data-status={task.status}>
      <header><code className="task-code">{task.code}</code>
        <button className="task-state" disabled={busy} onClick={()=>active(task)?edit():setMenu(true)}><Icon className="task-mark" size={15}/>{status?.[lang]}<ChevronDown size={13}/></button>
        {task.status==="planned"&&<button className="task-start" disabled={busy} onClick={()=>void submit({type:"task.start",task_id:task.id})}><Play size={13}/>{zh?"开始执行":"Start task"}</button>}
        {more}<button className="icon-button" aria-label={zh?"关闭":"Close"} onClick={close}><X size={17}/></button>
      </header>
      <h2>{task.title}</h2>
      <div className="task-properties">{bot&&<Avatar bot={bot} size={16}/>}{name}</div>
      {task.description&&<p>{task.description}</p>}
      {task.done_means?.trim()&&<p><strong>{zh?"完成标准：":"Done when: "}</strong>{task.done_means}</p>}
      {task.summary&&task.summary!==task.description&&<p>{task.summary}</p>}
      {note&&note!==task.summary?.trim()&&<p><strong>{task.status==="done"?(zh?"完成说明：":"Completion note: "):(zh?"取消原因：":"Cancellation reason: ")}</strong>{note}</p>}
      <Timeline {...{task,state,lang,openTask}}/>
    </article>:<li className="structured-task" data-task-id={task.id} data-task-code={task.code} data-status={task.status} aria-current={selected===task.id}>
      <div className="macro-row">
        <button className="structured-task-link structured-task-clickable" onClick={()=>showDetail?.(task.id)}>
          <Icon className="task-mark" size={16} aria-label={status?.[lang]}/><strong>{task.title}</strong>
        </button>
        {more}
        <div className="task-meta">
          <code className="task-code">{task.code}</code>
          {bot&&<Avatar bot={bot} size={16}/>}<span>{name}</span>
          {task.status==="blocked"&&<b>{status[lang]}</b>}
          <time>{taskTime(task.updated_at,lang)}</time>
        </div>
      </div>
    </li>}
    {menu&&<Popover anchor={anchor} label={zh?"任务操作":"Task actions"} close={()=>setMenu(false)} placement="below" className="agent-menu task-action-menu">
      {!close&&task.status==="planned"&&<button onClick={()=>{setMenu(false);void submit({type:"task.start",task_id:task.id})}}><Play size={13}/>{zh?"开始执行":"Start task"}</button>}
      {task.bot_id&&task.session_id&&<button onClick={()=>{setMenu(false);openTask(task.bot_id!,task.session_id!);}}>{zh?"查看对话":"Open chat"}</button>}
      {active(task)?<>
      <button onClick={()=>{setMenu(false);void submit({type:"task.complete",task_id:task.id});}}><Check size={15}/>{zh?"标记完成":"Mark complete"}</button>
      <button onClick={edit}><Pencil size={15}/>{zh?"编辑标题/摘要":"Edit title / summary"}</button>
      <button className="danger" onClick={()=>{setMenu(false);dialogVersion.current=task.version;setDialog("cancel");}}><X size={15}/>{zh?"取消任务":"Cancel task"}</button>
      </>:<button disabled={busy} onClick={()=>{setMenu(false);void submit({type:"task.reopen",task_id:task.id});}}><RotateCcw size={15}/>{zh?"重新打开":"Reopen"}</button>}
    </Popover>}
    {dialog==="edit"&&<Modal close={()=>setDialog(null)} dismissible={!busy} closeLabel={zh?"关闭":"Close"} title={zh?"编辑任务":"Edit task"}
      onSubmit={e=>{e.preventDefault();if(title.trim())void submit({type:"task.edit",task_id:task.id,patch:{title:title.trim(),description:description.trim(),summary:summary.trim(),...(editStatus!==task.status?{status:editStatus}:{})}});}}>
      <Field label={zh?"标题":"Title"}><input value={title} onChange={e=>setTitle(e.target.value)} required maxLength={120}/></Field>
      <Field label={zh?"状态":"Status"}><span className="task-status-select" data-status={editStatus}><EditIcon size={15} className="task-mark"/><select value={editStatus} onChange={e=>setEditStatus(e.target.value as Task["status"])}>
        {task.status==="blocked"&&<option value="blocked">{statuses.blocked[lang]}</option>}
        {activeGroups.map(key=><option key={key} value={key}>{statuses[key][lang]}</option>)}
      </select></span></Field>
      <Field label={zh?"描述":"Description"}><textarea rows={4} value={description} onChange={e=>setDescription(e.target.value)} maxLength={8000}/></Field>
      <Field label={zh?"进展摘要":"Progress summary"}><textarea rows={3} value={summary} onChange={e=>setSummary(e.target.value)} maxLength={4000}/></Field>
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={()=>setDialog(null)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy||!title.trim()}>{zh?"保存":"Save"}</button></DialogActions>
    </Modal>}
    {dialog==="cancel"&&<Modal close={()=>setDialog(null)} dismissible={!busy} title={zh?"取消任务？":"Cancel task?"} closeLabel={zh?"关闭":"Close"}>
      <p>{zh?"任务将移入历史。仍在设备上运行的执行任务不会停止。":"The task will move to history. Existing device runs will not stop."}</p>
      <DialogActions><button className="secondary" disabled={busy} onClick={()=>setDialog(null)}>{zh?"返回":"Go back"}</button><button className="danger" disabled={busy} onClick={()=>void submit({type:"task.cancel",task_id:task.id})}>{zh?"取消任务":"Cancel task"}</button></DialogActions>
    </Modal>}
  </>;
}

function NewPlan({lang,mutate}:{lang:Lang;mutate:Mutate}){
  const zh=lang==="zh", label=zh?"新建任务":"New task";
  const attempt=useRef<{body:string;id:string}|undefined>(undefined);
  const [status,setStatus]=useState<"planned"|"todo">("planned");
  const Icon = statuses[status].icon;
  const [open,setOpen]=useState(false),[title,setTitle]=useState(""),[description,setDescription]=useState("");
  const [busy,setBusy]=useState(false);
  return <>
    <button className="primary" onClick={()=>{setStatus("planned");setTitle("");setDescription("");attempt.current=undefined;setOpen(true);}}><Plus size={14}/>{label}</button>
    {open&&<Modal title={label} close={()=>setOpen(false)} closeLabel={zh?"关闭":"Close"} dismissible={!busy} onSubmit={async e=>{
      e.preventDefault();
      if(!title.trim()||busy)return;
      setBusy(true);
      try {
        const fields={status,title:title.trim(),description:description.trim()};
        const body=JSON.stringify(fields);
        if(attempt.current?.body!==body)attempt.current={body,id:crypto.randomUUID()};
        if(await mutate({type:"task.create",...fields,client_request_id:attempt.current.id}))setOpen(false);
      } finally {setBusy(false);}
    }}>
      <Field label={zh?"标题":"Title"}><input autoFocus required maxLength={120} value={title} onChange={e=>setTitle(e.target.value)}/></Field>
      <Field label={zh?"状态":"Status"}><span className="task-status-select"><Icon size={15} className="task-mark"/><select value={status} onChange={e=>setStatus(e.target.value==="planned"?"planned":"todo")}>
        <option value="planned">{statuses.planned[lang]}</option><option value="todo">{statuses.todo[lang]}</option>
      </select></span></Field>
      <Field label={zh?"描述":"Description"}><textarea rows={3} maxLength={8000} value={description} onChange={e=>setDescription(e.target.value)}/></Field>
      <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={()=>setOpen(false)}>{zh?"取消":"Cancel"}</button>
        <button className="primary" disabled={busy||!title.trim()}>{zh?"创建":"Create"}</button></DialogActions>
    </Modal>}
  </>;
}

function TaskGroups({tasks,compact,...props}:TaskViewProps & {tasks:Task[];compact?:boolean}){
  return groups.map(key=>{
    const rows=tasks.filter(task=>groupOf(task)===key);
    if (!rows.length) return null;
    if(key==="planned") rows.sort((a,b)=>a.created_at.localeCompare(b.created_at)||a.id.localeCompare(b.id));
    const label=statuses[key][props.lang];
    return <section className="task-group" key={key}>
      {!compact&&<div className="task-label">{label}{props.showDetail&&<small>{rows.length}</small>}</div>}
      <ul className="structured-task-list" aria-label={label}>{rows.map(task=><TaskCard {...props} task={task} key={task.id}/>)}</ul>
    </section>;
  });
}

export type TaskListPosition = {query:string; filter:"active"|typeof groups[number]; top:number};

export function WorkspaceTasks({listWorkspaceTasks, historyRevision, schedules, position, back, ...props}:TaskViewProps & {
  back?:()=>void; position:React.RefObject<TaskListPosition | null>; schedules:()=>void; listWorkspaceTasks:SkiffApi["listWorkspaceTasks"]; historyRevision:number;
}){
  const zh = props.lang === "zh";
  const [query,setQuery] = useState(position.current?.query ?? "");
  const [filter,setFilter] = useState<TaskListPosition["filter"]>(position.current?.filter ?? "active");
  const list = useRef<HTMLDivElement>(null);
  const historical = filter==="done" || filter==="canceled";
  const [history,setHistory] = useState<Task[]>(), [failed,setFailed] = useState(false);
  const [retry,setRetry] = useState(0);
  const {tasks:open} = props.state;
  const needle = query.trim().toLowerCase();
  // An empty open projection alone cannot tell whether the workspace has older tasks.
  const checkHistory = !props.state.offline && (historical || !open.length);
  const loading = checkHistory && !history && !failed;
  useLayoutEffect(() => {
    const el = list.current!, saved = position.current;
    const top = saved?.query === query && saved.filter === filter ? saved.top : 0;
    if (!loading) el.scrollTop = top;
    return () => { position.current = {query, filter, top: loading ? top : el.scrollTop}; };
  }, [position, query, filter, loading]);
  useEffect(() => {
    if (!checkHistory) return;
    const controller = new AbortController();
    setFailed(false);
    listWorkspaceTasks(controller.signal).then(result => {
      if (!controller.signal.aborted) setHistory(result.tasks.filter(task=>!active(task)));
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [checkHistory, listWorkspaceTasks, historyRevision, open, retry]);
  const rows = historical ? (history ?? []).filter(t => t.status===filter && !open.some(row=>row.id===t.id))
    : open.filter(t => filter === "active" || groupOf(t)===filter);
  const tasks = rows.filter(t => [t.code,t.title].some(s => s?.toLowerCase().includes(needle)));
  const placeholder=zh?"搜索编号或标题":"Search code or title";
  const [selected,showDetail]=useState<string>();
  const detail=tasks.find(t=>t.id===selected);
  return <div className="task-split"><div className="tasks-page">
    <header className="tasks-top workspace-page-header">
      {back && <IconButton label={zh?"返回我的":"Back to Me"} onClick={back}><ArrowLeft size={19} strokeWidth={1.7}/></IconButton>}
      <h1 className="workspace-page-title">{zh?"任务":"Tasks"}</h1>
      <div className="actions"><NewPlan lang={props.lang} mutate={props.mutate}/></div>
    </header>
    <div className="tasks-scroll" ref={list}>
    <div className="workspace-tasks structured-tasks">
    <div className="task-toolbar">
      <div className="task-filters">
        <label className="task-filter-menu">
          {filter==="active"?(zh?"未完成":"Open"):statuses[filter][props.lang]}<ChevronDown size={14}/>
          <select aria-label={zh?"筛选任务":"Filter tasks"} value={filter} onChange={e=>setFilter(e.target.value as TaskListPosition["filter"])}>
            <option value="active">{zh?"未完成":"Open"}</option>
            {groups.map(key=><option key={key} value={key}>{statuses[key][props.lang]}</option>)}
          </select>
        </label>
        <button aria-pressed={filter==="active"} onClick={()=>setFilter("active")}>{zh?"未完成":"Open"}</button>
        {groups.map(key=>{
          const Icon=statuses[key].icon;
          return <button key={key} data-status={key} aria-pressed={filter===key} onClick={()=>setFilter(key)}>
            <Icon className="task-mark" size={14}/>{statuses[key][props.lang]}
          </button>;
        })}
        <button className="task-schedules" onClick={schedules}><History size={15}/>{zh?"定时任务":"Schedules"}</button>
      </div>
      <label className="task-search"><Search size={15}/><input type="search" aria-label={placeholder} placeholder={placeholder} value={query} onChange={e=>setQuery(e.target.value)}/></label>
    </div>
    {checkHistory && failed ? <button className="secondary" onClick={() => setRetry(v => v+1)}>
      {zh ? "无法加载任务，重试" : "Could not load tasks. Retry"}
    </button> : loading ? <p className="tasks-empty">{zh ? "加载中…" : "Loading…"}</p> :
    tasks.length ? <TaskGroups {...props} selected={selected} showDetail={showDetail} tasks={tasks} compact={filter!=="active"}/> :
    !props.state.offline && (needle || filter!=="active"
      ? <RiverEmpty scene="drift" title={needle ? (zh?"没有匹配的任务":"No matching tasks") : (zh?"没有符合条件的任务":"No tasks match this filter")}>
          <button className="secondary" onClick={()=>{setFilter("active");setQuery("");}}>
            {needle ? (filter==="active" ? (zh?"清除搜索":"Clear search") : (zh?"清除搜索和筛选":"Clear search and filters")) : (zh?"清除筛选":"Clear filter")}
          </button>
        </RiverEmpty>
      : <RiverEmpty scene="summit" title={history?.length ? (zh?"暂无未完成的任务":"No open tasks") : (zh?"暂无任务":"No tasks yet")}/>)}
    </div></div>
    </div>
    {detail&&<TaskCard {...props} task={detail} key={detail.id} close={()=>showDetail(undefined)}/>}
  </div>;
}
