import {mediaCache} from "./api/mediaCache";
import {clearedHistory} from "./api/sessions";
import {report,observe,enabled as healthEnabled} from "./api/health";
import {SeatGate} from "./components/SeatGate";
import type {SeatView} from "./api/seats";
import {WindowBar} from "./components/WindowControls";
import {CreateHostedPai,PaiSetup} from "./components/PaiSetup";
import {canSubmitChat} from "./api/hostSnapshot";
import {hostExtensions,seatSubscription} from "#host-mode";
import {ModelWriters,modelWriters} from "./components/ModelPicker";
import {HostRoute,RefreshHostContext} from "./components/HostRoute";
import {RiverEmpty} from "./components/RiverEmpty";
import {EmptyDevices} from "./components/HostDevices";
import { watchSystemZone } from "./api/systemZone";
import { lazy, Suspense, createRef, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import {
  Bell,
  MessageCircle,
  Sparkles,
  ChevronRight,
  Link,
  Monitor,
  PanelLeftOpen,
  Settings2,
  UserRound,
  WifiOff,
  Search,
} from "lucide-react";
import { api, nodeApi } from "./api";
import { canReadChat, displayChat, presentOnce, viewing } from "./api/visibility";
import { SkiffPushPresence, stablePushDeviceId, createPushNotifications, pageActive, parsePushLink, validPushTarget, type PushTarget, eventPush, shouldSuppress } from "./api/push";
import type { WorkspaceEvent } from "./api/notifications";
import type { SearchPosition } from "./components/GlobalSearch";
import type { SearchHit } from "./api/search";
import { isChatImage, transferredDrafts, uploadDeviceFile } from "./api/deviceFiles";
import { nodeNameForId } from "./api/nodeNames";
import { useLocalChatTurns, type LocalTurn } from "./api/localChatTurns";
import {mergeChatReceipt,reconcileWorkspace} from "./api/workspaceSync";
import {applyResourceCard} from "./api/messageResources";
import {replySource} from "./api/chatReply";
import {useChatDrafts,type ChatDraft} from "./api/chatDrafts";
import {applyActiveStreams,applyStreamEvent,pauseThinking,settleLiveChats,streamEvent,visibleChat,conversationReply,LiveChatStore,type LiveChats} from "./api/chatStreams";
import {
  type Action,
  type Bot,
  type Session,
  type Message,
  type Attachment,
  type LocalFileRef,
  maxLocalFiles,
  type Skill,
  type SkillScope,
  type Workspace,
  type UserNotification,
  type NotificationToast,
  uid,
} from "./api/models";
import { desktop } from "./desktop";
import type { SettingsTab } from "./components/SettingsDialog";
import { UserAvatar, useUserAvatar } from "./components/UserAvatar";
import { clearUserAvatarCache, prepareUserAvatarUpload } from "./api/userAvatar";
import { p2pFailure, type Transfer } from "./api/nodeCapabilities";
import { gateway, AuthRequestError, clearDeletedAccount, desktopAuthIdentity, getDesktopAuthState, isDesktopAuthRestoring, retryDesktopAuthRestore, startAuthRefresh, validAuth, authIdentity } from "./api/auth";
import { cleanClientError } from "./api/clientErrors";
import { quotaErrorMessage } from "./api/storage";
import { attachmentErrorMessage } from "./api/attachments";
import {
  recentSessions,
  sessionWorkers, isActiveWorker,
  matchesWorkspaceAction,
} from "./api/sessions";
import { TopicsContext, topicReadOnly } from "./api/topics";
import { mainSession, useTopicDirectory } from "./api/topicDirectory";
import { BotView, type Mutate } from "./components/BotView";
import { RemoteRequestError } from "./api/remote";
import { scheduleErrorMessage } from "./api/schedules";
import { useAttachmentDrafts, type DraftScope } from "./api/attachmentDrafts";
import { nodeListName, WorkspaceSidebar, type Page } from "./components/WorkspaceSidebar";
import { PanelToggle, WorkspaceTitleBar } from "./components/WorkspaceTitleBar";
import { SessionTitles } from "./components/SessionTitle";
import { attentionEntries } from "./api/attention";
import { version as webVersion } from "../package.json";
import { UpdateGate, useAvailableUpdate } from "./components/AppUpdate";
import { RailMenu } from "./components/RailMenu";
import { NotificationCenter } from "./components/NotificationCenter";
import { applyNotificationEvent, notificationCopy, updatePendingNotifications } from "./api/notifications";
import { DeleteMemberDialog } from "./components/DeleteMemberDialog";
import { Empty, IconButton, TaskLinks } from "./components/ui";
import { Drawer, useMediaQuery } from "./components/overlays";
import { ToastProvider, useToast } from "./components/Toast";
import { AppIcon } from "./components/AppIcon";
import { currentLanguage, useLanguagePreference, useMessageSize, useThemePreference, type Lang } from "./preferences";
import { useSystemFavicon } from "./app-icon";

import type { Creation } from "./components/WorkspaceDialogs";

import type { SchedulePosition } from "./components/SchedulesPage";
import { handoffActivity } from "./components/CollaborationCard";
import { taskAttention, TaskCard, WorkspaceTasks, type TaskListPosition } from "./components/Tasks";

const LoginScreen = lazy(() => import("./components/WorkspaceDialogs").then(m => ({default: m.LoginScreen})));
const GlobalSearch = lazy(() => import("./components/GlobalSearch").then(m => ({default: m.GlobalSearch})));
const AddSkillDialog = lazy(() => import("./components/AddSkillDialog").then(m => ({default: m.AddSkillDialog})));
const RecommendedSkills = lazy(() => import("./components/AddSkillDialog").then(m => ({default: m.RecommendedSkills})));
const McpPage = lazy(() => import("./components/McpPage").then(m => ({default: m.McpPage})));
const AccountCenter = lazy(() => import("./components/AccountCenter").then(m => ({default: m.AccountCenter})));
const SettingsDialog = lazy(() => import("./components/SettingsDialog").then(m => ({default: m.SettingsDialog})));
const ProfileHero = lazy(() => import("./components/SettingsDialog").then(m => ({default: m.ProfileHero})));
const SchedulesPage = lazy(() => import("./components/SchedulesPage").then(m => ({default: m.SchedulesPage})));
const NodeView = lazy(() => import("./components/NodeView").then(m => ({default: m.NodeView})));
const SkillView = lazy(() => import("./components/DetailViews").then(m => ({default: m.SkillView})));

function NavTasks({size=24}: {size?:number|string}) {
  return <svg xmlns="http://www.w3.org/2000/svg" width={size} height={size} aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
<rect x="8.2" y="2.8" width="7.6" height="3" rx="1.2"/><path d="M8.2 4.5H5.8a2.5 2.5 0 0 0-2.5 2.5v11.5A2.5 2.5 0 0 0 5.8 21h12.4a2.5 2.5 0 0 0 2.5-2.5V7a2.5 2.5 0 0 0-2.5-2.5h-2.4M8 11.2h8M8 15.6h5.5"/></svg>;
}
function NavSchedules({size=24}: {size?:number|string}) {
  return <svg xmlns="http://www.w3.org/2000/svg" width={size} height={size} aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
<path d="M3.6 12a8.4 8.4 0 1 0 2.4-5.9L3.5 8.5M3.5 4.2v4.3h4.3M12 7.8v4.5l3 1.7"/></svg>;
}

const chats = { id: "bots", zh: "对话", en: "Chats", icon: MessageCircle } as const;
const devices = { id: "nodes", zh: "设备", en: "Devices", icon: Monitor } as const;
const tasks = { id: "tasks", zh: "任务", en: "Tasks", icon: NavTasks } as const;
const nav = [
  chats, devices, tasks,
  { id: "skills", zh: "技能", en: "Skills", icon: Sparkles },
  { id: "mcp", zh: "MCP 服务", en: "MCP servers", icon: Link },
  { id: "schedules", zh: "定时任务", en: "Schedules", icon: NavSchedules },
] as const;
const pageName = (page: Page, lang: Lang) =>
  nav.find((n) => n.id === page)?.[lang] || (lang === "zh" ? "我的" : "Me");
function App() {
  const language = useLanguagePreference();
  return <ToastProvider lang={language[2]}><UpdateGate zh={language[2] === "zh"}><WorkspaceApp languagePreference={language}/></UpdateGate></ToastProvider>;
}

const noRunner=()=>()=>{};
function WorkspaceApp({languagePreference}: {languagePreference: ReturnType<typeof useLanguagePreference>}) {
  const [language, setLanguage, lang] = languagePreference;
  const {show: showToast, clear: clearToasts} = useToast();
  const noticeSuccess = (message: string) => showToast(message, {tone: "success"});
  const noticeError = (message: string) => showToast(message, {tone: "error"});
  const requestDeviceSync = useRef<((join?:boolean) => void) | undefined>(undefined);
  const [state, setState] = useState<Workspace | null>(null);
  const [gate,setGate]=useState<SeatView>();
  const [readyAccount,setReadyAccount]=useState<string>();
  const workspaceRef=useRef(state);
  workspaceRef.current=state;
  const [desktopAuthState,setDesktopAuthState]=useState(getDesktopAuthState);
  const reconnectFlight=useRef(false);
  const runner=useSyncExternalStore(api.observeLocalRunner??noRunner,()=>api.localRunnerStatus?.());
  const [runnerRetryEpoch,setRunnerRetryEpoch]=useState<number>();
  const [error, setError] = useState("");
  const [callbackError, setCallbackError] = useState<unknown>(null);
  const [connectorSyncVersion, setConnectorSyncVersion] = useState(0);
  const [taskHistoryRevision, setTaskHistoryRevision] = useState(0);
  type ChatTaskSource = "message" | "activity";
  const [taskPanel,setTaskPanel] = useState<{account:string; task:Workspace["tasks"][number]; revision:number; chat?:ChatTaskSource; activityId?:string}>();
  const transferToasts = useRef(new Set<string>());
  function enqueueToast(toast: NotificationToast & {error?: boolean}) {
    if (toast.kind === "transfer.completed" || toast.kind === "transfer.failed") {
      const key = toast.kind+":"+(toast.transfer_id||toast.resource_id);
      if (transferToasts.current.has(key)) return;
      transferToasts.current.add(key);
    }
    const {title, message} = notificationCopy(toast, lang);
    showToast(title, {tone: toast.error || toast.kind.endsWith(".failed") ? "error" : "success",
      detail: message, scope: toast.resource_type === "transfer" ? toast.resource_id : undefined});
  }
  const completedBotOperations = useRef(new Map<string, number>());
  const notificationLocks = useRef(new Set<string>());
  const [page, setPage] = useState<Page>("bots");
  const searchPosition = useMemo(() => createRef<SearchPosition>(), [state?.account?.user_id]);
  const schedulePosition = useMemo(() => createRef<SchedulePosition>(), [state?.account?.user_id]);
  const taskPosition = useMemo(() => createRef<TaskListPosition>(), [state?.account?.user_id]);
  const userId = state?.account?.user_id;
  const [botId, setBotId] = useState("");
  // null means no default selection has been made; empty string is the session guide.
  const [sessionId, setSessionId] = useState<string | null>(null);
  const [composerFocus, setComposerFocus] = useState<{targetSessionID: string; requestSeq: number}>();
  const drafts=useChatDrafts(state?.account?.user_id);
  function clearDrafts() {setComposerFocus(undefined);drafts.clear();}
  function promoteDraft(id:string) {
    const draft=drafts.byId(id);
    if(!draft)return;
    if(draft.text)drafts.composer(id).setText(draft.text);
    drafts.remove(draft,true);
  }
  useEffect(()=>{
    if(!state?.account)return;
    drafts.reconcile(topics.sessions);
    for(const draft of drafts.values()){
      const owner=state.bots.find(b=>b.bot_id===draft.botId&&!b.deleting_at);
      if(!owner){drafts.remove(draft);continue;}
      const durable=state.sessions.find(s=>s.session_id===draft.draftSessionId&&s.bot_id===draft.botId);
      if(durable?.messages.some(m=>m.role==="user")){
        promoteDraft(draft.draftSessionId);
      }
    }
  },[state]);
  const pushRef = useRef<{presence:SkiffPushPresence; notices:ReturnType<typeof createPushNotifications>; seen:Map<string,"ready"|"closed">; active:()=>boolean; target?:PushTarget}|undefined>(undefined);
  const schedulePush = useRef<(() => void) | undefined>(undefined);
  const openPush = useRef<(target:PushTarget|null)=>void>(()=>{});
  function queuePush(target:PushTarget|null) {
    const push=pushRef.current;
    if(!push)return;
    push.target=target??undefined;
    if(target)schedulePush.current?.();
    else openPush.current(null);
  }
  const visibleChatRef = useRef<string|null>(null);
  useEffect(()=>{
    if(api.mode!=="remote" || !state?.account || state.offline || !authIdentity()) return;
    const identity=authIdentity();
    const platform=desktop?"desktop":"web";
    let options;
    try {
      options={
        baseUrl:(import.meta.env.VITE_API_BASE||"").replace(/\/$/,"")+"/push",appId:"skiff",
        deviceId:stablePushDeviceId(localStorage,platform),appVersion:desktop?.appVersion||webVersion,locale:navigator.language,
        authTokenProvider:async()=>{const value=await validAuth();if(!value||authIdentity()!==identity)throw Error("Account changed");return value.token;},
        fetchImpl:(input:RequestInfo|URL,init?:RequestInit)=>fetch(input,{...init,redirect:"error",signal:AbortSignal.timeout(5000)})
      };
    } catch { return; }
    let nativeHidden=false;
    const active=()=>!nativeHidden&&pageActive();
    const presence = new SkiffPushPresence(platform,options,active);
    const notices = createPushNotifications(options,desktop,link=>{
      if(authIdentity()!==identity || pushRef.current!==binding)return;
      queuePush(parsePushLink(link));
    });
    const binding={presence,notices,seen:new Map<string,"ready"|"closed">(),active};
    pushRef.current=binding;
    const update=()=>void presence.update();
    const stop=()=>presence.stop();
    presence.start();
    document.addEventListener("visibilitychange",update);
    const focus=()=>{nativeHidden=false;update();};
    window.addEventListener("focus",focus);
    for(const name of ["blur","online"])window.addEventListener(name,update);
    window.addEventListener("pagehide",stop);
    const resume=()=>presence.start();
    window.addEventListener("pageshow",resume);
    const off=desktop?.onWindowHidden?.(()=>{nativeHidden=true;update();});
    return ()=>{
      if(pushRef.current===binding)pushRef.current=undefined;
      stop();notices.dispose();off?.();
      document.removeEventListener("visibilitychange",update);
      window.removeEventListener("focus",focus);
      for(const name of ["blur","online"])window.removeEventListener(name,update);
      window.removeEventListener("pagehide",stop);window.removeEventListener("pageshow",resume);
    };
  },[state?.account?.user_id,state?.offline,desktopAuthState.status]);
  const [railMenu, setRailMenu] = useState<"me" | "notice">();
  const noticeOpen = railMenu === "notice";
  const setNoticeOpen = useCallback((open:boolean) => setRailMenu(open ? "notice" : undefined), []);
  const [searchOpen, setSearchOpen] = useState(false);
  const [readingEarlier,setReadingEarlier] = useState<string>();
  const [messageJump, setMessageJump] = useState<{sessionId:string; messageId:string}>();
  const openSearch = () => {setTaskPanel(undefined);setMessageJump(undefined);setRailMenu(undefined);setSearchOpen(true);};
  useEffect(() => {
    setSearchOpen(false);setTaskPanel(undefined);setMessageJump(undefined);
    setRailMenu(undefined);
  }, [state?.account?.user_id]);
  const [pendingDeleteMember, setPendingDeleteMember] = useState<{id: string; name: string; setup?: boolean}>();
  const [failedSetup,setFailedSetup]=useState<string>();
  useEffect(()=>{
    if(pendingDeleteMember?.setup && pendingDeleteMember.id!==failedSetup)setPendingDeleteMember(undefined);
  },[pendingDeleteMember,failedSetup]);
  const [sidebarPinned,setSidebarPinned]=useState(true);
  const [accountCenterOpen,setAccountCenterOpen]=useState(false);
  useEffect(() => {
    if (desktop || !state?.account) return;
    if (location.hash === "#account" || sessionStorage.getItem("paico.openAccount")) {
      sessionStorage.removeItem("paico.openAccount");
      history.replaceState(null, "", location.pathname);
      setAccountCenterOpen(true);
    }
  }, [state?.account?.user_id]);
  const [settingsTab,setSettingsTab]=useState<SettingsTab>();
  const [accountProfile,setAccountProfile]=useState<{name:string;email?:string;phone?:string}>();
  const [regionBusy,setRegionBusy] = useState(false);
  const preferredLocale = state?.profile?.preferred_locale;
  useEffect(() => {
    if (preferredLocale !== undefined) {
      setLanguage(preferredLocale == null ? "system" : /^zh(?:-|$)/i.test(preferredLocale) ? "zh" : "en");
    }
  }, [state?.account?.user_id, preferredLocale, setLanguage]);
  async function saveLanguage(preferred_locale: string|null) {
    if (regionBusy || !state?.account || !api.updateRegion) return;
    const epoch = authEpoch.current;
    setRegionBusy(true);
    try {
      const profile = await api.updateRegion({preferred_locale});
      if (epoch !== authEpoch.current) return;
      revision.current++;
      setState(prev => prev?.account?.user_id === profile.user_id ? {...prev,profile:prev.profile?{...prev.profile,preferred_locale:profile.preferred_locale}:profile} : prev);
    } catch {
      if (epoch === authEpoch.current) noticeError(lang==="zh"?"偏好未保存，请重试。":"Could not save preferences. Try again.");
    } finally {
      setRegionBusy(false);
    }
  }
  const userAvatarUrl = useUserAvatar(state?.account?.user_id, state?.profile, api.readUserAvatar);
  const [documentVisible, setDocumentVisible] = useState(
    canReadChat,
  );
  const [selected, setSelected] = useState<Partial<Record<Page, string>>>({});
  const mobile = useMediaQuery("(max-width: 767px)");
  const [drawer, setDrawer] = useState(mobile);
  const noticePage=useMemo(()=>({ref:createRef<HTMLElement>(),scrollTop:0}),[userId]);
  const chatBack = useMemo(()=>createRef<"notifications"|"search">(),[userId]);
  const availableUpdate=useAvailableUpdate();
  const hostNavigation=useMemo(()=>({}),[page,selected,drawer,searchOpen,settingsTab,accountCenterOpen]);
  const [panel, setPanel] = useState(() => Boolean(desktop) && window.innerWidth >= 1200);
  const [creation, setCreation] = useState<Creation | null>(null);
  const pendingTaskChat = useRef<AbortController | null>(null);
  useEffect(() => () => pendingTaskChat.current?.abort(), [page, sessionId, searchOpen, state?.account?.user_id]);
  const messageSize = useMessageSize();
  const [theme, setTheme, resolvedTheme] = useThemePreference();
  useSystemFavicon();
  const railCovered = !!railMenu || !!settingsTab || accountCenterOpen;
  function openSettings(tab:SettingsTab="general") {
    setRailMenu(undefined);setAccountCenterOpen(false);setSettingsTab(current=>current||tab);
  }
  useEffect(()=>{
    if(!state?.account)return;
    const shortcut=(event:KeyboardEvent)=>{
      if(document.querySelector(".host-onboarding[open],dialog[open] .pai-create,.session-title-editor[open],.modal[open]"))return;
      if((event.metaKey||event.ctrlKey)&&!event.altKey&&!event.shiftKey&&event.key===","){
        event.preventDefault();openSettings();
      } else if ((event.metaKey||event.ctrlKey)&&!event.altKey&&!event.shiftKey&&event.key.toLowerCase()==="k") {
        event.preventDefault();
        if (!event.repeat) {setTaskPanel(undefined);setMessageJump(undefined);setRailMenu(undefined);setSearchOpen(value=>!value);}
      }
    };
    window.addEventListener("keydown",shortcut);
    return()=>window.removeEventListener("keydown",shortcut);
  },[state?.account?.user_id]);
  // Rail + list + details leave 400px for chat at 960px.
  const compactChat = useMediaQuery("(max-width: 959px)");
  const closePanelOnSelection = mobile;
  useEffect(() => {
    if (!mobile) setDrawer(false);
    else {
      setRailMenu(undefined);
      if (noticeOpen) {
        setPage("notifications");
      }
    }
  }, [mobile, noticeOpen]);
  const localTurns = useLocalChatTurns(state?.account?.user_id);
  const [liveChatsRef]=useState(()=>new LiveChatStore());
  const [,bumpStreams]=useState(0);
  const liveChats=liveChatsRef.current;
  function updateLiveChats(next:LiveChats) {
    const previous=liveChatsRef.current;
    if(previous!==next && healthEnabled()){
      for(const [id,old] of previous){
        const row=next.get(id);
        if(old.thinking)observe(old.thinking,row?.thinking,!!row?.firstDeltaAt && !!row.showedBody && row.turn_id===old.turn_id && !row.gap);
      }
      for(const [id,row] of next){
        if(row.thinking && previous.get(id)?.turn_id!==row.turn_id)observe(undefined,row.thinking);
      }
    }
    if(liveChatsRef.update(next))bumpStreams(v=>v+1);
  }
  const mutationLock = useRef(false);
  const lastCreatedId = useRef<string | undefined>(undefined);
  const revision = useRef(0);
  const authEpoch=useRef(0);
  useEffect(()=>{
    if (!userId || state?.offline || api.mode!=="remote" || !api.updateRegion) return;
    const epoch=authEpoch.current, identity=authIdentity();
    const current=()=>epoch===authEpoch.current && identity===authIdentity() && workspaceRef.current?.account?.user_id===userId;
    return watchSystemZone(() => current() ? workspaceRef.current?.profile : undefined, async zone=>{
      const profile=await api.updateRegion!({preferred_timezone:zone});
      if (!current() || profile.user_id!==userId) return;
      revision.current++;
      setState(prev=>prev?.profile?.user_id===userId ? {...prev,profile:{...prev.profile,preferred_timezone:profile.preferred_timezone}} : prev);
    });
  },[userId,state?.offline]);
  function refreshAttachmentStorage(scope?:DraftScope) {
    const epoch=revision.current,accountEpoch=authEpoch.current;
    void (api.sync?.(scope?{sessionIds:[scope.session_id]}:undefined)??api.load()).then(next=>{
      if(epoch!==revision.current||accountEpoch!==authEpoch.current||mutationLock.current) return;
      setState(prev=>reconcileWorkspace(prev,next));
    }).catch(()=>{}); // The independent notification stream also resyncs remote clients.
  }
  const attachmentDrafts=useAttachmentDrafts(api,state,refreshAttachmentStorage,noticeError);
  const [transferRevision, setTransferRevision] = useState(0);
  useEffect(()=>{
    const showResult=(record:Transfer,direction:"sent"|"received")=>{
      const success=record.status==="completed";
      if(!success&&record.status!=="failed")return;
      const kind=success?"transfer.completed":"transfer.failed";
      const target=record.target_name||record.target_node_id;
      const nodes=workspaceRef.current?.nodes||[];
      const title=success?(direction==="sent"?`已发送「${record.file_name}」到 ${nodeNameForId(nodes,record.target_node_id,target,"zh")}`:`已接收「${record.file_name}」`):`接收「${record.file_name}」失败`;
      const title_en=success?(direction==="sent"?`Sent "${record.file_name}" to ${nodeNameForId(nodes,record.target_node_id,target,"en")}`:`Received "${record.file_name}"`):`Could not receive "${record.file_name}"`;
      const message=success?(direction==="received"?record.saved_path:""):p2pFailure;
      const message_en=message===p2pFailure?"Direct connection failed. Check both network connections and try again.":message;
      enqueueToast({kind,title,title_en,message,message_en,resource_type:"transfer",resource_id:record.id,resource_name:record.file_name,error:!success});
    };
    const onResult=(event:Event)=>{const detail=(event as CustomEvent<{record:Transfer;direction:"sent"|"received"}>).detail;if(detail?.record)showResult(detail.record,detail.direction);};
    window.addEventListener("skiff:transfer-result",onResult);
    const dispose=desktop?.onTransferResult?.(event=>{if(event.record){nodeApi.rememberReceived(event.record);showResult(event.record,"received");}else if(event.message)noticeError(lang==="zh"?"接收文件失败，请重试。":"Could not receive the file. Try again.");setTransferRevision(n=>n+1);});
    const unsubscribe=nodeApi.subscribe(()=>setTransferRevision(n=>n+1));
    const clear=desktop?.onWindowHidden?.(()=>{nodeApi.clear();setTransferRevision(n=>n+1);});
    return()=>{window.removeEventListener("skiff:transfer-result",onResult);dispose?.();clear?.();unsubscribe();};
  },[]);
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    const canvas =
      getComputedStyle(document.documentElement)
        .getPropertyValue("--bg")
        .trim() || (resolvedTheme === "light" ? "#ffffff" : "#08090a");
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute("content", canvas);
    void desktop?.setTitleBarTheme?.(resolvedTheme).catch(() => {});
    void desktop?.setThemePreference?.(theme).catch(() => {});
  }, [theme, resolvedTheme]);
  useEffect(() => {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
    document.title = lang === "zh" ? "派派协作" : "PaiCo";
  }, [lang]);
  useEffect(() => {
    const stop=startAuthRefresh();
    const clear=(reload=true)=>{if(api.mode!=="remote")return;void mediaCache?.forget();authEpoch.current++;revision.current++;clearDrafts();localTurns.abort();nodeApi.clear();updateLiveChats(new Map());void clearUserAvatarCache();setState(null);setSearchOpen(false);setTaskPanel(undefined);setMessageJump(undefined);setBotId("");setSessionId(null);setPendingDeleteMember(undefined);setSelected({});setCreation(null);setPage("bots");clearToasts();transferToasts.current.clear();completedBotOperations.current.clear();notificationLocks.current.clear();setDrawer(false);if(!desktop)setPanel(false);setAccountCenterOpen(false);setSettingsTab(undefined);setAccountProfile(undefined);if(reload)void load();};
    const unbind=api.seats?.listen({
      changed:setGate,restrict:()=>clear(false),activate:()=>void load(),verify:()=>clear(),
      evicted:afterDrain=>noticeError(currentLanguage()==="zh"
        ? afterDrain?"当前任务已完成，这台设备已退出登录。":"你已从另一台设备退出了此处的登录。"
        : afterDrain?"Task finished. This device has been signed out.":"You were signed out from another device."),
    });
    let previousAuth=getDesktopAuthState(),recoveringSameAccount=false,sameAccount=false;
    const authChanged=()=>{
      const current=getDesktopAuthState();
      sameAccount=previousAuth.status!=="signed_out"&&desktopAuthIdentity(previousAuth)===desktopAuthIdentity(current);
      // Legacy fixtures may supply an email while restoring but only expose a
      // login ID after authentication; the empty local shell is safe to keep.
      const restoringEmail=previousAuth.email||previousAuth.session?.email;
      const authenticatedEmail=current.email||current.session?.email;
      recoveringSameAccount=previousAuth.status==="restoring"&&current.status==="authenticated"&&
        (sameAccount||(!previousAuth.loginId&&!previousAuth.session?.loginId&&!!restoringEmail&&restoringEmail===authenticatedEmail));
      const newlyRestoring=previousAuth.status==="signed_out"&&current.status==="restoring";
      previousAuth=current;
      setDesktopAuthState(current);
      if(newlyRestoring)clear();
    };
    window.addEventListener("skiff:auth-state-changed",authChanged);
    authChanged();
    const cleared=()=>{
      api.seats?.reset();
      if(desktop&&isDesktopAuthRestoring()&&sameAccount){
        authEpoch.current++;revision.current++;localTurns.abort();nodeApi.clear();updateLiveChats(new Map());
        setState(previous=>previous?.account?{...previous,offline:true}:previous);
        void load();
      }else clear();
    };
    window.addEventListener("skiff:auth-cleared",cleared);
    const restored=()=>{
      api.seats?.reset();
      if(desktop&&recoveringSameAccount){
        authEpoch.current++;revision.current++;
        void load();
      }else clear();
    };
    window.addEventListener("skiff:auth-restored",restored);
    void load();
    return () => {stop();unbind?.();window.removeEventListener("skiff:auth-state-changed",authChanged);window.removeEventListener("skiff:auth-cleared",cleared);window.removeEventListener("skiff:auth-restored",restored);localTurns.abort();};
  }, []);
  async function retryAuth() {
    if(reconnectFlight.current)return;
    reconnectFlight.current=true;
    try{
      if(isDesktopAuthRestoring())await retryDesktopAuthRestore();
      else if(workspaceRef.current?.offline)await load(false,true);
    }
    catch{/* Leave the local workspace available until connectivity returns. */}
    finally{reconnectFlight.current=false;}
  }
  useEffect(()=>{
    if(api.mode!=="remote")return;
    const reconnect=()=>{if(isDesktopAuthRestoring()||workspaceRef.current?.offline)void retryAuth();};
    const foreground=()=>{if(!document.hidden)reconnect();};
    const offline=()=>{
      if(!desktop || getDesktopAuthState().status==="signed_out" || api.hosts?.deviceDisplay)return;
      revision.current++;
      setState(previous=>previous?.account?{...previous,offline:true}:previous);
      void load();
    };
    window.addEventListener("online",reconnect);
    window.addEventListener("offline",offline);
    window.addEventListener("focus",foreground);
    document.addEventListener("visibilitychange",foreground);
    return()=>{window.removeEventListener("online",reconnect);window.removeEventListener("offline",offline);window.removeEventListener("focus",foreground);document.removeEventListener("visibilitychange",foreground);};
  },[]);
  // A gateway outage can occur while navigator.onLine is still true.
  // Retry only a failed initial/recovery connection, never a healthy workspace.
  useEffect(()=>{
    if(!desktop||api.mode!=="remote"||!state?.offline||desktopAuthState.status!=="authenticated")return;
    let closed=false,timer:ReturnType<typeof setTimeout>,delay=2000;
    const schedule=()=>{timer=setTimeout(async()=>{
      if(closed)return;
      if(navigator.onLine!==false&&!document.hidden)await retryAuth();
      if(!closed){delay=Math.min(delay*2,15000);schedule();}
    },delay);};
    schedule();
    return()=>{closed=true;clearTimeout(timer);};
  },[state?.offline,desktopAuthState.status]);
  useEffect(() => {
    if (!api.subscribe || !state?.account || state.offline || state.loading) return;
    const controller = new AbortController(),scopeEpoch=authEpoch.current;
    const isCurrent=()=>!controller.signal.aborted&&scopeEpoch===authEpoch.current;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let snapshotController:AbortController|undefined;
    let pending = false,
      refreshing = false,
      refreshingHosts = false,
      retryDelay = 100;
    const domains=new Set<string>(),sessionIds=new Set<string>();
    const rememberNotice=(seen:Map<string,"ready"|"closed">,tag:string,status:"ready"|"closed")=>{
      if(seen.size>=1024)seen.delete(seen.keys().next().value!);
      seen.set(tag,status);
    };
    const deliverReminder=async(event:WorkspaceEvent)=>{
      const push=pushRef.current, next=workspaceRef.current;
      if(!push||!next)return;
      const notice=eventPush(event,next,lang==="en");
      const tag=notice?.tag;
      if(!tag||push.seen.has(tag))return;
      rememberNotice(push.seen,tag,"ready");
      if(shouldSuppress(notice,(await viewing())<60000,visibleChatRef.current))return;
      await presentOnce(event.user_id+"."+tag,()=>{
        if(push===pushRef.current&&push.seen.get(tag)==="ready")push.notices.notify(notice);
      });
    };
    const schedule = () => {
      pending = true;
      if (!timer && !refreshing) timer = setTimeout(refresh, retryDelay);
    };
    // Focus restarts SSE and can invalidate an in-flight host read. Keep the
    // click on its account binding until a matching refresh actually commits.
    schedulePush.current=()=>{
      retryDelay=100;
      clearTimeout(timer);timer=undefined;
      schedule();
    };
    // Entry and acquisition reads share the SSE queue.
    requestDeviceSync.current = join => {
      if (!isCurrent() || document.hidden || (join && refreshingHosts)) return;
      domains.add("nodes");
      schedule();
    };
    const refresh = async () => {
      timer = undefined;
      if (!isCurrent()) return;
      if (mutationLock.current) {
        timer = setTimeout(refresh, 150);
        return;
      }
      refreshing = true;
      pending = false;
      const snapshot=new AbortController();snapshotController=snapshot;
      const target=pushRef.current?.target;
      if(target)domains.add("bots");
      const requestedSessions=[...sessionIds],requestedDomains=[...domains],streamsBefore=liveChatsRef.current;
      refreshingHosts=domains.has("nodes") || domains.has("bots");
      if(requestedSessions.length>512)requestedDomains.push("sessions");
      domains.clear();sessionIds.clear();
      let applied=false;
      try {
        const epoch = revision.current;
        const next = await (api.sync?.({signal:snapshot.signal,canCommit:()=>isCurrent() && epoch===revision.current && !mutationLock.current,domains:requestedDomains,historyId:target?.session,sessionIds:requestedSessions.length<=512?requestedSessions:[]})??api.load(snapshot.signal));
        retryDelay = 100;
        if (
          isCurrent() && !snapshot.signal.aborted &&
          epoch === revision.current &&
          !mutationLock.current
        ) {
          applied=true;
          const prior=workspaceRef.current;
          if(prior && !next.offline && healthEnabled()){
            if(requestedDomains.includes("workers")){
              for(const worker of next.workers){
                if(worker.status==="failed" && prior.workers.some(old=>old.worker_id===worker.worker_id && old.status==="queued" &&
                  Date.parse(worker.updated_at??"")-Date.parse(old.updated_at??"")>=45000))report("dispatch");
              }
            }
            for(const id of requestedSessions){
              const rows=next.sessions.find(s=>s.session_id===id)?.messages;
              if(!rows)continue;
              const last=rows.at(-1);
              if(!last?.context_compaction)continue;
              const old=prior.sessions.find(s=>s.session_id===id)?.messages.at(-1);
              if(!old || Date.parse(old.created_at)>=Date.parse(last.created_at))continue;
              const recent=rows.slice(-20).filter(m=>m.context_compaction && Date.parse(last.created_at)-Date.parse(m.created_at)<=60000);
              if(recent.length===3)report("compression");
            }
          }
          setState((prev) => {
            return reconcileWorkspace(prev,next,!!api.hosts?.device);
          });
          const push=pushRef.current;
          if(target && push?.target===target && !next.offline){
            push.target=undefined;
            openPush.current(validPushTarget(target,state.account!.user_id,next)?target:null);
          }
          if(requestedDomains.includes("tasks"))setTaskHistoryRevision(value=>value+1);
          updateLiveChats(settleLiveChats(liveChatsRef.current,streamsBefore,next));
        } else pending = true;
      } catch (error) {
        if(error instanceof RemoteRequestError && error.status>=400 && error.status<500 && ![408,429].includes(error.status)){
          const push=pushRef.current;
          if(target && push?.target===target && isCurrent()){
            push.target=undefined;
            if(error.status===403 || error.status===404)openPush.current(null);
          }
          // Drop only this failed batch. Do not replay a rejected domain on every event.
          applied=true;
          return;
        }
        // Preserve visible state and retry transient snapshot failures.
        pending = true;
        if(!snapshot.signal.aborted)retryDelay = Math.min(Math.max(1000, retryDelay * 2), 15_000);
      } finally {
        if(!applied){requestedDomains.forEach(d=>domains.add(d));requestedSessions.forEach(id=>sessionIds.add(id));}
        refreshing = refreshingHosts = false;
        if(immediatePending&&isCurrent()){immediatePending=false;retryDelay=100;void refresh();}
        else if (pending && isCurrent()) schedule();
      }
    };
    let restoring:AbortController|undefined, restoreAgain=false;
    let connected=false;
    const tracking=()=>(api.mode==="preview" || connected) && !document.hidden && navigator.onLine!==false;
    const pause=()=>updateLiveChats(pauseThinking(liveChatsRef.current));
    let restoreTimer:ReturnType<typeof setTimeout>|undefined;
    const restoreStreams=(retry=0)=>{
      clearTimeout(restoreTimer);
      if(!api.activeStreams||!isCurrent())return;
      if(restoring){restoreAgain=true;return;}
      const attempt=new AbortController();restoring=attempt;
      const before=liveChatsRef.current,at=new Date().toISOString();
      void api.activeStreams(attempt.signal).then(rows=>{
        if(!isCurrent()||attempt.signal.aborted)return;
        const next=applyActiveStreams(liveChatsRef.current,before,rows,at,tracking() && !restoreAgain);
        updateLiveChats(next);
        for(const [id,chat] of next)if(!chat.closed&&chat!==before.get(id))sessionIds.add(id);
        if(sessionIds.size)schedule();
      }).catch(()=>{ /* Keep the prefix until the next snapshot. */ }).finally(()=>{
        if(restoring!==attempt)return;
        restoring=undefined;
        if(!isCurrent())return;
        if(restoreAgain){restoreAgain=false;restoreStreams();return;}
        const gaps=()=>[...liveChatsRef.current.values()].some(row=>row.gap&&!row.closed&&!row.ended);
        if(retry<3 && gaps())restoreTimer=setTimeout(()=>{
          if(gaps())restoreStreams(retry+1);
        },500*2**retry);
      });
    };
    const resync = () => {
      topics.recover();
      domains.add("nodes");
      domains.add("profile");
      domains.add("tasks");
      restoreStreams();schedule();
      setConnectorSyncVersion(value => value + 1);
      void nodeApi.resyncActive();
    };
    let streamController:AbortController|undefined;
    let lastForeground=-Infinity, immediatePending=false;
    const lost=()=>{
      connected=false;
      pause();
      setReadyAccount(undefined);
    };
    const offline=()=>{lastForeground=-Infinity;lost();};
    const disconnectStream=()=>{
      lost();
      streamController?.abort();
    };
    const restartStream=()=>{
      disconnectStream();
      const attempt=new AbortController();streamController=attempt;
      void api.subscribe!(state.account!.user_id,attempt.signal,(event)=>{
        if(attempt.signal.aborted||!isCurrent())return;
        onChange(event);
      },()=>{
        if(attempt.signal.aborted||!isCurrent())return;
        lost();
      },()=>{
        if(!attempt.signal.aborted&&isCurrent()&&navigator.onLine!==false){
          connected=true;
          setReadyAccount(state.account!.user_id);
        }
      });
    };
    // Focus moving into a child frame stays inside this window. Restarting
    // the stream on return would revoke the active preview under the pointer.
    let inFrame=false;
    const blur=()=>{inFrame=document.hasFocus() && document.activeElement instanceof HTMLIFrameElement;};
    const foreground=(event?:Event)=>{
      const internal=inFrame && event?.type==="focus";
      inFrame=false;
      if(internal)return;
      if(document.hidden){lastForeground=-Infinity;lost();return;}
      if(!isCurrent()||Date.now()-lastForeground<300)return;
      lastForeground=Date.now();
      retryDelay=100;
      clearTimeout(timer);timer=undefined;
      pending=true;domains.add("nodes");domains.add("profile");domains.add("tasks");
      // Ready shares this pending refresh; a stalled handshake must not
      // prevent foreground recovery.
      if(refreshing){immediatePending=true;snapshotController?.abort();}
      else if(api.sync)timer=setTimeout(refresh,100);
      else void refresh();
      // A visible window regaining focus still has its healthy stream.
      // After suspension or disconnect, replace even a half-open fetch.
      if(!connected || event?.type!=="focus") restartStream();
    };
    const onChange=(event?:import("./api/notifications").WorkspaceEvent)=>{
      if (!event) resync();
      else if(api.mode==="remote"&&event.user_id!==state.account!.user_id)return;
      else if (event.type==="token_usage.updated" || event.type==="cloud_storage.updated") return;
      else if (event.type.startsWith("transfer.")) {
        nodeApi.onEvent(event);
        schedule();
      }
      else if(event.type.startsWith("chat.stream.")){
        const parsed=streamEvent(event);
        if(!parsed)return;
        const previous=liveChatsRef.current,next=applyStreamEvent(previous,event,tracking());
        updateLiveChats(next);
        const current=next.get(parsed.session_id);
        const prior=previous.get(parsed.session_id);
        if(current?.ended && !prior?.ended && current.endStatus==="failed")report("failure");
        if(current?.gap && !prior?.gap || (current && !current.turn_revision && current.turn_id!==parsed.turn_id &&
          !current.retired?.includes(parsed.turn_id) && !parsed.ended))restoreStreams();
        if(event.type==="chat.stream.end"||(next!==previous&&(event.type==="chat.stream.start"||previous.get(parsed.session_id)?.turn_id!==parsed.turn_id))){
          sessionIds.add(parsed.session_id);schedule();
        }
      } else {
        if(event.type==="notice.ready"){void deliverReminder(event).catch(()=>{});return;}
        if(event.type==="notice.closed"){
          const tag=event.payload.notice_id;
          const push=pushRef.current;
          if(push&&typeof tag==="string"&&/^[a-f0-9]{32}$/.test(tag)){
            rememberNotice(push.seen,tag,"closed");
            push.notices.close(tag);
          }
          return;
        }
        if(event.resource_type==="node"||event.resource_type==="node_agent"||event.type.startsWith("node."))domains.add("nodes");
        if(event.type==="profile.updated"||event.resource_type==="profile")domains.add("profile");
        if(event.resource_type==="bot"||event.type.startsWith("bot.")){
          domains.add("bots");
          domains.add("tasks");
        }
        if (event.type==="task.updated" || event.type==="item.updated") domains.add("tasks");
        if (event.type==="worker.updated") domains.add("workers");
        if (event.type==="collaboration.updated") domains.add("collaborations");
        if (event.type === "connector.updated")
          setConnectorSyncVersion(value => value + 1);
        if (event.type === "notification.created" || event.type === "notification.updated" || event.type === "toast") {
          revision.current++;
          const payload = event.payload as NotificationToast;
          if (payload.kind === "bot.delete" && (event.type === "toast" || (event.payload.status === "pending"))) {
            const id = payload.resource_id;
            completedBotOperations.current.set(id, (completedBotOperations.current.get(id) || 0) + 1);
          }
          setState(prev => prev ? applyNotificationEvent(prev, event) : prev);
          if (event.type === "toast") {
            enqueueToast({...payload, resource_id: payload.resource_id || event.resource_id});
          }
        }
        if(event.type==="message.created" || event.type==="session.updated"){
          const id=event.type==="session.updated"?event.resource_id:event.payload.session_id;
          const owner=typeof event.payload.bot_id==="string"?event.payload.bot_id:
            typeof id==="string"?workspaceRef.current?.sessions.find(s=>s.session_id===id)?.bot_id??topics.rows.get(id)?.bot_id:undefined;
          if(event.type==="session.updated" && event.payload.operation==="delete")topics.deleted(event.resource_id);
          else if(owner)topics.invalidate(owner,event.type==="session.updated"?event.resource_id:undefined);
          if(event.type==="message.created" && event.payload.operation==="update" && typeof id==="string")
            topics.refreshProposal(id,event.resource_id);
        }
        // Durable events invalidate projections; the cursor identifies exactly
        // which domains and sessions to reload, including missed events.
        if(event.resource_type==="session")sessionIds.add(event.resource_id);
        else if(typeof event.payload.session_id==="string")sessionIds.add(event.payload.session_id);
        schedule();
      }
    };
    const resume=()=>{lastForeground=-Infinity;foreground();};
    if(pushRef.current?.target)schedule();
    restartStream();
    window.addEventListener("paico:local-host-ready",resync);
    window.addEventListener("paico:host-resume",resume);
    document.addEventListener("visibilitychange", foreground);
    window.addEventListener("online", foreground);
    window.addEventListener("offline", offline);
    window.addEventListener("pageshow", foreground);
    window.addEventListener("blur", blur);
    window.addEventListener("focus", foreground);
    return () => {
      window.removeEventListener("paico:local-host-ready",resync);
      window.removeEventListener("paico:host-resume",resume);
      schedulePush.current = undefined;
      requestDeviceSync.current = undefined;
      controller.abort();disconnectStream();snapshotController?.abort();restoring?.abort();clearTimeout(restoreTimer);
      clearTimeout(timer);
      window.removeEventListener("offline", offline);
      document.removeEventListener("visibilitychange", foreground);
      window.removeEventListener("online", foreground);
      window.removeEventListener("pageshow", foreground);
      window.removeEventListener("blur", blur);
      window.removeEventListener("focus", foreground);
    };
  }, [state?.account?.user_id,state?.offline,state?.loading,authEpoch.current]);
  useEffect(() => {
    if (page !== "nodes" || !state?.account || state.offline || !requestDeviceSync.current) return;
    requestDeviceSync.current();
  }, [page, state?.account?.user_id, state?.offline]);
  async function load(afterLogin = false, recover = false) {
    const epoch=authEpoch.current;
    setError("");
    setCallbackError(null);
    try {
      try {
        await api.auth?.completeLogin();
      } catch (e) {
        if(epoch===authEpoch.current)setCallbackError(e);
        if(afterLogin)throw e;
      }
      let data = await (recover?api.sync?.({domains:["nodes"]})??api.load():api.load(undefined,shell=>{
        if(epoch===authEpoch.current)setState(previous=>previous?.account ? previous : shell);
      }));
      if(api.seats?.blocked)return;
      if (epoch === authEpoch.current && api.mode === "remote" && !afterLogin && !data.account && api.auth?.trySilentLogin) {
        if (await api.auth.trySilentLogin()) return;
      }
      if (
        desktop &&
        api.mode === "preview" &&
        !data.nodes.some((n) => n.local)
      ) {
        const runner = await desktop.runnerStatus();
        const previewNode = data.nodes.find(n => n.node_id === runner.node_id);
        data = await api.mutate({
          type: "node.save",
          node: {
            ...previewNode,
            node_id: runner.node_id || "node-local-desktop",
            name: desktop.hostname || "本机",
            type: "device",
            device_type: "desktop",
            os_version: runner.os_version || previewNode?.os_version,
            supports_agents: true,
            supports_file_transfer: true,
            supports_terminal: true,
            supports_remote_desktop: true,
            local: true,
            online: runner.running,
            agents: previewNode?.agents || [],
          },
        });
      }
      if (afterLogin && !data.account) throw new AuthRequestError("Sign-in session expired", 400, 0, "login_context_expired", "", "/login");
      if(epoch===authEpoch.current)setState(prev=>reconcileWorkspace(prev,data));
    } catch (e) {
      if(epoch!==authEpoch.current)return;
      setState(previous=>previous?.loading ? {...previous,loading:false,offline:true} : previous);
      if(afterLogin)throw e;
      setError(cleanClientError(e,lang));
    }
  }
  function requestDeleteMember(member:Bot){
    if(!member.deleting_at)setPendingDeleteMember({id:member.bot_id,name:member.name});
  }
  const mutate: Mutate = async (action, onError) => {
    if(workspaceRef.current?.offline&&action.type!=="account.logout"){
      const message=lang==="zh"?"网络暂不可用，请在连接恢复后重试。":"Network unavailable. Try again when connected.";
      if(onError)onError(message);else noticeError(message);
      return false;
    }
    // Acknowledging what was on screen must not lock out a stop, approval
    // or send. Apply only this chat, and only if it has not changed since.
    if(action.type==="session.read" && action.through_revision!==undefined){
      const epoch=authEpoch.current;
      try {
        const next=await api.mutate(action);
        const row=next.sessions.find(s=>s.session_id===action.session_id);
        if(!row || epoch!==authEpoch.current)return false;
        setState(prev=>!prev || prev.account?.user_id!==next.account?.user_id ? prev : {...prev,
          sessions:prev.sessions.map(s=>s.session_id===row.session_id && s.bot_id===row.bot_id &&
            s.revision===action.through_revision ? row : s)});
        return true;
      } catch(error) {
        if(epoch===authEpoch.current)onError?.(cleanClientError(error,lang));
        return false;
      }
    }
    if (mutationLock.current) {
      if (action.type !== "session.read") (onError ?? noticeError)(lang === "zh" ? "上一项操作尚未完成，请重试。" : "Another operation is in progress. Try again.");
      return false;
    }
    mutationLock.current = true;
    revision.current++;
    const epoch=authEpoch.current;
    try {
      if(action.type==="account.logout" && pushRef.current) {
        const binding=pushRef.current;
        pushRef.current=undefined;binding.notices.dispose();
        await binding.presence.unregister().catch(()=>{});
      }
      const next = await api.mutate(action);
      if(epoch!==authEpoch.current)return false;
      if (action.type === "session.delete") {
        topics.deleted(action.session_id);
        localTurns.abort(action.session_id);
        const draft=drafts.byId(action.session_id);
        if(draft)drafts.remove(draft);
      } else if (action.type === "bot.delete") {
        for(const draft of drafts.values())if(draft.botId===action.bot_id)localTurns.abort(draft.draftSessionId);
        drafts.clearBot(action.bot_id);
        state?.sessions.filter(s => s.bot_id === action.bot_id).forEach(s => localTurns.abort(s.session_id));
      } else if (action.type === "account.logout") {clearDrafts();localTurns.abort();void clearUserAvatarCache();}
      lastCreatedId.current = next.created_id;
      if (action.type === "account.logout") {
        setSearchOpen(false);setTaskPanel(undefined);setMessageJump(undefined);
        nodeApi.clear();updateLiveChats(new Map());
        setBotId("");
        setSessionId(null);
        setPendingDeleteMember(undefined);
        setCreation(null);
        if (!desktop) setPanel(false);
        clearToasts();
        transferToasts.current.clear();
        setAccountProfile(undefined);setAccountCenterOpen(false);setSettingsTab(undefined);
        completedBotOperations.current.clear();
        notificationLocks.current.clear();
      }
      setState(prev => reconcileWorkspace(prev,next));
      if (taskPanel && (action.type==="task.complete" || action.type==="task.cancel")) closeTaskDetail();
      if (action.type === "pai.decide") clearToasts(action.activity_id);
      else if (action.type === "task.cancel") showToast(next.has_active_workers
        ? (lang==="zh"?"任务已取消；设备仍在执行，如需停止请前往会话或设备取消。":"Task canceled. Device runs continue. Stop them from the chat or device if needed.")
        : (lang==="zh"?"任务已取消":"Task canceled"), {tone:"success",duration:next.has_active_workers?5000:undefined});
      else if (action.type === "task.reopen") noticeSuccess(lang==="zh"?"任务已重新打开":"Task reopened");
      else if (action.type === "task.start") noticeSuccess(lang==="zh"?"任务已开始":"Task started");
      else if (action.type === "task.create") noticeSuccess(lang==="zh"?"已新建任务":"Task created");
      else if (action.type === "task.complete") noticeSuccess(lang==="zh"?"任务已完成":"Task completed");
      else if (action.type === "schedule.run") noticeSuccess(lang === "zh" ? "执行请求已受理" : "Run requested");
      else if (action.type === "session.delete") noticeSuccess(lang === "zh" ? "会话已删除" : "Chat deleted");
      else if (action.type === "schedule.delete") noticeSuccess(lang === "zh" ? "已删除定时任务" : "Scheduled task deleted");
      else if (action.type === "schedule.toggle") noticeSuccess(action.enabled ? (lang === "zh" ? "已启用" : "Enabled") : (lang === "zh" ? "已暂停" : "Paused"));
      else if (action.type === "skill.delete") noticeSuccess(lang==="zh"?"已删除技能":"Skill deleted");
      else if (action.type === "skill.save") noticeSuccess(lang==="zh"?"已保存技能":"Skill saved");
      else if (action.type === "node.agent.enable") {
        const label=next.nodes.find(n=>n.node_id===action.node_id)?.agents.find(a=>a.kind===action.engine)?.name || action.engine;
        noticeSuccess(lang==="zh" ? (action.enabled?"已启用 ":"已停用 ")+label : label+(action.enabled?" enabled":" disabled"));
      }
      else if (action.type !== "session.read" && action.type !== "session.close" && action.type !== "bot.save" && action.type !== "bot.profile" && action.type !== "bot.delete" && action.type !== "worker.decision" && action.type !== "approval.answer" && action.type !== "node.save" && action.type !== "node.rename" && action.type !== "account.logout") noticeSuccess(lang === "zh" ? "已更新" : "Updated");
      return true;
    } catch (e) {
      if(epoch!==authEpoch.current)return false;
      if(e instanceof RemoteRequestError && e.status===409)report("conflict");
      if ((action.type.startsWith("task.") && e instanceof RemoteRequestError && e.status===409) || action.type==="bot.save" || action.type==="approval.answer" || action.type==="pai.decide" || action.type === "workspace.action.answer" || action.type === "execution.confirm" || action.type === "worker.decision" || action.type === "session.retry") {
        // A skill batch can commit a prefix. Read it back before allowing a retry.
        const options=action.type.startsWith("task.")?{domains:["tasks"]}:action.type==="bot.save"?{domains:["bots","skills","tasks"]}
          :action.type==="workspace.action.answer"||action.type==="pai.decide"?{sessionIds:[action.session_id]}:undefined;
        try {
          const refreshed=await (api.sync?.(options)??api.load());
          if(epoch===authEpoch.current){
            setState(prev=>reconcileWorkspace(prev,refreshed));
            if(action.type.startsWith("task."))setTaskHistoryRevision(value=>value+1);
          }
        } catch { /* retain original failure */ }
        if (epoch!==authEpoch.current) return false;
        // An explicit expired response is authoritative even if a follow-up
        // snapshot is delayed or unavailable.
        if(action.type==="workspace.action.answer"&&e instanceof RemoteRequestError&&
          e.responseStatus==="expired")
          setState(prev=>prev?{...prev,sessions:prev.sessions.map(s=>s.session_id===action.session_id?{...s,messages:s.messages.map(m=>matchesWorkspaceAction(m,action)?{...m,card_status:"expired"}:m)}:s)}:prev);
      }
      if (action.type !== "session.read") {
        const raw = cleanClientError(e,lang);
        const paiError = action.type!=="pai.decide" ? undefined : action.kind==="pai-delete"
          ? e instanceof RemoteRequestError && e.code==="PAI_NOT_FOUND"
            ? (lang==="zh"?"该派派已不存在。":"This Pai no longer exists.")
            : e instanceof RemoteRequestError && e.status===403
            ? (lang==="zh"?"无权删除该派派。":"You no longer have permission to delete this Pai.")
            : (lang==="zh"?"删除申请未更新，请核对原卡及进行中的任务。":"Deletion not updated. Check the card and active tasks.")
          : e instanceof RemoteRequestError &&
          ["PAI_HOST_OFFLINE","HOST_AGENT_UNAVAILABLE","HOST_STORAGE_UNAVAILABLE","HOST_TIMEOUT","device_paused","DEVICE_PAUSED"].includes(e.code??"")
          ? (lang==="zh"?"设备暂不可用，请检查连接、智能体和存储后重试。":"Device unavailable. Check the connection, agent and storage, then retry.")
          : (lang==="zh"?"创建申请未更新，请核对原卡后重试。":"Could not update the request. Check the card and try again.");
        const workspaceError = action.type==="workspace.action.answer" && e instanceof RemoteRequestError && e.status===409
          ? e.responseStatus==="expired"
            ? (lang==="zh"?"配置已变化，确认卡已失效，请重新提出。":"Configuration changed. This request expired; ask again.")
            : (e.code==="ACTIVE_WORKERS_EXIST"||/ACTIVE_WORKERS_EXIST/.test(e.message))
              ? (lang==="zh"?"设备智能体仍有任务执行，请等待结束或先停止执行。":"The device agent is still running tasks. Wait for them to finish or stop them first.")
              : (lang==="zh"?"确认暂不可用，请刷新后重试。":"Confirmation is unavailable. Refresh and try again.")
          : undefined;
        const skillError = action.type==="skill.save" && action.skill.source_type==="link" && e instanceof RemoteRequestError
          ? e.status===400 ? (lang==="zh"?"请输入有效的公开 HTTPS 链接。":"Enter a valid public HTTPS URL.")
            : e.status===422 ? (lang==="zh"?"无法读取链接中的技能内容，请检查链接后重试。":"Could not read the skill at this URL. Check the link and try again.") : undefined
          : undefined;
        const taskError=action.type.startsWith("task.")&&e instanceof RemoteRequestError
            ? e.status===409?(lang==="zh"?"任务已变化，请核对最新内容后重试。":"Task changed. Check the latest details and try again.")
              : e.status===404?(lang==="zh"?"任务已不存在。":"The task no longer exists.")
                : e.status===400?(lang==="zh"?"请检查任务标题和摘要。":"Check the task title and summary."):undefined
            : undefined;
        const stage2Fallback=action.type==="task.reopen"?(lang==="zh"?"暂时无法重新打开任务，请稍后重试。":"Could not reopen the task. Try again later."):(action.type==="workspace.action.answer"||action.type.startsWith("task."))?(lang==="zh"?"暂时无法保存，请稍后重试。":"Could not save. Try again later."):undefined;
        const taskGuard=e instanceof Error&&e.message.includes("请先完成或取消仍在推进的任务")
          ? (lang==="zh"?"请先完成或取消未完成的任务。":"Complete or cancel open tasks first."):undefined;
        const safeMessage = paiError || workspaceError || taskGuard || taskError || stage2Fallback || (action.type.startsWith("schedule.") ? cleanClientError(scheduleErrorMessage(e, lang, state?.schedule_limits.max_active ?? 20),lang)
          : (raw.includes("ACTIVE_WORKERS_EXIST") || e instanceof RemoteRequestError && e.code==="ACTIVE_WORKERS_EXIST") ? (lang === "zh" ? "仍有任务正在执行，请等待完成或停止后再删除。" : "Tasks are still running. Wait for them to finish or stop them before deleting.") : skillError);
        if (onError) onError(safeMessage || (action.type === "bot.delete"
          ? (lang==="zh"?"无法删除派派，请重试。":"Could not delete the Pai. Try again.")
          : raw));
        else showToast(safeMessage || (lang==="zh"?"操作失败，请重试。":"Operation failed. Try again."),
          {tone:"error",scope:action.type==="pai.decide"?action.activity_id:undefined});
      }
      return false;
    } finally {
      mutationLock.current = false;
    }
  };
  async function cancelTask(target: string | {session:string;activities:string[]}): Promise<boolean> {
    const epoch = authEpoch.current;
    let canceled = false;
    try {
      if (typeof target==="string") {
        await api.cancelCollaboration(target);
        canceled=true;
      } else canceled=await api.cancelWorkers(target.session,target.activities)>0;
      if (epoch === authEpoch.current && canceled)
        noticeSuccess(lang === "zh" ? "已请求停止" : "Stop requested");
    } catch (e) {
      if (epoch === authEpoch.current) {
        const ended = e instanceof RemoteRequestError && (e.status === 404 || e.status === 409);
        noticeError(ended ? (lang === "zh" ? "任务已结束或不存在。" : "The task has already ended or no longer exists.")
          : (lang === "zh" ? "无法取消任务，请重试。" : "Could not cancel the task. Try again."));
      }
    }
    // Cancellation is independent of the composer and other pending writes.
    // Refresh on demand; the notification stream will reconcile concurrent writes.
    if (epoch === authEpoch.current && !mutationLock.current) {
      const requestRevision = ++revision.current;
      try {
        const next = await (api.sync?.()??api.load());
        if (epoch === authEpoch.current && requestRevision === revision.current && !mutationLock.current)
          setState(prev => reconcileWorkspace(prev, next));
      } catch { /* the workspace notification stream also resyncs */ }
    }
    return canceled && epoch === authEpoch.current;
  }
  function markBotDeleting(id: string, before: number) {
    for(const draft of drafts.values())if(draft.botId===id)localTurns.abort(draft.draftSessionId);
    drafts.clearBot(id);
    // Completion may reach SSE even before the 202 response arrives.
    if ((completedBotOperations.current.get(id) || 0) !== before) return;
    revision.current++;
    setState(prev => prev ? {...prev, bots: prev.bots.map(b => b.bot_id === id ? {...b, deleting_at: b.deleting_at || new Date().toISOString()} : b)} : prev);
  }
  async function notificationAction(notification: UserNotification, action: "retry" | "dismiss") {
    if (notificationLocks.current.has(notification.id)) return;
    notificationLocks.current.add(notification.id);
    const epoch = authEpoch.current;
    const before = completedBotOperations.current.get(notification.resource_id) || 0;
    try {
      if (action === "retry" && api.retryNotification) {
        await api.retryNotification(notification.id);
        if (epoch === authEpoch.current && notification.kind === "bot.delete") markBotDeleting(notification.resource_id, before);
      } else if (action === "dismiss" && api.dismissNotification) {
        const dismissed = await api.dismissNotification(notification.id);
        if (epoch === authEpoch.current) {
          revision.current++;
          setState(prev => prev ? {...prev, notifications: updatePendingNotifications(prev.notifications || [], dismissed)} : prev);
        }
      } else {
        throw Error(lang === "zh" ? "操作暂不可用" : "Action unavailable");
      }
    } finally {
      if (epoch === authEpoch.current) notificationLocks.current.delete(notification.id);
    }
  }
  const bot =
    state?.bots.find((b) => b.bot_id === botId) ||
    state?.bots.find((b) => b.kind === "secretary") ||
    state?.bots[0];
  useEffect(() => {
    if (!desktop) setPanel(false);
  }, [bot?.bot_id]);
  const waitingCollaborations = new Set<string>();
  const backgroundSessions = new Set<string>();
  const latestReceipts = new Map<string, number>();
  for (const order of state?.collaborations ?? []) {
    if (order.status === "waiting_user") {
      if (order.expect_reply !== false) waitingCollaborations.add(order.origin_session_id);
      waitingCollaborations.add(order.target_session_id);
    } else if (order.status === "queued" || order.status === "running") {
      if (order.expect_reply !== false) backgroundSessions.add(order.origin_session_id);
      backgroundSessions.add(order.target_session_id);
    } else if (order.expect_reply !== false && order.completed_at && (order.status === "completed" || order.status === "failed")) {
      const last = latestReceipts.get(order.origin_session_id) ?? 0;
      latestReceipts.set(order.origin_session_id, Math.max(last, Date.parse(order.completed_at)));
    }
  }
  const topics=useTopicDirectory(api.topics,state,authEpoch,
    JSON.stringify([page,bot?.bot_id,sessionId,drawer,mobile&&panel,searchOpen,taskPanel?.task.id,settingsTab,accountCenterOpen]),
    page==="bots" && !bot?.deleting_at && (!bot?.setup_status || bot.setup_status==="ready")?bot?.bot_id:undefined,
    sessionId,(id,owner,proposal)=>{
      selectSession(id,owner);
      if(proposal)setMessageJump({sessionId:id,messageId:proposal});
    });
  useLayoutEffect(()=>{
    if(!mediaCache)return;
    if(!state?.account){mediaCache.reset();return;}
    if(state.loading || state.offline){
      if(!mediaCache.ownedBy(state.account.user_id))mediaCache.reset();
      return;
    }
    void mediaCache.bind(state.account.user_id,state.sessions,gateway,
      new Set(state.nodes.filter(n=>n.owned!==false).map(n=>n.node_id)));
  },[state?.account?.user_id,state?.sessions,state?.nodes,state?.loading,state?.offline]);
  const allSessions=topics.sessions.map(s=>{
    const active = visibleChat(liveChats, s) ?? localTurns.pending(s.session_id);
    // A receipt refresh and the workers list can land in either order.
    // A server activity snapshot has already reconciled both for this session.
    if(s.runtime_activity)return active ? {...s,replying:true,status:"running" as const} : s;
    const waiting = waitingCollaborations.has(s.session_id);
    const background = backgroundSessions.has(s.session_id) || sessionWorkers(s, state?.workers || []).some(w => isActiveWorker(w.status));
    const unread = s.unread_count > 0 && (latestReceipts.get(s.session_id) ?? 0) > (s.last_read_at ? Date.parse(s.last_read_at) : 0);
    if (!waiting && !background && !active && !unread) return s;
    return {...s, collaboration_needs_you: waiting, collaboration_unread: unread, background_running: background,
      ...(active ? {replying: true, status: "running" as const} : {})};
  });
  const sessions = recentSessions(allSessions.filter(s => s.bot_id === bot?.bot_id));
  const byId=new Map(allSessions.map(s=>[s.session_id,s]));
  const mains=new Map<string,Session[]>();
  for(const row of allSessions)if(row.is_main){
    const entries=mains.get(row.bot_id)??[];
    entries.push(row);
    mains.set(row.bot_id,entries);
  }
  const mainFor=(id:string)=>{
    const key=topics.mains.get(id);
    const rows=mains.get(id)??[];
    return mainSession(key?rows.filter(row=>row.session_id===key):rows,id);
  };
  const sidebarRows=(state?.bots??[]).flatMap(({bot_id})=>{
    const main=mainFor(bot_id);
    const active=(topics.recent.get(bot_id)??[]).map(id=>byId.get(id)).filter((s):s is Session=>
      !!s && s.bot_id===bot_id && s.topic_status==="active" && s.is_main===false && !s.deleting_at);
    return main?[main,...active]:[];
  });
  const selectedSession = sessions.find((s) => s.session_id === sessionId);
  const activeDraft=bot&&sessionId?drafts.byId(sessionId):undefined;
  const draftSession=activeDraft&&activeDraft.botId===bot?.bot_id?(selectedSession??activeDraft.session):undefined;
  const main=bot && mainFor(bot.bot_id);
  const settingUp=!!bot?.setup_status && bot.setup_status!=="ready";
  const yieldSidebar = !mobile && compactChat && panel && !!bot && !settingUp;
  const sidebarOpen = sidebarPinned && !yieldSidebar;
  const tail = settingUp ? undefined : sessionId === null ? main : selectedSession??draftSession;
  const session = tail?.historyFocus
    ? {...tail,messages:tail.historyFocus.messages,next_before_cursor:tail.historyFocus.before,history_pending:false}
    : tail;
  const inHistory = !!session && (!!session.historyFocus || session.history_pending || readingEarlier===session.session_id);
  const loadHistory = async (history:NonNullable<import("./api/models").WorkspaceSyncOptions["history"]>,signal?:AbortSignal) => {
    if(history.latest)setMessageJump(undefined);
    const epoch=authEpoch.current;
    try {
      if(!api.sync){
        if(history.through)throw new RemoteRequestError("Message unavailable",404);
        return;
      }
      const next=await api.sync({history,signal});
      if(epoch===authEpoch.current && !signal?.aborted)setState(prev=>reconcileWorkspace(prev,next));
    } catch(error) {
      if(epoch!==authEpoch.current || signal?.aborted)return;
      if(history.through)setMessageJump(current=>current?.sessionId===history.id && current.messageId===history.through ? undefined : current);
      noticeError(history.through && error instanceof RemoteRequestError && [403,404].includes(error.status)
        ? lang==="zh"?"找不到这条消息":"Message unavailable" : cleanClientError(error,lang));
    }
  };
  useEffect(()=>{
    if(page!=="bots" || !session)return;
    const id=session.session_id;
    if(messageJump?.sessionId===id && !session.messages.some(m=>m.message_id===messageJump.messageId)){
      const request=new AbortController();
      void loadHistory({id,through:messageJump.messageId},request.signal);
      return ()=>request.abort();
    }
    if(session.history_pending)void loadHistory({id});
  },[page,session?.session_id,session?.history_pending,messageJump]);
  useEffect(()=>{
    if(composerFocus && (page!=="bots" || draftSession?.session_id!==composerFocus.targetSessionID))
      setComposerFocus(undefined);
  },[composerFocus,page,draftSession?.session_id]);
  // Durable transcript rows win over optimistic display immediately, not
  // when the potentially long-running original synchronous POST returns.
  useEffect(()=>{if(state)localTurns.observe(state.sessions);},[state]);
  const outbox = session && !session.historyFocus ? localTurns.visible(session) : [];
  const visibleStream = conversationReply(liveChats, session);
  useEffect(() => {
    if (!state?.account) return;
    if(botId && !state.bots.some(b=>b.bot_id===botId)) {
      setBotId("");
      setSessionId(null);
      setPanel(false);
      setTaskPanel(current=>current?.chat?undefined:current);
      setMessageJump(undefined);
    } else if (sessionId===null && session && creation!=="bot") {
      setSessionId(session.session_id);
    } else if(sessionId && !selectedSession && !draftSession) {
      setSessionId(null);
    }
  },[state,botId,sessionId,selectedSession,session?.session_id,creation,draftSession]);
  useEffect(() => {
    if (
      !session ||
      !session.unread_count || inHistory || taskPanel ||
      page !== "bots" ||
      drawer || searchOpen || railCovered || (mobile && panel) ||
      !documentVisible ||
      visibleStream?.session_id === session.session_id
    )
      return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      if (cancelled || !canReadChat()) return;
      if (session.revision===undefined && mutationLock.current) {
        timer = setTimeout(read, 150);
        return;
      }
      if (
        !(await mutate({
          type: "session.read",
          session_id: session.session_id,
          ...(session.revision===undefined ? {} : {through_revision:session.revision}),
        })) &&
        !cancelled
      )
        timer = setTimeout(read, 3000);
    };
    // Let the selected transcript render before clearing its badge.
    timer = setTimeout(read, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [
    session?.session_id,
    session?.unread_count, session?.revision, inHistory, taskPanel,
    session?.last_message_at,
    page,
    drawer, searchOpen, railCovered, mobile, panel,
    documentVisible,
    visibleStream?.session_id,
  ]);
  const personalSkills = state?.skills.filter(s=>s.builtin!==true) || [];
  const currentSkill = personalSkills.find(s=>s.skill_id===selected.skills);
  const nodesByName = useMemo(() => {
    const collator = new Intl.Collator(lang,{numeric:true});
    return (state?.nodes || []).filter(node => node.device_type !== "browser" && !node.ephemeral && node.owned !== false && !node.node_id.startsWith("browser-")).sort((a,b) =>
      Number(b.type==="cloud")-Number(a.type==="cloud") || collator.compare(nodeListName(a,lang),nodeListName(b,lang)) || a.node_id.localeCompare(b.node_id));
  }, [state?.nodes,lang]);
  const currentNode = nodesByName.find(n => n.node_id === selected.nodes) || nodesByName[0];
  const switchPage = (p: Page) => {
    chatBack.current=null;
    setMessageJump(undefined);
    setSearchOpen(false);
    setPage(p);
    setDrawer(false);
    if (!desktop) setPanel(false);
    setRailMenu(undefined);
  };
  const select = (p: Page, id: string) => {
    setMessageJump(undefined);
    setSelected((s) => ({ ...s, [p]: id }));
    setPage(p);
    setDrawer(false);
    if (!desktop) setPanel(false);
  };
  const selectSession = (id: string, owner = allSessions.find(s => s.session_id === id)?.bot_id) => {
    setMessageJump(undefined);
    if (owner) setBotId(owner);
    setSessionId(id);
    setPage("bots");
    setDrawer(false);
    if (closePanelOnSelection) setPanel(false);
  };
  openPush.current = target=>{
    pendingTaskChat.current?.abort();
    setTaskPanel(undefined);setSearchOpen(false);
    setAccountCenterOpen(false);setSettingsTab(undefined);setRailMenu(undefined);
    if(target)selectSession(target.session,target.bot);
    else {setPage("bots");setBotId("");setSessionId("");setDrawer(false);}
  };
  async function readTask(ref:string|{code:string},signal:AbortSignal,chat?:ChatTaskSource,activityId?:string) {
    const epoch=authEpoch.current, account=state?.account?.user_id;
    const task=typeof ref==="string"
      ? (await api.listWorkspaceTasks(signal,ref)).tasks.find(t=>t.id===ref)
      : (await api.listWorkspaceTasks(signal,undefined,ref.code)).tasks.find(t=>t.code===ref.code);
    signal.throwIfAborted();
    if (!account || epoch!==authEpoch.current || account!==workspaceRef.current?.account?.user_id)
      throw new DOMException("Account changed","AbortError");
    if (!task || (activityId && !handoffActivity(task,activityId))) throw new RemoteRequestError("Missing task",404);
    setTaskPanel({account,task,chat,activityId,revision:taskHistoryRevision});
  }
  function openChatTask(ref:string|{code:string}) {
    pendingTaskChat.current?.abort();
    const account=state?.account?.user_id;
    const task=state?.tasks.find(t=>typeof ref==="string"?t.id===ref:t.code===ref.code);
    const chat=typeof ref==="string"?"activity":"message";
    if(task && account) return setTaskPanel({account,task,chat,revision:taskHistoryRevision});
    const request=new AbortController();
    pendingTaskChat.current=request;
    void readTask(ref,request.signal,chat).catch(error=>{
      if(request.signal.aborted || error?.name==="AbortError") return;
      noticeError(typeof ref==="string" ? cleanClientError(error,lang) :
        lang==="zh"?"任务不存在或无法查看":"Task not found or unavailable");
    });
  }
  async function navigateSearchHit(hit: SearchHit, signal: AbortSignal) {
    const epoch = authEpoch.current, account = state?.account?.user_id;
    // The forced snapshot refresh includes complete transcripts, even beyond
    // the sidebar shortcuts or a closed connector. Revalidate against
    // the owner's current projection on every click; never create a chat.
    if (hit.group === "tasks") return readTask(hit.item.id,signal);
    const options = {domains:["bots"], sessionIds:[hit.item.session_id], signal};
    let next = await (api.sync?.(options) ?? api.load(signal));
    if (api.sync) {
      const id=hit.item.session_id, row=next.sessions.find(s=>s.session_id===id);
      const through=hit.group==="messages"?hit.item.message_id:undefined;
      if(row && (row.history_pending || through && !(row.historyFocus?.messages??row.messages).some(m=>m.message_id===through)))
        next=await api.sync({history:{id,through},signal});
    }
    signal.throwIfAborted();
    if (epoch !== authEpoch.current || account !== workspaceRef.current?.account?.user_id || account !== next.account?.user_id)
      throw new DOMException("Account changed", "AbortError");
    if (next.offline) throw Error("Network unavailable");
    setState(previous => reconcileWorkspace(previous, next));
    const item = hit.item;
    const original = next.sessions.find(s => s.session_id === item.session_id && s.bot_id === item.bot_id && !s.deleting_at);
    if (!original || !next.bots.some(b => b.bot_id === item.bot_id && !b.deleting_at) ||
        (hit.group === "messages" && !(original.historyFocus?.messages??original.messages).some(m => m.message_id === hit.item.message_id)))
      throw new RemoteRequestError("Missing chat or message", 404);
    selectSession(item.session_id, item.bot_id);
    if(mobile)chatBack.current="search";
    if (hit.group === "messages") setMessageJump({sessionId:item.session_id, messageId:hit.item.message_id});
  }
  const viewedSession = page === "bots" && !inHistory && !railCovered && !searchOpen && !taskPanel && !state?.offline && !(mobile && (drawer || panel))
    ? session?.session_id ?? null : null;
  visibleChatRef.current = viewedSession;
  useEffect(()=>displayChat(viewedSession,setDocumentVisible),[viewedSession,state?.account?.user_id]);
  useEffect(()=>setTaskPanel(current=>current?.chat?undefined:current),[sessionId,page]);
  const hit=taskPanel?.account===state?.account?.user_id ? taskPanel?.task : undefined;
  const taskDetail=hit && (state?.tasks.find(t=>t.id===hit.id && (t.version??0)>=(hit.version??0)) ?? hit);
  const closeTaskDetail=()=>{pendingTaskChat.current?.abort();setTaskPanel(undefined);if(!taskPanel?.chat)setSearchOpen(true);};
  useEffect(()=>{
    // Closed tasks disappear from the active projection. A fresh by-ID read
    // also covers edits in history and revocations while the drawer is open.
    if (taskPanel?.activityId && taskDetail && (state?.offline || !handoffActivity(taskDetail,taskPanel.activityId))) {
      setTaskPanel(undefined);
      return;
    }
    if(!hit || !taskPanel || taskPanel.revision===taskHistoryRevision || taskDetail!==hit) return;
    const request=new AbortController();
    void readTask(hit.id,request.signal,taskPanel.chat,taskPanel.activityId).catch(error=>{
      if(request.signal.aborted)return;
      closeTaskDetail();
      noticeError(error instanceof RemoteRequestError && [403,404].includes(error.status)
        ? (lang==="zh"?"此内容已删除或不可访问。":"This item is no longer available.")
        : cleanClientError(error,lang));
    });
    return ()=>request.abort();
  },[hit,taskDetail,taskPanel,taskHistoryRevision,state?.offline]);
  const openTaskChat = async (owner: string, id: string, activity?:Partial<import("./api/models").TaskActivity>) => {
    const jump=(sessions:Workspace["sessions"])=>{
      const messages=sessions.find(s=>s.session_id===id)?.messages??[];
      const match=activity&&messages.find(m=>m.task_card?.id===activity.id||m.question_card?.activity_id===activity.id||m.question_card?.collaboration?.id===activity.id||m.message_id===activity.id);
      const messageId=activity?.message_id||match?.message_id;
      setTaskPanel(undefined);
      if(page!=="bots"||session?.session_id!==id) selectSession(id,owner);
      if(messageId)setMessageJump({sessionId:id,messageId});
    };
    pendingTaskChat.current?.abort();
    if (allSessions.some(s => s.session_id === id && s.bot_id === owner)) {
      jump(allSessions);
      return;
    }
    const request = new AbortController();
    pendingTaskChat.current = request;
    const epoch = authEpoch.current;
    const isCurrent = () => !request.signal.aborted && epoch === authEpoch.current;
    try {
      const next = await (api.sync?.({sessionIds:[id], signal:request.signal}) ?? api.load(request.signal));
      if (!isCurrent()) return;
      if (!next.sessions.some(s => s.session_id === id && s.bot_id === owner)) throw Error("Missing chat");
      setState(previous => reconcileWorkspace(previous, next));
      jump(next.sessions);
    } catch {
      if (isCurrent()) noticeError(lang === "zh" ? "会话暂不可用，请稍后重试。" : "Chat unavailable. Try again later.");
    } finally {
      if (pendingTaskChat.current === request) pendingTaskChat.current = null;
    }
  };
  async function openConnectorSession(id: string) {
    const epoch = authEpoch.current;
    const next = await (api.sync?.({sessionIds:[id]})??api.load());
    if (epoch !== authEpoch.current || !next.sessions.some(s => s.session_id === id && s.bot_id === bot?.bot_id)) return false;
    setState(previous => reconcileWorkspace(previous, next));
    selectSession(id);
    return true;
  }
  function openMain(forBot=bot) {
    if(!forBot || forBot.deleting_at)return;
    const id=forBot.bot_id;
    const target=mainFor(id);
    if(target)selectSession(target.session_id,id);
    else {
      setBotId(id);setSessionId(null);switchPage("bots");
      if(topics.failures.has(id))topics.invalidate(id);
    }
  }
  async function prepareAttachmentSession(draft:ChatDraft) {
    if(draft.prepared)return draft.prepared;
    if(draft.preparing)return draft.preparing;
    const epoch=authEpoch.current;
    const promise=api.prepareSession(draft.botId,draft.draftSessionId).then(row=>{
      if(epoch!==authEpoch.current||!drafts.isCurrent(draft))throw new DOMException("草稿已关闭","AbortError");
      if(row.session_id!==draft.draftSessionId||row.bot_id!==draft.botId)throw Error("Invalid session receipt");
      drafts.update(draft,{prepared:row});
      return row;
    }).finally(()=>drafts.update(draft,{preparing:undefined}));
    drafts.update(draft,{preparing:promise,preparationAttempted:true});
    return promise;
  }
  async function uploadFiles(files: File[]) {
    if(!bot||!state?.account||!session||topicReadOnly(session)||!files.length||activeDraft?.submitting)return;
    const epoch=authEpoch.current;
    const id=session.session_id,scope={user_id:state.account.user_id,bot_id:bot.bot_id,session_id:id};
    const draft=draftSession?activeDraft:undefined;
    if(draft?.clientMessageId&&!draft.prepared){
      // An uncertain first text admission must be reconciled or retried
      // before reserving its ID for another operation.
      showToast(lang==="zh"?"请先重试发送上一条消息。":"Retry the previous send first.");
      return;
    }
    const host=state.nodes.find(n=>n.node_id===bot.host_node_id && n.owned && !n.ephemeral);
    if(!host || !host.online) {
      noticeError(lang==="zh"?"派派所在电脑已离线，无法发送附件。":"This Pai’s computer is offline. Cannot send attachments.");
      return;
    }
    const images=host.type==="cloud"?files:files.filter(isChatImage);
    const documents=host.type==="cloud"?[]:files.filter(file=>!isChatImage(file));
    const prepare=draft?()=>prepareAttachmentSession(draft):undefined;
    const slot=drafts.localFiles(id);
    if(images.length)await attachmentDrafts.add(images,{...scope,target_node_id:host.node_id},prepare,draft?attachment=>{
      if(epoch!==authEpoch.current||!workspaceRef.current?.bots.some(b=>b.bot_id===scope.bot_id&&!b.deleting_at))return;
      const shell=draft.prepared;
      if(!shell)return;
      revision.current++;
      setState(previous=>{
        if(!previous||previous.account?.user_id!==scope.user_id)return previous;
        const durable=previous.sessions.find(row=>row.session_id===id);
        const row=durable??shell;
        if(row.messages.some(m=>m.attachments?.some(a=>a.id===attachment.id))||row.draft_attachments?.some(a=>a.id===attachment.id))return previous;
        return mergeChatReceipt(previous,{...row,draft_attachments:[...(row.draft_attachments||[]),attachment]});
      });
    }:undefined);
    if(!documents.length)return;
    if(slot.files.length+documents.length>maxLocalFiles) {
      noticeError(lang==="zh"?"每条消息最多添加 10 个文件或文件夹。":"Add up to 10 files or folders per message.");
      return;
    }
    // A failed transfer must not discard previously completed references.
    const finishUpload = slot.beginUpload();
    if (draft) drafts.update(draft, {uploadingFiles:true});
    try {
      for (const file of documents) {
        if (epoch!==authEpoch.current || draft && !drafts.isCurrent(draft)) return;
        const ref=await uploadDeviceFile(file,{state,lang,transfers:nodeApi,bot_id:scope.bot_id,session_id:id,prepare});
        if(epoch!==authEpoch.current||slot.add([ref])===undefined)return;
      }
    } catch (cause) {
      // uploadDeviceFile translates failures before returning to the workspace.
      if (epoch===authEpoch.current) noticeError(cleanClientError(cause,lang));
    } finally {
      finishUpload();
      if (draft) drafts.update(draft, {uploadingFiles:false});
    }
  }
  async function send(
    content: string,
    agent_id: string,
    dispatch?: boolean,
    attachments: Attachment[] = [],
    delivery: "queue" | "interrupt" | "enqueue" = "queue",
    localFiles: LocalFileRef[] = [],
  ) {
    if (!bot || !session || state?.offline) return false;
    if(session.historyFocus)void loadHistory({id:session.session_id,latest:true});
    return sendTo({bot,session,draft:draftSession?activeDraft:undefined},content,agent_id,dispatch,attachments,delivery,localFiles);
  }
  function chatConflict(code?:string) {
    if(code==="TURN_CHANGED")return lang==="zh"?"当前轮次已变化，请确认后重试。":"The active turn changed. Check the chat and try again.";
    if(code==="TOPIC_ARCHIVED")return lang==="zh"?"话题已归档，请先恢复话题。":"This topic is archived. Restore it first.";
  }
  async function sendTo(
    {bot,session,draft}:{bot:Bot;session:Session;draft?:ChatDraft},
    content:string,
    agent_id:string,
    dispatch?:boolean,
    attachments:Attachment[]=[],
    delivery:"queue"|"interrupt"|"enqueue"="queue",
    localFiles:LocalFileRef[]=[],
    retry?:LocalTurn,
  ) {
    const id = session.session_id;
    if(!canSubmitChat(api.hosts?.confirmed,bot.bot_id))return false;
    if(topicReadOnly(session)||session.closed_at||session.deleting_at||bot.deleting_at||draft?.submitting||draft?.preparing||draft&&!retry&&localTurns.has(id))return false;
    const composer=drafts.composer(id);
    const reply=retry ? retry.reply : draft ? undefined : composer.reply;
    if(reply && !replySource(session,reply)){
      noticeError(lang==="zh"?"引用已变化，请重新选择。":"The original changed. Select it again.");
      return false;
    }
    const replyKey=!retry && reply ? composer.replyKey(JSON.stringify([content,attachments.map(a=>a.id),localFiles,delivery])) : undefined;
    const lazySession=retry?.lazySession ?? Boolean(draft&&!draft.preparationAttempted&&!draft.prepared);
    const turn = localTurns.begin({bot_id:bot.bot_id,session_id:id,lazySession,content,attachments,
      turn_id:delivery==="interrupt" ? visibleStream?.turn_id || session.active_turn_id || undefined : undefined,
      local_files:localFiles,agent_id,dispatch,delivery,reply},retry,replyKey);
    if(!turn)return false;
    const {controller,clientMessageId} = turn;
    const originalText = draft?.text;
    const settle=draft?undefined:composer.takeText(retry?.clientMessageId);
    if(draft)drafts.update(draft,{submitting:true,clientMessageId,...(!retry?{text:""}:{})});
    const epoch = authEpoch.current;
    let receiptRevision=++revision.current,observedBeforeReceipt=false;
    try {
      if (!retry && !draft && !dispatch && !agent_id && !reply && content.trim() && api.canvas && state?.account) {
        try { turn.canvas=await api.canvas(state.account.user_id,id)?.state.freeze(clientMessageId); }
        catch {
          settle?.(false);
          noticeError(lang==="zh"?"作品状态未确认，请检查后再发。":"Check the artifact state before sending.");
          return false;
        }
        if (controller.signal.aborted || epoch!==authEpoch.current) { turn.canvas?.release(); return false; }
      }
      if(navigator.onLine===false){
        localTurns.fail(turn,"offline");
        return true;
      }
      // A valid file selection may have reserved an empty server shell even
      // if its upload failed. Reuse that exact ID conventionally.
      if(!lazySession && draft?.preparationAttempted&&!draft.prepared)await prepareAttachmentSession(draft);
      if(controller.signal.aborted||epoch!==authEpoch.current||workspaceRef.current?.account?.user_id!==state?.account?.user_id)return false;
      const sent = await api.send(
        {
          ...(lazySession?{new_session_id:id,bot_id:bot.bot_id}:{session_id:id,bot_id:bot.bot_id}),client_message_id:clientMessageId,
          content, agent_id, dispatch, delivery, turn_id:turn.turn_id, reply, canvas:turn.canvas,
          signal:controller.signal, attachment_ids:attachments.map(a=>a.id),
          ...(localFiles.length?{local_files:localFiles}:{}),
          onAccepted(message, authoritative) {
            if(controller.signal.aborted||epoch!==authEpoch.current||authoritative.session_id!==id||authoritative.bot_id!==bot.bot_id||
                workspaceRef.current?.account?.user_id!==state?.account?.user_id||!workspaceRef.current?.bots.some(b=>b.bot_id===bot.bot_id&&!b.deleting_at))return;
            observedBeforeReceipt=!!turn.accepted;
            localTurns.accepted(turn,message);
            if (turn.canvas && !turn.accepted) throw Error("Invalid canvas acknowledgement");
            attachmentDrafts.consume(attachments);
            // A snapshot that began before the receipt must not undo it.
            receiptRevision=++revision.current;
            if(draft)promoteDraft(id);
            const previousStream=liveChatsRef.current.get(id);
            if(delivery==="interrupt"&&message.status!=="queued"&&previousStream&&previousStream.turn_id===session.active_turn_id&&
              previousStream.turn_id!==authoritative.active_turn_id) {
              const next=new Map(liveChatsRef.current);
              next.set(id,{...previousStream,text:"",closed:true,ended:true,gap:false});
              updateLiveChats(next);
            }
            // A queue acknowledgement is itself a durable receipt. Merge by its real ID, without
            // discarding older messages, cards, or a later SSE snapshot.
            setState(prev=>{
              if(!prev||prev.account?.user_id!==state?.account?.user_id||!prev.bots.some(b=>b.bot_id===bot.bot_id&&!b.deleting_at))return prev;
              const previousDrafts=prev.sessions.find(s=>s.session_id===id)?.draft_attachments??[];
              const unbound=new Map([...previousDrafts,...(authoritative.draft_attachments??[])].map(a=>[a.id,a]));
              attachments.forEach(a=>unbound.delete(a.id));
              return mergeChatReceipt(prev,{...authoritative,draft_attachments:[...unbound.values()]},message);
            });
          },
        }, () => {},
      );
      if (!controller.signal.aborted&&epoch===authEpoch.current&&workspaceRef.current?.account?.user_id===state?.account?.user_id&&workspaceRef.current?.bots.some(b=>b.bot_id===bot.bot_id&&!b.deleting_at)) {
        localTurns.observe(sent.sessions);
        if (turn.canvas && !turn.accepted) throw Error("Missing canvas receipt");
        // A late first receipt cannot replace a newer SSE snapshot or the
        // user's selected chat. Its own authoritative row was merged above.
        if((!observedBeforeReceipt&&receiptRevision===revision.current)||!turn.accepted){
          setState(prev => reconcileWorkspace(prev,sent.offline&&turn.accepted&&prev?{...prev,offline:true}:sent));
          updateLiveChats(settleLiveChats(liveChatsRef.current,new Map(),sent));
        }
        if(draft&&turn.accepted)promoteDraft(id);
        attachmentDrafts.consume(attachments);
      }
      return !controller.signal.aborted&&epoch===authEpoch.current;
    } catch (e) {
      if (controller.signal.aborted||epoch!==authEpoch.current||workspaceRef.current?.account?.user_id!==state?.account?.user_id||
        !workspaceRef.current?.bots.some(b=>b.bot_id===bot.bot_id&&!b.deleting_at)) return true;
      if (turn.accepted) return true;
      if(e instanceof RemoteRequestError && e.status===409 && e.code==="PAI_HOST_OFFLINE" && !e.message_id){
        localTurns.fail(turn,"hostOffline");
        return true;
      }
      // A lost response is not evidence of a failed admission. Look for
      // the exact intent, even if this was the first send in a new session.
      const rejected=e instanceof RemoteRequestError&&e.status>=400&&e.status<500&&![408,429,499].includes(e.status);
      try {
        const signal=AbortSignal.any([controller.signal,AbortSignal.timeout(5000)]);
        if (turn.canvas && rejected && state?.account) {
          const client=api.canvas?.(state.account.user_id,id);
          if ([403,404,410].includes(e.status)) client?.dispose?.();
          else if (e.status===409) client?.refresh?.();
        }
        const admission=rejected?undefined:{session,key:clientMessageId,quote:reply?.id,...(turn.canvas?{
          onCanvasReceipt:(row:Message)=>{
            if(!controller.signal.aborted && epoch===authEpoch.current)localTurns.accepted(turn,row);
          }
        }:{})};
        const refreshed=await (api.sync?.({sessionIds:[id],domains:reply?["tasks"]:undefined,signal,admission})??api.load(signal));
        if(turn.accepted||controller.signal.aborted||epoch!==authEpoch.current||workspaceRef.current?.account?.user_id!==state?.account?.user_id)return true;
        localTurns.observe(refreshed.sessions);
        setState(prev => reconcileWorkspace(prev,refreshed.offline&&turn.accepted&&prev?{...prev,offline:true}:refreshed));
        updateLiveChats(settleLiveChats(liveChatsRef.current,new Map(),refreshed));
      } catch { /* preserve last known authoritative state */ }
      if(controller.signal.aborted||epoch!==authEpoch.current)return true;
      if(turn.accepted||(!turn.canvas&&e instanceof RemoteRequestError&&e.message_id)){
        if(draft&&turn.accepted)promoteDraft(id);
        attachmentDrafts.consume(attachments);return true;
      }
      if(!rejected){
        report("silent");
        localTurns.fail(turn);
        return true; // The outbox now owns the text and all references.
      }
      report(e.status===409?"conflict":"failure");
      // Only an untouched composer can take the whole rejected intent back.
      const files=drafts.localFiles(id);
      const reserved=localTurns.reservedAttachments(id);
      const changed=files.files.length || attachmentDrafts.hasOtherFiles(id,reserved);
      const current=drafts.composer(id);
      const emptyRetry=retry && !reply && !current.read() && !current.reply;
      if(!changed && (draft ? !draft.text : settle?.(false) || emptyRetry)){
        if(draft)drafts.update(draft,{clientMessageId:undefined,text:originalText||content});
        else if(emptyRetry)current.setText(content);
        if(retry)files.add(localFiles);
      }else localTurns.fail(turn,"rejected");
      const {code}=e;
      const hint=chatConflict(code)??quotaErrorMessage(code,lang)??attachmentErrorMessage(code,lang);
      noticeError(hint??(code === "APPROVAL_EXPIRED" || code === "SESSION_ENGINE_UNAVAILABLE" || code === "HOST_AGENT_UNAVAILABLE" || code === "SESSION_CLOSED"
        ? cleanClientError(e,lang)
        : e.status===409 ? (lang==="zh"?"消息未发送，请核对会话和内容。":"Message not sent. Check the conversation and content.")
        : (lang === "zh" ? "消息未发送，请检查内容和附件后重试。" : "Check the message and attachments, then try again.")));
      return !!turn.failed;
    } finally {
      // Ambiguous replies retain their original key for manual retry or a late SSE.
      settle?.(!reply||!turn.failed||turn.failed==="rejected"||!!turn.accepted);
      if(draft)drafts.update(draft,{submitting:false});
      if(!turn.failed)localTurns.finish(turn);
    }
  }
  function retryLocal(turn:LocalTurn) {
    if(!session||!bot||session.session_id!==turn.session_id||turn.bot_id!==bot.bot_id||!turn.failed)return;
    if(state?.offline||navigator.onLine===false){
      noticeError(lang==="zh"?"网络未连接，请联网后重发。":"You’re offline. Reconnect before resending.");
      return;
    }
    if(topicReadOnly(session)||session.closed_at||session.deleting_at||bot.deleting_at){
      noticeError(lang==="zh"?"当前会话无法发送消息。":"You can’t send messages in this conversation.");
      return;
    }
    void sendTo({bot,session,draft:drafts.byId(turn.session_id)},turn.content,turn.agent_id,turn.dispatch,
      turn.attachments,turn.delivery,turn.local_files,turn);
  }
  async function chatOperation(action: Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) {
    if(workspaceRef.current?.offline)return false;
    const epoch=authEpoch.current, before=liveChatsRef.current;
    const id=action.session_id;
    let deleted=false;
    try {
      revision.current++;
      let next:Workspace;
      if(action.type==="session.queue.cancel"){
        const session=workspaceRef.current?.sessions.find(s=>s.session_id===id);
        const message=session?.messages.find(m=>m.message_id===action.message_id);
        if(!session || message?.status!=="queued" || message.source?.kind==="collaboration")return false;
        const draft=drafts.composer(id);
        const original=()=>epoch===authEpoch.current && workspaceRef.current?.sessions.find(s=>
          s.session_id===id && s.bot_id===session.bot_id && !s.deleting_at &&
          s.created_at===session.created_at && s.history_cleared_through===session.history_cleared_through);
        const text=message.full_text_length ? await api.messageFullText?.(session,message.message_id) : message.content;
        if(text===undefined || (message.full_text_length && Array.from(text).length!==message.full_text_length))
          throw Error("Incomplete queued text");
        const current=original();
        if(!current || !current.messages.some(m=>m.message_id===message.message_id && m.status==="queued"))return false;
        const confirmed=()=>{
          if(deleted || !original())return;
          deleted=true;
          draft.restore(text);
          setState(prev=>prev && ({...prev,sessions:prev.sessions.map(s=>s.session_id===id?
            {...s,messages:s.messages.filter(m=>m.message_id!==message.message_id)}:s)}));
        };
        next=await api.mutate(action,confirmed);
        // Preview has no separate refresh after the mutation.
        confirmed();
      } else next=await api.mutate(action);
      if(epoch!==authEpoch.current)return false;
      localTurns.observe(next.sessions);
      setState(prev=>reconcileWorkspace(prev,next));updateLiveChats(settleLiveChats(liveChatsRef.current,before,next));
      if(action.type==="session.stop" && action.scope==="all" && !next.sessions.find(s=>s.session_id===action.session_id)?.runtime_activity?.running)
        noticeSuccess(lang==="zh"?"已停止本会话的运行":"Chat activity stopped");
      return true;
    } catch(error) {
      if(epoch!==authEpoch.current)return false;
      if(deleted){
        noticeError(lang==="zh"?"已撤回，暂时无法刷新会话。":"Withdrawn. Could not refresh the chat.");
        return true;
      }
      if(error instanceof RemoteRequestError&&error.status===409) {
        const hint=chatConflict(error.code) ?? (action.type==="session.queue.cancel" ?
          (lang==="zh"?"排队状态已变化，无法撤回。":"The queue changed. Could not withdraw.") : undefined);
        if(hint)noticeError(hint);
        try {
          const next=await (api.sync?.({sessionIds:[action.session_id]})??api.load());
          if(epoch===authEpoch.current){setState(prev=>reconcileWorkspace(prev,next));updateLiveChats(settleLiveChats(liveChatsRef.current,before,next));}
        } catch { /* SSE will refresh again */ }
        return false;
      }
      noticeError(action.type==="session.stop" ? (lang==="zh"?"未能停止，请重试。":"Couldn't stop. Try again.") :
        action.type==="session.queue.cancel"&&error instanceof RemoteRequestError&&error.status===503?
        (lang==="zh"?"附件暂时无法清理，请重试取消。":"Couldn't remove attachments. Try canceling again."):(lang==="zh"?"无法更新待发送消息，请重试。":"Could not update the queued message. Try again."));
      return false;
    }
  }
  async function installSkill(id: string): Promise<Skill> {
    if (mutationLock.current) throw Error("Another operation is in progress");
    mutationLock.current = true;
    revision.current++;
    const epoch = authEpoch.current;
    try {
      const skill = await api.installRecommendedSkill(id);
      if (epoch!==authEpoch.current) throw new DOMException("Account changed","AbortError");
      if (skill.builtin===true) throw Error("Invalid installed skill");
      setState(prev=>prev?{...prev,skills:[...prev.skills.filter(s=>s.skill_id!==skill.skill_id),skill]}:prev);
      select("skills",skill.skill_id);
      noticeSuccess(lang==="zh"?`已添加「${skill.name}」`:`Added “${skill.name}”`);
      return skill;
    } finally {mutationLock.current = false;}
  }
  async function createSkill(name:string,link:string,body:string,scope:SkillScope) {
    const id = uid("skill");
    const skill: Skill = {
      skill_id: id,
      scope,
      name,
      description: "",
      version: "1.0.0",
      source_type: link ? "link" : "manual",
      source_ref: link,
      content: body || "# " + name,
    };
    if (await mutate({type:"skill.save",skill})) {
      select(
        "skills",
        lastCreatedId.current || id,
      );
      setCreation(null);
      return true;
    }
    return false;
  }
  async function handleUploadUserAvatar(file: File) {
    if (!api.uploadUserAvatar || !state?.account) return;
    if (workspaceRef.current?.offline) {
      throw Error(lang === "zh" ? "网络暂不可用，请在连接恢复后重试。" : "Network unavailable. Try again when connected.");
    }
    const prepared = await prepareUserAvatarUpload(file);
    const epoch = authEpoch.current;
    const profile = await api.uploadUserAvatar(prepared.blob, prepared.contentType);
    if (epoch !== authEpoch.current) return;
    revision.current++;
    setState(prev => (prev ? { ...prev, profile } : prev));
    noticeSuccess(lang === "zh" ? "头像已更新" : "Avatar updated");
  }
  async function handleDeleteUserAvatar() {
    if (!api.deleteUserAvatar || !state?.account) return;
    if (workspaceRef.current?.offline) {
      throw Error(lang === "zh" ? "网络暂不可用，请在连接恢复后重试。" : "Network unavailable. Try again when connected.");
    }
    const epoch = authEpoch.current;
    const profile = await api.deleteUserAvatar();
    if (epoch !== authEpoch.current) return;
    revision.current++;
    setState(prev => (prev ? { ...prev, profile } : prev));
    noticeSuccess(lang === "zh" ? "已恢复默认头像" : "Default avatar restored");
  }
  const currentEpoch=authEpoch.current;
  const refreshHosts=useMemo(()=>async (ids?:string[])=>{
    if(currentEpoch!==authEpoch.current)throw Error("Account changed");
    const data=await (ids && api.sync ? api.sync({sessionIds:ids}) : api.load());
    if(currentEpoch!==authEpoch.current || data.account?.user_id!==userId)
      throw Error("Account unavailable");
    revision.current++;
    setState(prev=>reconcileWorkspace(prev,data));
    // Offline snapshots disconnect HostSync. Restore its subscription via the offline screen.
    if(data.offline)throw Error("Workspace offline");
  },[currentEpoch,userId]);
  const writers=useMemo(()=>modelWriters(userId??"",refreshHosts),[userId,refreshHosts]);
  if(gate&&api.seats){
    const chrome=desktop?.windowChrome;
    return <div data-auth-state="pending" style={chrome?.immersive?{"--titlebar-height":chrome.titleBarHeight+"px"} as CSSProperties:undefined}>
      <WindowBar bridge={desktop} lang={lang}/>
      <SeatGate key={gate.seat.attempt_id} lang={lang} {...gate}
        subscription={seatSubscription}
        swap={api.seats.swap} cancel={api.seats.cancel} refresh={api.seats.refresh}/>
    </div>;
  }
  if (!state)
    return (<>
      <div className="loading-screen">
        <div className="brand-mark">
          <AppIcon theme={resolvedTheme} />
        </div>
        <h2>{lang === "zh" ? "派派协作" : "PaiCo"}</h2>
        <p role={error ? "alert" : "status"}>{error || (lang === "zh" ? "正在连接工作台…" : "Connecting to workspace…")}</p>
        {error && (
          <button className="primary" onClick={() => void load()}>
            {lang === "zh" ? "重试" : "Retry"}
          </button>
        )}
      </div>
    </>);
  if (!state.account && api.auth)
    return <Suspense><LoginScreen auth={api.auth} login={() => load(true)} callbackError={callbackError} lang={lang} language={language} setLanguage={setLanguage} theme={resolvedTheme} /></Suspense>;
  if (!state.account)
    return (<>
      <div className="loading-screen">
        <div className="brand-mark">
          <AppIcon theme={resolvedTheme} />
        </div>
        <h1>{lang === "zh" ? "欢迎使用派派协作" : "Welcome to PaiCo"}</h1>
        <p>
          {api.mode === "preview"
            ? (lang === "zh" ? "本地预览，不需要真实账号。" : "Local preview. No account required.")
            : (lang === "zh" ? "使用认证网关账号登录。" : "Sign in with your account.")}
        </p>
        <button
          className="primary"
          onClick={() => void mutate({ type: "account.login" })}
        >
          {api.mode === "preview" ? (lang === "zh" ? "进入预览" : "Enter preview") : (lang === "zh" ? "登录" : "Sign in")}
        </button>
      </div>
    </>);

  const retryingRunner=runnerRetryEpoch===currentEpoch;
  const retryRunner=async()=>{
    if(retryingRunner || currentEpoch!==authEpoch.current || api.localRunnerStatus?.()!=="failed")return;
    setRunnerRetryEpoch(currentEpoch);
    try {
      await api.retryLocalRunner?.();
      await refreshHosts();
    } finally {
      if(currentEpoch===authEpoch.current)setRunnerRetryEpoch(undefined);
    }
  };
  const profileProps = {
    hostSlots:api.hosts ? hostExtensions(api.hosts) : undefined,
    lang, preview: api.mode === "preview", language, theme, setTheme, regionBusy, messageSize,
    setLanguage: (value: typeof language) => void saveLanguage(value==="system"?null:value==="zh"?"zh-CN":"en-US"),
    account: state.account, accountName: accountProfile?.name ?? state.account.name,
    accountEmail: accountProfile ? accountProfile.email || accountProfile.phone || "" : state.account.email,
    avatarUrl: userAvatarUrl, offline: state.offline,
    close: () => setSettingsTab(undefined),
    openAccount: () => setAccountCenterOpen(true),
  };
  const accountDialog = accountCenterOpen && <AccountCenter hostSlots={mobile ? undefined : profileProps.hostSlots} key={`${currentEpoch}:${state.account.user_id}:${lang}`} signOut={()=>mutate({type:"account.logout"})} account={state.account} lang={lang} preview={api.mode==="preview"} close={()=>setAccountCenterOpen(false)} updated={setAccountProfile} userProfile={state.profile} avatarUrl={userAvatarUrl} offline={state.offline} onUploadAvatar={api.uploadUserAvatar?handleUploadUserAvatar:undefined} onDeleteAvatar={api.deleteUserAvatar?handleDeleteUserAvatar:undefined} deleted={async()=>{setAccountCenterOpen(false);await clearUserAvatarCache();if(api.mode==="remote")await clearDeletedAccount();else await mutate({type:"account.logout"});}}/>;
  const decisions=attentionEntries(state,lang);
  const noticeCount=decisions.length+(state.notifications?.filter(n=>n.status==="pending").length??0)+Number(!!availableUpdate);
  const hasNotice=noticeCount>0;
  const accountLabel=lang==="zh"?"我的":"Me";
  const accountButton = <RailMenu className="account-button" menuClass="profile-options-menu" label={accountLabel}
    open={railMenu==="me"} setOpen={open=>setRailMenu(open?"me":undefined)}
    icon={<UserAvatar avatarUrl={userAvatarUrl} fallback={(accountProfile?.name||state.account.name).slice(0,1)} className="account-button-avatar"/>}>
    <div className="account-options">
      <button onClick={()=>{setRailMenu(undefined);setAccountCenterOpen(true);}}>
        <UserRound/>{lang==="zh"?"账号":"Account"}
      </button>
      <button onClick={()=>openSettings()}>
        <Settings2/>{lang==="zh"?"设置":"Settings"}
      </button>
    </div>
  </RailMenu>;
  const notificationCenter = (standalone=false) => <NotificationCenter open={noticeOpen} setOpen={setNoticeOpen} standalone={standalone} page={page==="notifications"?noticePage:undefined} decisions={decisions} openDecision={entry=>{
    if(mobile)chatBack.current="notifications";
    // A waiting collaboration can arrive before its session or decision card.
    if(!entry.message && pushRef.current)return queuePush(entry);
    if(pushRef.current)pushRef.current.target=undefined;
    openPush.current(entry);
    if(entry.message)setMessageJump({sessionId:entry.session,messageId:entry.message});
  }} lang={lang} notifications={state.notifications || []} deletingBots={new Set(state.bots.filter(b => b.deleting_at).map(b => b.bot_id))} action={notificationAction} />;
  const offlineNotice=page!=="nodes"&&state.offline&&<div className="offline-connection" role="status"><WifiOff size={14}/><span>{lang==="zh"?"网络暂不可用，正在等待连接…":"Network unavailable, waiting to reconnect…"}</span></div>;
  const sidebarTitle = pageName(page, lang);
  const attention = mobile && page==="profile" ? taskAttention(state.tasks,lang) : undefined;
  const showList = page !== "notifications" && page !== "profile";
  const chatList=mobile && page==="bots" && (drawer || !bot) && !settingUp;
  const compactDevices = mobile && page === "nodes" && (drawer || !currentNode);
  const mobileEmptyHeader = mobile && ((page === "bots" && (!bot || settingUp)) || (page === "skills" && !currentSkill) || compactDevices);
  const resourceEpoch = authEpoch.current, owner = state.account.user_id;
  const detail =
    page === "notifications" ? notificationCenter(true) : page === "bots" ? (
      bot && settingUp ? <PaiSetup key={bot.bot_id} bot={bot} lang={lang} refresh={refreshHosts}
        onFailure={setFailedSetup} remove={()=>setPendingDeleteMember({id:bot.bot_id,name:bot.name,setup:true})}/> : bot ? (
        <TaskLinks.Provider value={owner && !state.offline && (!session?.user_id || session.user_id===owner) ? code=>openChatTask({code}) : undefined}>
        <BotView
          resources={api.resourceClient?.(owner)}
          updateResource={card => {
            if (session && resourceEpoch === authEpoch.current)
              setState(prev => applyResourceCard(prev, owner, session.session_id, card));
          }}
          notificationsReady={api.mode==="preview"||readyAccount===state.account.user_id}
          lang={lang}
          state={state}
          bot={bot}
          session={session}
          composerFocus={composerFocus}
          finishComposerFocus={request => setComposerFocus(current => current === request ? undefined : current)}
          composerDraft={draftSession&&activeDraft?drafts.temporary(activeDraft):session?drafts.composer(session.session_id):undefined}
          localFileDraft={session?drafts.localFiles(session.session_id):undefined}
          retryMain={topics.failures.has(bot.bot_id)?()=>topics.invalidate(bot.bot_id):undefined}
          sessions={sessions}
          selectSession={selectSession}
          openPeer={(owner,id,message_id)=>void openTaskChat(owner,id,{message_id})}
          mutate={mutate}
          cancelWorker={activities => cancelTask({session:session!.session_id, activities})}
          cancelCollaboration={cancelTask}
          send={send}
          outbox={outbox} retryLocal={retryLocal}
          chatOperation={chatOperation}
          attachmentApi={api}
          openPai={openMain}
          connectorApi={api}
          connectorSyncVersion={connectorSyncVersion}
          openConnectorSession={openConnectorSession}
          attachmentDrafts={attachmentDrafts.forScope(state.account&&session?{user_id:state.account.user_id,bot_id:bot.bot_id,session_id:session.session_id}:undefined).filter(d=>!session||!localTurns.reservedAttachments(session.session_id).has(d.attachment?.id||""))}
          uploadFiles={uploadFiles}
          removeAttachment={draft=>void attachmentDrafts.remove(draft)}
          attachmentError={noticeError}
          openList={() => {
            const back=chatBack.current;
            chatBack.current=null;
            if(back==="notifications")switchPage("notifications");
            else {
              setDrawer(true);
              if(back==="search")openSearch();
            }
          }}
          taskRevision={taskHistoryRevision}
          openActivity={(task,activityId)=>{
            pendingTaskChat.current?.abort();
            const account=state.account?.user_id;
            if (account) setTaskPanel({account,task,activityId,chat:"activity",revision:taskHistoryRevision});
          }}
          openRunning={(id,taskId)=>{
            if(taskId) openChatTask(taskId);
            else if(session) {
              const order=state.collaborations?.find(c=>c.id===id);
              const source=session;
              if(order&&!order.origin_message_id&&!source?.messages.some(m=>m.question_card?.collaboration?.id===id)) selectSession(order.target_session_id);
              else void openTaskChat(session.bot_id,session.session_id,{id,message_id:order?.origin_message_id});
            }
          }}
          messageJump={searchOpen ? undefined : messageJump}
          loadHistory={loadHistory}
          readingEarlier={setReadingEarlier}
          jumpToMessage={messageId=>session && setMessageJump({sessionId:session.session_id,messageId})}
          finishMessageJump={jump => setMessageJump(current => current === jump ? undefined : current)}
          openNode={(id) => select("nodes", id)}
          panel={panel}
          panelLayout={desktop && mobile ? "drawer" : "inline"}
          readingPositions={topics.positions}
          requestDeleteMember={requestDeleteMember}
          setPanel={setPanel}
          stream={visibleStream}
          streamStore={liveChatsRef}
        />
        </TaskLinks.Provider>
      ) : state.loading ? <Empty title={lang==="zh"?"正在载入对话…":"Loading chats…"}/> : state.offline ? <Empty title={lang==="zh"?"派派暂不可用":"Pais unavailable"}/> : chatList ? null : (
        <RiverEmpty scene="call" title={lang === "zh" ? "还没有派派" : "No Pais yet"}>
          <button className="primary" onClick={() => setCreation("bot")}>
            {lang === "zh" ? "新建派派" : "New Pai"}
          </button>
        </RiverEmpty>
      )
    ) : page === "skills" ? (
      currentSkill ? (
        <SkillView
          key={currentSkill.skill_id}
          mobile={mobile}
          lang={lang}
          skill={currentSkill}
          state={state}
          mutate={mutate}
          openList={() => setDrawer(true)}
          mode={api.mode}
        />
      ) : (
        <div className="recommended-library"><h1>{lang==="zh"?"平台推荐技能":"Recommended skills"}</h1><RecommendedSkills lang={lang} skills={personalSkills} install={installSkill}/></div>
      )
    ) : page === "nodes" ? (
      currentNode ? (
        <NodeView
          key={JSON.stringify([owner,resourceEpoch,currentNode.node_id])}
          mobile={mobile}
          node={currentNode}
          onUpdateAccepted={()=>{
            // Keep a faster node.updated snapshot, including reconnect results.
            setState(prev=>prev?.nodes.includes(currentNode)?{
              ...prev,nodes:prev.nodes.map(n=>n===currentNode?{...n,update_status:"checking"}:n)
            }:prev);
            requestDeviceSync.current?.();
          }}
          state={state}
          lang={lang}
          transferRevision={transferRevision}
          mutate={mutate}
          openList={() => setDrawer(true)}
        />
      ) : (
        <EmptyDevices lang={lang} loading={state.loading} offline={state.offline}/>
      )
    ) : page === "schedules" ? (
      <SchedulesPage key={userId} position={schedulePosition} offlineNotice={offlineNotice} mobileBack={mobile?()=>switchPage("profile"):undefined} state={state} lang={lang} mutate={mutate}
        openSession={task => {
          if (task.session_id && allSessions.some(s => s.session_id === task.session_id && s.bot_id === task.executor_bot_id))
            selectSession(task.session_id);
          else noticeError(lang === "zh" ? "会话暂不可用，请稍后重试。" : "Chat unavailable. Try again later.");
        }}
        back={() => switchPage("tasks")} api={api} />
    ) : (
      <div className="profile-page profile-canvas">
        <div className="profile-page-heading"><h1>{lang === "zh" ? "我的" : "Me"}</h1></div>
        <ProfileHero {...profileProps}/>
        {mobile && <>
          <h2 className="profile-label">{lang==="zh"?"扩展":"Extensions"}</h2>
          <div className="profile-card">
            <button className="profile-item" aria-label={tasks[lang]} aria-description={attention} onClick={()=>switchPage(tasks.id)}>
              <NavTasks size={20}/>{tasks[lang]}
              {attention && <span className="profile-task-attention">{attention}</span>}
              <ChevronRight size={17}/>
            </button>
            {nav
              .filter(n => n.id==="skills" || n.id==="mcp")
              .map((n) => (
                <button
                  className="profile-link profile-item"
                  key={n.id}
                  onClick={() => {
                    switchPage(n.id);
                    if (n.id === "skills") setDrawer(true);
                  }}
                >
                  <n.icon size={20} />
                  {n[lang]}
                  <ChevronRight size={17} />
                </button>
              ))}
          </div>
        </>}
        <SettingsDialog {...profileProps} inline/>
        {(api.mode === "preview" || desktop?.isDesktop) && <button className="profile-item profile-card" onClick={()=>openSettings("device")}>
          <Settings2/>{lang==="zh"?"本机设备":"Local Device"}<ChevronRight size={17}/>
        </button>}
      </div>
    );
  const toggleSidebar = !mobile && page==="bots" ? ()=>{
    if(yieldSidebar)setPanel(false);
    setSidebarPinned(!sidebarOpen);
  } : undefined;
  const togglePanel = !mobile && page==="bots" && !settingUp && bot ? ()=>setPanel(v=>!v) : undefined;
  const listSidebar = (
    <WorkspaceSidebar
      configuring={settingUp && bot.bot_id!==failedSetup ? bot.bot_id : undefined}
      openSearch={openSearch}
      mutate={mutate}
      state={state}
      page={page}
      lang={lang}
      sidebarTitle={sidebarTitle}
      sidebar={sidebarRows}
      session={session}
      currentSkill={currentSkill}
      currentNode={currentNode}
      nodes={nodesByName}
      select={select}
      selectSession={selectSession}
      openMain={openMain}
      setCreation={setCreation}
      closeList={() => setDrawer(false)}
      mobile={mobile}
      toggleList={!desktop&&toggleSidebar&&<PanelToggle lang={lang} side="left" open toggle={toggleSidebar}/>}
      retryRunner={!state.offline && (runner==="failed" || retryingRunner) ? ()=>void retryRunner().catch(()=>{
        if(currentEpoch===authEpoch.current)noticeError(lang==="zh"?"刷新设备失败，请重试。":"Couldn’t refresh devices. Try again.");
      }) : undefined}
      retryingRunner={retryingRunner}
    />
  );
  const created=(id:string)=>{setCreation(null);setBotId(id);setSessionId(null);switchPage("bots");};
  const shell=(
    <TopicsContext.Provider value={topics.actions}>
    <SessionTitles state={{...state,sessions:allSessions}} temporary={id=>!!drafts.byId(id)} lang={lang} api={api}
      deletePai={requestDeleteMember} deleteTopic={s=>mutate({type:"session.delete",session_id:s.session_id})}
      filesCleared={s=>refreshAttachmentStorage({session_id:s.session_id,bot_id:s.bot_id,user_id:owner})}
      cleared={(s,pending,through)=>{
      if(currentEpoch!==authEpoch.current)return;
      const files=drafts.localFiles(s.session_id);
      for(const file of files.files)if(transferredDrafts.has(file))files.remove(file.path,file.node_id);
      attachmentDrafts.consume(s.draft_attachments??[]);
      topics.invalidate(s.bot_id);
      refreshAttachmentStorage({session_id:s.session_id,bot_id:s.bot_id,user_id:owner});
      setState(prev=>prev?.account?.user_id===owner ? {...prev,sessions:prev.sessions.map(row=>
        row.session_id===s.session_id && row.bot_id===s.bot_id && (row.revision??0)<=through ? clearedHistory(row,through) : row)} : prev);
      setMessageJump(jump=>jump?.sessionId===s.session_id?undefined:jump);
      showToast(pending?(lang==="zh"?"已清空聊天记录，离线设备上线后补清":"Chat cleared. Offline devices will clear on reconnect.")
        :(lang==="zh"?"已清空聊天记录，话题已保留":"Chat history cleared. Topic kept."),{tone:"success",scope:"storage"});
    }} saved={(original,updated)=>{
      if(currentEpoch!==authEpoch.current)return;
      topics.rows.set(updated.session_id,{...original,title:updated.title,updated_at:updated.updated_at});
      topics.invalidate(original.bot_id);
      setState(prev=>prev?.account?.user_id===owner ? {...prev,sessions:prev.sessions.map(s=>
        s.session_id===original.session_id && s.bot_id===original.bot_id && s.title===original.title &&
        !s.deleting_at && Date.parse(s.updated_at)<=Date.parse(updated.updated_at)
          ? {...s,title:updated.title,updated_at:updated.updated_at} : s)} : prev);
    }}>
    <div
      data-auth-state="signed-in"
      data-connection-state={state.offline?"offline":"online"}
      style={desktop?.windowChrome?.immersive ? { "--titlebar-height": `${desktop.windowChrome.titleBarHeight}px` } as CSSProperties : undefined}
      className={
        "app-shell " +
        (!showList || (page==="bots"&&!sidebarOpen) ? "profile-shell" : "") + (page==="bots" ? " chat-shell"+(sidebarOpen?"":" sidebar-folded") : " content-shell") +
        (page === "nodes" && showList ? " nodes-shell" : "") +
        (!desktop ? " browser-shell" : "")
      }
    >
      {/* Desktop zoom can put the renderer below the phone breakpoint.
          Keep the drag strip and system buttons above the compact header. */}
      {desktop && (!mobile || desktop.windowChrome?.immersive) &&
        <WorkspaceTitleBar lang={lang} bridge={desktop} openChats={() => switchPage("bots")}
          sidebarOpen={sidebarOpen} toggleSidebar={toggleSidebar} panelOpen={panel} togglePanel={togglePanel}/>}
      {!desktop && !sidebarOpen && toggleSidebar && <PanelToggle lang={lang} side="left" open={false} toggle={toggleSidebar}/>}
      {!desktop && !panel && togglePanel && <PanelToggle lang={lang} side="right" open={false} toggle={togglePanel}/>}
      {!mobile && <nav className="rail" aria-label={lang==="zh"?"主导航":"Main navigation"}>
        <div className="rail-links">
          <button type="button" className="rail-button search-rail-button" aria-label={lang==="zh"?"全局搜索":"Global search"} title={lang==="zh"?"全局搜索（⌘ / Ctrl + K）":"Global search (⌘ / Ctrl + K)"} onClick={openSearch}><Search size={18} strokeWidth={1.8}/></button>
          {nav.filter(n=>n.id!=="schedules").map((n) => (
            <button
              key={n.id}
              title={n[lang]}
              aria-label={n[lang]}
              aria-current={(page === n.id || page==="schedules" && n.id==="tasks") ? "page" : undefined}
              className={"rail-button " + ((page === n.id || page==="schedules" && n.id==="tasks") ? "active" : "")}
              onClick={() => switchPage(n.id)}
            >
              <n.icon size={18} strokeWidth={1.8} />
            </button>
          ))}
        </div>
        <div className="rail-bottom">
          {notificationCenter()}
          <div className="account-wrap">{accountButton}</div>
        </div>
      </nav>}
      {page === "tasks" ? (
        <Suspense><WorkspaceTasks key={userId} position={taskPosition} back={mobile ? ()=>switchPage("profile") : undefined}
          schedules={()=>switchPage("schedules")} historyRevision={taskHistoryRevision} listWorkspaceTasks={api.listWorkspaceTasks}
          mutate={mutate} openTask={openTaskChat} state={state} lang={lang} offlineNotice={offlineNotice}/></Suspense>
      ) : page === "schedules" ? <Suspense>{detail}</Suspense> : page === "mcp" ? (
        <Suspense><McpPage key={`${currentEpoch}:${userId}`} client={api.mcp} lang={lang} mobile={mobile}
          close={()=>switchPage("profile")} offlineNotice={offlineNotice}/></Suspense>
      ) : <>
      {showList &&
        (mobile
          ? drawer && page !== "nodes" && page!=="bots" && (
              <Drawer
                label={sidebarTitle + "列表"}
                side="left"
                close={() => setDrawer(false)}
              >
                {listSidebar}
              </Drawer>
            )
          : (page!=="bots"||sidebarOpen)&&listSidebar)}
      <main className={"main-area"+(compactDevices?" device-list-page":"")+(offlineNotice?" offline-main":"")}>
        {offlineNotice}
        {chatList && listSidebar}
        {!chatList && mobileEmptyHeader && <header className="topbar mobile-empty-header">{page !== "nodes" && <IconButton label={lang==="zh"?"展开列表":"Open list"} onClick={()=>setDrawer(true)}><PanelLeftOpen size={19}/></IconButton>}<strong>{sidebarTitle}</strong></header>}{compactDevices ? listSidebar : chatList && bot ? null : <Suspense>{detail}</Suspense>}
      </main>
      </>}
      {pendingDeleteMember && <DeleteMemberDialog name={pendingDeleteMember.name} lang={lang} close={() => setPendingDeleteMember(undefined)} remove={async onError => {
        const ok = await mutate({type:"bot.delete",bot_id:pendingDeleteMember.id}, onError);
        if (ok) setPanel(false);
        return ok;
      }} />}
      {mobile && (page!=="bots" || chatList || settingUp) && <nav className="mobile-nav" aria-label={lang==="zh"?"手机导航":"Mobile navigation"}>
        {[
          chats, devices,
          { id: "notifications" as const, zh: "通知", en: "Notifications", icon: Bell },
          { id: "profile" as const, zh: "我的", en: "Me", icon: UserRound },
        ].map((n) => {
          const active = n.id === "profile"
            ? ["profile", "tasks", "schedules", "skills", "mcp"].includes(page)
            : page === n.id;
          return (
            <button
              key={n.id}
              type="button"
              className={active ? "active" : ""}
              aria-current={active ? "page" : undefined}
              onClick={() => {
                switchPage(n.id);
                if (n.id==="nodes" || n.id==="bots") setDrawer(true);
              }}
            >
              <span>
                <n.icon size={20} strokeWidth={1.85} />
                {n.id==="notifications" && hasNotice && <span className="notification-dot"/>}
              </span>
              {n[lang]}
            </button>
          );
        })}
      </nav>}
      <Suspense>
      {creation === "skill" && <AddSkillDialog lang={lang} skills={personalSkills} close={()=>setCreation(null)}
        create={createSkill} install={installSkill}/>}
      {creation === "bot" && <CreateHostedPai lang={lang} bots={state.bots} close={()=>setCreation(null)}
        refresh={refreshHosts} created={created}/>}
      {accountDialog}
      {settingsTab && !accountCenterOpen && <SettingsDialog {...profileProps} key={settingsTab} initialTab={settingsTab}/>}
      </Suspense>
      {taskDetail && <TaskCard task={taskDetail} activityId={taskPanel?.activityId} state={state} lang={lang}
        overlay={taskPanel?.chat==="message"?"message":"drawer"} mutate={mutate} close={closeTaskDetail} openTask={openTaskChat}/>}
      {searchOpen && <Suspense><GlobalSearch key={state.account.user_id} position={searchPosition} lang={lang} bots={state.bots} sessions={state.sessions} search={api.search} close={()=>setSearchOpen(false)} navigate={navigateSearchHit}/></Suspense>}
    </div>
    </SessionTitles>
    </TopicsContext.Provider>
  );
  return <RefreshHostContext.Provider value={refreshHosts}>
    <ModelWriters.Provider value={writers}>
    <HostRoute key={desktop && desktopAuthIdentity(desktopAuthState) || JSON.stringify([owner,resourceEpoch])} connected={readyAccount===owner} state={state} runner={runner} retryRunner={retryRunner} retryingRunner={retryingRunner} lang={lang}
      navigation={hostNavigation} requestDevices={()=>requestDeviceSync.current?.(true)} openDevice={id=>select("nodes",id)}
      mutate={mutate} refresh={refreshHosts} created={created}
      canPresent={page==="bots" && !creation && !pendingDeleteMember && (!drawer || chatList) && !searchOpen && !railCovered}>{shell}</HostRoute>
    </ModelWriters.Provider>
  </RefreshHostContext.Provider>;
}
export default App;
