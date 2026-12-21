import { createRef, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import {
  MessageSquare,
  ChartColumn,
  Box,
  ChevronRight,
  KeyRound,
  Server,
  Cpu,
  Folder,
  LogOut,
  Monitor,
  PanelLeftOpen,
  Settings2,
  UserRound,
  WifiOff,
  Search,
} from "lucide-react";
import { api, nodeApi } from "./api";
import { isCloudConflict, needsCloudSetup } from "./api/cloudAgents";
import { CloudDirectory, DirectoryContext } from "./api/cloudDirectory";
import { CloudOnboarding, type CloudProjectionChange } from "./components/CloudModels";
import { WindowBar } from "./components/WindowControls";
import { displayChat, presentOnce, viewing } from "./api/visibility";
import { SkiffPushPresence, stablePushDeviceId, createPushNotifications, pageActive, resolvePushTarget, eventPush, shouldSuppress } from "./api/push";
import type { WorkspaceEvent } from "./api/notifications";
import { GlobalSearch } from "./components/GlobalSearch";
import type { SearchHit } from "./api/search";
import { isChatImage, uploadDeviceFile } from "./api/deviceFiles";
import { nodeNameForId } from "./api/nodeNames";
import { useLocalChatTurns, type LocalTurn } from "./api/localChatTurns";
import {mergeChatReceipt,reconcileWorkspace} from "./api/workspaceSync";
import {applyResourceCard} from "./api/messageResources";
import {useChatDrafts,type ChatDraft} from "./api/chatDrafts";
import {paiCreationMessage} from "./api/paiCreation";
import {applyActiveStreams,applyStreamEvent,settleLiveChats,streamEvent,visibleChat,conversationReply,LiveChatStore,type LiveChats} from "./api/chatStreams";
import {createMemorySaveStatusStore,previewMemorySaveMode,previewMemorySaveSample,type MemorySaveStatusStore,type MemorySaveStatuses} from "./api/memorySaveStatus";
import {
  type Action,
  type Bot,
  type Session,
  type Attachment,
  type LocalFileRef,
  maxLocalFiles,
  type Skill,
  type Workspace,
  type UserNotification,
  type NotificationToast,
  uid,
} from "./api/models";
import { desktop } from "./desktop";
import { AddSkillDialog, RecommendedSkills } from "./components/AddSkillDialog";
import { CloudStorage } from "./components/CloudStorage";
import { TokenUsagePanel } from "./components/TokenUsagePanel";
import { McpDialog } from "./components/McpDialog";
import { SecretsDialog } from "./components/SecretsDialog";
import { AccountCenter } from "./components/AccountCenter";
import { SettingsDialog, ProfileHero, ProfilePreferences, ProfileAbout, type SettingsTab } from "./components/SettingsDialog";
import { UserAvatar, useUserAvatar } from "./components/UserAvatar";
import { clearUserAvatarCache, prepareUserAvatarUpload } from "./api/userAvatar";
import { p2pFailure, type Transfer } from "./api/nodeCapabilities";
import { AuthRequestError, clearDeletedAccount, desktopAuthIdentity, getDesktopAuthState, isDesktopAuthRestoring, retryDesktopAuthRestore, startAuthRefresh, validAuth, authIdentity } from "./api/auth";
import { cleanClientError, type RunnerNotice } from "./api/clientErrors";
import { quotaErrorMessage } from "./api/cloudStorage";
import { attachmentErrorMessage } from "./api/attachments";
import {
  defaultSession,
  recentSessions,
  sessionWorkers, isActiveWorker,
  sessionAttentionLabels,
  sidebarSessions,
  matchesWorkspaceAction,
} from "./api/sessions";
import { collapsedSessionSnapshot, reconcileCollapsedSessions, type CollapsedSession } from "./api/collapsedSessions";
import { BotView, type Mutate } from "./components/BotView";
import { RemoteRequestError } from "./api/remote";
import { scheduleErrorMessage } from "./api/schedules";
import { SchedulesPage } from "./components/SchedulesPage";
import { useAttachmentDrafts, type DraftScope } from "./api/attachmentDrafts";
import { BootstrapDialog, GroupDialog } from "./components/QuestionCard";
import { nodeListName, WorkspaceSidebar, type Page } from "./components/WorkspaceSidebar";
import { useVisibleIndicator } from "./components/useVisibleIndicator";
import { WorkspaceTitleBar } from "./components/WorkspaceTitleBar";
import { attentionEntries } from "./api/attention";
import { version as webVersion } from "../package.json";
import { UpdateGate } from "./components/AppUpdate";
import { NotificationCenter } from "./components/NotificationCenter";
import { applyNotificationEvent, notificationCopy, updatePendingNotifications } from "./api/notifications";
import { DeleteMemberDialog } from "./components/DeleteMemberDialog";
import {
  NodeView,
  SkillView,
} from "./components/DetailViews";
import { ProjectsGrid, ProjectDrawer } from "./components/ProjectViews";
import { Empty, IconButton, Modal } from "./components/ui";
import { Drawer, Popover, useMediaQuery } from "./components/overlays";
import { ToastProvider, useToast } from "./components/Toast";
import { AppIcon } from "./components/AppIcon";
import { useLanguagePreference, useThemePreference, type Lang } from "./preferences";
import { useSystemFavicon } from "./app-icon";

import {
  CreateDialog,
  LoginScreen,
  type Creation,
  type SimpleCreation,
} from "./components/WorkspaceDialogs";

import { Drawer as TaskDrawer } from "./components/overlays";
import { TaskCard, WorkspaceTasks, type TaskListPosition } from "./components/ProjectTasks";

function NavTasks({size=24}: {size?:number|string}) {
  return <svg xmlns="http://www.w3.org/2000/svg" width={size} height={size} aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
<rect x="8.2" y="2.8" width="7.6" height="3" rx="1.2"/><path d="M8.2 4.5H5.8a2.5 2.5 0 0 0-2.5 2.5v11.5A2.5 2.5 0 0 0 5.8 21h12.4a2.5 2.5 0 0 0 2.5-2.5V7a2.5 2.5 0 0 0-2.5-2.5h-2.4M8 11.2h8M8 15.6h5.5"/></svg>;
}
function NavSchedules({size=24}: {size?:number|string}) {
  return <svg xmlns="http://www.w3.org/2000/svg" width={size} height={size} aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
<path d="M3.6 12a8.4 8.4 0 1 0 2.4-5.9L3.5 8.5M3.5 4.2v4.3h4.3M12 7.8v4.5l3 1.7"/></svg>;
}

const nav = [
  { id: "bots", zh: "对话", en: "Chats", icon: MessageSquare },
  { id: "tasks", zh: "任务", en: "Tasks", icon: NavTasks },
  { id: "projects", zh: "项目", en: "Projects", icon: Folder },
  { id: "skills", zh: "技能", en: "Skills", icon: Box },
  { id: "nodes", zh: "设备", en: "Devices", icon: Monitor },
  { id: "schedules", zh: "定时任务", en: "Schedules", icon: NavSchedules },
] as const;
const pageName = (page: Page, lang: Lang) =>
  nav.find((n) => n.id === page)?.[lang] || (lang === "zh" ? "我的" : "Me");
function App() {
  const language = useLanguagePreference();
  return <ToastProvider lang={language[2]}><UpdateGate zh={language[2] === "zh"}><WorkspaceApp languagePreference={language}/></UpdateGate></ToastProvider>;
}

function WorkspaceApp({languagePreference}: {languagePreference: ReturnType<typeof useLanguagePreference>}) {
  const [language, setLanguage, lang] = languagePreference;
  const {show: showToast, clear: clearToasts} = useToast();
  const noticeSuccess = (message: string) => showToast(message, {tone: "success"});
  const noticeError = (message: string) => showToast(message, {tone: "error"});
  const requestDeviceSync = useRef<(() => void) | undefined>(undefined);
  const [state, setState] = useState<Workspace | null>(null);
  const [readyAccount,setReadyAccount]=useState<string>();
  const workspaceRef=useRef(state);
  workspaceRef.current=state;
  const [desktopAuthState,setDesktopAuthState]=useState(getDesktopAuthState);
  const [retryingAuth,setRetryingAuth]=useState(false);
  const reconnectFlight=useRef(false);
  const [runnerFailed,setRunnerFailed]=useState(false);
  const [retryingRunner,setRetryingRunner]=useState(false);
  const [error, setError] = useState("");
  const [callbackError, setCallbackError] = useState<unknown>(null);
  const [connectorSyncVersion, setConnectorSyncVersion] = useState(0);
  const [projectHistoryRevision, setProjectHistoryRevision] = useState(0);
  const [taskFocus,setTaskFocus]=useState<string>();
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
  const taskPosition = useMemo(() => createRef<TaskListPosition>(), [state?.account?.user_id]);
  const [cloudCatalogRevision,setCloudCatalogRevision] = useState(0);
  const [usageOpen,setUsageOpen] = useState(false);
  const [usageRevision,setUsageRevision] = useState(0);
  const [mcpOpen,setMcpOpen] = useState(false);
  const [secretsOpen,setSecretsOpen] = useState(false);
  const [engineOpen,setEngineOpen] = useState(false);
  const [cloudDeferredUser,setCloudDeferredUser] = useState<{user:string; workspace:boolean}>();
  const [cloudSuppressedUser,setCloudSuppressedUser] = useState<string>();
  const cloudUser = state?.account?.user_id;
  const cloudSuppressed = !!cloudUser && cloudSuppressedUser === cloudUser;
  const showCloudSetup = needsCloudSetup(state?.cloud_setup) && !cloudSuppressed && !(cloudDeferredUser && cloudDeferredUser.user === cloudUser && (cloudDeferredUser.workspace || engineOpen));
  useEffect(()=>{setUsageOpen(false);setMcpOpen(false);setSecretsOpen(false);setEngineOpen(false);setCloudDeferredUser(undefined);setCloudSuppressedUser(undefined);},[cloudUser]);
  useEffect(()=>{if(state?.cloud_setup?.user_managed_models===false)setCloudSuppressedUser(undefined);},[state?.cloud_setup?.user_managed_models]);
  const [botId, setBotId] = useState("");
  // null means no default selection has been made; empty string is the session guide.
  const [sessionId, setSessionId] = useState<string | null>(null);
  const composerFocusSeq = useRef(0);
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
    drafts.reconcile(state.sessions);
    for(const draft of drafts.values()){
      const owner=state.bots.find(b=>b.bot_id===draft.botId&&!b.deleting_at);
      if(!owner){drafts.remove(draft);continue;}
      const durable=state.sessions.find(s=>s.session_id===draft.draftSessionId&&s.bot_id===draft.botId);
      if(durable?.messages.some(m=>m.role==="user")){
        promoteDraft(draft.draftSessionId);
      }
    }
  },[state]);
  const [openedTabs, setOpenedTabs] = useState<string[]>([]);
  const pushRef = useRef<{presence:SkiffPushPresence; notices:ReturnType<typeof createPushNotifications>; seen:Set<string>; active:()=>boolean}|undefined>(undefined);
  const pushNavigate = useRef<(url:string)=>void>(()=>{});
  const pushNavigationRevision=useRef(0);
  const visibleChatRef = useRef<string|null>(null);
  useEffect(()=>{
    if(api.mode!=="remote" || !state?.account || !authIdentity()) return;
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
    const notices = createPushNotifications(options,desktop,link=>{if(authIdentity()===identity)pushNavigate.current(link);});
    const binding={presence,notices,seen:new Set<string>(),active};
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
  },[state?.account?.user_id,desktopAuthState.status]);
  const [searchOpen, setSearchOpen] = useState(false);
  const [messageJump, setMessageJump] = useState<{sessionId:string; messageId:string}>();
  const openSearch = () => {setMessageJump(undefined);setAccountPinned(false);setDrawer(false);setSearchOpen(true);};
  useEffect(() => {
    setSearchOpen(false);setMessageJump(undefined);
  }, [state?.account?.user_id]);
  const [pendingCloseId, setPendingCloseId] = useState<string>();
  const [pendingDeleteMember, setPendingDeleteMember] = useState<{id: string; name: string}>();
  const [collapsedState, setCollapsedState] = useState<CollapsedSession[]>([]);
  const [sidebarOpen,setSidebarOpen]=useState(true);
  const sidebarRing = useVisibleIndicator(sidebarOpen ? sessionId ?? undefined : undefined);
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
  async function saveRegion(patch: import("./api/models").RegionPatch) {
    if (regionBusy || !state?.account || !api.updateRegion) return;
    const epoch = authEpoch.current;
    setRegionBusy(true);
    try {
      const profile = await api.updateRegion(patch);
      if (epoch !== authEpoch.current) return;
      revision.current++;
      setState(prev => prev?.account?.user_id === profile.user_id ? {...prev,profile} : prev);
    } catch {
      if (epoch === authEpoch.current) noticeError(lang==="zh"?"偏好未保存，请重试。":"Could not save preferences. Try again.");
    } finally {
      setRegionBusy(false);
    }
  }
  const userAvatarUrl = useUserAvatar(state?.account?.user_id, state?.profile, api.readUserAvatar);
  const [documentVisible, setDocumentVisible] = useState(
    () => !document.hidden,
  );
  const [selected, setSelected] = useState<Partial<Record<Page, string>>>({});
  const [drawer, setDrawer] = useState(false);
  const [panel, setPanel] = useState(() => Boolean(desktop) && window.innerWidth >= 1200);
  const [creation, setCreation] = useState<Creation | null>(null);
  const [groupId, setGroupId] = useState("");
  const pendingTaskChat = useRef<AbortController | null>(null);
  useEffect(() => () => pendingTaskChat.current?.abort(), [page, groupId, selected.projects, state?.account?.user_id]);
  const [creationGroup, setCreationGroup] = useState("");
  const [theme, setTheme, resolvedTheme] = useThemePreference();
  useSystemFavicon();
  const [accountPinned, setAccountPinned] = useState(false);
  function openSettings(tab:SettingsTab="general") {
    setAccountPinned(false);setAccountCenterOpen(false);setSettingsTab(current=>current||tab);
  }
  useEffect(()=>{
    if(!state?.account||showCloudSetup)return;
    const shortcut=(event:KeyboardEvent)=>{
      if((event.metaKey||event.ctrlKey)&&!event.altKey&&!event.shiftKey&&event.key===","){
        event.preventDefault();openSettings();
      } else if ((event.metaKey||event.ctrlKey)&&!event.altKey&&!event.shiftKey&&event.key.toLowerCase()==="k") {
        event.preventDefault();
        if (!event.repeat) {setMessageJump(undefined);setAccountPinned(false);setSearchOpen(value=>!value);}
      }
    };
    window.addEventListener("keydown",shortcut);
    return()=>window.removeEventListener("keydown",shortcut);
  },[state?.account?.user_id, showCloudSetup]);
  const mobile = useMediaQuery("(max-width: 767px)");
  const narrowPanel = useMediaQuery("(max-width: 1199px)");
  const overlayPanel = !desktop || narrowPanel;
  useEffect(() => {
    if (!mobile) setDrawer(false);
    else setAccountPinned(false);
  }, [mobile]);
  const localTurns = useLocalChatTurns();
  const [liveChatsRef]=useState(()=>new LiveChatStore());
  const [,bumpStreams]=useState(0);
  const liveChats=liveChatsRef.current;
  function updateLiveChats(next:LiveChats) {
    if(liveChatsRef.update(next))bumpStreams(v=>v+1);
  }
  const [memorySaveStatuses,setMemorySaveStatuses]=useState<MemorySaveStatuses>(()=>new Map());
  const memorySaveStoreRef=useRef<MemorySaveStatusStore|undefined>(undefined);
  if(!memorySaveStoreRef.current)memorySaveStoreRef.current=createMemorySaveStatusStore(setMemorySaveStatuses);
  const memorySaveStore=memorySaveStoreRef.current;
  useEffect(()=>()=>memorySaveStore.clear(),[memorySaveStore]);
  useEffect(()=>{memorySaveStore.clear();},[state?.account?.user_id,state?.offline,memorySaveStore]);
  const mutationLock = useRef(false);
  const lastCreatedId = useRef<string | undefined>(undefined);
  const revision = useRef(0);
  const authEpoch=useRef(0);
  const directory=useMemo(()=>new CloudDirectory(),[cloudUser,authEpoch.current,state?.cloud_setup?.user_managed_models]);
  useEffect(()=>()=>directory.reset(),[directory]);
  const cloudRefreshVersion=useRef(0);
  async function refreshCloudSetup() {
    const account = workspaceRef.current?.account?.user_id, epoch = authEpoch.current;
    const version = ++cloudRefreshVersion.current;
    const current = () => version === cloudRefreshVersion.current && epoch === authEpoch.current && account === workspaceRef.current?.account?.user_id;
    try {
      const next = await (api.sync?.({domains:["cloud_setup"]}) ?? api.load());
      if (!current() || account !== next.account?.user_id || next.offline) return;
      revision.current++;
      setState(prev=>prev?reconcileWorkspace(prev,{...prev,cloud_setup:next.cloud_setup}):prev);
      setCloudSuppressedUser(undefined);
      setCloudCatalogRevision(value=>value+1);
      return next.cloud_setup;
    } catch { /* A later notification or foreground refresh can recover. */ }
  }
  function cloudModeChanged() {
    setCloudSuppressedUser(workspaceRef.current?.account?.user_id);
    void refreshCloudSetup();
  }
  const applyCloudProjection: CloudProjectionChange = reason => {
    const user = workspaceRef.current?.account?.user_id;
    if (!user || cloudUser !== user) return;
    if (reason === "removed") setCloudDeferredUser({user,workspace:false});
    if (reason === "onboarding") {
      // Reuse the existing default Ella chat. No message or session write.
      setPage("bots");setDrawer(false);setBotId("");setSessionId(null);
      setCloudDeferredUser(undefined);setEngineOpen(false);setSettingsTab(undefined);clearToasts();
    }
    void refreshCloudSetup();
  };
  async function handleCloudConflict(error: unknown) {
    if (isCloudConflict(error,"CLOUD_MODE_PLATFORM_MANAGED")) {
      cloudModeChanged();
      noticeError(lang === "zh" ? "派派引擎设置已更新，请重试。" : "Pai Engine settings changed. Try again.");
      return true;
    }
    if (!isCloudConflict(error,"CLOUD_AGENT_SETUP_REQUIRED")) return false;
    setCloudDeferredUser(undefined);
    const hint = lang === "zh" ? "请配置派派引擎模型后重试。" : "Set up your Pai Engine models, then try again.";
    await refreshCloudSetup();
    noticeError(hint);
    return true;
  }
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
  const accountRef = useRef<HTMLButtonElement>(null);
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
    const clear=()=>{if(api.mode!=="remote")return;authEpoch.current++;revision.current++;clearDrafts();localTurns.abort();nodeApi.clear();updateLiveChats(new Map());memorySaveStore.clear();void clearUserAvatarCache();setState(null);setSearchOpen(false);setMessageJump(undefined);setBotId("");setSessionId(null);setOpenedTabs([]);setPendingCloseId(undefined);setPendingDeleteMember(undefined);setCollapsedState([]);setSelected({});setGroupId("");setCreation(null);setPage("bots");clearToasts();setRunnerFailed(false);setRetryingRunner(false);transferToasts.current.clear();completedBotOperations.current.clear();notificationLocks.current.clear();setDrawer(false);if(!desktop)setPanel(false);setAccountCenterOpen(false);setSettingsTab(undefined);setAccountProfile(undefined);void load();};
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
      if(desktop&&isDesktopAuthRestoring()&&sameAccount){
        authEpoch.current++;revision.current++;localTurns.abort();nodeApi.clear();updateLiveChats(new Map());memorySaveStore.clear();
        setState(previous=>previous?.account?{...previous,offline:true}:previous);
        void load();
      }else clear();
    };
    window.addEventListener("skiff:auth-cleared",cleared);
    const restored=()=>{
      if(desktop&&recoveringSameAccount){
        authEpoch.current++;revision.current++;
        void load();
      }else clear();
    };
    window.addEventListener("skiff:auth-restored",restored);
    void load();
    return () => {stop();window.removeEventListener("skiff:auth-state-changed",authChanged);window.removeEventListener("skiff:auth-cleared",cleared);window.removeEventListener("skiff:auth-restored",restored);localTurns.abort();};
  }, []);
  async function retryAuth() {
    if(reconnectFlight.current)return;
    reconnectFlight.current=true;
    setRetryingAuth(true);
    try{
      if(isDesktopAuthRestoring())await retryDesktopAuthRestore();
      else if(workspaceRef.current?.offline)await load(false,true);
    }
    catch{/* Leave the local workspace available until connectivity returns. */}
    finally{reconnectFlight.current=false;setRetryingAuth(false);}
  }
  useEffect(()=>{
    if(!desktop||api.mode!=="remote")return;
    const reconnect=()=>{if(isDesktopAuthRestoring()||workspaceRef.current?.offline)void retryAuth();};
    const foreground=()=>{if(!document.hidden)reconnect();};
    const offline=()=>{
      if(getDesktopAuthState().status==="signed_out")return;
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
  useEffect(()=>{
    const runnerNotice=(event:Event)=>{
      const detail=(event as CustomEvent<RunnerNotice>).detail;
      setRunnerFailed(detail.failed);
      showToast(lang==="zh"?detail.zh:detail.en,{tone:detail.failed?"error":"success"});
    };
    window.addEventListener("skiff:runner-notice",runnerNotice);
    return()=>window.removeEventListener("skiff:runner-notice",runnerNotice);
  },[lang]);
  async function retryRunner() {
    const epoch=authEpoch.current;
    setRetryingRunner(true);
    try{await api.retryLocalRunner?.();}
    finally{if(epoch===authEpoch.current)setRetryingRunner(false);}
  }
  useEffect(() => {
    if (!api.subscribe || !state?.account || state.offline) return;
    const controller = new AbortController(),scopeEpoch=authEpoch.current;
    const isCurrent=()=>!controller.signal.aborted&&scopeEpoch===authEpoch.current;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let snapshotController:AbortController|undefined;
    let pending = false,
      refreshing = false,
      retryDelay = 100;
    const domains=new Set<string>(),sessionIds=new Set<string>();
    const deliverReminder=async(event:WorkspaceEvent)=>{
      const push=pushRef.current, next=workspaceRef.current;
      if(!push||!next)return;
      const notice=eventPush(event,next,lang==="en");
      if(!notice?.tag||push.seen.has(notice.tag))return;
      if(push.seen.size>=1024)push.seen.delete(push.seen.values().next().value!);
      push.seen.add(notice.tag);
      if(shouldSuppress(notice,(await viewing())<60000,visibleChatRef.current))return;
      await presentOnce(event.user_id+"."+notice.tag,()=>{if(push===pushRef.current)push.notices.notify(notice);});
    };
    const schedule = () => {
      pending = true;
      if (!timer && !refreshing) timer = setTimeout(refresh, retryDelay);
    };
    // Use the same single-flight queue as SSE. Events received during a
    // heartbeat sample are merged into the next snapshot.
    requestDeviceSync.current = () => {
      if (!isCurrent() || document.hidden) return;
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
      const requestedSessions=[...sessionIds],requestedDomains=[...domains],streamsBefore=liveChatsRef.current;
      if(requestedSessions.length>512)requestedDomains.push("sessions");
      domains.clear();sessionIds.clear();
      let applied=false;
      try {
        const epoch = revision.current;
        const next = await (api.sync?.({signal:snapshot.signal,domains:requestedDomains,sessionIds:requestedSessions.length<=512?requestedSessions:[]})??api.load(snapshot.signal));
        retryDelay = 100;
        if (
          isCurrent() && !snapshot.signal.aborted &&
          epoch === revision.current &&
          !mutationLock.current
        ) {
          applied=true;
          setState((prev) => {
            return reconcileWorkspace(prev,next);
          });
          if(requestedDomains.includes("projects"))setProjectHistoryRevision(value=>value+1);
          if(requestedDomains.includes("cloud_setup")) {
            setCloudCatalogRevision(value=>value+1);
            if(!next.offline)setCloudSuppressedUser(undefined);
          }
          updateLiveChats(settleLiveChats(liveChatsRef.current,streamsBefore,next));
        } else pending = true;
      } catch {
        // Preserve visible state and retry transient snapshot failures.
        pending = true;
        if(!snapshot.signal.aborted)retryDelay = Math.min(Math.max(1000, retryDelay * 2), 15_000);
      } finally {
        if(!applied){requestedDomains.forEach(d=>domains.add(d));requestedSessions.forEach(id=>sessionIds.add(id));}
        refreshing = false;
        if(immediatePending&&isCurrent()){immediatePending=false;retryDelay=100;void refresh();}
        else if (pending && isCurrent()) schedule();
      }
    };
    let restoring:AbortController|undefined, restoreAgain=false;
    const restoreStreams=()=>{
      if(!api.activeStreams||!isCurrent())return;
      if(restoring){restoreAgain=true;return;}
      const attempt=new AbortController();restoring=attempt;
      const before=liveChatsRef.current,at=new Date().toISOString();
      void api.activeStreams(attempt.signal).then(rows=>{
        if(!isCurrent()||attempt.signal.aborted)return;
        const next=applyActiveStreams(liveChatsRef.current,before,rows,at);
        updateLiveChats(next);
        for(const [id,chat] of next)if(!chat.closed&&chat!==before.get(id))sessionIds.add(id);
        if(sessionIds.size)schedule();
      }).catch(()=>{/* A later ready event or sequence gap retries restoration. */}).finally(()=>{
        if(restoring!==attempt)return;
        restoring=undefined;
        if(restoreAgain&&isCurrent()){restoreAgain=false;restoreStreams();}
      });
    };
    const resync = () => {
      setUsageRevision(n=>n+1);
      memorySaveStore.clear();
      domains.add("nodes");
      domains.add("profile");
      if(workspaceRef.current?.cloud_setup !== undefined)domains.add("cloud_setup");
      restoreStreams();schedule();
      setConnectorSyncVersion(value => value + 1);
      setProjectHistoryRevision(value=>value+1);
      void nodeApi.resyncActive();
    };
    let streamController:AbortController|undefined;
    let lastForeground=-Infinity, immediatePending=false;
    const offline=()=>{
      lastForeground=-Infinity;
      setReadyAccount(undefined);
    };
    const disconnectStream=()=>{
      setReadyAccount(undefined);
      streamController?.abort();
      memorySaveStore.clear();
    };
    const restartStream=()=>{
      disconnectStream();
      const attempt=new AbortController();streamController=attempt;
      void api.subscribe!(state.account!.user_id,attempt.signal,(event)=>{
        if(attempt.signal.aborted||!isCurrent())return;
        onChange(event);
      },()=>{
        if(attempt.signal.aborted||!isCurrent())return;
        setReadyAccount(undefined);
        memorySaveStore.clear();
      },()=>{
        if(!attempt.signal.aborted&&isCurrent()&&navigator.onLine!==false)setReadyAccount(state.account!.user_id);
      });
    };
    const foreground=()=>{
      if(document.hidden||!isCurrent()||Date.now()-lastForeground<300)return;
      lastForeground=Date.now();
      retryDelay=100;
      clearTimeout(timer);timer=undefined;
      pending=true;domains.add("nodes");domains.add("profile");
      if(workspaceRef.current?.cloud_setup !== undefined)domains.add("cloud_setup");
      // Ready shares this pending refresh; a stalled handshake must not
      // prevent foreground recovery.
      if(refreshing){immediatePending=true;snapshotController?.abort();}
      else if(api.sync)timer=setTimeout(refresh,100);
      else void refresh();
      // A suspended tab can retain a half-open fetch without receiving EOF.
      // Abort its watchdog/backoff and start a new subscription immediately.
      restartStream();
    };
    const onChange=(event?:import("./api/notifications").WorkspaceEvent)=>{
      if (!event) resync();
      else if(api.mode==="remote"&&event.user_id!==state.account!.user_id)return;
      else if (event.type==="token_usage.updated") setUsageRevision(n=>n+1);
      else if (event.type.startsWith("transfer.")) nodeApi.onEvent(event);
      else if(event.type.startsWith("chat.stream.")){
        const parsed=streamEvent(event);
        if(!parsed)return;
        const previous=liveChatsRef.current,next=applyStreamEvent(previous,event);
        updateLiveChats(next);
        const current=next.get(parsed.session_id);
        if(current?.gap||(current&&current.turn_id!==parsed.turn_id&&!current.retired?.includes(parsed.turn_id)&&!parsed.ended))restoreStreams();
        if(event.type==="chat.stream.end"||(next!==previous&&(event.type==="chat.stream.start"||previous.get(parsed.session_id)?.turn_id!==parsed.turn_id))){
          sessionIds.add(parsed.session_id);schedule();
        }
      } else if(event.type==="memory.save.status"){
        memorySaveStore.applyEvent(event);
      } else {
        if(event.type==="notice.ready"){void deliverReminder(event).catch(()=>{});return;}
        if(event.type==="notice.closed"){
          const tag=event.payload.notice_id;
          if(typeof tag==="string"&&/^[a-f0-9]{32}$/.test(tag)){
            pushRef.current?.seen.add(tag);
            void desktop?.clearPushNotices?.(tag).catch(()=>{});
          }
          return;
        }
        if(event.resource_type==="node"||event.resource_type==="node_agent"||event.type.startsWith("node.")||event.type==="cloud_storage.updated")domains.add("nodes");
        if(event.type==="node.updated"&&event.resource_id==="cloud"&&workspaceRef.current?.cloud_setup!==undefined)domains.add("cloud_setup");
        if(event.type==="profile.updated"||event.resource_type==="profile")domains.add("profile");
        if(event.resource_type==="bot"||event.type.startsWith("bot."))domains.add("bots");
        if (event.type === "worker.updated" || event.type === "project.updated" || event.type === "task.updated") domains.add("projects");
        if (event.type === "bot.updated" || event.type === "connector.updated")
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
        // Durable events invalidate projections; the cursor identifies exactly
        // which domains and sessions to reload, including missed events.
        if(event.resource_type==="session")sessionIds.add(event.resource_id);
        else if(typeof event.payload.session_id==="string")sessionIds.add(event.payload.session_id);
        schedule();
      }
    };
    restartStream();
    document.addEventListener("visibilitychange", foreground);
    window.addEventListener("online", foreground);
    window.addEventListener("offline", offline);
    window.addEventListener("pageshow", foreground);
    window.addEventListener("focus", foreground);
    return () => {
      requestDeviceSync.current = undefined;
      controller.abort();disconnectStream();snapshotController?.abort();restoring?.abort();
      clearTimeout(timer);
      window.removeEventListener("offline", offline);
      document.removeEventListener("visibilitychange", foreground);
      window.removeEventListener("online", foreground);
      window.removeEventListener("pageshow", foreground);
      window.removeEventListener("focus", foreground);
    };
  }, [state?.account?.user_id,state?.offline]);
  useEffect(() => {
    if (page !== "nodes" || !state?.account || state.offline || !requestDeviceSync.current) return;
    // Timestamp-only heartbeats and the mobile online cutoff emit no event.
    // Foreground and SSE ready already request nodes, so just rearm on resume.
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stop = () => clearTimeout(timer);
    const arm = () => {
      stop();
      if (document.hidden) return;
      timer = setTimeout(() => {
        requestDeviceSync.current?.();
        arm();
      }, 25_000);
    };
    requestDeviceSync.current();
    arm();
    document.addEventListener("visibilitychange", arm);
    window.addEventListener("focus", arm);
    window.addEventListener("pagehide", stop);
    window.addEventListener("pageshow", arm);
    const off = desktop?.onWindowHidden?.(stop);
    return () => {
      stop();
      off?.();
      document.removeEventListener("visibilitychange", arm);
      window.removeEventListener("focus", arm);
      window.removeEventListener("pagehide", stop);
      window.removeEventListener("pageshow", arm);
    };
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
      let data = await (recover?api.sync?.({domains:["nodes"]})??api.load():api.load());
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
      if(afterLogin)throw e;
      if(epoch===authEpoch.current)setError(cleanClientError(e,lang));
    }
  }
  const mutate: Mutate = async (action, onError) => {
    if(workspaceRef.current?.offline&&action.type!=="account.logout"){
      const message=lang==="zh"?"网络暂不可用，请在连接恢复后重试。":"Network unavailable. Try again when connected.";
      if(onError)onError(message);else noticeError(message);
      return false;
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
      const next = await (action.type==="task.reopen"?api.reopenProjectTask(action.task_id,action.summary,action.expected_version):api.mutate(action));
      if(epoch!==authEpoch.current)return false;
      if (action.type === "session.delete") {
        localTurns.abort(action.session_id);
        memorySaveStore.clearSession(action.session_id);
        const draft=drafts.byId(action.session_id);
        if(draft)drafts.remove(draft);
      } else if (action.type === "bot.delete") {
        for(const draft of drafts.values())if(draft.botId===action.bot_id)localTurns.abort(draft.draftSessionId);
        drafts.clearBot(action.bot_id);
        state?.sessions.filter(s => s.bot_id === action.bot_id).forEach(s => {localTurns.abort(s.session_id);memorySaveStore.clearSession(s.session_id);});
      } else if (action.type === "account.logout") {clearDrafts();localTurns.abort();memorySaveStore.clear();void clearUserAvatarCache();}
      lastCreatedId.current = next.created_id;
      if (action.type === "account.logout") {
        setSearchOpen(false);setMessageJump(undefined);
        nodeApi.clear();updateLiveChats(new Map());memorySaveStore.clear();
        setBotId("");
        setSessionId(null);
        setOpenedTabs([]);
        setPendingCloseId(undefined);
        setPendingDeleteMember(undefined);
        if (!desktop) setPanel(false);
        setCollapsedState([]);
        clearToasts();
        transferToasts.current.clear();
        setAccountProfile(undefined);setAccountCenterOpen(false);setSettingsTab(undefined);
        completedBotOperations.current.clear();
        notificationLocks.current.clear();
      }
      setState(prev => reconcileWorkspace(prev,next));
      if (action.type === "task.cancel") showToast(next.has_active_workers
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
      else if (action.type !== "account.upload-target" && action.type !== "session.read" && action.type !== "session.close" && action.type !== "bot.save" && action.type !== "bot.profile" && action.type !== "bot.delete" && action.type !== "worker.decision" && action.type !== "approval.answer" && action.type !== "node.save" && action.type !== "node.rename" && action.type !== "account.logout") noticeSuccess(lang === "zh" ? "已更新" : "Updated");
      return true;
    } catch (e) {
      if(epoch!==authEpoch.current)return false;
      if (await handleCloudConflict(e)) return false;
      if ((action.type.startsWith("task.") && e instanceof RemoteRequestError && e.status===409) || action.type==="approval.answer" || action.type === "workspace.action.answer" || action.type === "execution.confirm" || action.type === "worker.decision" || action.type === "project.relation.answer" || action.type === "session.retry") {
        // A rejected route can persist a fresh choice card with actual ready alternatives.
        try { const refreshed=await (api.sync?.(action.type==="workspace.action.answer"?{sessionIds:[action.session_id]}:undefined)??api.load());if(epoch===authEpoch.current)setState(prev=>reconcileWorkspace(prev,refreshed)); } catch { /* retain original failure */ }
        // An explicit expired response is authoritative even if a follow-up
        // snapshot is delayed or unavailable.
        if(action.type==="workspace.action.answer"&&e instanceof RemoteRequestError&&e.responseStatus==="expired"&&epoch===authEpoch.current)
          setState(prev=>prev?{...prev,sessions:prev.sessions.map(s=>s.session_id===action.session_id?{...s,messages:s.messages.map(m=>matchesWorkspaceAction(m,action)?{...m,card_status:"expired"}:m)}:s)}:prev);
      }
      if (action.type !== "session.read") {
        const raw = cleanClientError(e,lang);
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
        const projectError=action.type==="project.node.relation"&&e instanceof RemoteRequestError
          ? e.status===400?(lang==="zh"?"请输入不含凭据的一句话用途备注（最多 200 字）。":"Enter a one-line purpose without credentials, up to 200 characters.")
            : e.status===404?(lang==="zh"?"项目或设备已不存在。":"The project or device no longer exists."):undefined
          : action.type.startsWith("task.")&&e instanceof RemoteRequestError
            ? e.status===409?(lang==="zh"?"任务已变化，请核对最新内容后重试。":"Task changed. Check the latest details and try again.")
              : e.status===404?(lang==="zh"?"任务已不存在。":"The task no longer exists.")
                : e.status===400?(lang==="zh"?"请检查任务标题和摘要。":"Check the task title and summary."):undefined
            : undefined;
        const stage2Fallback=action.type==="task.reopen"?(lang==="zh"?"暂时无法重新打开任务，请稍后重试。":"Could not reopen the task. Try again later."):(action.type==="workspace.action.answer"||action.type==="project.node.relation"||action.type.startsWith("task."))?(lang==="zh"?"暂时无法保存，请稍后重试。":"Could not save. Try again later."):undefined;
        const taskGuard=e instanceof Error&&e.message.includes("请先完成或取消仍在推进的项目任务")
          ? (lang==="zh"?"请先完成或取消未完成的项目任务。":"Complete or cancel open project tasks first."):undefined;
        const safeMessage = workspaceError || taskGuard || projectError || stage2Fallback || (action.type.startsWith("schedule.") ? cleanClientError(scheduleErrorMessage(e, lang, state?.schedule_limits.max_active ?? 20),lang)
          : raw.includes("ACTIVE_WORKERS_EXIST") ? (lang === "zh" ? "仍有任务正在执行，请等待完成或停止后再删除。" : "Tasks are still running. Wait for them to finish or stop them before deleting.") : skillError);
        if (onError) onError(safeMessage || (action.type === "bot.delete"
          ? (lang==="zh"?"无法删除派派，请重试。":"Could not delete the Pai. Try again.")
          : raw));
        else noticeError(safeMessage || (lang==="zh"?"操作失败，请重试。":"Operation failed. Try again."));
      }
      return false;
    } finally {
      mutationLock.current = false;
    }
  };
  async function cancelTask(id: string, kind: "worker" | "collaboration"): Promise<boolean> {
    const epoch = authEpoch.current;
    let canceled = false;
    try {
      if (kind === "collaboration") await api.cancelCollaboration(id);
      else await api.cancelWorker(id);
      canceled = true;
      if (epoch === authEpoch.current)
        noticeSuccess(lang === "zh" ? "已请求取消任务" : "Task cancellation requested");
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
  async function submitMemberDeletion(id: string, onError: (message: string) => void) {
    if (!api.deleteBotAsync) return mutate({type: "bot.delete", bot_id: id}, onError);
    const epoch = authEpoch.current;
    const before = completedBotOperations.current.get(id) || 0;
    try {
      await api.deleteBotAsync(id);
      if (epoch !== authEpoch.current) return false;
      markBotDeleting(id, before);
      return true;
    } catch (e) {
      if (epoch === authEpoch.current) {
        const inProgress = e instanceof Error && (e.message === "DELETION_IN_PROGRESS" || (e as RemoteRequestError).code === "DELETION_IN_PROGRESS");
        onError(inProgress
          ? (lang==="zh"?"删除已在进行中。":"Deletion is already in progress.")
          : (lang==="zh"?"无法删除派派，请重试。":"Could not delete the Pai. Try again."));
      }
      return false;
    }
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
  const allSessions=(state?.sessions||[]).map(s=>{
    const active = visibleChat(liveChats, s) ?? localTurns.pending(s.session_id);
    const waiting = waitingCollaborations.has(s.session_id);
    const background = backgroundSessions.has(s.session_id) || sessionWorkers(s, state?.workers || []).some(w => isActiveWorker(w.status));
    const unread = s.unread_count > 0 && (latestReceipts.get(s.session_id) ?? 0) > (s.last_read_at ? Date.parse(s.last_read_at) : 0);
    if (!waiting && !background && !active && !unread) return s;
    return {...s, collaboration_needs_you: waiting, collaboration_unread: unread, background_running: background,
      ...(active ? {replying: true, status: "running" as const, last_message_at: Date.parse(active.startedAt)>Date.parse(s.last_message_at)?active.startedAt:s.last_message_at} : {})};
  });
  const sessions = recentSessions(allSessions.filter(s => s.bot_id === bot?.bot_id));
  // A closed connector conversation remains accessible through member history.
  const collapsed = reconcileCollapsedSessions(collapsedState, allSessions);
  function updateCollapsed(records: CollapsedSession[]) { setCollapsedState(records); }
  useEffect(() => {
    if (collapsed !== collapsedState) setCollapsedState(collapsed);
  }, [collapsed, collapsedState]);
  const collapsedIds = new Set(collapsed.map(s => s.session_id));
  // An empty compose slot belongs only to the current view. An upload reservation
  // may already exist in the workspace; it must not take a second sidebar slot.
  const temporaryChats = drafts.values();
  const validDrafts = new Set<ChatDraft>();
  const draftByBot = new Map<string, ChatDraft>();
  for (const draft of temporaryChats) {
    const attachments = attachmentDrafts.forScope({
      user_id: draft.accountScope, bot_id: draft.botId, session_id: draft.draftSessionId,
    });
    if (!drafts.hasContent(draft, attachments) && !localTurns.has(draft.draftSessionId)) continue;
    validDrafts.add(draft);
    // A separate delegated chat must not replace an earlier unsent draft.
    if (!draftByBot.has(draft.botId)) draftByBot.set(draft.botId, draft);
  }
  useEffect(() => {
    for (const draft of temporaryChats) {
      if (page === "bots" && draft.draftSessionId === sessionId) continue;
      if (!draft.submitting && !validDrafts.has(draft)) drafts.remove(draft);
    }
  });

  const visibleSessions = allSessions.filter(s => !drafts.byId(s.session_id) && !collapsedIds.has(s.session_id) &&
    (!s.connector_kind || !s.closed_at || openedTabs.includes(s.session_id)));
  const pendingClose = allSessions.find(s => s.session_id === pendingCloseId);
  const sessionsByBot = new Map<string, Session[]>();
  for (const s of visibleSessions) {
    const group = sessionsByBot.get(s.bot_id) ?? [];
    group.push(s);
    sessionsByBot.set(s.bot_id, group);
  }
  const draftPreviews = drafts.previews();
  const localRows = temporaryChats.filter(d => draftPreviews.has(d.draftSessionId)).map(d => d.session);
  const sidebar = [...sessionsByBot].flatMap(([id, rows]) => sidebarSessions(rows, draftByBot.has(id), draftPreviews));
  const sidebarRows = [...localRows, ...sidebar];
  const selectedSession = sessions.find((s) => s.session_id === sessionId);
  const activeDraft=bot&&sessionId?drafts.byId(sessionId):undefined;
  const draftSession=activeDraft&&activeDraft.botId===bot?.bot_id?(selectedSession??activeDraft.session):undefined;
  const visibleMemberSessions = sessionsByBot.get(bot?.bot_id ?? "") ?? [];
  const session = sessionId === null ? defaultSession(visibleMemberSessions) : selectedSession??draftSession;
  const loadHistory = async (id:string, before?:string, through?:string) => {
    if(!api.sync)return;
    const epoch=authEpoch.current;
    try {
      const next=await api.sync({history:{id,before,through}});
      if(epoch===authEpoch.current)setState(prev=>reconcileWorkspace(prev,next));
    } catch(error) { if(epoch===authEpoch.current)noticeError(cleanClientError(error,lang)); }
  };
  useEffect(()=>{
    if(page==="bots" && session?.history_pending)void loadHistory(session.session_id);
  },[page,session?.session_id,session?.history_pending]);
  useEffect(()=>{
    if(composerFocus && (page!=="bots" || draftSession?.session_id!==composerFocus.targetSessionID))
      setComposerFocus(undefined);
  },[composerFocus,page,draftSession?.session_id]);
  // Durable transcript rows win over optimistic display immediately, not
  // when the potentially long-running original synchronous POST returns.
  useEffect(()=>{if(state)localTurns.observe(state.sessions);},[state]);
  const outbox = session ? localTurns.visible(session) : [];
  const visibleStream = conversationReply(liveChats, session);
  const previewMemoryMode = api.mode === "preview" && typeof window !== "undefined"
    ? previewMemorySaveMode(window.location.search)
    : undefined;
  const previewMemoryTarget = useRef<string | undefined>(undefined);
  if (previewMemoryMode && !previewMemoryTarget.current && session?.session_id) {
    previewMemoryTarget.current = session.session_id;
  }
  const visibleMemorySave = session
    ? memorySaveStatuses.get(session.session_id) ??
      (previewMemoryMode && previewMemoryTarget.current === session.session_id
        ? previewMemorySaveSample(previewMemoryMode, session.session_id, lang)
        : undefined)
    : undefined;
  // Keep explicitly opened history in the tab strip without expanding the sidebar budget.
  const openTabs = sidebar.filter(s => s.bot_id === bot?.bot_id);
  const shortcutIds = new Set(openTabs.map(s => s.session_id));
  openTabs.push(...recentSessions(visibleMemberSessions.filter(s => openedTabs.includes(s.session_id) && !shortcutIds.has(s.session_id))));
  const memberDrafts = temporaryChats
    .filter(d => d.botId === bot?.bot_id && (d === activeDraft || validDrafts.has(d)))
    .map(d => d.session);
  const draftIds = memberDrafts.map(s => s.session_id);
  const titleTabs = [...openTabs, ...memberDrafts];
  const previousTabs = useRef<{bot?: string; ids: string[]}>({ids: []});
  useEffect(() => {
    if (!state?.account || showCloudSetup) return;
    const valid = openedTabs.filter(id => allSessions.some(s => s.session_id === id));
    if (sessionId === null && bot) {
      if (previewMemoryMode && !session && sidebar[0]) {
        setBotId(sidebar[0].bot_id);
        setSessionId(sidebar[0].session_id);
      } else {
        setSessionId(session?.session_id || "");
      }
    } else if (sessionId && !selectedSession && !draftSession) {
      const available = new Set(openTabs.map(s => s.session_id));
      const adjacent = previousTabs.current.bot === bot?.bot_id
        ? adjacentTab(previousTabs.current.ids, sessionId, available)
        : undefined;
      setSessionId(adjacent || openTabs[0]?.session_id || "");
    }
    if (session && !draftSession && !collapsedIds.has(session.session_id) && !valid.includes(session.session_id)) valid.push(session.session_id);
    if (valid.length !== openedTabs.length || valid.some((id, i) => id !== openedTabs[i])) setOpenedTabs(valid);
    previousTabs.current = {bot: bot?.bot_id, ids: openTabs.map(s => s.session_id)};
  }, [state, bot?.bot_id, sessionId, selectedSession, session?.session_id, openedTabs, showCloudSetup]);
  useEffect(() => {
    const listener = () => setDocumentVisible(!document.hidden);
    document.addEventListener("visibilitychange", listener);
    return () => document.removeEventListener("visibilitychange", listener);
  }, []);
  useEffect(() => {
    if (
      !session ||
      !session.unread_count ||
      showCloudSetup ||
      page !== "bots" ||
      drawer ||
      !documentVisible ||
      visibleStream?.session_id === session.session_id
    )
      return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      if (cancelled) return;
      if (mutationLock.current) {
        timer = setTimeout(read, 150);
        return;
      }
      if (
        !(await mutate({
          type: "session.read",
          session_id: session.session_id,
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
    session?.unread_count,
    session?.last_message_at,
    page,
    drawer,
    documentVisible,
    showCloudSetup,
    visibleStream?.session_id,
  ]);
  const currentGroup = state?.groups.find((g) => g.group_id === groupId);
  const currentProject =
    state?.projects.find((p) => p.project_id === selected.projects);
  const personalSkills = state?.skills.filter(s=>s.builtin!==true) || [];
  const currentSkill = personalSkills.find(s=>s.skill_id===selected.skills);
  const nodesByName = useMemo(() => {
    const collator = new Intl.Collator(lang,{numeric:true});
    return (state?.nodes || []).filter(node => node.type !== "cloud" && node.device_type !== "browser" && !node.ephemeral && node.owned !== false && !node.node_id.startsWith("browser-")).sort((a,b) =>
      collator.compare(nodeListName(a,lang),nodeListName(b,lang)) || a.node_id.localeCompare(b.node_id));
  }, [state?.nodes,lang]);
  const currentNode = nodesByName.find(n => n.node_id === selected.nodes) || nodesByName[0];
  useEffect(()=>{if(!engineOpen)setCloudDeferredUser(prev=>prev?.workspace ? prev : undefined);},[engineOpen]);
  const closeProject = () => {setTaskFocus(undefined);setGroupId("");setSelected(s=>({...s,projects:undefined}));};
  const switchPage = (p: Page) => {
    setMessageJump(undefined);
    setSearchOpen(false);
    closeProject();
    setPage(p);
    setDrawer(false);
    if (!desktop) setPanel(false);
    setAccountPinned(false);
  };
  const select = (p: Page, id: string) => {
    if (p === "nodes" && state?.nodes.some(n => n.type === "cloud" && n.node_id === id)) { setEngineOpen(true); return; }
    setMessageJump(undefined);
    if (p === "projects") {setGroupId("");setTaskFocus(undefined);}
    setSelected((s) => ({ ...s, [p]: id }));
    setPage(p);
    setDrawer(false);
    if (!desktop) setPanel(false);
  };
  const selectGroup = (id: string) => {
    setMessageJump(undefined);
    setSelected(s=>({...s,projects:undefined}));
    setGroupId(id);
    setPage("projects");
    setDrawer(false);
    if (!desktop) setPanel(false);
  };
  // Project navigation selects the member and restores its pending new chat first.
  const selectBot = (id: string) => {
    const owner = state?.bots.find(b => b.bot_id === id);
    if (!owner || owner.deleting_at) return;
    closeProject();
    const target = draftByBot.get(id)?.draftSessionId ?? sidebar.find(s => s.bot_id === id)?.session_id;
    if (target) selectSession(target, id);
    else void newSession(owner);
  };
  const selectSession = (id: string, owner = allSessions.find(s => s.session_id === id)?.bot_id) => {
    setMessageJump(undefined);
    const draft=drafts.byId(id);
    if(draft){showDraft(draft);return;}
    if (collapsedIds.has(id)) updateCollapsed(collapsed.filter(s => s.session_id !== id));
    setOpenedTabs(tabs => tabs.includes(id) ? tabs : [...tabs, id]);
    if (owner) setBotId(owner);
    setSessionId(id);
    setPage("bots");
    setDrawer(false);
    if (overlayPanel) setPanel(false);
  };
  pushNavigate.current = (raw:string)=>{
    const request=++pushNavigationRevision.current,epoch=authEpoch.current,account=workspaceRef.current?.account?.user_id;
    if(!account)return;
    const current=()=>request===pushNavigationRevision.current && epoch===authEpoch.current && account===workspaceRef.current?.account?.user_id;
    const dismiss=()=>{closeProject();setSearchOpen(false);setAccountCenterOpen(false);setSettingsTab(undefined);setAccountPinned(false);};
    const home=()=>{dismiss();setPage("bots");setBotId("");setSessionId("");setDrawer(false);};
    void (async()=>{
      try{
        const result=await resolvePushTarget(raw,account,target=>api.sync?.({domains:["bots"],sessionIds:[target.session]})??api.load());
        if(!current())return;
        if(!result){home();return;}
        setState(previous=>reconcileWorkspace(previous,result.workspace));
        dismiss();selectSession(result.target.session,result.target.bot);
      }catch{if(current())home();}
    })();
  };
  async function navigateSearchHit(hit: SearchHit, signal: AbortSignal) {
    const epoch = authEpoch.current, account = state?.account?.user_id;
    // The forced snapshot refresh includes complete transcripts, even beyond
    // the sidebar shortcuts or a closed connector. Revalidate against
    // the owner's current projection on every click; never create a chat.
    const options = hit.group === "projects"
      ? {domains:["projects", "groups"], signal}
      : {domains:["bots"], sessionIds:[hit.item.session_id], signal};
    let next = await (api.sync?.(options) ?? api.load(signal));
    if (api.sync && hit.group!=="projects") {
      const id=hit.item.session_id, row=next.sessions.find(s=>s.session_id===id);
      const through=hit.group==="messages"?hit.item.message_id:undefined;
      if(row?.history_pending || (through && row?.next_before_cursor && !row.messages.some(m=>m.message_id===through)))
        next=await api.sync({history:{id,before:row.history_pending?undefined:row.next_before_cursor,through},signal});
    }
    signal.throwIfAborted();
    if (epoch !== authEpoch.current || account !== workspaceRef.current?.account?.user_id || account !== next.account?.user_id)
      throw new DOMException("Account changed", "AbortError");
    if (next.offline) throw Error("Network unavailable");
    setState(previous => reconcileWorkspace(previous, next));
    if (hit.group === "projects") {
      const item = hit.item;
      if (item.kind === "group") {
        if (!next.groups.some(g => g.group_id === item.id)) throw new RemoteRequestError("Missing group", 404);
        selectGroup(item.id);
      } else {
        if (!next.projects.some(p => p.project_id === item.id)) throw new RemoteRequestError("Missing project", 404);
        select("projects", item.id);
        if (item.matched_field==="task_code") setTaskFocus(item.snippet.split(" ")[0]);
      }
    } else {
      const item = hit.item;
      const original = next.sessions.find(s => s.session_id === item.session_id && s.bot_id === item.bot_id && !s.deleting_at);
      if (!original || !next.bots.some(b => b.bot_id === item.bot_id && !b.deleting_at) ||
          (hit.group === "messages" && !original.messages.some(m => m.message_id === hit.item.message_id)))
        throw new RemoteRequestError("Missing chat or message", 404);
      closeProject();
      selectSession(item.session_id, item.bot_id);
      if (hit.group === "messages") setMessageJump({sessionId:item.session_id, messageId:hit.item.message_id});
    }
  }
  const [chatTask,setChatTask]=useState<string>();
  const viewedSession = page === "bots" && !searchOpen && !chatTask && !state?.offline && !(mobile && (drawer || panel))
    ? session?.session_id ?? null : null;
  visibleChatRef.current = viewedSession;
  useEffect(()=>displayChat(viewedSession),[viewedSession,state?.account?.user_id]);
  useEffect(()=>setChatTask(undefined),[sessionId,page]);
  const taskDetail=chatTask&&[...state?.tasks??[],...state?.projects.flatMap(p=>p.tasks??[])??[]].find(t=>t.id===chatTask);
  const openTaskChat = async (owner: string, id: string, activity?:Partial<import("./api/models").ProjectActivity>) => {
    const jump=(sessions:Workspace["sessions"])=>{
      const messages=sessions.find(s=>s.session_id===id)?.messages??[];
      const match=activity&&messages.find(m=>m.task_card?.id===activity.id||m.question_card?.activity_id===activity.id||m.question_card?.collaboration?.id===activity.id||m.message_id===activity.id);
      const time=Date.parse(activity?.updated_at??"");
      const nearby=Number.isFinite(time)&&!activity?.message_id&&!match
        ? messages.filter(m=>m.created_at).sort((a,b)=>Math.abs(Date.parse(a.created_at)-time)-Math.abs(Date.parse(b.created_at)-time))[0]
        : undefined;
      const messageId=activity?.message_id||match?.message_id||nearby?.message_id||activity?.id;
      setChatTask(undefined);
      closeProject();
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
  const closeSessionTab = async (id: string, confirmed = false) => {
    const draft=drafts.byId(id);
    if(draft&&!allSessions.some(s=>s.session_id===id)){
      localTurns.abort(id);
      drafts.remove(draft);
      setSessionId(current=>current===id?openTabs.at(-1)?.session_id||"":current);
      return;
    }
    const closing = allSessions.find(s => s.session_id === id);
    if (!closing) return;
    if (!confirmed && sessionAttentionLabels(closing, lang).length) {
      setPendingCloseId(id);
      return;
    }
    if (!closing.closed_at && !await mutate({type:"session.close", session_id:id}, () => noticeError(lang==="zh"?"无法关闭会话，请重试。":"Could not close the chat. Try again."))) return;
    setCollapsedState(records => [...records.filter(s => s.session_id !== id), collapsedSessionSnapshot(closing)]);
    setPendingCloseId(pending => pending === id ? undefined : pending);
    setOpenedTabs(tabs => tabs.filter(tab => tab !== id));
    if(draft)drafts.remove(draft);
    const ownIds = openTabs.map(tab => tab.session_id);
    const adjacent = adjacentTab(ownIds, id, new Set(ownIds.filter(tab => tab !== id)));
    setSessionId(current => current === id ? adjacent || "" : current);
  };
  function activateDraft(ownerId:string, fresh=false) {
    const draft=drafts.open(ownerId,fresh);
    if(draft)showDraft(draft);
    return draft;
  }
  function showDraft(draft:ChatDraft) {
    setMessageJump(undefined);
    setBotId(draft.botId);
    setSessionId(draft.draftSessionId);
    setComposerFocus({targetSessionID:draft.draftSessionId, requestSeq:++composerFocusSeq.current});
    setPage("bots");
    setDrawer(false);
    if(overlayPanel)setPanel(false);
  }
  async function newSession(forBot = bot) {
    if(!forBot||forBot.deleting_at)return;
    activateDraft(forBot.bot_id);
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
    if(!bot||!state?.account||!session||!files.length||activeDraft?.submitting)return;
    const epoch=authEpoch.current;
    const id=session.session_id,scope={user_id:state.account.user_id,bot_id:bot.bot_id,session_id:id};
    const draft=draftSession?activeDraft:undefined;
    if(draft?.clientMessageId&&!draft.prepared){
      // An uncertain first text admission must be reconciled or retried
      // before reserving its ID for another operation.
      showToast(lang==="zh"?"请先重试发送上一条消息。":"Retry the previous send first.");
      return;
    }
    const images=desktop?files:files.filter(isChatImage);
    const documents=desktop?[]:files.filter(file=>!isChatImage(file));
    const prepare=draft?()=>prepareAttachmentSession(draft):undefined;
    const slot=drafts.localFiles(id);
    if(images.length)await attachmentDrafts.add(images,scope,prepare,draft?attachment=>{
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
    // Sequential admission avoids contending for this account’s storage lease.
    // A failed transfer must not discard previously completed references.
    const finishUpload = slot.beginUpload();
    if (draft) drafts.update(draft, {uploadingFiles:true});
    try {
      for (const file of documents) {
        if (epoch!==authEpoch.current || draft && !drafts.isCurrent(draft)) return;
        const ref=await uploadDeviceFile(file,{state,lang,bot_id:scope.bot_id,session_id:id,api,transfers:nodeApi,prepare});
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
    project_id?: string,
    attachments: Attachment[] = [],
    delivery: "queue" | "interrupt" | "enqueue" = "queue",
    localFiles: LocalFileRef[] = [],
  ) {
    if (!bot || !session || state?.offline) return false;
    return sendTo({bot,session,draft:draftSession?activeDraft:undefined},content,agent_id,dispatch,project_id,attachments,delivery,localFiles);
  }
  async function sendTo(
    {bot,session,draft}:{bot:Bot;session:Session;draft?:ChatDraft},
    content:string,
    agent_id:string,
    dispatch?:boolean,
    project_id?:string,
    attachments:Attachment[]=[],
    delivery:"queue"|"interrupt"|"enqueue"="queue",
    localFiles:LocalFileRef[]=[],
    retry?:LocalTurn,
  ) {
    const id = session.session_id;
    if(draft?.submitting||draft?.preparing||draft&&!retry&&localTurns.has(id))return false;
    const composer=drafts.composer(id);
    const reply=!retry && !draft ? composer.reply : undefined;
    const replyKey=reply && composer.replyKey(JSON.stringify([content,attachments.map(a=>a.id),localFiles,delivery]));
    const turn = localTurns.begin({session_id:id,content,attachments,local_files:localFiles,agent_id,dispatch,project_id,delivery,reply},retry,replyKey);
    if(!turn)return false;
    const {controller,clientMessageId} = turn;
    const originalText = draft?.text;
    if(draft)drafts.update(draft,{submitting:true,clientMessageId,...(!retry?{text:""}:{})});
    const epoch = authEpoch.current;
    let receiptRevision=++revision.current,lateFirstReceipt=false;
    try {
      // A valid file selection may have reserved an empty server shell even
      // if its upload failed. Reuse that exact ID conventionally.
      if(draft?.preparationAttempted&&!draft.prepared)await prepareAttachmentSession(draft);
      const lazy=draft&&!draft.prepared;
      const sent = await api.send(
        {
          ...(lazy?{new_session_id:id,bot_id:bot.bot_id}:{session_id:id,bot_id:bot.bot_id}),client_message_id:clientMessageId,
          content, agent_id, dispatch, project_id, delivery, reply,
          signal:controller.signal, attachment_ids:attachments.map(a=>a.id),
          ...(localFiles.length?{local_files:localFiles}:{}),
          onAccepted(message, authoritative) {
            if(controller.signal.aborted||epoch!==authEpoch.current||authoritative.session_id!==id||authoritative.bot_id!==bot.bot_id||
                workspaceRef.current?.account?.user_id!==state?.account?.user_id||!workspaceRef.current?.bots.some(b=>b.bot_id===bot.bot_id&&!b.deleting_at))return;
            lateFirstReceipt=Boolean(draft&&turn.accepted);
            localTurns.accepted(turn,message.message_id);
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
        // A late first receipt cannot replace a newer SSE snapshot or the
        // user's selected chat. Its own authoritative row was merged above.
        if(!draft||(!lateFirstReceipt&&receiptRevision===revision.current)||!turn.accepted){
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
      const restore=()=>{
        if(epoch!==authEpoch.current||controller.signal.aborted)return false;
        if(draft)drafts.update(draft,{clientMessageId:undefined,text:draft.text||originalText||content});
        if(retry){
          if(!draft&&!drafts.composer(id).read())drafts.composer(id).setText(content);
          drafts.localFiles(id).add(localFiles);
        }
        return false;
      };
      if (turn.accepted) return true;
      if (await handleCloudConflict(e)) return restore();
      // A lost response is not evidence of a failed admission. Look for
      // the exact intent, even if this was the first send in a new session.
      try {
        const signal=AbortSignal.timeout(5000);
        const refreshed=await (api.sync?.({sessionIds:[id],domains:reply?["projects"]:undefined,signal})??api.load(signal));
        if(turn.accepted||controller.signal.aborted||epoch!==authEpoch.current||workspaceRef.current?.account?.user_id!==state?.account?.user_id)return true;
        localTurns.observe(refreshed.sessions);
        setState(prev => reconcileWorkspace(prev,refreshed.offline&&turn.accepted&&prev?{...prev,offline:true}:refreshed));
        updateLiveChats(settleLiveChats(liveChatsRef.current,new Map(),refreshed));
      } catch { /* preserve last known authoritative state */ }
      if(reply && !turn.accepted && !controller.signal.aborted && epoch===authEpoch.current){
        noticeError(e instanceof RemoteRequestError && e.status===409
          ? (lang==="zh"?"引用已变化，请重新选择。":"The original changed. Select it again.")
          : (lang==="zh"?"未能确认发送结果，请核对后重试。":"Delivery is unconfirmed. Check the chat before retrying."));
        return false;
      }
      const stopped=e instanceof RemoteRequestError&&e.status===409&&/session was reset or deleted|会话已重置或删除/i.test(e.message);
      if(turn.accepted||stopped||(e instanceof RemoteRequestError&&e.message_id)){
        if(draft&&turn.accepted)promoteDraft(id);
        attachmentDrafts.consume(attachments);return true;
      }
      if(controller.signal.aborted||epoch!==authEpoch.current)return true;
      if(!(e instanceof RemoteRequestError&&e.status>=400&&e.status<500&&![408,429,499].includes(e.status))){
        localTurns.fail(turn);
        return true; // The outbox now owns the text and all references.
      }
      restore();
      if(draft&&e.code==="SESSION_ID_CONFLICT"&&drafts.isCurrent(draft)){
        const text=draft.text;
        const replacement=drafts.open(draft.botId,true);
        if(replacement){
          drafts.update(replacement,{text});
          drafts.moveLocalFiles(id,replacement.draftSessionId);
          setSessionId(current=>current===id?replacement.draftSessionId:current);
        }
        drafts.remove(draft);
      }
      // Older gateways could reject a busy conversation. Preserve the draft
      // without telling the user that an accepted turn failed.
      if(e.status===409&&/session (?:is )?busy/i.test(e.message))return false;
      const {code}=e;
      const hint=quotaErrorMessage(code,lang)??attachmentErrorMessage(code,lang);
      noticeError(hint??(code === "APPROVAL_EXPIRED" || code === "SESSION_ENGINE_UNAVAILABLE" || code === "SESSION_CLOSED"
        ? cleanClientError(e,lang)
        : (lang === "zh" ? "消息未发送，请检查内容和附件后重试。" : "Check the message and attachments, then try again.")));
      return false;
    } finally {
      if(draft)drafts.update(draft,{submitting:false});
      if(!turn.failed)localTurns.finish(turn);
    }
  }
  function retryLocal(turn:LocalTurn) {
    if(!session||!bot||session.session_id!==turn.session_id||!turn.failed)return;
    void sendTo({bot,session,draft:drafts.byId(turn.session_id)},turn.content,turn.agent_id,turn.dispatch,turn.project_id,
      turn.attachments,turn.delivery,turn.local_files,turn);
  }
  function discardLocal(turn:LocalTurn) {
    if(!turn.failed)return;
    localTurns.finish(turn);
    const draft=drafts.byId(turn.session_id);
    if(draft)drafts.update(draft,{clientMessageId:undefined});
  }
  async function chatOperation(action: Extract<Action,{type:"session.stop"|"session.queue.cancel"|"session.queue.interrupt"}>) {
    if(workspaceRef.current?.offline)return false;
    const epoch=authEpoch.current, before=liveChatsRef.current;
    try {
      revision.current++;
      const next=await api.mutate(action);
      if(epoch!==authEpoch.current)return false;
      localTurns.observe(next.sessions);
      setState(prev=>reconcileWorkspace(prev,next));updateLiveChats(settleLiveChats(liveChatsRef.current,before,next));
      if(action.type==="session.stop" && action.scope==="all" && !next.sessions.find(s=>s.session_id===action.session_id)?.runtime_activity?.running)
        noticeSuccess(lang==="zh"?"已停止本会话的运行":"Chat activity stopped");
      return true;
    } catch(error) {
      if(epoch!==authEpoch.current)return false;
      if(await handleCloudConflict(error))return false;
      if(error instanceof RemoteRequestError&&error.status===409) {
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
  async function create(
    type: SimpleCreation,
    name: string,
    link: string,
    body: string,
    onError: (message:string)=>void = noticeError,
  ) {
    if (!state) return false;
    let action: Action;
    let id: string;
    if (type === "bot") {
      const description=body.trim();
      if(!description)return false;
      const ella=state.bots.find(b=>!b.deleting_at&&b.kind==="secretary");
      if(!ella){
        onError(lang==="zh"?"当前工作台找不到艾拉，暂时无法新建派派。":"Ella is missing from this workspace. A new Pai cannot be created right now.");
        return false;
      }
      if(state.offline){
        onError(lang==="zh"?"网络暂不可用，请连接后重试。":"Network unavailable. Reconnect and try again.");
        return false;
      }
      const draft=activateDraft(ella.bot_id,true);
      if(!draft)return false;
      closeProject();
      setCreation(null);
      const content=paiCreationMessage(description,lang);
      // Pass the new draft explicitly; the selected bot/session from this
      // render still belong to the conversation the user was viewing.
      drafts.update(draft,{text:content});
      void sendTo({bot:ella,session:draft.session,draft},content,"",false);
      return true;
    }
    if (type === "skill") {
      id = uid("skill");
      const skill: Skill = {
        skill_id: id,
        name,
        description: "",
        version: "1.0.0",
        source_type: link ? "link" : "manual",
        source_ref: link,
        content: body || "# " + name,
      };
      action = { type: "skill.save", skill };
    } else return false;
    if (await mutate(action)) {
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
  const logoutButton = (
    <button onClick={() => void mutate({ type: "account.logout" })}>
      <LogOut size={16} strokeWidth={1.5} />
      {lang === "zh" ? "退出登录" : "Sign out"}
    </button>
  );
  const cloudNode = state?.nodes.find(node => node.type === "cloud");
  const setup = state?.cloud_setup;
  const summary = setup?.user_managed_models === false ? (lang==="zh"?"平台统一配置":"Managed by the platform") : setup?.logged_in_count
    ? (lang==="zh" ? `已连接 ${setup.logged_in_count} 个账号` : `${setup.logged_in_count} connected`) : "";
  const engineTitle = lang==="zh" ? "派派引擎" : "Pai Engine";
  function openEngine() {
    setAccountPinned(false);
    setEngineOpen(true);
  }
  const engineEntry = <button type="button" className="pai-engine-entry" onClick={openEngine}>
    <span className="pai-engine-header">
      <Cpu size={20} aria-hidden="true"/>
      <span><strong>{engineTitle}</strong><small>{summary || (lang==="zh" ? "点击配置引擎" : "Set up Pai Engine")}</small></span>
      <ChevronRight size={16} aria-hidden="true"/>
    </span>
    <CloudStorage node={cloudNode} lang={lang}/>
  </button>;
  const usageTitle=lang==="zh"?"Token 统计":"Token Usage";
  const usagePanel=<TokenUsagePanel key={cloudUser} lang={lang} revision={usageRevision}/>;
  const extensionEntries = <>
    <button type="button" className="profile-link profile-item" onClick={()=>{setAccountPinned(false);setSecretsOpen(true);}}>
      <KeyRound size={20} aria-hidden="true"/>{lang==="zh"?"密钥":"Secrets"}
      <ChevronRight size={17} aria-hidden="true"/>
    </button>
    <button type="button" className="profile-link profile-item" onClick={()=>{setAccountPinned(false);setMcpOpen(true);}}>
      <Server size={20} aria-hidden="true"/>{lang==="zh"?"MCP 服务":"MCP servers"}
      <ChevronRight size={17} aria-hidden="true"/>
    </button>
  </>;
  const accountOptions = (
    <>
      <div className="account-identity">
        <UserAvatar
          avatarUrl={userAvatarUrl}
          fallback={(accountProfile?.name||state?.account?.name)?.slice(0, 1) || "我"}
          className="large"
        />
        <div>
          <strong>{accountProfile?.name||state?.account?.name}</strong>
          <small>{accountProfile?accountProfile.email:state?.account?.email}</small>
        </div>
      </div>
      <div className="account-options">
        <button onClick={()=>{setAccountPinned(false);setAccountCenterOpen(true);}}>
          <UserRound size={16} strokeWidth={1.5}/>
          {lang==="zh"?"账号中心":"Account Center"}<ChevronRight size={14}/>
        </button>
        <button type="button" className="pai-engine-entry" onClick={openEngine}>
          <Cpu size={16} strokeWidth={1.5} aria-hidden="true"/>
          {engineTitle}<ChevronRight size={14} aria-hidden="true"/>
        </button>
        {extensionEntries}
        <button onClick={()=>openSettings()}>
          <Settings2 size={16} strokeWidth={1.5}/>
          {lang==="zh"?"设置":"Settings"}<ChevronRight size={14}/>
        </button>
        <div className="menu-divider" />{logoutButton}
      </div>
    </>
  );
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
    return <LoginScreen login={() => load(true)} callbackError={callbackError} lang={lang} language={language} setLanguage={setLanguage} theme={resolvedTheme} />;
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
  const profileProps = {
    lang, preview: api.mode === "preview", language, theme, setTheme, regionBusy,
    setLanguage: (value: typeof language) => void saveRegion({preferred_locale:value==="system"?null:value==="zh"?"zh-CN":"en-US"}),
    timezone: state.profile?.preferred_timezone || "",
    defaultTimezone: state.profile?.default_timezone,
    setTimezone: (value:string) => void saveRegion({preferred_timezone:value || null}),
    account: state.account, accountName: accountProfile?.name ?? state.account.name,
    accountEmail: accountProfile ? accountProfile.email || accountProfile.phone || "" : state.account.email,
    avatarUrl: userAvatarUrl, offline: state.offline, nodes: state.nodes,
    uploadTarget: state.default_upload_node_id,
    setUploadTarget: (node_id: string) => mutate({type:"account.upload-target",node_id},()=>{}),
    close: () => setSettingsTab(undefined),
    openAccount: () => setAccountCenterOpen(true),
  };
  const accountDialog = accountCenterOpen && <AccountCenter account={state.account} lang={lang} preview={api.mode==="preview"} close={()=>setAccountCenterOpen(false)} updated={setAccountProfile} userProfile={state.profile} avatarUrl={userAvatarUrl} offline={state.offline} onUploadAvatar={api.uploadUserAvatar?handleUploadUserAvatar:undefined} onDeleteAvatar={api.deleteUserAvatar?handleDeleteUserAvatar:undefined} deleted={async()=>{setAccountCenterOpen(false);await clearUserAvatarCache();if(api.mode==="remote")await clearDeletedAccount();else await mutate({type:"account.logout"});}}/>;
  if (showCloudSetup && state.cloud_setup) return <DirectoryContext.Provider value={directory}>
    {accountDialog}
    <CloudOnboarding key={cloudUser} theme={resolvedTheme} client={api} lang={lang} setup={state.cloud_setup} revision={cloudCatalogRevision} offline={state.offline}
      onDefer={!desktop && cloudUser ? ()=>setCloudDeferredUser({user:cloudUser,workspace:true}) : undefined}
      onProjection={applyCloudProjection} onModeChange={cloudModeChanged} onSignOut={()=>void mutate({type:"account.logout"})}
      chrome={<WindowBar bridge={desktop} lang={lang}/>}/>
  </DirectoryContext.Provider>;
  const notificationCenter = (profile=false) => <NotificationCenter profile={profile} decisions={attentionEntries(state,lang)} openDecision={entry=>{
    closeProject();selectSession(entry.session,entry.bot);
    if(entry.message)setMessageJump({sessionId:entry.session,messageId:entry.message});
  }} placement={mobile?"below":"above"} lang={lang} notifications={state.notifications || []} deletingBots={new Set(state.bots.filter(b => b.deleting_at).map(b => b.bot_id))} action={notificationAction} />;
  const sidebarTitle = pageName(page, lang);
  const showList = page !== "profile" && page!=="projects" && page!=="tasks" && page !== "schedules";
  const mobileNotification = mobile ? notificationCenter() : undefined;
  const compactDevices = mobile && page === "nodes" && (drawer || !currentNode);
  const mobileEmptyHeader = mobile && ((page === "bots" && !bot) || (page === "skills" && !currentSkill) || compactDevices);
  const resourceEpoch = authEpoch.current, owner = state.account.user_id;
  const detail =
    page === "bots" ? (
      bot ? (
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
          newDrafts={memberDrafts}
          draftPreviews={draftPreviews}
          sessions={sessions}
          selectSession={selectSession}
          newSession={() => void newSession()}
          closeSession={closeSessionTab}
          mutate={mutate}
          cancelWorker={id => cancelTask(id, "worker")}
          cancelCollaboration={id => cancelTask(id, "collaboration")}
          send={send}
          outbox={outbox} retryLocal={retryLocal} discardLocal={discardLocal}
          chatOperation={chatOperation}
          attachmentApi={api}
          connectorApi={api}
          connectorSyncVersion={connectorSyncVersion}
          cloudRevision={cloudCatalogRevision}
          openConnectorSession={openConnectorSession}
          attachmentDrafts={attachmentDrafts.forScope(state.account&&session?{user_id:state.account.user_id,bot_id:bot.bot_id,session_id:session.session_id}:undefined).filter(d=>!session||!localTurns.reservedAttachments(session.session_id).has(d.attachment?.id||""))}
          draftSessionIds={[
            ...drafts.pendingSessionIds(), ...localTurns.sessionIds(),
            ...attachmentDrafts.drafts.filter(d => d.user_id === state.account?.user_id && d.bot_id === bot.bot_id).map(d => d.session_id),
          ]}
          uploadFiles={uploadFiles}
          removeAttachment={draft=>void attachmentDrafts.remove(draft)}
          attachmentError={noticeError}
          openList={() => setDrawer(true)}
          openRunning={(id,task)=>{
            if(task) setChatTask(task.id);
            else if(session) {
              const order=state.collaborations?.find(c=>c.id===id);
              const source=session;
              if(order&&!order.origin_message_id&&!source?.messages.some(m=>m.question_card?.collaboration?.id===id)) selectSession(order.target_session_id);
              else void openTaskChat(session.bot_id,session.session_id,{id,message_id:order?.origin_message_id});
            }
          }}
          messageJump={searchOpen ? undefined : messageJump}
          earlier={loadHistory}
          jumpToMessage={async messageId=>{
            if(!session)return;
            const id=session.session_id;
            if(session.next_before_cursor&&!session.messages.some(m=>m.message_id===messageId))
              await loadHistory(id,session.next_before_cursor,messageId);
            setMessageJump({sessionId:id,messageId});
          }}
          finishMessageJump={jump => setMessageJump(current => current === jump ? undefined : current)}
          openNode={(id) => select("nodes", id)}
          openProject={(id) => select("projects", id)}
          openGroup={selectGroup}
          // Resizing must not put a newly modal desktop drawer above Pai Engine.
          panel={panel && !(desktop && narrowPanel && engineOpen)}
          panelLayout={!desktop ? "web-drawer" : narrowPanel ? "drawer" : "inline"}
          notificationEntry={mobileNotification}
          requestDeleteMember={member => { if (!member.deleting_at) setPendingDeleteMember({id: member.bot_id, name: member.name}); }}
          setPanel={setPanel}
          stream={visibleStream}
          streamStore={liveChatsRef}
          memorySave={visibleMemorySave}
          userAvatarUrl={userAvatarUrl}
          userName={accountProfile?.name}
        />
      ) : (
        <Empty title={state.offline?(lang==="zh"?"派派暂不可用":"Pais unavailable"):(lang === "zh" ? "还没有派派" : "No Pais yet")}>
          {!state.offline&&<button className="primary" onClick={() => setCreation("bot")}>
            {lang === "zh" ? "新建派派" : "New Pai"}
          </button>}
        </Empty>
      )
    ) : page === "projects" || page === "tasks" ? (
      <>
        {page === "tasks" ?
          <WorkspaceTasks position={taskPosition} schedules={()=>switchPage("schedules")} historyRevision={projectHistoryRevision} listWorkspaceTasks={api.listWorkspaceTasks}
            mutate={mutate} openTask={openTaskChat} state={state} lang={lang}
            openProject={id=>setSelected(s=>({...s,projects:id}))}/> :
          <ProjectsGrid back={mobile ? ()=>switchPage("profile") : undefined} state={state} lang={lang} notificationEntry={mobileNotification} openGroup={selectGroup} openProject={id=>select("projects",id)} newGroup={()=>setCreation("group")} newProject={()=>{setCreationGroup("");setCreation("project")}}/>}
        {(currentProject||currentGroup)&&<ProjectDrawer key={currentProject?.project_id || currentGroup?.group_id} focusCode={taskFocus} historyRevision={projectHistoryRevision} listProjectTasks={api.listProjectTasks} openTask={openTaskChat} listProjectActiveTasks={api.listProjectActiveTasks} state={state} lang={lang} group={currentGroup} project={currentProject} mutate={mutate} close={closeProject} openGroup={selectGroup} openProject={id=>select("projects",id)} openBot={selectBot} newProject={id=>{setCreationGroup(id);setCreation("project")}}/>}
      </>
    ) : page === "skills" ? (
      currentSkill ? (
        <SkillView
          key={currentSkill.skill_id}
          mobile={mobile}
          lang={lang}
          notificationEntry={mobileNotification}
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
          key={currentNode.node_id}
          mobile={mobile}
          notificationEntry={mobileNotification}
          node={currentNode}
          state={state}
          lang={lang}
          transferRevision={transferRevision}
          mutate={mutate}
          cloudRevision={cloudCatalogRevision}
          cloudSuppressed={cloudSuppressed}
          onCloudProjection={applyCloudProjection}
          onCloudModeChange={cloudModeChanged}
          openList={() => setDrawer(true)}
        />
      ) : (
        <Empty title={lang === "zh" ? "还没有绑定的实体设备" : "No physical devices linked"} icon={<Monitor size={32} strokeWidth={1.4} aria-hidden="true" />}>
          <p className="device-empty-guide">{lang === "zh" ? "安装派派协作桌面端并登录，即可让派派直接使用你的电脑" : "Install PaiCo on your computer and sign in so Pai can use it directly."}</p>
        </Empty>
      )
    ) : page === "schedules" ? (
      <SchedulesPage state={state} lang={lang} mutate={mutate}
        openSession={task => {
          if (task.session_id && allSessions.some(s => s.session_id === task.session_id && s.bot_id === task.executor_bot_id))
            selectSession(task.session_id);
          else noticeError(lang === "zh" ? "会话暂不可用，请稍后重试。" : "Chat unavailable. Try again later.");
        }}
        back={() => switchPage("tasks")} notificationEntry={mobileNotification} api={api} />
    ) : (
      <div className="profile-page profile-canvas">
        <div className="profile-page-heading"><h1>{lang === "zh" ? "我的" : "Me"}</h1>{mobileNotification}</div>
        <ProfileHero {...profileProps}/>
        {engineEntry}
        <button className="profile-item profile-card usage-entry" onClick={()=>setUsageOpen(true)}>
          <ChartColumn size={20}/>{usageTitle}<ChevronRight size={17}/>
        </button>
        <h2 className="profile-label">{lang==="zh"?"扩展":"Extensions"}</h2>
        <div className="profile-card">
          {nav
            .filter((n) => ["projects", "skills"].includes(n.id))
            .map((n) => (
              <button
                className="profile-link profile-item"
                key={n.id}
                onClick={() => {
                  switchPage(n.id);
                  if (mobile && n.id === "skills") setDrawer(true);
                }}
              >
                <n.icon size={20} />
                {n[lang]}
                <ChevronRight size={17} />
              </button>
            ))}
          {extensionEntries}
        </div>
        <h2 className="profile-label">{lang==="zh"?"偏好设置":"Preferences"}</h2>
        <ProfilePreferences {...profileProps}/>
        <h2 className="profile-label">{lang==="zh"?"关于":"About"}</h2>
        <ProfileAbout lang={lang}/>
        {(api.mode === "preview" || desktop?.isDesktop) && <button className="profile-item profile-card" onClick={()=>openSettings("device")}>
          <Settings2/>{lang==="zh"?"本机设备":"Local Device"}<ChevronRight size={17}/>
        </button>}
        <div className="profile-card profile-signout">{logoutButton}</div>
      </div>
    );
  const listSidebar = (
    <WorkspaceSidebar
      observeRunning={sidebarRing.observe}
      mutate={mutate}
      state={state}
      page={page}
      lang={lang}
      sidebarTitle={sidebarTitle}
      sidebar={sidebarRows}
      draftPreviews={draftPreviews}
      session={session}
      currentGroup={currentGroup}
      currentProject={currentProject}
      currentSkill={currentSkill}
      currentNode={currentNode}
      nodes={nodesByName}
      select={select}
      selectGroup={selectGroup}
      selectSession={selectSession}
      newSession={newSession}
      setCreation={setCreation}
      closeList={() => setDrawer(false)}
      mergedHeader={compactDevices || (!desktop&&!mobile&&page==="bots")}
      retryRunner={runnerFailed&&api.retryLocalRunner?retryRunner:undefined}
      retryingRunner={retryingRunner}
    />
  );
  return (<DirectoryContext.Provider value={directory}>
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
      {(mobile ? desktop?.windowChrome?.immersive : desktop || page === "bots") &&
        <WorkspaceTitleBar lang={lang} bridge={desktop} theme={resolvedTheme}
          sidebarOpen={sidebarOpen} sidebarRunningVisible={sidebarRing.visible} newMember={()=>setCreation("bot")}
          toggleSidebar={!mobile && page==="bots" ? ()=>setSidebarOpen(v=>!v) : undefined}
          openChats={() => switchPage("bots")} tabs={titleTabs} temporarySessionIds={draftIds}
          bots={state.bots} activeSessionId={session?.session_id}
          bot={!mobile && page === "bots" ? bot : undefined} panelOpen={panel}
          newSession={() => void newSession()} togglePanel={() => setPanel(v => !v)}
          selectSession={selectSession} closeSession={closeSessionTab} />}
      <nav className="rail" aria-label="主导航">
        {!desktop && !mobile && <button type="button" className="rail-brand" aria-label={lang === "zh" ? "派派协作" : "PaiCo"} onClick={() => switchPage("bots")}><AppIcon theme={resolvedTheme} /></button>}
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
        <div className="rail-bottom">
          {!mobile && notificationCenter()}
          <div className="account-wrap">
            <button
              ref={accountRef}
              className={"account-button" + (userAvatarUrl ? " has-image" : "")}
              aria-label="用户菜单"
              aria-expanded={accountPinned}
              onClick={() => setAccountPinned((value) => !value)}
            >
              <UserAvatar
                avatarUrl={userAvatarUrl}
                fallback={(accountProfile?.name||state.account.name).slice(0, 1)}
                className="account-button-avatar"
              />
            </button>
            {accountPinned && (
              <Popover
                anchor={accountRef}
                label="用户菜单"
                close={() => setAccountPinned(false)}
              >
                {accountOptions}
              </Popover>
            )}
          </div>
        </div>
      </nav>
      {showList &&
        (mobile
          ? drawer && page !== "nodes" && (
              <Drawer
                label={sidebarTitle + "列表"}
                side="left"
                close={() => setDrawer(false)}
              >
                {listSidebar}
              </Drawer>
            )
          : (page!=="bots"||sidebarOpen)&&listSidebar)}
      <main className={"main-area"+(compactDevices?" device-list-page":"")+(state.offline?" offline-main":"")}>
        {state.offline&&<div className="offline-connection" role="status"><WifiOff size={14}/><span>{lang==="zh"?"网络暂不可用，正在等待连接…":"Network unavailable, waiting to reconnect…"}</span><button type="button" disabled={retryingAuth} onClick={()=>void retryAuth()}>{lang==="zh"?(retryingAuth?"正在重试…":"立即重试"):(retryingAuth?"Retrying…":"Retry now")}</button></div>}
        {mobileEmptyHeader && <header className="topbar mobile-empty-header">{page !== "nodes" && <IconButton label={lang==="zh"?"展开列表":"Open list"} onClick={()=>setDrawer(true)}><PanelLeftOpen size={19}/></IconButton>}<strong>{sidebarTitle}</strong>{mobileNotification}</header>}{compactDevices && currentNode ? listSidebar : detail}
      </main>
      {pendingDeleteMember && <DeleteMemberDialog name={pendingDeleteMember.name} lang={lang} asyncAccepted={Boolean(api.deleteBotAsync)} close={() => setPendingDeleteMember(undefined)} remove={async onError => {
        const ok = await submitMemberDeletion(pendingDeleteMember.id, onError);
        if (ok && !api.deleteBotAsync) setPanel(false);
        return ok;
      }} />}
      {pendingClose && <Modal title={lang === "zh" ? "确认关闭会话" : "Close chat?"} close={() => setPendingCloseId(undefined)} footer={<>
        <button className="secondary ghost" onClick={() => setPendingCloseId(undefined)}>{lang === "zh" ? "取消" : "Cancel"}</button>
        <button className="primary" onClick={() => closeSessionTab(pendingClose.session_id, true)}>{lang === "zh" ? "确认关闭" : "Close chat"}</button>
      </>}>
        <p>{lang === "zh" ? `「${pendingClose.title}」${sessionAttentionLabels(pendingClose, lang).join("、")}。关闭后将从左侧列表收起，仍可在右侧会话历史中找回。` : `“${pendingClose.title}” ${sessionAttentionLabels(pendingClose, lang).join(", ")}. Closing hides this chat from the sidebar. You can reopen it from Pai history.`}</p>
      </Modal>}
      <nav className="mobile-nav" aria-label="手机导航">
        {[
          nav[0],
          nav[1],
          nav.find(n => n.id === "nodes")!,
          { id: "search" as const, zh: "搜索", en: "Search", icon: Search },
          { id: "profile" as const, zh: "我的", en: "Me", icon: UserRound },
        ].map((n) => {
          const active =
            n.id === "search"
              ? searchOpen
              : !searchOpen && (
                n.id === "profile"
                  ? ["profile", "projects", "skills"].includes(page)
                  : page === n.id || (page==="schedules" && n.id==="tasks")
              );
          return (
            <button
              key={n.id}
              type="button"
              className={active ? "active" : ""}
              aria-current={active ? "page" : undefined}
              onClick={() => {
                if (n.id === "search") {
                  if (searchOpen) setSearchOpen(false);
                  else openSearch();
                  return;
                }
                setSearchOpen(false);
                if (n.id === page && n.id !== "profile" && n.id !== "tasks") setDrawer(true);
                else {
                  switchPage(n.id);
                  if (n.id === "nodes") setDrawer(true);
                }
              }}
            >
              <span>
                <n.icon size={20} strokeWidth={1.85} />
              </span>
              {n[lang]}
            </button>
          );
        })}
      </nav>
      {creation === "project" && (
        <BootstrapDialog
          lang={lang}
          state={state}
          close={() => {setCreation(null);setCreationGroup("")}}
          submit={async (data) => {const ok=await mutate({type:"project.create",data:{...data,group_id:creationGroup||undefined}});if(ok){setCreation(null);setCreationGroup("");select("projects",lastCreatedId.current||"")}return ok;}}
        />
      )}
      {creation === "group" && (
        <GroupDialog
          lang={lang}
          state={state}
          close={() => setCreation(null)}
          submit={async data=>{const ok=await mutate({type:"group.create",data});if(ok){setCreation(null);selectGroup(lastCreatedId.current||"")}return ok;}}
        />
      )}
      {creation === "skill" && <AddSkillDialog lang={lang} skills={personalSkills} close={()=>setCreation(null)}
        create={(name,link,body)=>create("skill",name,link,body)} install={installSkill}/>}
      {creation === "bot" && (
        <CreateDialog
          type={creation}
          lang={lang}
          close={() => setCreation(null)}
          create={create}
        />
      )}
      {accountDialog}
      {page==="bots"&&taskDetail&&<TaskDrawer wide side="right" label={taskDetail.title} close={()=>setChatTask(undefined)}>
        <TaskCard task={taskDetail} state={state} lang={lang} mutate={mutate} close={()=>setChatTask(undefined)} openTask={openTaskChat} openProject={id=>select("projects",id)}/>
      </TaskDrawer>}
      {engineOpen && <Modal className="pai-engine-dialog" title={engineTitle} close={()=>setEngineOpen(false)} closeLabel={lang==="zh"?"关闭":"Close"}>
        {cloudNode ? <NodeView key={cloudNode.node_id} node={cloudNode} state={state} lang={lang} titledDialog
          mutate={mutate} openList={()=>setEngineOpen(false)} cloudRevision={cloudCatalogRevision}
          cloudSuppressed={cloudSuppressed} onCloudProjection={applyCloudProjection} onCloudModeChange={cloudModeChanged}/>
          : <Empty title={lang==="zh"?"派派引擎暂时不可用":"Pai Engine unavailable"}>
              <button className="secondary" onClick={()=>void load()}>{lang==="zh"?"重试":"Retry"}</button>
            </Empty>}
      </Modal>}
      {usageOpen && <Modal className="profile-canvas usage-dialog" title={usageTitle} close={()=>setUsageOpen(false)} closeLabel={lang==="zh"?"关闭":"Close"}>{usagePanel}</Modal>}
      {mcpOpen && <McpDialog key={cloudUser} client={api.mcp} lang={lang} close={()=>setMcpOpen(false)}/>}
      {secretsOpen && <SecretsDialog client={api.secrets} bots={state.bots} lang={lang} close={()=>setSecretsOpen(false)}/>}
      {settingsTab && !engineOpen && !mcpOpen && !secretsOpen && !accountCenterOpen && <SettingsDialog {...profileProps} usage={usagePanel} engineEntry={engineEntry} extensionEntries={extensionEntries} key={settingsTab} initialTab={settingsTab}/>}
      {searchOpen && <GlobalSearch key={state.account.user_id} lang={lang} bots={state.bots} search={api.search} close={()=>setSearchOpen(false)} navigate={navigateSearchHit}/>}
    </div>
  </DirectoryContext.Provider>);
}
function adjacentTab(tabs: string[], closing: string, valid: ReadonlySet<string>) {
  const index = tabs.indexOf(closing);
  if (index < 0) return undefined;
  return tabs.slice(index + 1).find(id => valid.has(id)) || tabs.slice(0, index).reverse().find(id => valid.has(id));
}
export default App;
