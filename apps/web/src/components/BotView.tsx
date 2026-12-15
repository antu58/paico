import { useToast } from "./Toast";
import type {PlatformChatDefaults} from "../api/models";
import { avatarState } from "../api/avatarState";
import type { LiveChat } from "../api/chatStreams";
import { WorkspaceActionQuestion } from "./WorkspaceActionQuestion";
import { UserAvatar } from "./UserAvatar";
import { memberDisplayName } from "../api/memberNames";
import {
  GroupQuestion,
  ItemQuestion,
  ProjectRelationQuestion,
  QuestionOptions,
} from "./QuestionCard";
import { cleanClientError } from "../api/clientErrors";
import { AgentApproval } from "./AgentApproval";
import { WorkerDecisionQuestion } from "./WorkerDecisionQuestion";
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowUp,
  MoreHorizontal,
  Square,
  Zap,
  PanelLeftOpen,
  CircleCheck,
  Clock3,
  Forward,
  ListTodo,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  Workflow,
  X,
} from "lucide-react";
import {
  type Action,
  type Attachment,
  type LocalFileRef,
  maxLocalFiles,
  type SkiffApi,
  type Bot,
  type Item,
  type Message,
  type Session,
  type Workspace,
  type Worker,
  type WorkerSummary,
  type ExecutionRoute,
  onlineAgents,
  type Node as DeviceNode,
  now,
} from "../api/models";
import {
  Avatar,
  AvatarPicker,
  Empty,
  Field,
  IconButton,
  Markdown,
  Modal,
  Section,
  Thinking,
} from "./ui";
import { activeOutgoingCollaborations, chatMessages, decisionRef, isActiveWorker, sessionWorkers, sessionDisplayTitle } from "../api/sessions";
import { Popover } from "./overlays";
import { WorkerCancelButton, type WorkerCancelAction } from "./WorkerCancelButton";
import { CollaborationCard, TaskStatus } from "./CollaborationCard";
import { nodeDisplayName, nodeNameForId } from "../api/nodeNames";
import type { MemorySaveStatus } from "../api/memorySaveStatus";
import { MemorySaveHint } from "./MemorySaveHint";
import { DeviceIcon } from "./NodeActions";
import { AttentionBookmark } from "./AttentionBookmark";
import { attentionEntries, type AttentionEntry } from "../api/attention";
import { RunningSessionsBookmark } from "./RunningSessionsBookmark";
import { SessionChannel, sessionChannelLabel } from "./SessionChannel";
import { AllSessions } from "./SessionList";
import { MemberSkillsDialog, sameSkillSet } from "./MemberSkillsDialog";
import { Drawer, WebMemberDrawer, useMediaQuery } from "./overlays";
import type { LocalTurn } from "../api/localChatTurns";
import type { AttachmentDraft } from "../api/attachmentDrafts";
import { isChatImage } from "../api/deviceFiles";
import { attachmentErrorMessage, imageMimeTypes, maxMessageAttachments, maxMessageImageBytes } from "../api/attachments";
import { DraftAttachments, MessageAttachments } from "./ChatAttachments";
import { DraftLocalFiles, MessageLocalFiles } from "./ChatLocalFiles";
import { hasDraftContent, type LocalFileDraft } from "../api/chatDrafts";
import type { ChatFileSelection } from "../desktop";
import { MemberConnectors } from "./MemberConnectors";
import type { MemberConnectorApi } from "../api/types";
export type Mutate = (action: Action, onError?: (message: string) => void) => Promise<boolean>;
const messageClocks = {
  zh: new Intl.DateTimeFormat("zh-CN", {hour: "2-digit", minute: "2-digit"}),
  en: new Intl.DateTimeFormat("en-US", {hour: "2-digit", minute: "2-digit"}),
};

function MessageTimestamp({value, lang}: {value?: string; lang: "zh" | "en"}) {
  if (!value || !/^\d{4}-\d{2}-\d{2}T/.test(value)) return null;
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return null;
  return <time className="message-time" dateTime={value}>{messageClocks[lang].format(date)}</time>;
}

function MessageSource({source, lang}: {source: NonNullable<Message["source"]>; lang: "zh" | "en"}) {
  const zh = lang === "zh";
  const forward = {feishu: zh ? "来自飞书" : "From Feishu", wechat: zh ? "来自企业微信" : "From WeCom",
    webhook: zh ? "来自 Webhook" : "From Webhook", session: zh ? "来自其他会话" : "From another chat"};
  const label = source.kind === "collaboration"
    ? (zh ? "来自 " : "From ") + (source.bot_name || (zh ? "派派" : "a Pai"))
    : forward[source.channel];
  return label ? <small className="message-source">{label}</small> : null;
}
// A pending route is a live confirmation, not a historical transcript.
function executionCardContent(message: Message, nodes: readonly DeviceNode[], lang: "zh" | "en") {
  const route=message.execution_route;
  if(!route?.node_id || !route.node_name || !route.message || message.card_status)return message.content;
  const name=nodeNameForId(nodes,route.node_id,route.node_name,lang);
  const oldLabel="设备 "+route.node_name;
  if(!route.message.includes(oldLabel))return message.content;
  const escaped=name.replace(/[!-/:-@[-`{-~]/g,"\\$&");
  return message.content.replace(route.message,()=>route.message.replace(oldLabel,()=>"设备 "+escaped));
}
export function ExecutionQuestion({route,disabled,openNode,submit,cancel,lang="zh",nodes=[]}:{route:ExecutionRoute;nodes?:readonly DeviceNode[];lang?:"zh"|"en";disabled:boolean;openNode:(id:string)=>void;submit:(node?:string,path?:string)=>Promise<boolean>;cancel:()=>Promise<boolean>}) {
  const [selected,setSelected]=useState<string[]>(route.status==="ready"&&route.node_id?[route.node_id]:[]);
  const [custom,setCustom]=useState("");const [path,setPath]=useState("");const [busy,setBusy]=useState(false);
  const options=route.options||[];
  const node=route.status==="ready"?route.node_id:selected.find(id=>options.some(n=>n.id===id&&n.online))||route.node_id;
  useEffect(()=>{setSelected(route.status==="ready"&&route.node_id?[route.node_id]:[]);setPath("");},[route.status,route.node_id]);
  const t=(zh:string,en:string)=>lang==="en"?en:zh;
  const run=async(action:()=>Promise<boolean>)=>{setBusy(true);try{await action();}finally{setBusy(false);}};
  return <div className="question-card">
    {route.status!=="ready"&&options.length>0&&<QuestionOptions field={{id:"execution_node",label:t("选择设备","Choose a device"),mode:"single",options:options.map(n=>({id:n.id,label:nodeNameForId(nodes,n.id,n.name,lang),online:n.online,recommended:n.recommended})),custom_input:false}} selected={selected} setSelected={value=>{setSelected(value);setPath("");}} custom={custom} setCustom={setCustom} disabled={disabled||busy} lang={lang}/>}
    {node&&node!=="cloud"&&node!=="node-cloud"&&<Field label={t("工作文件夹（可选）","Working folder (optional)")}><input value={path} onChange={e=>setPath(e.target.value)} disabled={disabled||busy}/></Field>}
    <div className="actions">
      {(node||route.node_id)&&<button className="secondary" onClick={()=>openNode(node||route.node_id!)}>{t("查看设备","View device")}</button>}
      {!disabled&&<button className="secondary ghost" disabled={busy} onClick={()=>void run(cancel)}>{t("取消","Cancel")}</button>}
      <button className="primary" disabled={disabled||busy||!node} onClick={()=>void run(()=>submit(node,path||undefined))}>{disabled?t("已处理","Handled"):route.status!=="ready"&&!selected[0]&&route.node_id?t("重新检查并提交","Recheck and submit"):t("确认提交任务","Confirm task")}</button>
    </div>
  </div>;
}
export const itemLabels = {
  planned: "待规划",
  "needs-you": "待你处理",
  "in-progress": "进行中",
  completed: "已完成",
  cancelled: "已取消",
};
export function resolveItem(item: Item, choice: string, author: string): Item {
  return {
    ...item,
    status: "completed",
    resolution: choice,
    comments: [...item.comments, { author, text: choice, at: now() }],
  };
}
export function WorkerCard({
  worker,
  state,
  lang = "zh",
  cancellation,
}: {
  worker: Worker;
  state: Workspace;
  lang?: "zh" | "en";
  cancellation?: WorkerCancelAction;
}) {
  const label =
    onlineAgents(state,lang).find((a) => a.id === worker.agent_id)?.label ??
    state.nodes
      .flatMap((n) =>
        n.agents.map((a) => [a.agent_id, nodeDisplayName(n,lang) + " · " + a.kind]),
      )
      .find((a) => a[0] === worker.agent_id)?.[1] ??
    worker.agent_id;
  const device = state.nodes.find(n => n.node_id === worker.node_id || n.agents.some(a => a.agent_id === worker.agent_id));
  const deviceLabel = device ? nodeDisplayName(device,lang) : (lang === "zh" ? "设备" : "Device");
  const detail = ["queued","running","waiting_user","succeeded","failed","canceled","cancelled","completed"].includes(worker.detail) ? "" : worker.detail;
  return (
    <div className="embed worker-card">
      <div className="embed-head">
        <span className="embed-icon">
          {device ? <DeviceIcon node={device} size={16}/> : <Workflow size={16}/>}
        </span>
        <strong className="collaboration-name" title={label}>{deviceLabel}</strong>
        <span className="collaboration-title" title={worker.title}>{worker.title}</span>
        <TaskStatus status={worker.status} label={{
              running: lang === "zh" ? "执行中" : "Running",
              completed: lang === "zh" ? "已完成" : "Completed",
              failed: lang === "zh" ? "失败" : "Failed",
              queued: lang === "zh" ? "排队中" : "Queued",
              waiting_user: lang === "zh" ? "等待你确认" : "Waiting for you",
              canceled: lang === "zh" ? "已取消" : "Canceled",
            }[worker.status]}/>
        {cancellation && isActiveWorker(worker.status) && <WorkerCancelButton id={worker.worker_id} lang={lang} action={cancellation}/>}
      </div>
      {worker.progress_known !== false && (
        <progress
          className="progress"
          aria-label={lang === "zh" ? "任务进度" : "Task progress"}
          max={100}
          value={Math.min(100, Math.max(0, worker.progress))}
        />
      )}
      {(detail || worker.progress_known !== false) && <div className="worker-detail">
        <span>{detail}</span>
        {worker.progress_known !== false && <span>{worker.progress}%</span>}
      </div>}
    </div>
  );
}
export function SessionWorkerCard({worker,lang="zh",cancellation}:{worker:WorkerSummary;lang?:"zh"|"en";cancellation?:WorkerCancelAction}) {
  const labels:Record<WorkerSummary["status"],string>=lang==="zh"
    ? {queued:"排队中",running:"执行中",waiting_user:"等待你确认",succeeded:"已完成",failed:"失败",canceled:"已取消",cancelled:"已取消"}
    : {queued:"Queued",running:"Running",waiting_user:"Waiting for you",succeeded:"Completed",failed:"Failed",canceled:"Canceled",cancelled:"Canceled"};
  const status=worker.status==="succeeded"?"completed":worker.status==="cancelled"?"canceled":worker.status;
  return <div className="embed worker-card"><div className="embed-head"><span className="embed-icon"><Workflow size={16}/></span><div><strong>{lang==="zh"?"执行任务":"Task"}</strong></div><TaskStatus status={status} label={labels[worker.status]}/>{cancellation && isActiveWorker(worker.status) && <WorkerCancelButton id={worker.id} lang={lang} action={cancellation}/>}</div>{(worker.summary||worker.error)&&<div className="worker-detail"><span>{worker.error||worker.summary}</span></div>}</div>;
}
export function ItemCard({
  item, activityID, lang="zh",
  mutate,
  author,
}: {
  item: Item;
  activityID?: string;
  lang?: "zh"|"en";
  mutate: Mutate;
  author: string;
  open: () => void;
}) {
  return (
    <div id={"item-" + item.item_id} tabIndex={-1} className={"embed item-card " + item.status}>
      <div className="embed-head">
        <span className="embed-icon amber">
          <ListTodo size={17} />
        </span>
        <div>
          <strong>{item.code&&<code className="task-code">{item.code}</code>} {item.title}</strong>
          <small>{lang==="zh"?itemLabels[item.status]:({planned:"Backlog","needs-you":"Needs You","in-progress":"In Progress",completed:"Done",cancelled:"Canceled"})[item.status]}</small>
        </div>
      </div>
      <p>{item.description}</p>
      {item.status === "needs-you" ? (
        item.question_card ? (
          <ItemQuestion
            lang={lang}
            card={item.question_card}
            submit={(decision) =>
              mutate({
                type: "item.update", activity_id: activityID,
                item: resolveItem(item, decision, author),
              })
            }
          />
        ) : (
          <div className="actions">
            {item.options.map((v, i) => (
              <button
                key={v}
                className={i === 0 ? "primary" : "secondary"}
                onClick={() =>
                  void mutate({
                    type: "item.update", activity_id: activityID,
                    item: resolveItem(item, v, author),
                  })
                }
              >
                {v}
              </button>
            ))}
          </div>
        )
      ) : (
        item.resolution && (
          <p className="resolved">
            <CircleCheck size={15} /> {item.resolution}
          </p>
        )
      )}
    </div>
  );
}
export function BotPanel({lang="zh",bot,state,mutate,close,showClose=false,sessions,selectedSession,selectSession,requestDeleteMember,openProject=()=>{},openGroup=()=>{},draftSessionIds=[],draftPreviews,localRows,connectorApi,connectorSyncVersion=0,openConnectorSession,onIdentityActive}: {
  bot:Bot;state:Workspace;mutate:Mutate;close:()=>void;showClose?:boolean;lang?:"zh"|"en";sessions:Session[];selectedSession?:string;selectSession:(id:string)=>void;requestDeleteMember:(bot:Bot)=>void;openProject?:(id:string)=>void;openGroup?:(id:string)=>void;draftSessionIds?:string[];draftPreviews?:ReadonlyMap<string, string>;localRows?:Session[];
  connectorApi?: MemberConnectorApi; connectorSyncVersion?: number; openConnectorSession?: (id: string) => Promise<boolean>;
  onIdentityActive?: (active: boolean) => void;
}) {
  const zh=lang==="zh",[tab,setTab]=useState<"sessions"|"info">("sessions"),[avatarOpen,setAvatarOpen]=useState(false),[skillsOpen,setSkillsOpen]=useState(false);
  useEffect(() => {
    onIdentityActive?.(tab === "info");
    return () => onIdentityActive?.(false);
  }, [tab, onIdentityActive]);
  const [menuOpen,setMenuOpen]=useState(false), menuAnchor=useRef<HTMLButtonElement>(null);
  const [editing,setEditing]=useState<"name"|"summary">(),[value,setValue]=useState(""),[editError,setEditError]=useState(""),[saving,setSaving]=useState(false);
  const {show} = useToast();
  const saveFailed = (field: "avatar" | "skills" | "profile") => show(field === "avatar"
    ? (zh ? "头像保存失败，请重试。" : "Could not save the avatar. Try again.")
    : field === "skills" ? (zh ? "派派技能保存失败，请重试。" : "Could not save Pai skills. Try again.")
    : (zh ? "派派资料保存失败，请重试。" : "Could not save Pai details. Try again."), {tone:"error"});
  const latestBot=useRef(bot),saveQueue=useRef(Promise.resolve(true));
  useEffect(()=>{latestBot.current=bot;},[bot]);
  // Blur, avatar selection and skill edits may happen in quick succession.
  // Merge each patch into the latest saved member, so one edit cannot undo another.
  function saveBot(update:(value:Bot)=>Bot, field: "avatar" | "skills" = "skills"):Promise<boolean> {
    const operation=saveQueue.current.then(async()=>{
      const current=latestBot.current,next=update(current);
      if(next.name===current.name && (next.summary||"")===(current.summary||"") && next.avatar===current.avatar && next.avatar_file_id===current.avatar_file_id && next.avatar_filename===current.avatar_filename && sameSkillSet(next.skill_ids,current.skill_ids))return true;
      const ok=await mutate({type:"bot.save",bot:next}, () => {});
      if(ok) {
        if(latestBot.current===current)latestBot.current=next;
        show(field === "avatar" ? (zh ? "派派头像已更新" : "Pai avatar updated") : (zh ? "派派技能已更新" : "Pai skills updated"), {tone:"success"});
      } else saveFailed(field);
      return ok;
    });
    saveQueue.current=operation.catch(()=>{saveFailed(field);return false;});
    return saveQueue.current;
  }
  function edit(field:"name"|"summary") {
    menuAnchor.current?.focus({preventScroll: true});
    setMenuOpen(false);setEditing(field);setValue(field==="name"?memberDisplayName(bot,lang):bot.summary||"");setEditError("");
  }
  async function saveProfile(event:React.FormEvent) {
    event.preventDefault();
    if(!editing||saving)return;
    const next=editing==="name"?value.trim():value;
    if(editing==="name"&&(!next||next.length>60)){setEditError(zh?"名称不能为空，最多 60 字。":"Enter a name of up to 60 characters.");return;}
    if(editing==="summary"&&next.length>120){setEditError(zh?"简介最多 120 字。":"Summary must be at most 120 characters.");return;}
    if(next===(editing==="name"?memberDisplayName(bot,lang):bot.summary||"")){setEditing(undefined);return;}
    setSaving(true);setEditError("");
    try {
      if(await mutate({type:"bot.profile",bot_id:bot.bot_id,patch:editing==="name"?{name:next}:{summary:next}}, () => {})) {
        show(editing==="name" ? (zh ? "派派名称已更新" : "Pai name updated") : (zh ? "派派简介已更新" : "Pai summary updated"), {tone:"success"});
        setEditing(undefined);
      } else saveFailed("profile");
    } finally {setSaving(false);}
  }
  const projects=state.projects.filter(p=>p.bot_ids.includes(bot.bot_id));
  const groups=state.groups.filter(g=>(g.direct_bot_ids||[]).includes(bot.bot_id));
  return <aside className="bot-panel" aria-label={zh?"派派详情":"Pai Details"}>
    <div className="tabs">
      <button className={tab==="sessions"?"active":""} aria-pressed={tab==="sessions"} onClick={()=>setTab("sessions")}>{zh?"会话":"Chats"}</button>
      <button className={tab==="info"?"active":""} aria-pressed={tab==="info"} onClick={()=>setTab("info")}>{zh?"信息":"Info"}</button>
      {showClose&&<IconButton className="panel-close" label={zh?"折叠派派详情":"Close Pai Details"} onClick={close}><X size={18} strokeWidth={1.5}/></IconButton>}
    </div>
    <div className="panel-scroll">{tab==="sessions"?<AllSessions draftPreviews={draftPreviews} localRows={localRows} bots={state.bots} sessions={sessions} selected={selectedSession} select={selectSession} mutate={mutate} draftSessionIds={draftSessionIds} lang={lang}/>:<>
      <div className="member-profile">
        <div className="member-avatar-field">
          <button className="member-avatar-button" type="button" disabled={Boolean(bot.deleting_at||state.offline)} aria-label={zh?"更换头像":"Change avatar"} title={zh?"更换头像":"Change avatar"} onClick={()=>setAvatarOpen(true)}><Avatar bot={bot} size={54}/></button>
          <div className="member-profile-text">
            <div className="member-profile-heading"><strong title={memberDisplayName(bot,lang)}>{memberDisplayName(bot,lang)}</strong>
              {bot.deleting_at?<small>{zh?"删除中…":"Deleting…"}</small>:<button type="button" className="icon-button" ref={menuAnchor} disabled={state.offline} aria-label={zh?"派派更多操作":"More Pai actions"} aria-expanded={menuOpen} aria-haspopup="menu" onClick={()=>setMenuOpen(!menuOpen)}><MoreHorizontal size={18}/></button>}
            </div>
            {bot.summary&&<p>{bot.summary}</p>}
          </div>
          {menuOpen&&!bot.deleting_at&&<Popover className="agent-menu" label={zh?"派派更多操作":"More Pai actions"} anchor={menuAnchor} placement="below" close={()=>setMenuOpen(false)}>
            <button onClick={()=>edit("name")}>{zh?"修改名称":"Rename"}</button>
            <button onClick={()=>edit("summary")}>{zh?"编辑简介":"Edit summary"}</button>
            {bot.kind!=="secretary"&&<button className="danger" onClick={()=>{setMenuOpen(false);requestDeleteMember(bot);}}>{zh?"删除":"Delete"} </button>}
          </Popover>}
        </div>
      </div>
      {editing&&<Modal title={editing==="name"?(zh?"修改名称":"Rename"):(zh?"编辑简介":"Edit summary")} close={()=>setEditing(undefined)} closeLabel={zh?"关闭":"Close"} dismissible={!saving} onSubmit={saveProfile} footer={<div className="actions"><button type="button" className="secondary ghost" disabled={saving} onClick={()=>setEditing(undefined)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={saving} type="submit">{zh?"保存":"Save"}</button></div>}>
        {editing==="name"?<input autoFocus aria-label={zh?"名称":"Name"} aria-invalid={Boolean(editError)} value={value} maxLength={60} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/>:<><textarea autoFocus aria-label={zh?"简介":"Summary"} aria-invalid={Boolean(editError)} rows={4} maxLength={120} value={value} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/><small className="member-summary-count">{value.length}/120</small></>}
        {editError&&<p className="member-save-error" role="alert">{editError}</p>}
      </Modal>}
      {avatarOpen&&<Modal title={zh?"选择派派头像":"Choose avatar"} close={()=>setAvatarOpen(false)}><AvatarPicker ella={bot.kind==="secretary"} lang={lang} value={bot.avatar} pool={state.avatar_pool} onChange={async avatar=>{const asset=state.avatar_pool.find(a=>a.id===avatar);if(await saveBot(current=>({...current,avatar,avatar_file_id:asset?.file_id,avatar_filename:asset?.filename}),"avatar"))setAvatarOpen(false);}}/></Modal>}
      <Section title={zh?"技能":"Skills"} action={<IconButton className="member-skill-add" label={zh?"添加技能":"Add skills"} onClick={()=>setSkillsOpen(true)}><Plus size={16}/></IconButton>}>
        {!state.skills.some(s=>s.builtin!==true&&bot.skill_ids.includes(s.skill_id))&&<p className="section-empty">{zh?"暂无技能":"No skills"}</p>}
        {state.skills.filter(s=>s.builtin!==true&&bot.skill_ids.includes(s.skill_id)).map(s=><div className="compact-row" key={s.skill_id}><span>{s.name}</span><button type="button" className="text-button" onClick={()=>void saveBot(current=>({...current,skill_ids:current.skill_ids.filter(id=>id!==s.skill_id)}))}>{zh?"移除":"Remove"}</button></div>)}
      </Section>
      {skillsOpen&&<MemberSkillsDialog bot={bot} skills={state.skills} lang={lang} close={()=>setSkillsOpen(false)} save={ids=>saveBot(current=>({...current,skill_ids:ids}))}/>}
      <Section title={zh?"参与的项目":"Projects"}><div className="member-project-chips">{projects.map(p=><button key={p.project_id} className="secondary" onClick={()=>openProject(p.project_id)}><code>{p.code}</code> {p.name}{p.members?.find(m=>m.bot_id===bot.bot_id)?.relation_description&&<small>{p.members.find(m=>m.bot_id===bot.bot_id)?.relation_description}</small>}</button>)}{groups.map(g=><button key={g.group_id} className="secondary" onClick={()=>openGroup(g.group_id)}><code>{g.code}</code> {g.name}{g.members?.find(m=>m.bot_id===bot.bot_id)?.relation_description&&<small>{g.members.find(m=>m.bot_id===bot.bot_id)?.relation_description}</small>}</button>)}</div>{!projects.length&&!groups.length&&<p className="section-empty">{zh?"暂无关联项目":"No linked projects"}</p>}</Section>
      {connectorApi && openConnectorSession && <MemberConnectors key={bot.bot_id} botId={bot.bot_id} snapshot={bot.connectors} api={connectorApi} lang={lang}
        syncVersion={connectorSyncVersion} disabled={Boolean(bot.deleting_at)} openSession={openConnectorSession}/>}
    </>}</div>
  </aside>;
}
export function BotView({
  lang = "zh",
  notificationsReady = false,
  state,
  bot,
  session,
  composerDraft,
  localFileDraft,
  newDrafts=[],
  draftPreviews,
  composerFocus,
  finishComposerFocus,
  sessions,
  selectSession,
  newSession,
  closeSession,
  mutate,
  cancelWorker,
  cancelCollaboration,
  send,
  outbox, retryLocal, discardLocal,
  chatOperation,
  attachmentApi,
  connectorApi,
  connectorSyncVersion,
  openConnectorSession,
  attachmentDrafts,
  draftSessionIds,
  uploadFiles,
  removeAttachment,
  attachmentError,
  openList,
  openRunning,
  messageJump,
  finishMessageJump,
  openNode,
  openProject,
  openGroup,
  panel,
  panelLayout,
  requestDeleteMember,
  notificationEntry,
  setPanel,
  stream,
  avatarTurn,
  memorySave,
  userAvatarUrl,
}: {
  lang?: "zh" | "en";
  notificationsReady?: boolean;
  state: Workspace;
  bot: Bot;
  session?: Session;
  composerFocus?: {targetSessionID: string; requestSeq: number};
  finishComposerFocus?: (request: {targetSessionID: string; requestSeq: number}) => void;
  newDrafts?: Session[];
  draftPreviews?: ReadonlyMap<string, string>;
  composerDraft?: {text:string;setText:(text:string)=>void;takeText?:()=>((ok:boolean)=>void);temporary?:boolean;submitting?:boolean;defaults?:PlatformChatDefaults};
  localFileDraft?: LocalFileDraft;
  sessions: Session[];
  selectSession: (id: string) => void;
  newSession: () => void;
  closeSession: (id: string) => void;
  mutate: Mutate;
  cancelWorker: (workerId: string) => Promise<boolean>;
  cancelCollaboration: (id: string) => Promise<boolean>;
  send: (
    content: string,
    agent: string,
    dispatch?: boolean,
    project_id?: string,
    attachments?: Attachment[],
    delivery?: "queue" | "interrupt",
    localFiles?: LocalFileRef[],
  ) => Promise<boolean>;
  outbox: LocalTurn[];
  retryLocal: (turn:LocalTurn)=>void;
  discardLocal: (turn:LocalTurn)=>void;
  chatOperation: (action: Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) => Promise<boolean>;
  attachmentApi: Pick<SkiffApi,"attachmentContent">;
  connectorApi?: MemberConnectorApi;
  connectorSyncVersion?: number;
  openConnectorSession?: (id: string) => Promise<boolean>;
  attachmentDrafts: AttachmentDraft[];
  draftSessionIds: string[];
  uploadFiles: (files: File[]) => Promise<void>;
  removeAttachment: (draft: AttachmentDraft) => void;
  attachmentError: (message:string)=>void;
  openList: () => void;
  openRunning?: (id:string,task?:import("../api/models").ProjectTask)=>void;
  messageJump?: {sessionId: string; messageId: string};
  finishMessageJump?: (jump: {sessionId:string; messageId:string}) => void;
  openNode: (id: string) => void;
  openProject: (id: string) => void;
  openGroup: (id: string) => void;
  panel: boolean;
  panelLayout: "inline" | "drawer" | "web-drawer";
  requestDeleteMember: (bot: Bot) => void;
  notificationEntry?: React.ReactNode;
  setPanel: (v: boolean) => void;
  stream?: { session_id: string; turn_id?: string; reply: string };
  memorySave?: MemorySaveStatus;
  avatarTurn?: LiveChat;
  userAvatarUrl?: string | null;
}) {
  const mobile = useMediaQuery("(max-width: 767px)");
  const composerInput = useRef<HTMLTextAreaElement>(null);
  const appliedComposerFocus = useRef(0);
  useEffect(() => {
    if (!composerFocus || composerFocus.requestSeq === appliedComposerFocus.current ||
        !composerDraft?.temporary || composerFocus.targetSessionID !== session?.session_id || !composerInput.current) return;
    appliedComposerFocus.current = composerFocus.requestSeq;
    composerInput.current.focus({preventScroll: true});
    finishComposerFocus?.(composerFocus);
  }, [composerFocus, composerDraft?.temporary, session?.session_id, finishComposerFocus]);
  const input=composerDraft?.text??"";
  const [sendingSessions, setSendingSessions] = useState<ReadonlySet<string>>(new Set());
  const sending = session && sendingSessions.has(session.session_id);
  function setSending(value: boolean) {
    if (!session) return;
    setSendingSessions(previous => {
      const next = new Set(previous);
      if (value) next.add(session.session_id);
      else next.delete(session.session_id);
      return next;
    });
  }
  const {show: showToast} = useToast();
  const [uploadingSelections,setUploadingSelections]=useState<Record<string,number>>({});
  const [dragging,setDragging]=useState(false);
  const fileInput=useRef<HTMLInputElement>(null);
  const scroll = useRef<HTMLDivElement>(null);
  const pendingCancellations = useRef(new Set<string>());
  const [cancelingWorkers, setCancelingWorkers] = useState<ReadonlySet<string>>(new Set());
  const cancellation: WorkerCancelAction = {
    pending: cancelingWorkers,
    cancel: async (id) => {
      if (pendingCancellations.current.has(id)) return;
      pendingCancellations.current.add(id);
      setCancelingWorkers(new Set(pendingCancellations.current));
      try { await cancelWorker(id); }
      finally {
        pendingCancellations.current.delete(id);
        setCancelingWorkers(new Set(pendingCancellations.current));
      }
    },
  };
  const collaborationById = new Map(state.collaborations?.map(c => [c.id, c]));
  const linkedWorkers = session ? sessionWorkers(session, state.workers) : [];
  const activeWorkers = linkedWorkers.filter(w => isActiveWorker(w.status));
  const activeCollaborations = session ? activeOutgoingCollaborations(session.session_id, state.collaborations) : [];
  const activity = !composerDraft?.temporary ? session?.runtime_activity : undefined;
  const hasBackgroundWork = !composerDraft?.temporary && (activeWorkers.length > 0 || activeCollaborations.length > 0);
  const zh = lang === "zh";
  const runtimeLabel = activity?.running && [
    activity.active_turn && (zh ? "派派回复中" : "Pai is replying"),
    activity.running_workers > 0 && (zh ? `${activity.running_workers} 个设备任务运行中` : `${activity.running_workers} device task${activity.running_workers === 1 ? "" : "s"} active`),
    activity.active_collaborations > 0 && (zh ? "协作处理中" : "Collaborating"),
    activity.pending_receipts > 0 && (zh ? "等待结果" : "Results pending"),
    activity.queued_messages > 0 && (zh ? "消息排队中" : "Messages queued"),
  ].filter(Boolean).join(" · ");
  const summaryById = new Map(linkedWorkers.map(worker => [worker.id, worker]));
  const cardWorkerIds = new Set(session?.messages.filter(m => m.role === "assistant").flatMap(m =>
    [...(m.worker_ids || []), ...(m.workers || []).map(w => w.id)]) || []);
  const unlistedWorkers = linkedWorkers.filter(w => !cardWorkerIds.has(w.id) &&
    (isActiveWorker(w.status) || ((w.status === "canceled" || w.status === "cancelled") &&
      !session?.messages.some(m => m.card_status === "canceled" && m.question_card?.worker_decision?.worker_id === w.id))));
  const selectedAgent = bot.default_agent_id;
  const running =
    stream?.session_id === session?.session_id ? stream : undefined;
  const working = Boolean(session && (linkedWorkers.some(w => w.status === "running") ||
    state.collaborations?.some(c => c.status === "running" && (c.target_session_id === session.session_id ||
      (c.origin_session_id === session.session_id && c.expect_reply !== false))) ||
    state.activities?.some(a => a.session_id === session.session_id && a.status === "running" &&
      (a.activity_type === "device_run" || (a.activity_type === "collaboration" && collaborationById.get(a.id)?.expect_reply !== false)))));
  const [panelIdentity, setPanelIdentity] = useState(false);
  const chatLive = !(panel && panelIdentity);
  const [, refreshAvatar] = useState(0);
  const avatarMood = avatarState({session, stream: running, turn: avatarTurn, sending, working}, Date.now());
  useEffect(() => {
    if (avatarMood.until === undefined) return;
    const timer = setTimeout(() => refreshAvatar(v => v + 1), Math.max(0, avatarMood.until! - Date.now()) + 1);
    return () => clearTimeout(timer);
  }, [avatarMood.until]);
  const hasTranscript = Boolean(session && (outbox.length || session.messages.some(m=>m.role!=="system" || !m.engine_switch) || running));
  const activeTurn = running?.turn_id;
  const liveRow = useMemo<Message | undefined>(() => {
    const parent = activeTurn && session?.messages.find(m=>m.role==="user" && m.turn_id===activeTurn);
    return parent ? {message_id:"live:"+activeTurn,role:"assistant",reply_to_message_id:parent.message_id,content:"",created_at:""} : undefined;
  }, [session?.messages, activeTurn]);
  const history = useMemo(() => chatMessages(session?.messages ?? [],liveRow),[session?.messages,liveRow]);
  const timeline = outbox.length ? [...history] : history;
  const localRows = new Map<string,LocalTurn>();
  for(const turn of outbox) {
    const message_id="local:"+turn.clientMessageId;
    localRows.set(message_id,turn);
    timeline.push({message_id,client_message_id:turn.clientMessageId,role:"user",content:turn.content,
      attachments:turn.attachments,local_files:turn.local_files,created_at:turn.startedAt});
  }
  const lastLocal = outbox.at(-1);
  const finalAssistant = timeline.filter(m=>m !== liveRow && m.role==="assistant").at(-1);
  // Narrow screens have one animated identity in the header, not duplicates
  // in every streaming bubble. An empty chat uses the larger welcome avatar.
  const currentAssistant = avatarMood.state === 5
    ? session?.messages.find(m=>m.role==="assistant" && (m.message_id===avatarTurn?.message_id || m.turn_id===avatarTurn?.turn_id))
    : avatarMood.state === 1 && session?.needs_you && !sending
      ? finalAssistant
      : avatarMood.state === 3 && working
        ? finalAssistant
        : undefined;
  const liveHistoryId = chatLive && !mobile && !running ? currentAssistant?.message_id : undefined;
  const waitingAvatar = chatLive && !mobile && !running && !outbox.length && hasTranscript && !liveHistoryId && avatarMood.state !== 0;
  const pinned=useRef(true),lastScrollSession=useRef<string|undefined>(undefined);
  useEffect(() => {
    const switched=lastScrollSession.current!==session?.session_id;
    lastScrollSession.current=session?.session_id;
    if(switched)pinned.current=true;
    if(pinned.current)scroll.current?.scrollTo({top:scroll.current.scrollHeight,behavior:"instant"});
  }, [session?.session_id,session?.messages.length,running?.reply,lastLocal?.clientMessageId,lastLocal?.failed]);
  // Keep the tail visible as the keyboard, a wrapped draft or a side panel
  // changes the space for messages. Respect a reader browsing older turns.
  useEffect(() => {
    const view = scroll.current;
    if (!view) return;
    let height = view.clientHeight, width = view.clientWidth;
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => {
      height = view.clientHeight;
      width = view.clientWidth;
      if (pinned.current) view.scrollTop = view.scrollHeight;
    });
    const onScroll = () => {
      // A queued scroll event can arrive after layout but before the observer.
      if (resize && height > 0 && width > 0 && (height !== view.clientHeight || width !== view.clientWidth)) return;
      pinned.current = view.scrollHeight - view.scrollTop - view.clientHeight < 96;
    };
    resize?.observe(view);
    view.addEventListener("scroll", onScroll);
    return () => {
      resize?.disconnect();
      view.removeEventListener("scroll", onScroll);
    };
  }, []);
  useEffect(() => {
    const viewport = window.visualViewport;
    const shell = scroll.current?.closest<HTMLElement>(".browser-shell");
    if (!viewport || !shell) return;
    // WebKit can pan the visual viewport above a keyboard without
    // resizing the layout viewport. Leave pinch zoom under user control.
    function clear() {
      shell?.style.removeProperty("--chat-height");
      shell?.style.removeProperty("--chat-offset");
    }
    const fit = () => {
      if (viewport.scale !== 1 || innerHeight - viewport.height < 80 ||
          document.activeElement !== composerInput.current) return clear();
      shell.style.setProperty("--chat-height", viewport.height + "px");
      shell.style.setProperty("--chat-offset", viewport.offsetTop + "px");
    };
    const input = composerInput.current;
    input?.addEventListener("focus", fit);
    input?.addEventListener("blur", clear);
    viewport.addEventListener("resize", fit);
    viewport.addEventListener("scroll", fit);
    return () => {
      clear();
      input?.removeEventListener("focus", fit);
      input?.removeEventListener("blur", clear);
      viewport.removeEventListener("resize", fit);
      viewport.removeEventListener("scroll", fit);
    };
  }, [Boolean(session)]);
  const attention = useMemo(() => attentionEntries(state, lang), [state, lang]);
  const [focusEntry, setFocusEntry] = useState<AttentionEntry>();
  useEffect(() => {
    if (!focusEntry || focusEntry.session !== session?.session_id) return;
    const target = (focusEntry.item && document.getElementById("item-" + focusEntry.item)) ||
      (focusEntry.message && document.getElementById("message-" + focusEntry.message));
    if (!target) return;
    target.scrollIntoView?.({block:"center",behavior:matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth"});
    target.focus({preventScroll:true});
    target.classList.add("attention-highlight");
    const timeout = setTimeout(() => setFocusEntry(undefined), 1500);
    return () => {clearTimeout(timeout);target.classList.remove("attention-highlight");};
  }, [focusEntry, session?.session_id]);
  const jumpMessagePresent = Boolean(messageJump && session?.session_id === messageJump.sessionId &&
    (session.messages.some(m => m.message_id === messageJump.messageId)||unlistedWorkers.some(w=>w.id===messageJump.messageId)));
  useEffect(() => {
    if (!messageJump || !jumpMessagePresent) return;
    const target = document.getElementById("message-" + messageJump.messageId);
    if (!target || !scroll.current?.contains(target)) return;
    pinned.current = false;
    target.classList.add("search-message-highlight");
    target.scrollIntoView?.({block:"center",behavior:matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth"});
    target.focus({preventScroll:true});
    const timer = setTimeout(() => {
      target.classList.remove("search-message-highlight");
      finishMessageJump?.(messageJump);
    }, 1500);
    return () => {clearTimeout(timer);target.classList.remove("search-message-highlight");};
  }, [messageJump, jumpMessagePresent]);
  const generating=Boolean(session?.active_turn_id);
  // Cards and retries still respect the active turn, but the compose controls
  // are independent of generation and of unrelated background tasks.
  const disabled=Boolean(sending || generating);
  const composerDisabled=Boolean(state.offline||composerDraft?.submitting);
  const [chatPending,setChatPending]=useState<ReadonlySet<string>>(new Set());
  const chatPendingRef=useRef(new Set<string>());
  async function runChatAction(key:string,action:Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) {
    if(chatPendingRef.current.has(key))return;
    chatPendingRef.current.add(key);setChatPending(new Set(chatPendingRef.current));
    try {await chatOperation(action);}
    finally {chatPendingRef.current.delete(key);setChatPending(new Set(chatPendingRef.current));}
  }
  const stop=()=>{if(session?.active_turn_id)void runChatAction(session.active_turn_id,{type:"session.stop",session_id:session.session_id,turn_id:session.active_turn_id});};
  const bridge=window.skiffDesktop;
  const desktop=Boolean(bridge?.isDesktop);
  const localNode=desktop?state.nodes.find(node=>node.local):undefined;
  const localFiles=localFileDraft?.files??[];
  const selecting=Boolean(uploadingSelections[session?.session_id||""]);
  const hasDraft=hasDraftContent(input,attachmentDrafts,localFiles);
  const canSend=!composerDisabled&&!(composerDraft?.temporary&&outbox.length)&&!selecting&&!attachmentDrafts.some(d=>!d.attachment||d.removing||d.attachment.deleting)&&hasDraft;
  async function runSelection(action:()=>Promise<void>) {
    if(composerDisabled||!session)return;
    const id=session.session_id;
    setUploadingSelections(counts=>({...counts,[id]:(counts[id]||0)+1}));
    try { await action(); }
    finally { setUploadingSelections(counts=>({...counts,[id]:Math.max(0,(counts[id]||0)-1)})); }
  }
  function addFiles(files:File[]) {
    if(!files.length||!session)return;
    if(selecting&&files.some(file=>!isChatImage(file))){
      showToast(lang==="zh"?"请在当前上传完成后再添加文件。":"Wait for the current upload to finish before adding more files.");return;
    }
    return runSelection(async()=>{
      try {await uploadFiles(files);}
      catch{showToast(lang==="zh"?"上传失败，请重试。":"Upload failed. Try again.", {tone:"error"});}
    });
  }
  async function addNativeFiles<T>(select:()=>Promise<ChatFileSelection<T>>, images:(result:T[])=>File[]) {
    await runSelection(async()=>{
      try {
        const result=await select();
        const overflow=localFileDraft?.add(result.local_files.map(file=>{
          const node=file.node_id?state.nodes.find(n=>n.local&&n.node_id===file.node_id):localNode;
          return node?{...file,node_id:node.node_id,device_name:nodeDisplayName(node,lang)}:file;
        }));
        if(overflow===undefined)return; // The session or account changed during the native selection.
        if(overflow)attachmentError(lang==="zh"?"每条消息最多添加 10 个本机文件或文件夹。":"Add up to 10 local files or folders per message.");
        else if(result.image_limit)attachmentError(lang==="zh"?"部分图片超出附件数量或大小限制。":"Some images exceeded the attachment count or size limits.");
        else if(result.skipped)attachmentError(lang==="zh"?"部分文件或文件夹未能添加。":"Some files or folders couldn’t be added.");
        const files=images(result.images);
        if(files.length)await uploadFiles(files);
      } catch {attachmentError(lang==="zh"?"无法添加所选文件。":"Couldn’t add the selected files.");}
    });
  }
  function pickFiles() {
    if(!desktop){fileInput.current?.click();return;}
    if(bridge?.pickChatFiles)void addNativeFiles(()=>bridge.pickChatFiles!(),images=>images.map(image=>new File([image.bytes],image.name,{type:image.mime_type})));
  }
  function dropFiles(files:File[]) {
    if(!desktop){void addFiles(files);return;}
    if(bridge?.inspectLocalPaths)void addNativeFiles(()=>bridge.inspectLocalPaths!(files),indices=>indices.map(index=>files[index]).filter(Boolean));
  }
  async function submit(delivery:"queue"|"interrupt"="queue") {
    if (!canSend) return;
    const content = input.trim();
    const attachments=attachmentDrafts.flatMap(d=>d.attachment?[d.attachment]:[]);
    if(attachments.filter(a=>a.kind==="image").reduce((bytes,a)=>bytes+a.size_bytes,0)>maxMessageImageBytes) {
      attachmentError(attachmentErrorMessage("CHAT_IMAGE_SIZE_EXCEEDED",lang)!);return;
    }
    // The draft registry owns unsent text until the first durable receipt.
    const settle=composerDraft?.takeText?.();
    const settleFiles=localFileDraft?.take();
    let ok=false;
    try {ok=localFiles.length
      ? await send(content, selectedAgent, false, undefined, attachments, delivery, localFiles)
      : await send(content, selectedAgent, false, undefined, attachments, delivery);}
    finally {settle?.(ok);settleFiles?.(ok);}
  }
  const liveBubble=running&&(
    <>
      <div className="assistant-message" data-live-stream="true">
        <Avatar bot={bot} size={30} />
        <div className="message-content">
          <div className="message-author">{memberDisplayName(bot,lang)}</div>
          {running.reply ? <>
            <Markdown content={running.reply} />
            <span className="stream-cursor" aria-hidden />
          </> : <div className="stream-thinking" role="status">
            {lang==="zh"?"正在思考":"Thinking"}<span aria-hidden="true">.<span>.</span><span>.</span></span>
          </div>}
        </div>
      </div>
    </>
  );
  const botPanel = (
    <BotPanel
      lang={lang}
      key={bot.bot_id}
      bot={bot}
      state={state}
      mutate={mutate}
      close={() => setPanel(false)}
      showClose={panelLayout !== "inline"}
      sessions={sessions}
      selectedSession={session?.session_id}
      selectSession={selectSession}
      requestDeleteMember={requestDeleteMember}
      draftSessionIds={draftSessionIds}
      draftPreviews={draftPreviews}
      localRows={newDrafts.filter(s => draftPreviews?.has(s.session_id))}
      openProject={openProject}
      openGroup={openGroup}
      connectorApi={connectorApi}
      connectorSyncVersion={connectorSyncVersion}
      openConnectorSession={openConnectorSession}
      onIdentityActive={setPanelIdentity}
    />
  );
  return (
    <div className="bot-workspace" aria-label={memberDisplayName(bot,lang)} data-session-id={session?.session_id || ""}>
      <div className="chat-area">
        {mobile && <header className={"topbar compact-chat-heading" + (session?.connector_kind ? " connector-chat-heading" : composerDraft?.temporary ? " temporary-chat-heading" : "")}>
          <button
            className="mobile-list-button"
            aria-label={lang==="zh"?"打开 对话列表":"Open chat list"}
            onClick={openList}
          >
            <PanelLeftOpen size={19} />
          </button>
          <div className="chat-heading">
            <strong>{memberDisplayName(bot,lang)}</strong>
            {session?.connector_kind && <SessionChannel session={session} lang={lang}/>}
          </div>
          <select
            className="session-select"
            aria-label={lang === "zh" ? "切换会话" : "Switch chat"}
            value={session?.session_id || ""}
            onChange={(e) => selectSession(e.target.value)}
          >
            {!session && <option value="">{lang==="zh"?"空白新会话":"New chat"}</option>}
            {newDrafts.map(d=><option key={d.session_id} value={d.session_id}>{sessionDisplayTitle(d,lang)}</option>)}
            {sessions.filter(s=>!newDrafts.some(d=>d.session_id===s.session_id)).map((s) => (
              <option value={s.session_id} key={s.session_id}>
                {[sessionDisplayTitle(s,lang), sessionChannelLabel(s,lang)].filter(Boolean).join(" · ")}
              </option>
            ))}
          </select>
          <div className="topbar-actions">
            {session&&(composerDraft?.temporary||session.connector_kind&&!session.closed_at) &&
              <IconButton label={lang==="zh"?"关闭会话":"Close chat"} onClick={() => closeSession(session.session_id)}><X size={17}/></IconButton>}
            <IconButton label={lang==="zh"?"新建会话":"New chat"} onClick={newSession}>
              <Plus size={19} />
            </IconButton>
            {notificationEntry}
            <IconButton
              label={panel ? (lang==="zh" ? "隐藏 派派详情" : "Hide Pai Details") : (lang==="zh" ? "展开 派派详情" : "Expand Pai Details")}
              onClick={() => setPanel(!panel)}
            >
              {panel ? (
                <PanelRightClose size={19} />
              ) : (
                <PanelRightOpen size={19} />
              )}
            </IconButton>
          </div>
        </header>}
        <div className="chat-scroll" ref={scroll}>
          <div className="chat-inner">
            {session && hasTranscript ? (
              <div className="date-rule">
                <span>
                  {new Date(session.last_message_at).toLocaleDateString(
                    lang==="zh"?"zh-CN":"en-US",
                    {
                      month: "long",
                      day: "numeric",
                    },
                  )}
                </span>
              </div>
            ) : (
              !running && (
                <Empty title={lang==="zh"?`和 ${memberDisplayName(bot,lang)} 开始对话`:`Start a chat with ${memberDisplayName(bot,lang)}`}>
                  <Avatar bot={bot} size={62} />
                  <p>{lang==="zh"?"告诉派派你想完成什么，开始协作。":"Tell your Pai what you want to accomplish."}</p>
                  {!session && (
                    <button className="primary" onClick={newSession}>
                      {lang==="zh"?"新建会话":"New chat"}
                    </button>
                  )}
                </Empty>
              )
            )}
            {session&&timeline.map((m) => {
              if (m === liveRow) return <Fragment key={m.message_id}>{liveBubble}</Fragment>;
              const text = executionCardContent(m,state.nodes,lang);
              const ref = decisionRef(m);
              const workerOnly = m.role === "assistant" && !text.trim() && !m.thinking?.trim() &&
                Boolean(m.workers?.length || m.worker_ids?.length) && !m.question_card && !m.execution_route &&
                !m.item_ids?.length && !m.created_project_id && !m.created_group_id && !m.attachments?.length && !m.local_files?.length &&
                !m.interrupted;
              const local=localRows.get(m.message_id);
              const rowKey=m.role==="user"&&m.client_message_id?"intent:"+m.client_message_id:m.message_id;
              return <Fragment key={rowKey}>{m.role==="system" ? <div className="date-rule" data-message-id={m.message_id}><span>{m.content}</span></div> : m.role === "user" ? (
                <div id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} data-message-status={m.status} data-local-send={local?(local.failed?"failed":"sending"):undefined} className="user-message">
                  <div className="user-content">
                    <div className="user-bubble">
                      {m.source && <MessageSource source={m.source} lang={lang}/>}
                      <MessageAttachments attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                      <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                      {m.content&&<Markdown content={m.content} />}
                      {local&&<div className="send-feedback">
                        {local.failed ? <>
                          <span role="status">{zh?"发送失败":"Send failed"}</span>
                          <button type="button" onClick={()=>retryLocal(local)}>{zh?"重试":"Retry"}</button>
                          <button type="button" onClick={()=>discardLocal(local)}>{zh?"删除":"Delete"}</button>
                        </> : <span role="status"><Clock3 size={12} aria-hidden/>{zh?"发送中":"Sending"}</span>}
                      </div>}
                      {m.status==="queued"&&<div className="queued-turn">
                        <small role="status"><Clock3 size={12}/>{lang==="zh"?"排队中":"Queued"}</small>
                        {m.source?.kind !== "collaboration" && <div className="queue-actions">
                          <button type="button" disabled={composerDisabled||chatPending.has(m.message_id)} onClick={()=>void runChatAction(m.message_id,{type:"session.queue.interrupt",session_id:session.session_id,message_id:m.message_id})}>{lang==="zh"?"立即发送":"Send now"}</button>
                          <button type="button" disabled={composerDisabled||chatPending.has(m.message_id)} onClick={()=>void runChatAction(m.message_id,{type:"session.queue.cancel",session_id:session.session_id,message_id:m.message_id})}>{lang==="zh"?"取消":"Cancel"}</button>
                        </div>}
                      </div>}
                      {m.status === "failed" && <div className="failed-turn">
                        <small role="status">{m.error ? cleanClientError(m.error,lang) : (lang === "zh" ? "发送失败" : "Could not send")}</small>
                        {m.source?.kind !== "collaboration" && <button type="button" className="secondary" disabled={disabled} onClick={async () => {
                          setSending(true);
                          try { await mutate({type:"session.retry", session_id:session.session_id, message_id:m.message_id}); }
                          finally { setSending(false); }
                        }}>{lang === "zh" ? "重试" : "Retry"}</button>}
                      </div>}
                    </div>
                    <MessageTimestamp value={m.created_at} lang={lang}/>
                  </div>
                  {m.source ? (
                    <span className="user-avatar"><Forward size={14} aria-hidden="true"/></span>
                  ) : (
                    <UserAvatar avatarUrl={userAvatarUrl} fallback={lang==="zh"?"我":"Me"} />
                  )}
                </div>
              ) : (
                <div key={m.message_id} id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} className={"assistant-message" + (workerOnly ? " worker-only-message" : "")}>
                  {!workerOnly && <Avatar bot={bot} size={30} />}
                  <div className="message-content">
                    {!workerOnly && <div className="message-author">
                      {memberDisplayName(bot, lang)}
                      {m.interrupted&&<small className="stopped-turn"><Square size={10} fill="currentColor"/>{lang==="zh"?"已停止":"Stopped"}</small>}
                    </div>}
                    <MessageAttachments attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                    <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                    {m.thinking?.trim() && <Thinking content={m.thinking} />}
                    {m.question_card?.kind==="agent-approval"?<AgentApproval notificationsReady={notificationsReady} message={m} sessionId={session.session_id} state={state} lang={lang} mutate={mutate}/>:m.question_card?.kind === "bot-collaboration" && m.question_card.collaboration
                      ? <CollaborationCard order={collaborationById.get(m.question_card.collaboration.id) ?? m.question_card.collaboration}
                          bot={state.bots.find(b => b.bot_id === m.question_card!.collaboration!.to_bot_id)}
                          lang={lang} select={selectSession} cancel={cancelCollaboration}/>
                      : text.trim() ? <Markdown content={text} /> : null}
                    {m.card_status&&m.card_status!=="allowed"&&m.card_status!=="denied"&&m.question_card?.kind!=="agent-approval"&&m.question_card?.kind!=="workspace-action"&&(m.question_card||m.execution_route)&&<small className="card-status">{{confirmed:lang==="zh"?"已确认":"Confirmed",canceled:lang==="zh"?"已取消":"Canceled",expired:lang==="zh"?"已失效":"Expired"}[m.card_status]}</small>}
                    {m.question_card?.kind==="workspace-action"&&m.question_card.workspace_action&&<WorkspaceActionQuestion key={m.question_card.workspace_action.proposal_id}
                      card={m.question_card} status={m.card_status} state={state} lang={lang} disabled={!ref||disabled||Boolean(running)||!session.needs_you}
                      submit={(choice,onError)=>mutate({...ref!,type:"workspace.action.answer",session_id:session.session_id,proposal_id:m.question_card!.workspace_action!.proposal_id,choice},onError)}/>}
                    {m.question_card?.kind==="worker-decision" && m.question_card.worker_decision && !m.card_status &&
                      <WorkerDecisionQuestion key={m.question_card.worker_decision.question_id}
                        card={{...m.question_card.worker_decision,node_name:nodeNameForId(state.nodes,m.question_card.worker_decision.node_id,m.question_card.worker_decision.node_name||"",lang)}}
                        lang={lang} disabled={!ref || disabled || Boolean(running)}
                        submit={(option_id,custom_input)=>mutate({...ref!,type:"worker.decision",session_id:session.session_id,worker_id:m.question_card!.worker_decision!.worker_id,question_id:m.question_card!.worker_decision!.question_id,option_id,custom_input},()=>{})}/>}
                    {m.question_card?.kind==="project-relation"&&!m.card_status&&<ProjectRelationQuestion card={m.question_card} lang={lang} disabled={!ref || disabled || !session.needs_you} submit={(proposal_id,choice)=>mutate({...ref!,type:"project.relation.answer",session_id:session.session_id,proposal_id,choice})}/>}
                    {m.question_card?.kind === "group-bootstrap"&&!m.card_status&&(
                      <GroupQuestion lang={lang} card={m.question_card} state={state} disabled={!ref || disabled || !session.needs_you} cancel={()=>mutate({...ref!,type:"group.answer",session_id:session.session_id,data:{name:"",description:"",project_ids:[]},confirm:false})} submit={data=>mutate({...ref!,type:"group.answer",session_id:session.session_id,data})}/>
                    )}
                    {m.created_project_id &&
                      state.projects.some(
                        (p) => p.project_id === m.created_project_id,
                      ) && (
                        <button
                          className="secondary"
                          onClick={() => openProject(m.created_project_id!)}
                        >
                          {lang==="zh"?"打开项目":"Open project"}
                        </button>
                      )}
                    {m.created_group_id &&
                      state.groups.some(
                        (g) => g.group_id === m.created_group_id,
                      ) && (
                        <button
                          className="secondary"
                          onClick={() => openGroup(m.created_group_id!)}
                        >
                          {lang==="zh"?"打开项目组":"Open group"}
                        </button>
                      )}
                    {m.execution_route && !m.card_status && (
                      <ExecutionQuestion
                        route={m.execution_route}
                        nodes={state.nodes}
                        lang={lang}
                        disabled={!ref || disabled || !session.needs_you}
                        openNode={openNode}
                        cancel={()=>mutate({...ref!,type:"execution.confirm",session_id:session.session_id,confirm:false})}
                        submit={(node_id, local_path) =>
                          mutate({
                            ...ref!, type: "execution.confirm",
                            session_id: session.session_id,
                            node_id,
                            local_path,

                          })
                        }
                      />
                    )}
                    {m.workers?.map(worker => {
                      const record = state.workers.find(w => w.worker_id === worker.id);
                      return record ? <WorkerCard key={worker.id} worker={record} state={state} lang={lang} cancellation={cancellation}/>
                        : <SessionWorkerCard key={worker.id} worker={{...worker,status:summaryById.get(worker.id)?.status ?? worker.status}} lang={lang} cancellation={cancellation}/>;
                    })}
                    {m.worker_ids?.filter(id=>!m.workers?.some(w=>w.id===id)).map((id) => {
                      const w = state.workers.find((x) => x.worker_id === id);
                      return (
                        w ? <WorkerCard key={id} worker={w} state={state} lang={lang} cancellation={cancellation}/> :
                        summaryById.has(id) && <SessionWorkerCard key={id} worker={summaryById.get(id)!} lang={lang} cancellation={cancellation}/>
                      );
                    })}
                    {m.item_ids?.map((id) => {
                      const i = state.items.find((x) => x.item_id === id);
                      return (
                        i && (
                          <ItemCard
                            key={id}
                            item={i} activityID={m.message_id} lang={lang}
                            mutate={mutate}
                            author={state.account?.name || "我"}
                            open={()=>{}}
                          />
                        )
                      );
                    })}
                    <MessageTimestamp value={m.created_at} lang={lang}/>
                  </div>
                </div>
              )}</Fragment>;
            })}
            {unlistedWorkers.map(worker => {
              const record = state.workers.find(w => w.worker_id === worker.id);
              return <div className="assistant-message worker-only-message" key={worker.id} id={"message-"+worker.id} tabIndex={-1}>
                <div className="message-content">
                  {record
                    ? <WorkerCard worker={record} state={state} lang={lang} cancellation={cancellation}/>
                    : <SessionWorkerCard worker={worker} lang={lang} cancellation={cancellation}/>}
                  <MessageTimestamp value={worker.updated_at} lang={lang}/>
                </div>
              </div>;
            })}
            {!liveRow&&liveBubble}
            {waitingAvatar && <div className="assistant-message" aria-hidden="true"><Avatar bot={bot} size={30}/></div>}
          </div>
        </div>
        {session && <div className="composer-wrap">
          {runtimeLabel && <div className="session-runtime">
            {hasBackgroundWork
              ? <RunningSessionsBookmark key={session.session_id} bots={state.bots} summary={runtimeLabel}
                  activeWorkers={activeWorkers} workers={state.workers} open={openRunning} tasks={[...state.tasks??[],...state.projects.flatMap(p=>p.tasks??[])]} collaborations={activeCollaborations}
                  lang={lang} select={selectSession} cancellation={cancellation} />
              : <span role="status">{runtimeLabel}</span>}
            <button type="button" className="runtime-stop" disabled={composerDisabled || chatPending.has(session.session_id)}
              onClick={()=>void runChatAction(session.session_id,{type:"session.stop",session_id:session.session_id,scope:"all"})}>
              <Square size={9} fill="currentColor" aria-hidden />{zh ? "全部停止" : "Stop all"}
            </button>
          </div>}
          {(attention.length > 0 || (!activity && hasBackgroundWork) || memorySave) && <div className="activity-bookmarks">
            {attention.length > 0 && <AttentionBookmark entries={attention} bots={state.bots} lang={lang}
              openEntry={entry => {setFocusEntry({...entry}); if (entry.session !== session.session_id) selectSession(entry.session);}}/>}
            {!activity && hasBackgroundWork && <RunningSessionsBookmark key={session.session_id} bots={state.bots}
              activeWorkers={activeWorkers} workers={state.workers} open={openRunning} tasks={[...state.tasks??[],...state.projects.flatMap(p=>p.tasks??[])]} collaborations={activeCollaborations}
              lang={lang} select={selectSession} cancellation={cancellation} />}
            {memorySave && <MemorySaveHint status={memorySave} lang={lang} />}
          </div>}
          <form
            className={"composer"+(dragging?" composer-dragging":"")}
            onDragOver={e=>{if(e.dataTransfer.types.includes("Files")){e.preventDefault();e.dataTransfer.dropEffect=composerDisabled?"none":"copy";if(!composerDisabled)setDragging(true);}}}
            onDragLeave={e=>{if(!e.currentTarget.contains(e.relatedTarget as Node))setDragging(false);}}
            onDrop={e=>{if(e.dataTransfer.files.length){e.preventDefault();setDragging(false);dropFiles(Array.from(e.dataTransfer.files));}}}
            onSubmit={(e) => {
              e.preventDefault();
              void submit();
            }}
          >
            {!desktop&&selecting&&<div role="status" className="composer-file-status">{lang==="zh"?"正在上传…":"Uploading…"}</div>}

            <DraftAttachments lang={lang} drafts={attachmentDrafts} api={attachmentApi} disabled={composerDisabled} remove={removeAttachment}>
              {localFileDraft&&localFiles.length>0&&<DraftLocalFiles draft={localFileDraft} lang={lang} disabled={composerDisabled}/>}
            </DraftAttachments>
            <textarea
              ref={composerInput}
              aria-label={lang==="zh"?"消息输入框":"Message input"}
              placeholder={lang==="zh"?"给 " + memberDisplayName(bot,lang) + " 发消息…":"Message " + memberDisplayName(bot,lang) + "…"}
              value={input}
              readOnly={composerDraft?.submitting}
              onChange={(e) => composerDraft?.setText(e.target.value)}
              rows={2}
              onPaste={e=>{
                const files=Array.from(e.clipboardData.items||[]).filter(item=>item.kind==="file"&&imageMimeTypes.has(item.type)).flatMap(item=>{const file=item.getAsFile();return file?[file]:[]});
                if(!files.length)files.push(...Array.from(e.clipboardData.files||[]).filter(isChatImage));
                if(files.length){e.preventDefault();void addFiles(files);}
              }}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  if(e.ctrlKey||e.metaKey)void submit(generating?"interrupt":"queue");
                  else void submit();
                }
              }}
            />
            <div className="composer-bar">
              {!desktop&&<input ref={fileInput} type="file" multiple hidden aria-label={lang==="zh"?"选择附件":"Choose attachments"} onChange={e=>{const files=Array.from(e.target.files||[]);e.target.value="";void addFiles(files);}}/>}
              <button type="button" className="icon-button composer-attach" aria-label={lang==="zh"?"添加附件":"Add attachment"} title={lang==="zh"?"添加图片或文件":"Add image or file"} disabled={composerDisabled||selecting||Boolean(desktop&&!bridge?.pickChatFiles)||localFiles.length>=maxLocalFiles&&attachmentDrafts.length>=maxMessageAttachments} onClick={pickFiles}><Plus size={20}/></button>
              <div className="composer-actions">
                {generating&&hasDraft&&<>
                  <button type="button" className="icon-button composer-stop" aria-label={lang==="zh"?"停止生成":"Stop"} title={lang==="zh"?"停止生成":"Stop"} disabled={composerDisabled||chatPending.has(session.active_turn_id!)} onClick={stop}>
                    <Square size={14} fill="currentColor"/>
                  </button>
                  <button type="button" className="icon-button composer-interrupt" aria-label={lang==="zh"?"打断并发送":"Interrupt"} title={lang==="zh"?"打断并发送":"Interrupt"} disabled={!canSend} onClick={()=>void submit("interrupt")}>
                    <Zap size={13}/><span>{lang==="zh"?"打断":"Interrupt"}</span>
                  </button>
                </>}
                {generating&&!hasDraft
                  ? <button type="button" className="send-button stop-button" aria-label={lang==="zh"?"停止生成":"Stop"} title={lang==="zh"?"停止生成":"Stop"} disabled={composerDisabled||chatPending.has(session.active_turn_id!)} onClick={stop}><Square size={12} fill="currentColor"/></button>
                  : <button type="submit" className="send-button" aria-label={lang==="zh"?"发送消息":"Send message"} title={generating?(lang==="zh"?"排队发送":"Queue message"):(lang==="zh"?"发送消息":"Send message")} disabled={!canSend}>
                      <ArrowUp size={17} strokeWidth={1.8} />
                    </button>}
              </div>
            </div>
          </form>
        </div>}
      </div>
      {panelLayout === "web-drawer" ? (
        <WebMemberDrawer open={panel} label={lang==="zh"?"派派详情":"Pai Details"} close={() => setPanel(false)}>
          {botPanel}
        </WebMemberDrawer>
      ) : panel &&
        (panelLayout === "drawer" ? (
          <Drawer label={lang==="zh" ? "派派详情" : "Pai Details"} side="right" close={() => setPanel(false)}>
            {botPanel}
          </Drawer>
        ) : (
          botPanel
        ))}
    </div>
  );
}
