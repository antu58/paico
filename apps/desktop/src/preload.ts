import { contextBridge, ipcRenderer, webUtils } from "electron";
import type { ChatFileSelection, PickedImage } from "./chat-files";
import type { Artifact, CheckResult, DownloadProgress } from "./updater";
import type { AccountToken,DesktopAuthState,PublicSession,Session } from "./auth-session";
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
  pickChatFiles: (): Promise<ChatFileSelection<PickedImage>> => ipcRenderer.invoke("skiff:pick-chat-files"),
  inspectLocalPaths: (files: File[]): Promise<ChatFileSelection<number>> => {
    if (!Array.isArray(files)) throw Error("Invalid file selection");
    // Only Chromium-backed File objects can yield native paths. The renderer
    // cannot invoke this method with raw paths or ask it to read file bytes.
    return ipcRenderer.invoke("skiff:inspect-local-paths", files.slice(0, 16).map(file => webUtils.getPathForFile(file)));
  },
  revealLocalFile: (path: string, nodeId: string): Promise<void> => ipcRenderer.invoke("skiff:reveal-local-file", path, nodeId),
  appVersion: process.argv.find(arg => arg.startsWith("--skiff-app-version="))?.slice("--skiff-app-version=".length) || "",
  windowChrome,
  checkForUpdates: (): Promise<CheckResult> => ipcRenderer.invoke("skiff:update-check"),
  downloadUpdate: (artifact: Artifact): Promise<{filePath: string}> => ipcRenderer.invoke("skiff:update-download", artifact),
  cancelUpdateDownload: (): Promise<void> => ipcRenderer.invoke("skiff:update-cancel-download"),
  openDownloadedUpdate: (filePath: string): Promise<void> => ipcRenderer.invoke("skiff:update-open", filePath),
  openExternalReleaseUrl: (url: string): Promise<void> => ipcRenderer.invoke("skiff:update-open-external", url),
  onUpdateProgress: (listener: (progress: DownloadProgress) => void) => {
    const receive = (_event: Electron.IpcRendererEvent, progress: DownloadProgress) => listener(progress);
    ipcRenderer.on("skiff:update-progress", receive);
    return () => ipcRenderer.removeListener("skiff:update-progress", receive);
  },
  onUpdateCheckRequested: (listener: () => void) => {
    let active = true;
    // Claim outstanding clicks even when the tray created a new window or
    // authentication initialization delayed mounting the React application.
    const receive = () => {
      void ipcRenderer.invoke("skiff:update-take-request").then(requested => {
        if (active && requested) listener();
      }).catch(() => {});
    };
    ipcRenderer.on("skiff:update-requested", receive);
    receive();
    return () => { active = false; ipcRenderer.removeListener("skiff:update-requested", receive); };
  },
  setTitleBarTheme: (theme: TitleBarTheme) => ipcRenderer.invoke("skiff:set-titlebar-theme", theme),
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
  onWindowHidden:(listener:()=>void)=>{const receive=()=>listener();ipcRenderer.on("skiff:window-hidden",receive);return()=>ipcRenderer.removeListener("skiff:window-hidden",receive);},
  serverSettings:()=>ipcRenderer.invoke("skiff:server-settings"),
  folderPermissionsList: (): Promise<FolderPermissionsResult> => ipcRenderer.invoke("skiff:folder-permissions-list"),
  folderPermissionCheck: (id: string): Promise<FolderPermissionsResult> => ipcRenderer.invoke("skiff:folder-permission-check", id),
  folderPermissionsAuthorizeAll: (): Promise<FolderPermissionsResult> => ipcRenderer.invoke("skiff:folder-permissions-authorize-all"),
  openSystemPrivacySettings: (target: SystemPrivacyTarget): Promise<void> => ipcRenderer.invoke("skiff:open-system-privacy-settings", target),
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
  notifyPush: (payload: {title:string;body:string;deepLink:string}) => ipcRenderer.invoke("skiff:push-notify",payload),
  clearPushNotices: () => ipcRenderer.invoke("skiff:push-clear"),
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
  probeLocalAgents:(options?:{localOnly?:boolean})=>ipcRenderer.invoke("skiff:probe-local-agents",options),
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
  skillCacheStats: (): Promise<SkillCacheStats> => ipcRenderer.invoke("skiff:skill-cache-stats"),
  clearSkillCache: (): Promise<SkillCacheResult> => ipcRenderer.invoke("skiff:skill-cache-clear"),
  configureRunner: (config: unknown) =>
    ipcRenderer.invoke("skiff:runner-configure", config),
  startRunner: () => ipcRenderer.invoke("skiff:runner-start"),
  stopRunner: () => ipcRenderer.invoke("skiff:runner-stop"),
});
