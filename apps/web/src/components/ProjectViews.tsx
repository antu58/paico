import { ProjectTasks, WorkspaceTasks, NewPlan, hasStructuredTasks } from "./ProjectTasks";
import { ProjectDevices } from "./ProjectDevices";
import { nodeNameForId } from "../api/nodeNames";
import { memberDisplayName } from "../api/memberNames";
import { useEffect, useState } from "react";
import { ArrowLeft, ChevronRight, CircleHelp, Clock3, Folder, FolderPlus, ListTodo, LoaderCircle, Plus, X } from "lucide-react";
import type { Bot, Node, Project, ProjectActiveTask, ProjectGroup, Workspace, MemberRelation, SkiffApi } from "../api/models";
import { memberSummary } from "../api/bootstrap";
import type { Mutate } from "./BotView";
import { Avatar, Field, Modal, Markdown } from "./ui";
import { Drawer, DialogActions } from "./overlays";

type Lang = "zh" | "en";
type OpenTaskChat = (botId: string, sessionId: string) => void;
const taskStatuses = {
  queued: {icon: Clock3, zh: "排队中", en: "Queued"},
  running: {icon: LoaderCircle, zh: "执行中", en: "Running"},
  waiting_user: {icon: CircleHelp, zh: "等待你确认", en: "Needs you"},
};
function ActiveTasks({tasks, nodes, lang, openTask, openAll}: {
  tasks?: ProjectActiveTask[]; nodes: readonly Node[]; lang: Lang; openTask: OpenTaskChat; openAll?: () => void;
}) {
  if (!tasks?.length) return null;
  const visible = openAll ? tasks.slice(0, 2) : tasks;
  return <ul className="project-active-tasks" aria-label={lang === "zh" ? "任务" : "Tasks"}>
    {visible.map(task => {
      const status = taskStatuses[task.status];
      const Icon = status.icon;
      const content = <>
        <Icon className="project-task-mark" size={14} aria-hidden="true"/>
        <span className="project-task-copy">
          <span className="project-task-heading"><strong>{task.title}</strong><small>{status[lang]}</small></span>
          {task.description && <span className="project-task-description">{task.description}</span>}
          <span className="project-task-meta">{[task.bot_name, nodeNameForId(nodes,task.node_id,task.node_name,lang)].filter(Boolean).join(" · ")}</span>
        </span>
      </>;
      const {session_id} = task;
      return <li key={task.worker_id}>{session_id
        ? <button type="button" className="project-task-card" data-worker-id={task.worker_id} data-status={task.status} onClick={() => openTask(task.bot_id, session_id)}>{content}</button>
        : <div className="project-task-card" data-worker-id={task.worker_id} data-status={task.status}>{content}</div>}
      </li>;
    })}
    {visible.length < tasks.length && <li className="project-task-overflow">
      <button type="button" onClick={openAll}>{lang === "zh" ? `还有 ${tasks.length-visible.length} 项任务` : `${tasks.length-visible.length} more`}</button>
    </li>}
  </ul>;
}
const date = (value?: string, lang: Lang = "zh") =>
  value
    ? new Date(value).toLocaleDateString(lang === "zh" ? "zh-CN" : "en-US", {
        year: "numeric",
        month: "short",
        day: "numeric",
      })
    : "";
const members=(state:Workspace,project:Project)=>state.bots.filter(b=>project.bot_ids.includes(b.bot_id));
const groupMembers=(state:Workspace,group:ProjectGroup)=>state.bots.filter(b=>[...(group.direct_bot_ids||[]),...state.projects.filter(p=>p.group_id===group.group_id).flatMap(p=>p.bot_ids)].includes(b.bot_id));
const summary = (b: Bot) => b.summary || memberSummary(b.role_type);
function Avatars({ bots,lang }: { bots: Bot[];lang:Lang }) {
  return (
    <div className="project-avatars">
      {bots.slice(0, 5).map((b) => (
        <span key={b.bot_id} title={memberDisplayName(b,lang)}>
          <Avatar bot={b} size={30} />
        </span>
      ))}
      {bots.length > 5 && (
        <span className="avatar-overflow">+{bots.length - 5}</span>
      )}
    </div>
  );
}
export function ProjectsGrid({
  state,
  lang,
  openProject,
  openTask,
  listProjectTasks,
  historyRevision,
  openGroup,
  newProject,
  newGroup,
  notificationEntry,
  mutate,
}: {
  state: Workspace;
  lang: Lang;
  openProject: (id: string) => void;
  openTask: OpenTaskChat;
  listProjectTasks: SkiffApi["listProjectTasks"];
  historyRevision: number;
  openGroup: (id: string) => void;
  newProject: () => void;
  newGroup: () => void;
  notificationEntry?: React.ReactNode;
  mutate: Mutate;
}) {
  const zh = lang === "zh";
  const [showTasks,setShowTasks]=useState(false);
  const cards = [
    ...state.groups.map((g) => ({ kind: "group" as const, data: g })),
    ...state.projects
      .filter((p) => !p.group_id)
      .map((p) => ({ kind: "project" as const, data: p })),
  ].sort((a, b) =>
    (b.data.created_at || "").localeCompare(a.data.created_at || ""),
  );
  return (
    <div className="projects-page">
      <header className="projects-top workspace-page-header">
        <h1 className="workspace-page-title">{showTasks?(zh?"任务":"Tasks"):(zh?"项目":"Projects")}</h1>
        <div className="actions">
          <button className="secondary task-view-switch" onClick={()=>setShowTasks(!showTasks)}
            aria-label={showTasks?(zh?"项目视图":"Project view"):(zh?"任务视图":"Task view")}>
            {showTasks?<Folder size={15}/>:<ListTodo size={15}/>}<span>{showTasks?(zh?"项目":"Projects"):(zh?"任务":"Tasks")}</span>
          </button>
          {!showTasks&&<><button className="secondary new-group" onClick={newGroup} aria-label={zh ? "新建项目组" : "New Group"}>
            <FolderPlus size={17} /><span>{zh ? "新建项目组" : "New Group"}</span>
          </button>
          <button className="primary" onClick={newProject}>
            <Plus size={15} />
            {zh ? "新建项目" : "New Project"}
          </button></>}
          {notificationEntry}
        </div>
      </header>
      <div className="projects-scroll" key={String(showTasks)}>
        {showTasks?<WorkspaceTasks state={state} lang={lang} mutate={mutate} openTask={openTask} openProject={openProject}/>:<>
        <div className="projects-grid">
          {cards.map((card) => {
            const group = card.kind === "group" ? card.data : undefined,
              project = card.kind === "project" ? card.data : undefined;
            const data = card.data,
              bots = group
                ? groupMembers(state, group)
                : members(state, project!);
            return (
              <article
                key={group?.group_id || project!.project_id}
                className={"project-card" + (group ? " group-card" : "")}
              >
                <div className="project-card-meta">
                  <span
                    className={"project-pill" + (group ? " group-pill" : "")}
                  >
                    {data.code}
                  </span>
                  <time>{date(data.created_at, lang)}</time>
                </div>
                <h2><button type="button" className="project-card-open"
                  onClick={() => group ? openGroup(group.group_id) : openProject(project!.project_id)}>{data.name}</button></h2>
                <p>{data.description}</p>
                {project && (hasStructuredTasks(project,state)?<ProjectTasks project={project} state={state} lang={lang} mutate={mutate} historyRevision={historyRevision} listProjectTasks={listProjectTasks} openTask={openTask} compact openAll={()=>openProject(project.project_id)}/>:<ActiveTasks tasks={project.active_tasks} nodes={state.nodes} lang={lang} openTask={openTask} openAll={() => openProject(project.project_id)}/>) }
                <div className="project-card-foot">
                  <Avatars lang={lang} bots={bots} />
                  {group&&<span>{zh?`${group.project_ids.length} 个项目`:`${group.project_ids.length} projects`}</span>}
                </div>
              </article>
            );
          })}
        </div>
        {!cards.length && (
          <p className="projects-empty">
            {zh ? "还没有项目" : "No projects yet"}
          </p>
        )}
        </>}
      </div>
    </div>
  );
}
function MemberRow({
  bot,lang,
  projectName,
  relationDescription,
  open,
}: {
  bot: Bot;lang:Lang;
  projectName?: string;
  relationDescription?:string;
  open: () => void;
}) {
  return (
    <button className="project-member" onClick={open}>
      <Avatar bot={bot} size={34} />
      <div>
        <strong>{memberDisplayName(bot,lang)}</strong>
        <small>{summary(bot)}</small>
        {relationDescription&&<small className="member-relation-description">{relationDescription}</small>}
      </div>
      {projectName && <span className="project-pill">{projectName}</span>}
      <ChevronRight size={15} />
    </button>
  );
}
function DrawerSection({
  title,
  actions,
  children,
}: {
  title: string;
  actions?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <section className="project-section">
      <header>
        <h3>{title}</h3>
        {actions}
      </header>
      {children}
    </section>
  );
}
function Info({
  data,
  save,
  lang,
}: {
  data: Project | ProjectGroup;
  save: (name: string, description: string) => Promise<boolean>;
  lang: Lang;
}) {
  const [editing, setEditing] = useState(false),
    [name, setName] = useState(data.name),
    [description, setDescription] = useState(data.description);
  return (
    <DrawerSection
      title={lang === "zh" ? "简介" : "Description"}
      actions={
        <button
          className="secondary"
          onClick={() => {
            setName(data.name);
            setDescription(data.description);
            setEditing(true);
          }}
        >
          {lang === "zh" ? "编辑" : "Edit"}
        </button>
      }
    >
      <p className="project-description">{data.description || "—"}</p>
      {editing && (
        <Modal
          title={lang === "zh" ? "编辑简介" : "Edit description"}
          close={() => setEditing(false)}
          onSubmit={async (e) => {
            e.preventDefault();
            if (await save(name, description)) setEditing(false);
          }}
        >
          <Field label={lang === "zh" ? "名称" : "Name"}>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label={lang === "zh" ? "简介" : "Description"}>
            <textarea
              rows={4}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </Field>
          <DialogActions>
            <button className="primary">
              {lang === "zh" ? "保存" : "Save"}
            </button>
          </DialogActions>
        </Modal>
      )}
    </DrawerSection>
  );
}
export function ProjectDrawer({
  project, focusCode,
  group,
  state,
  lang,
  mutate,
  close,
  openProject,
  openGroup,
  openBot,
  openTask,
  listProjectTasks,
  historyRevision,
  listProjectActiveTasks,
  newProject,
}: {
  project?: Project;
  focusCode?: string;
  group?: ProjectGroup;
  state: Workspace;
  lang: Lang;
  mutate: Mutate;
  close: () => void;
  openProject: (id: string) => void;
  openGroup: (id: string) => void;
  openBot: (id: string) => void;
  openTask: OpenTaskChat;
  listProjectTasks: SkiffApi["listProjectTasks"];
  historyRevision: number;
  listProjectActiveTasks: SkiffApi["listProjectActiveTasks"];
  addBot?: (id: string) => void;
  newProject: (group: string) => void;
}) {
  const zh = lang === "zh",
    data = project || group;
  if (!data) return null;
  const parent = project
    ? state.groups.find((g) => g.group_id === project.group_id)
    : undefined;
  return (
    <Drawer
      label={zh ? "项目详情" : "Project details"}
      side="right"
      close={close}
      wide
    >
      <div className="project-drawer">
        <header className="project-drawer-head">
          <div className="project-drawer-meta">
            {parent && (
              <button
                className="project-back"
                onClick={() => openGroup(parent.group_id)}
              >
                <ArrowLeft size={15} />
                {zh ? "返回" : "Back to"} {parent.name}
              </button>
            )}
            <button
              className="icon-button"
              aria-label={zh ? "关闭" : "Close"}
              onClick={close}
            >
              <X size={19} />
            </button>
          </div>
          <div className="project-card-meta">
            <span className={"project-pill" + (!project ? " group-pill" : "")}>
              {data.code}
            </span>
            <time>{date(data.created_at, lang)}</time>
          </div>
          <h2>{data.name}</h2>
          <div className="project-drawer-avatars"><Avatars lang={lang} bots={project?members(state,project):groupMembers(state,group!)}/></div>
        </header>
        <div
          className="project-drawer-body"
          key={project?.project_id || group!.group_id}
        >
          {project ? (
            <ProjectDetail
              project={project} focusCode={focusCode}
              state={state}
              lang={lang}
              mutate={mutate}
              close={close}
              openBot={openBot}
              openTask={openTask}
              historyRevision={historyRevision} listProjectTasks={listProjectTasks}
              listProjectActiveTasks={listProjectActiveTasks}
            />
          ) : (
            <GroupDetail
              group={group!}
              state={state}
              lang={lang}
              mutate={mutate}
              close={close}
              openBot={openBot}
              openProject={openProject}
              openTask={openTask}
              historyRevision={historyRevision} listProjectTasks={listProjectTasks}
              newProject={() => newProject(group!.group_id)}
            />
          )}
        </div>
      </div>
    </Drawer>
  );
}
function ProjectDetail({
  project, focusCode,
  state,
  lang,
  mutate,
  close,
  openBot,
  openTask,
  listProjectTasks,
  historyRevision,
  listProjectActiveTasks,
}: {
  project: Project;
  focusCode?: string;
  state: Workspace;
  lang: Lang;
  mutate: Mutate;
  close: () => void;
  openBot: (id: string) => void;
  openTask: OpenTaskChat;
  listProjectTasks: SkiffApi["listProjectTasks"];
  historyRevision: number;
  listProjectActiveTasks: SkiffApi["listProjectActiveTasks"];
}) {
  const zh=lang==="zh",[confirm,setConfirm]=useState(false),[memberPicker,setMemberPicker]=useState(false);
  const save=(patch:Partial<Project>)=>mutate({type:"project.save",project:{...project,...patch}});
  const linkedMembers=members(state,project);
  // The drawer is keyed by project. A later workspace projection wins over
  // the request that was started when this drawer opened.
  const [initialTasks] = useState(project.active_tasks);
  const [detailTasks, setDetailTasks] = useState<ProjectActiveTask[]>();
  useEffect(() => {
    if(hasStructuredTasks(project,state))return;
    const controller = new AbortController();
    listProjectActiveTasks(project.project_id, controller.signal).then(tasks => {
      if (!controller.signal.aborted) setDetailTasks(tasks);
    }).catch(() => { /* The synchronized project still supplies the list. */ });
    return () => controller.abort();
  }, [project.project_id, listProjectActiveTasks]);
  const tasks = project.active_tasks === initialTasks ? detailTasks ?? initialTasks : project.active_tasks;
  return (<>
    {hasStructuredTasks(project,state)?<DrawerSection title={zh?"任务":"Tasks"} actions={<NewPlan project={project} lang={lang} mutate={mutate}/>}><ProjectTasks project={project} focusCode={focusCode} state={state} lang={lang} mutate={mutate} historyRevision={historyRevision} listProjectTasks={listProjectTasks} openTask={openTask}/></DrawerSection>:Boolean(tasks?.length) && <DrawerSection title={zh ? "任务" : "Tasks"}>
      <ActiveTasks tasks={tasks} nodes={state.nodes} lang={lang} openTask={openTask}/>
    </DrawerSection>}
    <Info data={project} lang={lang} save={(name,description)=>save({name,description})}/>
    <SharedContext data={project} lang={lang} save={context_note=>save({context_note})}/>
    <DrawerSection title={zh?"派派":"Pais"} actions={<button className="secondary" onClick={()=>setMemberPicker(true)}><Plus size={14}/>{zh?"关联派派":"Link Pais"}</button>}>
      {linkedMembers.map(b=><MemberRow lang={lang} key={b.bot_id} bot={b} relationDescription={project.members?.find(m=>m.bot_id===b.bot_id)?.relation_description} open={()=>openBot(b.bot_id)}/>)}
      {!linkedMembers.length&&<p className="section-empty">{zh?"暂无派派":"No Pais"}</p>}
      {memberPicker&&<MemberPicker state={state} ids={project.bot_ids} relations={project.members} lang={lang} close={()=>setMemberPicker(false)} save={(bot_ids,members)=>save({bot_ids,members})}/>}
    </DrawerSection>
    <ProjectDevices project={project} state={state} lang={lang} mutate={mutate}/>
    <DrawerSection title={zh?"项目组":"Project group"}>
      <div className="project-add-row"><select aria-label={zh?"所属项目组":"Project group"} value={project.group_id||""} onChange={e=>void save({group_id:e.target.value||null})}><option value="">{zh?"独立项目":"Independent"}</option>{state.groups.map(g=><option key={g.group_id} value={g.group_id}>{g.code} {g.name}</option>)}</select>{!project.group_id&&<button className="secondary" onClick={async()=>{if(await mutate({type:"group.create",data:{name:"",description:"",project_ids:[project.project_id]}}))close();}}>{zh?"升级为项目组":"Convert to group"}</button>}</div>
    </DrawerSection>
      <button className="danger" onClick={() => setConfirm(true)}>
        {zh ? "删除项目" : "Delete project"}
      </button>
      {confirm && (
        <Modal
          title={zh ? "确认删除项目" : "Delete project?"}
          close={() => setConfirm(false)}
        >
          <p>
            {zh
              ? `删除「${project.name}」后会同步相关派派的记忆，派派本身及会话将保留。`
              : `Delete ${project.name} and sync Pai memory. Pais and conversations are retained.`}
          </p>
          <DialogActions>
            <button className="secondary" onClick={() => setConfirm(false)}>
              {zh ? "取消" : "Cancel"}
            </button>
            <button
              className="danger"
              onClick={async () => {
                if (
                  await mutate({
                    type: "project.delete",
                    project_id: project.project_id,
                  })
                )
                  close();
              }}
            >
              {zh ? "删除" : "Delete"}
            </button>
          </DialogActions>
        </Modal>
      )}
    </>
  );
}
function GroupDetail({
  group,
  state,
  lang,
  mutate,
  close,
  openProject,
  openTask,
  listProjectTasks,
  historyRevision,
  openBot,
  newProject,
}: {
  group: ProjectGroup;
  state: Workspace;
  lang: Lang;
  mutate: Mutate;
  close: () => void;
  openProject: (id: string) => void;
  openTask: OpenTaskChat;
  listProjectTasks: SkiffApi["listProjectTasks"];
  historyRevision: number;
  openBot: (id: string) => void;
  newProject: () => void;
}) {
  const zh = lang === "zh",
    [adding, setAdding] = useState(""),
    [memberPicker,setMemberPicker]=useState(false),
    [confirm, setConfirm] = useState(false);
  const projects = state.projects.filter((p) => p.group_id === group.group_id),
    available = state.projects.filter((p) => !p.group_id);
  return (
    <>
      <Info
        data={group}
        lang={lang}
        save={(name, description) =>
          mutate({
            type: "group.update",
            group: { ...group, name, description },
          })
        }
      />
      <SharedContext data={group} lang={lang} save={context_note=>mutate({type:"group.update",group:{...group,context_note}})}/>
      <DrawerSection
        title={zh ? "项目列表" : "Projects"}
        actions={
          <button className="secondary" onClick={newProject}>
            <Plus size={14} />
            {zh ? "在组内新建项目" : "New project"}
          </button>
        }
      >
        {!projects.length && <p className="section-empty">{zh ? "暂无项目" : "No projects"}</p>}
        {projects.map((p) => (
          <div key={p.project_id}>
            <div className="project-detail-row">
              <button
                className="project-child"
                onClick={() => openProject(p.project_id)}
              >
                <Folder size={18} />
                <div>
                  <strong><code>{p.code}</code> {p.name}</strong>
                  <small>{p.description}</small>
                </div>
                <ChevronRight size={15} />
              </button>
              <button
                className="secondary"
                onClick={() =>
                  void mutate({
                    type: "project.save",
                    project: { ...p, group_id: null },
                  })
                }
              >
                {zh ? "移出" : "Remove"}
              </button>
            </div>
            {hasStructuredTasks(p,state)?<ProjectTasks project={p} state={state} lang={lang} mutate={mutate} historyRevision={historyRevision} listProjectTasks={listProjectTasks} openTask={openTask} compact openAll={()=>openProject(p.project_id)}/>:<ActiveTasks tasks={p.active_tasks} nodes={state.nodes} lang={lang} openTask={openTask} openAll={() => openProject(p.project_id)}/>}
          </div>
        ))}
        <div className="project-add-row">
          <select
            aria-label={zh ? "选择独立项目" : "Choose project"}
            value={adding}
            onChange={(e) => setAdding(e.target.value)}
          >
            <option value="">{zh ? "选择独立项目" : "Choose project"}</option>
            {available.map((p) => (
              <option key={p.project_id} value={p.project_id}>
                {p.name}
              </option>
            ))}
          </select>
          <button
            className="secondary"
            disabled={!available.some((p) => p.project_id === adding)}
            onClick={async () => {
              const p = available.find((p) => p.project_id === adding);
              if (
                p &&
                (await mutate({
                  type: "project.save",
                  project: { ...p, group_id: group.group_id },
                }))
              )
                setAdding("");
            }}
          >
            {zh ? "添加已有项目" : "Add existing"}
          </button>
        </div>
      </DrawerSection>
      <DrawerSection title={zh?"派派":"Pais"} actions={<button className="secondary" onClick={()=>setMemberPicker(true)}><Plus size={14}/>{zh?"关联派派":"Link Pais"}</button>}>
       {groupMembers(state,group).map(b=><MemberRow lang={lang} key={b.bot_id} bot={b} relationDescription={group.members?.find(m=>m.bot_id===b.bot_id)?.relation_description} open={()=>openBot(b.bot_id)}/>)}
       {!groupMembers(state,group).length&&<p className="section-empty">{zh?"暂无派派":"No Pais"}</p>}
       {memberPicker&&<MemberPicker state={state} ids={group.direct_bot_ids||[]} relations={group.members} lang={lang} close={()=>setMemberPicker(false)} save={(direct_bot_ids,members)=>mutate({type:"group.update",group:{...group,direct_bot_ids,members}})}/>}
      </DrawerSection>
      <button className="danger" onClick={() => setConfirm(true)}>
        {zh ? "删除项目组" : "Delete group"}
      </button>
      {confirm && (
        <Modal
          title={zh ? "确认删除项目组" : "Delete group?"}
          close={() => setConfirm(false)}
        >
          <p>
            {zh
              ? "删除后同步相关派派记忆，组内项目恢复独立，派派及会话保留。"
              : "Pai memory is synchronized; child projects become independent and Pais remain."}
          </p>
          <DialogActions>
            <button className="secondary" onClick={() => setConfirm(false)}>
              {zh ? "取消" : "Cancel"}
            </button>
            <button
              className="danger"
              onClick={async () => {
                if (
                  await mutate({
                    type: "group.delete",
                    group_id: group.group_id,
                  })
                )
                  close();
              }}
            >
              {zh?"删除":"Delete"}
            </button>
          </DialogActions>
        </Modal>
      )}
    </>
  );
}

function SharedContext({data,lang,save}:{data:Project|ProjectGroup;lang:Lang;save:(note:string)=>Promise<boolean>}) {
 const zh=lang==="zh",[editing,setEditing]=useState(false),[note,setNote]=useState(data.context_note||"");
 return <DrawerSection title={zh?"共享信息":"Shared Context"} actions={<button className="secondary" onClick={()=>{setNote(data.context_note||"");setEditing(true);}}>{zh?"编辑":"Edit"}</button>}>
 {data.context_note?<div className="shared-context"><Markdown content={data.context_note}/></div>:<p className="section-empty">{zh?"暂无共享信息":"No shared context"}</p>}
 {editing&&<Modal title={zh?"编辑共享信息":"Edit shared context"} close={()=>setEditing(false)} onSubmit={async e=>{e.preventDefault();if(await save(note))setEditing(false);}}><Field label={zh?"共享信息":"Shared Context"}><textarea rows={9} value={note} onChange={e=>setNote(e.target.value)}/></Field><DialogActions><button className="primary">{zh?"保存":"Save"}</button></DialogActions></Modal>}
 </DrawerSection>;
}
function MemberPicker({state,ids,relations=[],lang,close,save}:{state:Workspace;ids:string[];relations?:MemberRelation[];lang:Lang;close:()=>void;save:(ids:string[],relations:MemberRelation[])=>Promise<boolean>}) {
 const zh=lang==="zh",[selected,setSelected]=useState(ids),[descriptions,setDescriptions]=useState<Record<string,string>>(Object.fromEntries(relations.map(m=>[m.bot_id,m.relation_description]))),[busy,setBusy]=useState(false);
 return <Modal title={zh?"关联已有派派":"Link existing Pais"} close={close} dismissible={!busy} onSubmit={async e=>{e.preventDefault();setBusy(true);try{if(await save(selected,selected.map(bot_id=>({bot_id,relation_description:descriptions[bot_id]||""}))))close();}finally{setBusy(false);}}}>
 <div className="group-project-picker">{state.bots.map(b=><div className="member-relation-option" key={b.bot_id}><label className="question-option"><input type="checkbox" checked={selected.includes(b.bot_id)} onChange={e=>setSelected(old=>e.target.checked?[...old,b.bot_id]:old.filter(id=>id!==b.bot_id))}/><Avatar bot={b} size={24}/><span>{memberDisplayName(b,lang)}<small className="question-option-detail">{b.summary}</small></span></label>{selected.includes(b.bot_id)&&<textarea rows={2} maxLength={1000} aria-label={(zh?"关系描述：":"Relationship: ")+memberDisplayName(b,lang)} placeholder={zh?"关系描述（可选）":"Relationship (optional)"} value={descriptions[b.bot_id]||""} onChange={e=>setDescriptions(d=>({...d,[b.bot_id]:e.target.value}))}/>}</div>)}</div>
 <DialogActions><button type="button" className="secondary" onClick={close}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={busy}>{zh?"保存":"Save"}</button></DialogActions></Modal>;
}
