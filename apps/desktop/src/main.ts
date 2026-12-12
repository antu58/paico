import { NativePushNotices } from "./push-notifications";
import {
  app,
  BrowserWindow,
  Tray,
  Menu,
  dialog,
  ipcMain,
  nativeImage,
  nativeTheme,
  shell,
  session,
  screen,
  powerSaveBlocker,
  powerMonitor,
  net,
  Notification,
  safeStorage,
  type OpenDialogOptions,
} from "electron";
import { maxChatFileSelection, revealChatPath, selectChatPaths } from "./chat-files";
import {AuthSessionStore,type DesktopAuthState,type PublicSession,type Session} from "./auth-session";
import { spawn, execFile, type ChildProcess } from "node:child_process";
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
import { hostname, tmpdir } from "node:os";
import { localOSVersion } from "./os-version";
import { createInterface } from "node:readline";
import { patchDesktopSettings, receiveDirectory, revealableFile } from "./desktop-settings";
import { randomUUID } from "node:crypto";
import { createServer, request as httpRequest, type Server } from "node:http";
import type { Socket } from "node:net";
import { terminateChild } from "./runner-lifecycle";
import { SkillCacheControl } from "./skill-cache";
import { FolderPermissions } from "./folder-permissions";
import {
  removeRetiredDefaultAgentFiles,
  runnerEnvironment,
} from "./managed-agent";
import { request as httpsRequest } from "node:https";
import { clearUserAvatarCache, readAvatarCache, readUserAvatarCache, writeAvatarCache, writeUserAvatarCache } from "./avatar-cache";
import { AppIconManager, appIconPath, trayIconPath } from "./app-icon";
import { PowerSaveManager, preventSleepMenuItem } from "./power-save";
import { credentialStorage, desktopProfile, localizedAppName, nativeMenuLabel, trayLabels, trayMenuTemplate, windowBackgroundColor } from "./branding";
import { applyWindowChromeTheme, getWindowChrome, windowChromeOptions, type TitleBarTheme } from "./window-chrome";
import {
  loadServerSettings,
  resolveProxy,
  toElectronProxyRules,
  requestAgent,
  proxyEnvironment,
  type ServerSettings,
} from "./server-settings";

import { DesktopUpdater, updateBuild, updatePlatform, type DownloadProgress } from "./updater";

const webRoot = app.isPackaged
  ? join(process.resourcesPath, "web")
  : resolve(__dirname, "../../web/dist");
const iconAssets = resolve(__dirname, "../assets");
let appIcon: AppIconManager;
const currentIconPath = () => appIconPath(iconAssets, appIcon.getTheme());
function createTrayIcon(theme: TitleBarTheme) {
  const icon = nativeImage.createFromPath(trayIconPath(iconAssets, theme));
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
let authWindow: BrowserWindow | null = null;
let authStore:AuthSessionStore;
let wakeRecoveryPending=false;
function recoverAuthOnWake(){
  if(quitting||wakeRecoveryPending||authStore?.authState().status!=="restoring")return;
  wakeRecoveryPending=true;
  void authStore.retryRestore().catch(()=>{}).finally(()=>{wakeRecoveryPending=false;});
}
let authRequest = 0;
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
  server: Server | null = null,
  runner: ChildProcess | null = null,
  quitting = false;
let trustedOrigin = "";
let updater: DesktopUpdater;
let pendingUpdateCheck = false;
function chatFileDevice() {
  const node_id = settings?.node_id;
  const device_name = [...hostname().replace(/\p{Cc}/gu, "")].slice(0, 128).join("") || "Desktop";
  const local = typeof node_id === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(node_id) && node_id !== "cloud" && !node_id.startsWith("browser-");
  return { node_id: local ? node_id : undefined, device_name };
}

async function pickChatFiles(parent: BrowserWindow) {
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
    if (!mode || parent.isDestroyed()) return selectChatPaths([], chatFileDevice(), true);
    properties = mode === "folder" ? ["openDirectory"] : ["openFile", "multiSelections"];
  }
  const choice = await dialog.showOpenDialog(parent, {properties});
  return selectChatPaths(choice.canceled ? [] : choice.filePaths.slice(0, maxChatFileSelection + 1), chatFileDevice(), true);
}

function sendUpdateEvent(channel: string, payload?: DownloadProgress) {
  if (window && !window.isDestroyed() && !window.webContents.isDestroyed() &&
      new URL(window.webContents.getURL() || "about:blank").origin === trustedOrigin) {
    window.webContents.send(channel, payload);
  }
}
const systemTitleBarTheme = (): TitleBarTheme => nativeTheme.shouldUseDarkColors ? "dark" : "light";
let rendererThemePreference: "system" | TitleBarTheme | undefined;
let rendererTitleBarTheme: TitleBarTheme | undefined;
type AgentKind = "codex" | "claude" | "agy" | "zcode" | "pi";
type AgentProbe = {engine:AgentKind;label:string;found:boolean;runnable:boolean;reason?:string;command?:string;path?:string;version?:string;alreadyAdded?:boolean;available?:boolean;status?:string;models?:unknown;default_model?:string;default_thinking?:string};
type Choice = { kind: AgentKind; enabled: boolean };
type LocalSettings = {
  node_id: string;
  agents: Choice[];
};
let settings: LocalSettings;
let runnerConfig:
  | { server: string; user_id: string; token: string }
  | undefined;
let runnerMessage = "";
const skillCache = new SkillCacheControl();
const folderPermissions = new FolderPermissions({ openExternal: url => shell.openExternal(url) });
const bundledPi = () => join(__dirname, app.isPackaged && process.platform === "darwin"
  ? "../bin/pi"
  : "../node_modules/.bin/pi");
const runnerBinary = () =>
  process.env.SKIFF_RUNNER_BINARY ||
  join(
    process.resourcesPath,
    "node-runner" + (process.platform === "win32" ? ".exe" : ""),
  );
const desktopSettingsPath = () => join(app.getPath("userData"), "desktop-settings.json");
const currentReceiveDir = () => receiveDirectory(desktopSettingsPath(), app.getPath("downloads"));
type AgentProbeOptions={localOnly?:boolean};
function validateAgentProbeOptions(value:unknown):AgentProbeOptions|undefined {
  if(value===undefined)return undefined;
  if(!value||typeof value!=="object"||Object.getPrototypeOf(value)!==Object.prototype||Object.keys(value).some(key=>key!=="localOnly"))throw Error("无效的 Agent 扫描选项");
  const {localOnly}=value as AgentProbeOptions;
  if(localOnly!==undefined&&typeof localOnly!=="boolean")throw Error("无效的 Agent 扫描选项");
  return {localOnly};
}
async function probeLocalAgents(options?:AgentProbeOptions): Promise<AgentProbe[]> {
  const localOnly=options?.localOnly===true;
  // Fast scans must not wait for a PAC lookup or any provider network query.
  const proxy=localOnly?undefined:await providerProxy();
  return new Promise((resolve,reject)=>{
    execFile(runnerBinary(), localOnly?["-probe-agents","-probe-local-only"]:["-probe-agents"], {
      env:{...runnerEnvironment(process.env,true),...proxyEnvironment(proxy,[])},
      timeout:localOnly?5_000:15_000,maxBuffer:1024<<10,windowsHide:true,
    },(error,stdout,stderr)=>{
      if(error){
        // An older runner may not understand the fast flag. Do not silently
        // switch to a network scan: startup can fall back to configured agents,
        // and the renderer can request a separate full scan.
        if(localOnly&&/(?:flag provided but not defined|unknown flag).*probe-local-only/i.test(stderr))reject(Error("当前本机设备不支持快速扫描，请使用完整扫描。"));
        else reject(Error(error.killed||error.code==="ETIMEDOUT"?"扫描本机 Agent 超时，请稍后重试。":"无法扫描本机 Agent，请检查 node-runner。"));
        return;
      }
      try {const rows=JSON.parse(stdout) as AgentProbe[];resolve(rows.map(row=>({...row,alreadyAdded:settings.agents.some(a=>a.kind===row.engine)})));}
      catch {reject(Error("无效的 Agent 探测结果"));}
    });
  });
}
async function changeReceiveDir(dir:string) {
  patchDesktopSettings(desktopSettingsPath(),{receiveDir:dir});
  await reloadRunningRunner();
  return currentReceiveDir();
}
async function reloadRunningRunner() {
  const active=runnerConfig;
  if (runner && active) {
    // Keep the live configuration (including token refreshes) while stopping.
    const previous = runner;
    await terminateChild(previous);
    if (runner === previous) runner = null;
    await startRunner();
  }
}
const settingsPath = () =>
  join(app.getPath("userData"), "runner-settings.json");
function readSettings(): LocalSettings {
  let parsed: Partial<LocalSettings> = {};
  try {
    const raw = JSON.parse(
      readFileSync(settingsPath(), "utf8"),
    );
    if (raw && typeof raw === "object" && !Array.isArray(raw)) parsed = raw;
  } catch {
    /* not configured */
  }
  const initial: LocalSettings = {
    node_id: parsed.node_id || "desktop-" + randomUUID().replaceAll("-", "").slice(0, 24),
    agents: Array.isArray(parsed.agents) ? parsed.agents : [],
  };
  if (!parsed.node_id || !Array.isArray(parsed.agents)) persistSettings(initial);
  return initial;
}
function persistSettings(value: LocalSettings) {
  patchDesktopSettings(settingsPath(), value);
}
// The operating system version does not change during this app session.
const osVersion = localOSVersion();
function status() {
  return {
    running: runner !== null,
    configured: existsSync(runnerBinary()) && Boolean(runnerConfig),
    message:
      runnerMessage ||
      (!existsSync(runnerBinary())
        ? "未配置 node-runner 可执行文件，请设置 SKIFF_RUNNER_BINARY。"
        : ""),
    node_id: settings.node_id,
    name: hostname(),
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
  const child = runner;

  if (child) {
    runnerMessage = "已请求停止 node-runner。";
    await terminateChild(child);
    if (runner === child) runner = null;
  }
  return status();
}
let runnerQueue: Promise<unknown> = Promise.resolve();
function withRunnerLock<T>(operation: () => T | Promise<T>): Promise<T> {
  const result = runnerQueue.then(operation);
  runnerQueue = result.catch(() => undefined);
  return result;
}
async function startRunner() {
  if (quitting || runner) return status();
  if (!runnerConfig || !existsSync(runnerBinary())) {
    runnerMessage = "请先登录并设置 SKIFF_RUNNER_BINARY。";
    return status();
  }
  const engines: Record<string, { executable: string; args?: string[] }> =
    JSON.parse(process.env.SKIFF_AGENT_CONFIG || "{}");
  const selected: typeof engines = {};
  if (existsSync(bundledPi()))
    selected.pi = { executable: realpathSync(bundledPi()) };
  let probes: AgentProbe[] | undefined;
  try {
    probes = await probeLocalAgents({localOnly:true});
  } catch {
    // A cold-start CLI scan must not prevent the node from connecting. The
    // runner will resolve the configured engines and report their availability.
  }
  for (const a of settings.agents.filter((a) => a.enabled)) {
    if (!probes) {
      selected[a.kind] = engines[a.kind] || { executable: a.kind };
      continue;
    }
    const probe = probes.find(p => p.engine === a.kind);
    if (!probe || !(probe.available || (probe.found && probe.runnable))) continue;
    selected[a.kind] = engines[a.kind] || { executable: probe.path || a.kind };
  }
  const configPath = join(app.getPath("userData"), "runner-config.json"),
    stateDir = join(
      app.getPath("userData"),
      "node-state",
      runnerConfig.user_id,
    );
  writeFileSync(
    configPath,
    JSON.stringify({
      server: runnerConfig.server,
      user_id: runnerConfig.user_id,
      node_id: settings.node_id,
      name: hostname(),
      device_type: "desktop",
      state_dir: stateDir,
      engines: selected,
    }),
    { mode: 0o600 },
  );
  const activeConfig = runnerConfig;
  const gatewayProxy = await proxyFor(activeConfig.server).catch(()=>undefined);
  // The server may authorize a previously disabled (or newly installed)
  // external Agent after startup. Keep its local provider environment ready
  // even if the initial selection contains only managed Pi.
  const proxy = gatewayProxy || await providerProxy();
  const directHosts =
    !gatewayProxy && proxy ? [new URL(activeConfig.server).hostname] : [];
  if (quitting || runnerConfig !== activeConfig || runner) return status();
  runner = spawn(runnerBinary(), ["-config", configPath], {
    env: {
      ...runnerEnvironment(process.env, true),
      ...proxyEnvironment(proxy, directHosts),
      SKIFF_TOKEN: activeConfig.token,
      SKIFF_RECEIVED_DIR: currentReceiveDir(),
      SKIFF_VNC_ADDR: process.env.SKIFF_VNC_ADDR || "127.0.0.1:5900",
      SKIFF_ENABLE_REMOTE_DESKTOP:
        process.env.SKIFF_ENABLE_REMOTE_DESKTOP || "false",
    },
    stdio: ["pipe", "pipe", "pipe"],
    windowsHide: true,
  });
  const child = runner;
  child.stdin?.on("error",()=>{});
  runnerMessage = probes
    ? "node-runner 已启动；连接状态以云端注册表为准。"
    : "启动时扫描本机 Agent 超时或失败，已先启动本机设备并将在后台继续探测。";
  child.stderr?.resume();
  if(child.stdout)createInterface({input:child.stdout}).on("line",line=>{
    if(skillCache.receiveLine(child,line))return;
    if(!line.startsWith("SKIFF_TRANSFER_EVENT "))return;
    try {
      const event=JSON.parse(line.slice("SKIFF_TRANSFER_EVENT ".length));
      if(typeof event.file_name!=="string"||!["completed","failed"].includes(event.status))return;
      const title=event.status==="completed"?"已接收文件":"文件接收失败";
      const text=event.file_name+" · "+(event.status==="completed"?event.saved_path:event.error_message);
      if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:transfer-result",{message:title+"："+text,record:{...event,target_node_id:settings.node_id,source_node_id:event.source_node_id||null,created_at:event.created_at||new Date().toISOString()}});
      if(Notification.isSupported()){const note=new Notification({title,body:text});if(event.status==="completed"&&typeof event.saved_path==="string")note.on("click",()=>{try{shell.showItemInFolder(revealableFile(currentReceiveDir(),event.saved_path));}catch{/* Path may have moved. */}});note.show();}
    } catch { /* Ignore invalid process output. */ }
  });
  child.once("error", (error) => {
    if (runner !== child) return;
    // A kill error can occur while the child is still alive. Keep its
    // reference until a confirmed exit instead of orphaning it.
    if (
      child.pid === undefined ||
      child.exitCode !== null ||
      child.signalCode !== null
    )
      runner = null;
    runnerMessage = "node-runner 进程异常：" + error.message;
  });
  child.once("exit", (code, signal) => {
    if (runner !== child) return;
    runner = null;
    runnerMessage =
      code === 0 || !runnerConfig
        ? "node-runner 已停止。"
        : "node-runner 已退出（" +
          (code ?? signal) +
          "）：请检查本机 Agent CLI 和 node-runner 配置。";
  });
  return status();
}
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
  const avatarCacheRoot = join(app.getPath("userData"), "bot-avatars");
  const userAvatarCacheRoot = join(app.getPath("userData"), "user-avatars");
  handle("skiff:set-titlebar-theme", (theme: unknown) => {
    if (theme !== "light" && theme !== "dark") throw Error("Invalid title bar theme");
    rendererTitleBarTheme = theme;
    applyWindowChromeTheme(window, process.platform, theme);
  });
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
  handle("skiff:inspect-local-paths", (paths: unknown) => selectChatPaths(paths, chatFileDevice(), false), false, true);
  handle("skiff:reveal-local-file", (path: unknown, nodeId: unknown) => {
    shell.showItemInFolder(revealChatPath(path, nodeId, chatFileDevice().node_id));
  }, false, true);
  handle("skiff:update-check", () => updater.checkForUpdates());
  handle("skiff:update-download", (artifact: unknown) => updater.downloadUpdate(artifact));
  handle("skiff:update-cancel-download", () => updater.cancelDownload());
  handle("skiff:update-open", (path: unknown) => updater.openDownloadedUpdate(path));
  handle("skiff:update-open-external", (url: unknown) => updater.openExternalReleaseUrl(url));
  handle("skiff:update-take-request", () => {
    const requested = pendingUpdateCheck;
    pendingUpdateCheck = false;
    return requested;
  });
  handle("skiff:auth-session",()=>authStore.restore());
  handle("skiff:auth-state",()=>authStore.authState());
  handle("skiff:auth-retry-restore",()=>authStore.retryRestore());
  handle("skiff:auth-store",(value:Session)=>authStore.store(value));
  handle("skiff:auth-refresh",(token?:string)=>authStore.refresh(token));
  handle("skiff:auth-account-token",(rejectedToken?:string)=>authStore.accountToken(rejectedToken));
  handle("skiff:auth-clear",async()=>{
    const value=authStore.publicSession();authStore.clear();clearUserAvatarCache(userAvatarCacheRoot);await stopRunner();
    const sso=session.fromPartition(storagePolicy.ssoPartition);
    try{await sso.fetch(gateway()+"/api/logout",{method:"POST",credentials:"include",headers:{Origin:gateway(),"Content-Type":"application/json",...(value?{Authorization:"Bearer "+value.token}:{})},body:"{}"});}catch{/* Clearing the local credential is unconditional. */}
    await sso.clearStorageData({origin:gateway()});
  },true);
  handle("skiff:folder-permissions-list", () => folderPermissions.list());
  handle("skiff:folder-permission-check", (id: unknown) => folderPermissions.check(id));
  handle("skiff:folder-permissions-authorize-all", () => folderPermissions.authorizeAll());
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
    authWindow?.close();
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
      icon: currentIconPath(),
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
        void window?.loadURL(
          trustedOrigin + "/?" + target.searchParams.toString(),
        );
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
    } catch (error) {
      if (!popup.isDestroyed()) popup.close();
      throw error;
    }
  });
  handle("skiff:avatar-cache-read", (filename: string) =>
    readAvatarCache(avatarCacheRoot, filename),
  );
  handle("skiff:avatar-cache-write", (filename: string, bytes: Uint8Array) =>
    writeAvatarCache(avatarCacheRoot, filename, bytes),
  );
  handle("skiff:user-avatar-cache-read", (userId: string, sha256: string) =>
    readUserAvatarCache(userAvatarCacheRoot, userId, sha256),
  );
  handle("skiff:user-avatar-cache-write", (userId: string, sha256: string, bytes: Uint8Array) =>
    writeUserAvatarCache(userAvatarCacheRoot, userId, sha256, bytes),
  );
  handle("skiff:user-avatar-cache-clear", (userId?: string, keepSha256?: string | null) =>
    clearUserAvatarCache(userAvatarCacheRoot, userId, keepSha256),
  );
  handle("skiff:runner-status", status);
  handle("skiff:skill-cache-stats", () => skillCache.run(runnerBinary(), app.getPath("userData"), runner, false), true);
  handle("skiff:skill-cache-clear", () => skillCache.run(runnerBinary(), app.getPath("userData"), runner, true), true);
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
        config.agents.length > 5 ||
        config.agents.some(
          (a) =>
            !["codex", "claude", "agy", "zcode", "pi"].includes(a.kind) ||
            typeof a.enabled !== "boolean",
        )
      )
        throw Error("Invalid runner configuration");
      if (runnerConfig?.server === config.server && runnerConfig.user_id === config.user_id) {
        // This is a server-side switch snapshot, not a new runner identity.
        // Preserve active workers, update the compatibility settings, and
        // refresh the token through the existing private stdin channel.
        settings = { ...settings, agents: config.agents };
        persistSettings(settings);
        if (runnerConfig.token !== config.token) {
          runnerConfig.token = config.token;
          if(runner?.stdin?.writable)runner.stdin.write(JSON.stringify({token:config.token})+"\n");
        }
        return status();
      }
      const previous = runner;
      await stopRunner();
      settings = { ...settings, agents: config.agents };
      persistSettings(settings);
      runnerConfig = {
        server: config.server,
        user_id: config.user_id,
        token: config.token,
      };
      return previous ? startRunner() : status();
    },
    true,
  );
  const pushNotices = new NativePushNotices(
    ({title,body})=>Notification.isSupported()?new Notification({title,body}):undefined,
    deepLink=>{
      showWindow();
      if(window&&!window.isDestroyed())window.webContents.send("skiff:push-navigate",deepLink);
    }
  );
  handle("skiff:push-notify",(payload:unknown)=>pushNotices.notify(payload));
  handle("skiff:push-clear",()=>pushNotices.clear());
  handle("skiff:notify-transfer",(message:string)=>{if(typeof message!=="string"||message.length>1024)throw Error("Invalid transfer notice");if(Notification.isSupported())new Notification({title:localizedAppName(systemLocale()),body:message}).show();});
  handle("skiff:receive-dir",currentReceiveDir);
  handle("skiff:select-receive-dir",async()=>{
    if(!window)return currentReceiveDir();
    const result=await dialog.showOpenDialog(window,{title:"选择接收文件目录",properties:["openDirectory","createDirectory"]});
    return result.canceled||!result.filePaths[0]?currentReceiveDir():changeReceiveDir(realpathSync(result.filePaths[0]));
  },true);
  handle("skiff:reset-receive-dir",()=>changeReceiveDir(app.getPath("downloads")),true);
  handle("skiff:reveal-received-file",(path:unknown)=>shell.showItemInFolder(revealableFile(currentReceiveDir(),path)));
  // The runner needs the executable path locally; the renderer does not.
  handle("skiff:probe-local-agents",async(options?:unknown)=>(await probeLocalAgents(validateAgentProbeOptions(options))).map(({path:_,...row})=>{
    // A configured command can itself be an executable path.
    if(row.command&&/[\\/]/.test(row.command))delete row.command;
    return row;
  }));
}
const mime: Record<string, string> = {
  html: "text/html; charset=utf-8",
  js: "text/javascript; charset=utf-8",
  css: "text/css; charset=utf-8",
  svg: "image/svg+xml",
  png: "image/png",
  webp: "image/webp",
  json: "application/json; charset=utf-8",
  glsl: "text/plain; charset=utf-8",
  ico: "image/x-icon",
  webmanifest: "application/manifest+json",
};
const relaySockets = new Set<Socket>();
async function pageURL(): Promise<string> {
  let devURL: URL | undefined;
  if (!app.isPackaged && process.env.SKIFF_WEB_URL) {
    const url = new URL(process.env.SKIFF_WEB_URL);
    if (
      url.protocol !== "http:" ||
      !["localhost", "127.0.0.1"].includes(url.hostname)
    )
      throw Error("Dev URL must be loopback HTTP");
    devURL = url;
  } else if (!existsSync(join(webRoot, "index.html"))) {
    throw Error("未找到 Web 构建产物；先在 apps/web 执行 npm run build。");
  }
  if (server && trustedOrigin) return trustedOrigin + "/";
  // Serve exactly the shared Vite dist and relay the configured gateway. No UI copy.
  server = createServer(async (req, res) => {
    const target = new URL(gateway());
    const raw = req.url || "/";
    const parsed = new URL(raw, "http://127.0.0.1");
    const pathname = parsed.pathname;
    if (trustedOrigin && req.headers.host !== new URL(trustedOrigin).host) {
      res.writeHead(403).end();
      return;
    }
    if (/^\/(api|identity-api|oauth2|login|notifications|push)(\/|$)/.test(pathname)) {
      if (req.headers.origin && req.headers.origin !== trustedOrigin) {
        res.writeHead(403).end();
        return;
      }
      const agent = requestAgent(
        target,
        await proxyFor(target.origin + pathname + parsed.search),
      );
      if (res.destroyed) return;
      const upstream = (
        target.protocol === "https:" ? httpsRequest : httpRequest
      )(
        new URL(target.origin + pathname + parsed.search),
        {
          method: req.method,
          agent,
          headers: { ...req.headers, host: target.host, origin: target.origin },
        },
        (response) => {
          res.writeHead(response.statusCode || 502, response.headers);
          response.pipe(res);
        },
      );
      upstream.on("error", () => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
      // Closing a renderer SSE request must close its upstream connection.
      res.on("close", () => upstream.destroy());
      req.pipe(upstream);
      return;
    }
    if (devURL) {
      const upstream = httpRequest(
        new URL(pathname + parsed.search, devURL),
        { method: req.method, headers: { ...req.headers, host: devURL.host } },
        (response) => {
          res.writeHead(response.statusCode || 502, response.headers);
          response.pipe(res);
        },
      );
      upstream.on("error", () => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
      res.on("close", () => upstream.destroy());
      req.pipe(upstream);
      return;
    }
    const file = resolve(
      webRoot,
      "." + (pathname === "/" ? "/index.html" : pathname),
    );
    if (!file.startsWith(webRoot + "/") || !existsSync(file)) {
      res.writeHead(404).end();
      return;
    }
    try {
      const body = readFileSync(file);
      res
        .writeHead(200, {
          "Content-Type":
            mime[file.split(".").at(-1) || ""] || "application/octet-stream",
          "Cache-Control": "no-cache",
          "Content-Security-Policy":
            "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'",
        })
        .end(body);
    } catch {
      res.writeHead(404).end();
    }
  });
  server.on("connection", (socket) => {
    relaySockets.add(socket);
    socket.once("close", () => relaySockets.delete(socket));
  });
  // Keep the renderer's WebSocket origin local, just like its API origin.
  // Only the two authenticated device-session paths may be upgraded.
  server.on("upgrade", async (req, socket, head) => {
    const parsed = new URL(req.url || "/", "http://127.0.0.1");
    const devUpgrade =
      !!devURL && req.headers["sec-websocket-protocol"] === "vite-hmr";
    const target = devUpgrade ? devURL! : new URL(gateway());
    if (
      !trustedOrigin ||
      req.headers.host !== new URL(trustedOrigin).host ||
      req.headers.origin !== trustedOrigin ||
      (!devUpgrade &&
        !/^\/ws\/(terminal|desktop)\/[A-Za-z0-9_-]{1,64}$/.test(
          parsed.pathname,
        ))
    ) {
      socket.end("HTTP/1.1 403 Forbidden\r\n\r\n");
      return;
    }
    const agent = requestAgent(
      target,
      await proxyFor(target.origin + parsed.pathname + parsed.search),
    );
    if (socket.destroyed) return;
    const upstream = (
      target.protocol === "https:" ? httpsRequest : httpRequest
    )(new URL(target.origin + parsed.pathname + parsed.search), {
      headers: { ...req.headers, host: target.host, origin: target.origin },
      method: "GET",
      agent,
    });
    socket.on("error", () => upstream.destroy());
    socket.on("close", () => upstream.destroy());
    upstream.on("upgrade", (response, upstreamSocket, upstreamHead) => {
      const pairs = response.rawHeaders;
      let header = "HTTP/1.1 101 Switching Protocols\r\n";
      for (let i = 0; i < pairs.length; i += 2)
        header += pairs[i] + ": " + pairs[i + 1] + "\r\n";
      socket.write(header + "\r\n");
      if (upstreamHead.length) socket.write(upstreamHead);
      if (head.length) upstreamSocket.write(head);
      socket.on("error", () => upstreamSocket.destroy());
      upstreamSocket.on("error", () => socket.destroy());
      socket.on("close", () => upstreamSocket.destroy());
      upstreamSocket.on("close", () => socket.destroy());
      socket.pipe(upstreamSocket).pipe(socket);
    });
    upstream.on("response", (response) => {
      socket.end(
        "HTTP/1.1 " + response.statusCode + " Upgrade Rejected\r\n\r\n",
      );
      response.resume();
    });
    upstream.on("error", () => socket.destroy());
    upstream.end();
  });
  await new Promise<void>((done, reject) => {
    server!.once("error", reject);
    server!.listen(0, "127.0.0.1", done);
  });
  const address = server.address();
  if (!address || typeof address === "string")
    throw Error("Local server unavailable");
  return "http://127.0.0.1:" + address.port + "/";
}
async function createWindow() {
  const url = await pageURL();
  trustedOrigin = new URL(url).origin;
  const workArea = screen.getPrimaryDisplay().workAreaSize;
  const chrome = getWindowChrome(process.platform);
  const theme = systemTitleBarTheme();
  rendererThemePreference = undefined;
  rendererTitleBarTheme = undefined;
  window = new BrowserWindow({
    icon: currentIconPath(),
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
      additionalArguments: ["--skiff-window-chrome=" + JSON.stringify(chrome), "--skiff-app-version=" + app.getVersion()],
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  window.webContents.setWindowOpenHandler(({ url }) => {
    const u = new URL(url);
    if (["https:", "http:"].includes(u.protocol)) void shell.openExternal(url);
    return { action: "deny" };
  });
  window.webContents.on("will-navigate", (event, url) => {
    if (new URL(url).origin !== trustedOrigin) event.preventDefault();
  });
  const created = window;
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
  created.once("closed", () => {
    if (window === created) window = null;
  });
  await created.loadURL(url);
}
let windowCreation: Promise<void> | undefined;
function showWindow() {
  if (quitting || !settings || !connection) return;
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
function localizeMenu(menu: Menu, locale: string) {
  for (const item of menu.items) {
    item.label = nativeMenuLabel(locale, item.role, item.label);
    if (item.submenu) localizeMenu(item.submenu, locale);
  }
  return menu;
}
function refreshTrayMenu() {
  if (!tray || tray.isDestroyed() || !powerSave) return;
  const locale = systemLocale();
  const labels = trayLabels(locale);
  tray.setContextMenu(
    Menu.buildFromTemplate(trayMenuTemplate(locale,
      preventSleepMenuItem(powerSave, locale, (error) => {
        refreshTrayMenu();
        dialog.showErrorBox(labels.powerError, String(error));
      }),
      showWindow,
      () => {
        pendingUpdateCheck = true;
        showWindow();
        sendUpdateEvent("skiff:update-requested");
      },
      () => app.quit(),
    )),
  );
}
const profile = desktopProfile(
  app.getPath("appData"),
  app.commandLine.getSwitchValue("user-data-dir"),
);
mkdirSync(profile.path, { recursive: true, mode: 0o700 });
app.setPath("userData", profile.path);
let signing: unknown;
if (process.platform === "darwin" && app.isPackaged) {
  try { signing = JSON.parse(readFileSync(join(process.resourcesPath, "skiff-signing.json"), "utf8")); }
  catch { /* Other local builds without signing metadata use temporary sessions. */ }
}
const storagePolicy = credentialStorage(profile, process.platform, app.isPackaged, signing);
const sessionData = storagePolicy.sessionData ||
  mkdtempSync(join(tmpdir(), "skiff-desktop-session-"));
mkdirSync(sessionData, { recursive: true, mode: 0o700 });
app.setPath("sessionData", sessionData);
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
      if (process.platform === "darwin") {
        // Electron's default menu was created with the pre-ready storage name.
        const menu = Menu.buildFromTemplate([
          { role: "appMenu", label: name },
          { role: "fileMenu" },
          { role: "editMenu" },
          { role: "viewMenu" },
          { role: "windowMenu" },
        ]);
        Menu.setApplicationMenu(localizeMenu(menu, locale));
      } else {
        const menu = Menu.getApplicationMenu();
        if (menu) Menu.setApplicationMenu(localizeMenu(menu, locale));
      }
      appIcon = new AppIconManager(theme => {
        const iconPath = appIconPath(iconAssets, theme);
        const icon = nativeImage.createFromPath(iconPath);
        if (icon.isEmpty()) throw Error("App icon resource is missing");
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
      settings = readSettings();
      connection = loadServerSettings(app.isPackaged);
      let build = 0;
      try { build = updateBuild(JSON.parse(readFileSync(join(app.getAppPath(), "package.json"), "utf8")).build_number); } catch { /* contract defaults to build 0 */ }
      updater = new DesktopUpdater({
        origin: gateway, version: app.getVersion(), build,
        platform: updatePlatform(process.platform),
        arch: process.arch,
        tempRoot: app.getPath("temp"),
        agent: async url => requestAgent(url, await proxyFor(url.href)),
        progress: progress => sendUpdateEvent("skiff:update-progress", progress),
        openPath: path => shell.openPath(path),
        openExternal: url => shell.openExternal(url),
      });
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
        if(value&&runnerConfig){runnerConfig.token=value.token;if(runner?.stdin?.writable)runner.stdin.write(JSON.stringify({token:value.token})+"\n");}
        if(!value&&runnerConfig)void withRunnerLock(()=>stopRunner()).catch(()=>{});
        if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:auth-session-changed",value);
      }, (value:DesktopAuthState)=>{
        if(window&&!window.isDestroyed()&&new URL(window.webContents.getURL()||"about:blank").origin===trustedOrigin)window.webContents.send("skiff:auth-state-changed",value);
      });
      powerMonitor.on("resume",recoverAuthOnWake);
      powerMonitor.on("unlock-screen",recoverAuthOnWake);
      installIpc();
      await ensureWindow();
      tray = new Tray(createTrayIcon(appIcon.getTheme()));
      tray.setToolTip(name);
      refreshTrayMenu();
      tray.on("click", showWindow);
    })
    .catch((error) => {
      dialog.showErrorBox(/^zh(?:[-_]|$)/i.test(systemLocale()) ? "派派协作启动失败" : "Could not start PaiCo", String(error));
      app.quit();
    });
app.on("activate", showWindow);
app.on("second-instance", showWindow);
app.on("before-quit", (event) => {
  if (quitReady) return;
  event.preventDefault();
  if (quitting) return;
  quitting = true;
  void withRunnerLock(async () => {
    if (runner) await stopRunner();
    else runnerConfig = undefined;
  })
    .then(async () => {
      await updater?.dispose();
      powerSave?.dispose();
      if(authStore){
        powerMonitor.removeListener("resume",recoverAuthOnWake);
        powerMonitor.removeListener("unlock-screen",recoverAuthOnWake);
      }
      authStore?.dispose();
      authWindow?.close();
      for (const channel of ipcChannels) ipcMain.removeHandler(channel);
      for (const socket of relaySockets) socket.destroy();
      server?.close();
      tray?.destroy();
      quitReady = true;
      app.quit();
    })
    .catch((error) => {
      quitting = false;
      const zh = /^zh(?:[-_]|$)/i.test(systemLocale());
      dialog.showErrorBox(zh ? "无法退出派派协作" : "Could not quit PaiCo", (zh ? "本机设备未停止：" : "Local device did not stop: ") + String(error));
    });
});
app.on("window-all-closed", () => {
  /* tray keeps node-runner alive */
});
