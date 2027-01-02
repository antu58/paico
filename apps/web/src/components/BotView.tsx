import { ChatTopEdge, readingTop } from "./ChatTopEdge";
import { RiverEmpty } from "./RiverEmpty";
import { PanelToggle } from "./WorkspaceTitleBar";
import {composerTyping} from "../api/visibility";
import { PaiStatus, usePaiPresence } from "./PaiPresence";
import {InfoNew, InfoSummary, useInfoList} from "./PaiInfo";
import {PaiAvatarDialog} from "./PaiAvatarDialog";
import {paiPortrait} from "../api/avatars";
import {api} from "../api";
import {canSubmitChat} from "../api/hostSnapshot";
import {HostIssue,HostProfile} from "./HostProfile";
import {useHostValue} from "./HostDevices";
import { useCopyText } from "./useCopyText";
import { awaitingDecision, type LiveChatStore } from "../api/chatStreams";
import { useComposerMentions } from "./ComposerMentions";
import { Handoff } from "./Handoff";
import { composerKey, composerPlatform } from "./composerKeys";
import { useToast } from "./Toast";
import { isWorkspaceCard } from "../api/workspaceAction";
import { WorkspaceActionQuestion } from "./WorkspaceActionQuestion";
import { memberDisplayName } from "../api/memberNames";
import {
  TaskQuestion,
  QuestionOptions,
} from "./QuestionCard";
import { cleanClientError, RemoteRequestError } from "../api/clientErrors";
import { PaiProposal } from "./PaiProposal";
import { AgentApproval } from "./AgentApproval";
import { WorkerDecisionQuestion } from "./WorkerDecisionQuestion";
import { Fragment, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import {
  ArrowUp, Camera, ChevronLeft, Pencil, Sparkles,
  MoreHorizontal,
  Square,
  Copy,
  Reply,
  ChevronsUpDown,
  PanelRightClose,
  PanelRightOpen,
  Plus,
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
  type ExecutionRoute,
  type Node as DeviceNode,
} from "../api/models";
import {
  Avatar,
  Empty,
  Field,
  IconButton,
  Markdown,
  TaskLinks,
  chatMarkdownCache,
  Modal,
  Section,
  Thinking,
} from "./ui";
import { activeOutgoingCollaborations, chatMessages, isSystemNote, decisionRef, deviceRequestId, isActiveWorker } from "../api/sessions";
import { DialogSurface, Popover } from "./overlays";

import { type ActivityTarget, CollaborationCard, durationLabel } from "./CollaborationCard";
import { nodeDisplayName, nodeNameForId } from "../api/nodeNames";
import { SystemNote } from "./MemoryUpdate";
import { ChatActivity, type Activity } from "./ChatActivity";
import { mainSession } from "../api/topicDirectory";
import { ActivityBar } from "./ActivityBar";
import { SessionChannel } from "./SessionChannel";
import { TopicPanel } from "./SessionList";
import { MessageMedia } from "./ChatAttachments";
import { StorageView } from "./Storage";
import { topicCard, topicReadOnly } from "../api/topics";
import { TopicCard } from "./TopicCard";
import { ChatHistory } from "./ChatHistory";
import { TopicStatusAction } from "./TopicStatusAction";
import { MemberSkillsDialog } from "./MemberSkillsDialog";
import { Drawer, useMediaQuery } from "./overlays";
import type { LocalTurn } from "../api/localChatTurns";
import { type AttachmentDraft } from "../api/attachmentDrafts";
import { isChatImage } from "../api/deviceFiles";
import { attachmentErrorMessage, maxMessageAttachments, maxMessageImageBytes } from "../api/attachments";
import { ChatImageApi, DraftAttachments, MessageAttachments } from "./ChatAttachments";
import { MessageResource } from "./MessageResource";
import type { ResourceCard } from "../api/messageResources";
import type { ResourceClient } from "../api/resourceRequests";
import { DraftLocalFiles, MessageLocalFiles } from "./ChatLocalFiles";
import { hasDraftContent, type DraftText, type LocalFileDraft } from "../api/chatDrafts";
import { isQuestion, replySource, replyTarget, replyText } from "../api/chatReply";
import { desktop, type ChatFileSelection } from "../desktop";
import { MemberConnectors } from "./MemberConnectors";
import type { MemberConnectorApi } from "../api/types";
export type Mutate = (action: Action, onError?: (message: string) => void) => Promise<boolean>;
const messageClocks = {
  zh: new Intl.DateTimeFormat("zh-CN", {hour: "2-digit", minute: "2-digit"}),
  en: new Intl.DateTimeFormat("en-US", {hour: "2-digit", minute: "2-digit"}),
};

function ThinkingDuration({ms,zh}:{ms?:number;zh:boolean}) {
  if(!ms || ms<3000 || !Number.isSafeInteger(ms))return null;
  return <small className="thinking-duration">{zh?"已思考 ":"Thought for "}{durationLabel(Math.floor(ms/1000),zh)}</small>;
}

function ThinkingTime({since,zh}:{since:number;zh:boolean}) {
  const [seconds,setSeconds]=useState(0);
  const label=useRef<HTMLElement>(null);
  useLayoutEffect(()=>{
    let timer:number;
    const tick=()=>{
      const elapsed=performance.now()-since;
      const whole=Math.floor(elapsed/1000);
      setSeconds(whole);
      timer=window.setTimeout(tick,Math.ceil(Math.max(3,whole+1)*1000-elapsed));
    };
    const observer=typeof IntersectionObserver!=="undefined" && new IntersectionObserver(entries=>{
      clearTimeout(timer);
      if(label.current && entries.at(-1)?.isIntersecting)tick();
    });
    if(observer)observer.observe(label.current!.parentElement!);
    else tick();
    return ()=>{clearTimeout(timer);if(observer)observer.disconnect();};
  },[since]);
  const duration=durationLabel(seconds,zh);
  return <small ref={label} className="thinking-time" aria-hidden="true">{seconds>=3 && (zh?"已思考 ":"Thinking · ")+duration}</small>;
}

function SendFailure({reason,offline,zh,retry,authorized}:{authorized:boolean;reason:LocalTurn["failed"];offline?:boolean;zh:boolean;retry:()=>void}) {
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
        : reason==="rejected" ? (zh?"消息未发送，要重发吗？":"Message not sent. Resend?")
        : reason==="offline" ? (zh?"发送时网络未连接，要重发吗？":"You were offline. Resend this message?")
        : reason==="hostOffline" ? (zh?"派派所在的设备已离线，请在设备上线后重发。":"This Pai’s device is offline. Resend when it’s online.")
        : (zh?"未能确认消息是否送达，要重发吗？":"Delivery couldn’t be confirmed. Resend this message?")}</p>
      <div className="actions justify-end">
        <button type="button" className="secondary ghost" onClick={()=>setConfirming(false)}>{zh?"取消":"Cancel"}</button>
        <button type="button" className="primary" disabled={!authorized} onClick={()=>{setConfirming(false);retry();}}>{zh?"重新发送":"Resend"}</button>
      </div>
    </DialogSurface>}
  </>;
}

function MessageTimestamp({value, lang, text, sending, reply, question}: {value?: string; question?: boolean; sending?: boolean; lang: "zh" | "en"; text?: string; reply?:()=>void}) {
  const copy = useCopyText(lang);
  const label = lang === "zh" ? "复制" : "Copy";
  const replyLabel = lang === "zh" ? "回复" : "Reply";
  const date = value && /^\d{4}-\d{2}-\d{2}T/.test(value) ? new Date(value) : null;
  const time = date && Number.isFinite(date.getTime()) ? messageClocks[lang].format(date) : null;
  if (!time && !text && !reply) return null;
  const pending = sending ? (lang === "zh" ? "发送中" : "Sending") : undefined;
  return <div className="message-time">
    {text && <button type="button" className="message-copy" aria-label={label} onClick={() => copy(text)}>
      <Copy size={11} aria-hidden/>
    </button>}
    {reply && <button type="button" className="message-reply" aria-label={replyLabel} onClick={reply}>
      {question ? <span className="reply-status pending">{replyLabel}</span>
        : <Reply size={16} strokeWidth={1.7} viewBox="0 0.5 24 24" aria-hidden/>}
    </button>}
    {time && <time dateTime={value} title={pending}>
      {pending && <span className="sr-only" role="status">{pending}</span>}
      {time}
    </time>}
  </div>;
}

function fullTextError(error:unknown,zh:boolean){
  return error instanceof RemoteRequestError && error.code==="NODE_OFFLINE"
    ?zh?"派派所在电脑当前离线，连上后可查看完整内容":"This Pai’s computer is offline. Reconnect to read the full message."
    :zh?"暂时无法读取全文，请稍后重试。":"Cannot load the full message. Try again later.";
}

function MessageBody({content,lang,cache,total,load,assistant}:{
  content:string;lang:"zh"|"en";cache:ReturnType<typeof chatMarkdownCache>;
  total?:number; load:()=>Promise<string>;assistant:boolean;
}) {
  const preview=useRef<HTMLDivElement>(null);
  const [tall,setFolded]=useState(false);
  const folded=!!total||tall;
  const [reader,setReader]=useState("");
  const openTask=useContext(TaskLinks);
  const [busy,setBusy]=useState(false);
  const {show}=useToast();
  const copy=useCopyText(lang);
  const zh=lang==="zh";
  useLayoutEffect(()=>{
    if(total)return;
    // Measure the uncapped document, so resizing a folded bubble can also un-fold it.
    const body=preview.current!.firstElementChild!;
    const measure=()=>setFolded(body.getBoundingClientRect().height>8*parseFloat(getComputedStyle(body).lineHeight)+0.5);
    measure();
    if(typeof ResizeObserver==="undefined")return;
    const observer=new ResizeObserver(measure);
    observer.observe(body);
    return ()=>observer.disconnect();
  },[content,total]);
  const count=useMemo(()=>total??(folded ? Array.from(content).length : 0),[content,folded,total]);
  async function open(){
    if(!total)return setReader(content);
    setBusy(true);
    try {setReader(await load());}
    catch(error){
      show(fullTextError(error,zh));
    } finally {setBusy(false);}
  }
  return <>
    <div className="message-preview" ref={preview} inert={folded}>
      <Markdown preserveLines={!assistant} reply={assistant} {...{content,lang,cache}}/>
    </div>
    {folded && <button type="button" className="read-message" aria-haspopup="dialog" disabled={busy} onClick={open}>
      {zh ? `查看全文（${total?"共 ":""}${count} 字）` : `Read more (${count} characters)`}
    </button>}
    {reader && <Modal className="message-reader" title={zh?"消息全文":"Full message"} close={()=>setReader("")}
      closeLabel={zh?"关闭":"Close"} back={<IconButton label={zh?"复制全文":"Copy full text"} onClick={()=>copy(reader)}><Copy size={17}/></IconButton>}>
      <TaskLinks.Provider value={openTask && (code=>{setReader("");openTask(code);})}>
        <Markdown preserveLines reply readOnly content={reader} lang={lang} cache={cache}/>
      </TaskLinks.Provider>
    </Modal>}
  </>;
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
  const folderHost=useHostValue(()=>api.hosts?.deviceDisplay?.nodes.find(n=>n.node_id===node && n.online && n.capabilities.worker && ["desktop","server"].includes(n.device_type)));
  useEffect(()=>setPath(""),[node]);
  useEffect(()=>{setSelected(route.status==="ready"&&route.node_id?[route.node_id]:[]);setPath("");},[route.status,route.node_id]);
  const t=(zh:string,en:string)=>lang==="en"?en:zh;
  const run=async(action:()=>Promise<boolean>)=>{setBusy(true);try{await action();}finally{setBusy(false);}};
  return <div className="question-card">
    {route.status!=="ready"&&options.length>0&&<QuestionOptions field={{id:"execution_node",label:t("选择设备","Choose a device"),mode:"single",options:options.map(n=>({id:n.id,label:nodeNameForId(nodes,n.id,n.name,lang),online:n.online,recommended:n.recommended})),custom_input:false}} selected={selected} setSelected={value=>{setSelected(value);setPath("");}} custom={custom} setCustom={setCustom} disabled={disabled||busy} lang={lang}/>}
    {folderHost&&<Field label={t("起始目录（可选）","Starting directory (optional)")}><textarea className="starting-directory" rows={1} value={path} onChange={e=>setPath(e.target.value.replace(/[\r\n]/g,""))} disabled={disabled||busy}/></Field>}
    <div className="actions">
      {(node||route.node_id)&&<button className="secondary" onClick={()=>openNode(node||route.node_id!)}>{t("查看设备","View device")}</button>}
      {!disabled&&<button className="secondary ghost" disabled={busy} onClick={()=>void run(cancel)}>{t("取消","Cancel")}</button>}
      <button className="primary" disabled={disabled||busy||!node} onClick={()=>void run(()=>folderHost && !api.hosts?.confirmed?.nodes.includes(folderHost) ? Promise.resolve(false) : submit(node,folderHost && path || undefined))}>{disabled?t("已处理","Handled"):route.status!=="ready"&&!selected[0]&&route.node_id?t("重新检查并提交","Recheck and submit"):t("确认提交任务","Confirm task")}</button>
    </div>
  </div>;
}
function watchNetwork(change: () => void) {
  window.addEventListener("offline", change);
  window.addEventListener("online", change);
  return () => {
    window.removeEventListener("offline", change);
    window.removeEventListener("online", change);
  };
}

export function BotPanel({lang="zh",phone=false,wide=!phone,bot,state,mutate,close,showClose=false,requestDeleteMember,connectorApi,connectorSyncVersion=0,openConnectorSession}: {
  phone?:boolean;wide?:boolean;bot:Bot;state:Workspace;mutate:Mutate;close:()=>void;showClose?:boolean;lang?:"zh"|"en";requestDeleteMember:(bot:Bot)=>void;
  connectorApi?: MemberConnectorApi; connectorSyncVersion?: number; openConnectorSession?: (id: string) => Promise<boolean>;
}) {
  const zh=lang==="zh",[avatarOpen,setAvatarOpen]=useState(false),[skillsOpen,setSkillsOpen]=useState(false);
  const [menuOpen,setMenuOpen]=useState(false), menuAnchor=useRef<HTMLButtonElement>(null);
  const [storage,setStorage]=useState(false);
  const offline = useSyncExternalStore(watchNetwork, () => navigator.onLine === false, () => false);
  const unavailable = bot.deleting_at ? (zh?"删除中…":"Deleting…") : state.offline || offline ? (zh?"离线":"Offline") : state.loading ? (zh?"加载中…":"Loading…") : "";
  const locked=wide ? !!unavailable : !!(bot.deleting_at || state.offline);
  const mounted = state.skills.filter(s=>s.builtin!==true&&bot.skill_ids.includes(s.skill_id));
  const skillList=useInfoList(mounted,6,wide,zh);
  const initialValue=useRef("");
  const [editing,setEditing]=useState<"name"|"summary">(),[value,setValue]=useState(""),[editError,setEditError]=useState(""),[saving,setSaving]=useState(false);
  const {show} = useToast();
  const saveFailed = (field: "avatar" | "skills" | "profile") => show(field === "avatar"
    ? (zh ? "头像保存失败，请重试。" : "Could not save the avatar. Try again.")
    : field === "skills" ? (zh ? "派派技能保存失败，请重试。" : "Could not save Pai skills. Try again.")
    : (zh ? "派派资料保存失败，请重试。" : "Could not save Pai details. Try again."), {tone:"error"});
  const active=useRef(true),saveQueue=useRef(Promise.resolve(true));
  useEffect(()=>{if(locked)setMenuOpen(false);},[locked]);
  useLayoutEffect(()=>{active.current=true;return ()=>{active.current=false;};},[]);
  function saveBot(patch:Extract<Action,{type:"bot.save"}>["patch"]):Promise<boolean> {
    if(locked)return Promise.resolve(false);
    const field="avatar" in patch?"avatar":"skills";
    saveQueue.current=saveQueue.current.then(async()=>{
      if(!active.current)return false;
      const ok=await mutate({type:"bot.save",bot_id:bot.bot_id,patch}, () => {});
      if(!active.current)return false;
      if(ok && "add" in patch && patch.add.length)skillList.expand();
      if(ok) show(field === "avatar" ? (zh ? "派派头像已更新" : "Pai avatar updated") : (zh ? "派派技能已更新" : "Pai skills updated"), {tone:"success"});
      else saveFailed(field);
      return ok;
    }).catch(()=>{if(active.current)saveFailed(field);return false;});
    return saveQueue.current;
  }
  function edit(field:"name"|"summary") {
    if(menuOpen)menuAnchor.current?.focus({preventScroll: true});
    initialValue.current=field==="name"?memberDisplayName(bot,lang):bot.summary||"";
    setMenuOpen(false);setEditing(field);setValue(initialValue.current);setEditError("");
  }
  async function saveProfile(event:React.FormEvent) {
    event.preventDefault();
    if(!editing||saving||locked)return;
    const next=editing==="name"?value.trim():value;
    if(editing==="name"&&(!next||next.length>60)){setEditError(zh?"名称不能为空，最多 60 字。":"Enter a name of up to 60 characters.");return;}
    if(editing==="summary"&&next.length>120){setEditError(zh?"简介最多 120 字。":"Summary must be at most 120 characters.");return;}
    if(next===initialValue.current||next===(editing==="name"?memberDisplayName(bot,lang):bot.summary||"")){setEditing(undefined);return;}
    setSaving(true);setEditError("");
    try {
      const ok=await mutate({type:"bot.profile",bot_id:bot.bot_id,patch:editing==="name"?{name:next}:{summary:next}}, () => {});
      if(!active.current)return;
      if(ok) {
        show(editing==="name" ? (zh ? "派派名称已更新" : "Pai name updated") : (zh ? "派派简介已更新" : "Pai summary updated"), {tone:"success"});
        setEditing(undefined);
      } else saveFailed("profile");
    } finally {setSaving(false);}
  }
  const choice = <HostProfile key={"profile-"+bot.bot_id} id={bot.bot_id} lang={lang} modelFirst={wide}/>;
  const name=memberDisplayName(bot,lang);
  const avatarLabel=zh?"更换头像":"Change avatar", nameLabel=zh?"修改名称":"Rename";
  const addSkill=zh?"添加技能":"Add skills";
  const skills = <Section title={zh?"技能":"Skills"} action={<>{skillList.count}
    {!mounted.length && unavailable ? <span className="muted">{unavailable}</span> :
      <button type="button" className="icon-button member-skill-add" aria-label={addSkill} title={addSkill}
        disabled={locked} onClick={()=>setSkillsOpen(true)}><InfoNew wide={wide} zh={zh}/></button>}
  </>}>
    {skillList.rows.map(s=>{
      const remove=(zh?"移除技能 ":"Remove skill ")+s.name;
      return <div className="compact-row" key={s.skill_id}>
        {wide && <Sparkles size={15} aria-hidden/>}
        <span title={s.name}>{s.name}</span>
        <button type="button" className="icon-button member-remove" aria-label={remove} title={remove}
          disabled={locked} onClick={()=>void saveBot({add:[],remove:[s.skill_id]})}><X size={15}/></button>
      </div>;
    })}
    {skillList.toggle}
  </Section>;
  const connectors = connectorApi && openConnectorSession && <MemberConnectors wide={wide} phone={phone} key={bot.bot_id} botId={bot.bot_id} snapshot={bot.connectors} api={connectorApi} lang={lang}
        syncVersion={connectorSyncVersion} unavailable={unavailable} openSession={openConnectorSession}/>;
  return <aside className={phone?"bot-panel phone-pai":wide?"bot-panel pai-info":"bot-panel"} aria-label={zh?"派派详情":"Pai Details"}>
    {storage && <StorageView botId={bot.bot_id} origin={zh?"派派信息":"Pai info"} close={()=>{
      setStorage(false); requestAnimationFrame(()=>menuAnchor.current?.focus({preventScroll:true}));
    }}/>}
    {!storage && phone&&<header><strong>{zh?"派派详情":"Pai Details"}</strong>
      <IconButton className="panel-close" label={zh?"返回":"Back"} onClick={close}><ChevronLeft size={21}/></IconButton>
    </header>}
    <div className="panel-scroll" style={storage?{display:"none"}:undefined}>
      <div className="member-profile">
          {wide && <button type="button" className="member-avatar-button" aria-label={avatarLabel} title={avatarLabel}
            disabled={locked} onClick={()=>setAvatarOpen(true)}>
            <Avatar bot={bot} variant="circle" size={46}/><Camera size={18} aria-hidden/>
          </button>}
          <div className="member-profile-heading">
            {wide ? <button type="button" className="info-edit" aria-label={nameLabel} aria-description={name} title={name}
              disabled={locked} onClick={()=>edit("name")}><strong>{name}</strong><Pencil size={13} aria-hidden/></button>
              : <strong title={name}>{name}</strong>}
            <PaiStatus info bot={bot} lang={lang}/>
            {bot.deleting_at?<small>{zh?"删除中…":"Deleting…"}</small>:<button type="button" className="icon-button" ref={menuAnchor} disabled={locked} aria-label={zh?"派派更多操作":"More Pai actions"} aria-expanded={menuOpen} aria-haspopup="menu" onClick={()=>setMenuOpen(!menuOpen)}><MoreHorizontal size={18}/></button>}
            {!desktop&&!phone&&!showClose&&<PanelToggle lang={lang} side="right" open toggle={close}/>}
            {showClose&&!phone&&<IconButton className="panel-close" label={zh?"折叠派派详情":"Close Pai Details"} onClick={close}><X size={18} strokeWidth={1.5}/></IconButton>}
          </div>
          {wide ? <InfoSummary text={bot.summary} zh={zh} disabled={locked} edit={()=>edit("summary")}/>
            : bot.summary && <p>{bot.summary}</p>}
          {menuOpen&&!locked&&<Popover className="agent-menu" label={zh?"派派更多操作":"More Pai actions"} anchor={menuAnchor} placement="below" close={()=>setMenuOpen(false)}>
            <button onClick={()=>edit("name")}>{nameLabel}</button>
            <button aria-label={avatarLabel} onClick={()=>{setMenuOpen(false);setAvatarOpen(true);}}>{avatarLabel}</button>
            <button onClick={()=>edit("summary")}>{zh?"编辑简介":"Edit summary"}</button>
            <div className="node-menu-divider"/>
            <button onClick={()=>{setMenuOpen(false);setStorage(true);}}>{desktop?(zh?"管理聊天记录与文件":"Manage chats and files"):(zh?"管理聊天记录":"Manage chat history")}</button>
            <button className="danger" onClick={()=>{setMenuOpen(false);requestDeleteMember(bot);}}>{zh?"删除":"Delete"} </button>
          </Popover>}
      </div>
      {editing&&<Modal title={editing==="name"?(zh?"修改名称":"Rename"):(zh?"编辑简介":"Edit summary")} close={()=>setEditing(undefined)} closeLabel={zh?"关闭":"Close"} dismissible={!saving} onSubmit={saveProfile} footer={<div className="actions"><button type="button" className="secondary ghost" disabled={saving} onClick={()=>setEditing(undefined)}>{zh?"取消":"Cancel"}</button><button className="primary" disabled={saving||locked} type="submit">{zh?"保存":"Save"}</button></div>}>
        {editing==="name"?<input autoFocus aria-label={zh?"名称":"Name"} aria-invalid={Boolean(editError)} value={value} maxLength={60} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/>:<><textarea autoFocus aria-label={zh?"简介":"Summary"} aria-invalid={Boolean(editError)} rows={4} maxLength={120} value={value} disabled={saving} onChange={e=>{setValue(e.target.value);setEditError("");}}/><small className="member-summary-count">{value.length}/120</small></>}
        {editError&&<p className="member-save-error" role="alert">{editError}</p>}
      </Modal>}
      {avatarOpen && !bot.deleting_at && !state.offline && <PaiAvatarDialog lang={lang} ella={bot.kind==="secretary"}
        value={paiPortrait(bot).editor} close={()=>setAvatarOpen(false)} save={avatar=>saveBot({avatar})}/>}
      {phone ? <div className="pai-config">
        {choice}
        <div className="pai-setting"><Sparkles size={20}/>{skills}</div>
        {connectors}
      </div> : <>{choice}{skills}{connectors}</>}
      {skillsOpen&&<MemberSkillsDialog bot={bot} skills={state.skills} lang={lang} close={()=>setSkillsOpen(false)} save={saveBot}/>}
    </div>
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

function nearTail(view:HTMLElement) {
  return view.scrollHeight - view.scrollTop - view.clientHeight < 96;
}

type VisibleReply = {text:string; pending?:Promise<string>; final?:boolean; retry?:boolean};
function readyReply(m:Message,reply?:VisibleReply){
  return reply && (reply.final || reply.text.startsWith(m.content) && Array.from(reply.text).length===m.full_text_length);
}

function StreamMarkdown({body,ended,lang,visible,turn}:{visible:Map<string,VisibleReply>;turn:string;lang:"zh"|"en";body:ReturnType<LiveChatStore["body"]>;ended:boolean}) {
  const content=useSyncExternalStore(body.subscribe,body.read);
  useLayoutEffect(()=>{ if(content)visible.set(turn,{text:content}); },[content,visible,turn]);
  return <Markdown reply lang={lang} content={content} streaming={!ended}/>;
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
  composerFocus,
  finishComposerFocus,
  sessions,
  selectSession,
  retryMain,
  mutate,
  cancelWorker,
  cancelCollaboration,
  send,
  outbox, retryLocal,
  chatOperation,
  attachmentApi, openPai,
  resources,
  updateResource,
  connectorApi,
  connectorSyncVersion,
  openConnectorSession,
  attachmentDrafts,
  uploadFiles,
  removeAttachment,
  attachmentError,
  openList,
  openRunning, openActivity, taskRevision,
  openPeer,
  messageJump,
  jumpToMessage,
  loadHistory,
  readingEarlier,
  streamStore,
  finishMessageJump,
  openNode,
  panel,
  panelLayout,
  requestDeleteMember,
  readingPositions,
  setPanel,
  stream,
}: {
  lang?: "zh" | "en";
  notificationsReady?: boolean;
  state: Workspace;
  bot: Bot;
  session?: Session;
  composerFocus?: {targetSessionID: string; requestSeq: number};
  finishComposerFocus?: (request: {targetSessionID: string; requestSeq: number}) => void;
  composerDraft?: DraftText & {setText:(text:string)=>void;temporary?:boolean;submitting?:boolean;
    reply?:ReplyTarget;setReply?:(target?:ReplyTarget)=>void};
  localFileDraft?: LocalFileDraft;
  sessions: Session[];
  selectSession: (id: string) => void;
  retryMain?: () => void;
  mutate: Mutate;
  cancelWorker: (activities: string[]) => Promise<boolean>;
  cancelCollaboration: (id: string) => Promise<boolean>;
  send: (
    content: string,
    agent: string,
    dispatch?: boolean,
    attachments?: Attachment[],
    delivery?: "queue" | "interrupt" | "enqueue",
    localFiles?: LocalFileRef[],
  ) => Promise<boolean>;
  outbox: LocalTurn[];
  retryLocal: (turn:LocalTurn)=>void;
  chatOperation: (action: Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) => Promise<boolean>;
  openPai?: (bot:Bot)=>void;
  attachmentApi: Pick<SkiffApi,"messageFullText"|"paiPreview"|"canvas"|"attachmentContent"|"taskReport"|"taskCards"> & Partial<Pick<SkiffApi,"listWorkspaceTasks">>;
  resources?: ResourceClient;
  updateResource?: (card: ResourceCard) => void;
  connectorApi?: MemberConnectorApi;
  connectorSyncVersion?: number;
  openConnectorSession?: (id: string) => Promise<boolean>;
  attachmentDrafts: AttachmentDraft[];
  uploadFiles: (files: File[]) => Promise<void>;
  removeAttachment: (draft: AttachmentDraft) => void;
  attachmentError: (message:string)=>void;
  openList: () => void;
  openRunning?: (id:string,taskId?:string)=>void;
  openActivity?: (task:Workspace["tasks"][number],activityId?:string)=>void;
  taskRevision?: number;
  openPeer?: (bot:string,session:string,message:string)=>void;
  messageJump?: {sessionId: string; messageId: string};
  jumpToMessage?: (id:string)=>void;
  loadHistory?: (history:NonNullable<import("../api/models").WorkspaceSyncOptions["history"]>)=>Promise<void>;
  readingEarlier?: (id?:string)=>void;
  finishMessageJump?: (jump: {sessionId:string; messageId:string}) => void;
  openNode: (id: string) => void;
  panel: boolean;
  panelLayout: "inline" | "drawer";
  requestDeleteMember: (bot: Bot) => void;
  readingPositions?: import("../api/topicDirectory").ReadingPositions;
  setPanel: (v: boolean) => void;
  streamStore?: LiveChatStore;
  stream?: { session_id: string; turn_id: string; ended?: boolean; showedBody?: boolean; thinkingSince?: number; thinkingMs?: number; reply: string };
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
  const imageApi=useMemo(()=>({owner:state.account?.user_id??"",api:attachmentApi}),[state.account?.user_id,attachmentApi]);
  const markdownCache = useMemo(chatMarkdownCache, [state.account?.user_id]);
  const collaborationById = new Map(state.collaborations?.map(c => [c.id, c]));
  const bridge=window.skiffDesktop;
  const desktop=Boolean(bridge?.isDesktop);
  const activeWorkers = state.workers.filter(w=>session && w.session_id===session.session_id && w.bot_id===bot.bot_id && isActiveWorker(w.status));
  const activeCollaborations = session ? activeOutgoingCollaborations(session.session_id, state.collaborations) : [];
  const zh = lang === "zh";
  const tasks = state.tasks;
  const linkedTask = (id: string, taskId?: string | null) =>
    tasks.find(task => taskId ? task.id === taskId : task.activities.some(activity => activity.id === id));
  const activityTarget = (id?:string,taskId?:string):ActivityTarget|undefined => {
    if (!openActivity || !id?.trim() || state.offline) return;
    return {id,tasks,taskId,open:openActivity,load:attachmentApi.listWorkspaceTasks,revision:taskRevision};
  };
  const running =
    stream?.session_id === session?.session_id ? stream : undefined;
  const turn = running?.ended ? undefined : running?.turn_id;
  const hasBody = running?.reply.trim();
  const working = turn && session && !awaitingDecision(session, turn);
  // Only this turn's live handoff replaces its dots. An older job may still
  // be running while a follow-up waits for its own first token.
  const waiting = working && !hasBody && !(activeWorkers.length && session.messages.some(m =>
    m.activity_turn_id === turn && activeWorkers.some(w => w.worker_id === deviceRequestId(m))));
  const paiOffline=usePaiPresence(bot)==="offline";
  const activeTurn = waiting || hasBody ? running?.turn_id : undefined;
  const liveRow = useMemo<Message | undefined>(() => {
    if (!activeTurn) return;
    const parent = session?.messages.find(m=>m.role==="user" && m.turn_id===activeTurn);
    return {message_id:"live:"+activeTurn,role:"assistant",turn_id:activeTurn,reply_to_message_id:parent?.message_id,content:"",created_at:""};
  }, [session?.messages, activeTurn]);
  const {rows,queued,pending,answers,noteCount} = useMemo(() => {
    const history = chatMessages(session?.messages ?? [],liveRow);
    const queued = history.filter(m => m.role === "user" && m.status === "queued" && !m.awaiting_claim);
    // A legacy keyed head has no admission flag. Stream state cannot reclassify it.
    if (queued[0]?.awaiting_claim == null && queued[0]?.client_message_id && !queued[0].source) queued.shift();
    const waitingRows = new Set(queued);
    const rows = history.filter(m => !waitingRows.has(m) && !m.tool_steps?.length);
    const pending = history.filter(m=>isQuestion(m) && !m.card_status);
    const answers = new Map(rows.flatMap(m=>m.role==="user" && m.quote?.role==="assistant" && m.quote.content
      ? [[m.quote.message_id,m.message_id] as const] : []));
    return {rows,queued,pending,answers,noteCount:rows.filter(isSystemNote).length};
  },[session?.messages,liveRow]);
  const timeline = outbox.length ? [...rows] : rows;
  const localRows = new Map<string,LocalTurn>();
  for(const turn of outbox) {
    if (!turn.failed && turn.delivery === "enqueue") continue;
    const matched=turn.canvas && rows.find(m=>m.role==="user" && m.client_message_id===turn.clientMessageId);
    if (matched) { localRows.set(matched.message_id,turn); continue; }
    const message_id="local:"+turn.clientMessageId;
    localRows.set(message_id,turn);
    const source=turn.reply && replySource(session,turn.reply);
    timeline.push({message_id,client_message_id:turn.clientMessageId,role:"user",content:turn.content,
      quote:turn.reply && {message_id:turn.reply.id,role:source && (source.role==="user"?"user":"assistant"),content:source && replyText(source)},
      attachments:turn.attachments,local_files:turn.local_files,created_at:turn.startedAt});
  }
  const hasTranscript = Boolean(outbox.length || rows.length || queued.length || running);
  const tail = timeline.at(-1);
  const lastLocal = localRows.get(tail?.message_id ?? "");
  const activityTurn = running ? turn : session?.active_turn_id;
  const progress = activityTurn && tail?.activity_turn_id===activityTurn ? tail.content : undefined;
  const prepend=useRef<{id:string;before:string;height:number;top:number} | null>(null);
  const pinned=useRef(true),lastScrollSession=useRef<string|undefined>(undefined);
  const positions=useMemo(()=>readingPositions ?? new Map(),[readingPositions,state.account?.user_id]);
  useLayoutEffect(() => {
    const id=session?.session_id;
    if(lastScrollSession.current!==id){
      lastScrollSession.current=id;
      prepend.current=null;
      const position=id ? positions.get(id) : undefined;
      pinned.current=!position;
      readingEarlier?.(position?id:undefined);
      if(position && scroll.current){
        const view=scroll.current;
        const row=position.row && document.getElementById(position.row);
        view.scrollTop=row && view.contains(row) ? view.scrollTop + row.getBoundingClientRect().top
          - readingTop(view) - (position.offset ?? 0) : position.top;
      }
    }
    const anchor=prepend.current, view=scroll.current;
    if(view && anchor && anchor.id===session?.session_id && anchor.before!==session.next_before_cursor){
      if(!pinned.current)view.scrollTop=anchor.top + view.scrollHeight-anchor.height;
      prepend.current=null;
    }
    if(pinned.current)scroll.current?.scrollTo({top:scroll.current.scrollHeight,behavior:"instant"});
  }, [session?.session_id,session?.next_before_cursor,timeline.length-noteCount,running?.reply,progress,lastLocal?.clientMessageId,lastLocal?.failed]);
  // Keep the tail visible as the keyboard, a wrapped draft or a side panel
  // changes the space for messages. Respect a reader browsing older turns.
  useEffect(() => {
    const view = scroll.current;
    if (!view) return;
    let height = view.clientHeight, width = view.clientWidth;
    let reading: {row:Element; offset:number} | undefined;
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => {
      height = view.clientHeight;
      width = view.clientWidth;
      if (!width || !height) return;
      if (pinned.current) view.scrollTop = view.scrollHeight;
      else if (reading?.row.isConnected) {
        view.scrollTop += reading.row.getBoundingClientRect().top - readingTop(view) - reading.offset;
      }
    });
    const onScroll = () => {
      // A queued scroll event can arrive after layout but before the observer.
      if (resize && (!width || !height || height !== view.clientHeight || width !== view.clientWidth)) return;
      pinned.current = nearTail(view);
      const id=lastScrollSession.current;
      if(!id)return;
      readingEarlier?.(pinned.current?undefined:id);
      if(pinned.current){positions.delete(id);return;}
      // Find the first visible turn without walking the entire transcript.
      const rows = view.firstElementChild!.children, top = readingTop(view);
      let lo = 0, hi = rows.length;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1;
        if (rows[mid].getBoundingClientRect().bottom <= top) lo = mid + 1;
        else hi = mid;
      }
      const page=rows[lo];
      const row=page?.classList.contains("chat-page") ? Array.from(page.children).find(el=>el.getBoundingClientRect().bottom>top) : page;
      reading = row ? {row, offset:row.getBoundingClientRect().top - top} : undefined;
      positions.set(id,{top:view.scrollTop,row:row?.id,offset:reading?.offset});
    };
    resize?.observe(view);
    // Follow growth after layout, only when the transcript actually resizes.
    resize?.observe(view.firstElementChild!);
    view.addEventListener("scroll", onScroll);
    return () => {
      resize?.disconnect();
      view.removeEventListener("scroll", onScroll);
    };
  }, [positions,readingEarlier]);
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
  }, [Boolean(session),session?.topic_status]);
  const jumpRow = messageJump && session?.session_id === messageJump.sessionId
    ? session.messages.find(m => m.message_id === messageJump.messageId) : undefined;
  useEffect(() => {
    if (!messageJump || !jumpRow) return;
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
  }, [messageJump, jumpRow?.message_id]);
  const generating=Boolean(session?.active_turn_id);
  const archived=session?.topic_status==="archived";
  const readOnly=topicReadOnly(session);
  const disabled=Boolean(sending || generating || readOnly);
  useLayoutEffect(()=>()=>composerDraft?.composition?.(false),[session?.session_id,state.account?.user_id]);
  const composerDisabled=Boolean(readOnly||state.offline||composerDraft?.submitting);
  const disconnected=useSyncExternalStore(watchNetwork,()=>navigator.onLine===false,()=>false);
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
  const devices=new Map<string,Worker[]>();
  for (const worker of activeWorkers) {
    const id=worker.node_id;
    if (!id) continue;
    const group=devices.get(id);
    if(group) group.push(worker);
    else devices.set(id,[worker]);
  }
  for(const [id,group] of devices) {
    const node=state.nodes.find(n=>n.node_id===id);
    const name=node?nodeDisplayName(node,lang):zh?"设备":"Device";
    const duplicate=state.nodes.some(n=>n.node_id!==id && devices.has(n.node_id) && nodeDisplayName(n,lang)===name);
    const running=group.filter(w=>w.status==="running");
    const start=Math.min(...running.map(w=>Date.parse(w.started_at||"")).filter(Number.isFinite));
    const first=group[0];
    const task=linkedTask(first.worker_id,first.task_id);
    const linked=task || session?.messages.some(m=>m.task_card?.id===first.worker_id);
    const stopIds=group.map(w=>w.stop_id||w.worker_id);
    // A changed group must not inherit a previous stop confirmation.
    activities.push({kind:"device",id:JSON.stringify([id,...stopIds]),
      name:duplicate?name+" · "+id.slice(-6):name,
      status:running.length?"running":"queued", started:Number.isFinite(start)?start:undefined,
      open:group.length===1 && linked ? ()=>openRunning?.(first.worker_id,task?.id) : undefined,
      stop:()=>cancelWorker(stopIds)});
  }
  for (const order of activeCollaborations) {
    if (order.from_bot_id!==bot.bot_id) continue;
    const peer = state.bots.find(b => b.bot_id === order.to_bot_id);
    activities.push({kind:"collaboration", id:order.id, status:order.status, peer,
      name:peer ? memberDisplayName(peer, lang) : zh ? "派派" : "Pai", title:order.title,
      open:() => openRunning?.(order.id), stop:() => cancelCollaboration(order.id)});
  }
  const main = mainSession(sessions,bot.bot_id);
  const hasActivity = Boolean(pending.length || queued.length);
  const singleDetail = !desktop && mobile && panel;
  const returnFocus = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    if (singleDetail) {
      if (document.activeElement === composerInput.current) returnFocus.current = session?.session_id;
    } else {
      if (returnFocus.current && returnFocus.current === session?.session_id) composerInput.current?.focus({preventScroll:true});
      returnFocus.current = undefined;
    }
  }, [singleDetail, session?.session_id]);
  const appleKeys=composerPlatform(navigator);
  const queueKey=appleKeys?"⌥⏎":"Ctrl+Enter";
  const breakKey=appleKeys?"⇧⏎":"Shift+Enter";
  const localNode=desktop?state.nodes.find(node=>node.local):undefined;
  const sameHost=localNode && localNode.node_id===bot.host_node_id && localNode.owned ? localNode : undefined;
  const localFiles=localFileDraft?.files??[];
  const selecting=Boolean(uploadingSelections[session?.session_id||""]);
  const hasDraft=hasDraftContent(composerDraft?.read() ?? "",attachmentDrafts,localFiles);
  const reply=composerDraft?.reply;
  const original=reply && replySource(session,reply);
  const answering=reply?.kind==="question";
  const replying=outbox.some(t=>!t.failed);
  const available=useHostValue(()=>canSubmitChat(api.hosts?.deviceDisplay,bot.bot_id));
  const canSend=available&&!composerDisabled&&!session?.closed_at&&!session?.deleting_at&&!bot.deleting_at&&!replying&&!(composerDraft?.temporary&&outbox.length)&&!selecting&&!attachmentDrafts.some(d=>!d.attachment||d.removing||d.attachment.deleting)&&hasDraft;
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
      <Reply size={14} aria-hidden/><span>{q.content}</span>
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
  async function addNativeFiles(select:()=>Promise<ChatFileSelection>) {
    if(!sameHost?.online){attachmentError(zh?"派派所在电脑已离线，无法发送附件。":"This Pai’s computer is offline. Cannot send attachments.");return;}
    await runSelection(async()=>{
      try {
        const result=await select();
        if(result.local_files.some(file=>file.node_id && file.node_id!==sameHost.node_id))throw Error();
        const overflow=localFileDraft?.add(result.local_files.map(file=>({...file,node_id:sameHost.node_id,device_name:nodeDisplayName(sameHost,lang)})));
        if(overflow===undefined)return; // The session or account changed during the native selection.
        if(overflow)attachmentError(lang==="zh"?"每条消息最多添加 10 个本机文件或文件夹。":"Add up to 10 local files or folders per message.");
        else if(result.skipped)attachmentError(lang==="zh"?"部分文件或文件夹未能添加。":"Some files or folders couldn’t be added.");
      } catch {attachmentError(lang==="zh"?"无法添加所选文件。":"Couldn’t add the selected files.");}
    });
  }
  function pickFiles() {
    if(!sameHost){fileInput.current?.click();return;}
    if(bridge?.pickChatFiles)void addNativeFiles(bridge.pickChatFiles);
  }
  function attachFiles(files:File[]) {
    if(!sameHost){void addFiles(files);return;}
    if(bridge?.inspectLocalPaths)void addNativeFiles(()=>bridge.inspectLocalPaths!(files));
  }
  async function submit(delivery:"queue"|"interrupt"|"enqueue"=turn ? "interrupt" : "queue") {
    if (!canSend) return;
    composerTyping(false);
    const content = composerDraft?.read().trim() ?? "";
    const attachments=attachmentDrafts.flatMap(d=>d.attachment?[d.attachment]:[]);
    if(!content && !attachmentDrafts.length && !localFiles.length)return;
    if(answering && (attachmentDrafts.length || localFiles.length)){
      showToast(zh?"回复问题只能发送文字，请移除附件或取消引用。":"Questions take text only. Remove attachments or cancel the quote.",{tone:"error"});
      return;
    }
    if(answering)delivery="queue";
    if(attachments.filter(a=>a.kind==="image").reduce((bytes,a)=>bytes+a.size_bytes,0)>maxMessageImageBytes) {
      attachmentError(attachmentErrorMessage("CHAT_IMAGE_SIZE_EXCEEDED",lang)!);return;
    }
    const settleFiles=localFileDraft?.take();
    let ok=false;
    try {ok=localFiles.length
      ? await send(content, "", false, attachments, delivery, localFiles)
      : await send(content, "", false, attachments, delivery);}
    finally {settleFiles?.(ok);}
  }
  const visible=useMemo(()=>new Map<string,VisibleReply>(),[state.account?.user_id,session?.session_id,session?.history_cleared_through]);
  const [replyRevision,refreshReply]=useState(0);
  useEffect(()=>{
    if(!session||!visible.size)return;
    let current=true;
    for(const m of session.messages){
      const turn=m.turn_id;
      if(!turn||!m.full_text_length||m.role!=="assistant")continue;
      const shown=visible.get(turn);
      if(!shown||shown.retry||readyReply(m,shown))continue;
      // Keep the live bubble in place until the authoritative tail and any
      // appended reports arrive. An old page may not populate a new one.
      shown.pending??=attachmentApi.messageFullText!(session,m.message_id);
      void shown.pending.then(full=>{
        if(!current)return;
        visible.set(turn,{text:full,final:true});
        refreshReply(n=>n+1);
      },error=>{
        if(!current)return;
        if(error instanceof RemoteRequestError && [403,404,410].includes(error.status))visible.delete(turn);
        else visible.set(turn,{text:shown.text,retry:true});
        refreshReply(n=>n+1);
        showToast(fullTextError(error,zh));
      });
    }
    return ()=>{current=false;};
  },[session,visible,replyRevision]);
  const liveBody=useMemo(()=>activeTurn&&session ? streamStore?.body(session.session_id,activeTurn) : undefined,
    [streamStore,session?.session_id,activeTurn]);
  const author=memberDisplayName(bot,lang);
  const liveBubble=running&&activeTurn&&(
      <div className="assistant-message" role="group" aria-label={author} data-live-stream="true">
        <div className="message-content">
          {!waiting && <ThinkingDuration ms={running.thinkingMs} zh={zh}/>}
          {waiting ? <div className="stream-thinking" role="status" aria-label={zh?"正在思考":"Thinking"}>
            <i/><i/><i/>
            {running.thinkingSince!==undefined && notificationsReady && !disconnected && !state.offline && !paiOffline && !chatPending.has(activeTurn) &&
              <ThinkingTime key={activeTurn} since={running.thinkingSince} zh={zh}/>}
          </div> : liveBody ? <StreamMarkdown visible={visible} turn={activeTurn} lang={lang} key={activeTurn} body={liveBody} ended={!!running.ended}/>
            : <Markdown reply lang={lang} content={running.reply} streaming={!running.ended} />}
        </div>
      </div>
  );
  const phone = mobile && !desktop;
  const topics = (close:()=>void) => <TopicPanel botId={bot.bot_id} lang={lang} compact={!phone}
    offline={!!(bot.deleting_at || state.offline || state.loading || disconnected)}
    sessions={sessions} bots={state.bots}
    selected={session?.session_id} mutate={mutate} onOpened={close}
    main={phone && main && openPai ? {session:main,open:()=>openPai(bot)} : undefined}/>;
  const botPanel = (
    <BotPanel
      lang={lang}
      key={JSON.stringify([state.account?.user_id,bot.bot_id])}
      bot={bot}
      state={state}
      mutate={mutate}
      close={() => setPanel(false)}
      wide={!mobile}
      phone={phone}
      showClose={panelLayout !== "inline"}
      requestDeleteMember={requestDeleteMember}
      connectorApi={connectorApi}
      connectorSyncVersion={connectorSyncVersion}
      openConnectorSession={openConnectorSession}
    />
  );
  return (
    <div className="bot-workspace" aria-label={author} data-session-id={session?.session_id || ""}>
      <div className="chat-area" hidden={singleDetail} data-active-turn={working}>
        <header className="topbar compact-chat-heading">
          {mobile && <div className="topbar-actions chat-navigation">
            <button className="mobile-list-button" aria-label={zh?"打开 对话列表":"Open chat list"} onClick={openList}>
              <ChevronLeft size={21}/>
            </button>
          </div>}
          <div className="chat-heading" tabIndex={-1} title={author}>
            <ChatActivity key={JSON.stringify([state.account?.user_id,bot.bot_id])}
              author={author} lang={lang} session={session} items={activities} disabled={composerDisabled || disconnected}
              tasks={tasks} offline={!!state.offline || disconnected} revision={taskRevision} load={attachmentApi.listWorkspaceTasks}
              openTask={openActivity} topics={topics} scroll={scroll}
              desktopSessions={phone ? undefined : sessions}
              portrait={{bot,state,sessions,streams:streamStore?.current,offline:!!state.offline || disconnected || paiOffline}}/>
            {archived && <small>{zh?"已归档":"Archived"}</small>}
            <PaiStatus bot={bot} lang={lang}/>
          </div>
          {mobile && <div className="topbar-actions">
            <IconButton
              keepFocus={!desktop}
              label={panel ? (lang==="zh" ? "隐藏 派派详情" : "Hide Pai Details") : (lang==="zh" ? "展开 派派详情" : "Expand Pai Details")}
              onClick={() => setPanel(!panel)}
            >
              {!desktop ? <MoreHorizontal size={21}/> : panel ? (
                <PanelRightClose size={19} />
              ) : (
                <PanelRightOpen size={19} />
              )}
            </IconButton>
          </div>}
        </header>
        {session?.connector_kind && <SessionChannel session={session} lang={lang}/>}
        <HostIssue id={bot.bot_id} lang={lang}/>
        <ChatTopEdge/>
        <div className="chat-scroll" ref={scroll} onClickCapture={event=>{
          // An explicit disclosure takes precedence over following a growing reply.
          const toggle=(event.target as Element).closest(".activity-toggle");
          if (toggle) pinned.current=toggle.ariaExpanded==="true" && nearTail(event.currentTarget);
        }} onScroll={({currentTarget:view})=>{
          if(!loadHistory || !session?.next_before_cursor || prepend.current || view.scrollTop>48 || nearTail(view))return;
          const anchor={id:session.session_id,before:session.next_before_cursor,height:view.scrollHeight,top:view.scrollTop};
          prepend.current=anchor;
          void loadHistory({id:anchor.id,before:anchor.before}).finally(()=>requestAnimationFrame(()=>{
            if(prepend.current===anchor)prepend.current=null;
          }));
        }}>
          <div className="chat-inner">
            {session && hasTranscript ? (
              <div className="date-rule">
                <span>
                  {new Date(timeline[0]?.created_at || session.last_message_at).toLocaleDateString(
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
                session ? <RiverEmpty scene="call" title={zh?`和 ${memberDisplayName(bot,lang)} 开始对话`:`Start a chat with ${memberDisplayName(bot,lang)}`}>
                  <p>{zh ? "告诉派派你想完成什么，开始协作。" : "Tell your Pai what you want to accomplish."}</p>
                </RiverEmpty> : retryMain ? <Empty title={zh?"主会话加载失败":"Couldn’t load Main"}>
                  <button type="button" className="secondary" onClick={retryMain}>{zh?"重试":"Retry"}</button>
                </Empty> : <Empty title={zh?"正在载入对话…":"Loading chat…"}/>
              )
            )}
            {session&&<ChatImageApi.Provider value={imageApi}><ChatHistory key={JSON.stringify([imageApi.owner,session.session_id])} rows={timeline}
              anchor={jumpRow?.message_id ?? positions.get(session.session_id)?.row?.slice("message-".length)}>{m=>{
              if (m === liveRow) return <Fragment key={m.message_id}>{liveBubble}</Fragment>;
              if (isSystemNote(m))
                return <SystemNote key={m.message_id} id={m.message_id} counts={m.memory_update} lang={lang}/>;
              const topic = topicCard(m,session);
              const workspace = isWorkspaceCard(m.question_card);
              const proposal = !workspace && (m.question_card?.kind==="pai-create" || m.question_card?.kind==="pai-delete");
              const approval = !workspace && m.question_card?.kind === "agent-approval";
              const collaboration = m.question_card?.kind === "bot-collaboration" && m.question_card.collaboration;
              const question=isQuestion(m);
              const answer=question && m.card_status==="confirmed" && answers.get(m.message_id);
              const failed = m.role === "assistant" && m.status === "failed";
              const deliveryFailed = m.role === "user" && m.status === "failed";
              const reason = failed && (m.error?.trim() || m.content.trim());
              const failure = (failed || deliveryFailed) && <div className="failed-turn">
                <small role="status">{deliveryFailed ? (zh ? "发送失败" : "Delivery failed") : reason ? cleanClientError(reason, lang) : (zh ? "回复失败，请重试" : "The reply failed. Try again.")}</small>
                {!readOnly && m.retryable !== false && m.source?.kind !== "collaboration" && <button type="button" className="secondary" disabled={disabled} onClick={async () => {
                  setSending(true);
                  try { await mutate({type:"session.retry", session_id:session.session_id, message_id:m.message_id}); }
                  finally { setSending(false); }
                }}>{zh ? "重试" : "Retry"}</button>}
              </div>;
              const streamed=m.full_text_length&&m.role==="assistant"&&m.turn_id ? visible.get(m.turn_id) : undefined;
              const total=streamed?undefined:m.full_text_length;
              const body = streamed?.text??(question ? replyText(m) : m.role === "user" ? m.content : executionCardContent(m,state.nodes,lang));
              const trimmed=body.trim();
              const cardOnly = m.role === "assistant" && (topic || workspace || m.task_card || proposal || approval || collaboration ||
                !question && trimmed === m.question_card?.worker_decision?.summary);
              const text = (trimmed || total) && !cardOnly && !failed ? body : undefined;
              const resourceTitle = resources && updateResource && trimmed === m.resource_card?.title;
              const markdown = text && !resourceTitle && (total || m.role==="user" && !m.source
                ? <MessageBody key={m.message_id} content={text} lang={lang} cache={markdownCache} total={total} assistant={m.role==="assistant"} load={()=>attachmentApi.messageFullText!(session,m.message_id)}/>
                : <Markdown reply={m.role==="assistant"} lang={lang} content={text} cache={markdownCache}/>);
              const linked=(children:React.ReactNode)=><MessageResource
                      key={JSON.stringify([state.account?.user_id, session.session_id, archived, m.message_id, m.resource_card?.rev,m.resource_links])}
                      canvas={{message:m, owner:state.account?.user_id ?? "", session:session.session_id,
                        client:!readOnly && !state.offline && !approval && !collaboration && settled ? attachmentApi.canvas?.(state.account?.user_id ?? "",session.session_id) : undefined}}
                      card={m.resource_card} links={m.resource_links} client={resources!} update={updateResource!} zh={zh}
                      nodes={state.nodes} localNodeId={localNode?.node_id} offline={disconnected || state.offline}>{children}</MessageResource>;
              const ref = workspace && m.execution_route ? undefined : decisionRef(m);
              const local=localRows.get(m.message_id);
              const settled = !local && !m.interrupted && (!m.status || m.status === "sent" || m.status === "completed");
              const target = settled && !topic && !readOnly ? replyTarget(m) : undefined;
              const timestamp = !m.task_card && !collaboration && <MessageTimestamp value={m.created_at} lang={lang} text={settled && (!m.full_text_length || readyReply(m,streamed)) ? text : undefined}
                reply={target ? ()=>selectReply(m) : undefined} question={target?.kind==="question"}
                sending={m.status === "queued" || local?.failed === false}/>;
              const rowKey=m.role==="user"&&m.client_message_id?"intent:"+m.client_message_id:m.message_id;
              return <MessageMedia.Provider key={rowKey} value={{owner:session.user_id||imageApi.owner,session:session.session_id,
                position:m.position,created:m.created_at,attachments:m.attachments}}>{m.role==="system" ? <div className="date-rule" data-message-id={m.message_id}><span>{m.content}</span></div> : m.role === "user" ? (
                <div id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} data-message-status={m.status} data-local-send={local?(local.failed?"failed":"sending"):undefined} className="user-message" role="group" aria-label={m.source ? undefined : zh?"我":"Me"}>
                  <div className="user-content">
                    <div className="user-bubble">
                      {m.quote && quoteLink(m.quote)}
                      {m.source && <MessageSource source={m.source} lang={lang}/>}
                      <MessageAttachments zh={zh} attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                      <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                      {markdown}
                      {failure}
                      {local?.failed && <SendFailure authorized={!readOnly && available} reason={local.failed} offline={state.offline} zh={zh} retry={()=>retryLocal(local)}/>}
                    </div>
                    {timestamp}
                  </div>
                </div>
              ) : (
                <div key={m.message_id} id={"message-" + m.message_id} tabIndex={-1} data-message-id={m.message_id} data-message-status={m.status} className="assistant-message" role="group" aria-label={author}>
                  <div className="message-content">
                    {(question && m.card_status==="confirmed" || m.interrupted || m.question_card?.receipt_failed) && <div className="message-author">
                      {question && m.card_status==="confirmed" && <button type="button" className="reply-status" disabled={!answer}
                        onClick={()=>answer && jumpToMessage?.(answer)}>{zh?"已回复":"Replied"}</button>}
                      {m.question_card?.receipt_failed && <small role="status">{zh?"答复后续处理已中断":"Follow-up interrupted"}</small>}
                      {m.interrupted&&<small className="stopped-turn"><Square size={10} fill="currentColor"/>{lang==="zh"?"已停止":"Stopped"}</small>}
                    </div>}
                    <MessageAttachments zh={zh} attachments={m.attachments} api={attachmentApi} onError={attachmentError}/>
                    <MessageLocalFiles files={m.local_files} lang={lang} localNodeId={localNode?.node_id} onError={attachmentError}/>
                    {!m.activity_turn_id && !cardOnly && <ThinkingDuration ms={m.thinking_ms} zh={zh}/>}
                    {m.thinking?.trim() && <Thinking lang={lang} content={m.thinking} />}
                    {topic ? <TopicCard key={JSON.stringify([state.account?.user_id,session.session_id,m.message_id])}
                      message={m} session={session} lang={lang} bots={state.bots} offline={state.offline}/> : m.task_card ? <Handoff card={m.task_card} lang={lang} api={attachmentApi}
                      current={bot} bots={state.bots} openPeer={openPeer} jumpToMessage={jumpToMessage} activity={activityTarget(m.task_card.activity_id,m.task_card.task_id)}
                      stop={readOnly ? undefined : m.task_card.to_kind==="device" ?
                        activeWorkers.some(w=>w.worker_id===m.task_card?.id) ?
                          id=>cancelWorker([activeWorkers.find(w=>w.worker_id===id)?.stop_id||id]) : undefined : cancelCollaboration}/>
                      : failed ? failure : proposal ? <PaiProposal key={JSON.stringify([state.account?.user_id,session.session_id,m.message_id,m.question_card?.revision])}
                          message={m} session={session.session_id} zh={zh} mutate={mutate}
                          disabled={readOnly || !notificationsReady || state.offline || !!m.execution_route}
                          preview={attachmentApi.paiPreview} bot={state.bots.find(b=>b.bot_id===m.question_card?.bot_id && !b.deleting_at)} open={openPai}/>
                      : approval ? <AgentApproval notificationsReady={notificationsReady} message={m} sessionId={readOnly ? "" : session.session_id} state={state} lang={lang} mutate={mutate}/> : collaboration
                      ? <CollaborationCard order={collaborationById.get(collaboration.id) ?? collaboration}
                          bot={state.bots.find(b => b.bot_id === collaboration.to_bot_id)}
                          lang={lang} select={selectSession} activity={activityTarget(collaboration.activity_id??collaboration.id,collaboration.task_id)}/>
                      : target?.kind==="question" && text
                        ? <button type="button" className="reply-question" onClick={()=>selectReply(m)}>{text}</button>
                        : m.resource_links?.length && resources && updateResource ? linked(markdown) : markdown}
                    {streamed?.retry && <button className="sync-reply" onClick={()=>{
                      streamed.retry=false;
                      refreshReply(n=>n+1);
                    }}>{zh?"重试同步":"Retry sync"}</button>}
                    {m.resource_card && resources && updateResource && linked(null)}

                    {m.card_status&&m.card_status!=="allowed"&&m.card_status!=="denied"&&m.card_status!=="missing"&&!workspace&&!approval&&!proposal&&m.question_card?.kind!=="item-decision"&&m.question_card?.kind!=="worker-decision"&&(m.question_card||m.execution_route)&&<small className="card-status">{{confirmed:lang==="zh"?"已确认":"Confirmed",canceled:lang==="zh"?"已取消":"Canceled",expired:lang==="zh"?"已失效":"Expired"}[m.card_status]}</small>}
                    {workspace&&m.question_card&&<WorkspaceActionQuestion key={JSON.stringify([state.account?.user_id,session.session_id,m.question_card.workspace_action?.proposal_id,m.question_card.revision])}
                      card={m.question_card} status={m.card_status} state={state} lang={lang} disabled={readOnly || !ref || !session.needs_you || state.offline ||
                        disabled || Boolean(running)}
                      submit={(choice,onError)=>mutate({...ref!,type:"workspace.action.answer",session_id:session.session_id,proposal_id:m.question_card!.workspace_action!.proposal_id,
                        choice},onError)}/>}
                    {!workspace && !question && m.question_card?.kind==="worker-decision" && m.question_card.worker_decision &&
                      <WorkerDecisionQuestion status={m.card_status} key={m.question_card.worker_decision.question_id}
                        card={{...m.question_card.worker_decision,node_name:nodeNameForId(state.nodes,m.question_card.worker_decision.node_id,m.question_card.worker_decision.node_name||"",lang)}}
                        lang={lang} disabled={!ref || disabled || Boolean(running)}
                        submit={(option_id,custom_input)=>mutate({...ref!,type:"worker.decision",session_id:session.session_id,worker_id:m.question_card!.worker_decision!.worker_id,question_id:m.question_card!.worker_decision!.question_id,option_id,custom_input},()=>{})}/>}
                    {!workspace && !question && m.question_card?.kind==="item-decision" && ref && <TaskQuestion disabled={readOnly} lang={lang} card={m.question_card}
                      source={memberDisplayName(bot,lang)} status={m.card_status}
                      submit={(decision,cancel,expected_version)=>mutate({...ref,type:"task.answer",expected_version,decision,cancel})}/>}
                    {!workspace && m.execution_route && !m.card_status && (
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
              )}</MessageMedia.Provider>;
            }}</ChatHistory></ChatImageApi.Provider>}
          </div>
        </div>
        {session?.historyFocus && <div className="history-return">
          {session.historyFocus.before && <button type="button" className="text-button"
            onClick={()=>void loadHistory?.({id:session.session_id,before:session.historyFocus?.before})}>
            {zh?"更早":"Earlier"}</button>}
          {session.historyFocus.after && <button type="button" className="text-button history-next"
            onClick={()=>void loadHistory?.({id:session.session_id,after:session.historyFocus?.after})}>
            {zh?"后续":"Newer"}</button>}
          <button type="button" className="secondary history-latest" onClick={()=>{
            pinned.current=true;
            positions.delete(session.session_id);
            readingEarlier?.();
            void loadHistory?.({id:session.session_id,latest:true});
          }}>{zh?"回到最新":"Back to latest"}{session.unread_count>0 && " · "+session.unread_count}</button>
        </div>}
        {archived && session ? <div className="topic-archived" key={session.session_id}>
          <span>{zh?"已归档 · 仅供查阅":"Archived · Read only"}</span>
          <TopicStatusAction session={session} lang={lang}/>
        </div> : !readOnly && session && composerDraft && <Composer draft={composerDraft} field={composerInput} session={session} state={state} lang={lang}>
          {(input, mentions) => <>
          {(hasActivity || mentions.panel) && <ComposerOverlay scroll={scroll}>
            {hasActivity && <ActivityBar key={session.session_id}
              lang={lang} disabled={composerDisabled} queue={queued.map(m=>({
                id:m.message_id, source:m.source && <MessageSource source={m.source} lang={lang}/>,
                title:m.content.trim() || m.attachments?.[0]?.filename || m.local_files?.find(f=>!f.cleared)?.name || (zh?"附件":"Attachment"),
                quoted:!!m.quote, attachments:Math.max(m.attachment_count??0,m.attachments?.length??0)+(m.local_files?.length??0),
                pending:chatPending.has(m.message_id),
                action:m.source?.kind==="collaboration"?undefined:type=>void runChatAction(m.message_id,{type,session_id:session.session_id,message_id:m.message_id,
                  ...(type==="session.queue.interrupt"?{turn_id:turn||session.active_turn_id||undefined}:{})})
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
            onDrop={e=>{if(e.dataTransfer.files.length){e.preventDefault();setDragging(false);attachFiles(Array.from(e.dataTransfer.files));}}}
            onSubmit={(e) => {
              e.preventDefault();
              void submit();
            }}
          >
            {!sameHost&&selecting&&<div role="status" className="composer-file-status">{lang==="zh"?"正在上传…":"Uploading…"}</div>}

            {reply && <div className="composer-quote">
              {quoteLink(original?{message_id:original.message_id,role:original.role==="user"?"user":"assistant",content:replyText(original)}:{message_id:reply.id})}
              <button type="button" className="quote-cancel" aria-label={zh?"取消引用":"Cancel quote"} onClick={()=>{composerDraft?.setReply?.();composerInput.current?.focus();}}><X size={14} aria-hidden/></button>
            </div>}
            <DraftAttachments lang={lang} drafts={attachmentDrafts} api={attachmentApi} disabled={composerDisabled} remove={removeAttachment}>
              {localFileDraft&&localFiles.length>0&&<DraftLocalFiles localNodeId={localNode?.node_id} draft={localFileDraft} lang={lang} disabled={composerDisabled}/>}
            </DraftAttachments>
            <textarea
              ref={composerInput}
              aria-label={lang==="zh"?"消息输入框":"Message input"}
              placeholder={zh?"发消息":"Message"}
              value={input}
              readOnly={composerDraft?.submitting}
              {...mentions.props}
              onBlur={()=>{mentions.props.onBlur();composerTyping(false);}}
              onCompositionUpdate={()=>composerTyping(true)}
              onInput={()=>composerTyping(true)}
              onChange={e => {
                composerDraft?.setText(e.currentTarget.value);
                mentions.track(e.currentTarget);
              }}
              rows={2}
              onCompositionStart={()=>{composerDraft?.composition?.(true);mentions.props.onCompositionStart();composerTyping(true);}}
              onCompositionEnd={()=>{composerDraft?.composition?.(false);mentions.props.onCompositionEnd();}}
              onPaste={e=>{
                // A file selection can also advertise text and a preview image.
                const files=Array.from(e.clipboardData.files??[]);
                if(!files.length){
                  for(const item of e.clipboardData.items??[]){
                    const file=item.kind==="file" && item.getAsFile();
                    if(file)files.push(file);
                  }
                }
                if(files.length){
                  e.preventDefault();
                  // Clipboard images may be generated blobs with no Electron path.
                  if(sameHost && files.every(isChatImage))void addFiles(files);
                  else attachFiles(files);
                  return;
                }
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
              {!sameHost&&<input ref={fileInput} type="file" multiple hidden aria-label={lang==="zh"?"选择附件":"Choose attachments"} onChange={e=>{const files=Array.from(e.target.files||[]);e.target.value="";void addFiles(files);}}/>}
              <button type="button" className="icon-button composer-attach" aria-label={lang==="zh"?"添加附件":"Add attachment"} title={lang==="zh"?"添加图片或文件":"Add image or file"} disabled={composerDisabled||selecting||Boolean(sameHost&&!bridge?.pickChatFiles)||localFiles.length>=maxLocalFiles&&attachmentDrafts.length>=maxMessageAttachments} onClick={pickFiles}><Plus size={20}/></button>
              <div className="composer-actions">
                {turn && !answering && canSend && <button type="button" className="composer-queue" aria-label={zh?"排队":"Queue"}
                  title={mobile?undefined:zh?`Tab / ${queueKey} 排队，${breakKey} 换行`:`Tab / ${queueKey} to queue, ${breakKey} for a new line`}
                  disabled={!canSend} onClick={()=>void submit("enqueue")}>
                  <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
                    <path d="M5 5h16M5 19h16M16 12h5M3 12h8M7.5 8.5 11 12l-3.5 3.5"/>
                  </svg>
                </button>}
                {turn && !hasDraft && !replying ? <button type="button" className="send-button stop-response" title={stopLabel}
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
      {panel &&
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
