import { contextBridge, ipcRenderer, webUtils } from "electron";
import type { ChatFileSelection } from "./chat-files";
import type { AccountToken,DesktopAuthState,PublicSession,Session } from "./auth-session";
import type { UpdateState } from "../../web/src/update-state";
import type { PowerSaveState } from "./power-save";
import type { TitleBarTheme, WindowChrome } from "./window-chrome";
import type { SkillCacheStats, SkillCacheResult } from "./skill-cache";
import type { FolderPermissionsResult, SystemPrivacyTarget } from "./folder-permissions";

// The sandboxed preload cannot import local runtime modules. Pass the native
// window's configuration at creation, so layout can use it before first paint.
const chromePrefix = "--skiff-window-chrome=";
const chromeArgument = process.argv.find((arg) => arg.startsWith(chromePrefix));
const windowChrome: WindowChrome | undefined = chromeArgument
  ? JSON.parse(chromeArgument.slice(chromePrefix.length))
  : undefined;

// Context-isolated narrow IPC surface: no filesystem or generic command execution.
contextBridge.exposeInMainWorld("skiffDesktop", {
  isDesktop: true,
  media: {
    open:(server,owner)=>ipcRenderer.invoke("skiff:media-open",server,owner),
    read:(id,key)=>ipcRenderer.invoke("skiff:media-read",id,key),
    save:(id,index,bytes)=>ipcRenderer.invoke("skiff:media-save",id,index,bytes),
    forget:()=>ipcRenderer.invoke("skiff:media-forget"),
  } satisfies import("../../web/src/media-store").MediaBridge,
  healthConsent:(enabled:boolean)=>ipcRenderer.invoke("skiff:health-consent",enabled),
  pickChatFiles: (): Promise<ChatFileSelection> => ipcRenderer.invoke("skiff:pick-chat-files"),
  inspectLocalPaths: (files: File[]): Promise<ChatFileSelection> => {
    if (!Array.isArray(files)) throw Error("Invalid file selection");
    // Only Chromium-backed File objects can yield native paths. The renderer
    // cannot invoke this method with raw paths or ask it to read file bytes.
    return ipcRenderer.invoke("skiff:inspect-local-paths", files.slice(0, 11).map(file => webUtils.getPathForFile(file)));
  },
  revealLocalFile: (path: string, nodeId: string): Promise<void> => ipcRenderer.invoke("skiff:reveal-local-file", path, nodeId),
  revealResourceFile: async (cardId: string, fileId: string, nodeId: string): Promise<void> => {
    const code = await ipcRenderer.invoke("skiff:reveal-resource-file", cardId, fileId, nodeId);
    if (code) throw Error(code);
  },
  appBuild: Number(process.argv.find(arg => arg.startsWith("--skiff-app-build="))?.slice("--skiff-app-build=".length)),
  appVersion: process.argv.find(arg => arg.startsWith("--skiff-app-version="))?.slice("--skiff-app-version=".length) || "",
  windowChrome,
  setTitleBarTheme: (theme: TitleBarTheme) => ipcRenderer.invoke("skiff:set-titlebar-theme", theme),
  claimSetupHint: (user:string, mode?:"check"):Promise<boolean> => ipcRenderer.invoke("skiff:claim-setup-hint", user, mode),
  setThemePreference: (theme: "system" | TitleBarTheme) => ipcRenderer.invoke("skiff:set-theme-preference", theme),
  minimizeWindow: (): Promise<void> => ipcRenderer.invoke("skiff:window-minimize"),
  toggleMaximizeWindow: (): Promise<boolean> => ipcRenderer.invoke("skiff:window-toggle-maximize"),
  closeWindow: (): Promise<void> => ipcRenderer.invoke("skiff:window-close"),
  isWindowMaximized: (): Promise<boolean> => ipcRenderer.invoke("skiff:window-is-maximized"),
  onWindowMaximizedChanged: (listener: (maximized: boolean) => void) => {
    const receive = (_event: Electron.IpcRendererEvent, maximized: boolean) => listener(maximized);
    ipcRenderer.on("skiff:window-maximized-changed", receive);
    return () => ipcRenderer.removeListener("skiff:window-maximized-changed", receive);
  },
  authSession:()=>ipcRenderer.invoke("skiff:auth-session"),
  authState:():Promise<DesktopAuthState>=>ipcRenderer.invoke("skiff:auth-state"),
  retryAuthRestore:():Promise<DesktopAuthState>=>ipcRenderer.invoke("skiff:auth-retry-restore"),
  onAuthState:(listener:(value:DesktopAuthState)=>void)=>{const receive=(_event:Electron.IpcRendererEvent,value:DesktopAuthState)=>listener(value);ipcRenderer.on("skiff:auth-state-changed",receive);return()=>ipcRenderer.removeListener("skiff:auth-state-changed",receive);},
  storeAuthSession:(value:Session)=>ipcRenderer.invoke("skiff:auth-store",value),
  refreshAuthSession:(token?:string)=>ipcRenderer.invoke("skiff:auth-refresh",token),
  accountAuthToken:(rejectedToken?:string):Promise<AccountToken|null>=>ipcRenderer.invoke("skiff:auth-account-token",rejectedToken),
  clearAuthSession:()=>ipcRenderer.invoke("skiff:auth-clear"),
  onAuthSession:(listener:(value:PublicSession|null)=>void)=>{const receive=(_event:Electron.IpcRendererEvent,value:PublicSession|null)=>listener(value);ipcRenderer.on("skiff:auth-session-changed",receive);return()=>ipcRenderer.removeListener("skiff:auth-session-changed",receive);},
  onPortraitVisibility: (listener: (visible: boolean) => void) => {
    const channel = "skiff:portrait-visibility";
    let previous: boolean | undefined;
    const receive = (_event: Electron.IpcRendererEvent, visible: boolean) => {
      if (previous === visible) return;
      previous = visible;
      listener(visible);
    };
    ipcRenderer.on(channel, receive);
    ipcRenderer.send(channel);
    return () => { ipcRenderer.removeListener(channel, receive); };
  },
  onWindowHidden:(listener:()=>void)=>{const receive=()=>listener();ipcRenderer.on("skiff:window-hidden",receive);return()=>ipcRenderer.removeListener("skiff:window-hidden",receive);},
  serverSettings:()=>ipcRenderer.invoke("skiff:server-settings"),
  onFolderPermissionsChanged: (listener: () => void) => {
    const receive = () => listener();
    ipcRenderer.on("skiff:folder-permissions-changed", receive);
    return () => ipcRenderer.removeListener("skiff:folder-permissions-changed", receive);
  },
  folderPermissionsList: (): Promise<FolderPermissionsResult> => ipcRenderer.invoke("skiff:folder-permissions-list"),
  folderPermissionCheck: (id: string): Promise<FolderPermissionsResult> => ipcRenderer.invoke("skiff:folder-permission-check", id),
  openSystemPrivacySettings: (target: SystemPrivacyTarget): Promise<void> => ipcRenderer.invoke("skiff:open-system-privacy-settings", target),
  updateUI: (locale?: string, release?: string) => ipcRenderer.invoke("skiff:update-ui", locale, release),
  updateState: (): Promise<UpdateState> => ipcRenderer.invoke("skiff:update-state"),
  checkUpdate: () => ipcRenderer.invoke("skiff:update-check"),
  setBetaUpdates: (enabled: boolean) => ipcRenderer.invoke("skiff:update-beta", enabled),
  installUpdate: (id: string) => ipcRenderer.invoke("skiff:update-install", id),
  dismissUpdate: (id: string) => ipcRenderer.invoke("skiff:update-dismiss", id),
  revealUpdate: () => ipcRenderer.invoke("skiff:update-reveal"),
  onUpdate: (listener: (state: UpdateState, open?: boolean) => void) => {
    const receive = (_event: Electron.IpcRendererEvent, state: UpdateState, open?: boolean) => listener(state, open);
    ipcRenderer.on("skiff:update-state", receive);
    return () => ipcRenderer.removeListener("skiff:update-state", receive);
  },
  powerSettings: () => ipcRenderer.invoke("skiff:power-settings"),
  setPreventSleep: (value: boolean) =>
    ipcRenderer.invoke("skiff:set-prevent-sleep", value),
  onPowerSettingsChanged: (listener: (state: PowerSaveState) => void) => {
    const receive = (_event: Electron.IpcRendererEvent, state: PowerSaveState) =>
      listener(state);
    ipcRenderer.on("skiff:power-settings-changed", receive);
    return () => ipcRenderer.removeListener("skiff:power-settings-changed", receive);
  },
  authorize:(url:string)=>ipcRenderer.invoke("skiff:authorize",url),
  viewIdle:()=>ipcRenderer.invoke("skiff:view-idle"),
  onViewChange:(listener:(awake:boolean)=>void)=>{const receive=(_:unknown,awake:boolean)=>listener(awake===true);ipcRenderer.on("skiff:view-change",receive);return()=>ipcRenderer.removeListener("skiff:view-change",receive);},
  notifyPush: (payload: {title:string;body:string;deepLink:string;noticeId?:string;activityId?:string}) => ipcRenderer.invoke("skiff:push-notify",payload),
  clearPushNotices: (activityId?:string) => ipcRenderer.invoke("skiff:push-clear",activityId),
  onPushNavigate: (listener:(deepLink:string)=>void) => {
    const receive=(_event:Electron.IpcRendererEvent,deepLink:string)=>listener(deepLink);
    ipcRenderer.on("skiff:push-navigate",receive);
    return ()=>ipcRenderer.removeListener("skiff:push-navigate",receive);
  },
  notifyTransfer:(message:string)=>ipcRenderer.invoke("skiff:notify-transfer",message),
  receiveDir:()=>ipcRenderer.invoke("skiff:receive-dir"),
  selectReceiveDir:()=>ipcRenderer.invoke("skiff:select-receive-dir"),
  resetReceiveDir:()=>ipcRenderer.invoke("skiff:reset-receive-dir"),
  revealReceivedFile:(path:string)=>ipcRenderer.invoke("skiff:reveal-received-file",path),
  toolboxStatus:(user:string,node:string)=>ipcRenderer.invoke("skiff:toolbox-status",user,node),
  onTransferResult:(listener:(event:{message:string;record?:unknown})=>void)=>{
    const receive=(_event:Electron.IpcRendererEvent,result:{message:string;record?:unknown})=>listener(result);
    ipcRenderer.on("skiff:transfer-result",receive);
    return ()=>ipcRenderer.removeListener("skiff:transfer-result",receive);
  },
  hostname: "本机 · Desktop",
  readAvatarCache: (filename: string): Promise<Uint8Array | null> => ipcRenderer.invoke("skiff:avatar-cache-read", filename),
  writeAvatarCache: (filename: string, bytes: Uint8Array): Promise<boolean> => ipcRenderer.invoke("skiff:avatar-cache-write", filename, bytes),
  readUserAvatarCache: (userId: string, sha256: string): Promise<Uint8Array | null> => ipcRenderer.invoke("skiff:user-avatar-cache-read", userId, sha256),
  writeUserAvatarCache: (userId: string, sha256: string, bytes: Uint8Array): Promise<boolean> => ipcRenderer.invoke("skiff:user-avatar-cache-write", userId, sha256, bytes),
  clearUserAvatarCache: (userId?: string, keepSha256?: string | null): Promise<boolean> => ipcRenderer.invoke("skiff:user-avatar-cache-clear", userId, keepSha256),
  runnerStatus: () => ipcRenderer.invoke("skiff:runner-status"),
  onRunnerChange: (listener:()=>void) => {
    const receive=()=>listener();
    ipcRenderer.on("skiff:runner-change",receive);
    return ()=>ipcRenderer.off("skiff:runner-change",receive);
  },
  sessionFiles: (user: string, session: string, version?: string) => ipcRenderer.invoke("skiff:session-files", user, session, version),
  skillCacheStats: (): Promise<SkillCacheStats> => ipcRenderer.invoke("skiff:skill-cache-stats"),
  clearSkillCache: (): Promise<SkillCacheResult> => ipcRenderer.invoke("skiff:skill-cache-clear"),
  configureRunner: (config: unknown) =>
    ipcRenderer.invoke("skiff:runner-configure", config),
  startRunner: () => ipcRenderer.invoke("skiff:runner-start"),
  stopRunner: () => ipcRenderer.invoke("skiff:runner-stop"),
});
