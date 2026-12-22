import { CloudCallback } from "./cloud-callback";
import { AppUpdater } from "./app-updater";
import { updateHealthy } from "./app-install";
import { NodeUpdate } from "./node-update";
import type { UpdateState } from "../../web/src/update-state";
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
import { checkChatPath, maxChatFileSelection, revealChatPath, selectChatPaths } from "./chat-files";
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
import { setTimeout as delay } from "node:timers/promises";
import { localOSVersion } from "./os-version";
import { createInterface } from "node:readline";
import { claimSetupHint, patchDesktopSettings, receiveDirectory, revealableFile } from "./desktop-settings";
import { randomUUID } from "node:crypto";
import { createPageServer } from "./page-server";
import { terminateChild } from "./runner-lifecycle";
import { SkillCacheControl } from "./skill-cache";
import { FolderPermissions } from "./folder-permissions";
import {
  removeRetiredDefaultAgentFiles,
  runnerEnvironment,
} from "./managed-agent";
import { clearUserAvatarCache, readAvatarCache, readUserAvatarCache, writeAvatarCache, writeUserAvatarCache } from "./avatar-cache";
import { AppIconManager, appIconPath, trayIconPath } from "./app-icon";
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
function runnerProxy(proxy?:string,directHosts:string[]=[]){
  if (proxy || connection.proxyMode !== "system") return proxyEnvironment(proxy,directHosts);
  const env=process.env;
  const fallback=env.HTTPS_PROXY||env.https_proxy||env.ALL_PROXY||env.all_proxy||env.HTTP_PROXY||env.http_proxy;
  return proxyEnvironment(fallback,[...directHosts,...(env.NO_PROXY||env.no_proxy||"").split(",").filter(Boolean)]);
}
async function applyProxy() {
  await desktopSession().setProxy({ mode: "system" });
  // Reapply the latest configuration before resolving or opening connections.
  await desktopSession().forceReloadProxyConfig();
}
let window: BrowserWindow | null = null,
  tray: Tray | null = null,
  runner: ChildProcess | null = null,
  quitting = false;
let trustedOrigin = "";
function chatFileDevice() {
  const node_id = settings?.node_id;
  const device_name = [...hostname().replace(/\p{Cc}/gu, "")].slice(0, 128).join("") || "Desktop";
  const local = typeof node_id === "string" && /^[A-Za-z0-9_-]{1,64}$/.test(node_id) && node_id !== "cloud" && !node_id.startsWith("browser-");
  return { node_id: local ? node_id : undefined, device_name };
}

async function pickChatFiles(parent: BrowserWindow) {
  const active = runner;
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
  if (active !== runner) throw Error("Login changed");
  return recordSelection(selectChatPaths(choice.canceled ? [] : choice.filePaths.slice(0, maxChatFileSelection + 1), chatFileDevice(), true));
}

const systemTitleBarTheme = (): TitleBarTheme => nativeTheme.shouldUseDarkColors ? "dark" : "light";
let rendererThemePreference: "system" | TitleBarTheme | undefined;
let rendererTitleBarTheme: TitleBarTheme | undefined;
const agentKinds = ["codex", "claude", "agy", "zcode", "gemini", "copilot", "cursor", "kimi"] as const;
type AgentKind = typeof agentKinds[number];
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
const nodeUpdate = new NodeUpdate(line => runner?.stdin?.write(line), () => !!runner);
const skillCache = new SkillCacheControl();
const folderReplies = new Map<string, (paths?: string[]) => void>();

function folderRunner(user: unknown) {
  if (!runner?.stdin?.writable || !runnerConfig || runnerConfig.user_id !== user ||
      authStore.publicSession()?.token !== runnerConfig.token) throw Error("Local device unavailable");
  return runner;
}

function folderRequest(child: ChildProcess, action: "list"|"add"|"remove"|"select"|"check", paths: string[] = []) {
  return new Promise<string[]>((resolve, reject) => {
    const id = randomUUID().replaceAll("-", "");
    const fail = () => finish();
    const timer = setTimeout(fail, 5000);
    function finish(result?: string[]) {
      clearTimeout(timer);
      child.off("exit", fail);
      folderReplies.delete(id);
      if (result && runner === child && runnerConfig && authStore.publicSession()?.token === runnerConfig.token) resolve(result);
      else reject(Error("Working folder access unavailable"));
    }
    child.once("exit", fail);
    folderReplies.set(id, finish);
    child.stdin!.write(JSON.stringify({folders:{id,action,paths}})+"\n", err => { if(err) fail(); });
  });
}

async function recordSelection<T extends {local_files: {is_directory:boolean;path:string}[]}>(result:T) {
  const files = result.local_files.filter(f => !f.is_directory).map(f => f.path);
  if (runner && files.length) await folderRequest(folderRunner(runnerConfig?.user_id), "select", files);
  return result;
}
const folderPermissions = new FolderPermissions({ openExternal: url => shell.openExternal(url) });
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
      env:{...runnerEnvironment(process.env),...(localOnly?proxyEnvironment():runnerProxy(proxy)),SKIFF_DESKTOP_DATA:app.getPath("userData")},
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
  let probes: AgentProbe[] | undefined;
  try {
    probes = await probeLocalAgents({localOnly:true});
  } catch {
    // A cold-start CLI scan must not prevent the node from connecting. The
    // runner will resolve the configured engines and report their availability.
  }
  for (const a of settings.agents.filter((a) => a.enabled && agentKinds.includes(a.kind))) {
    if (["codex","claude","gemini","agy"].includes(a.kind)) continue;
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
      client_version: desktopBuild.version,
      build_number: desktopBuild.build_number,
      self_update: app.isPackaged && (process.platform === "win32" || process.platform === "darwin" && !storagePolicy.useMockKeychain),
      state_dir: stateDir,
      engines: selected,
    }),
    { mode: 0o600 },
  );
  const activeConfig = runnerConfig;
  const gatewayProxy = await proxyFor(activeConfig.server).catch(()=>undefined);
  // The server may authorize a previously disabled (or newly installed)
  // external Agent after startup. Keep its local provider environment ready
  // even before the first CLI is enabled.
  const proxy = gatewayProxy || await providerProxy();
  const directHosts =
    !gatewayProxy && proxy ? [new URL(activeConfig.server).hostname] : [];
  if (quitting || runnerConfig !== activeConfig || runner) return status();
  runner = spawn(runnerBinary(), ["-config", configPath], {
    env: {
      ...runnerEnvironment(process.env),
      ...runnerProxy(proxy, directHosts),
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
  nodeUpdate.disconnect();
  child.once("exit", () => { if (runner === child) nodeUpdate.disconnect(); });
  child.stdin?.on("error",()=>{});
  runnerMessage = probes
    ? "node-runner 已启动；连接状态以云端注册表为准。"
    : "启动时扫描本机 Agent 超时或失败，已先启动本机设备并将在后台继续探测。";
  child.stderr?.resume();
  if(child.stdout)createInterface({input:child.stdout}).on("line",line=>{
    if (line.startsWith("SKIFF_UPDATE ")) {
      if (runner === child && nodeUpdate.receive(line)) updateHealthy(true);
      return;
    }
    if (line.startsWith("SKIFF_FOLDERS ")) {
      if (child === runner) try {
        const {id,ok,paths} = JSON.parse(line.slice("SKIFF_FOLDERS ".length));
        folderReplies.get(id)?.(ok && Array.isArray(paths) ? paths : undefined);
      } catch { /* invalid reply times out */ }
      return;
    }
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
const cloudCallback = new CloudCallback();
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
  handle("skiff:cloud-callback", (url: string, expires: number) => cloudCallback.wait(url, expires), false, true);
  handle("skiff:close-cloud-callback", () => cloudCallback.close(), false, true);
  handle("skiff:open-cloud-authorization", async (raw: unknown) => {
    try {
      if (typeof raw !== "string") return false;
      const url = new URL(raw);
      if (url.protocol !== "https:" || !url.hostname || url.username || url.password) return false;
      await shell.openExternal(url.href);
      return true;
    } catch {
      return false;
    }
  }, false, true);
  const avatarCacheRoot = join(app.getPath("userData"), "bot-avatars");
  const userAvatarCacheRoot = join(app.getPath("userData"), "user-avatars");
  handle("skiff:set-titlebar-theme", (theme: unknown) => {
    if (theme !== "light" && theme !== "dark") throw Error("Invalid title bar theme");
    rendererTitleBarTheme = theme;
    applyWindowChromeTheme(window, process.platform, theme);
  });
  handle("skiff:claim-setup-hint", (user:unknown) =>
    claimSetupHint(desktopSettingsPath(), gateway(), settings.node_id, user), false, true);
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
  handle("skiff:inspect-local-paths", (paths: unknown) => recordSelection(selectChatPaths(paths, chatFileDevice(), false)), false, true);
  handle("skiff:reveal-local-file", async (path: unknown, nodeId: unknown) => {
    const local = chatFileDevice().node_id;
    if (!local || local !== nodeId) throw Error("Not on this device");
    const selected = checkChatPath(path);
    await folderRequest(folderRunner(runnerConfig?.user_id), "check", [selected]);
    if (revealChatPath(selected, nodeId, local) !== selected) throw Error("Local file changed");
    shell.showItemInFolder(selected);
  }, false, true);
  handle("skiff:auth-session",()=>authStore.restore());
  handle("skiff:auth-state",()=>authStore.authState());
  handle("skiff:auth-retry-restore",()=>authStore.retryRestore());
  handle("skiff:auth-store",async(value:Session)=>{
    if (runnerConfig && authStore.publicSession()?.loginId !== value.loginId) await stopRunner();
    return authStore.store(value);
  },true,true);
  handle("skiff:auth-refresh",(token?:string)=>authStore.refresh(token));
  handle("skiff:auth-account-token",(rejectedToken?:string)=>authStore.accountToken(rejectedToken));
  handle("skiff:auth-clear",async()=>{
    const value=authStore.publicSession();authStore.clear();clearUserAvatarCache(userAvatarCacheRoot);await stopRunner();
    const sso=session.fromPartition(storagePolicy.ssoPartition);
    try{await sso.fetch(gateway()+"/api/logout",{method:"POST",credentials:"include",headers:{Origin:gateway(),"Content-Type":"application/json",...(value?{Authorization:"Bearer "+value.token}:{})},body:"{}"});}catch{/* Clearing the local credential is unconditional. */}
    await sso.clearStorageData({origin:gateway()});
  },true);
  handle("skiff:working-folders-list", (user: unknown) => folderRequest(folderRunner(user),"list"), false, true);
  handle("skiff:working-folders-add", async (user: unknown) => {
    const child = folderRunner(user);
    const pick = await dialog.showOpenDialog(window!, {properties:["openDirectory","multiSelections"]});
    if (child !== folderRunner(user)) throw Error("Login changed");
    return pick.canceled ? folderRequest(child,"list") : folderRequest(child,"add",pick.filePaths);
  }, false, true);
  handle("skiff:working-folders-remove", async (user: unknown, path: unknown) => {
    const child = folderRunner(user);
    if (typeof path !== "string" || !(await folderRequest(child,"list")).includes(path)) throw Error("Unknown folder");
    const zh = /^zh(?:[-_]|$)/i.test(systemLocale());
    const choice = await dialog.showMessageBox(window!, {
      message: zh ? "移除工作文件夹授权？" : "Remove folder access?",
      detail: path + "\n" + (zh ? "此文件夹中的任务将停止，文件不会被删除。" : "Tasks in this folder will stop. Files will not be deleted."),
      buttons: zh ? ["取消","移除"] : ["Cancel","Remove"], cancelId:0, defaultId:0,
    });
    if (child !== folderRunner(user)) throw Error("Login changed");
    return choice.response === 1 ? folderRequest(child,"remove",[path]) : folderRequest(child,"list");
  }, false, true);
  handle("skiff:folder-permissions-list", () => folderPermissions.list());
  handle("skiff:folder-permission-check", (id: unknown) => folderPermissions.check(id));
  handle("skiff:folder-permissions-authorize-all", () => { throw Error("Check one location at a time"); });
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
        config.agents.length > agentKinds.length ||
        config.agents.some(
          (a) =>
            !agentKinds.includes(a.kind) ||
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
  let locked=false, suspended=false;
  const viewChanged=()=>{if(window&&!window.isDestroyed())window.webContents.send("skiff:view-change");};
  powerMonitor.on("lock-screen",()=>{locked=true;viewChanged();});
  powerMonitor.on("unlock-screen",()=>{locked=false;viewChanged();});
  powerMonitor.on("suspend",()=>{suspended=true;viewChanged();});
  powerMonitor.on("resume",()=>{suspended=false;viewChanged();});
  handle("skiff:view-idle",()=>!locked&&!suspended&&window&&!window.isDestroyed()&&window.isVisible()&&window.isFocused()&&!window.isMinimized()
    ?powerMonitor.getSystemIdleTime()*1000:60000);
  if (process.platform === "darwin" || process.platform === "win32") {
    const publish = (state: UpdateState, open = false) => {
      if (state.required) authWindow?.close();
      if (window && !window.isDestroyed() && new URL(window.webContents.getURL() || "about:blank").origin === trustedOrigin)
        window.webContents.send("skiff:update-state", state, open);
    };
    let activeUpdateNotice: Notification | undefined;
    app.once("quit", () => {
      activeUpdateNotice?.close();
      activeUpdateNotice = undefined;
    });
    const updater = nodeUpdate.updater = new AppUpdater({
      drain: () => nodeUpdate.drain(),
      gateway: () => gateway().replace(/\/+$/, ""), settings: desktopSettingsPath(),
      platform: process.platform === "darwin" ? "macos" : "windows",
      arch: process.arch, current: desktopBuild,
      target: { packaged: app.isPackaged, exe: process.execPath, userData: app.getPath("userData"), bundleId: loadBuildConfig(app.isPackaged).apple_bundle_id },
      request: (url, options) => desktopSession().fetch(url, options),
      publish: state => { nodeUpdate.publish(state); publish(state); },
      notify: (release, beta) => {
        if (!Notification.isSupported()) return false;
        const zh = /^zh(?:[-_]|$)/i.test(systemLocale());
        const title = (zh ? "发现新版本 " + release.label : "Version " + release.label + " available")
          + (beta ? zh ? " · 测试版" : " · Beta" : "");
        activeUpdateNotice?.close();
        const note = new Notification({ title, body: release.notes || localizedAppName(systemLocale()) });
        activeUpdateNotice = note;
        const clear = () => { if (activeUpdateNotice === note) activeUpdateNotice = undefined; };
        note.once("close", clear);
        note.once("failed", clear);
        note.once("click", () => {
          clear();
          showWindow();
          publish(updater.state, true);
        });
        note.show();
        return true;
      },
      quit: () => app.quit(),
    });
    for (const client of [desktopSession(), session.fromPartition(storagePolicy.ssoPartition)]) {
      client.webRequest.onResponseStarted(({ statusCode, url }) => {
        if (statusCode !== 426) return;
        const origin = new URL(url).origin;
        if (origin === gateway() || origin === trustedOrigin) updater.requireUpdate();
      });
    }
    void updater.check();
    setInterval(() => { if (!quitting) void updater.check(); }, 4 * 60 * 60_000).unref();
    handle("skiff:update-state", () => updater.state, false, true);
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
      additionalArguments: ["--skiff-window-chrome=" + JSON.stringify(chrome), "--skiff-app-version=" + desktopBuild.version, "--skiff-app-build=" + desktopBuild.build_number],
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
  const closeCallback = () => cloudCallback.close();
  created.webContents.on("did-start-navigation", details => {
    if (details.isMainFrame && !details.isSameDocument) closeCallback();
  });
  created.webContents.on("render-process-gone", closeCallback);
  created.on("close", closeCallback);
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
      updateHealthy(false);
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
      dialog.showErrorBox(zh ? "无法退出派派协作" : "Could not quit PaiCo", (zh ? "本机设备未停止：" : "Local device did not stop: ") + String(error));
    });
});
app.on("window-all-closed", () => {
  /* tray keeps node-runner alive */
});
