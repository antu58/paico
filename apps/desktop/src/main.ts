import { runnerProfile } from "./runner-profile";
import { AppUpdater } from "./app-updater";
import { NativeUpdates } from "./native-updates";
import { canInstallArchive, updateHealthy } from "./app-install";
import { NodeUpdate } from "./node-update";
import type { UpdateState } from "../../web/src/update-state";
import { NativePushNotices } from "./push-notifications";
import {
  app,
  BrowserWindow,
  Tray,
  Menu,
  MenuItem,
  dialog,
  ipcMain,
  nativeImage,
  nativeTheme,
  shell,
  session,
  screen,
  systemPreferences,
  powerSaveBlocker,
  powerMonitor,
  net,
  Notification,
  safeStorage,
  type OpenDialogOptions,
} from "electron";
import { checkChatPath, maxChatFileSelection, revealChatPath, selectChatPaths } from "./chat-files";
import {AuthSessionStore,type DesktopAuthState,type PublicSession,type Session} from "./auth-session";
import type { Socket } from "node:net";
import {
  existsSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
  realpathSync,
  mkdtempSync,
  rmSync,
} from "node:fs";
import { join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { setTimeout as delay } from "node:timers/promises";
import { localDeviceName, localOSVersion } from "./os-version";
import { claimSetupHint, readDesktopSettings, patchDesktopSettings, receiveDirectory, revealableFile } from "./desktop-settings";
import { randomUUID } from "node:crypto";
import { loginLink } from "./login-link";
import { createPageServer } from "./page-server";
import { watchPortraitVisibility } from "./portrait-visibility";
import { openRunner, quitRunner, stopInstance, type Runner } from "./runner-lifecycle";
import { MediaStore } from "./media-store";
import { SkillCacheControl } from "./skill-cache";
import { FolderPermissions } from "./folder-permissions";
import {
  removeRetiredDefaultAgentFiles,
  runnerEnvironment,
} from "./managed-agent";
import { clearUserAvatarCache, readAvatarCache, readUserAvatarCache, writeAvatarCache, writeUserAvatarCache } from "./avatar-cache";
import { AppIconManager, appIconPath, trayIconPath, windowsAppDetails, windowsAppId } from "./app-icon";
import { PowerSaveManager, preventSleepMenuItem } from "./power-save";
import { credentialStorage, desktopProfile, localizedAppName, nativeMenuLabel, trayLabels, trayMenuTemplate, windowBackgroundColor } from "./branding";
import { applyWindowChromeTheme, getWindowChrome, windowChromeOptions, type TitleBarTheme } from "./window-chrome";
import {
  loadBuildConfig,
  loadServerSettings,
  resolveProxy,
  toElectronProxyRules,
  proxyEnvironment,
  type ServerSettings,
} from "./server-settings";


const desktopBuild = require("../package.json");
const webRoot = app.isPackaged
  ? join(process.resourcesPath, "web")
  : resolve(__dirname, "../../web/dist");
const iconAssets = resolve(__dirname, "../assets");
let appIcon: AppIconManager;
function loadIcon(path: string) {
  const icon = nativeImage.createFromPath(path);
  if (icon.isEmpty()) throw Error("Invalid desktop icon: " + path);
  return icon;
}
const currentIcon = () => loadIcon(appIconPath(iconAssets, appIcon.getTheme()));
function createTrayIcon(theme: TitleBarTheme) {
  const icon = loadIcon(trayIconPath(iconAssets, theme));
  if (process.platform === "darwin") icon.setTemplateImage(true);
  if (process.platform !== "linux") return icon;
  const trayImage = nativeImage.createEmpty();
  for (const scaleFactor of [1, 2]) {
    trayImage.addRepresentation({ scaleFactor, buffer: icon.resize({ width: 24 * scaleFactor }).toPNG() });
  }
  return trayImage;
}
let connection: ServerSettings;
let powerSave: PowerSaveManager | undefined;
let nativeUpdates: NativeUpdates | undefined;
let menuLocale: string | undefined;
let authWindow: BrowserWindow | null = null;
let authStore:AuthSessionStore;
let wakeRecoveryPending=false;
function recoverAuthOnWake(){
  if(quitting||wakeRecoveryPending||authStore?.authState().status!=="restoring")return;
  wakeRecoveryPending=true;
  void authStore.retryRestore().catch(()=>{}).finally(()=>{wakeRecoveryPending=false;});
}
let authRequest = 0;
let browserState = "";
let startupInvite = process.argv.map(arg => loginLink(arg)).find(Boolean) || "";
const gateway = () => connection.baseUrl;
const desktopSession = () => storagePolicy.useMockKeychain
  ? session.fromPartition("skiff-desktop")
  : session.defaultSession;
const proxyFor = (url: string) =>
  resolveProxy(connection, url, (target) =>
    desktopSession().resolveProxy(target),
  );
const providerProxy = async () =>
  await proxyFor("https://generativelanguage.googleapis.com/").catch(()=>undefined)
    || await proxyFor("https://api.openai.com/").catch(()=>undefined);
async function applyProxy() {
  await desktopSession().setProxy({ mode: "system" });
  // Reapply the latest configuration before resolving or opening connections.
  await desktopSession().forceReloadProxyConfig();
}
let window: BrowserWindow | null = null,
  tray: Tray | null = null,
  runner: Runner | null = null,
  quitting = false;
let trustedOrigin = "";
function chatFileDevice() {
  const node_id = settings?.node_id;
  const device_name = [...deviceName.replace(/\p{Cc}/gu, "")].slice(0, 128).join("") || "Desktop";
  const local = typeof node_id === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(node_id) && node_id !== "cloud" && !node_id.startsWith("browser-");
  return { node_id: local ? node_id : undefined, device_name };
}

async function pickChatFiles(parent: BrowserWindow) {
  const active = runner, owner = profile;
  let properties: OpenDialogOptions["properties"];
  if (process.platform === "darwin") properties = ["openFile", "openDirectory", "multiSelections"];
  else {
    // Windows and Linux native pickers cannot combine files and folders.
    const zh = /^zh(?:[-_]|$)/i.test(systemLocale());
    const mode = await new Promise<"files" | "folder" | undefined>(resolve => {
      let chosen: "files" | "folder" | undefined;
      Menu.buildFromTemplate([
        { label: zh ? "选择文件…" : "Choose files…", click: () => { chosen = "files"; } },
        { label: zh ? "选择文件夹…" : "Choose folder…", click: () => { chosen = "folder"; } },
      ]).popup({ window: parent, callback: () => resolve(chosen) });
    });
    if (!mode || parent.isDestroyed()) return selectChatPaths([], chatFileDevice());
    properties = mode === "folder" ? ["openDirectory"] : ["openFile", "multiSelections"];
  }
  const choice = await dialog.showOpenDialog(parent, {properties});
  if (active !== runner || owner !== profile) throw Error("Login changed");
  return recordSelection(selectChatPaths(choice.canceled ? [] : choice.filePaths.slice(0, maxChatFileSelection + 1), chatFileDevice()));
}

const systemTitleBarTheme = (): TitleBarTheme => nativeTheme.shouldUseDarkColors ? "dark" : "light";
let rendererThemePreference: "system" | TitleBarTheme | undefined;
let rendererTitleBarTheme: TitleBarTheme | undefined;
const agentKinds = ["codex", "claude", "agy", "zcode", "gemini", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"] as const;
type AgentKind = typeof agentKinds[number];
type Choice = { kind: AgentKind; enabled: boolean };
type LocalSettings = {
  node_id: string;
  agents: Choice[];
};
let settings: LocalSettings = {node_id:"", agents:[]};
let profile: ReturnType<typeof runnerProfile> | undefined;
let lookup: Promise<void> | undefined;
function resetProfile() {
  lookup = profile = undefined;
  settings = {node_id:"", agents:[]};
  runnerMessage = "";
}
async function accountProfile() {
  if (profile) return profile;
  const auth = authStore.publicSession();
  if (!auth) throw Error("Login required");
  // renderer asks for a node ID before registration. Never accept a
  // renderer-provided account, login label or email as the disk identity.
  const pending = lookup ??= Promise.resolve().then(async () => {
    const response = await desktopSession().fetch(gateway()+"/api/me", {
      credentials:"omit", redirect:"error", cache:"no-store",
      headers:{Authorization:"Bearer "+auth.token,"X-Skiff-Client":"desktop"}, signal:AbortSignal.timeout(4000),
    });
    if (!response.ok) throw Error("Device identity unavailable");
    const {user_id,seat} = await response.json();
    if (seat && seat.status !== "active") throw Error("Device not admitted");
    if (authStore.publicSession()?.token !== auth.token || lookup !== pending) throw Error("Login changed");
    const next = runnerProfile(app.getPath("userData"),gateway(),user_id);
    const {agents} = readDesktopSettings(next.path);
    settings = {node_id:next.node_id, agents:Array.isArray(agents)?agents:[]};
    profile = next;
  });
  try { await pending; } finally { if (lookup === pending) lookup = undefined; }
  if (!profile) throw Error("Login changed");
  return profile as ReturnType<typeof runnerProfile>;
}
let runnerConfig:
  | { server: string; user_id: string; token: string }
  | undefined;
let runnerMessage = "";
const nodeUpdate = new NodeUpdate(line => runner?.socket.write(line), () => !!runner);
const skillCache = new SkillCacheControl();
const fileReplies = new Map<string, (result?: unknown) => void>();

function localRunner(user: unknown) {
  if (!runner?.socket.writable || !runnerConfig || runnerConfig.user_id !== user ||
      authStore.publicSession()?.token !== runnerConfig.token) throw Error("Local device unavailable");
  return runner.socket;
}

// Read from the authenticated running process. Never spawn a discovery CLI.
let toolboxRead: {child: Socket; id: string; result: Promise<unknown>; finish: (rows?: unknown[])=>void} | undefined;
function toolboxStatus(user: unknown, node: unknown) {
  const child = localRunner(user);
  if (node !== settings.node_id) throw Error("Local device unavailable");
  if (toolboxRead?.child === child) return toolboxRead.result;
  const id = randomUUID().replaceAll("-", "");
  let finish!: (rows?:unknown[])=>void;
  const result = new Promise<unknown>((resolve,reject)=>{
    const fail = () => finish();
    const timer = setTimeout(fail,5000);
    finish = rows => {
      clearTimeout(timer);
      child.off("close",fail);
      if (toolboxRead?.id===id) toolboxRead=undefined;
      if (rows && runner?.socket===child && runnerConfig && runnerConfig.user_id===user && authStore.publicSession()?.token===runnerConfig.token) resolve(rows);
      else reject(Error("Local toolbox unavailable"));
    }
    child.once("close",fail);
  });
  toolboxRead={child,id,finish,result};
  child.write(JSON.stringify({toolbox_id:id})+"\n",err=>{if(err) finish();});
  return result;
}

function fileRequest(child: Socket, action: "select"|"check"|"reveal", paths: string[]): Promise<string[]>;
function fileRequest(child: Socket, action: "session", request: {session_id:string; version:string}): Promise<unknown>;
function fileRequest(child: Socket, action: string, data: string[] | {session_id:string; version:string}) {
  return new Promise<unknown>((resolve, reject) => {
    const id = randomUUID().replaceAll("-", "");
    const fail = () => finish();
    const timer = setTimeout(fail, action === "session" ? 25000 : 5000);
    function finish(result?: unknown) {
      clearTimeout(timer);
      child.off("close", fail);
      fileReplies.delete(id);
      if (result && runner?.socket === child && runnerConfig && authStore.publicSession()?.token === runnerConfig.token) resolve(result);
      else reject(Error("File unavailable"));
    }
    child.once("close", fail);
    fileReplies.set(id, finish);
    child.write(JSON.stringify({files:{id,action,...(Array.isArray(data)?{paths:data}:data)}})+"\n", err => { if(err) fail(); });
  });
}

async function recordSelection<T extends {local_files: {is_directory:boolean;path:string}[]}>(result:T) {
  const files = result.local_files.map(f => f.path);
  if (runner && files.length) await fileRequest(localRunner(runnerConfig?.user_id), "select", files);
  return result;
}
const folderPermissions = new FolderPermissions({ profile: accountProfile, openExternal: url => shell.openExternal(url) });
const runnerBinary = () =>
  (!app.isPackaged && process.env.SKIFF_RUNNER_BINARY) ||
  join(
    process.resourcesPath,
    "node-runner" + (process.platform === "win32" ? ".exe" : ""),
  );
const currentReceiveDir = () => profile ? receiveDirectory(profile.path, app.getPath("downloads")) : app.getPath("downloads");
async function changeReceiveDir(dir:string) {
  patchDesktopSettings((await accountProfile()).path,{receiveDir:dir});
  if (runner && runnerConfig) {
    // Keep the live configuration (including token refreshes) while stopping.
    const previous = runner;
    await stopInstance(app.getPath("userData"), previous);
    if (runner === previous) runner = null;
    await startRunner();
  }
  return currentReceiveDir();
}
// The operating system version does not change during this app session.
const osVersion = localOSVersion();
let deviceName = localDeviceName();
function status() {
  return {
    running: runner !== null,
    draining: !!runner?.draining,
    configured: existsSync(runnerBinary()) && Boolean(runnerConfig),
    message:
      runnerMessage ||
      (!existsSync(runnerBinary())
        ? "未配置 node-runner 可执行文件，请设置 SKIFF_RUNNER_BINARY。"
        : ""),
    node_id: settings.node_id,
    name: deviceName,
    os_version: osVersion,
    agents: settings.agents,
    supports_file_transfer: true,
    supports_terminal: !/^(false|f|0)$/i.test(
      process.env.SKIFF_ENABLE_TERMINAL || "true",
    ),
    supports_remote_desktop: /^(true|t|1)$/i.test(
      process.env.SKIFF_ENABLE_REMOTE_DESKTOP || "false",
    ),
  };
}
async function stopRunner() {
  runnerConfig = undefined;
  await stopInstance(app.getPath("userData"), runner);
  runner = null;
  runnerMessage = "本机设备已停止。";
  return status();
}
let logout: AbortController | undefined;
let runnerQueue: Promise<unknown> = Promise.resolve();
function withRunnerLock<T>(operation: () => T | Promise<T>): Promise<T> {
  const result = runnerQueue.then(operation);
  runnerQueue = result.catch(() => undefined);
  return result;
}
function runnerChanged() {
  if (!quitting && window && !window.isDestroyed()) window.webContents.send("skiff:runner-change");
}
async function startRunner() {
  if (quitting || runner) return status();
  if (!runnerConfig || !existsSync(runnerBinary())) {
    runnerMessage = "请先登录并设置 SKIFF_RUNNER_BINARY。";
    return status();
  }
  if (!profile || runnerConfig.user_id !== profile.user || runnerConfig.token !== authStore.publicSession()?.token) throw Error("Login changed");
  const configPath = join(profile.root,"runner-config.json"), stateDir = profile.state;
  writeFileSync(
    configPath,
    JSON.stringify({
      server: runnerConfig.server,
      user_id: runnerConfig.user_id,
      node_id: settings.node_id,
      name: deviceName,
      device_type: "desktop",
      client_version: desktopBuild.version,
      build_number: desktopBuild.build_number,
      self_update: app.isPackaged && (process.platform === "win32" || process.platform === "darwin" && !storagePolicy.useMockKeychain),
      state_dir: stateDir,
      host_node: app.isPackaged
        ? join(process.resourcesPath, process.platform === "win32" ? "node.exe" : "node")
        : resolve(process.env.PAICO_HOST_NODE || process.env.npm_node_execpath || ""),
      host_module: resolve(app.isPackaged ? process.resourcesPath : resolve(__dirname, "../../.."), "runtime/bot-runtime/host.mjs"),
      engines: {},
    }),
    { mode: 0o600 },
  );
  const activeConfig = runnerConfig;
  const gatewayProxy = await proxyFor(activeConfig.server).catch(()=>undefined);
  // Managed tools may be installed or enabled after startup.
  const proxy = gatewayProxy || await providerProxy();
  const directHosts =
    !gatewayProxy && proxy ? [new URL(activeConfig.server).hostname] : [];
  if (quitting || runnerConfig !== activeConfig || runner || !profile || activeConfig.token !== authStore.publicSession()?.token) return status();
  runner = await openRunner(app.getPath("userData"), runnerBinary(), configPath, {
    ...runnerEnvironment(process.env, profile.home),
    ...proxyEnvironment(proxy, directHosts, connection.proxyMode === "system" ? process.env : undefined),
    SKIFF_TOKEN: activeConfig.token,
    SKIFF_RECEIVED_DIR: currentReceiveDir(),
    SKIFF_VNC_ADDR: process.env.SKIFF_VNC_ADDR || "127.0.0.1:5900",
    SKIFF_ENABLE_REMOTE_DESKTOP: process.env.SKIFF_ENABLE_REMOTE_DESKTOP || "false",
  });
  const active = runner, child = runner.socket;
  runnerChanged();
  nodeUpdate.disconnect();
  runnerMessage = runner.draining ? "引擎待当前任务完成后自动切换" : "本机设备已启动。";
  const receiveUpdate = (line:string) => {
    if (runner !== active || quitting || activeConfig !== runnerConfig || !nodeUpdate.receive(line,active,desktopBuild)) return;
    deviceName = localDeviceName();
    updateHealthy(true);
  };
  if (active.health.generation) receiveUpdate("SKIFF_UPDATE registered "+active.health.generation);
  runner.lines.on("line",line=>{
    if (line==="SKIFF_REVOKED" && runner===active && activeConfig===runnerConfig && authStore.publicSession()?.token===activeConfig.token) {
      active.revoked=true;
      authStore.clear();
      return;
    }
    if (line.startsWith("SKIFF_UPDATE ")) {
      receiveUpdate(line);
      return;
    }
    if (line.startsWith("SKIFF_TOOLBOX ")) {
      const prefix = "SKIFF_TOOLBOX "+toolboxRead?.id+" ";
      if (child===runner?.socket && toolboxRead && line.startsWith(prefix)) {
        try {
          const rows=JSON.parse(line.slice(prefix.length));
          if (Array.isArray(rows)) toolboxRead.finish(rows.map(({engine,managed,found,status,reason,progress})=>({engine,managed,found,status,reason,runnable:false,
            progress:progress && {action:progress.action,bytes:progress.bytes,total:progress.total,error:progress.error}})));
        } catch { toolboxRead?.finish(); }
      }
      return;
    }
    if (line.startsWith("SKIFF_SESSION_FILES ")) {
      const match = /^SKIFF_SESSION_FILES ([a-f0-9]{32}) (.+)$/.exec(line);
      if (match && child === runner?.socket) try {
        const {size_bytes,version,error} = JSON.parse(match[2]);
        if (Number.isSafeInteger(size_bytes) && size_bytes >= 0 &&
          (!version || /^[a-f0-9]{64}$/.test(version))) fileReplies.get(match[1])?.({size_bytes,version,error});
      } catch { /* invalid reply times out */ }
      return;
    }
    if (line.startsWith("SKIFF_FILES ")) {
      if (child === runner?.socket) try {
        const {id,ok,paths} = JSON.parse(line.slice("SKIFF_FILES ".length));
        fileReplies.get(id)?.(ok && Array.isArray(paths) ? paths : undefined);
      } catch { /* invalid reply times out */ }
      return;
    }
    if(skillCache.receiveLine(child,line))return;
    if(child!==runner?.socket || activeConfig!==runnerConfig || !line.startsWith("SKIFF_TRANSFER_EVENT "))return;
    try {
      const event=JSON.parse(line.slice("SKIFF_TRANSFER_EVENT ".length));
      if(typeof event.file_name!=="string"||!["completed","failed"].includes(event.status))return;
      const title=event.status==="completed"?"已接收文件":"文件接收失败";
      const text=event.file_name+" · "+(event.status==="completed"?event.saved_path:event.error_message);
      if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:transfer-result",{message:title+"："+text,record:{...event,target_node_id:settings.node_id,source_node_id:event.source_node_id||null,created_at:event.created_at||new Date().toISOString()}});
      if(Notification.isSupported()){const note=new Notification({title,body:text});if(event.status==="completed"&&typeof event.saved_path==="string")note.on("click",()=>{if(activeConfig!==runnerConfig)return;try{shell.showItemInFolder(revealableFile(currentReceiveDir(),event.saved_path));}catch{/* Path may have moved. */}});note.show();}
    } catch { /* Ignore invalid process output. */ }
  });
  child.once("close", () => {
    if (runner !== active) return;
    runner = null;
    runnerChanged();
    nodeUpdate.disconnect();
    runnerMessage = "本机设备已停止。";
    if (active.draining && !active.revoked && !quitting) void withRunnerLock(async () => {
      if (runnerConfig === activeConfig && !runner && !quitting) await startRunner();
    }).catch(()=>{ runnerMessage = "本机设备更新失败，请重试。"; });
  });
  return status();
}
let healthEnabled=false, crashed=false;
const ipcChannels: string[] = [];
function installIpc() {
  const handle = (
    channel: string,
    fn: (...args: any[]) => unknown,
    serialized = false,
    topLevelOnly = false,
  ) => {
    ipcChannels.push(channel);
    ipcMain.handle(channel, (event, ...args) => {
      if (
        quitting ||
        !window ||
        window.isDestroyed() ||
        event.sender !== window.webContents ||
        (topLevelOnly && event.senderFrame !== window.webContents.mainFrame) ||
        new URL(event.senderFrame?.url || "about:blank").origin !==
          trustedOrigin
      )
        throw Error("Untrusted renderer");
      return serialized
        ? withRunnerLock(() => {
            if (quitting) throw Error(/^zh(?:[-_]|$)/i.test(systemLocale()) ? "派派协作正在退出" : "PaiCo is quitting");
            return fn(...args);
          })
        : fn(...args);
    });
  };
  handle("skiff:health-consent", (enabled:unknown)=>{
    healthEnabled=enabled===true;
    const sample=healthEnabled && crashed;
    crashed=false;
    return sample;
  },false,true);
  handle("skiff:set-titlebar-theme", (theme: unknown) => {
    if (theme !== "light" && theme !== "dark") throw Error("Invalid title bar theme");
    rendererTitleBarTheme = theme;
    applyWindowChromeTheme(window, process.platform, theme);
  });
  handle("skiff:claim-setup-hint", async (user:unknown, mode?:"check") => {
    const current = await accountProfile();
    return current.user === user && claimSetupHint(current.path, gateway(), current.node_id, user, mode);
  }, false, true);
  handle("skiff:set-theme-preference", (theme: unknown) => {
    if (theme !== "system" && theme !== "light" && theme !== "dark") throw Error("Invalid app theme preference");
    rendererThemePreference = theme;
    const resolved = theme === "system" ? systemTitleBarTheme() : theme;
    rendererTitleBarTheme = resolved;
    applyWindowChromeTheme(window, process.platform, resolved);
  });
  handle("skiff:window-minimize", () => window?.minimize());
  handle("skiff:window-toggle-maximize", () => {
    if (!window) return false;
    if (window.isMaximized()) window.unmaximize();
    else window.maximize();
    return window.isMaximized();
  });
  handle("skiff:window-close", () => window?.close());
  handle("skiff:window-is-maximized", () => Boolean(window?.isMaximized()));
  handle("skiff:server-settings", () => connection);
  handle("skiff:pick-chat-files", () => pickChatFiles(window!), false, true);
  handle("skiff:inspect-local-paths", (paths: unknown) => recordSelection(selectChatPaths(paths, chatFileDevice())), false, true);
  handle("skiff:reveal-local-file", async (path: unknown, nodeId: unknown) => {
    const local = chatFileDevice().node_id;
    if (!local || local !== nodeId) throw Error("Not on this device");
    const selected = checkChatPath(path);
    await fileRequest(localRunner(runnerConfig?.user_id), "check", [selected]);
    shell.showItemInFolder(revealChatPath(selected, nodeId, local));
  }, false, true);
  handle("skiff:reveal-resource-file", async (card: unknown, file: unknown, node: unknown) => {
    const local = chatFileDevice().node_id;
    if (!local || node !== local) return "NOT_LOCAL";
    const valid = (id: unknown) => typeof id === "string" && /^[a-f0-9]{32}$/.test(id);
    if (!valid(card) || !valid(file)) return "ACCESS_REVOKED";
    const config = runnerConfig, child = runner?.socket;
    if (!config || !child?.writable || authStore.publicSession()?.token !== config.token) return "NODE_OFFLINE";
    try {
      const response = await desktopSession().fetch(gateway()+"/api/v1/message-resources/"+card+"/files/"+file+"?reveal="+local, {
        credentials:"omit", redirect:"error", cache:"no-store", signal:AbortSignal.timeout(16000),
        headers:{Authorization:"Bearer "+config.token},
      });
      if (!response.headers.get("Content-Type")?.startsWith("application/json")) {
        await response.body?.cancel();
        return "INTERRUPTED";
      }
      const {ticket, code} = await response.json();
      if (!response.ok) return ["NOT_FOUND","FILE_CHANGED","ACCESS_REVOKED","NODE_OFFLINE"].includes(code) ? code : "INTERRUPTED";
      if (!valid(ticket) || config !== runnerConfig || child !== runner?.socket) return "ACCESS_REVOKED";
      const [path] = await fileRequest(child, "reveal", [ticket]).catch(() => []);
      if (!path || config !== runnerConfig || local !== chatFileDevice().node_id) return "ACCESS_REVOKED";
      shell.showItemInFolder(revealChatPath(path, node, local));
    } catch (error) {
      const code = (error as Error).message;
      return code === "ACCESS_REVOKED" || code === "NOT_FOUND" ? code : "INTERRUPTED";
    }
  }, false, true);
  media.install((channel,fn)=>handle(channel,fn,false,true),async()=>{
    const current=await accountProfile();
    if(current!==profile || !authStore.publicSession())throw Error("Login changed");
    return {server:gateway(),owner:current.user};
  });
  handle("skiff:auth-session",()=>authStore.restore());
  handle("skiff:auth-state",()=>authStore.authState());
  handle("skiff:auth-retry-restore",()=>authStore.retryRestore());
  handle("skiff:auth-store",async(value:Session)=>{
    await stopRunner();
    pushNotices.clear();
    resetProfile();
    const result=authStore.store(value);
    forgetMedia();
    return result;
  },true,true);
  handle("skiff:auth-refresh",(token?:string)=>authStore.refresh(token));
  handle("skiff:auth-account-token",(rejectedToken?:string)=>authStore.accountToken(rejectedToken));
  handle("skiff:auth-clear",async()=>{
    const value=authStore.publicSession();authStore.clear();pushNotices.clear();await stopRunner();
    const sso=session.fromPartition(storagePolicy.ssoPartition);
    if (!quitting) {
      logout = new AbortController();
      try {
        await sso.fetch(gateway()+"/api/logout",{
          method:"POST",credentials:"include",signal:AbortSignal.any([logout.signal,AbortSignal.timeout(2000)]),
          headers:{Origin:gateway(),"Content-Type":"application/json",...(value?{Authorization:"Bearer "+value.token}:{})},body:"{}",
        });
      } catch { /* Clearing the local credential is unconditional. */ }
      finally { logout = undefined; }
    }
    await sso.clearStorageData({origin:gateway()});
  },true);
  handle("skiff:folder-permissions-list", () => folderPermissions.list());
  handle("skiff:folder-permission-check", (id: unknown) => folderPermissions.check(id));
  handle("skiff:open-system-privacy-settings", (target: unknown) => folderPermissions.openSystemPrivacySettings(target));
  handle("skiff:power-settings", () => powerSave!.state());
  handle("skiff:set-prevent-sleep", (value: unknown) =>
    powerSave!.setPreventSleep(value),
  );
  handle("skiff:authorize", async (value: string) => {
    const url = new URL(value),
      callback = new URL(gateway() + "/skiff/callback");
    if (
      url.origin !== gateway() ||
      url.pathname !== "/oauth2/authorize" ||
      url.searchParams.get("client_id") !== connection.clientId ||
      url.searchParams.get("redirect_uri") !== callback.href ||
      url.searchParams.get("code_challenge_method") !== "S256"
    )
      throw Error("Invalid authorization request");
    const generation = ++authRequest;
    browserState = "";
    authWindow?.close();
    if (url.searchParams.has("identity_provider")) {
      const state = url.searchParams.get("state") || "";
      if (!/^paico-desktop\.[A-Za-z0-9_-]{32}$/.test(state) || url.username || url.password)
        throw Error("Invalid provider request");
      browserState = state;
      try {
        return await shell.openExternal(url.href);
      } catch {
        browserState = "";
        throw Error("Cannot open the sign-in page");
      }
    }
    const authSession = session.fromPartition(storagePolicy.ssoPartition);
    const proxy = await proxyFor(url.href);
    await authSession.setProxy(
      proxy
        ? {
            mode: "fixed_servers",
            proxyRules: toElectronProxyRules(proxy),
            proxyBypassRules: "localhost;127.0.0.1;[::1]",
          }
        : { mode: "direct" },
    );
    await authSession.forceReloadProxyConfig();
    if (
      quitting ||
      generation !== authRequest ||
      !window ||
      window.isDestroyed()
    )
      return;
    const workArea =
      window && !window.isDestroyed()
        ? screen.getDisplayMatching(window.getBounds()).workAreaSize
        : screen.getPrimaryDisplay().workAreaSize;
    const popup = new BrowserWindow({
      icon: currentIcon(),
      backgroundColor: windowBackgroundColor(nativeTheme.shouldUseDarkColors),
      width: Math.min(620, workArea.width),
      height: Math.min(760, workArea.height),
      minWidth: Math.min(360, workArea.width),
      minHeight: Math.min(320, workArea.height),
      parent: window || undefined,
      modal: true,
      webPreferences: {
        session: authSession,
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
      },
    });
    authWindow = popup;
    popup.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
    const intercept = (event: Electron.Event, address: string) => {
      const target = new URL(address);
      if (target.origin !== callback.origin) {
        event.preventDefault();
        return;
      }
      if (target.pathname === callback.pathname) {
        event.preventDefault();
        void window?.loadURL(trustedOrigin + "/?" + target.searchParams).catch(unavailableLogin);
        popup.close();
      }
    };
    popup.webContents.on("will-navigate", intercept);
    popup.webContents.on("will-redirect", intercept);
    popup.once("closed", () => {
      if (authWindow === popup) authWindow = null;
    });
    try {
      await popup.loadURL(url.href);
    } catch {
      if (!popup.isDestroyed()) popup.close();
      throw Error("Cannot open the sign-in page");
    }
  });
  handle("skiff:avatar-cache-read", async (filename: string) =>
    readAvatarCache(join((await accountProfile()).root,"bot-avatars"), filename),
  );
  handle("skiff:avatar-cache-write", async (filename: string, bytes: Uint8Array) =>
    writeAvatarCache(join((await accountProfile()).root,"bot-avatars"), filename, bytes),
  );
  handle("skiff:user-avatar-cache-read", async (userId: string, sha256: string) =>
    readUserAvatarCache(join((await accountProfile()).root,"user-avatars"), userId, sha256),
  );
  handle("skiff:user-avatar-cache-write", async (userId: string, sha256: string, bytes: Uint8Array) =>
    writeUserAvatarCache(join((await accountProfile()).root,"user-avatars"), userId, sha256, bytes),
  );
  handle("skiff:user-avatar-cache-clear", (userId?: string, keepSha256?: string | null) =>
    profile && clearUserAvatarCache(join(profile.root,"user-avatars"), userId, keepSha256),
  );
  handle("skiff:runner-status", async () => { if (authStore.publicSession()) await accountProfile(); return status(); });
  handle("skiff:session-files", (user: string, session_id: string, version = "") => {
    if (typeof session_id !== "string" || !/^[a-f0-9]{32}$/.test(session_id) ||
        typeof version !== "string" || version && !/^[a-f0-9]{64}$/.test(version)) throw Error("Invalid session");
    return fileRequest(localRunner(user), "session", {session_id, version});
  }, false, true);
  handle("skiff:toolbox-status", toolboxStatus, false, true);
  handle("skiff:skill-cache-stats", async () => skillCache.run(runnerBinary(), (await accountProfile()).root, runner?.socket ?? null, false), true);
  handle("skiff:skill-cache-clear", async () => skillCache.run(runnerBinary(), (await accountProfile()).root, runner?.socket ?? null, true), true);
  handle("skiff:runner-start", startRunner, true);
  handle("skiff:runner-stop", stopRunner, true);
  handle(
    "skiff:runner-configure",
    async (config: {
      server: string;
      user_id: string;
      token: string;
      agents: Choice[];
    }) => {
      // Server is deployment configured, never an arbitrary renderer-specified address.
      if (
        config.server !== gateway() ||
        !/^[a-f0-9]{32}$/.test(config.user_id) ||
        typeof config.token !== "string" ||
        !Array.isArray(config.agents) ||
        config.agents.length > agentKinds.length ||
        config.agents.some(
          (a) =>
            !agentKinds.includes(a.kind) ||
            typeof a.enabled !== "boolean",
        )
      )
        throw Error("Invalid runner configuration");
      const current = await accountProfile();
      if (config.token !== authStore.publicSession()?.token || config.user_id !== current.user) throw Error("Login changed");
      settings = {node_id:current.node_id, agents:config.agents};
      patchDesktopSettings(current.path, settings);
      runnerConfig ??= {server:config.server, user_id:current.user, token:config.token};
      return status();
    },
    true, true,
  );
  let locked=false, suspended=false;
  const viewChanged=()=>{if(window&&!window.isDestroyed())window.webContents.send("skiff:view-change",!locked && !suspended);};
  powerMonitor.on("lock-screen",()=>{locked=true;viewChanged();});
  powerMonitor.on("unlock-screen",()=>{locked=false;viewChanged();});
  powerMonitor.on("suspend",()=>{suspended=true;viewChanged();});
  powerMonitor.on("resume",()=>{suspended=false;viewChanged();});
  handle("skiff:view-idle",()=>!locked&&!suspended&&window&&!window.isDestroyed()&&window.isVisible()&&window.isFocused()&&!window.isMinimized()
    ?powerMonitor.getSystemIdleTime()*1000:60000);
  if (process.platform === "darwin" || process.platform === "win32") {
    const publish = (state: UpdateState) => {
      if (!updater.available || state.required || updater.busy) {
        activeUpdateNotice?.close();
        activeUpdateNotice = undefined;
      }
      nodeUpdate.publish(state);
      native.sync();
      const label = native.menuItem().label;
      if (label !== menuLabel) {
        menuLabel = label;
        refreshMenus();
      }
      if (state.required) authWindow?.close();
      const page = window?.webContents;
      if (page && !page.isDestroyed() && !page.isCrashed() && new URL(page.getURL() || "about:blank").origin === trustedOrigin)
        page.send("skiff:update-state", state);
    };
    let activeUpdateNotice: Notification | undefined;
    app.once("quit", () => {
      activeUpdateNotice?.close();
      activeUpdateNotice = undefined;
    });
    const updater = nodeUpdate.updater = new AppUpdater({
      waitForNode: () => nodeUpdate.waitForNode(),
      gateway: () => gateway().replace(/\/+$/, ""), settings: join(app.getPath("userData"), "desktop-settings.json"),
      platform: process.platform === "darwin" ? "macos" : "windows",
      arch: process.arch, current: desktopBuild, canInstall: canInstallArchive(app.isPackaged, storagePolicy.useMockKeychain),
      target: { packaged: app.isPackaged, exe: process.execPath, userData: app.getPath("userData"), bundleId: loadBuildConfig(app.isPackaged).apple_bundle_id },
      request: (url, options) => desktopSession().fetch(url, options),
      publish,
      notify: release => {
        if (updater.state.required || !Notification.isSupported()) return false;
        const title = native.releaseTitle(release.label);
        activeUpdateNotice?.close();
        const note = new Notification({ title, body: release.notes.slice(0, 240) || localizedAppName(nativeLocale()) });
        activeUpdateNotice = note;
        const clear = () => { if (activeUpdateNotice === note) activeUpdateNotice = undefined; };
        note.once("close", clear);
        note.once("failed", clear);
        note.once("click", () => {
          clear();
          if (updater.available === release) void native.show();
        });
        note.show();
        return true;
      },
      quit: () => app.quit(),
    });
    const native = nativeUpdates = new NativeUpdates(updater, nativeLocale, `${desktopBuild.version} (${desktopBuild.build_number})`, { dialog, shell });
    let menuLabel = native.menuItem().label;
    handle("skiff:update-ui", (locale, release) => {
      if ((locale === "zh" || locale === "en") && locale !== menuLocale) {
        menuLocale = locale;
        refreshMenus();
      }
      if (typeof release === "string" && release === updater.available?.id)
        native.rendererPresented(release);
    }, false, true);
    for (const client of [desktopSession(), session.fromPartition(storagePolicy.ssoPartition)]) {
      client.webRequest.onResponseStarted(({ statusCode, url }) => {
        if (statusCode !== 426) return;
        const { origin, pathname } = new URL(url);
        // The updater checks the request generation before applying release responses.
        if (pathname === "/release/v1/public/apps/paico/check") return;
        if (origin === gateway() || origin === trustedOrigin) updater.requireUpdate();
      });
    }
    void updater.check();
    setInterval(() => { if (!quitting) void updater.check(); }, 4 * 60 * 60_000).unref();
    handle("skiff:update-state", () => updater.state, false, true);
    handle("skiff:update-check", async () => { await updater.check(true); }, false, true);
    handle("skiff:update-beta", beta => updater.setBeta(beta), false, true);
    handle("skiff:update-install", id => updater.install(id), false, true);
    handle("skiff:update-dismiss", id => updater.dismiss(id), false, true);
    handle("skiff:update-reveal", () => {
      if (updater.state.error === "readonly" && updater.verifiedZip) shell.showItemInFolder(updater.verifiedZip);
    }, false, true);
  }
  const pushNotices = new NativePushNotices(
    ({title,body})=>Notification.isSupported()?new Notification({title,body}):undefined,
    deepLink=>{
      showWindow();
      if(window&&!window.isDestroyed())window.webContents.send("skiff:push-navigate",deepLink);
    }
  );
  handle("skiff:push-notify",(payload:unknown)=>pushNotices.notify(payload));
  handle("skiff:push-clear",(activityId?:string)=>pushNotices.clear(activityId));
  handle("skiff:notify-transfer",(message:string)=>{if(typeof message!=="string"||message.length>1024)throw Error("Invalid transfer notice");if(Notification.isSupported())new Notification({title:localizedAppName(systemLocale()),body:message}).show();});
  handle("skiff:receive-dir",currentReceiveDir);
  handle("skiff:select-receive-dir",async()=>{
    if(!window)return currentReceiveDir();
    const owner=await accountProfile();
    const result=await dialog.showOpenDialog(window,{title:"选择接收文件目录",properties:["openDirectory","createDirectory"]});
    return withRunnerLock(() => {
      if (owner !== profile) throw Error("Login changed");
      return result.canceled||!result.filePaths[0]?currentReceiveDir():changeReceiveDir(realpathSync(result.filePaths[0]));
    });
  },false,true);
  handle("skiff:reset-receive-dir",()=>changeReceiveDir(app.getPath("downloads")),true);
  handle("skiff:reveal-received-file",(path:unknown)=>shell.showItemInFolder(revealableFile(currentReceiveDir(),path)));
}
const pageServer = createPageServer({ webRoot, packaged: app.isPackaged, gateway, proxyFor });

async function createWindow() {
  const url = await pageServer.pageURL();
  trustedOrigin = new URL(url).origin;
  const workArea = screen.getPrimaryDisplay().workAreaSize;
  const chrome = getWindowChrome(process.platform);
  const theme = systemTitleBarTheme();
  rendererThemePreference = undefined;
  rendererTitleBarTheme = undefined;
  window = new BrowserWindow({
    show: false,
    icon: currentIcon(),
    width: Math.min(1440, workArea.width),
    height: Math.min(920, workArea.height),
    minWidth: Math.min(780, workArea.width),
    minHeight: Math.min(560, workArea.height),
    title: localizedAppName(systemLocale()),
    backgroundColor: windowBackgroundColor(theme === "dark"),
    ...windowChromeOptions(process.platform, theme),
    webPreferences: {
      session: desktopSession(),
      preload: join(__dirname, "preload.js"),
      additionalArguments: ["--skiff-window-chrome=" + JSON.stringify(chrome), "--skiff-app-version=" + desktopBuild.version, "--skiff-app-build=" + desktopBuild.build_number],
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  if (process.platform === "win32" && app.isPackaged)
    window.setAppDetails(windowsAppDetails(process.execPath, app.getName()));
  window.webContents.setWindowOpenHandler(({ url }) => {
    const u = new URL(url);
    if (["https:", "http:"].includes(u.protocol)) void shell.openExternal(url);
    return { action: "deny" };
  });
  window.webContents.on("will-navigate", (event, url) => {
    if (new URL(url).origin !== trustedOrigin) event.preventDefault();
  });
  const created = window;
  watchPortraitVisibility(created, trustedOrigin, powerMonitor, process.platform === "darwin" ? systemPreferences : undefined);
  created.show();
  const stopWatching = folderPermissions.observe(created, () => {
    const page = created.webContents;
    if (window === created && !page.isDestroyed() && new URL(page.getURL() || "about:blank").origin === trustedOrigin)
      page.send("skiff:folder-permissions-changed");
  });
  const broadcastMaximized = () => {
    if (
      window === created &&
      !created.isDestroyed() &&
      !created.webContents.isDestroyed() &&
      new URL(created.webContents.getURL() || "about:blank").origin === trustedOrigin
    )
      created.webContents.send("skiff:window-maximized-changed", created.isMaximized());
  };
  created.on("maximize", broadcastMaximized);
  created.on("unmaximize", broadcastMaximized);
  created.on("enter-full-screen", broadcastMaximized);
  created.on("leave-full-screen", broadcastMaximized);
  created.on("close", (event) => {
    if (!quitting) {
      event.preventDefault();
      authRequest++;
      authWindow?.close();
      created.webContents.send("skiff:window-hidden");
      created.hide();
    }
  });
  const unavailable = () => {
    if (!quitting && window === created) nativeUpdates?.rendererPresented();
  };
  created.webContents.on("did-start-navigation", details => {
    if (details.isMainFrame && !details.isSameDocument) unavailable();
  });
  created.webContents.on("render-process-gone", (_event,details)=>{
    if(healthEnabled && !quitting && window===created && details.reason==="crashed")crashed=true;
    unavailable();
  });
  created.on("unresponsive", unavailable);
  created.once("closed", () => {
    stopWatching();
    unavailable();
    if (window === created) window = null;
  });
  const invite = authStore.publicSession() ? "" : startupInvite;
  startupInvite = "";
  try {
    await created.loadURL(url + invite);
  } catch (error) {
    if (invite) throw Error("Cannot open the sign-in page");
    throw error;
  }
}
let windowCreation: Promise<void> | undefined;
function showWindow() {
  if (quitting || !connection) return;
  if (window && !window.isDestroyed()) {
    if (window.isMinimized()) window.restore();
    window.show();
    window.focus();
    return;
  }
  void ensureWindow().catch((error) => console.error("无法打开派派协作：", error));
}
function ensureWindow() {
  return (windowCreation ??= createWindow().finally(() => {
    windowCreation = undefined;
  }));
}
let quitReady = false;
const systemLocale = () => app.getPreferredSystemLanguages()[0] || app.getLocale();
const nativeLocale = () => menuLocale || systemLocale();
function localizeMenu(menu: Menu, locale: string) {
  for (const item of menu.items) {
    item.label = nativeMenuLabel(locale, item.role, item.label);
    if (item.submenu) localizeMenu(item.submenu, locale);
  }
  return menu;
}
function refreshMenus() {
  const locale = nativeLocale();
  const name = localizedAppName(locale);
  if (process.platform === "darwin" && nativeUpdates) {
    // Keep Electron's native roles and shortcuts, including About and Services.
    app.setName(name);
    const menu = Menu.buildFromTemplate([
      { role: "appMenu", label: name },
      { role: "fileMenu" },
      { role: "editMenu" },
      { role: "viewMenu" },
      { role: "windowMenu" },
    ]);
    menu.items[0].submenu!.insert(1, new MenuItem(nativeUpdates.menuItem()));
    Menu.setApplicationMenu(localizeMenu(menu, locale));
  }
  tray?.setToolTip(name);
  refreshTrayMenu();
}
function refreshTrayMenu() {
  if (!tray || tray.isDestroyed() || !powerSave) return;
  const locale = nativeLocale();
  const labels = trayLabels(locale);
  tray.setContextMenu(
    Menu.buildFromTemplate(trayMenuTemplate(locale,
      preventSleepMenuItem(powerSave, locale, (error) => {
        refreshTrayMenu();
        dialog.showErrorBox(labels.powerError, String(error));
      }),
      showWindow,
      () => app.quit(),
      nativeUpdates?.menuItem(),
    )),
  );
}
const appProfile = desktopProfile(
  app.getPath("appData"),
  app.commandLine.getSwitchValue("user-data-dir"),
);
mkdirSync(appProfile.path, { recursive: true, mode: 0o700 });
app.setPath("userData", appProfile.path);
let signing: unknown;
if (process.platform === "darwin" && app.isPackaged) {
  try { signing = JSON.parse(readFileSync(join(process.resourcesPath, "skiff-signing.json"), "utf8")); }
  catch { /* Other local builds without signing metadata use temporary sessions. */ }
}
const storagePolicy = credentialStorage(appProfile, process.platform, app.isPackaged, signing);
const sessionData = storagePolicy.sessionData ||
  mkdtempSync(join(tmpdir(), "skiff-desktop-session-"));
mkdirSync(sessionData, { recursive: true, mode: 0o700 });
app.setPath("sessionData", sessionData);
// Persistent partitions live under userData. An unsigned development session
// uses the existing disposable directory and never opens a persistent cache.
const media=new MediaStore(sessionData);
function forgetMedia(){
  try {media.forget();} catch {console.warn("Could not clear desktop media cache");}
}
if (storagePolicy.useMockKeychain) {
  app.commandLine.appendSwitch("use-mock-keychain");
  app.once("quit", () => {
    try { rmSync(sessionData, { recursive: true, force: true }); }
    catch (error) { console.warn("无法清理临时桌面会话：", error); }
  });
} else if (process.platform === "darwin") {
  app.commandLine.removeSwitch("use-mock-keychain");
}
// Electron captures the keychain service before ready. Separate this stable
// storage identity from the localized app name, and from all legacy keys.
app.setName(storagePolicy.storageName);
// Electron navigation errors include the full URL, even its fragment.
const unavailableLogin = () => console.error("Cannot open the sign-in page");
function receiveLoginLink(raw: string) {
  const suffix = loginLink(raw, browserState);
  if (!suffix || authStore?.publicSession()) return;
  if (suffix.startsWith("?")) browserState = "";
  if (window && !window.isDestroyed()) void window.loadURL(trustedOrigin + "/" + suffix).catch(unavailableLogin);
  else startupInvite = suffix;
  showWindow();
}
app.on("open-url", (event, raw) => {event.preventDefault(); receiveLoginLink(raw);});
const primaryInstance = app.requestSingleInstanceLock();
if (!primaryInstance) {
  quitReady = true;
  app.quit();
} else
  app
    .whenReady()
    .then(async () => {
      const locale = systemLocale();
      const name = localizedAppName(locale);
      app.setName(name);
      nativeTheme.themeSource = "system";
      nativeTheme.on("updated", () => {
        const systemTheme = systemTitleBarTheme();
        // Native icons always follow the OS; only the app chrome can opt out.
        appIcon?.setSystemTheme(systemTheme);
        const resolved = rendererThemePreference === "system" || rendererTitleBarTheme === undefined
          ? systemTheme
          : rendererTitleBarTheme;
        if (rendererThemePreference === "system") rendererTitleBarTheme = resolved;
        applyWindowChromeTheme(window, process.platform, resolved);
        if (authWindow && !authWindow.isDestroyed())
          authWindow.setBackgroundColor(windowBackgroundColor(systemTheme === "dark"));
      });
      if (process.platform === "win32") {
        app.setAppUserModelId(windowsAppId);
        if (app.isPackaged) app.setAsDefaultProtocolClient("skiff");
        Menu.setApplicationMenu(null);
      } else if (process.platform !== "darwin") {
        const menu = Menu.getApplicationMenu();
        if (menu) Menu.setApplicationMenu(localizeMenu(menu, locale));
      }
      appIcon = new AppIconManager(theme => {
        const iconPath = appIconPath(iconAssets, theme);
        const icon = loadIcon(iconPath);
        app.dock?.setIcon(icon);
        if (process.platform !== "darwin") {
          for (const item of BrowserWindow.getAllWindows()) item.setIcon(icon);
          tray?.setImage(createTrayIcon(theme));
        }
        app.setAboutPanelOptions({
          applicationName: name,
          applicationVersion: app.getVersion(),
          iconPath,
        });
      }, systemTitleBarTheme());
      removeRetiredDefaultAgentFiles(app.getPath("userData"));
      connection = loadServerSettings(app.isPackaged);
      powerSave = new PowerSaveManager(
        join(app.getPath("userData"), "desktop-settings.json"),
        powerSaveBlocker,
      );
      powerSave.subscribe((state) => {
        refreshTrayMenu();
        if (
          window &&
          !window.isDestroyed() &&
          new URL(window.webContents.getURL() || "about:blank").origin === trustedOrigin
        )
          window.webContents.send("skiff:power-settings-changed", state);
      });
      await applyProxy();
      authStore=new AuthSessionStore(storagePolicy.authFile,safeStorage,()=>connection,(url,init)=>net.isOnline()?desktopSession().fetch(url,init):Promise.reject(Error("Network offline")), (value:PublicSession|null)=>{
        if(value&&runnerConfig){runnerConfig.token=value.token;if(runner?.socket.writable)runner.socket.write(JSON.stringify({token:value.token})+"\n");}
        if (!value) { forgetMedia(); resetProfile(); void withRunnerLock(()=>stopRunner()).catch(()=>{}); }
        if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:auth-session-changed",value);
      }, (value:DesktopAuthState)=>{
        if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:auth-state-changed",value);
      });
      powerMonitor.on("resume",recoverAuthOnWake);
      powerMonitor.on("unlock-screen",recoverAuthOnWake);
      tray = new Tray(createTrayIcon(appIcon.getTheme()));
      tray.on("click", showWindow);
      installIpc();
      refreshMenus();
      // A broken page must not tear down the native recovery path or acknowledge a bad install.
      try {
        await ensureWindow();
        updateHealthy(false);
      } catch (error) {
        if (!nativeUpdates) throw error;
        console.error("Could not load PaiCo", error);
      }
    })
    .catch((error) => {
      dialog.showErrorBox(/^zh(?:[-_]|$)/i.test(systemLocale()) ? "派派协作启动失败" : "Could not start PaiCo", String(error));
      app.quit();
    });
app.on("activate", showWindow);
app.on("second-instance", (_event, argv) => {
  const link = argv.find(arg => arg.startsWith("skiff://"));
  if (link) receiveLoginLink(link);
  else showWindow();
});
app.on("before-quit", (event) => {
  if (quitReady) return;
  event.preventDefault();
  if (quitting) return;
  quitting = true;
  logout?.abort();
  void withRunnerLock(() => quitRunner(app.getPath("userData")))
    .then(async () => {
      powerSave?.dispose();
      if(authStore){
        powerMonitor.removeListener("resume",recoverAuthOnWake);
        powerMonitor.removeListener("unlock-screen",recoverAuthOnWake);
      }
      // Allow a pending rotation to persist, but don't trap Quit behind a stalled connection.
      await Promise.race([authStore?.dispose(), delay(10_000)]);
      authWindow?.close();
      for (const channel of ipcChannels) ipcMain.removeHandler(channel);
      pageServer.close();
      tray?.destroy();
      quitReady = true;
      app.quit();
    })
    .catch((error) => {
      quitting = false;
      const zh = /^zh(?:[-_]|$)/i.test(systemLocale());
      dialog.showErrorBox(zh ? "无法退出派派协作" : "Could not quit PaiCo", String(error));
    });
});
app.on("window-all-closed", () => {
  /* The tray stays available independently of the local device. */
});
