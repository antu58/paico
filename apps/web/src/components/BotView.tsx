import { LocalSetup, useFirstChat } from "./LocalSetup";
import { useCopyText } from "./useCopyText";
import type { LiveChatStore } from "../api/chatStreams";
import { useComposerMentions } from "./ComposerMentions";
import { Handoff } from "./Handoff";
import { SecretHandoff } from "./SecretHandoff";
import { composerKey, composerPlatform } from "./composerKeys";
import { useToast } from "./Toast";
import { WorkspaceActionQuestion } from "./WorkspaceActionQuestion";
import { UserAvatar } from "./UserAvatar";
import { api } from "../api";
import { ChatOverride } from "./CloudModels";
import { memberDisplayName } from "../api/memberNames";
import {
  TaskQuestion,
  ProjectRelationQuestion,
  QuestionOptions,
} from "./QuestionCard";
import { cleanClientError } from "../api/clientErrors";
import { AgentApproval } from "./AgentApproval";
import { WorkerDecisionQuestion } from "./WorkerDecisionQuestion";
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import {
  ArrowUp, ChevronRight, History, Sparkles,
  MoreHorizontal,
  Square,
  PanelLeftOpen,
  Copy,
  Reply,
  ChevronsUpDown,
  Forward,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  Monitor,
  X,
} from "lucide-react";
import {
  type Action,
  type Attachment,
  type LocalFileRef,
  maxLocalFiles,
  type SkiffApi,
  type Bot,
  type Message,
  type Quote,
  type ReplyTarget,
  type Session,
  type Workspace,
  type Worker,
  type WorkerSummary,
  type ExecutionRoute,
  type Node as DeviceNode,
} from "../api/models";
import {
  Avatar,
  AvatarPicker,
  Empty,
  Field,
  IconButton,
  Markdown,
  chatMarkdownCache,
  Modal,
  Section,
  Thinking,
} from "./ui";
import { activeOutgoingCollaborations, chatMessages, decisionRef, deviceRequestId, isActiveWorker, sessionWorkers, sessionDisplayTitle } from "../api/sessions";
import { DialogSurface, Popover } from "./overlays";

import { cardStatus, CollaborationCard, ActivityDisclosure } from "./CollaborationCard";
import { markdownSummary } from "./markdownSummary";
import { nodeDisplayName, nodeNameForId } from "../api/nodeNames";
import type { MemorySaveStatus } from "../api/memorySaveStatus";
import { MemorySaveHint } from "./MemorySaveHint";
import { DeviceIcon } from "./NodeActions";
import { ActivityBar, type Activity } from "./ActivityBar";
import { SessionChannel, sessionChannelLabel } from "./SessionChannel";
import { AllSessions } from "./SessionList";
import { MemberSkillsDialog, sameSkillSet } from "./MemberSkillsDialog";
import { Drawer, WebMemberDrawer, useMediaQuery } from "./overlays";
import type { LocalTurn } from "../api/localChatTurns";
import type { AttachmentDraft } from "../api/attachmentDrafts";
import { isChatImage } from "../api/deviceFiles";
import { attachmentErrorMessage, imageMimeTypes, maxMessageAttachments, maxMessageImageBytes } from "../api/attachments";
import { DraftAttachments, MessageAttachments } from "./ChatAttachments";
import { MessageResource } from "./MessageResource";
import type { ResourceCard } from "../api/messageResources";
import type { ResourceClient } from "../api/resourceRequests";
import { DraftLocalFiles, MessageLocalFiles } from "./ChatLocalFiles";
import { hasDraftContent, type DraftPreviews, type DraftText, type LocalFileDraft } from "../api/chatDrafts";
import { isQuestion, replySource, replyTarget, replyText } from "../api/chatReply";
import type { ChatFileSelection } from "../desktop";
import { MemberConnectors } from "./MemberConnectors";
import type { MemberConnectorApi } from "../api/types";
export type Mutate = (action: Action, onError?: (message: string) => void) => Promise<boolean>;
const messageClocks = {
  zh: new Intl.DateTimeFormat("zh-CN", {hour: "2-digit", minute: "2-digit"}),
  en: new Intl.DateTimeFormat("en-US", {hour: "2-digit", minute: "2-digit"}),
};

function MemoryChange({change, lang, phone}: {phone:boolean; change: Bot["memory_change"]; lang: "zh" | "en"}) {
  if (!change?.at || !["chat", "upkeep"].includes(change.source)) return null;
  const date = new Date(change.at);
  if (!Number.isFinite(date.getTime())) return null;
  const zh = lang === "zh", chat = change.source === "chat", today = new Date();
  const day = date.toDateString() === today.toDateString() ? "" : date.toLocaleDateString(zh ? "zh-CN" : "en-US",
    {month:"numeric", day:"numeric", year: date.getFullYear() === today.getFullYear() ? undefined : "numeric"}) + " ";
  const time = day + messageClocks[lang].format(date);
  const detail = time + " · " + (zh ? (chat ? "对话保存" : "自动整理") : (chat ? "Saved in chat" : "Auto-organized"));
  if (phone) return <small className="memory-change"><History size={16}/>{zh?"记忆更新":"Memory"}
    <span>{detail}</span></small>;
  return <small className="memory-change">{zh?"记忆更新：":"Memory: "}{detail}</small>;
}

function SendFailure({reason,offline,zh,retry}:{reason:LocalTurn["failed"];offline?:boolean;zh:boolean;retry:()=>void}) {
  const [confirming,setConfirming]=useState(false);
  return <>
    <button type="button" className="send-failure" aria-label={zh?"发送失败":"Send failed"}
      aria-haspopup="dialog" onClick={()=>setConfirming(true)}>
      <svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true">
        <circle cx="9" cy="9" r="9" fill="currentColor"/>
        <path d="M9 4.4v5.4" stroke="white" strokeWidth="1.9" strokeLinecap="round"/>
        <circle cx="9" cy="13.1" r="1.09" fill="white"/>
      </svg>
    </button>
    {confirming && <DialogSurface className="resend-dialog" labelledBy="resend-title" close={()=>setConfirming(false)}>
      <h2 id="resend-title">{zh?"发送失败":"Send failed"}</h2>
      <p>{offline||navigator.onLine===false
        ? (zh?"网络未连接，请联网后重发。":"You’re offline. Reconnect before resending.")
        : reason==="offline" ? (zh?"发送时网络未连接，要重发吗？":"You were offline. Resend this message?")
        : reason==="hostOffline" ? (zh?"派派所在的设备已离线，请在设备上线后重发。":"This Pai’s device is offline. Resend when it’s online.")
        : (zh?"未能确认消息是否送达，要重发吗？":"Delivery couldn’t be confirmed. Resend this message?")}</p>
      <div className="actions justify-end">
        <button type="button" className="secondary ghost" onClick={()=>setConfirming(false)}>{zh?"取消":"Cancel"}</button>
        <button type="button" className="primary" onClick={()=>{setConfirming(false);retry();}}>{zh?"重新发送":"Resend"}</button>
      </div>
    </DialogSurface>}
  </>;
}

function MessageTimestamp({value, lang, text, sending, reply}: {value?: string; sending?: boolean; lang: "zh" | "en"; text?: string; reply?:()=>void}) {
  const copy = useCopyText(lang);
  const label = lang === "zh" ? "复制" : "Copy";
  const date = value && /^\d{4}-\d{2}-\d{2}T/.test(value) ? new Date(value) : null;
  const time = date && Number.isFinite(date.getTime()) ? messageClocks[lang].format(date) : null;
  if (!time && !text && !reply) return null;
  const pending = sending ? (lang === "zh" ? "发送中" : "Sending") : undefined;
  return <div className="message-time">
    {text && <button type="button" className="message-copy" aria-label={label} onClick={() => copy(text)}>
      <Copy size={14} strokeWidth={1.8} aria-hidden/>
    </button>}
    {reply && <button type="button" className="message-reply" aria-label={lang==="zh"?"回复":"Reply"} onClick={reply}>
      <Reply size={15} strokeWidth={1.8} aria-hidden/>
    </button>}
    {time && <time dateTime={value} title={pending}>
      {pending && <span className="sr-only" role="status">{pending}</span>}
      {time}
    </time>}
  </div>;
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
export function WorkerCard({
  worker,
  state,
  lang = "zh",
  openTask,
}: {
  worker: Worker;
  state: Workspace;
  lang?: "zh" | "en";
  openTask?: () => void;
}) {
  const device = state.nodes.find(n => n.node_id === worker.node_id || n.agents.some(a => a.agent_id === worker.agent_id));
  const deviceLabel = device ? nodeDisplayName(device,lang) : (lang === "zh" ? "设备" : "Device");
  const detail = worker.detail === worker.status || cardStatus(worker.detail) !== "unknown" ? "" : markdownSummary(worker.detail);
  const title = markdownSummary(worker.title);
  return <ActivityDisclosure className="worker-card" device lang={lang} openTask={openTask} status={worker.status}
    icon={device ? <DeviceIcon node={device} size={16}/> : <Monitor size={16}/>}
    heading={[(lang==="zh"?"调用 ":"Using ")+deviceLabel,title].filter(Boolean).join(" · ")}
    progress={worker.progress_known===false ? undefined : Math.min(100,Math.max(0,worker.progress))}>
    <strong>{title}</strong>
    {detail && <span>{detail}</span>}
  </ActivityDisclosure>;
}
export function SessionWorkerCard({worker,lang="zh",openTask}:{worker:WorkerSummary;lang?:"zh"|"en";openTask?:()=>void}) {
  const detail = markdownSummary(worker.error || worker.summary);
  return <ActivityDisclosure className="worker-card" device lang={lang} openTask={openTask} status={worker.status}
    icon={<Monitor size={16}/>} heading={lang==="zh"?"调用设备":"Using device"}>
    {detail || (lang==="zh"?"暂无执行说明":"No execution details")}
  </ActivityDisclosure>;
}
export function BotPanel({lang="zh",phone=false,bot,state,mutate,close,showClose=false,sessions,selectedSession,selectSession,requestDeleteMember,openProject=()=>{},openGroup=()=>{},draftSessionIds=[],draftPreviews,localRows,connectorApi,cloudRevision=0,connectorSyncVersion=0,openConnectorSession}: {
  phone?:boolean;bot:Bot;state:Workspace;mutate:Mutate;close:()=>void;showClose?:boolean;lang?:"zh"|"en";sessions:Session[];selectedSession?:string;selectSession:(id:string)=>void;requestDeleteMember:(bot:Bot)=>void;openProject?:(id:string)=>void;openGroup?:(id:string)=>void;draftSessionIds?:string[];draftPreviews?:DraftPreviews;localRows?:Session[];
  connectorApi?: MemberConnectorApi; connectorSyncVersion?: number; cloudRevision?: number; openConnectorSession?: (id: string) => Promise<boolean>;
}) {
  const zh=lang==="zh",[tab,setTab]=useState<"info"|"sessions">("info"),[avatarOpen,setAvatarOpen]=useState(false),[skillsOpen,setSkillsOpen]=useState(false);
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
  const links = [
    ...projects.map(item=>({key:item.project_id,item,open:()=>openProject(item.project_id)})),
    ...groups.map(item=>({key:item.group_id,item,open:()=>openGroup(item.group_id)})),
  ];
  const role = (item:typeof links[number]["item"])=>{
    const description = item.members?.find(m=>m.bot_id===bot.bot_id)?.relation_description;
    return description && <small>{description}</small>;
  };
  const modelTitle = zh ? "对话模型" : "Chat model";
  const choice = <ChatOverride key={JSON.stringify([state.account?.user_id,bot.bot_id])} phone={phone} botId={bot.bot_id} client={api} lang={lang} offline={state.offline} revision={cloudRevision} save={chat=>mutate({type:"bot.profile",bot_id:bot.bot_id,patch:{chat}})}/>;
  const mounted = state.skills.filter(s=>s.builtin!==true&&bot.skill_ids.includes(s.skill_id));
  const skills = <Section title={zh?"技能":"Skills"} action={<IconButton className="member-skill-add" label={zh?"添加技能":"Add skills"} onClick={()=>setSkillsOpen(true)}><Plus size={16}/>{phone && (zh?"添加":"Add")}</IconButton>}>
        {!phone && !mounted.length&&<p className="section-empty">{zh?"暂无技能":"No skills"}</p>}
        {mounted.map(s=><div className="compact-row" key={s.skill_id}><span>{s.name}</span><button type="button" className="text-button" onClick={()=>void saveBot(current=>({...current,skill_ids:current.skill_ids.filter(id=>id!==s.skill_id)}))}>{zh?"移除":"Remove"}</button></div>)}
      </Section>;
  const connectors = connectorApi && openConnectorSession && <MemberConnectors phone={phone} key={bot.bot_id} botId={bot.bot_id} snapshot={bot.connectors} api={connectorApi} lang={lang}
        syncVersion={connectorSyncVersion} disabled={Boolean(bot.deleting_at)} openSession={openConnectorSession}/>;
  return <aside className={phone?"bot-panel phone-pai":"bot-panel"} aria-label={zh?"派派详情":"Pai Details"}>
    {phone&&<header><strong>{zh?"派派详情":"Pai Details"}</strong>
      <IconButton className="panel-close" label={zh?"折叠派派详情":"Close Pai Details"} onClick={close}><X size={19}/></IconButton>
    </header>}
    <div className="tabs">
      <button className={tab==="info"?"active":""} aria-pressed={tab==="info"} onClick={()=>setTab("info")}>{zh?"信息":"Info"}</button>
      <button className={tab==="sessions"?"active":""} aria-pressed={tab==="sessions"} onClick={()=>setTab("sessions")}>{zh?"历史会话":"Chat history"}</button>
      {showClose&&!phone&&<IconButton className="panel-close" label={zh?"折叠派派详情":"Close Pai Details"} onClick={close}><X size={18} strokeWidth={1.5}/></IconButton>}
    </div>
    <div className="panel-scroll">{tab==="sessions"?<AllSessions draftPreviews={draftPreviews} localRows={localRows} bots={state.bots} sessions={sessions} selected={selectedSession} select={selectSession} mutate={mutate} draftSessionIds={draftSessionIds} lang={lang}/>:<>
      <div className="member-profile">
        <div className="member-avatar-field">
          <button className="member-avatar-button" type="button" disabled={Boolean(bot.deleting_at||state.offline)} aria-label={zh?"更换头像":"Change avatar"} title={zh?"更换头像":"Change avatar"} onClick={()=>setAvatarOpen(true)}><Avatar bot={bot} variant="circle" size={phone?62:54}/></button>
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
        <MemoryChange phone={phone} change={bot.memory_change} lang={lang}/>
      </div>
      {editing&&<Modal title={editing==="name"?(zh?"修改名称":"Rename"):(zh?"编辑简介":"Edit summary")} close={()=>setEditing(undefined)} closeLabel={zh?"关闭":"Close"} dismissible={!saving} onSubmit={saveProfile} footer={<div className="actions"><button type="button" className="secondary ghost" disabled={saving} onClick={()=>setEditing(undefined)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={saving} type="submit">{zh?"保存":"Save"}</button></div>}>
        {editing==="name"?<input autoFocus aria-label={zh?"名称":"Name"} aria-invalid={Boolean(editError)} value={value} maxLength={60} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/>:<><textarea autoFocus aria-label={zh?"简介":"Summary"} aria-invalid={Boolean(editError)} rows={4} maxLength={120} value={value} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/><small className="member-summary-count">{value.length}/120</small></>}
        {editError&&<p className="member-save-error" role="alert">{editError}</p>}
      </Modal>}
      {avatarOpen&&<Modal title={zh?"选择派派头像":"Choose avatar"} close={()=>setAvatarOpen(false)}><AvatarPicker ella={bot.kind==="secretary"} lang={lang} value={bot.avatar} pool={state.avatar_pool} onChange={async avatar=>{const asset=state.avatar_pool.find(a=>a.id===avatar);if(await saveBot(current=>({...current,avatar,avatar_file_id:asset?.file_id,avatar_filename:asset?.filename}),"avatar"))setAvatarOpen(false);}}/></Modal>}
      {phone ? <>
        <div className="pai-config">
          {choice}
          <div className="pai-setting"><Sparkles size={20}/>{skills}</div>
          {connectors}
        </div>
        <h3 className="pai-project-title">{zh?"参与的项目":"Projects"} <small>{projects.length}</small>
          {groups.length > 0 && <small>{zh?"· 项目组":"· Groups"} {groups.length}</small>}
        </h3>
        <div className="pai-projects">
          {links.map(({key, item, open})=><button key={key} onClick={open}>
            <span><strong>{item.name}</strong><small>{item.code}</small></span><ChevronRight size={16}/>
            {role(item)}
          </button>)}
          {!links.length&&<p className="section-empty">{zh?"暂无关联项目":"No linked projects"}</p>}
        </div>
      </> : <>
        <Section title={modelTitle}>{choice}</Section>
        {skills}
        <Section title={zh?"参与的项目":"Projects"}>
          <div className="member-project-chips">{links.map(({key,item,open})=><button key={key} className="secondary" onClick={open}>
            <code>{item.code}</code> {item.name}{role(item)}
          </button>)}</div>
          {!links.length&&<p className="section-empty">{zh?"暂无关联项目":"No linked projects"}</p>}
        </Section>
        {connectors}
      </>}
      {skillsOpen&&<MemberSkillsDialog bot={bot} skills={state.skills} lang={lang} close={()=>setSkillsOpen(false)} save={ids=>saveBot(current=>({...current,skill_ids:ids}))}/>}
    </>}</div>
  </aside>;
}
function Composer({draft, field, session, state, lang, children}: {
  draft: DraftText & {setText: (value:string) => void};
  field: React.RefObject<HTMLTextAreaElement | null>;
  session: Session;
  state: Workspace;
  lang: "zh" | "en";
  children: (text: string, mentions: ReturnType<typeof useComposerMentions>) => React.ReactNode;
}) {
  const text = useSyncExternalStore(draft.subscribe, draft.read);
  const mentions = useComposerMentions(field, session.session_id, text, state, session.bot_id, lang, draft.setText);
  return <div className="composer-wrap">{children(text, mentions)}</div>;
}

function StreamMarkdown({body,ended,scroll,pinned,lang}:{lang:"zh"|"en";body:ReturnType<LiveChatStore["body"]>;ended:boolean;
  scroll:React.RefObject<HTMLDivElement|null>;pinned:React.RefObject<boolean>}) {
  const content=useSyncExternalStore(body.subscribe,body.read);
  useLayoutEffect(()=>{
    const view=scroll.current;
    if(view && pinned.current)view.scrollTop=view.scrollHeight;
  },[content,scroll,pinned]);
  return <Markdown lang={lang} content={content} streaming={!ended}/>;
}

function ComposerOverlay({scroll, children}: {scroll: React.RefObject<HTMLDivElement | null>; children: React.ReactNode}) {
  const overlay = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const view = scroll.current, bar = overlay.current;
    if (!view || !bar) return;
    const measure = () => {
      const atEnd = view.scrollHeight - view.clientHeight - view.scrollTop < 2;
      view.style.setProperty("--overlay-height", bar.offsetHeight + "px");
      if (atEnd) view.scrollTop = view.scrollHeight;
    };
    measure();
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(bar);
    return () => {
      observer?.disconnect();
      view.style.removeProperty("--overlay-height");
    };
  }, [scroll]);
  return <div className="composer-overlay" ref={overlay}>{children}</div>;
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
  outbox, retryLocal,
  chatOperation,
  attachmentApi,
  resources,
  updateResource,
  connectorApi,
  connectorSyncVersion,
  cloudRevision,
  openConnectorSession,
  attachmentDrafts,
  draftSessionIds,
  uploadFiles,
  removeAttachment,
  attachmentError,
  openList,
  openRunning,
  messageJump,
  jumpToMessage,
  earlier,
  streamStore,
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
  memorySave,
  userAvatarUrl,
  userName,
}: {
  lang?: "zh" | "en";
  notificationsReady?: boolean;
  state: Workspace;
  bot: Bot;
  session?: Session;
  composerFocus?: {targetSessionID: string; requestSeq: number};
  finishComposerFocus?: (request: {targetSessionID: string; requestSeq: number}) => void;
  newDrafts?: Session[];
  draftPreviews?: DraftPreviews;
  composerDraft?: DraftText & {setText:(text:string)=>void;takeText?:()=>((ok:boolean)=>void);temporary?:boolean;submitting?:boolean;
    reply?:ReplyTarget;setReply?:(target?:ReplyTarget)=>void};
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
    delivery?: "queue" | "interrupt" | "enqueue",
    localFiles?: LocalFileRef[],
  ) => Promise<boolean>;
  outbox: LocalTurn[];
  retryLocal: (turn:LocalTurn)=>void;
  chatOperation: (action: Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) => Promise<boolean>;
  attachmentApi: Pick<SkiffApi,"attachmentContent"|"taskReport"|"taskCards"|"secrets">;
  resources?: ResourceClient;
  updateResource?: (card: ResourceCard) => void;
  connectorApi?: MemberConnectorApi;
  connectorSyncVersion?: number; cloudRevision?: number;
  openConnectorSession?: (id: string) => Promise<boolean>;
  attachmentDrafts: AttachmentDraft[];
  draftSessionIds: string[];
  uploadFiles: (files: File[]) => Promise<void>;
  removeAttachment: (draft: AttachmentDraft) => void;
  attachmentError: (message:string)=>void;
  openList: () => void;
  openRunning?: (id:string,task?:import("../api/models").ProjectTask)=>void;
  messageJump?: {sessionId: string; messageId: string};
  jumpToMessage?: (id:string)=>void;
  earlier?: (id:string,before:string)=>Promise<void>;
  finishMessageJump?: (jump: {sessionId:string; messageId:string}) => void;
  openNode: (id: string) => void;
  openProject: (id: string) => void;
  openGroup: (id: string) => void;
  panel: boolean;
  panelLayout: "inline" | "drawer" | "web-drawer";
  requestDeleteMember: (bot: Bot) => void;
  notificationEntry?: React.ReactNode;
  setPanel: (v: boolean) => void;
  streamStore?: LiveChatStore;
  stream?: { session_id: string; turn_id: string; ended?: boolean; showedBody?: boolean; reply: string };
  memorySave?: MemorySaveStatus;
  userAvatarUrl?: string | null;
  userName?: string;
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
  const markdownCache = useMemo(chatMarkdownCache, [state.account?.user_id]);
  const collaborationById = new Map(state.collaborations?.map(c => [c.id, c]));
  const linkedWorkers = session ? sessionWorkers(session, state.workers) : [];
  const activeWorkers = linkedWorkers.filter(w => isActiveWorker(w.status));
  const activeCollaborations = session ? activeOutgoingCollaborations(session.session_id, state.collaborations) : [];
  const zh = lang === "zh";
  const tasks = [...state.tasks ?? [], ...state.projects.flatMap(p => p.tasks ?? [])];
  const linkedTask = (id: string, taskId?: string | null) =>
    tasks.find(task => taskId ? task.id === taskId : task.activities.some(activity => activity.id === id));
  const openWorker = (id: string, taskId?: string) => {
    const task = linkedTask(id, taskId ?? summaryById.get(id)?.task_id);
    return task && openRunning ? () => openRunning(id, task) : undefined;
  };
  const summaryById = new Map(linkedWorkers.map(worker => [worker.id, worker]));
  const cardWorkerIds = new Set(session?.messages.map(deviceRequestId));
  const unlistedWorkers = linkedWorkers.filter(w => !cardWorkerIds.has(w.id) &&
    (isActiveWorker(w.status) || ((w.status === "canceled" || w.status === "cancelled") &&
      !session?.messages.some(m => m.card_status === "canceled" && m.question_card?.worker_decision?.worker_id === w.id))));
  const running =
    stream?.session_id === session?.session_id ? stream : undefined;
  const hasTranscript = Boolean(session && (outbox.length || session.messages.some(m=>m.role!=="system" || !m.engine_switch) || running));
  const turn = running?.ended ? undefined : running?.turn_id;
  const waiting = turn && !running?.showedBody && !running?.reply.trim() && !session?.messages.some(m =>
    (m.turn_id === turn || m.activity_turn_id === turn) && !m.card_status &&
    (m.execution_route || (m.question_card && m.question_card.kind !== "bot-collaboration")));
  const activeTurn = waiting || running?.reply.trim() ? running?.turn_id : undefined;
  const liveRow = useMemo<Message | undefined>(() => {
    if (!activeTurn) return;
    const parent = session?.messages.find(m=>m.role==="user" && m.turn_id===activeTurn);
    return {message_id:"live:"+activeTurn,role:"assistant",turn_id:activeTurn,reply_to_message_id:parent?.message_id,content:"",created_at:""};
  }, [session?.messages, activeTurn]);
  const {rows,queued,pending,answers} = useMemo(() => {
    const history = chatMessages(session?.messages ?? [],liveRow);
    const queued = history.filter(m => m.role === "user" && m.status === "queued" && !m.awaiting_claim);
    // A legacy keyed head has no admission flag. Stream state cannot reclassify it.
    if (queued[0]?.awaiting_claim == null && queued[0]?.client_message_id && !queued[0].source) queued.shift();
    const waitingRows = new Set(queued);
    const rows = history.filter(m => !waitingRows.has(m));
    const pending = history.filter(m=>isQuestion(m) && !m.card_status);
    const answers = new Map(rows.flatMap(m=>m.role==="user" && m.quote?.role==="assistant" && m.quote.content
      ? [[m.quote.message_id,m.message_id] as const] : []));
    return {rows,queued,pending,answers};
  },[session?.messages,liveRow]);
  const timeline = outbox.length ? [...rows] : rows;
  const localRows = new Map<string,LocalTurn>();
  for(const turn of outbox) {
    if (!turn.failed && turn.delivery === "enqueue") continue;
    const message_id="local:"+turn.clientMessageId;
    localRows.set(message_id,turn);
    const source=turn.reply && replySource(session,turn.reply);
    timeline.push({message_id,client_message_id:turn.clientMessageId,role:"user",content:turn.content,
      quote:turn.reply && {message_id:turn.reply.id,role:source && (source.role==="user"?"user":"assistant"),content:source && replyText(source)},
      attachments:turn.attachments,local_files:turn.local_files,created_at:turn.startedAt});
  }
  const lastLocal = localRows.get(timeline.at(-1)?.message_id ?? "");
  const hasActivity = Boolean(pending.length || activeWorkers.length || activeCollaborations.length || queued.length);
  const prepend=useRef<{id:string;before:string;height:number;top:number} | null>(null);
  const pinned=useRef(true),lastScrollSession=useRef<string|undefined>(undefined);
  useLayoutEffect(() => {
    const switched=lastScrollSession.current!==session?.session_id;
    lastScrollSession.current=session?.session_id;
    if(switched){pinned.current=true;prepend.current=null;}
    const anchor=prepend.current, view=scroll.current;
    if(view && anchor && anchor.id===session?.session_id && anchor.before!==session.next_before_cursor){
      if(!pinned.current)view.scrollTop=anchor.top + view.scrollHeight-anchor.height;
      prepend.current=null;
    }
    if(pinned.current)scroll.current?.scrollTo({top:scroll.current.scrollHeight,behavior:"instant"});
  }, [session?.session_id,session?.next_before_cursor,timeline.length,running?.reply,lastLocal?.clientMessageId,lastLocal?.failed]);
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
  const activities: Activity[] = [];
  const stopLabel = zh ? "停止回复" : "Stop response";
  for (const worker of activeWorkers) {
    const record = state.workers.find(w => w.worker_id === worker.id);
    const node = state.nodes.find(n => n.node_id === record?.node_id || n.agents.some(a => a.agent_id === record?.agent_id));
    const task = linkedTask(worker.id, worker.task_id);
    activities.push({kind:"device", id:worker.id, status:worker.status,
      name:node ? nodeDisplayName(node,lang) : zh ? "设备" : "Device",
      title:task?.title || record?.title || markdownSummary(worker.summary) || (zh ? "设备任务" : "Device task"),
      open:() => openRunning?.(worker.id,task), stop:() => cancelWorker(worker.id)});
  }
  for (const order of activeCollaborations) {
    const peer = state.bots.find(b => b.bot_id === order.to_bot_id);
    activities.push({kind:"collaboration", id:order.id, status:order.status, peer,
      name:peer ? memberDisplayName(peer, lang) : zh ? "派派" : "Pai", title:order.title,
      open:() => openRunning?.(order.id), stop:() => cancelCollaboration(order.id)});
  }
  const bridge=window.skiffDesktop;
  const desktop=Boolean(bridge?.isDesktop);
  const appleKeys=composerPlatform(navigator);
  const queueKey=appleKeys?"⌥⏎":"Ctrl+Enter";
  const breakKey=appleKeys?"⇧⏎":"Shift+Enter";
  const localNode=desktop?state.nodes.find(node=>node.local):undefined;
  const localFiles=localFileDraft?.files??[];
  const selecting=Boolean(uploadingSelections[session?.session_id||""]);
  const hasDraft=hasDraftContent(composerDraft?.read() ?? "",attachmentDrafts,localFiles);
  const reply=composerDraft?.reply;
  const firstChat = useFirstChat(state, session, desktop && !running && !outbox.length && !reply && !messageJump, hasDraft);
  const original=reply && replySource(session,reply);
  const answering=reply?.kind==="question";
  const replying=outbox.some(t=>t.reply&&!t.failed);
  const canSend=!composerDisabled&&!replying&&!(composerDraft?.temporary&&outbox.length)&&!selecting&&!attachmentDrafts.some(d=>!d.attachment||d.removing||d.attachment.deleting)&&hasDraft;
  const cursor=useRef<{session?:string;id:string}>(undefined);
  function selectReply(m:Message, focus=true) {
    const target=replyTarget(m);
    if(!target)return;
    composerDraft?.setReply?.(target);
    cursor.current={session:session?.session_id,id:m.message_id};
    if(focus)composerInput.current?.focus({preventScroll:true});
  }
  function locateQuestion() {
    const last=cursor.current?.session===session?.session_id?cursor.current?.id:undefined;
    const next=pending[(pending.findIndex(m=>m.message_id===last)+1)%pending.length];
    if(!hasDraft && !selecting && !replying)selectReply(next,false);
    else {
      cursor.current={session:session?.session_id,id:next.message_id};
      if(reply?.id!==next.message_id)showToast(zh?"草稿已保留，点回复可切换引用。":"Draft kept. Choose Reply to change the quote.");
    }
    jumpToMessage?.(next.message_id);
  }
  function quoteLink(q:Quote) {
    if(!q.role || !q.content)return <span className="quote-link">{zh?"原文不可用":"Original unavailable"}</span>;
    const by=q.role==="user"?(zh?"我":"Me"):memberDisplayName(bot,lang);
    return <button type="button" className="quote-link" aria-label={(zh?"查看原文，":"View original, ")+by+" "+q.content}
      onClick={()=>jumpToMessage?.(q.message_id)}>
      <Reply size={14} aria-hidden/><strong>{by}</strong><span>{q.content}</span>
    </button>;
  }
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
  async function submit(delivery:"queue"|"interrupt"|"enqueue"=turn ? "interrupt" : "queue") {
    if (!canSend) return;
    const content = composerDraft?.read().trim() ?? "";
    const attachments=attachmentDrafts.flatMap(d=>d.attachment?[d.attachment]:[]);
    if(answering && (attachmentDrafts.length || localFiles.length || !content)){
      showToast(zh?"回复问题只能发送文字，请移除附件或取消引用。":"Questions take text only. Remove attachments or cancel the quote.",{tone:"error"});
      return;
    }
    if(answering)delivery="queue";
    if(attachments.filter(a=>a.kind==="image").reduce((bytes,a)=>bytes+a.size_bytes,0)>maxMessageImageBytes) {
      attachmentError(attachmentErrorMessage("CHAT_IMAGE_SIZE_EXCEEDED",lang)!);return;
    }
    // The draft registry owns unsent text until the first durable receipt.
    const settle=reply?undefined:composerDraft?.takeText?.();
    const settleFiles=localFileDraft?.take();
    let ok=false;
    try {ok=localFiles.length
      ? await send(content, "", false, undefined, attachments, delivery, localFiles)
      : await send(content, "", false, undefined, attachments, delivery);}
    finally {settle?.(ok);settleFiles?.(ok);}
  }
  const liveBody=useMemo(()=>activeTurn&&session ? streamStore?.body(session.session_id,activeTurn) : undefined,
    [streamStore,session?.session_id,activeTurn]);
  const liveBubble=running&&activeTurn&&(
    <>
      <div className="assistant-message" data-live-stream="true">
        <Avatar bot={bot} variant="circle" size={28} />
        <div className="message-content">
          <div className="message-author">{memberDisplayName(bot,lang)}</div>
          {waiting ? <div className="stream-thinking" role="status" aria-label={zh?"正在思考":"Thinking"}>
            <i/><i/><i/>
          </div> : liveBody ? <StreamMarkdown lang={lang} key={activeTurn} body={liveBody} ended={!!running.ended} scroll={scroll} pinned={pinned}/>
            : <Markdown lang={lang} content={running.reply} streaming={!running.ended} />}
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
      phone={mobile && !desktop}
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
      cloudRevision={cloudRevision}
      openConnectorSession={openConnectorSession}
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
        <div className="chat-scroll" ref={scroll} onScroll={({currentTarget:view})=>{
          if(!earlier || !session?.next_before_cursor || prepend.current || view.scrollTop>48 || view.scrollHeight-view.clientHeight-view.scrollTop<96)return;
          const anchor={id:session.session_id,before:session.next_before_cursor,height:view.scrollHeight,top:view.scrollTop};
          prepend.current=anchor;
          void earlier(anchor.id,anchor.before).finally(()=>requestAnimationFrame(()=>{
            if(prepend.current===anchor)prepend.current=null;
          }));
        }}>
          <div className="chat-inner">
            {session && hasTranscript && !firstChat ? (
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
                <Empty title={firstChat ? (zh ? "你好，我是艾拉" : "Hi, I’m Ella") : lang==="zh"?`和 ${memberDisplayName(bot,lang)} 开始对话`:`Start a chat with ${memberDisplayName(bot,lang)}`}>
                  <Avatar bot={bot} variant="circle" size={62} />
                  <p>{firstChat ? (zh ? "今天想一起做点什么？" : "What would you like to work on today?") :
                    (zh ? "告诉派派你想完成什么，开始协作。" : "Tell your Pai what you want to accomplish.")}</p>
                  {firstChat && <LocalSetup key={firstChat} state={state} lang={lang} mutate={mutate}
                    close={() => requestAnimationFrame(() => composerInput.current?.focus({preventScroll:true}))}/>}
                  {!session && (
                    <button className="primary" onClick={newSession}>
                      {lang==="zh"?"新建会话":"New chat"}
                    </button>
                  )}
                </Empty>
              )
            )}
            {session&&!firstChat&&timeline.map((m) => {
              if (m === liveRow) return <Fragment key={m.message_id}>{liveBubble}</Fragment>;
              const approval = m.question_card?.kind === "agent-approval";
              const collaboration = m.question_card?.kind === "bot-collaboration" && m.question_card.collaboration;
              const question=isQuestion(m);
              const answer=question && m.card_status==="confirmed" && answers.get(m.message_id);
              const body = question ? replyText(m) : m.role === "user" ? m.content : executionCardContent(m,state.nodes,lang);
              const trimmed = body.trim();
              const cardOnly = m.role === "assistant" && (m.task_card || approval || collaboration ||
                !question && trimmed === m.question_card?.worker_decision?.summary);
              const text = trimmed && !cardOnly ? body : undefined;
              const markdown = text && <Markdown lang={lang} content={text} cache={markdownCache} />;
              const ref = decisionRef(m);
              const local=localRows.get(m.message_id);
              const settled = !local && !m.interrupted && (!m.status || m.status === "sent" || m.status === "completed");
              const timestamp = <MessageTimestamp value={m.created_at} lang={lang} text={settled ? text : undefined}
                reply={settled && replyTarget(m) ? ()=>selectReply(m) : undefined}
                sending={m.status === "queued" || local?.failed === false}/>;
              const rowKey=m.role==="user"&&m.client_message_id?"intent:"+m.client_message_id:m.message_id;
              return <Fragment key={rowKey}>{m.role==="system" ? <div className="date-rule" data-message-id={m.message_id}><span>{m.content}</span></div> : m.role === "user" ? (
                <div id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} data-message-status={m.status} data-local-send={local?(local.failed?"failed":"sending"):undefined} className="user-message">
                  <div className="user-content">
                    <div className="user-bubble">
                      {m.quote && quoteLink(m.quote)}
                      {m.source && <MessageSource source={m.source} lang={lang}/>}
                      <MessageAttachments attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                      <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                      {markdown}
                      {local?.failed && <SendFailure reason={local.failed} offline={state.offline} zh={zh} retry={()=>retryLocal(local)}/>}
                    </div>
                    {timestamp}
                  </div>
                  {m.source ? (
                    <span className="user-avatar"><Forward size={14} aria-hidden="true"/></span>
                  ) : (
                    <UserAvatar avatarUrl={userAvatarUrl} fallback={Array.from(userName || state.account?.name || (zh ? "我" : "Me"))[0].toUpperCase()} />
                  )}
                </div>
              ) : (
                <div key={m.message_id} id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} data-message-status={m.status} className="assistant-message">
                  <Avatar bot={bot} variant="circle" size={28} />
                  <div className="message-content">
                    <div className="message-author">
                      {memberDisplayName(bot, lang)}
                      {question && !m.card_status && <button type="button" className="reply-status pending" onClick={()=>selectReply(m)}>{zh?"待回复":"Awaiting reply"}</button>}
                      {question && m.card_status==="confirmed" && <button type="button" className="reply-status" disabled={!answer}
                        onClick={()=>answer && jumpToMessage?.(answer)}>{zh?"已回复":"Replied"}</button>}
                      {m.interrupted&&<small className="stopped-turn"><Square size={10} fill="currentColor"/>{lang==="zh"?"已停止":"Stopped"}</small>}
                    </div>
                    <MessageAttachments attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                    <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                    {m.thinking?.trim() && <Thinking lang={lang} content={m.thinking} />}
                    {m.secret_export_card && <SecretHandoff card={m.secret_export_card} client={attachmentApi.secrets} lang={lang}/>}
                    {m.task_card ? <Handoff card={m.task_card} lang={lang} api={attachmentApi}
                      current={bot} bots={state.bots} openTask={openWorker(m.task_card.id,m.task_card.task_id)}
                      stop={id=>m.task_card?.to_kind==="device"?cancelWorker(id):cancelCollaboration(id)}/>
                      : m.status === "failed" ? <div className="failed-turn">
                      <small role="status">{m.error ? cleanClientError(m.error, lang) : (zh ? "回复失败，请重试" : "The reply failed. Try again.")}</small>
                      {m.retryable !== false && m.source?.kind !== "collaboration" && <button type="button" className="secondary" disabled={disabled} onClick={async () => {
                        setSending(true);
                        try { await mutate({type:"session.retry", session_id:session.session_id, message_id:m.message_id}); }
                        finally { setSending(false); }
                      }}>{zh ? "重试" : "Retry"}</button>}
                    </div> : approval ? <AgentApproval notificationsReady={notificationsReady} message={m} sessionId={session.session_id} state={state} lang={lang} mutate={mutate}/> : collaboration
                      ? <CollaborationCard order={collaborationById.get(collaboration.id) ?? collaboration}
                          bot={state.bots.find(b => b.bot_id === collaboration.to_bot_id)}
                          lang={lang} select={selectSession} openTask={openWorker(collaboration.id,collaboration.task_id)}/>
                      : question && !m.card_status && text
                        ? <button type="button" className="reply-question" onClick={()=>selectReply(m)}>{text}</button>
                        : markdown}
                    {m.status === "failed" && m.resource_card && markdown}
                    {m.resource_card && resources && updateResource && <MessageResource
                      key={JSON.stringify([state.account?.user_id, session.session_id, m.message_id, m.resource_card.rev])}
                      card={m.resource_card} body={trimmed} client={resources} update={updateResource} zh={zh} nodes={state.nodes}/>}
                    {m.card_status&&m.card_status!=="allowed"&&m.card_status!=="denied"&&!approval&&m.question_card?.kind!=="item-decision"&&m.question_card?.kind!=="worker-decision"&&m.question_card?.kind!=="workspace-action"&&(m.question_card||m.execution_route)&&<small className="card-status">{{confirmed:lang==="zh"?"已确认":"Confirmed",canceled:lang==="zh"?"已取消":"Canceled",expired:lang==="zh"?"已失效":"Expired"}[m.card_status]}</small>}
                    {m.question_card?.kind==="workspace-action"&&m.question_card.workspace_action&&<WorkspaceActionQuestion key={m.question_card.workspace_action.proposal_id}
                      card={m.question_card} status={m.card_status} state={state} lang={lang} disabled={!ref||disabled||Boolean(running)||!session.needs_you}
                      submit={(choice,onError)=>mutate({...ref!,type:"workspace.action.answer",session_id:session.session_id,proposal_id:m.question_card!.workspace_action!.proposal_id,choice},onError)}/>}
                    {!question && m.question_card?.kind==="worker-decision" && m.question_card.worker_decision &&
                      <WorkerDecisionQuestion status={m.card_status} key={m.question_card.worker_decision.question_id}
                        card={{...m.question_card.worker_decision,node_name:nodeNameForId(state.nodes,m.question_card.worker_decision.node_id,m.question_card.worker_decision.node_name||"",lang)}}
                        lang={lang} disabled={!ref || disabled || Boolean(running)}
                        submit={(option_id,custom_input)=>mutate({...ref!,type:"worker.decision",session_id:session.session_id,worker_id:m.question_card!.worker_decision!.worker_id,question_id:m.question_card!.worker_decision!.question_id,option_id,custom_input},()=>{})}/>}
                    {m.question_card?.kind==="project-relation"&&!m.card_status&&<ProjectRelationQuestion card={m.question_card} lang={lang} disabled={!ref || disabled || !session.needs_you} submit={(proposal_id,choice)=>mutate({...ref!,type:"project.relation.answer",session_id:session.session_id,proposal_id,choice})}/>}
                    {!question && m.question_card?.kind==="item-decision" && ref && <TaskQuestion lang={lang} card={m.question_card}
                      source={memberDisplayName(bot,lang)} status={m.card_status}
                      submit={(decision,cancel,expected_version)=>mutate({...ref,type:"task.answer",expected_version,decision,cancel})}/>}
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
                    {timestamp}
                  </div>
                </div>
              )}</Fragment>;
            })}
            {unlistedWorkers.map(worker => {
              const record = state.workers.find(w => w.worker_id === worker.id);
              return <div className="assistant-message" key={worker.id} id={"message-"+worker.id} tabIndex={-1}>
                <Avatar bot={bot} variant="circle" size={28}/>
                <div className="message-content">
                  <div className="message-author">{memberDisplayName(bot,lang)}</div>
                  {record
                    ? <WorkerCard worker={record} state={state} lang={lang} openTask={openWorker(worker.id)}/>
                    : <SessionWorkerCard worker={worker} lang={lang} openTask={openWorker(worker.id)}/>}
                  <MessageTimestamp value={worker.updated_at} lang={lang}/>
                </div>
              </div>;
            })}
          </div>
        </div>
        {session && composerDraft && <Composer draft={composerDraft} field={composerInput} session={session} state={state} lang={lang}>
          {(input, mentions) => <>
          {(hasActivity || memorySave || mentions.panel) && <ComposerOverlay scroll={scroll}>
            {memorySave && <div className="activity-bookmarks"><MemorySaveHint status={memorySave} lang={lang} /></div>}
            {hasActivity && <ActivityBar key={session.session_id} phone={mobile && !desktop}
              items={activities} lang={lang} disabled={composerDisabled} queue={queued.map(m=>({
                id:m.message_id, source:m.source && <MessageSource source={m.source} lang={lang}/>, title:m.content.trim() || (zh?"附件":"Attachment"), pending:chatPending.has(m.message_id),
                action:m.source?.kind==="collaboration"?undefined:type=>void runChatAction(m.message_id,{type,session_id:session.session_id,message_id:m.message_id})
              }))}>
              {pending.length>0 && <button type="button" className="running-bookmark reply-bookmark" onClick={locateQuestion}
                title={zh?"定位待回复的问题，再点切换":"Find a pending question. Press again to cycle."}>
                <i aria-hidden/>{zh?"需要你":"Needs you"} · {pending.length}<ChevronsUpDown size={13} aria-hidden/>
              </button>}
            </ActivityBar>}
            {mentions.panel}
          </ComposerOverlay>}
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

            {reply && <div className="composer-quote">
              {quoteLink(original?{message_id:original.message_id,role:original.role==="user"?"user":"assistant",content:replyText(original)}:{message_id:reply.id})}
              <button type="button" className="quote-cancel" aria-label={zh?"取消引用":"Cancel quote"} onClick={()=>{composerDraft?.setReply?.();composerInput.current?.focus();}}><X size={14} aria-hidden/></button>
            </div>}
            <DraftAttachments lang={lang} drafts={attachmentDrafts} api={attachmentApi} disabled={composerDisabled} remove={removeAttachment}>
              {localFileDraft&&localFiles.length>0&&<DraftLocalFiles draft={localFileDraft} lang={lang} disabled={composerDisabled}/>}
            </DraftAttachments>
            <textarea
              ref={composerInput}
              aria-label={lang==="zh"?"消息输入框":"Message input"}
              placeholder={lang==="zh"?"给 " + memberDisplayName(bot,lang) + " 发消息…":"Message " + memberDisplayName(bot,lang) + "…"}
              value={input}
              readOnly={composerDraft?.submitting}
              {...mentions.props}
              onChange={e => {
                composerDraft?.setText(e.currentTarget.value);
                mentions.track(e.currentTarget);
              }}
              rows={2}
              onPaste={e=>{
                const files=Array.from(e.clipboardData.items||[]).filter(item=>item.kind==="file"&&imageMimeTypes.has(item.type)).flatMap(item=>{const file=item.getAsFile();return file?[file]:[]});
                if(!files.length)files.push(...Array.from(e.clipboardData.files||[]).filter(isChatImage));
                if(files.length){e.preventDefault();void addFiles(files);}
              }}
              onKeyDown={(e) => {
                if (mentions.handleKey(e)) return;
                const action=composerKey(e.nativeEvent,appleKeys,Boolean(turn),canSend);
                if(action){
                  e.preventDefault();
                  if(action==="newline") {
                    const field=e.currentTarget;
                    if(!field.readOnly){
                      field.setRangeText("\n",field.selectionStart,field.selectionEnd,"end");
                      composerDraft?.setText(field.value);
                    }
                  } else if(!e.repeat)void submit(action==="queue"?"enqueue":undefined);
                }
              }}
            />
            <div className="composer-bar">
              {!desktop&&<input ref={fileInput} type="file" multiple hidden aria-label={lang==="zh"?"选择附件":"Choose attachments"} onChange={e=>{const files=Array.from(e.target.files||[]);e.target.value="";void addFiles(files);}}/>}
              <button type="button" className="icon-button composer-attach" aria-label={lang==="zh"?"添加附件":"Add attachment"} title={lang==="zh"?"添加图片或文件":"Add image or file"} disabled={composerDisabled||selecting||Boolean(desktop&&!bridge?.pickChatFiles)||localFiles.length>=maxLocalFiles&&attachmentDrafts.length>=maxMessageAttachments} onClick={pickFiles}><Plus size={20}/></button>
              <div className="composer-actions">
                {turn && !answering && hasDraft && <button type="button" className="composer-queue"
                  title={mobile?undefined:zh?`Tab / ${queueKey} 排队，${breakKey} 换行`:`Tab / ${queueKey} to queue, ${breakKey} for a new line`}
                  disabled={!canSend} onClick={()=>void submit("enqueue")}>
                  {zh?"排队":"Queue"}{!mobile && " "+queueKey}
                </button>}
                {turn && !hasDraft ? <button type="button" className="send-button stop-response" title={stopLabel}
                  aria-label={stopLabel} disabled={composerDisabled || chatPending.has(turn)}
                  onClick={()=>void runChatAction(turn,{type:"session.stop",session_id:session.session_id,turn_id:turn})}>
                  <span aria-hidden/>
                </button> : <button type="submit" className="send-button" aria-label={zh?"发送消息":"Send message"} title={zh?"发送消息":"Send message"} disabled={!canSend}>
                  <ArrowUp size={17} strokeWidth={1.8} />
                </button>}
              </div>
            </div>
          </form>
          </>}
        </Composer>}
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
