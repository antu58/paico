// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import fixture718 from "../../../tests/fixtures/canvas/v1.json";
import type { CanvasClient } from "./api/canvasHost";
import { CanvasState } from "./api/canvasState";
import { AllSessions } from "./components/SessionList";
import { Server } from "lucide-react";
import { HostActionRow } from "./components/HostExtensions";
import * as hostRegistry from "./api/hostMode";
import onboarding from "../../../packages/protocol/testdata/host-v1/http.json";
import {fixtureHosts} from "./hostFixture";
import { api, nodeApi } from "./api";
import { createPreviewApi, previewStage2 } from "./api/preview";
import { previewWorkerActivity, previewSeed } from "./api/seed";
import { memberDisplayName } from "./api/memberNames";
import { emptySession } from "./api/sessions";
import type { Session, UserNotification, NotificationToast, Workspace, SkiffApi } from "./api/models";
import type { WorkspaceEvent } from "./api/notifications";
import type { DesktopBridge, DesktopAuthState } from "./desktop";
import { readFileSync } from "node:fs";
import { Blob as NodeBlob } from "node:buffer";
import { createHash, webcrypto } from "node:crypto";
import { URL as NodeURL } from "node:url";
import { createRemoteApi, RemoteRequestError } from "./api/remote";
import { clearAuth, initializeDesktopAuth } from "./api/auth";
import { MemberSkillsDialog } from "./components/MemberSkillsDialog";

const bridge = vi.hoisted(() => ({ desktop: undefined as DesktopBridge | undefined, apiOverride: undefined as SkiffApi | undefined }));
// The SSO fixture reloads auth modules. Deferred panels still belong to the mounted shell.
vi.mock("./components/Toast", original => original());
vi.mock("./components/overlays", original => original());
vi.mock("./api/clientErrors", original => original());
vi.mock("./desktop", () => ({ get desktop() { return bridge.desktop; } }));

const storage = vi.hoisted(() => {
  const mem = new Map<string, string>();
  return {
    getItem: (key: string) => mem.get(key) ?? null,
    setItem: (key: string, value: string) => { mem.set(key, value); },
    removeItem: (key: string) => { mem.delete(key); },
    clear: () => mem.clear(),
  };
});
vi.mock("./api", async () => {
  const { createPreviewApi } = await import("./api/preview");
  const preview = createPreviewApi(storage);
  return {
    get api() { return bridge.apiOverride ?? preview; },
    nodeApi: { send:vi.fn(), subscribe: () => () => {}, clear: () => {}, resyncActive: async () => {}, activeFor: () => [], rememberReceived: () => {} },
  };
});

let host: HTMLDivElement, root: Root;
const stylesPath = new NodeURL("./styles.css", import.meta.url);
const hour = 60 * 60 * 1000;
function storedSessions(): Session[] {
  return JSON.parse(localStorage.getItem("skiff.preview.v2")!).sessions;
}
function seed() {
  const state = previewSeed();
  const session = (id: string, bot: string, age: number, patch: Partial<Session> = {}) => ({
    ...emptySession(id, bot, id), last_message_at: new Date(Date.now() - age).toISOString(), ...patch,
  });
  state.sessions = [
    session("Secretary chat", "bot-secretary", hour,{is_main:true}),
    session("Dev main", "bot-orange", 80*hour,{is_main:true}),
    session("Research main", "bot-research", 80*hour,{is_main:true}),
    session("Lead main", "bot-server", 80*hour,{is_main:true}),
    session("Dev recent", "bot-orange", hour),
    session("Dev previous", "bot-orange", 2 * hour),
    session("Dev older", "bot-orange", 72 * hour),
    session("Dev unread", "bot-orange", 48 * hour, {unread_count: 1}),
    session("Dev needs you", "bot-orange", 48 * hour, {needs_you: true}),
    session("Dev running", "bot-orange", 49 * hour, {status: "running"}),
    session("Research history", "bot-research", 72 * hour),
  ];
  localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
}
let systemLight = false;
let themeListeners: Set<() => void>;
async function render(width = 1440) {
  vi.stubGlobal("innerWidth", width);
  vi.stubGlobal("matchMedia", vi.fn((query: string) => query.includes("prefers-color-scheme") ? {
    get matches() { return query.includes("prefers-color-scheme: dark") ? !systemLight : systemLight; }, media: query, addEventListener: (_: string, listener: () => void) => themeListeners.add(listener), removeEventListener: (_: string, listener: () => void) => themeListeners.delete(listener),
  } : ({
    matches: width <= Number(query.match(/max-width: (\d+)px/)?.[1]),
    media: query, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  })));
  if (api.mode==="preview") {
    Object.assign(api,{hosts:fixtureHosts(JSON.parse(storage.getItem("skiff.preview.v2")??"null")??previewSeed())});
  }
  await act(async () => root.render(<App />));
  await settlePanels();
}
function member(name: string) {
  const row = [...document.querySelectorAll<HTMLElement>(".sidebar-pai-main")].find(b => b.querySelector("strong")?.textContent === name)!;
  expect(row).toBeTruthy();
  return row;
}
function ownList(name: string) { return member(name).closest(".sidebar-pai")!.querySelector(".session-list"); }
function compose(name:string) { return member(name).parentElement!.querySelector<HTMLButtonElement>(".sidebar-compose")!; }
function confirmResend() { return click(document.querySelector<HTMLButtonElement>(".resend-dialog .primary")!); }
const settlePanels = () => act(async () => { await vi.dynamicImportSettled(); });
async function click(element: HTMLElement) {
  await act(async () => element.click());
  await settlePanels();
}
async function typeText(element: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const prototype = element instanceof HTMLInputElement ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(prototype, "value")!.set!.call(element, value);
    element.dispatchEvent(new Event("input", {bubbles: true}));
  });
}
function topbarDetail(label: "展开" | "隐藏") {
  return host.querySelector<HTMLButtonElement>(`.topbar-actions button[aria-label="${label} 派派详情"]`)!;
}
function memberButton(name: string) {
  const row = member(name);
  expect(row.tagName).toBe("BUTTON");
  expect(row.getAttribute("aria-expanded")).toBeNull();
  expect(row.querySelector(".sidebar-chevron-slot, .sidebar-chevron, .sidebar-fold-count")).toBeNull();
  expect(row.getAttribute("aria-description")).toBe("主会话");
}
function heading() { return host.querySelector(".bot-workspace")?.getAttribute("aria-label"); }
const taskFilter = () => host.querySelector<HTMLSelectElement>(".task-filter-menu select")!;
const filterTasks = (value:string) => act(async()=>{
  taskFilter().value=value;
  taskFilter().dispatchEvent(new Event("change",{bubbles:true}));
});
function selected() { return host.querySelector(".bot-workspace")?.getAttribute("data-session-id"); }
function titleButton(label: string) { return document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!; }
async function openDetails(lang: "zh" | "en" = "zh") {
  await click(titleButton(lang === "zh" ? "展开派派详情" : "Expand Pai Details"));
  return document.querySelector<HTMLElement>(".bot-panel")!;
}
async function changeAvatar() {
  await click(titleButton("派派更多操作"));
  await click(document.querySelector<HTMLButtonElement>('.agent-menu [aria-label="更换头像"]')!);
}
async function openHistory() {
  await click(host.querySelector<HTMLButtonElement>(".chat-avatar-entry")!);
  const panel = document.querySelector<HTMLElement>(".chat-hub")!;
  const chats = panel.querySelector<HTMLButtonElement>('[role="tab"]');
  if (chats && chats.getAttribute("aria-selected") !== "true") await click(chats);
  return panel;
}
function closeHistory() { return click(document.querySelector<HTMLButtonElement>(".chat-hub header .icon-button")!); }
function closeDetails() { return click(document.querySelector<HTMLButtonElement>(".bot-panel .panel-close") ?? titleButton("收起派派详情")); }
function findSession(name: string, title: string) {
  return [...(ownList(name)?.querySelectorAll<HTMLButtonElement>(".session-row")||[])].find(b => b.title === title)!;
}
function openDrawer() { return click(host.querySelector<HTMLButtonElement>(".mobile-list-button")!); }

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.useFakeTimers();
  vi.stubGlobal("localStorage", storage);
  bridge.desktop = undefined;
  bridge.apiOverride = undefined;
  systemLight = false;
  themeListeners = new Set();
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  localStorage.clear();
  localStorage.setItem("skiff.language", "zh");
  HTMLElement.prototype.scrollTo = vi.fn();
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  seed();
});
afterEach(() => {
  act(() => root.unmount()); host.remove();
  if(bridge.apiOverride)clearAuth();
  bridge.apiOverride=undefined;
  localStorage.clear(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers();
});

it.each(["web", "electron"])("syncs visible devices on entry, events, reconnect and foreground without parallel snapshots on %s", async platform => {
  const hideListeners = new Set<() => void>();
  if (platform === "electron") {
    bridge.desktop = {
      isDesktop: true, hostname: "Local", runnerStatus: async () => ({running:false,configured:false}),
      onWindowHidden: (listener: () => void) => { hideListeners.add(listener); return () => hideListeners.delete(listener); },
    } as unknown as DesktopBridge;
  }
  const fixture = createPreviewApi(storage);
  bridge.apiOverride = fixture;
  const workspace = await fixture.load();
  let emit!: (event?: WorkspaceEvent) => void;
  fixture.subscribe = async (_user, _signal, change) => { emit = change; };
  let finish!: (value: Workspace) => void;
  const sync = vi.fn(async () => workspace)
    .mockImplementationOnce(() => new Promise<Workspace>(resolve => { finish = resolve; }));
  fixture.sync = sync;
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
  let hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  await render();
  await click(titleButton("设备"));
  await advance(150);
  expect(sync).toHaveBeenCalledOnce();
  expect(sync).toHaveBeenCalledWith(expect.objectContaining({domains:["nodes"]}));
  expect(host.querySelector(".context-sidebar .sidebar-head button:not(.mobile-close),.context-sidebar input:not([type=file])")).toBeNull();
  emit({type:"node.updated", event_id:"event", resource_type:"node", resource_id:"cloud",
    user_id:workspace.account!.user_id, payload:{}, occurred_at:new Date().toISOString()});
  emit({type:"cloud_storage.updated",event_id:"usage",resource_type:"workspace",resource_id:"cloud",
    user_id:workspace.account!.user_id,payload:{},occurred_at:new Date().toISOString()});
  await advance(25_000);
  expect(sync).toHaveBeenCalledOnce();
  await act(async () => finish(workspace));
  await advance(150);
  expect(sync).toHaveBeenCalledTimes(2);
  expect(sync).toHaveBeenLastCalledWith(expect.objectContaining({domains:["nodes"]}));
  await act(async () => emit());
  await advance(150);
  expect(sync).toHaveBeenCalledTimes(3);
  if (platform === "electron") {
    await act(async () => { hideListeners.forEach(listener => listener()); });
  } else {
    hidden = true;
    await act(async () => { document.dispatchEvent(new Event("visibilitychange")); });
  }
  await advance(50_000);
  expect(sync).toHaveBeenCalledTimes(3);
  hidden = false;
  await act(async () => { document.dispatchEvent(new Event("visibilitychange")); window.dispatchEvent(new Event("focus")); });
  await advance(100);
  expect(sync).toHaveBeenCalledTimes(4);
  await advance(25_150);
  expect(sync).toHaveBeenCalledTimes(4);
  await click(titleButton("任务"));
  await advance(50_000);
  expect(sync).toHaveBeenCalledTimes(4);
});

it("keeps a reconnect rollback when a late update receipt arrives",async()=>{
  const fixture=createPreviewApi(storage);
  bridge.apiOverride=fixture;
  const workspace=await fixture.load();
  const mac=workspace.nodes.find(n=>n.node_id==="node-mac")!;
  let emit!:(event?:WorkspaceEvent)=>void, accept!:()=>void;
  fixture.subscribe=async(_user,_signal,change)=>{emit=change;};
  fixture.sync=async()=>workspace;
  fixture.triggerNodeUpdate=node_id=>new Promise(resolve=>{accept=()=>resolve({node_id,status:"checking"});});
  const advance=()=>act(async()=>{await vi.advanceTimersByTimeAsync(150);});
  await render();
  await click(titleButton("设备"));
  await advance();
  await click([...host.querySelectorAll<HTMLButtonElement>(".list-row")].find(b=>b.textContent?.includes(mac.name))!);
  await click(titleButton("设备更多操作"));
  await click([...document.querySelectorAll<HTMLButtonElement>(".node-menu button")].find(b=>b.textContent==="客户端更新")!);
  await click(document.querySelector<HTMLButtonElement>("dialog .primary")!);
  fixture.sync=async()=>({...workspace,nodes:workspace.nodes.map(n=>n===mac?{...n,node_update:{...n.node_update!,result:"rolled_back"}}:n)});
  emit({type:"node.updated",event_id:"update",resource_type:"node",resource_id:mac.node_id,
    user_id:workspace.account!.user_id,payload:{},occurred_at:new Date().toISOString()});
  await advance();
  await act(async()=>accept());
  expect(document.querySelector("dialog")?.textContent).toContain("已恢复原版本");
  expect(document.querySelector("dialog")?.textContent).not.toContain("正在检查更新");
});

it("updates device status on worker events and keeps quick actions separate from selection", async () => {
  const fixture = createPreviewApi(storage);
  const workspace = await fixture.load();
  const run = {worker_id:"first",node_id:"node-mac",bot_id:"pai",title:"Private task",agent_id:"a",status:"running" as const,progress:0,detail:""};
  let workers: Workspace["workers"] = [];
  let emit!: (event?: WorkspaceEvent) => void;
  fixture.subscribe = async (_user, _signal, change) => { emit = change; };
  fixture.sync = async () => ({...workspace, workers});
  bridge.apiOverride = fixture;
  await render();
  await click(titleButton("设备"));
  const advance = () => act(async () => { await vi.advanceTimersByTimeAsync(250); });
  await advance();
  const row = (name:string) => [...host.querySelectorAll(".device-row")].find(el=>el.textContent?.includes(name))!;
  const mac = row("MacBook Pro"), linux = row("Linux Server");
  const change = async (next: Workspace["workers"]) => {
    workers = next;
    emit({type:"worker.updated", event_id:String(Date.now()), resource_type:"worker", resource_id:"first",
      user_id:workspace.account!.user_id, payload:{}, occurred_at:new Date().toISOString()});
    await advance();
  };
  expect(mac.textContent).toContain("在线");
  const second = {...run,worker_id:"second"};
  await change([run,second,{...run,worker_id:"third",node_id:"node-linux"}]);
  expect(mac.textContent).toContain("正在执行");
  expect(mac.textContent).not.toContain(run.title);
  expect(linux.textContent).toContain("离线");
  await change([{...run,status:"completed"},second]);
  expect(mac.textContent).toContain("正在执行");
  await change([{...second,status:"failed"}]);
  expect(mac.textContent).toContain("在线");
  const selected = host.querySelector(".device-row.selected");
  for (const target of [mac,linux]) {
    const button = target.querySelector<HTMLButtonElement>(".node-quick")!;
    await click(button);
    expect(host.querySelector(".device-row.selected")).toBe(selected);
    expect([...document.querySelectorAll(".node-menu button")].map(b=>b.textContent)).toEqual(
      target===mac?["发文件","打开 SSH","重命名","移除设备"]:["重命名","移除设备"]);
    await click(button);
  }
});

it("does not retry a rejected snapshot until a new event", async () => {
  const fixture = createPreviewApi(storage);
  fixture.sync = vi.fn().mockRejectedValue(new RemoteRequestError("Bad domain",400));
  bridge.apiOverride = fixture;
  await render();
  await click(titleButton("设备"));
  await act(async () => { await vi.advanceTimersByTimeAsync(30_000); });
  expect(fixture.sync).toHaveBeenCalledOnce();
});

it.each([390,1291])("shows one connection notice on the device page without a baseline at %i and restores the rows",async width=>{
  const network=vi.spyOn(navigator,"onLine","get").mockReturnValue(false);
  await render(width);
  act(()=>api.hosts!.reset());
  await click(width===390 ? [...host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")].find(b=>b.textContent==="设备")! : titleButton("设备"));
  expect(host.querySelectorAll(".device-notice")).toHaveLength(1);
  expect(host.textContent).toContain("网络已断开，正在重连");
  expect(host.querySelector(".offline-connection,.device-row .device-status,.device-secrets,.node-quick")).toBeNull();
  expect(host.textContent).not.toMatch(/正在重试|确认中|设备离线/);
  if(width===390)await click(host.querySelector(".device-node-card")!);
  expect(host.querySelectorAll(".device-notice")).toHaveLength(1);
  network.mockReturnValue(true);
  await act(async()=>window.dispatchEvent(new Event("online")));
  expect(host.textContent).not.toContain("网络已断开");
  if(width===390)await click(host.querySelector(".mobile-list-button")!);
  expect(host.querySelector(".device-row .device-status")).not.toBeNull();
});

it("keeps an empty device list quiet and recovers on the next automatic sync", async () => {
  const fixture = createPreviewApi(storage);
  const workspace = await fixture.load();
  fixture.load = async () => ({...workspace, nodes:[]});
  fixture.sync = vi.fn(async () => workspace).mockRejectedValueOnce(Error("offline"));
  bridge.apiOverride = fixture;
  await render();
  await click(titleButton("设备"));
  await act(async () => { await vi.advanceTimersByTimeAsync(200); });
  expect(host.querySelector(".river-empty,.device-sidebar button.host-action-row,[role=alert]")).toBeNull();
  await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
  await settlePanels();
  expect(fixture.sync).toHaveBeenCalledTimes(2);
  expect(host.querySelector(".device-node-card")).not.toBeNull();
});

describe("managed host", () => {
  beforeEach(()=>{ localStorage.clear();localStorage.setItem("skiff.language","en"); });
  it("shows managed device details without physical controls",async()=>{
    const fixture=createPreviewApi(storage,0);
    bridge.apiOverride=fixture;
    await render();await click(titleButton("Devices"));
    const detail=host.querySelector(".node-detail-main")!;
    expect(detail.querySelector(".node-more,.node-add-agent,.working-folders,.cloud-agent-edit,.cloud-storage,.managed-cli")).toBeNull();
    expect(detail.textContent).not.toMatch(/Chat model|MCP servers|Account|API key/i);
  });
  it("lists an offline cloud computer alone without inferring capacity or device actions",async()=>{
    const fixture=createPreviewApi(storage,0);
    const workspace=await fixture.load();
    const cloud=workspace.nodes.find(node=>node.type==="cloud")!;
    workspace.nodes=[{...cloud,online:false,tools:[]}];
    storage.setItem("skiff.preview.v2",JSON.stringify(workspace));
    fixture.load=async()=>workspace;
    bridge.apiOverride=fixture;
    await render();await click(titleButton("Devices"));
    expect(host.querySelectorAll(".device-row")).toHaveLength(1);
    expect(host.querySelector(".device-status")?.textContent).toBe("Offline");
    expect(host.querySelector(".cloud-computer,.cloud-storage")).toBeNull();
    expect(host.querySelector(".storage-used,.node-quick,.managed-cli,.device-tool")).toBeNull();
  });
  it("keeps the MCP rail available without a cloud node",async()=>{
    const fixture=createPreviewApi(storage);
    const workspace=await fixture.load();
    fixture.load=async()=>({...workspace,nodes:[]});
    bridge.apiOverride=fixture;
    const list=vi.spyOn(fixture.mcp,"list");
    await render();
    expect(list).not.toHaveBeenCalled();
    await click(titleButton("MCP servers"));
    expect(host.querySelector('.mcp-page [data-scene="crossing"]')?.textContent).toContain("No MCP servers yet");
    expect(host.querySelector('.mcp-sidebar [data-scene="drift"]')).not.toBeNull();
    expect(document.querySelector("dialog")).toBeNull();
    expect(titleButton("MCP servers").getAttribute("aria-current")).toBe("page");
    await click(titleButton("Skills"));
    expect(host.querySelector(".mcp-page")).toBeNull();
    await click(titleButton("MCP servers"));
    expect(list).toHaveBeenCalledTimes(2);
  });
  it.each([390, 1440])("saves a host model choice including required thinking without offering inheritance at %ipx",async width=>{
    const fixture=createPreviewApi(storage,0);
    bridge.apiOverride=fixture;
    const updates=vi.spyOn(fixture,"mutate");
    await render(width);
    if(width<768)await click(member("Ella"));
    const panel=await openDetails("en");
    expect(panel.classList.contains("phone-pai")).toBe(width === 390);
    expect(panel.querySelector(".cloud-choice")).toBeNull();
    await click(panel.querySelector<HTMLButtonElement>(".host-choice")!);
    const pick=async(index:number,value:string)=>act(async()=>{
      const field=document.querySelectorAll<HTMLSelectElement>("dialog select")[index];
      field.value=value;field.dispatchEvent(new Event("change",{bubbles:true}));
    });
    await pick(0,"codex");await pick(1,"model-a");
    const save=document.querySelector<HTMLButtonElement>("dialog .primary")!;
    expect(save.disabled).toBe(true);
    await pick(2,"high");
    expect(save.disabled).toBe(false);
    const choose=vi.fn();
    Object.assign(fixture,{hostCommands:{choose}});
    await click(save);
    expect(choose).toHaveBeenCalledWith(expect.any(String),1,"r1",{engine:"codex",model:"model-a",thinking:"high"},expect.any(AbortSignal));
    expect(updates.mock.calls.some(([action])=>action.type==="bot.profile")).toBe(false);
  });
});

describe("remote browser silent SSO", () => {
  const origin = "https://skiff.example.test";
  const options = "/oauth2/login-options?client_id=skiff-client&redirect_uri="+encodeURIComponent(origin+"/skiff/callback");
  const tokenKey = "skiff.auth.session";
  const signedOutKey = "skiff.auth.signed-out";
  let stopRefresh: (()=>void) | undefined;
  afterEach(() => {
    stopRefresh?.(); stopRefresh = undefined;
    sessionStorage.clear();
    vi.unstubAllEnvs();
  });

  async function fixture(gateway = origin) {
    vi.stubEnv("VITE_GATEWAY_URL", gateway);
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "skiff-client");
    vi.stubEnv("BASE_URL", "/skiff/");
    sessionStorage.clear();
    // jsdom has no SubtleCrypto; compute the actual digest without an
    // asynchronous native worker so React's act can settle the initial load.
    vi.stubGlobal("crypto", {
      getRandomValues: webcrypto.getRandomValues.bind(webcrypto),
      randomUUID: webcrypto.randomUUID.bind(webcrypto),
      subtle: { digest: async (_algorithm: string, data: Uint8Array) =>
        new Uint8Array(createHash("sha256").update(data).digest()).buffer },
    });
    const page = { href: gateway + "/skiff/", origin: gateway, assign: vi.fn() };
    vi.stubGlobal("location", page);
    vi.stubGlobal("history", { replaceState: vi.fn((_state: object, _title: string, path: string) => { page.href = gateway + path; }) });
    const fetcher = vi.fn(async (path: string, init: RequestInit) => {
      if (path === options) return Response.json({login_options:[{type:"self",provider_id:"self"}]});
      if (path === "/oauth2/token") return Response.json({access_token:"sso-access",refresh_token:"sso-refresh",expires_in:900});
      if (path === "/api/logout") return Response.json({});
      expect((init.headers as Record<string,string>).Authorization).toMatch(/^Bearer (sso-access|initial-access)$/);
      if (path === "/api/me") return Response.json({user_id:"user",subject:"fixture"});
      if (path === "/api/v1/workspace?message_limit=30") return Response.json({bots:[],tasks:[],skills:[],nodes:[],workers:[],connectors:[],sessions:[]});
      if (path === "/api/v1/bot-avatars") return Response.json([]);
      throw Error("Unexpected request " + path);
    });
    vi.stubGlobal("fetch", fetcher);
    // A full navigation replaces module-level auth state but retains the
    // browser's localStorage and sessionStorage (including PKCE context).
    const freshApi = async () => {
      stopRefresh?.();
      vi.resetModules();
      const { createRemoteApi } = await import("./api/remote");
      const { startAuthRefresh } = await import("./api/auth");
      bridge.apiOverride = createRemoteApi("");
      bridge.apiOverride.subscribe = vi.fn(async () => {});
      stopRefresh = startAuthRefresh();
    };
    const navigate = async (href: string) => {
      await act(async () => root.unmount());
      page.href = href;
      root = createRoot(host);
      await freshApi();
      await render();
    };
    const pending = () => JSON.parse(sessionStorage.getItem("skiff.auth.pending")!);
    const callback = (params: string) => navigate(gateway + "/skiff/callback?" + params);
    const expectLogin = () => {
      expect(host.querySelector(".login-screen")).not.toBeNull();
      expect(host.querySelector(".login-screen [role=alert]")).toBeNull();
      expect(host.querySelector(".login-screen .danger-text")).toBeNull();
      expect(host.querySelector(".loading-screen")).toBeNull();
    };
    await freshApi();
    return { page, fetcher, pending, callback, navigate, expectLogin };
  }

  it("mounts only after identity verification, before a slow snapshot, and keeps manual navigation",async()=>{
    const {fetcher,pending,callback}=await fixture();
    const normal=fetcher.getMockImplementation()!;
    let identity!:(r:Response)=>void,snapshot!:(r:Response)=>void;
    fetcher.mockImplementation((path,init)=>path==="/api/me"?new Promise(r=>{identity=r;}):
      path.startsWith("/api/v1/workspace?")?new Promise(r=>{snapshot=r;}):normal(path,init));
    await render();
    await callback("code=authorization&state="+pending().state);
    expect(host.querySelector(".app-shell")).toBeNull();
    await act(async()=>identity(Response.json({user_id:"user",subject:"fixture"})));
    const shell=host.querySelector(".app-shell");
    expect(shell).not.toBeNull();
    expect(host.querySelector(".river-empty")).toBeNull();
    await click(titleButton("设备"));
    expect(host.querySelector(".nodes-shell")).toBe(shell);
    await act(async()=>snapshot(Response.json({...onboarding.zero.body,show_onboarding_guide:true})));
    expect(host.querySelector(".nodes-shell")).toBe(shell);
    expect(document.querySelector("dialog")).toBeNull();
  });

  it("keeps the loading shell during silent navigation and opens the workspace when the callback succeeds", async () => {
    const {page,fetcher,pending,callback} = await fixture();
    await render();
    expect(page.assign).toHaveBeenCalledOnce();
    expect(new URL(page.assign.mock.calls[0][0]).searchParams.get("prompt")).toBe("none");
    expect(host.querySelector(".loading-screen")).not.toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(fetcher).not.toHaveBeenCalled();
    await callback("code=authorization&state=" + pending().state);
    expect(page.href).toBe(origin + "/skiff/");
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(fetcher).toHaveBeenCalledWith("/oauth2/token",expect.anything());
    expect(fetcher).toHaveBeenCalledWith("/api/v1/workspace?message_limit=30",expect.anything());
    expect(page.assign).toHaveBeenCalledOnce();
  });

  it.each(["login_required","interaction_required","consent_required"])("falls back to the email form without any error or repeated redirect on %s", async error => {
    const {page,fetcher,pending,callback,expectLogin} = await fixture();
    await render();
    expect(page.assign).toHaveBeenCalledOnce();
    const params = "error=" + error + "&state=" + pending().state;
    await callback(params);
    expectLogin();
    expect(page.href).toBe(origin + "/skiff/");
    expect(host.querySelector(".login-screen input[type=email]")).not.toBeNull();
    expect(fetcher.mock.calls.map(([path])=>path)).toEqual([options]);
    await callback(params);
    expectLogin();
    expect(page.href).toBe(origin + "/skiff/");
    expect(page.assign).toHaveBeenCalledOnce();
    expect(fetcher.mock.calls.map(([path])=>path)).toEqual([options,options]);
  });

  it("does not hide real callback errors or retry authorization before showing them", async () => {
    const {page,pending,callback} = await fixture();
    await render();
    await callback("error=access_denied&state=" + pending().state);
    expect(host.querySelector(".login-screen [role=alert]")).not.toBeNull();
    expect(page.href).toBe(origin + "/skiff/");
    expect(page.assign).toHaveBeenCalledOnce();
  });

  it("opens the login form instead of redirecting again when an interrupted authorization returns to the shell", async () => {
    const {page,navigate,expectLogin} = await fixture();
    await render();
    expect(page.assign).toHaveBeenCalledOnce();
    await navigate(origin + "/skiff/");
    expectLogin();
    expect(page.assign).toHaveBeenCalledOnce();
  });

  it("stays signed out after clicking logout, and a refreshed page can silently sign in again", async () => {
    const {page,fetcher,pending,callback,navigate,expectLogin} = await fixture();
    localStorage.setItem(tokenKey,JSON.stringify({token:"initial-access",email:"test@example.test",expiresAt:Date.now()+900_000}));
    await render();
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(page.assign).not.toHaveBeenCalled();
    await click(host.querySelector<HTMLButtonElement>(".account-button")!);
    await click(document.querySelector<HTMLButtonElement>(".account-options button")!);
    await click(document.querySelector<HTMLButtonElement>(".profile-signout")!);
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .primary")!);
    expectLogin();
    expect(fetcher).toHaveBeenCalledWith("/api/logout",expect.objectContaining({method:"POST",credentials:"include"}));
    expect(localStorage.getItem(tokenKey)).toBeNull();
    expect(page.assign).not.toHaveBeenCalled();
    localStorage.setItem(signedOutKey,"1");
    sessionStorage.setItem(signedOutKey,"1");
    // No gateway session yet: refreshing once is silent and settles the probe.
    await navigate(origin+"/skiff/");
    expect(page.assign).toHaveBeenCalledOnce();
    await callback("error=login_required&state=" + pending().state);
    expectLogin();
    expect(page.assign).toHaveBeenCalledOnce();
    // After signing in on another site, a fresh page can use the SSO cookie.
    await navigate(origin+"/skiff/");
    expect(page.assign).toHaveBeenCalledTimes(2);
    await callback("code=authorization&state=" + pending().state);
    expect(page.href).toBe(origin+"/skiff/");
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(localStorage.getItem(signedOutKey)).toBeNull();
    expect(sessionStorage.getItem(signedOutKey)).toBeNull();
    expect(page.assign).toHaveBeenCalledTimes(2);
  });

  it("does not navigate in legacy remote mode", async () => {
    const {page,expectLogin} = await fixture("http://127.0.0.1:28130");
    await render();
    expectLogin();
    expect(page.assign).not.toHaveBeenCalled();
  });

  it("does not navigate in remote desktop mode", async () => {
    const {page,expectLogin} = await fixture();
    const authorize = vi.fn();
    bridge.desktop = {isDesktop:true,authorize} as unknown as DesktopBridge;
    await render();
    expectLogin();
    expect(authorize).not.toHaveBeenCalled();
    expect(page.assign).not.toHaveBeenCalled();
  });

  it("does not probe SSO in local preview", async () => {
    const {page,fetcher} = await fixture();
    bridge.apiOverride = undefined;
    await render();
    expect(api.auth).toBeUndefined();
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(page.assign).not.toHaveBeenCalled();
    expect(fetcher).not.toHaveBeenCalled();
  });
});

describe("desktop cold boot",()=>{
  async function fixture(status:"restoring"|"authenticated"="restoring"){
    const account={token:"boot-token",loginId:"boot-login",email:"fixture@example.test",name:"Fixture",expiresAt:Date.now()+900000};
    const restored:DesktopAuthState={status:"authenticated",session:account,email:account.email,loginId:account.loginId};
    const restoring:DesktopAuthState={status:"restoring",session:null,email:account.email,loginId:account.loginId};
    let publish:(value:DesktopAuthState)=>void=()=>{};
    const runner={running:false,configured:true,node_id:"local-device",name:"Local"};
    const retryAuthRestore=vi.fn(async()=>restored);
    const clearAuthSession=vi.fn(async()=>publish({status:"signed_out",session:null}));
    const startRunner=vi.fn(async()=>{runner.running=true;return {...runner};});
    bridge.desktop={
      isDesktop:true,hostname:"Local",
      serverSettings:async()=>({baseUrl:"http://127.0.0.1:28130",clientId:"desktop",proxyMode:"system",proxyUrl:""}),
      authSession:async()=>status==="authenticated"?account:null,
      authState:async()=>status==="authenticated"?restored:restoring,
      claimSetupHint:vi.fn(async()=>true),
      retryAuthRestore,clearAuthSession,onAuthState:listener=>{publish=listener;return()=>{};},
      runnerStatus:async()=>runner,configureRunner:async()=>runner,startRunner,stopRunner:async()=>runner,
      authorize:async()=>{},readAvatarCache:async()=>null,writeAvatarCache:async()=>true,
    };
    bridge.apiOverride=createRemoteApi("");
    const subscribe=vi.fn(async()=>{});
    bridge.apiOverride.subscribe=subscribe;
    const fetcher=vi.fn(async(path:string)=>{
      if(path==="/api/me")return Response.json({user_id:"user",subject:"subject"});
      if(path==="/api/v1/workspace?message_limit=30")return Response.json({bots:[],tasks:[],skills:[],nodes:[{node_id:"local-device",name:"Local",device_type:"desktop",owned:true,online:false}],items:[],workers:[],connectors:[],sessions:[]});
      if(path==="/api/v1/nodes/register-device")return Response.json({});
      if(path==="/api/v1/nodes/local-device/agents"||path==="/api/v1/bot-avatars")return Response.json([]);
      throw Error("Unexpected request "+path);
    });
    vi.stubGlobal("fetch",fetcher);
    await initializeDesktopAuth();
    return {retryAuthRestore,clearAuthSession,startRunner,restored,runner,fetcher,subscribe,publish:(value:DesktopAuthState)=>publish(value)};
  }
  it.each(["online","focus","visibilitychange"])("protects setup during a cold offline start and reconnects after %s",async(trigger)=>{
    const {retryAuthRestore,fetcher,startRunner,subscribe}=await fixture();
    vi.spyOn(document,"hidden","get").mockReturnValue(false);
    await render();
    expect(host.querySelector('[data-auth-state="signed-in"][data-connection-state="offline"]')).not.toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(host.textContent).toContain("网络暂不可用，正在等待连接");
    const shell=host.querySelector(".app-shell");
    expect(host.querySelector(".rail")).not.toBeNull();
    expect(document.querySelector(".host-entry,.host-onboarding")).toBeNull();
    expect(fetcher).not.toHaveBeenCalled();
    expect(subscribe).not.toHaveBeenCalled();
    expect(startRunner).not.toHaveBeenCalled();
    if(trigger==="online")await act(async()=>window.dispatchEvent(new Event("online")));
    else if(trigger==="focus")await act(async()=>window.dispatchEvent(new Event("focus")));
    else await act(async()=>document.dispatchEvent(new Event("visibilitychange")));
    expect(retryAuthRestore).toHaveBeenCalledOnce();
    expect(host.querySelector('[data-auth-state="signed-in"][data-connection-state="online"]')).toBe(shell);
    expect(host.querySelector(".offline-connection")).toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(fetcher).toHaveBeenCalledWith("/api/v1/workspace?message_limit=30",expect.anything());
    expect(subscribe).toHaveBeenCalledOnce();
    expect(startRunner).toHaveBeenCalledOnce();
  });
  it("returns to sign-in from the offline shell, even with a pending restore",async()=>{
    const {retryAuthRestore,clearAuthSession,restored}=await fixture();
    let finish!:(value:DesktopAuthState)=>void;
    retryAuthRestore.mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
    await render();
    expect(host.querySelector(".offline-connection button")).toBeNull();
    await act(async()=>window.dispatchEvent(new Event("online")));
    await click(host.querySelector<HTMLButtonElement>(".account-button")!);
    await click(document.querySelector<HTMLButtonElement>(".account-options button")!);
    await click(document.querySelector<HTMLButtonElement>(".profile-signout")!);
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .primary")!);
    expect(clearAuthSession).toHaveBeenCalledOnce();
    expect(host.querySelector('[data-auth-state="signed-out"]')).not.toBeNull();
    await act(async()=>finish(restored));
    expect(host.querySelector('[data-auth-state="signed-out"]')).not.toBeNull();
    expect(host.querySelector('[data-auth-state="signed-in"]')).toBeNull();
  });
  it("handles a definitive sign-out and background restore event without user input",async()=>{
    const {publish,restored}=await fixture();
    await render();
    await act(async()=>publish(restored));
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    await act(async()=>publish({status:"signed_out",session:null}));
    expect(host.querySelector('[data-auth-state="signed-out"]')).not.toBeNull();
  });
  it("falls back to the local shell after an authenticated workspace request fails and recovers on online",async()=>{
    const {fetcher,retryAuthRestore,subscribe,startRunner}=await fixture("authenticated");
    const normal=fetcher.getMockImplementation()!;
    fetcher.mockImplementation(async path=>{if(path==="/api/v1/workspace?message_limit=30")throw new TypeError("Failed to fetch");return normal(path);});
    await render();
    expect(host.querySelector('[data-auth-state="signed-in"][data-connection-state="offline"]')).not.toBeNull();
    expect(host.querySelector(".login-screen")).toBeNull();
    expect(subscribe).not.toHaveBeenCalled();
    fetcher.mockImplementation(normal);
    await act(async()=>window.dispatchEvent(new Event("online")));
    expect(retryAuthRestore).not.toHaveBeenCalled();
    expect(host.querySelector('[data-connection-state="online"]')).not.toBeNull();
    expect(subscribe).toHaveBeenCalledOnce();
    expect(startRunner).toHaveBeenCalledOnce();
  });
  it("enters the offline shell on network loss and restores SSE on foreground",async()=>{
    const {fetcher,subscribe}=await fixture("authenticated");
    const connection=vi.spyOn(navigator,"onLine","get").mockReturnValue(true);
    vi.spyOn(document,"hidden","get").mockReturnValue(false);
    await render();
    expect(host.querySelector('[data-connection-state="online"]')).not.toBeNull();
    expect(subscribe).toHaveBeenCalledOnce();
    const before=fetcher.mock.calls.length;
    connection.mockReturnValue(false);
    await act(async()=>window.dispatchEvent(new Event("offline")));
    expect(host.querySelector('[data-connection-state="offline"]')).not.toBeNull();
    expect(fetcher).toHaveBeenCalledTimes(before);
    connection.mockReturnValue(true);
    await act(async()=>window.dispatchEvent(new Event("focus")));
    expect(host.querySelector('[data-connection-state="online"]')).not.toBeNull();
    expect(subscribe).toHaveBeenCalledTimes(2);
  });
  it("keeps two rejected registrations distinct from workspace success, then waits for the actual host",async()=>{
    const {fetcher,startRunner,subscribe}=await fixture("authenticated");
    subscribe.mockImplementation(async()=>api.hosts!.connection(true));
    const normal=fetcher.getMockImplementation()!;
    let posts=0,online=false;
    const desk={...onboarding.node.body,...onboarding.attached.body.nodes[0],node_id:"local-device",host_bot_ids:[],agents:[],agent_probes:[]};
    fetcher.mockImplementation(async path=>{
      if(path.startsWith("/api/v1/workspace"))return Response.json({...onboarding.attached.body,show_onboarding_guide:true,nodes:[{...desk,online}]});
      if(path.endsWith("/register-device") && ++posts<=2)return Response.json({code:"HOST_CHANGED"},{status:409});
      return normal(path);
    });
    bridge.desktop!.toolboxStatus=vi.fn(async()=>[{engine:"codex" as const,managed:true,found:false,runnable:false,status:"not_installed" as const}]);
    await render();
    const retry=()=>[...document.querySelectorAll("button")].find(b=>b.textContent==="重试启动")!;
    expect(posts).toBe(1);
    expect(retry()).toBeTruthy();
    await act(async()=>{const button=retry();button.click();button.click();});
    expect(posts).toBe(2);
    expect(startRunner).not.toHaveBeenCalled();
    expect(fetcher.mock.calls.filter(([url])=>url.startsWith("/api/v1/workspace?"))).toHaveLength(2);
    expect(document.body.textContent).toContain("本机设备启动失败");
    expect(document.body.textContent).not.toMatch(/再次刷新|在设备中重试|HOST_CHANGED/);
    await click(retry());
    expect(posts).toBe(3);
    expect(startRunner).toHaveBeenCalledOnce();
    expect(document.body.textContent).toContain("等待连接");
    expect(document.querySelector(".managed-cli")).toBeNull();
    expect(host.querySelector(".host-refresh")).toBeNull();
    online=true;
    await act(async()=>{
      const emit=vi.mocked(bridge.apiOverride!.subscribe!).mock.calls.at(-1)![2];
      emit({type:"node.updated",event_id:"connected",resource_type:"node",resource_id:desk.node_id,
        user_id:"user",occurred_at:new Date().toISOString(),payload:{}});
      await vi.advanceTimersByTimeAsync(180);
    });
    expect(posts).toBe(3);
    expect(document.querySelector(".managed-cli button")?.textContent).toBe("启用");
    expect(document.body.textContent).not.toContain("启动失败");
  });
  it("reconnects a failed workspace read after a successful retry without starting again",async()=>{
    const {fetcher,startRunner,subscribe}=await fixture("authenticated");
    const normal=fetcher.getMockImplementation()!;
    let posts=0,offline=false;
    fetcher.mockImplementation(async path=>{
      if(path.endsWith("/register-device") && ++posts===1)return Response.json({code:"HOST_CHANGED"},{status:409});
      if(path.startsWith("/api/v1/workspace"))return offline ? Response.json({},{status:503}) : Response.json({...onboarding.zero.body,show_onboarding_guide:true});
      return normal(path);
    });
    await render();
    offline=true;
    await click(document.querySelector(".host-step .primary")!);
    expect(startRunner).toHaveBeenCalledOnce();
    expect(document.body.textContent).toContain("网络暂不可用");
    expect(document.body.textContent).not.toMatch(/启动失败|再次刷新/);
    offline=false;
    expect(host.querySelector(".offline-connection button")).toBeNull();
    await act(async()=>window.dispatchEvent(new Event("online")));
    expect(subscribe).toHaveBeenCalledTimes(2);
    expect(startRunner).toHaveBeenCalledOnce();
    expect(posts).toBe(2);
  });
  it("never offers a granted acquisition slot or follows a remote device after local failure",async()=>{
    const {fetcher,subscribe}=await fixture("authenticated");
    bridge.desktop!.runnerStatus=async()=>{throw Error("private");};
    const normal=fetcher.getMockImplementation()!;
    fetcher.mockImplementation(async path=>path.startsWith("/api/v1/workspace?") ? Response.json({...onboarding.zero.body,show_onboarding_guide:true}) : normal(path));
    subscribe.mockImplementation(async()=>api.hosts!.connection(true));
    const Entry=()=> <button>Test acquisition</button>;
    vi.spyOn(hostRegistry,"hostExtensions").mockImplementation(sync=>({sync,registered:{"host.acquire":Entry}}));
    await render();
    expect(document.body.textContent).toContain("重试启动");
    expect(document.body.textContent).not.toContain("Test acquisition");
    const sync=api.hosts!,base=sync.snapshot!;
    act(()=>sync.begin().publish({...base,onboarding:{...base.onboarding,extensions:{...base.onboarding.extensions,host_acquisition:true}}}));
    expect(document.body.textContent).not.toContain("Test acquisition");
    expect(document.querySelector(".host-step input")).toBeNull();
    act(()=>{const batch=sync.begin();batch.publish(batch.decode({...onboarding.first.body,nodes:[{...onboarding.node.body,host_bot_ids:[]}]},false));});
    expect(document.querySelector(".host-step input")).toBeNull();
    expect(host.querySelector(".rail")).not.toBeNull();
    expect(document.querySelector("dialog")?.textContent).toContain("暂不");
    expect(document.body.textContent).not.toMatch(/Test acquisition|自己的电脑|自建 Server/);
    expect(document.body.textContent).toContain("重试启动");
  });
  it("loads the main workspace before runner startup completes and does not infer a tutorial from a startup failure",async()=>{
    const {startRunner}=await fixture("authenticated");
    let reject!:(reason:Error)=>void;
    startRunner.mockImplementation(()=>new Promise((_,fail)=>{reject=fail;}));
    await render();
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(startRunner).toHaveBeenCalledOnce();
    await act(async()=>reject(Error("Error invoking remote method 'skiff:runner-start': Error: 无法扫描本机 Agent")));
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    expect(document.body.textContent).not.toContain("Error invoking remote method");
    expect(document.body.textContent).not.toContain("扫描本机");
    expect(host.querySelector(".rail")).not.toBeNull();
    expect(document.querySelector(".toast")).toBeNull();
    expect(document.querySelector(".host-onboarding")).toBeNull();
  });
});

describe("member connectors", () => {
  const modal = () => document.querySelector<HTMLDialogElement>("dialog.modal[open]")!;
  const control = (scope: ParentNode, label: string) => [...scope.querySelectorAll<HTMLButtonElement>("button")]
    .find(b => b.getAttribute("aria-label") === label || b.textContent?.trim() === label)!;
  const field = (label: string) => [...modal().querySelectorAll<HTMLLabelElement>("label.field")]
    .find(l => l.firstElementChild?.textContent === label)!.querySelector<HTMLInputElement>("input,textarea")!;
  const section = () => [...document.querySelectorAll<HTMLElement>(".bot-panel .section")].find(s => ["连接器","Connectors"].includes(s.querySelector("h3")?.textContent || ""))!;
  const row = (name: string) => [...section().querySelectorAll<HTMLElement>(".member-connector")].find(c => c.querySelector("strong")?.textContent === name)!;
  async function info(lang: "zh" | "en" = "zh") {
    await render(); await click(member("开发派派")); await click(findSession("开发派派","Dev recent"));
    await openDetails(lang);
    expect(section()).toBeTruthy();
  }
  async function add(label: string, lang: "zh" | "en" = "zh") {
    await click(control(section(), lang === "zh" ? "添加连接器" : "Add connector"));
    await click(control(section(), label));
  }
  async function action(name: string, label: string) {
    await click(row(name).querySelector<HTMLButtonElement>("button[aria-haspopup]")!);
    await click(control(row(name), label));
  }
  it("routes a new connector to an active topic beyond recent shortcuts and clears it on edit", async () => {
    await info();
    const destination=()=>modal().querySelector<HTMLSelectElement>('select[aria-label="默认入口"]')!;
    const choose=async(id:string)=>act(async()=>{
      destination().value=id;
      destination().dispatchEvent(new Event("change",{bubbles:true}));
    });
    const update=vi.spyOn(api,"updateBotConnector");
    await add("飞书");
    expect(destination().value).toBe("");
    expect([...destination().options].map(o=>o.text)).toContain("Dev older");
    expect([...destination().options].map(o=>o.text)).not.toContain("Research history");
    await choose("Dev older");
    await typeText(field("名称"),"话题收件");
    await typeText(field("App ID"),"demo-id");
    await typeText(field("App Secret"),"fixture-secret");
    await click(control(modal(),"创建"));
    await action("话题收件","编辑");
    expect(destination().value).toBe("Dev older");
    await choose("Dev previous");
    await click(control(modal(),"保存"));
    expect(update).toHaveBeenLastCalledWith("bot-orange",expect.any(String),{default_topic_id:"Dev previous"});
    await action("话题收件","编辑");
    await choose("");
    await click(control(modal(),"保存"));
    expect(update).toHaveBeenLastCalledWith("bot-orange",expect.any(String),{default_topic_id:""});
  });
  it("edits credentials without resending them, normalizes sender IDs, and shows IM test results", async () => {
    await info();
    const create = vi.spyOn(api,"createBotConnector"), update = vi.spyOn(api,"updateBotConnector");
    for (const [label,kind,idField,secretField] of [["飞书","feishu","App ID","App Secret"],["企业微信","wechat","智能机器人 ID","Secret"]]) {
      const name = label + "团队";
      await add(label);
      await typeText(field("名称"),name); await typeText(field(idField),"provider-id"); await typeText(field(secretField),"fixture-secret");
      await typeText(field("允许发送者（可选）"),"first, second\nfirst");
      await click(control(modal(),"创建"));
      expect(create).toHaveBeenLastCalledWith("bot-orange", {kind,name,enabled:true,trust_mode:"require_approval",config:{
        [kind === "feishu" ? "app_id" : "bot_id"]:"provider-id",[kind === "feishu" ? "app_secret" : "secret"]:"fixture-secret",allowed_senders:["first","second"],
      }});
      await action(name,"编辑");
      expect(field(secretField).value).toBe("");
      expect(field(secretField).placeholder).toContain("已配置");
      await typeText(field("名称"),name+" 2"); await click(control(modal(),"保存"));
      expect(update).toHaveBeenLastCalledWith("bot-orange",expect.any(String),{name:name+" 2"});
      await action(name+" 2","测试连接");
      expect(row(name+" 2").querySelector("time")?.dateTime).toBeTruthy();
      expect(row(name+" 2").textContent).toContain("测试通过");
    }
  });
  it("keeps connector input after a failed save and retries into the one-time result", async () => {
    await info();
    const create = vi.spyOn(api, "createBotConnector").mockRejectedValueOnce(new Error("offline"));
    await add("自定义 Webhook");
    await typeText(field("名称"), "Release events");
    await click(control(modal(), "创建"));
    expect(document.querySelector(".toast [role=alert]")).toBeTruthy();
    expect(field("名称").value).toBe("Release events");
    await click(control(modal(), "创建"));
    expect(create).toHaveBeenCalledTimes(2);
    expect(modal().querySelectorAll("pre")).toHaveLength(2);
    await click(control(modal(), "完成"));
    expect(row("Release events")).toBeTruthy();
  });

  it("validates independent directions, copies one-time inbound credentials, edits, rotates, and deletes", async () => {
    await info();
    const update = vi.spyOn(api,"updateBotConnector");
    await add("自定义 Webhook");
    expect(modal().textContent).not.toContain("会话模式");
    await typeText(field("名称"),"Incoming events");
    await click(control(modal(),"接收外部调用"));
    expect(control(modal(),"创建").disabled).toBe(true);
    expect(modal().textContent).not.toContain("每小时调用上限");
    await click(control(modal(),"向外发送消息"));
    await typeText(field("目标 HTTPS URL"),"https://example.test/hooks");
    await typeText(field("出站签名密钥（可选）"),"fixture-outbound");
    await click(control(modal(),"创建"));
    expect(modal()).toBeFalsy();
    await action("Incoming events","编辑");
    await click(control(modal(),"接收外部调用"));
    await click(modal().querySelector<HTMLInputElement>(".connector-wide-field > .check-row input")!);
    await click(control(modal(),"保存"));
    expect(update).toHaveBeenLastCalledWith("bot-orange",expect.any(String),expect.objectContaining({config:expect.objectContaining({inbound_enabled:true,outbound_secret:""})}));
    const secret = modal().querySelectorAll("pre")[1].textContent!;
    expect(secret).toBeTruthy();
    const copy = vi.fn(async (_value:string)=>{});
    Object.defineProperty(navigator,"clipboard",{configurable:true,value:{writeText:copy}});
    try {
      await click(control(modal(),"复制签名密钥")); expect(copy).toHaveBeenLastCalledWith(secret);
      await click(control(modal(),"复制接收 URL")); expect(copy.mock.calls.at(-1)?.[0]).toMatch(/^https?:\/\//);
    } finally {Reflect.deleteProperty(navigator,"clipboard");}
    await click(control(modal(),"完成")); expect(document.body.textContent).not.toContain(secret);
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    expect(document.querySelector(".toast")).toBeNull();
    await action("Incoming events","轮换密钥");
    await typeText(field("自定义签名密钥（可选）"),"fixture-rotated");
    await click(control(modal().querySelector("footer")!,"轮换密钥"));
    expect(document.querySelector(".toast [role=status]")?.textContent).toBe("密钥已轮换");
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    expect(document.querySelector(".toast")).toBeNull();
    expect(modal().textContent).toContain("fixture-rotated");
    expect(control(modal(),"复制签名密钥").disabled).toBe(false);
    await click(control(modal(),"完成"));
    await click(row("Incoming events").querySelector<HTMLButtonElement>('[role="switch"]')!);
    expect(row("Incoming events").textContent).toContain("未启用");
    await action("Incoming events","删除");
    expect(control(modal(),"删除").disabled).toBe(true);
    await typeText(field("输入连接器名称确认删除"),"Incoming events");
    await click(control(modal(),"删除"));
    expect(row("Incoming events")).toBeUndefined();
  });
  it("updates visible rows from connector.updated events without polling", async () => {
    let emit!: (event?: WorkspaceEvent) => void;
    vi.spyOn(api as Required<SkiffApi>,"subscribe").mockImplementation(async (_user,_signal,listener) => {emit=listener;});
    const list = vi.spyOn(api,"listBotConnectors");
    localStorage.setItem("skiff.language","en");
    await info("en");
    const count = list.mock.calls.length;
    await act(async () => {await vi.advanceTimersByTimeAsync(10000);});
    expect(list).toHaveBeenCalledTimes(count);
    await api.createBotConnector("bot-orange",{kind:"webhook",name:"External update",enabled:true,config:{inbound_enabled:true}});
    await act(async () => {
      emit({event_id:"connector-change",type:"connector.updated",user_id:"preview",resource_type:"connector",resource_id:"hook",occurred_at:new Date().toISOString(),payload:{}});
      await vi.advanceTimersByTimeAsync(150);
    });
    expect(row("External update").querySelector(".info-channel")?.getAttribute("aria-label")).toBe("Webhook");
    expect(list.mock.calls.length).toBeGreaterThan(count);
  });
});

describe("scheduled tasks", () => {
  const row = (id: string) => host.querySelector<HTMLElement>(`[data-schedule-id="${id}"]`)!;
  const detail = (id: string) => {
    expect(row(id).getAttribute("aria-current")).toBe("true");
    return host.querySelector<HTMLElement>(".task-detail")!;
  };
  const select = (id: string) => click(row(id).querySelector<HTMLButtonElement>(".structured-task-link")!);
  const action = (id: string, label: string) => [...detail(id).querySelectorAll<HTMLButtonElement>(".schedule-action")].find(b => b.textContent === label)!;
  const toggle = (id: string) => detail(id).querySelector<HTMLButtonElement>('[role="switch"]')!;
  const go = async () => {
    await click(titleButton("任务"));
    await click(host.querySelector<HTMLButtonElement>(".tasks-top .task-schedules")!);
    expect(host.querySelector(".task-detail")).toBeNull();
    await select("schedule-daily");
  };
  const modalButton = (name: string) => [...document.querySelectorAll<HTMLButtonElement>("dialog .modal-footer button")].find(b=>b.textContent===name)!;
  it("keeps task filters and search on the return from schedules", async () => {
    await render();
    await click(titleButton("任务"));
    await filterTasks("planned");
    await typeText(host.querySelector<HTMLInputElement>(".task-search input")!, "T-006");
    await click(host.querySelector<HTMLButtonElement>(".task-schedules")!);
    await filterTasks("paused");
    expect(host.querySelectorAll("[data-schedule-id]")).toHaveLength(1);
    await select("schedule-research");
    await click(titleButton("返回任务"));
    expect(host.querySelector<HTMLSelectElement>(".task-filter-menu select")?.value).toBe("planned");
    expect(host.querySelector<HTMLInputElement>(".task-search input")?.value).toBe("T-006");
    await click(host.querySelector<HTMLButtonElement>(".task-schedules")!);
    expect(taskFilter().value).toBe("paused");
    expect(detail("schedule-research").querySelector(".task-code")).toBeNull();
  });
  it("shows quota, all four facts and statuses; toggles, runs and finishes through preview events", async () => {
    await render();
    await go();
    expect(titleButton("任务").getAttribute("aria-current")).toBe("page");
    expect(host.querySelector(".context-sidebar.tasks-page")).not.toBeNull();
    expect(host.querySelector(".schedule-quota strong")?.textContent).toBe("1 / 20");
    expect(row("schedule-daily").textContent).toContain("每天 09:00");
    expect(detail("schedule-daily").textContent).toContain("负责人");
    expect(detail("schedule-daily").textContent).toContain("艾拉");
    await select("schedule-research");
    const failure = detail("schedule-research").querySelector(".schedule-last-error")!;
    expect(failure.querySelector("p")!.textContent).toContain("模型服务暂时不可用，请稍后重试。");
    expect(failure.querySelector("p")!.textContent).not.toContain("Model service");
    expect(failure.querySelector("details")!.open).toBe(false);
    await click(failure.querySelector("summary")!);
    expect(failure.querySelector("details")!.open).toBe(true);
    expect(failure.querySelector("details")!.textContent).toContain("Model service unavailable");
    await select("schedule-review");
    expect(toggle("schedule-review")).toBeNull();
    expect(row("schedule-review").textContent).toContain("已完成");
    await select("schedule-daily");
    await click(toggle("schedule-daily"));
    expect(toggle("schedule-daily").getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector(".schedule-quota strong")?.textContent).toBe("0 / 20");
    await click(toggle("schedule-daily"));
    expect(toggle("schedule-daily").getAttribute("aria-checked")).toBe("true");
    await click(action("schedule-daily","立即执行一次"));
    expect(document.body.textContent).toContain("执行请求已受理");
    expect(detail("schedule-daily").querySelector(".schedule-status.running")).not.toBeNull();
    expect(action("schedule-daily","立即执行一次").disabled).toBe(true);
    await act(async () => { await vi.advanceTimersByTimeAsync(1400); });
    expect(detail("schedule-daily").querySelector(".schedule-status.active")).not.toBeNull();
    expect(action("schedule-daily","立即执行一次").disabled).toBe(false);
    expect(JSON.parse(localStorage.getItem("skiff.preview.v2")!).schedules[0].last_run_status).toBe("succeeded");
  });
  it("opens a dedicated historical session under its executor and selects it in the avatar panel", async () => {
    const snapshot: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const dedicated = previewSeed().sessions.find(s=>s.session_id==="session-schedule-daily")!;
    snapshot.sessions.push({...dedicated,last_message_at:new Date(Date.now()-48*hour).toISOString()});
    localStorage.setItem("skiff.preview.v2",JSON.stringify(snapshot));
    await render();
    await go();
    await click(action("schedule-daily","查看会话"));
    expect(heading()).toBe("负责人");
    expect(selected()).toBe(dedicated.session_id);
    await openHistory();
    expect(titleButton("打开话题 "+dedicated.title).getAttribute("aria-current")).toBe("true");
  });
  it("requires confirmation to delete, cancels without changes, and reaches the empty state", async () => {
    const spy = vi.spyOn(api,"mutate");
    await render(); await go();
    await click(action("schedule-daily","删除"));
    expect(document.querySelector("dialog")?.textContent).toContain("已有会话将保留");
    expect(spy).not.toHaveBeenCalledWith({type:"schedule.delete",schedule_id:"schedule-daily"});
    await click(modalButton("取消"));
    expect(row("schedule-daily")).toBeTruthy();
    for (const id of ["schedule-daily","schedule-research","schedule-review"]) {
      await select(id);
      await click(action(id,"删除"));
      await click(modalButton("删除"));
      expect(row(id)).toBeNull();
    }
    expect(host.querySelector(".schedules-empty")?.textContent).toBe("暂无定时任务，可在对话中让派派为你创建");
    expect(host.querySelector(".schedule-quota strong")?.textContent).toBe("0 / 20");
  });
  it("handles the two server 409 errors without losing the last authoritative row", async () => {
    const original = api.mutate.bind(api);
    vi.spyOn(api,"mutate").mockImplementation(async action => {
      if (action.type === "schedule.toggle") throw new RemoteRequestError("Conflict",409,undefined,"SCHEDULE_LIMIT_REACHED");
      if (action.type === "schedule.run") throw new RemoteRequestError("SCHEDULE_ALREADY_RUNNING: queued",409);
      return original(action);
    });
    await render(); await go();
    await select("schedule-research");
    await click(toggle("schedule-research"));
    expect(toggle("schedule-research").getAttribute("aria-checked")).toBe("false");
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("最多启用 20 个定时任务");
    await select("schedule-daily");
    await click(action("schedule-daily","立即执行一次"));
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("正在执行或等待执行");
    expect(action("schedule-daily","立即执行一次").disabled).toBe(false);
  });
  it("applies schedule.updated from the independent subscription on demand, without polling", async () => {
    let snapshot: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    let emit: (event?: WorkspaceEvent) => void = () => {};
    const load = vi.spyOn(api,"load").mockImplementation(async () => snapshot);
    vi.spyOn(api as Required<SkiffApi>,"subscribe").mockImplementation(async (_user,_signal,listener) => {emit=listener;});
    await render(); await go();
    const event = (id: string, operation: string) => ({
      event_id: operation, type:"schedule.updated", user_id:snapshot.account!.user_id, resource_type:"schedule",
      resource_id:id, occurred_at:new Date().toISOString(), payload:{operation,status:"paused",enabled:false},
    });
    snapshot = {...snapshot,schedules:snapshot.schedules.map(s=>s.id==="schedule-daily"?{...s,status:"paused",enabled:false,next_run_at:null}:s)};
    await act(async () => {emit(event("schedule-daily","update")); await vi.advanceTimersByTimeAsync(150);});
    expect(toggle("schedule-daily").getAttribute("aria-checked")).toBe("false");
    expect(host.querySelector(".schedule-quota strong")?.textContent).toBe("0 / 20");
    snapshot = {...snapshot,schedules:snapshot.schedules.filter(s=>s.id!=="schedule-daily")};
    await act(async () => {emit(event("schedule-daily","delete")); await vi.advanceTimersByTimeAsync(150);});
    expect(row("schedule-daily")).toBeNull();
    expect(load).toHaveBeenCalledTimes(3);
    await act(async () => {await vi.advanceTimersByTimeAsync(5000);});
    expect(load).toHaveBeenCalledTimes(3);
  });
  it("keeps four mobile navigation entries with Notifications beside Me, and Schedules under Tasks with a single back header", async () => {
    localStorage.setItem("skiff.language","en");
    await render(390);
    const mobile = () => [...host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")];
    expect(mobile().map(b=>b.textContent)).toEqual(["Chats","Devices","Notifications","Me"]);
    await click(mobile()[3]);
    expect([...host.querySelectorAll(".profile-link")].map(b=>b.textContent)).toEqual(["Skills","MCP servers"]);
    expect(host.querySelector(".profile-identity")?.getAttribute("aria-label")).toBe("Account Center");
    expect(host.querySelector(".profile-page .user-avatar-trigger")).toBeNull();
    expect(host.querySelector(".profile-identity")?.parentElement?.querySelector(".cloud-storage")).toBeNull();
    expect(host.querySelector(".pai-engine-entry,.region-zone,.cloud-storage")).toBeNull();
    expect(host.querySelector(".profile-page")?.textContent).not.toContain("Sign out");
    await click(titleButton("Tasks"));
    const link = [...host.querySelectorAll<HTMLButtonElement>(".tasks-top button")].find(b=>b.textContent==="Schedules")!;
    await click(link);
    expect(host.querySelector(".tasks-top h1")?.textContent).toBe("Schedules");
    expect(host.querySelector(".context-sidebar")).toBeNull();
    expect(mobile()[3].getAttribute("aria-current")).toBe("page");
    expect(row("schedule-daily").textContent).toContain("Every day at 09:00");
    await click(titleButton("Back to tasks"));
    expect(host.querySelector(".tasks-top h1")?.textContent).toBe("Tasks");
  });
});

describe("member sidebar navigation", () => {
  it.each([[false,1440],[true,1240],[true,624],[false,768],[false,767],[false,390],[false,320]] as const)(
    "omits topic descriptions on every layout (desktop=%s, width=%s)", async (desktop,width)=>{
      if(desktop) bridge.desktop={isDesktop:true,hostname:"Mock desktop",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
      vi.stubGlobal("skiffDesktop",bridge.desktop);
      const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
      const row=(id:string)=>fixture.sessions.find(s=>s.session_id===id)!;
      row("Dev recent").source_bot_id="bot-secretary";
      Object.assign(row("Dev previous"),{handoff_preview:true,last_message_preview:"发给 艾拉 · 摘要"});
      Object.assign(row("Dev older"),{topic_status:"archived",last_message_preview:"旧消息"});
      localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
      await render(width);
      const recent=()=>findSession("开发派派","Dev recent");
      expect(ownList("开发派派")!.querySelectorAll(".session-source")).toHaveLength(0);
      expect(recent().querySelector(".sidebar-hash")).toBeTruthy();
      await click(recent());
      if(width<768)await openDrawer();
      expect(recent().getAttribute("aria-current")).toBe("true");
      expect(recent().querySelector(".session-label")?.childElementCount).toBe(1);
      if(width<768)await click(recent());
      const panel=await openHistory();
      expect(panel.querySelector("header h2")?.textContent).toBe("活动");
      expect([...panel.querySelectorAll("[role=tab]")].map(tab=>tab.textContent)).toEqual(["会话","进行中","任务"]);
      const phone=!desktop && width<768;
      expect(panel.querySelector(".history-title strong")?.textContent).toBe(phone?"主会话":"Dev recent");
      expect(!!panel.querySelector(".all-session-row .session-recovery-actions")).toBe(phone);
      expect(!!panel.querySelector(".chat-topics .archive-toggle")).toBe(phone);
      expect(titleButton("打开话题 Dev recent").getAttribute("aria-current")).toBe("true");
      expect(panel.querySelector(".history-meta,time,.session-source,[aria-describedby]")).toBeNull();
      expect(titleButton("话题操作 Dev recent")).toBeTruthy();
      await click(panel.querySelector<HTMLButtonElement>(".archive-toggle")!);
      const archived=titleButton("打开话题 Dev older");
      expect(archived.querySelector("strong")?.title).toBe("Dev older");
      expect(archived.querySelector(".history-meta,time,.session-source")).toBeNull();
    });
  it("opens Main on a Pai and keeps the four latest active topics in service order",async()=>{
    const load=vi.spyOn(api,"load");
    await render();
    expect(host.querySelector(".app-shell")?.getAttribute("data-auth-state")).toBe("signed-in");
    expect(heading()).toBe("艾拉");
    expect(selected()).toBe("Secretary chat");
    memberButton("艾拉");
    memberButton("开发派派");
    expect(ownList("艾拉")).toBeNull();
    expect(member("艾拉").getAttribute("aria-current")).toBe("true");
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(ownList("开发派派")?.querySelectorAll("header, .group-label,.new-session")).toHaveLength(0);
    expect([...ownList("开发派派")!.querySelectorAll(".session-name")].map(row=>row.textContent))
      .toEqual(["Dev recent","Dev previous","Dev unread","Dev needs you"]);
    expect(ownList("研究员")?.querySelectorAll(".session-row")).toHaveLength(1);
    for(const [title,status] of [["Dev unread","complete-unread"],["Dev needs you","attention"]]){
      const row=findSession("开发派派",title);
      expect(row.querySelector(".sidebar-status-mark")?.getAttribute("data-status")).toBe(status);
      expect(row.querySelector(".lucide-message-square, .session-badges")).toBeNull();
    }
    expect(member("开发派派").querySelector(".sidebar-status-mark")).toBeNull();
    await click(findSession("开发派派","Dev recent"));
    expect(selected()).toBe("Dev recent");
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(member("开发派派").hasAttribute("aria-current")).toBe(false);
    expect(findSession("开发派派","Dev recent").getAttribute("aria-current")).toBe("true");
    await click(member("开发派派"));
    const input=host.querySelector(".composer textarea");
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(host.querySelector(".composer textarea")).toBe(input);
    expect(load).toHaveBeenCalledTimes(1);
  });
  it("fills four even with older records and excludes closed and external history",async()=>{
    const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.sessions.find(s=>s.session_id==="Dev recent")!.connector_kind="feishu";
    fixture.sessions.find(s=>s.session_id==="Dev previous")!.closed_at=new Date().toISOString();
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    expect([...ownList("开发派派")!.querySelectorAll(".session-name")].map(row=>row.textContent))
      .toEqual(["Dev unread","Dev needs you","Dev running","Dev older"]);
    expect(findSession("研究员","Research history")).toBeTruthy();
  });
  it("opens the exact historical chat linked from a task", async () => {
    const state: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const task = previewStage2("zh").tasks![0];
    state.tasks = [{...task,bot_id:"bot-research",session_id:"Research history",activities:[]}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
    await render();
    await click(titleButton("任务"));
    await click(host.querySelector<HTMLButtonElement>(".structured-task .task-more")!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".task-action-menu button")].find(b=>b.textContent==="查看对话")!);
    expect(heading()).toBe("研究员");
    expect(selected()).toBe("Research history");
    expect(findSession("研究员","Research history").getAttribute("aria-current")).toBe("true");
    expect(host.querySelector(".session-tab[data-temporary]")).toBeNull();
    expect(member("研究员").textContent).not.toContain("草稿");
  });
  it("skips deleting chats and never falls back to another chat or local draft",async()=>{
    const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    for(const row of fixture.sessions)if(row.needs_you||row.bot_id==="bot-research")row.deleting_at=new Date().toISOString();
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(findSession("开发派派","Dev needs you")).toBeUndefined();
    await click(member("研究员"));
    expect(selected()).toBe("");
    expect(host.querySelector(".composer textarea,.session-tab[data-temporary]")).toBeNull();
  });
  it("keeps a single accessible Pai row without a compose action and preserves Info",async()=>{
    await render();
    const count=storedSessions().length;
    for(const row of host.querySelectorAll("button.sidebar-pai-main")){
      expect(row.parentElement?.querySelectorAll("button")).toHaveLength(1);
      expect(row.getAttribute("aria-description")).toBe("主会话");
    }
    expect(host.querySelector(".context-sidebar .sidebar-member-details-button,.sidebar-compose,.session-tab-close")).toBeNull();
    expect(member("艾拉").title).toContain(previewSeed().bots.find(b=>b.bot_id==="bot-secretary")!.summary);
    await click(member("负责人"));
    expect(ownList("负责人")).toBeNull();
    expect(selected()).toBe("Lead main");
    expect(host.querySelector(".composer textarea")).not.toBeNull();
    await click(member("开发派派"));
    expect((await openDetails()).querySelector(".member-profile-heading strong")?.textContent).toBe("开发派派");
    expect((await openHistory()).textContent).toContain("Dev recent");
    expect(storedSessions()).toHaveLength(count);
  });
  it("keeps Main and Topics accessible in English without a second chat entrance",async()=>{
    localStorage.setItem("skiff.language","en");
    await render();
    expect(member("开发派派").getAttribute("aria-description")).toBe("Main");
    expect(compose("开发派派")).toBeNull();
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(member("开发派派").getAttribute("aria-current")).toBe("true");
    expect((await openHistory()).querySelector(".new-topic")).toBeTruthy();
  });
  it("preserves navigation from task details", async () => {
    const state:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    state.tasks=[{...previewStage2("zh").tasks[0],session_id:"Dev needs you"}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await render();
    await click(titleButton("任务"));
    await click(host.querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(host.querySelector<HTMLButtonElement>(".task-detail .task-more")!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".task-action-menu button")].find(b=>b.textContent==="查看对话")!);
    expect(document.querySelector(".task-detail")).toBeNull();
    expect(heading()).toBe("开发派派");
    expect(selected()).toBe("Dev needs you");
    expect(ownList("开发派派")).not.toBeNull();
    expect(ownList("艾拉")).toBeNull();
  });
  it("waits for focus and an uncovered transcript before acknowledging unread messages",async()=>{
    const state=await api.load();
    state.sessions[0].unread_count=1;
    const mutate=vi.spyOn(api,"mutate");
    bridge.apiOverride={...api,load:async()=>state};
    const focus=vi.spyOn(document,"hasFocus").mockReturnValue(false);
    await render();
    await act(async()=>vi.advanceTimersByTimeAsync(1));
    expect(mutate).not.toHaveBeenCalledWith(expect.objectContaining({type:"session.read"}));
    const preview=document.body.appendChild(document.createElement("dialog"));
    preview.open=true;
    focus.mockReturnValue(true);
    await act(async()=>{window.dispatchEvent(new Event("focus"));await vi.advanceTimersByTimeAsync(1);});
    expect(mutate).not.toHaveBeenCalledWith(expect.objectContaining({type:"session.read"}));
    await act(async()=>{preview.remove();});
    await act(async()=>vi.advanceTimersByTimeAsync(1));
    expect(mutate).toHaveBeenCalledWith({type:"session.read",session_id:"Secretary chat"});
  });
  it("does not lose a Main click while a read acknowledgement is in flight", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.sessions[0].unread_count = 1;
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    const original = api.mutate.bind(api);
    vi.spyOn(document,"hasFocus").mockReturnValue(true);
    let releaseRead: () => void = () => {};
    const mutate = vi.spyOn(api, "mutate").mockImplementation(async action => {
      if (action.type === "session.read") await new Promise<void>(resolve => { releaseRead = resolve; });
      return original(action);
    });
    await render();
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(mutate).toHaveBeenCalledWith({type:"session.read", session_id:"Secretary chat"});
    await click(member("负责人"));
    expect(heading()).toBe("负责人");const draft=selected();
    await act(async () => { releaseRead(); await vi.advanceTimersByTimeAsync(50); });
    expect(heading()).toBe("负责人");
    expect(selected()).toBe(draft);
    expect(draft).toBe("Lead main");
  });
  it("closes the narrow drawer on first, current and empty chat navigation and keeps details reachable", async () => {
    await render(390);
    expect(host.querySelector(".workspace-titlebar, .session-tabs")).toBeNull();
    expect(host.querySelector(".session-select")).toBeNull();
    expect(host.querySelector(".chat-sidebar")).toBeTruthy();
    await click(member("开发派派"));
    expect(document.querySelector(".context-sidebar")).toBeNull();
    expect(selected()).toBe("Dev main");
    await openDrawer();
    await click(member("开发派派"));
    expect(document.querySelector(".context-sidebar")).toBeNull();
    expect(selected()).toBe("Dev main");
    await openDrawer();
    await click(findSession("开发派派", "Dev recent"));
    expect(document.querySelector(".context-sidebar")).toBeNull();
    expect(heading()).toBe("开发派派");
    expect(selected()).toBe("Dev recent");
    await click(topbarDetail("展开"));
    expect(document.querySelector(".context-sidebar")).toBeNull();
    expect(document.querySelector(".phone-pai .tabs,.phone-pai .topic-filters")).toBeNull();
    const close = document.querySelector<HTMLButtonElement>(".phone-pai > header button[aria-label='返回']")!;
    expect(close.querySelector("svg.lucide-chevron-left")).not.toBeNull();
    expect(document.querySelector(".bot-panel .panel-title")).toBeNull();
    await click(close);
    await openDrawer();
    await click(member("负责人"));
    expect(document.querySelector(".context-sidebar")).toBeNull();
    expect(document.querySelector(".bot-panel")).toBeNull();
    expect(selected()).toBe("Lead main");
    expect(document.querySelector(".session-select")).toBeNull();
    await openDrawer();
    expect(ownList("开发派派")).not.toBeNull();
    expect(ownList("负责人")).toBeNull();
  });
});

describe("workspace title bar", () => {
  it("keeps the legacy coral portrait through cached startup and ignores retired image bytes on error", async () => {
    const state:Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    Object.assign(state.bots.find(b=>b.bot_id==="bot-orange")!, {
      avatar:"", avatar_file_id:"legacy", avatar_filename:"design-" + "0".repeat(64) + ".png"
    });
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await render();
    const row = member("开发派派");
    await click(row);
    await openDetails();
    const images = [row.querySelector("img")!, ...document.querySelectorAll<HTMLImageElement>(".pai-motion .avatar img")];
    expect(images).toHaveLength(2);
    for (const img of images) expect(img.src).toMatch(/02-design\.png\?v=[a-f0-9]{64}$/);
    const img = images[0];
    await act(async () => {img.dispatchEvent(new Event("error"));});
    expect(img.src).toMatch(/png-512\/02-design\.png\?v=[a-f0-9]{64}$/);
    await act(async () => {img.dispatchEvent(new Event("error"));});
    const backups = JSON.parse(readFileSync(new NodeURL("../../../packages/flat-avatars/fallback.json", import.meta.url), "utf8"));
    expect(img.src).toBe(backups["mascot:design"]);
  });
  it("keeps Pai presence stable through sync and only marks confirmed offline avatars and Info", async () => {
    await render();
    await openDetails();
    const sync = api.hosts!, base = sync.confirmed!;
    const avatars = [...document.querySelectorAll<HTMLImageElement>(".sidebar-pai-main img, .pai-motion .avatar img, .member-profile .avatar img")];
    const sources = avatars.map(img=>img.src);
    const badge = () => document.querySelector(".member-profile-heading .pai-offline");
    const check = (offline:boolean) => {
      expect(document.querySelector(".pai-origin, .host-chat-heading, .user-avatar [data-offline], .host-issue")).toBeNull();
      expect(avatars.every((img,i)=>img.isConnected && img.src===sources[i] && img.hasAttribute("data-offline")===offline)).toBe(true);
      expect(document.querySelectorAll(".pai-offline")).toHaveLength(offline ? 1 : 0);
      expect(badge()?.textContent).toBe(offline ? "离线" : undefined);
    };
    expect(document.querySelector(".member-profile .avatar")).not.toBeNull();
    expect(avatars.length).toBeGreaterThan(1);
    check(false);
    const offline = {...base, bots:base.bots.map(bot=>({...bot,online:false,host_online:false,availability:"host_offline" as const}))};
    act(()=>sync.begin().publish(offline));
    check(true);
    const label = badge();
    for (let i=0;i<10;i++) {
      act(()=>sync.event({type:"node.updated",resource_id:"node-mac"}));
      check(true);
      act(()=>sync.begin().publish({...offline}));
      expect(badge()).toBe(label);
    }
    act(()=>sync.connection(false));
    expect(sync.confirmed).toBeUndefined();
    act(()=>sync.begin().publish(base));
    check(true);
    act(()=>sync.connection(true));
    check(true);
    act(()=>sync.begin().publish(base));
    check(false);
    act(()=>sync.begin().publish({...offline,bots:offline.bots.map(bot=>({...bot,host_node_id:"other"}))}));
    check(false);
    act(()=>sync.begin().publish(offline));
    check(true);
    act(()=>sync.reset());
    act(()=>sync.begin().publish(offline));
    expect(document.querySelector(".pai-offline, .avatar img[data-offline]")).toBeNull();
  });

  it.each([["zh", "派派协作"], ["en", "PaiCo"]] as const)("starts the %s browser rail with search and uses 18px navigation glyphs", async (lang, name) => {
    localStorage.setItem("skiff.language", lang);
    await render();
    expect(host.querySelector(".app-shell")?.classList.contains("browser-shell")).toBe(true);
    expect(host.querySelector(".workspace-brand")).toBeNull();
    const rail = host.querySelector(".rail")!;
    expect(rail.querySelector("button")).toBe(rail.querySelector(".search-rail-button"));
    expect(document.title).toBe(name);
    expect(host.querySelector(".workspace-titlebar")).toBeNull();
    expect(host.querySelector(".chat-sidebar .sidebar-head")?.contains(titleButton(lang==="zh"?"收起左侧栏":"Collapse sidebar"))).toBe(true);
    expect(host.querySelector(".chat-sidebar .sidebar-new-pai")).not.toBeNull();
    const buttons = rail.querySelectorAll(".rail-button");
    expect(buttons).toHaveLength(6);
    expect([...buttons].map(button=>button.getAttribute("aria-label"))).toEqual(lang==="zh"
      ? ["全局搜索","对话","设备","任务","技能","MCP 服务"]
      : ["Global search","Chats","Devices","Tasks","Skills","MCP servers"]);
    expect(rail.querySelector('button[aria-label="连接器"],button[aria-label="Connectors"]')).toBeNull();
    for (const button of buttons) {
      expect(button.querySelector("svg")?.getAttribute("width")).toBe("18");
      expect(button.querySelector("svg")?.getAttribute("height")).toBe("18");
    }
    expect(rail.querySelectorAll('.rail-button.active[aria-current="page"]')).toHaveLength(1);
    expect(rail.querySelector(".rail-bottom > .account-wrap > .account-button")).not.toBeNull();
  });
  it("keeps the browser rail on non-chat pages and restores the folded list", async () => {
    await render();
    const rail = host.querySelector(".rail");
    await click(titleButton("收起左侧栏"));
    expect(host.querySelector(".browser-shell.sidebar-folded")).not.toBeNull();
    expect(titleButton("展开左侧栏").classList.contains("panel-anchor")).toBe(true);
    for (const page of ["任务", "技能", "设备"]) {
      await click(titleButton(page));
      expect(host.querySelector(".browser-shell.content-shell")).not.toBeNull();
      expect(host.querySelector(".workspace-titlebar,.bot-panel")).toBeNull();
      expect(host.querySelector(".context-sidebar .workspace-page-title")?.textContent).toBe(page);
      expect(host.querySelector(".rail")).toBe(rail);
    }
    await click(titleButton("对话"));
    await click(titleButton("展开左侧栏"));
    expect(host.querySelector(".chat-sidebar")).not.toBeNull();
  });
  it.each([
    ["darwin", "left", 80, true], ["linux", "left", 80, true],
    ["linux", "none", 0, false], ["win32", "right", 0, true],
  ] as const)("keeps the %s desktop rail below the titlebar (%s controls)", async (platform, controlsSide, insetLeft, immersive) => {
    bridge.desktop = {isDesktop:true,hostname:"Local",runnerStatus:async()=>({running:false,configured:false}),
      windowChrome:{platform,immersive,controlsSide,titleBarHeight:44,insetLeft,insetRight:0,customWindowControls:platform==="win32"},
    } as unknown as DesktopBridge;
    localStorage.setItem("skiff.language", "en");
    await render();
    expect(host.querySelector(".browser-shell, .rail-brand")).toBeNull();
    const titlebar = host.querySelector<HTMLElement>(".workspace-titlebar")!;
    expect(titlebar.dataset.controlsSide).toBe(controlsSide);
    expect(titlebar.style.getPropertyValue("--titlebar-inset-left")).toBe(`${insetLeft}px`);
    expect(titlebar.parentElement?.style.getPropertyValue("--titlebar-height")).toBe(immersive ? "44px" : "");
    expect(titlebar.querySelector(".browser-chat-title")).toBeNull();
    expect(host.querySelector(".context-sidebar .sidebar-head h2")?.textContent).toBe("Chats");
    expect(host.querySelector(".context-sidebar .sidebar-head button[aria-label=\"New Pai\"]")).not.toBeNull();
    const brand = titlebar.querySelector(".workspace-brand")!;
    expect(brand.textContent).toBe("PaiCo");
    expect(brand.querySelector(".app-icon")).toBeNull();
    expect(titlebar.querySelectorAll(".window-controls button")).toHaveLength(platform==="win32"?3:0);
    for (const page of ["Tasks", "Skills", "Devices"]) {
      await click(titleButton(page));
      expect(host.querySelector(".workspace-titlebar")).toBe(titlebar);
      expect(titlebar.querySelector(".workspace-brand")).toBe(brand);
      expect(titlebar.querySelector(".workspace-page-header, h1, h2")).toBeNull();
      expect(host.querySelector(".context-sidebar .workspace-page-title")?.textContent).toBe(page);
      expect(host.querySelectorAll(".workspace-page-header")).toHaveLength(1);
      if (page === "Skills") expect(host.querySelector(".sidebar-head")?.contains(titleButton("Add skill"))).toBe(true);
      expect(host.querySelector(".rail-brand")).toBeNull();
    }
  });
  it.each([767,768])("opens topics from the Web avatar without a tab strip at width %s", async width => {
    await render(width);
    if(width<768)await click(member("艾拉"));
    expect(host.querySelector(".session-tabs,.session-select")).toBeNull();
    if(width<768)await openDrawer();
    await click(member("开发派派"));
    expect(host.querySelector(".session-tabs,.topic-tabs,.bot-panel .tabs")).toBeNull();
    const panel=await openHistory();
    expect(panel.querySelector(".new-topic")).toBeTruthy();
    await click(titleButton("打开话题 Dev recent"));
    expect(selected()).toBe("Dev recent");
    expect(document.querySelector(".chat-hub")).toBeNull();
    if(width<768){
      await openHistory();
      await click(titleButton("主会话"));
    }else await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
  });
  it.each([false,true])("creates and selects a topic from the avatar with desktop=%s", async desktop => {
    if(desktop) bridge.desktop = {isDesktop:true,hostname:"Mock desktop",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    await render();
    await openHistory();
    await click(titleButton("新建话题"));
    await typeText(document.querySelector<HTMLInputElement>(".session-title-editor input")!,"新计划");
    await click(document.querySelector<HTMLButtonElement>(".session-title-editor .primary")!);
    expect(selected()).toBe(storedSessions().find(s=>s.title==="新计划")?.session_id);
    expect(document.querySelector(".session-tabs,.chat-hub,.bot-panel .tabs")).toBeNull();
    await act(async()=>vi.advanceTimersByTimeAsync(100));
    expect(findSession("艾拉","新计划").getAttribute("aria-current")).toBe("true");
  });
  it("anchors Web toggles on the cards and keeps the bell above the avatar", async () => {
    await render();
    expect(titleButton("新建会话")).toBeNull();
    expect(titleButton("通知中心").nextElementSibling).toBe(host.querySelector(".account-wrap"));
    expect(host.querySelector(".bot-panel")).toBeNull();
    expect(titleButton("展开派派详情").classList.contains("panel-anchor")).toBe(true);
    await openDetails();
    expect(host.querySelector(".bot-workspace > .bot-panel .member-profile-heading")?.contains(titleButton("收起派派详情"))).toBe(true);
    await closeDetails();
    await click(titleButton("任务"));
    expect(host.querySelector(".workspace-titlebar,.session-tabs,.panel-anchor")).toBeNull();
    expect(host.querySelector(".context-sidebar.tasks-page")).not.toBeNull();
  });
  it("preserves the original topic, draft and sidebar while switching rail details", async () => {
    await render();
    await click(findSession("开发派派","Dev recent"));
    const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input,"Keep this");
    await click(titleButton("收起左侧栏"));
    const panel=await openDetails();
    const profile = host.querySelector<HTMLButtonElement>(".account-button")!;
    await act(async()=>profile.dispatchEvent(new MouseEvent("mouseover",{bubbles:true})));
    const menu=document.querySelector(".popover .account-options");
    expect(menu).toBeTruthy();
    expect(document.querySelector("dialog[open]")).toBeNull();
    await click(menu!.querySelector("button")!);
    expect(menu!.isConnected).toBe(false);
    expect(document.querySelector("dialog[open] .account-name-row")).toBeTruthy();
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .modal-title button")!);
    await click(profile);
    await click(document.querySelectorAll<HTMLButtonElement>(".account-options button")[1]);
    expect(document.querySelector("dialog[open] .settings-content")).toBeTruthy();
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .modal-title button")!);
    expect(document.querySelector("dialog[open]")).toBeNull();
    expect(selected()).toBe("Dev recent");
    expect(panel.isConnected && input.isConnected).toBe(true);
    expect(input.value).toBe("Keep this");
    expect(host.querySelector(".chat-sidebar")).toBeNull();
  });
  it.each([1440, 1199, 1000, 960, 959, 834, 768, 510, 390])("keeps the active chat mounted beside nonmodal Web details at %spx", async width => {
    await render(width);
    if(width<768)await click(member("艾拉"));
    const chat = host.querySelector(".chat-area")!;
    const session = selected();
    await click(width < 768 ? topbarDetail("展开") : titleButton("展开派派详情"));
    expect(document.querySelector("dialog[open]")).toBeNull();
    expect(document.documentElement.dataset.modalOpen).toBeUndefined();
    expect(host.querySelector(".bot-workspace > .bot-panel")).not.toBeNull();
    expect(Boolean(host.querySelector(".context-sidebar"))).toBe(width >= 960);
    expect(Boolean(host.querySelector(".phone-pai"))).toBe(width < 768);
    expect(host.querySelector(".bot-panel .tabs")).toBeNull();
    await click(chat as HTMLElement);
    expect(host.querySelector(".bot-panel")).not.toBeNull();
    await closeDetails();
    expect(host.querySelector(".chat-area")).toBe(chat);
    expect(selected()).toBe(session);
    expect(Boolean(host.querySelector(".context-sidebar"))).toBe(width >= 768);
  });
  it.each([false,true])("labels both new actions in narrow Pai details with desktop=%s", async desktop => {
    if(desktop) bridge.desktop = {isDesktop:true,hostname:"Mock desktop",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    const lang = desktop ? "en" : "zh";
    localStorage.setItem("skiff.language", lang);
    await render(desktop ? 624 : 390);
    await click(member(desktop ? "Ella" : "艾拉"));
    await click(desktop ? titleButton("Expand Pai Details") : topbarDetail("展开"));
    const panel = document.querySelector<HTMLElement>(".bot-panel")!;
    for(const label of desktop ? ["Add skills","Add connector"] : ["添加技能","添加连接器"]) {
      const add = panel.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
      expect(add.title).toBe(label);
      expect(add.querySelector("svg.lucide-plus[aria-hidden]")).not.toBeNull();
      expect(add.textContent).toBe(desktop ? "New" : "新建");
    }
  });
  it("restores the preferred sidebar after temporary folding and lets the list reclaim space", async () => {
    await render(834);
    await click(titleButton("收起左侧栏"));
    await openDetails();
    await closeDetails();
    expect(host.querySelector(".context-sidebar")).toBeNull();
    await openDetails();
    await click(titleButton("展开左侧栏"));
    expect(host.querySelector(".bot-panel")).toBeNull();
    expect(host.querySelector(".context-sidebar")).not.toBeNull();
  });
  it.each([1024,960,834,768,624])("keeps Electron details beside the chat until phone layout at %s", async width => {
    bridge.desktop = {isDesktop:true,hostname:"Mock desktop",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    await render(width);
    if(width<768)await click(member("艾拉"));
    expect(document.querySelector(".bot-panel")).toBeNull();
    await click(width < 768 ? topbarDetail("展开") : titleButton("展开派派详情"));
    expect(Boolean(document.querySelector("dialog.drawer-right[open] .bot-panel"))).toBe(width < 768);
    expect(Boolean(host.querySelector(".bot-workspace > .bot-panel"))).toBe(width >= 768);
    expect(Boolean(host.querySelector(".context-sidebar"))).toBe(width >= 960);
    await closeDetails();
    expect(document.querySelector(".bot-panel")).toBeNull();
  });
  it("shows only the highest sidebar status for both main and topic rows", async () => {
    await render();
    const update = async (patch: Partial<Session>, status: string | null, label: string | null) => {
      const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
      for (const s of fixture.sessions) {
        if (s.session_id === "Dev main" || s.session_id === "Dev recent") Object.assign(s, patch);
      }
      localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
      await act(async () => {
        window.dispatchEvent(new StorageEvent("storage", {key:"skiff.preview.v2"}));
        await vi.advanceTimersByTimeAsync(150);
      });
      for (const row of [member("开发派派"), findSession("开发派派","Dev recent")]) {
        const slot = row.querySelector(".sidebar-status-slot")!;
        expect(slot.children).toHaveLength(status ? 1 : 0);
        expect(slot.firstElementChild?.getAttribute("data-status") ?? null).toBe(status);
        expect(slot.getAttribute("aria-label")).toBe(label);
        expect(slot.getAttribute("title")).toBe(label);
        expect(slot.hasAttribute("aria-description")).toBe(false);
      }
    };
    await update({needs_you:true, status:"running", unread_count:2}, "attention", "需要你");
    await update({needs_you:false}, "running", "进行中");
    await update({status:"idle"}, "complete-unread", "完成（未读）");
    await update({needs_you:true}, "attention", "需要你");
    await update({unread_count:0}, "attention", "需要你");
    await update({status:"running"}, "attention", "需要你");
    await update({needs_you:false, unread_count:1}, "running", "进行中");
    await update({unread_count:0}, "running", "进行中");
    await update({status:"idle"}, null, null);
  });
  it("keeps independent sidebar marks and avatar panel status rings", async () => {
    vi.spyOn(document,"hasFocus").mockReturnValue(true);
    bridge.desktop = {isDesktop:true, hostname:"Mock desktop", runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    // Leave one row of each state in the four most recent topics.
    fixture.sessions.find((s: Session) => s.session_id === "Dev previous").last_message_at = new Date(Date.now()-96*hour).toISOString();
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(member("开发派派"));
    const states = [
      ["Dev running", "running", "进行中"],
      ["Dev needs you", "attention", "需要你"],
      ["Dev unread", "complete-unread", "完成（未读）"],
      ["Dev recent", "complete-read", ""],
    ];
    await openHistory();
    const details = (title: string) => titleButton("打开话题 "+title);
    const assertRing = (title: string, state: string, label: string) => {
      const slot = findSession("开发派派", title).querySelector(".sidebar-status-slot")!;
      if (state === "complete-read") {
        expect(slot.getAttribute("aria-hidden")).toBe("true");
        expect(slot.children).toHaveLength(0);
      } else {
        expect(slot.querySelector(".sidebar-status-mark")?.getAttribute("data-status")).toBe(state);
        expect(slot.getAttribute("aria-label")).toBe(label);
        expect(slot.getAttribute("title")).toBe(label);
      }
      {
        const entry=details(title);
        const ring = entry.querySelector(".session-status-ring")!;
        expect(entry.getAttribute("aria-description")).toBe(label || null);
        expect(ring.getAttribute("aria-hidden")).toBe("true");
        expect(ring.getAttribute("data-status")).toBe(label ? state : null);
      }
    };
    for (const [title, state, label] of states) assertRing(title,state,label);
    expect(details("Dev running").closest(".all-session-entry")?.textContent).not.toContain("重置为空闲");
    expect(details("Dev unread").hasAttribute("aria-current")).toBe(false);
    await click(details("Dev unread"));
    await act(async () => vi.advanceTimersByTimeAsync(100));
    await openHistory();
    expect(details("Dev unread").getAttribute("aria-current")).toBe("true");
    assertRing("Dev unread", "complete-read", "");
    expect(titleButton("新建会话")).toBeNull();
    expect(findSession("开发派派","新会话")).toBeUndefined();
    expect(details("新会话")).toBeNull();
  });
  it("centers the Pai without repeating identity or reserving a Main row", async()=>{
    await render();
    expect(host.querySelector(".chat-area > .compact-chat-heading .pai-motion")).toBeTruthy();
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(host.querySelector<HTMLTextAreaElement>(".composer textarea")?.placeholder).toBe("发消息");
    await click(member("开发派派"));
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(host.querySelector(".session-tab-close, .chat-inner .user-avatar, .assistant-message > .avatar")).toBeNull();
  });
  it("keeps drafts across avatar topic switches and replay without writing session changes", async () => {
    await render();
    const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await click(member("开发派派"));
    expect(host.querySelectorAll(".sidebar-session-row .lucide-hash").length).toBe(5);
    expect(findSession("开发派派","Dev needs you").textContent).toContain("需要你");
    await openHistory();
    await click(titleButton("打开话题 Dev previous"));
    await typeText(input(),"Keep this");
    const mutate=vi.spyOn(api,"mutate");
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(findSession("开发派派","Dev unread").querySelector('[data-status="complete-unread"]')).toBeTruthy();
    await click(member("研究员"));
    await click(member("开发派派"));
    await act(async()=>{window.dispatchEvent(new StorageEvent("storage",{key:"skiff.preview.v2"}));await vi.advanceTimersByTimeAsync(150);});
    await openHistory();
    await click(titleButton("打开话题 Dev previous"));
    expect(input().value).toBe("Keep this");
    expect(mutate).not.toHaveBeenCalled();
  });
  it("opens from the avatar, removes deleted sessions and members, and independently toggles both sidebars", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.workers = [];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(titleButton("收起左侧栏"));
    expect(host.querySelector(".context-sidebar")).toBeNull();
    expect(host.querySelector(".sidebar-folded")).not.toBeNull();
    await click(titleButton("展开左侧栏"));
    expect(host.querySelector(".context-sidebar")).not.toBeNull();
    await openDetails();
    expect(document.querySelector(".bot-panel")).not.toBeNull();
    await closeDetails();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev recent"));
    await openHistory();
    await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!);
    expect(selected()).toBe("Dev previous");
    await openHistory();
    expect(ownList("开发派派")?.querySelectorAll(".session-row")).toHaveLength(4);
    expect(document.querySelector(".chat-hub .all-sessions")).not.toBeNull();
    expect(document.querySelector('[aria-label="打开话题 Dev running"] [data-status="running"]')).toBeTruthy();
    await click(document.querySelector<HTMLButtonElement>('.all-session-row.selected .topic-more')!);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
    const confirm=document.querySelector(".storage-confirm")!;
    expect(confirm.textContent).toContain("Dev previous");
    expect(findSession("开发派派","Dev previous")).toBeDefined();
    await click(confirm.querySelector<HTMLButtonElement>("button.danger")!);
    expect(findSession("开发派派","Dev previous")).toBeUndefined();
    expect(selected()).not.toBe("Dev previous");
    if(document.querySelector(".chat-hub")) await closeHistory();
    await openDetails();
    await click(document.querySelector<HTMLButtonElement>('.bot-panel [aria-label="派派更多操作"]')!);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu button.danger")!);
    await typeText(document.querySelector<HTMLInputElement>(".member-delete-modal input")!, "我确认删除开发派派");
    await click(document.querySelector<HTMLButtonElement>(".member-delete-modal .modal-footer .danger")!);
    expect(document.querySelector("dialog[open]")?.textContent).toContain("已删除「开发派派」");
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(selected()).toBe("Secretary chat");
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .modal-footer button")!);
    await act(async () => vi.advanceTimersByTimeAsync(120));
    expect(document.querySelector("dialog[open]")).toBeNull();
  });
  it("resets desktop Pai details to Info when changing Pai or reopening the panel", async () => {
    bridge.desktop = {isDesktop:true, hostname:"Mock desktop", runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    await render();
    const profile = () => host.querySelector(".bot-panel .member-profile-heading strong")?.textContent;
    expect(profile()).toBe("艾拉");
    expect(host.querySelector(".bot-panel .tabs")).toBeNull();
    await click(findSession("开发派派", "Dev recent"));
    expect(profile()).toBe("开发派派");
    expect(host.querySelector(".session-tabs,.bot-panel .tabs")).toBeNull();
    await click(titleButton("收起派派详情"));
    await openDetails();
    expect(profile()).toBe("开发派派");
  });
  it("starts member details with Info, shows profile editing only there, and hides legacy internal skills", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const secretary = fixture.bots.find((b: {kind: string}) => b.kind === "secretary");
    fixture.skills.push({...fixture.skills[0],skill_id:"skill-bootstrap",name:"internal-only",builtin:true});
    secretary.skill_ids.push("skill-bootstrap","skill-docs");
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    const panel = await openDetails();
    expect(panel.firstElementChild?.className).toBe("panel-scroll");
    expect(panel.querySelector(".panel-title, .bot-identity")).toBeNull();
    expect(panel.querySelector(".panel-close")).toBeNull();
    expect(panel.querySelector(".tabs,.topic-filters")).toBeNull();
    expect(panel.querySelector('.member-avatar-button .avatar[data-variant="circle"]')).not.toBeNull();
    expect(host.querySelector('.sidebar-member-row .avatar[data-variant="transparent"] img')).not.toBeNull();
    await changeAvatar();
    expect(document.querySelector("dialog[open] iframe")?.getAttribute("sandbox")).toBe("allow-scripts");
    expect(document.querySelector(".pai-avatar-modal :is(.tabs, .avatar-picker)")).toBeNull();
    await click(document.querySelector<HTMLButtonElement>('dialog[open] button[aria-label="关闭"]')!);
    expect(panel.querySelector(".member-profile-heading strong")?.textContent).toBe(secretary.name);
    expect(panel.querySelector(".member-profile p")?.textContent).toBe(secretary.summary);
    expect(panel.querySelector(".memory-change")).toBeNull();
    expect(panel.querySelector("input,textarea")).toBeNull();
    expect(panel.textContent).not.toContain("基本信息");
    expect(panel.querySelector(".host-memory")).toBeNull(); // Preview has no reader.
    expect(panel.querySelector(".member-profile select")).toBeNull();
    expect(panel.querySelector(".primary.full-width, button[type=submit]")).toBeNull();
    expect(panel.textContent).not.toContain("internal-only");
    const removable = [...panel.querySelectorAll<HTMLButtonElement>(".compact-row button")];
    expect(removable).toHaveLength(1);
    expect(removable[0].textContent).toBe("");
    expect(removable[0].getAttribute("aria-label")).toBe("移除技能 技术文档");
    await click(removable[0]);
    expect(JSON.parse(localStorage.getItem("skiff.preview.v2")!).bots.find((b: {kind: string}) => b.kind === "secretary").skill_ids).toEqual([]);
    expect([...panel.querySelectorAll("h3")].some(h=>h.textContent?.includes("项目"))).toBe(false);
    expect(panel.textContent).not.toContain("删除派派");
    await openHistory();
    expect(panel.querySelector(".member-profile")).not.toBeNull();
    expect(panel.querySelector(".topic-filters")).toBeNull();
  });
  it.each(["darwin", "win32"])("preserves %s window controls and a single chat toolbar at 125% zoom", async platform => {
    const windows = platform === "win32";
    bridge.desktop = {isDesktop: true, hostname: "Local", runnerStatus: async () => ({running:false,configured:false}),
      windowChrome: {platform, immersive:true, titleBarHeight:44, controlsSide: windows ? "right" : "left",
        customWindowControls: windows, insetLeft: windows ? 0 : 80, insetRight:0}} as unknown as DesktopBridge;
    await render(624);
    await click(member("艾拉"));
    const titlebar = host.querySelector<HTMLElement>(".workspace-titlebar")!;
    expect(titlebar.style.getPropertyValue("--titlebar-inset-left")).toBe(windows ? "0px" : "80px");
    expect(titlebar.querySelectorAll(".window-controls button")).toHaveLength(windows ? 3 : 0);
    expect(titlebar.querySelector(".session-tabs")).toBeNull();
    expect(host.querySelector(".mobile-list-button")).not.toBeNull();
  });
  it.each([['left', 'darwin', 80, 0], ['right', 'win32', 0, 0]] as const)("reserves the %s window-controls inset and syncs resolved theme", async (side, platform, left, right) => {
    const setTitleBarTheme = vi.fn().mockResolvedValue(undefined);
    bridge.desktop = { isDesktop: true, hostname: "Local", runnerStatus: async () => ({running: false, configured: false}), windowChrome: {platform, immersive: true, titleBarHeight: 44, controlsSide: side, customWindowControls: platform === "win32", insetLeft: left, insetRight: right}, setTitleBarTheme } as unknown as DesktopBridge;
    await render();
    const titlebar = host.querySelector<HTMLElement>(".workspace-titlebar")!;
    expect(host.querySelector(".bot-workspace > .bot-panel")).not.toBeNull();
    expect(document.querySelector("dialog[open] .bot-panel")).toBeNull();
    expect(host.querySelector(".bot-panel .panel-close")).toBeNull();
    expect(titlebar.dataset.controlsSide).toBe(side);
    expect(titlebar.style.getPropertyValue("--titlebar-inset-left")).toBe(`${left}px`);
    expect(titlebar.style.getPropertyValue("--titlebar-inset-right")).toBe("");
    expect(titlebar.lastElementChild?.className).toBe("workspace-titlebar-center");
    expect(titlebar.querySelector(".workspace-titlebar-center")?.contains(titleButton("收起派派详情"))).toBe(true);
    expect(titlebar.querySelector(".session-tabs")).toBeNull();
    expect(titleButton("新建会话")).toBeNull();
    await click(titleButton("收起派派详情"));
    expect(titlebar.lastElementChild?.className).toBe("workspace-titlebar-center");
    expect(titlebar.lastElementChild?.contains(titleButton("展开派派详情"))).toBe(true);
    expect(titlebar.querySelector(".session-tabs")).toBeNull();
    expect(titleButton("新建会话")).toBeNull();
    expect(titlebar.style.getPropertyValue("--titlebar-inset-right")).toBe("");
    expect(setTitleBarTheme).toHaveBeenLastCalledWith("dark");
    await act(async () => { systemLight = true; themeListeners.forEach(fn => fn()); });
    expect(setTitleBarTheme).toHaveBeenLastCalledWith("light");
    await click(host.querySelector<HTMLButtonElement>('.account-button')!);
    const menu = document.querySelector<HTMLElement>(".popover:has(.account-options)")!;
    expect(menu.querySelector(".account-identity,.menu-divider,.lucide-chevron-right")).toBeNull();
    expect([...menu.querySelectorAll(".account-options button")].map(b=>b.textContent)).toEqual(["账号","设置"]);
    expect(menu.querySelector(".pai-engine-header, .cloud-storage")).toBeNull();
    await click([...menu.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent==="设置")!);
    await click(document.querySelector<HTMLButtonElement>('[data-detail="appearance"]')!);
    await click(document.querySelector<HTMLButtonElement>('.theme-options [value="light"]')!);
    expect(setTitleBarTheme).toHaveBeenLastCalledWith("light");
    await click(document.querySelector<HTMLButtonElement>('.theme-options [value="dark"]')!);
    expect(setTitleBarTheme).toHaveBeenLastCalledWith("dark");
    await act(async () => { themeListeners.forEach(fn => fn()); });
    expect(setTitleBarTheme).toHaveBeenLastCalledWith("dark");
  });
  it("keeps the CSS safety and ring contracts", () => {
    const css = readFileSync(stylesPath, "utf8");
    expect(css.match(/\.session-list\s*\{([^}]+)\}/)?.[1]).not.toContain("border-left");
    expect(css).not.toContain("--titlebar-safe-right");
    expect(css.match(/\.workspace-titlebar-leading\s*\{([^}]+)\}/)?.[1]).not.toContain("border-right: 1px solid var(--line)");
    for (const selector of ["bot-panel"]) {
      const rules = css.match(new RegExp(`\\.${selector}\\s*\\{([^}]+)\\}`))?.[1];
      expect(rules).toContain("width: var(--bot-panel-width)");
      expect(rules).not.toContain("border-left");
    }
    expect(css).toContain("-webkit-app-region: no-drag");
    expect(css).toContain("--status-running: #ffbf37");
    expect(css.match(/--status-running: #ffa000;/g)).toHaveLength(2);
    expect(css).toContain(".schedule-status.running { color: var(--status-running-text); }");
    expect(css).toContain("--status-attention: #ec777c");
    expect(css).toContain("--status-complete: #52bf78");
    expect(css).toContain("--status-complete-read: #8a8f98");
    expect(css.match(/--status-complete-read: #717782;/g)).toHaveLength(2); // explicit and system light
    expect(css).toContain(".session-status-ring.complete-unread { color: var(--status-complete); }");
    expect(css).toContain(".session-status-ring.running { animation: none; }");
    expect(css).toContain("--floating-bg: #ffffff");
    expect(css).toContain("--floating-blur: blur(16px)");
    expect(css).toContain(".popover, .login-language-menu, .modal {");
    expect(css.match(/\.all-session-row > \.session-row\s*\{([^}]+)\}/)?.[1]).toContain("padding: 8px 10px;");
    expect(css.match(/\.all-session-row > \.session-row\s*\{([^}]+)\}/)?.[1]).toContain("gap: 10px;");
  });
  it("keeps the rail dimensions consistent across desktop platforms", () => {
    const css = readFileSync(stylesPath, "utf8");
    expect(css).toContain("--rail-width: 60px;");
    expect(css).toContain("--titlebar-height: 44px;");
    expect(css).toContain("grid-template-columns: var(--rail-width) var(--sidebar-width) minmax(0, 1fr);");
    expect(css).toContain("grid-template-columns: var(--rail-width) minmax(0, 1fr);");
    expect(css).not.toMatch(/\.rail-button\.active::?before/);
  });
});

describe("session close and history", () => {
  const history = (title: string) => document.querySelector<HTMLButtonElement>(`.chat-hub button[aria-label="打开话题 ${title}"]`)!;
  const menu = (title:string)=>click(history(title).closest(".all-session-row")!.querySelector<HTMLButtonElement>(".topic-more")!);
  const remove = async (title:string) => {
    await menu(title);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
  };
  const filter = ()=>click(document.querySelector<HTMLButtonElement>(".archive-toggle")!);
  const settle = ()=>act(async()=>vi.advanceTimersByTimeAsync(120));
  const dialog = () => document.querySelector<HTMLDialogElement>("dialog.storage-confirm[open]");
  const dialogButton = (name: string) => [...dialog()!.querySelectorAll("button")].find(b => b.textContent === name)!;
  async function reload() {
    act(() => root.unmount());
    root = createRoot(host);
    await render();
  }
  async function updateSecretary(patch: Partial<Session>) {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    Object.assign(fixture.sessions.find((s: Session) => s.session_id === "Secretary chat"), patch);
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await act(async () => {
      window.dispatchEvent(new StorageEvent("storage", { key: "skiff.preview.v2" }));
      await vi.advanceTimersByTimeAsync(100);
    });
  }
  it("keeps external messages with their source in Main and excludes old inbound sessions", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const main=fixture.sessions.find((s:Session)=>s.session_id==="Secretary chat");
    main.messages=[{message_id:"external",role:"user",content:"Inbound",source:{kind:"forward",channel:"wechat"},created_at:main.updated_at}];
    fixture.sessions.push({...main,is_main:false,session_id:"old",title:"Inbound chat",connector_kind:"wechat",connector_id:"support"});
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    expect(host.querySelector('[data-message-id="external"]')?.textContent).toContain("来自企业微信");
    expect(ownList("艾拉")).toBeNull();
    await openHistory();
    expect(history("Inbound chat")).toBeNull();
    await filter();
    expect(history("Inbound chat")).toBeNull();
    await reload();
    expect(selected()).toBe("Secretary chat");
    expect(storedSessions().find(s=>s.session_id==="old")?.closed_at).toBeFalsy();
  });
  it("retains the current topic and draft when archive fails", async () => {
    await render();
    await click(findSession("开发派派","Dev recent"));
    const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input,"Stay here");
    vi.spyOn(api.topics!,"change").mockRejectedValueOnce(new Error("Network unavailable"));
    await openHistory();
    await menu("Dev recent");
    await click(document.querySelectorAll<HTMLButtonElement>(".agent-menu .edit-title-action")[1]);
    expect(document.querySelector(".agent-menu [role=alert]")?.textContent).toContain("重试");
    expect(selected()).toBe("Dev recent");
    expect(input.isConnected).toBe(true);
    expect(input.value).toBe("Stay here");
    expect(storedSessions().find(s=>s.title==="Dev recent")?.closed_at).toBeFalsy();
  });
  it("protects Main and keeps archive read-only until explicit reactivation without losing drafts", async () => {
    await render();
    const mutate = vi.spyOn(api, "mutate");
    const writes = vi.spyOn(localStorage, "setItem");
    const original=(await api.load()).sessions.map(s=>s.session_id).sort();
    const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    expect(host.querySelector(".workspace-titlebar .session-more,.session-tab-close,.sidebar-compose,[aria-label=新建会话]")).toBeNull();
    await typeText(input(),"Main draft");
    const panel = await openHistory();
    expect(history("Secretary chat")).toBeNull();
    expect(panel.textContent).not.toContain("全部会话");
    expect(panel.querySelector("[aria-label='新建普通会话']")).toBeNull();
    expect(panel.querySelector(".new-topic")).not.toBeNull();
    await closeHistory();
    await click(findSession("开发派派","Dev recent"));
    await typeText(input(),"Topic draft");
    await openHistory();
    await menu("Dev recent");
    await click(document.querySelectorAll<HTMLButtonElement>(".agent-menu .edit-title-action")[1]);
    await settle();
    expect(selected()).toBe("Dev main");
    expect(input().value).not.toBe("Topic draft");
    expect(history("Dev recent")).toBeNull();
    expect(host.querySelector('.sidebar-session-row[title="Dev recent"]')).toBeNull();
    expect(findSession("开发派派","Dev running")).toBeTruthy();
    expect(storedSessions().map(s=>s.session_id).sort()).toEqual(original);
    expect(mutate).not.toHaveBeenCalledWith({type:"session.delete",session_id:"Dev recent"});
    expect(writes.mock.calls.every(([key]) => !key.includes("collapsed-session"))).toBe(true);
    await click(member("艾拉"));
    expect(input().value).toBe("Main draft");
    await click(member("开发派派"));
    await openHistory();
    await filter();
    await click(history("Dev recent"));
    expect(host.querySelector(".topic-archived")).not.toBeNull();
    expect(input()).toBeNull();
    await openHistory();await filter();
    await menu("Dev recent");
    expect(document.querySelector(".agent-menu .danger, .agent-menu .lucide-pencil")).toBeNull();
    await click(document.querySelector<HTMLButtonElement>(".agent-menu .edit-title-action")!);
    await settle();
    expect(input().value).toBe("Topic draft");
    expect(findSession("开发派派","Dev recent")).toBeTruthy();
    await reload();
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(selected()).toBe("Secretary chat");
  });
  it.each([
    ["new message", {last_message_at: new Date(Date.now() + hour).toISOString()}],
    ["unread", {unread_count: 1}],
    ["running", {status: "running"}],
    ["needs you", {needs_you: true}],
  ] as [string, Partial<Session>][]) ("updates Main without adding a duplicate row or stealing focus on %s", async (_, patch) => {
    await render();
    await click(findSession("开发派派","Dev recent"));
    await updateSecretary(patch);
    expect(selected()).toBe("Dev recent");
    expect(ownList("艾拉")).toBeNull();
    if(patch.unread_count || patch.needs_you || patch.status)
      expect(member("艾拉").querySelector(".sidebar-status-mark")).toBeTruthy();
    expect(host.querySelector(".session-tabs")).toBeNull();
    await reload();
    expect(ownList("艾拉")).toBeNull();
    expect(selected()).toBe("Secretary chat");
  });
  it.each([["Dev unread", "有未读消息"], ["Dev running", "进行中"], ["Dev needs you", "需要你确认"]])("leaves %s intact on topic switches", async (title, stateLabel) => {
    await render();
    await click(member("开发派派"));
    await openHistory();
    await click(history(title));
    expect(selected()).toBe(title);
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    await openHistory();
    expect(history(title)).not.toBeNull();
    expect(storedSessions().some(s=>s.title===title && !s.closed_at)).toBe(true);
    await remove(title);
    expect(dialog()?.textContent).toContain(stateLabel);
    await click(dialogButton("取消"));
    expect(history(title)).not.toBeNull();
  });
  it.each([["Dev unread", "有未读消息"], ["Dev running", "进行中"], ["Dev needs you", "需要你确认"]])("confirms deleting %s from history", async (title, stateLabel) => {
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev recent"));
    await openHistory();
    await remove(title);
    expect(dialog()?.textContent).toContain(stateLabel);
    await click(dialogButton("取消"));
    expect(history(title)).not.toBeNull();
    await remove(title);
    await click(dialogButton("删除话题"));
    expect(storedSessions().some(s => s.title === title)).toBe(false);
  });
  it("lists every concurrent attention state in delete confirmations", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    Object.assign(fixture.sessions.find((s: Session) => s.session_id === "Dev unread"), {status: "running", needs_you: true});
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev unread"));
    await click(findSession("开发派派", "Dev recent"));
    expect(titleButton("关闭会话 Dev unread")).toBeNull();
    await openHistory();
    await remove("Dev unread");
    for (const status of ["有未读消息", "进行中", "需要你确认"]) expect(dialog()?.textContent).toContain(status);
  });
});

describe("composer toolbar", () => {
  it("keeps the topic title and order while typing a draft", async () => {
    await render();
    await click(host.querySelector<HTMLButtonElement>('.sidebar-session-row[title="Dev recent"]')!);
    const field = host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    const title = () => host.querySelector(".sidebar-session-row.selected .session-name")?.textContent;
    await typeText(field, "你");
    expect(title()).toBe("Dev recent");
    const parse = vi.spyOn(Date, "parse");
    try {
      await typeText(field, "你好  派派");
      expect(field.value).toBe("你好  派派");
      expect(title()).toBe("Dev recent");
      expect(parse).not.toHaveBeenCalled();
    } finally { parse.mockRestore(); }
    await typeText(field, " ");
    expect(title()).toBe("Dev recent");
    expect(host.querySelector<HTMLButtonElement>(".send-button")?.disabled).toBe(true);
  });

  it("filters mentions at the caret and lets selection consume Enter and Tab", async () => {
    await render();
    const field = host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    const choices = () => host.querySelectorAll(".mention-panel [role=option]");
    const key = (key: string) => act(async () => {
      const event = new KeyboardEvent("keydown", {key, bubbles: true, cancelable: true});
      field.dispatchEvent(event);
      expect(event.defaultPrevented).toBe(true);
    });
    const count = host.querySelectorAll(".user-message").length;
    await act(async () => field.focus());
    for (const value of ["user@163.example.test", "foo@bar", "问@开", "@开 ", "@\n", "@zzzzzz", ""]) {
      await typeText(field, value);
      expect(choices()).toHaveLength(0);
    }
    await typeText(field, "@开");
    await typeText(field, "@");
    expect(choices()).toHaveLength(0);
    await typeText(field, "");
    await typeText(field, "@");
    expect(choices().length).toBeGreaterThan(1);
    await key("ArrowDown");
    expect(choices()[1].getAttribute("aria-selected")).toBe("true");
    await key("ArrowUp");
    await key("Escape");
    expect(choices()).toHaveLength(0);
    for (const [value, select] of [["先通知，@ORANGE","Tab"], ["帮我问 @开","Enter"]]) {
      await typeText(field, value);
      expect(choices()).toHaveLength(1);
      await key(select);
      expect(field.value).toBe(value.split("@")[0] + "@开发派派 ");
      expect(field.selectionStart).toBe(field.value.length);
      expect(choices()).toHaveLength(0);
      expect(host.querySelectorAll(".user-message")).toHaveLength(count);
    }
  });

  it("exposes only attachment and send for both Ella and another Pai", async () => {
    await render();
    const verify = () => {
      const bar = host.querySelector(".composer-bar")!;
      expect(bar.querySelector('[data-testid="composer-model-status"]')).toBeNull();
      expect(bar.textContent).not.toMatch(/Enter|Shift\+Enter/);
      expect(bar.querySelector(".key-hint")).toBeNull();
      expect([...bar.querySelectorAll("button")].map(b => b.getAttribute("aria-label"))).toEqual(["添加附件", "发送消息"]);
      expect(host.querySelector(".composer")?.textContent).not.toMatch(/普通对话|准备执行任务/);
    };
    verify();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev recent"));
    verify();
    const css = readFileSync(stylesPath, "utf8");
    expect(css.match(/\.composer-bar\s*\{([^}]+)\}/)?.[1]).toContain("minmax(0, 1fr)");
    expect(css).not.toContain(".key-hint");
  });
  it("hides historical switch markers and member chat configuration without changing the cached history", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const chat = fixture.sessions[0];
    chat.messages = [
      {message_id:"prior-message",role:"user",content:"Previous chat",created_at:new Date().toISOString()},
      {message_id:"old-switch",role:"system",content:"Historical switch",created_at:new Date().toISOString(),engine_switch:{from_engine:"codex",to_engine:"agy",to_model:"agy/standard"}},
      {message_id:"other-system",role:"system",content:"Other system message",created_at:new Date().toISOString()},
    ];
    chat.chat_engine = "agy";
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    expect(host.textContent).toContain("Previous chat");
    expect(host.textContent).toContain("Other system message");
    expect(host.textContent).not.toContain("Historical switch");
    expect(host.querySelector('[data-message-id="old-switch"]')).toBeNull();
    await openDetails();
    expect(document.querySelector(".bot-panel .host-choice")!.getAttribute("aria-label")).toMatch(/codex/i);
    expect((await api.load()).sessions.find(s=>s.session_id===chat.session_id)?.messages).toEqual(chat.messages);
  });
  it("surfaces a safe platform-unavailable error and keeps the draft", async () => {
    await render();
    const send = vi.spyOn(api, "send").mockRejectedValueOnce(new RemoteRequestError(
      "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员",409,undefined,"SESSION_ENGINE_UNAVAILABLE",
    ));
    const input = host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input, "Please keep this draft");
    await click(host.querySelector<HTMLButtonElement>(".send-button")!);
    expect(send).toHaveBeenCalledTimes(1);
    expect(input.value).toBe("Please keep this draft");
    expect(document.body.textContent).toContain("设备上的对话智能体暂不可用，请检查登录状态。");
    expect(document.body.textContent).not.toContain("在派派信息中选择");
  });
  it("sends text as plain chat even when the message asks to execute a task", async () => {
    await render();
    const snapshot = await api.load();
    const send = vi.spyOn(api, "send").mockResolvedValue(snapshot);
    await typeText(host.querySelector<HTMLTextAreaElement>(".composer textarea")!, "帮我执行任务");
    await click(host.querySelector<HTMLButtonElement>(".send-button")!);
    expect(send).toHaveBeenCalledWith(expect.objectContaining({content: "帮我执行任务", dispatch: false}), expect.any(Function));
  });
});

describe("member profile autosave and skill picker", () => {
  const currentMember = () => JSON.parse(localStorage.getItem("skiff.preview.v2")!).bots.find((b: {kind: string}) => b.kind === "secretary");
  async function edit(element: HTMLInputElement | HTMLTextAreaElement, value: string, blur = false) {
    await typeText(element, value);
    if (blur) await act(async () => element.dispatchEvent(new FocusEvent("focusout", {bubbles: true})));
  }
  async function info() {
    await render();
    return openDetails();
  }
  it("edits Pai info directly with the same dialogs, including a missing summary", async () => {
    const panel = await info();
    const mutate = vi.spyOn(api,"mutate");
    const direct = (label:string) => panel.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
    await click(direct("更换头像"));
    expect(document.querySelector(".pai-avatar-modal iframe")).not.toBeNull();
    await click(document.querySelector<HTMLButtonElement>('dialog[open] button[aria-label="关闭"]')!);
    await click(direct("修改名称"));
    await edit(document.querySelector<HTMLInputElement>(".modal[open] input")!,"未保存");
    await click(document.querySelector<HTMLButtonElement>(".modal[open] .modal-footer .secondary")!);
    expect(mutate).not.toHaveBeenCalled();
    for(const value of ["","整理资料"]){
      await click(direct(value?"添加简介":"编辑简介"));
      await edit(document.querySelector<HTMLTextAreaElement>(".modal[open] textarea")!,value);
      await click(document.querySelector<HTMLButtonElement>(".modal[open] button[type=submit]")!);
      expect(mutate.mock.calls.at(-1)?.[0]).toMatchObject({type:"bot.profile",patch:{summary:value}});
      expect(currentMember().summary||"").toBe(value);
    }
  });
  it("uses read-only fields, validates and saves profile patches in centered dialogs", async () => {
    const panel = await info();
    const mutate = vi.spyOn(api, "mutate");
    const more = () => panel.querySelector<HTMLButtonElement>('[aria-label="派派更多操作"]')!;
    const dialog = () => [...document.querySelectorAll<HTMLDialogElement>(".modal[open]")].at(-1)!;
    const open = async (title: string) => {
      await click(more());
      expect(document.querySelector(".agent-menu button.danger")).not.toBeNull();
      await click([...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")].find(b=>b.textContent===title)!);
    };
    expect(panel.querySelector("input,textarea")).toBeNull();
    await open("修改名称");
    const input = dialog().querySelector<HTMLInputElement>("input")!;
    await edit(input,"");
    await click(dialog().querySelector<HTMLButtonElement>("button[type=submit]")!);
    expect(dialog().querySelector("[role=alert]")).not.toBeNull();
    expect(mutate).not.toHaveBeenCalled();
    await edit(input,"新秘书");
    await click(dialog().querySelector<HTMLButtonElement>("button[type=submit]")!);
    await open("编辑简介");
    await edit(dialog().querySelector<HTMLTextAreaElement>("textarea")!,"跟进计划与进度");
    await click(dialog().querySelector<HTMLButtonElement>("button[type=submit]")!);
    expect(currentMember()).toMatchObject({name:"新秘书",summary:"跟进计划与进度"});
    expect(mutate.mock.calls.filter(([action])=>action.type==="bot.profile")).toHaveLength(2);
    expect(panel.querySelector("input,textarea")).toBeNull();
  });
  it("cancels editing without saving", async () => {
    const panel = await info();
    await click(panel.querySelector<HTMLButtonElement>('[aria-label="派派更多操作"]')!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")].find(b=>b.textContent==="修改名称")!);
    await edit(document.querySelector<HTMLInputElement>(".modal[open] input")!,"新秘书");
    await click(document.querySelector<HTMLButtonElement>(".modal[open] .modal-footer .secondary")!);
    expect(currentMember().name).not.toBe("新秘书");
  });
  it("does not write an untouched profile field back after another client changed it",async()=>{
    let refresh!:()=>void;
    vi.spyOn(api as Required<SkiffApi>,"subscribe").mockImplementation(async (_user,_signal,listener)=>{refresh=listener;});
    const panel=await info();
    await click(panel.querySelector<HTMLButtonElement>('[aria-label="派派更多操作"]')!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".agent-menu button")].find(b=>b.textContent==="编辑简介")!);
    await api.mutate({type:"bot.profile",bot_id:currentMember().bot_id,patch:{summary:"Other device"}});
    const mutate=vi.spyOn(api,"mutate");
    await act(async()=>{refresh();await vi.advanceTimersByTimeAsync(200);});
    expect(panel.querySelector(".member-profile p")?.textContent).toBe("Other device");
    await click(document.querySelector<HTMLButtonElement>(".modal[open] button[type=submit]")!);
    expect(mutate).not.toHaveBeenCalled();
    expect(currentMember().summary).toBe("Other device");
  });
  it("reads partial skill writes back and lets the owner undo a committed change before retry",async()=>{
    const panel=await info();
    await click(panel.querySelector<HTMLButtonElement>(".member-skill-add")!);
    const modal=document.querySelector(".skill-picker-modal")!;
    const boxes=modal.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    await click(boxes[0]);
    await click(boxes[1]);
    const original=api.mutate.bind(api);
    const mutate=vi.spyOn(api,"mutate").mockImplementationOnce(async()=>{
      await original({type:"bot.save",bot_id:currentMember().bot_id,patch:{add:["skill-review"],remove:[]}});
      throw Error("second write failed");
    });
    const submit=modal.querySelector<HTMLButtonElement>(".primary")!;
    await click(submit);
    expect(panel.querySelector(".compact-row")?.textContent).toContain("代码审查");
    expect(boxes[0].checked && boxes[1].checked).toBe(true);
    await click(boxes[0]);
    await click(submit);
    expect(mutate).toHaveBeenLastCalledWith({type:"bot.save",bot_id:currentMember().bot_id,patch:{add:["skill-docs"],remove:["skill-review"]}});
    expect(currentMember().skill_ids).toEqual(["skill-docs"]);
    expect(modal.isConnected).toBe(false);
  });
  it("drops queued removals and late feedback after switching Pai",async()=>{
    await render();
    await click(findSession("开发派派","Dev recent"));
    const panel=await openDetails();
    const remove=panel.querySelectorAll<HTMLButtonElement>(".compact-row button");
    let release!:()=>void;
    const pending=new Promise<void>(resolve=>{release=resolve;});
    const original=api.mutate.bind(api);
    const mutate=vi.spyOn(api,"mutate").mockImplementation(async action=>{
      if(action.type==="bot.save")await pending;
      return original(action);
    });
    await click(remove[0]);
    await click(remove[1]);
    await click(member("艾拉"));
    expect(panel.isConnected).toBe(false);
    await act(async()=>release());
    expect(mutate.mock.calls.map(([action])=>action).filter(action=>action.type==="bot.save")).toEqual([
      {type:"bot.save",bot_id:"bot-orange",patch:{add:[],remove:["skill-review"]}},
    ]);
    expect(currentMember().skill_ids).toEqual([]);
    expect(document.querySelector(".toast-stack")?.textContent??"").not.toContain("派派技能");
  });
  it("only offers connector binding after an empty list is confirmed on reconnect", async () => {
    let fail!: () => void;
    vi.spyOn(api, "listBotConnectors").mockImplementationOnce(() => new Promise((_, reject) => {
      fail = () => reject(new RemoteRequestError("Unavailable", 502));
    })).mockResolvedValueOnce([]);
    const panel = await info();
    const add = () => panel.querySelector('[aria-label="添加连接器"]');
    expect(panel.textContent).toContain("加载中…");
    expect(add()).toBeNull();
    await act(async () => fail());
    expect(panel.querySelector('[role="alert"]')).toBeNull();
    expect(add()).toBeNull();
    await act(async () => window.dispatchEvent(new Event("online")));
    expect(add()?.textContent).toBe("新建");
    const online = vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    await act(async () => window.dispatchEvent(new Event("offline")));
    expect([...panel.querySelectorAll(".section-heading")].map(row => row.textContent)).toEqual(["技能离线","连接器离线"]);
    expect(panel.querySelector(".section-heading button")).toBeNull();
    const actions=panel.querySelectorAll<HTMLButtonElement>(".member-profile :is(.info-edit,.member-avatar-button,[aria-haspopup=menu])");
    expect(actions).toHaveLength(4);
    for(const button of actions)expect(button.disabled).toBe(true);
    expect(titleButton("收起派派详情").disabled).toBe(false);
    online.mockReturnValue(true);
    await act(async () => window.dispatchEvent(new Event("online")));
    expect(add()?.textContent).toBe("新建");
  });

  it("shows six skills before expanding and preserves bindings when folding again", async () => {
    const data = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    data.skills = Array.from({length: 8}, (_, i) => ({...data.skills[0], skill_id: "skill-" + i, name: "技能 " + i}));
    const ids = data.skills.map((skill: {skill_id: string}) => skill.skill_id);
    data.bots.find((bot: {kind: string}) => bot.kind === "secretary").skill_ids = ids;
    localStorage.setItem("skiff.preview.v2", JSON.stringify(data));
    const panel = await info();
    const rows = () => panel.querySelectorAll(".compact-row .member-remove");
    const toggle = panel.querySelector<HTMLButtonElement>(".section .info-fold")!;
    expect(rows()).toHaveLength(6);
    expect(toggle.textContent).toContain("展开其余 2 项");
    await click(toggle);
    expect(rows()).toHaveLength(8);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    await click(toggle);
    expect(rows()).toHaveLength(6);
    expect(currentMember().skill_ids).toEqual(ids);
  });

  it("opens an empty skill picker without bindings and skips unchanged saves", async () => {
    const data = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    delete data.bots.find((bot: {kind: string}) => bot.kind === "secretary").skill_ids;
    localStorage.setItem("skiff.preview.v2", JSON.stringify({...data, skills: []}));
    const panel = await info();
    const mutate = vi.spyOn(api, "mutate");
    expect(panel.querySelector(".section-empty")).toBeNull();
    expect(panel.querySelector('[aria-label="添加技能"]')?.textContent).toBe("新建");
    expect(panel.querySelector('[aria-label="添加连接器"]')?.textContent).toBe("新建");
    await click(panel.querySelector<HTMLButtonElement>('[aria-label="添加技能"]')!);
    const picker = document.querySelector<HTMLDialogElement>("dialog.skill-picker-modal[open]")!;
    expect(picker.textContent).toContain("未找到匹配的技能");
    await click(picker.querySelector<HTMLButtonElement>(".modal-footer .primary")!);
    expect(picker.isConnected).toBe(false);
    expect(panel.isConnected).toBe(true);
    expect(mutate).not.toHaveBeenCalled();
    expect(document.querySelector(".toast")).toBeNull();
  });

  it("keeps the selection and live toast on failure, retry and immediate reopen with legacy data", async () => {
    const data = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    data.bots.find((bot: {kind: string}) => bot.kind === "secretary").skill_ids = null;
    data.skills = [null, {...data.skills[0], name: null, description: {}, tags: [null, "QA", {}], slug: 42}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(data));
    const panel = await info();
    const add = panel.querySelector<HTMLButtonElement>('[aria-label="添加技能"]')!;
    const picker = () => document.querySelector<HTMLDialogElement>("dialog.skill-picker-modal[open]")!;
    const checkbox = () => picker().querySelector<HTMLInputElement>('input[type="checkbox"]')!;
    const save = () => picker().querySelector<HTMLButtonElement>(".modal-footer .primary")!;
    const mutate = vi.spyOn(api, "mutate").mockRejectedValueOnce(new Error("fixture failure"));
    await click(add);
    await edit(picker().querySelector<HTMLInputElement>('input[type="search"]')!, "qa");
    expect(checkbox().getAttribute("aria-label")).toBe("未命名技能");
    await click(checkbox());
    await click(save());
    expect(checkbox().checked).toBe(true);
    expect(save().disabled).toBe(false);
    expect(picker().querySelector(".toast [role=alert]")?.textContent).toBe("派派技能保存失败，请重试。");
    const stack = picker().querySelector(".toast-stack")!;
    await click(save());
    expect(picker()).toBeNull();
    expect(currentMember().skill_ids).toEqual(["skill-review"]);
    expect(stack.isConnected).toBe(true);
    expect(stack.querySelector("[role=status]")?.textContent).toBe("派派技能已更新");
    await click(add);
    expect(picker().contains(stack)).toBe(true);
    expect(checkbox().checked).toBe(true);
    await click(save());
    expect(mutate).toHaveBeenCalledTimes(2);
    expect(panel.isConnected && stack.isConnected).toBe(true);
  });

  it("searches name, description and tags, batch saves checked skills, and never shows internal skills", async () => {
    const panel = await info();
    const add = panel.querySelector<HTMLButtonElement>('.section-heading [aria-label="添加技能"]')!;
    const mutate = vi.spyOn(api, "mutate");
    const picker = () => document.querySelector<HTMLDialogElement>("dialog.skill-picker-modal[open]")!;
    const option = (name: string) => picker().querySelector<HTMLInputElement>(`input[aria-label="${name}"]`)!;
    const save = () => picker().querySelector<HTMLButtonElement>(".modal-footer .primary")!;
    await click(add);
    expect(option("internal-only")).toBeNull();
    const search = picker().querySelector<HTMLInputElement>('input[type="search"]')!;
    expect(search.placeholder).toBe("搜索技能名称、简介或标签");
    await edit(search, "审查");
    expect(option("代码审查")).not.toBeNull();
    expect(option("技术文档")).toBeNull();
    await edit(search, "通用");
    expect(option("技术文档")).not.toBeNull();
    expect(option("代码审查")).toBeNull();
    await edit(search, "代码审查");
    expect(picker().querySelectorAll('input[type=checkbox]')).toHaveLength(1);
    await click(option("代码审查"));
    await edit(search, "技术说明");
    expect(picker().querySelectorAll('input[type=checkbox]')).toHaveLength(1);
    await click(option("技术文档"));
    await edit(search, "");
    expect(option("代码审查").checked).toBe(true);
    expect(option("技术文档").checked).toBe(true);
    await click(save());
    expect(picker()).toBeNull();
    expect(currentMember().skill_ids).toEqual(["skill-review", "skill-docs"]);
    expect(document.querySelector(".toast-stack [role=status]")?.textContent).toBe("派派技能已更新");
    expect(panel.isConnected).toBe(true);
    expect(mutate.mock.calls.filter(([action]) => action.type === "bot.save")).toHaveLength(1);
    await click(add);
    expect(option("代码审查").checked).toBe(true);
    await click(save());
    expect(picker()).toBeNull();
    expect(mutate.mock.calls.filter(([action]) => action.type === "bot.save")).toHaveLength(1);
    await click(add);
    await click(option("代码审查"));
    mutate.mockRejectedValueOnce(new Error("fixture failure"));
    await click(save());
    expect(picker()).not.toBeNull();
    expect(picker().querySelector(".toast [role=alert]")?.textContent).toContain("保存失败");
    expect(option("代码审查").checked).toBe(false);
  });
});

describe("personal skill library and recommendations", () => {
  const designName = "PaiCo设计风格";
  const dialog = () => document.querySelector<HTMLDialogElement>("dialog.add-skill-modal[open]")!;
  const row = (name: string) => [...dialog().querySelectorAll<HTMLElement>(".recommended-row")].find(r=>r.querySelector(".recommended-name")?.textContent===name)!;
  const skillRow = (name: string) => [...host.querySelectorAll<HTMLButtonElement>(".context-sidebar .list-row")].find(b=>b.querySelector("strong")?.textContent===name)!;
  const menu = () => document.querySelector<HTMLElement>(".skill-menu");
  const detail = () => host.querySelector<HTMLElement>(".skill-detail")!;
  const editSkill = async () => {
    await click(titleButton("技能更多操作"));
    expect([...menu()!.querySelectorAll("button")].map(b=>b.textContent)).toEqual(["编辑","删除"]);
    await click(menu()!.querySelector<HTMLButtonElement>("button")!);
  };
  const tags = () => [...detail().querySelectorAll(".skill-tags .skill-tag")].map(el=>el.textContent);

  it("reads Markdown and reference files without inputs, edits normalized tags, cancels, and resets when selecting a different skill", async()=>{
    const copied = await api.installRecommendedSkill("recommended-paico-design");
    await api.mutate({type:"skill.save",skill:{...copied,content:"# 阅读指南\n\n## 步骤\n\n- [x] 检查主题\n- `UI`\n\n> 先验证再提交。\n\n```text\nexample\n```"}});
    await render();
    await click(titleButton("技能"));
    await click(skillRow(designName));
    expect(detail().querySelector(".detail-title-row h1")?.textContent).toBe(designName);
    expect(detail().querySelectorAll("input,textarea")).toHaveLength(0);
    expect(detail().querySelector(".eyebrow,.metadata")).toBeNull();
    expect(detail().textContent).not.toMatch(/技能 · V|个派派使用中|推荐角色/);
    expect(detail().querySelector(".skill-title-row")?.nextElementSibling?.className).toBe("skill-tags");
    expect(tags()).toEqual(["设计","UI","通用"]);
    expect(detail().querySelector(".skill-document .markdown h2")?.textContent).toBe("步骤");
    expect(detail().querySelector(".markdown blockquote")?.textContent).toContain("先验证再提交");
    expect(detail().querySelector(".markdown pre")?.textContent).toContain("example");
    expect(detail().querySelector(".markdown-task-mark")).not.toBeNull();
    const reference = detail().querySelector<HTMLButtonElement>(".skill-reference-row")!;
    await click(reference);
    expect(reference.getAttribute("aria-expanded")).toBe("true");
    expect(detail().querySelector(".skill-reference-content .markdown")?.textContent).toContain("layout.md");
    expect(detail().querySelector(".skill-reference-content .markdown")?.textContent).toContain("深浅主题");
    expect(detail().querySelectorAll("input,textarea")).toHaveLength(0);
    await click(reference);
    expect(detail().querySelector(".skill-reference-content")).toBeNull();

    // The shared popover dismisses on Escape and outside clicks.
    await click(titleButton("技能更多操作"));
    await act(async()=>document.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",bubbles:true})));
    expect(menu()).toBeNull();
    await click(titleButton("技能更多操作"));
    await act(async()=>detail().dispatchEvent(new Event("pointerdown",{bubbles:true})));
    expect(menu()).toBeNull();

    await editSkill();
    expect(detail().querySelector(".node-more")).toBeNull();
    expect(detail().textContent).not.toContain("推荐角色");
    const tagInput = () => [...detail().querySelectorAll<HTMLLabelElement>("label.field")].find(l=>l.textContent?.includes("标签"))!.querySelector("input")!;
    await typeText(tagInput(),"设计，UI, 测试 , UI");
    expect(tagInput().value).toBe("设计，UI, 测试 , UI");
    await click(detail().querySelector<HTMLButtonElement>("form .primary")!);
    expect(detail().querySelectorAll("input,textarea")).toHaveLength(0);
    expect(tags()).toEqual(["设计","UI","测试"]);
    expect((await api.load()).skills.find(s=>s.skill_id===copied.skill_id)).toMatchObject({tags:["设计","UI","测试"],recommended_roles:copied.recommended_roles});
    await editSkill();
    await typeText(tagInput(),"not saved");
    await click(detail().querySelector<HTMLButtonElement>("form .secondary")!);
    expect(tags()).toEqual(["设计","UI","测试"]);
    await editSkill();
    expect(tagInput().value).toBe("设计, UI, 测试");
    await typeText(tagInput(),"unsaved");
    await click(skillRow("技术文档"));
    expect(detail().querySelector(".detail-title-row h1")?.textContent).toBe("技术文档");
    expect(detail().querySelectorAll("input,textarea")).toHaveLength(0);
    await click(skillRow(designName));
    expect(tags()).toEqual(["设计","UI","测试"]);
    await click(titleButton("技能更多操作"));
    await click(menu()!.querySelector<HTMLButtonElement>("button.danger")!);
    expect(document.querySelector("dialog[open]")?.textContent).toContain("删除技能？");
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .danger")!);
    expect((await api.load()).skills.some(s=>s.skill_id===copied.skill_id)).toBe(false);
  });

  it("shows a source link, no empty tags or introduction, and handles binary or failed reference previews", async()=>{
    const fixture=previewSeed();
    fixture.skills[0]={...fixture.skills[0],tags:[],description:"",source_type:"link",source_ref:"https://example.test/SKILL.md",references:[
      {path:"scripts/test.bin",size:3,content_hash:"binary"},
      {path:"references/unavailable.md",size:1,content_hash:"error"},
    ],reference_count:2};
    Object.assign(fixture.skills[0],{scope:"worker"});
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    vi.spyOn(api as SkiffApi & Required<Pick<SkiffApi,"skillReferenceContent">>,"skillReferenceContent").mockResolvedValueOnce(null).mockRejectedValueOnce(Error("offline"));
    await render();
    await click(titleButton("技能"));
    await click(skillRow("代码审查"));
    expect(detail().textContent).toContain("适用范围：设备执行");
    expect(detail().querySelector(".skill-tags,.skill-description")).toBeNull();
    expect(detail().querySelector(".skill-source")?.getAttribute("href")).toBe("https://example.test/SKILL.md");
    const references=detail().querySelectorAll<HTMLButtonElement>(".skill-reference-row");
    await click(references[0]);
    expect(detail().querySelector(".skill-reference-content")?.textContent).toContain("二进制文件无法预览");
    await click(references[1]);
    expect(detail().querySelector(".skill-reference-content [role=alert]")?.textContent).toContain("无法读取文件");
    expect(references[0].getAttribute("aria-expanded")).toBe("false");
  });

  it("hides legacy internal skills even in an empty library; searches, previews, copies, edits and reinstalls", async()=>{
    const fixture = previewSeed();
    fixture.skills = [{...fixture.skills[0],skill_id:"legacy-internal",name:"internal-only",builtin:true}];
    fixture.bots[0].skill_ids = ["legacy-internal"];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    await click(titleButton("技能"));
    expect(host.textContent).not.toContain("internal-only");
    expect(host.querySelector('.sidebar-scroll [data-scene="summit"]')?.textContent).toContain("暂无技能");
    expect(host.querySelector(".recommended-library h1")?.textContent).toBe("平台推荐技能");
    expect(host.querySelectorAll(".recommended-library .recommended-row")).toHaveLength(6);
    await typeText(host.querySelector<HTMLInputElement>(".recommended-library input[type=search]")!,"自动化");
    expect(host.querySelectorAll(".recommended-library .recommended-row")).toHaveLength(1);
    expect(host.querySelector(".recommended-library .recommended-name")?.textContent).toBe("ui-auto-test");
    await click(titleButton("添加技能"));
    expect(dialog().querySelector('[aria-selected=true]')?.textContent).toBe("平台推荐");
    expect(dialog().querySelectorAll(".recommended-row")).toHaveLength(6);
    const search = dialog().querySelector<HTMLInputElement>('input[type="search"]')!;
    await typeText(search,"ui");
    expect(dialog().querySelectorAll(".recommended-row")).toHaveLength(2);
    await typeText(search,"自动化");
    expect(dialog().querySelectorAll(".recommended-row")).toHaveLength(1);
    expect(row("ui-auto-test")).toBeTruthy();
    await typeText(search,"paico-design");
    expect(dialog().querySelectorAll(".recommended-row")).toHaveLength(1);
    await click(row(designName).querySelector<HTMLButtonElement>(".recommended-name")!);
    expect(row(designName).querySelector(".recommended-preview .markdown")?.textContent).toContain("深浅主题");
    expect(row(designName).querySelectorAll(".skill-reference-list li")).toHaveLength(2);
    await click(row(designName).querySelector<HTMLButtonElement>(".recommended-add")!);
    expect(row(designName).querySelector(".recommended-installed")?.textContent).toContain("已添加");
    expect(host.querySelector(".context-sidebar .list-row")?.textContent).toContain(designName);
    expect(document.querySelector(".toast")?.textContent).toContain("已添加");
    const copied = (await api.load()).skills[0];
    await click(dialog().querySelector<HTMLButtonElement>(".modal-title button")!);
    expect(host.querySelectorAll(".skill-reference-list li")).toHaveLength(2);
    expect(detail().querySelectorAll("h1")).toHaveLength(1);
    expect(detail().querySelector(".skill-document")?.textContent).toContain("深浅主题");
    await editSkill();
    expect(detail().querySelector<HTMLTextAreaElement>(".code-editor")?.value).toContain(`# ${designName}`);
    await typeText(host.querySelector<HTMLInputElement>(".detail-inner input")!,"My copied skill");
    await click(host.querySelector<HTMLButtonElement>(".detail-inner form .primary")!);
    expect((await api.load()).skills[0]).toMatchObject({name:"My copied skill",skill_id:copied.skill_id});
    await click(titleButton("技能更多操作"));
    await click(menu()!.querySelector<HTMLButtonElement>("button.danger")!);
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .danger")!);
    expect(host.querySelector(".recommended-library")).not.toBeNull();
    await click(titleButton("添加技能"));
    expect(row(designName).querySelector(".recommended-installed")).toBeNull();
    await click(row(designName).querySelector<HTMLButtonElement>(".recommended-add")!);
    expect((await api.load()).skills[0].skill_id).not.toBe(copied.skill_id);
    expect(row(designName).querySelector(".recommended-installed")).not.toBeNull();
  });
  it("adds a recommendation beside a same-name personal skill and prevents duplicate clicks",async()=>{
    const fixture=previewSeed(), personal={...fixture.skills[0],name:designName,content:"# Personal"};
    fixture.skills=[personal];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    await click(titleButton("技能"));
    await click(host.querySelector<HTMLButtonElement>(".sidebar-head button[aria-label='添加技能']")!);
    const catalogRow=row(designName);
    const install=vi.spyOn(api,"installRecommendedSkill");
    expect(catalogRow.querySelector(".recommended-installed")).toBeNull();
    const add=catalogRow.querySelector<HTMLButtonElement>(".recommended-add")!;
    await act(async()=>{add.click();add.click();});
    expect(install).toHaveBeenCalledTimes(1);
    const state=await api.load();
    expect(state.skills).toHaveLength(2);
    expect(state.skills[0]).toEqual(personal);
    expect(state.skills[1]).toMatchObject({name:designName,recommended_skill_id:expect.any(String)});
    expect(catalogRow.querySelector(".recommended-installed")).not.toBeNull();
  });
  it("honors an installed catalog ID even when the installed copy was renamed and the catalog flag is stale",async()=>{
    const fixture=previewSeed();
    const rec=(await api.listRecommendedSkills())[0];
    const list=vi.spyOn(api,"listRecommendedSkills").mockResolvedValue([rec,{...rec,id:"other-id",name:"Server installed",installed:true}]);
    fixture.skills=[{...fixture.skills[0],name:"Renamed",recommended_skill_id:rec.id}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    await click(titleButton("技能"));
    await click(host.querySelector<HTMLButtonElement>(".sidebar-head button[aria-label='添加技能']")!);
    expect(list).toHaveBeenCalled();
    expect(row(rec.name).querySelector(".recommended-installed")).not.toBeNull();
    expect(row("Server installed").querySelector(".recommended-installed")).not.toBeNull();
  });
  it("edits personal skill scope and reads it back after custom creation",async()=>{
    await render();
    await click(titleButton("技能"));
    await click(host.querySelector<HTMLButtonElement>(".sidebar-head button[aria-label='添加技能']")!);
    await click(dialog().querySelector<HTMLButtonElement>('[role="tab"]:not([aria-selected=true])')!);
    await typeText(dialog().querySelector<HTMLInputElement>(".custom-skill-form input")!,"校对");
    const scope=()=>document.querySelector<HTMLSelectElement>("select[name=scope]")!;
    const choose=(value:string)=>act(async()=>{scope().value=value;scope().dispatchEvent(new Event("change",{bubbles:true}));});
    expect(scope().value).toBe("both");
    await choose("device");
    await click(dialog().querySelector<HTMLButtonElement>(".modal-footer .primary")!);
    expect(detail().textContent).toContain("适用范围：设备执行");
    await editSkill();
    expect(scope().value).toBe("device");
    await choose("pai");
    await click(detail().querySelector<HTMLButtonElement>("form .primary")!);
    expect(detail().textContent).toContain("适用范围：派派");
    expect((await api.load()).skills.find(s=>s.name==="校对")?.scope).toBe("pai");
  });

  it("keeps Markdown and HTTPS link creation available in the custom tab",async()=>{
    localStorage.setItem("skiff.language","en");
    await render();
    await click(titleButton("Skills"));
    await click(host.querySelector<HTMLButtonElement>(".sidebar-head button[aria-label='Add skill']")!);
    await click(dialog().querySelector<HTMLButtonElement>('[role="tab"]:not([aria-selected=true])')!);
    const name=()=>dialog().querySelector<HTMLInputElement>(".custom-skill-form input")!;
    const submit=()=>dialog().querySelector<HTMLButtonElement>(".modal-footer .primary")!;
    await typeText(name(),"Personal Markdown");
    await typeText(dialog().querySelector<HTMLTextAreaElement>("textarea")!,"# My notes");
    await click(submit());
    expect(dialog()).toBeNull();
    expect((await api.load()).skills).toContainEqual(expect.objectContaining({name:"Personal Markdown",content:"# My notes",source_type:"manual"}));
    await click(host.querySelector<HTMLButtonElement>(".sidebar-head button[aria-label='Add skill']")!);
    await click(dialog().querySelector<HTMLButtonElement>('[role="tab"]:not([aria-selected=true])')!);
    await typeText(name(),"Linked skill");
    await click([...dialog().querySelectorAll<HTMLButtonElement>(".group-modes button")].find(b=>b.textContent==="Import link")!);
    const input=dialog().querySelector<HTMLInputElement>('input[type="url"]')!;
    await typeText(input,"http://example.com/skill.md");
    expect(input.validity.patternMismatch).toBe(true);
    await typeText(input,"https://example.com/skill.md");
    await click(submit());
    expect((await api.load()).skills).toContainEqual(expect.objectContaining({name:"Linked skill",source_type:"link",source_ref:"https://example.com/skill.md"}));
  });
  it("keeps the catalog retryable on network failure and copy failure",async()=>{
    const list=vi.spyOn(api,"listRecommendedSkills").mockRejectedValueOnce(Error("offline"));
    const install=vi.spyOn(api,"installRecommendedSkill").mockRejectedValueOnce(Error("offline"));
    await render();
    await click(titleButton("技能"));
    expect(host.querySelector(".recommended-library [role=alert]")?.textContent).toContain("暂时无法加载");
    await click(host.querySelector<HTMLButtonElement>(".recommended-library .recommended-empty button")!);
    expect(list).toHaveBeenCalledTimes(2);
    const directRow=()=>[...host.querySelectorAll<HTMLElement>(".recommended-library .recommended-row")].find(r=>r.querySelector(".recommended-name")?.textContent===designName)!;
    await click(directRow().querySelector<HTMLButtonElement>(".recommended-add")!);
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("添加失败");
    expect((await api.load()).skills).toHaveLength(2);
    await click(directRow().querySelector<HTMLButtonElement>(".recommended-add")!);
    expect(install).toHaveBeenCalledTimes(2);
    expect(host.querySelector(".detail-title-row h1")?.textContent).toBe(designName);
  });
  it("keeps the opening selection across refreshes, ignores toggles undone before saving and retries only the edit",async()=>{
    const {bots,skills}=previewSeed();
    const [first,second]=skills;
    const save=vi.fn(async()=>false), close=vi.fn();
    const renderPicker=(ids:string[])=>act(async()=>root.render(<MemberSkillsDialog bot={{...bots[0],skill_ids:ids}} skills={skills} lang="en" close={close} save={save}/>));
    await renderPicker([first.skill_id]);
    const boxes=document.querySelectorAll<HTMLInputElement>(".skill-picker-modal input[type=checkbox]");
    const submit=document.querySelector<HTMLButtonElement>(".skill-picker-modal .primary")!;
    await click(boxes[0]);
    await click(boxes[0]);
    await renderPicker([second.skill_id]);
    await click(submit);
    expect(save).not.toHaveBeenCalled();
    expect(close).toHaveBeenCalledOnce();
    await click(boxes[0]);
    await click(submit);
    expect(save).toHaveBeenCalledWith({add:[],remove:[first.skill_id]});
    await renderPicker([first.skill_id,second.skill_id]);
    expect(boxes[0].checked).toBe(false);
    await click(submit);
    expect(save).toHaveBeenLastCalledWith({add:[],remove:[first.skill_id]});
    expect(close).toHaveBeenCalledOnce();
  });
  it("protects the member picker even when its inputs bypass workspace sanitization",async()=>{
    const fixture=previewSeed();
    const internal={...fixture.skills[0],skill_id:"internal",name:"internal-only",builtin:true};
    const bot={...fixture.bots.find(b=>b.kind==="secretary")!,skill_ids:["internal",fixture.skills[0].skill_id]};
    const save=vi.fn(async()=>true);
    await act(async()=>root.render(<MemberSkillsDialog bot={bot} skills={[...fixture.skills,internal]} lang="en" close={()=>{}} save={save}/>));
    const picker=document.querySelector(".skill-picker-modal")!;
    expect(picker.textContent).not.toContain("internal-only");
    const checkbox=picker.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
    expect(checkbox.checked).toBe(true);
    expect(checkbox.disabled).toBe(false);
    await click(checkbox);
    await click(picker.querySelector<HTMLButtonElement>(".modal-footer .primary")!);
    expect(save).toHaveBeenCalledWith({add:[],remove:[fixture.skills[0].skill_id]});
  });
});

describe("strong member deletion confirmation", () => {
  const modal = () => document.querySelector<HTMLDialogElement>(".member-delete-modal[open]")!;
  const input = () => modal().querySelector<HTMLInputElement>("input")!;
  const deleteButton = () => modal().querySelector<HTMLButtonElement>(".modal-footer .danger")!;
  async function open(lang: "zh" | "en") {
    localStorage.setItem("skiff.language", lang);
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev recent"));
    const panel = await openDetails(lang);
    await click(panel.querySelector<HTMLButtonElement>("[aria-haspopup=menu]")!);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu button.danger")!);
  }
  it("locks exact confirmation, keeps the same card during deletion and shows completion after the member disappears", async () => {
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.workers = [];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await open("zh");
    const card = modal();
    expect(card.querySelector("h2")?.textContent).toBe("删除派派「开发派派」");
    for (const text of ["销毁开发派派的长期记忆", "无法恢复", "离线设备下次上线时补清"]) expect(card.textContent).toContain(text);
    expect(card.textContent).toContain("我确认删除开发派派");
    expect(deleteButton().disabled).toBe(true);
    await typeText(input(), "我确认删除开发");
    expect(deleteButton().disabled).toBe(true);
    await typeText(input(), "  我确认删除开发派派  ");
    expect(deleteButton().disabled).toBe(false);
    const original = api.mutate.bind(api);
    let release = () => {};
    const gate = new Promise<void>(resolve => { release = resolve; });
    const mutate = vi.spyOn(api, "mutate").mockImplementation(async action => { if(action.type === "bot.delete") await gate; return original(action); });
    await click(deleteButton());
    expect(modal()).toBe(card);
    expect(card.querySelector("[role=status]")?.textContent).toBe("正在删除「开发派派」…");
    expect(card.querySelector<HTMLButtonElement>(".modal-title button")?.disabled).toBe(true);
    expect(card.querySelector(".modal-footer button")).toBeNull();
    await act(async () => card.dispatchEvent(new Event("cancel", {cancelable: true})));
    expect(modal()).toBe(card);
    await act(async () => release());
    expect(modal()).toBe(card);
    expect(card.querySelector("[role=status]")?.textContent).toBe("已删除「开发派派」");
    expect(document.querySelector(".bot-panel")).toBeNull();
    expect(host.querySelector('.sidebar-session-row[title="Dev recent"]')).toBeNull();
    expect(storedSessions().some(s => s.bot_id === "bot-orange")).toBe(false);
    expect(mutate.mock.calls.filter(([action]) => action.type === "bot.delete")).toHaveLength(1);
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    await act(async () => vi.advanceTimersByTimeAsync(120));
    expect(modal()).toBeNull();
  });
  it("uses the exact English phrase and returns to confirmation with retained input when active workers block deletion", async () => {
    await open("en");
    expect(modal().querySelector("h2")?.textContent).toBe('Delete Pai "开发派派"');
    expect(modal().textContent).toContain("I confirm deleting 开发派派");
    await typeText(input(), "我确认删除开发派派");
    expect(deleteButton().disabled).toBe(true);
    await typeText(input(), "  I confirm deleting 开发派派  ");
    expect(deleteButton().disabled).toBe(false);
    await click(deleteButton());
    expect(modal()).not.toBeNull();
    expect(modal().querySelector("[role=alert]")?.textContent).toContain("Tasks are still running");
    expect(input().value).toBe("  I confirm deleting 开发派派  ");
    expect(deleteButton().disabled).toBe(false);
    expect(storedSessions().some(s => s.bot_id === "bot-orange")).toBe(true);
  });
});

const avatarPhoto = "jelly:1:F3892E:1:-3300:-1600:iVBORw0KGgoAAAANSUhEUgAAAIAAAACA" + "A".repeat(80);
async function confirmAvatarPhoto() {
  const source = document.querySelector<HTMLIFrameElement>(".pai-avatar-modal iframe")!.contentWindow!;
  for (const type of ["ready", "save"]) {
    await act(async()=>{window.dispatchEvent(new MessageEvent("message",{data:{type, avatar:avatarPhoto}, source, origin:"null"}));});
  }
}

it("only accepts the active sandbox and releases a failed photo save for retry", async () => {
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派", "Dev recent"));
  const panel = await openDetails();
  expect(panel.querySelector(".member-profile img")).not.toBeNull();
  const change = member("开发派派");
  const before = change.querySelector("img")!.src;
  const write = vi.spyOn(api, "mutate").mockRejectedValueOnce(new Error("save failed"));
  await changeAvatar();
  const frame = document.querySelector<HTMLIFrameElement>(".pai-avatar-modal iframe")!.contentWindow!;
  const result = vi.spyOn(frame,"postMessage");
  const send = (data: object, source: Window = frame) => window.dispatchEvent(new MessageEvent("message",{data,source,origin:"null"}));
  const save = {type:"save",avatar:avatarPhoto};
  await act(async()=>{send({type:"ready"});});
  await act(async()=>{send(save,window);});
  expect(write).not.toHaveBeenCalled();
  await act(async()=>{send(save);send(save);});
  expect(write).toHaveBeenCalledOnce();
  expect(result).toHaveBeenCalledWith({type:"result",ok:false},"*");
  expect(change.querySelector("img")!.src).toBe(before);
  await act(async()=>{send(save);});
  expect(document.querySelector(".pai-avatar-modal")).toBeNull();
  expect(change.querySelector("img")!.src).toBe("data:image/png;base64,"+avatarPhoto.split(":").at(-1));
  expect((await api.load()).bots.find(bot=>bot.bot_id==="bot-orange")?.avatar).toBe(save.avatar);
  await changeAvatar();
  const reopened = document.querySelector<HTMLIFrameElement>(".pai-avatar-modal iframe")!.contentWindow!;
  await act(async()=>{send({type:"error"},reopened);});
  expect(document.querySelector(".pai-avatar-modal [role=alert]")?.textContent).toContain("暂时无法拍照");
  expect(document.querySelector(".pai-avatar-modal :is(iframe, .avatar-picker)")).toBeNull();
  await click(document.querySelector<HTMLButtonElement>(".pai-avatar-modal [role=alert] button")!);
  const retry = document.querySelector<HTMLIFrameElement>(".pai-avatar-modal iframe")!.contentWindow!;
  await act(async()=>{send({type:"cancel"},retry);});
  expect(document.querySelector(".pai-avatar-modal")).toBeNull();
  expect((await api.load()).bots.find(bot=>bot.bot_id==="bot-orange")?.avatar).toBe(avatarPhoto);
  expect(write).toHaveBeenCalledTimes(2);
});

it("reports avatar save failures and successes without changing the Pai profile header", async () => {
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派", "Dev recent"));
  const panel = await openDetails();
  const profileHeader = panel.querySelector(".member-profile")!;
  const content = profileHeader.textContent;
  const botId = "bot-orange";
  const before = (await api.load()).bots.find(bot => bot.bot_id === botId)!.avatar;
  const failingSave = vi.spyOn(api, "mutate").mockRejectedValueOnce(new Error("fixture backend detail"));

  await changeAvatar();
  const picker = document.querySelector<HTMLDialogElement>("dialog.pai-avatar-modal")!;
  await confirmAvatarPhoto();
  expect(failingSave.mock.calls[0][0].type).toBe("bot.save");
  expect(picker.querySelector(".toast [role=alert]")?.textContent).toBe("头像保存失败，请重试。");
  expect(panel.querySelector(".member-save-error")).toBeNull();
  expect(profileHeader.textContent).toBe(content);
  expect((await api.load()).bots.find(bot => bot.bot_id === botId)?.avatar).toBe(before);

  await click(picker.querySelector<HTMLButtonElement>(".toast-close")!);
  await confirmAvatarPhoto();
  expect(document.querySelector("dialog.pai-avatar-modal")).toBeNull();
  expect(document.querySelector(".toast [role=status]")?.textContent).toBe("派派头像已更新");
  expect(profileHeader.textContent).toBe(content);
  expect((await api.load()).bots.find(bot => bot.bot_id === botId)?.avatar).not.toBe(before);
});

describe("global notifications and async member deletion", () => {
  const notification: UserNotification = {
    id:"failure", user_id:"preview-user", kind:"bot.delete", title:"删除派派失败", title_en:"Could not delete Pai",
    message:"仍有任务在执行。", message_en:"Tasks are running.", resource_type:"bot", resource_id:"bot-orange", resource_name:"开发派派",
    error_code:"ACTIVE_WORKERS_EXIST", retry_action:"bot.delete", retry_payload:{bot_id:"bot-orange"}, status:"pending", attempts:1,
    created_at:new Date().toISOString(), updated_at:new Date().toISOString(),
  };
  const toast: NotificationToast = {...notification, title:"完成清理", title_en:"Cleanup completed", resolved_notification_id:notification.id};
  const center = () => document.querySelector(".notification-center")!;
  const bell = () => titleButton("通知中心");
  const action = (name: string) => [...center().querySelectorAll<HTMLButtonElement>("button")].find(b => b.textContent === name)!;
  const status = () => document.querySelector(".toast");
  let emit: (event?: WorkspaceEvent) => void;
  let snapshot: Workspace;
  function events() {
    snapshot = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    vi.spyOn(api, "load").mockImplementation(async () => snapshot);
    vi.spyOn(api as Required<SkiffApi>, "subscribe").mockImplementation(async (_uid, _signal, listener) => { emit = listener; });
  }
  let sequence = 0;
  function event(type: WorkspaceEvent["type"], payload: UserNotification | NotificationToast) {
    return act(async () => emit({event_id:String(++sequence),type,user_id:notification.user_id,resource_type:type === "toast" ? "bot" : "notification",resource_id:type === "toast" ? payload.resource_id : (payload as UserNotification).id,occurred_at:new Date().toISOString(),payload}));
  }
  it("initializes from workspace and updates notification dot, actions and queue from SSE without waiting for a snapshot", async () => {
    events();
    snapshot.notifications = [notification];
    const retry = vi.fn(async () => ({status:"accepted" as const, notification_id:notification.id}));
    const dismiss = vi.fn(async () => ({...notification, status:"dismissed" as const, updated_at:new Date(Date.now()+2).toISOString()}));
    api.retryNotification = retry; api.dismissNotification = dismiss;
    try {
      await render();
      expect(bell().querySelector(".notification-dot")).not.toBeNull();
      expect(bell().nextElementSibling).toBe(host.querySelector(".account-wrap"));
      await act(async()=>bell().dispatchEvent(new MouseEvent("mouseover",{bubbles:true})));
      expect(document.querySelector(".popover.notification-center")).toBeTruthy();
      expect(action("重试")).toBeUndefined();
      await click(center().querySelector<HTMLButtonElement>(".notification-item")!);
      expect(center().matches("dialog[open]")).toBe(true);
      expect(document.querySelector(".popover.notification-center")).toBeNull();
      expect(center().textContent).toContain("仍有任务在执行。");
      expect(center().textContent).toContain("尝试 1 次");
      await click(action("重试"));
      expect(retry).toHaveBeenCalledWith("failure");
      expect(action("重试").disabled).toBe(true);
      expect(member("开发派派").textContent).toContain("删除中");
      const updated = {...notification, attempts:2, message:"再次失败", updated_at:new Date(Date.now()+1).toISOString()};
      snapshot.notifications = [updated];
      await event("notification.updated", updated);
      expect(center().textContent).toContain("再次失败");
      expect(action("重试").disabled).toBe(false);
      expect(member("开发派派").matches(":enabled")).toBe(true);
      await click(action("忽略"));
      expect(dismiss).toHaveBeenCalledWith("failure");
      expect(bell().querySelector(".notification-dot")).toBeNull();
      expect(center()).toBeNull();
      snapshot.notifications = [];
      await event("notification.created", notification);
      expect(bell().querySelector(".notification-dot")).not.toBeNull();
      await event("notification.updated", {...notification, status:"resolved"});
      expect(bell().querySelector(".notification-dot")).toBeNull();
      await event("notification.created", notification);
      await event("toast", toast);
      expect(center()).toBeNull();
      expect(bell().querySelector(".notification-dot")).toBeNull();
      expect(status()?.textContent).toContain("完成清理");
      await event("toast", {...toast, title:"第二条"});
      expect(document.querySelectorAll(".toast")).toHaveLength(2);
      expect(status()?.textContent).toContain("第二条");
      await click(status()!.querySelector("button")!);
      expect(status()?.textContent).toContain("完成清理");
      await act(async () => vi.advanceTimersByTimeAsync(3300));
      expect(status()).toBeNull();
      await click(bell());
      expect(center().querySelector('.river-empty h3')?.textContent).toBe("暂无待处理通知");
      await act(async()=>document.body.dispatchEvent(new MouseEvent("pointerdown",{bubbles:true})));
      expect(center()).toBeNull();
      await click(host.querySelector<HTMLButtonElement>('.rail button[aria-label="任务"]')!);
      expect(bell()).toBeTruthy();
      expect(bell().parentElement?.lastElementChild).toBe(host.querySelector(".account-wrap"));
    } finally { delete api.retryNotification; delete api.dismissNotification; }
  });
  it("localizes notifications and keeps the mobile page separate from search", async () => {
    events(); snapshot.notifications = [notification];
    localStorage.setItem("skiff.language", "en");
    await render(390);
    const trigger = host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")[2];
    expect(trigger.textContent).toBe("Notifications");
    expect(trigger.querySelector(".notification-dot")).toBeTruthy();
    await click(trigger);
    host.querySelector(".notification-page")!.scrollTop=130;
    await click(host.querySelector<HTMLButtonElement>(".mobile-nav button")!);
    await click(trigger);
    const page=host.querySelector(".notification-page")!;
    expect(page.scrollTop).toBe(130);
    expect(page.textContent).toContain("Could not delete Pai");
    expect(page.textContent).toContain("Tasks are running.");
    expect(page.textContent).toContain("Retry");
    expect(page.textContent).toContain("Dismiss");
    expect(trigger.querySelector(".notification-dot")).toBeTruthy();
    await event("notification.updated", {...notification, status:"resolved"});
    expect(trigger.querySelector(".notification-dot")).toBeNull();
    expect(page.textContent).toContain("No pending notifications");
  });
  it("deduplicates completion toasts in either event order and only allows dismissing transfer failure notifications",async()=>{
    events();await render();
    const record={id:"file-1",file_name:"file.png",status:"completed",target_name:"MacBook Pro",target_node_id:"node-mac",saved_path:"/tmp/file.png"};
    const local=(id:string)=>act(async()=>window.dispatchEvent(new CustomEvent("skiff:transfer-result",{detail:{record:{...record,id},direction:"sent"}})));
    const transferToast={kind:"transfer.completed",title:"发送成功",title_en:"Sent",message:"file.png",message_en:"file.png",resource_type:"transfer",resource_id:record.id,resource_name:record.file_name};
    await local(record.id);await event("toast",transferToast);
    expect(status()?.textContent).toContain("已发送「file.png」到 MacBook Pro");
    await click(status()!.querySelector("button")!);expect(status()).toBeNull();
    await event("toast",{...transferToast,resource_id:"file-2"});await local("file-2");
    expect(status()?.textContent).toContain("发送成功");await click(status()!.querySelector("button")!);expect(status()).toBeNull();
    await event("notification.created",{...notification,id:"transfer-failure",kind:"transfer.failed",retry_action:"",resource_type:"transfer",resource_id:"file-3"});
    expect(bell().querySelector(".notification-dot")).not.toBeNull();await click(bell());
    await click(center().querySelector<HTMLButtonElement>(".notification-item")!);
    expect(action("重试")).toBeUndefined();expect(action("忽略")).toBeTruthy();
  });
  it("removes a Pai from active navigation when another client deletes it",async()=>{
    events();
    await render();
    await click(findSession("开发派派","Dev recent"));
    await openDetails();
    snapshot = {...snapshot, bots:snapshot.bots.filter(b=>b.bot_id!=="bot-orange"),sessions:snapshot.sessions.filter(s=>s.bot_id!=="bot-orange")};
    await event("toast", toast);
    await act(async () => vi.advanceTimersByTimeAsync(100));
    expect([...host.querySelectorAll(".sidebar-member-row strong")].some(b=>b.textContent==="开发派派")).toBe(false);
    expect(heading()).toBe("艾拉");
    expect(document.querySelector(".bot-panel")).toBeNull();
  });
  it("opens an old history row locally and keeps delete in the selected topic menu without selecting on delete", async () => {
    bridge.desktop = {isDesktop:true, hostname:"Mock desktop", runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派", "Dev recent"));
    await openHistory();
    const history = document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!;
    await click(history);
    await openHistory();
    const row = titleButton("打开话题 Dev previous").closest(".all-session-row")!;
    await click(row.querySelector<HTMLButtonElement>(".topic-more")!);
    const remove = document.querySelector<HTMLButtonElement>(".agent-menu .danger")!;
    expect(row.classList.contains("selected")).toBe(true);
    expect(remove.querySelector(".lucide-trash2")).not.toBeNull();
    // React delegates at the root, so verify selection by removing a different row.
    await click(row.querySelector<HTMLButtonElement>(".topic-more")!);
    await click(document.querySelector<HTMLButtonElement>('.topic-more[aria-label="话题操作 Dev recent"]')!);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
    expect(selected()).toBe("Dev previous");
    await click(document.querySelector<HTMLButtonElement>(".storage-confirm .secondary")!);
    await closeHistory();
    const fixture = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.sessions.push({...emptySession("old", "bot-orange", "老会话"),last_message_at:new Date(Date.now()-96*hour).toISOString()});
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await act(async () => {window.dispatchEvent(new StorageEvent("storage",{key:"skiff.preview.v2"}));await vi.advanceTimersByTimeAsync(100);});
    await openHistory();
    await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 老会话"]')!);
    expect(selected()).toBe("old");
    expect(findSession("开发派派","老会话")).toBeUndefined();
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    await openHistory();
    await click(titleButton("打开话题 老会话"));
    expect(selected()).toBe("old");
    act(() => root.unmount()); root = createRoot(host); await render();
    await click(member("开发派派")); await click(findSession("开发派派","Dev previous"));
    expect(selected()).toBe("Dev previous");
  });
});

describe("custom window controls", () => {
  it("uses three fine-line IPC controls only on custom Windows chrome, reacts to native maximize changes and preserves order", async () => {
    let maximizeChanged: (value:boolean)=>void = () => {};
    const minimizeWindow = vi.fn(async()=>{}), toggleMaximizeWindow = vi.fn(async()=>true), closeWindow = vi.fn(async()=>{});
    const unlisten = vi.fn();
    bridge.desktop = {isDesktop:true,hostname:"Mock",runnerStatus:async()=>({running:false,configured:false}),windowChrome:{platform:"win32",immersive:true,controlsSide:"right",titleBarHeight:44,customWindowControls:true,insetLeft:0,insetRight:0}, minimizeWindow,toggleMaximizeWindow,closeWindow,isWindowMaximized:async()=>false,onWindowMaximizedChanged:(listener:(value:boolean)=>void)=>{maximizeChanged=listener;return unlisten;}} as unknown as DesktopBridge;
    await render();
    const controls = () => host.querySelector(".window-controls")!;
    expect([...controls().querySelectorAll("button")].map(b=>b.getAttribute("aria-label"))).toEqual(["最小化","最大化","关闭窗口"]);
    expect(controls().parentElement).toBe(host.querySelector(".workspace-titlebar-center .workspace-titlebar-actions"));
    expect(controls().previousElementSibling).toBe(titleButton("收起派派详情"));
    expect(titleButton("收起派派详情").previousElementSibling).toBeNull();
    expect(titleButton("新建会话")).toBeNull();
    await click(titleButton("最小化"));
    expect(minimizeWindow).toHaveBeenCalledOnce();
    await click(titleButton("最大化"));
    expect(toggleMaximizeWindow).toHaveBeenCalledOnce();
    expect(titleButton("还原").querySelector(".window-restore-icon")).not.toBeNull();
    await act(async()=>maximizeChanged(false));
    expect(titleButton("最大化")).toBeTruthy();
    await click(titleButton("关闭窗口"));
    expect(closeWindow).toHaveBeenCalledOnce();
    await click(titleButton("收起派派详情"));
    expect(controls().parentElement).toBe(host.querySelector(".workspace-titlebar-center .workspace-titlebar-actions"));
    expect(controls().previousElementSibling).toBe(titleButton("展开派派详情"));
    await click(host.querySelector<HTMLButtonElement>('.rail button[aria-label="任务"]')!);
    expect(controls().parentElement).toBe(host.querySelector(".workspace-titlebar-center .workspace-titlebar-actions"));
    act(()=>root.unmount()); expect(unlisten).toHaveBeenCalled();
    root=createRoot(host);
    bridge.desktop={...bridge.desktop,windowChrome:{platform:"darwin",immersive:true,controlsSide:"left",titleBarHeight:44,customWindowControls:false,insetLeft:80,insetRight:0}} as DesktopBridge;
    await render();
    expect(controls()).toBeNull();
    act(()=>root.unmount()); root=createRoot(host); bridge.desktop=undefined; await render();
    expect(controls()).toBeNull();
  });
});

describe("device activity and directed messages", () => {
  function activity(lang:"zh"|"en",pills:"single"|"dual"){
    const state=previewWorkerActivity(lang,pills);
    const chat=state.sessions[0];
    const task=previewStage2(lang).tasks[0];
    state.tasks=[{...task,session_id:chat.session_id,activities:[{...task.activities[0],session_id:chat.session_id,id:"worker-web"}]}];
    return state;
  }
  async function openSource(label="任务") {
    await click(titleButton(label));
    await click(host.querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(host.querySelector<HTMLButtonElement>(".task-timeline button")!);
  }
  it.each(["darwin","win32","web"])("keeps %s activity separate from the composer queue and window controls",async platform=>{
    const windows=platform==="win32";
    if(platform!=="web")bridge.desktop={isDesktop:true,hostname:"Local",runnerStatus:async()=>({running:false,configured:false}),
      windowChrome:{platform,immersive:true,titleBarHeight:44,controlsSide:windows?"right":"left",
        customWindowControls:windows,insetLeft:windows?0:80,insetRight:0}} as unknown as DesktopBridge;
    vi.stubGlobal("skiffDesktop",bridge.desktop);
    const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const chat=fixture.sessions[0];
    const worker={...fixture.workers[0],session_id:chat.session_id,bot_id:chat.bot_id};
    fixture.workers=[worker,{...worker,worker_id:"queued",status:"queued"}];
    chat.messages=[{message_id:"queued-message",role:"user",status:"queued",content:"继续",created_at:chat.updated_at}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await render();
    expect(host.querySelectorAll(".window-controls button")).toHaveLength(windows?3:0);
    expect(host.querySelectorAll(".queue-more")).toHaveLength(1);
    expect(host.querySelector(".composer-overlay [data-kind=device]")).toBeNull();
    const panel=()=>document.querySelector("dialog.chat-hub");
    for(const entry of [".chat-avatar-entry",".chat-signal"]){
      await click(host.querySelector<HTMLButtonElement>(entry)!);
      expect(panel()?.querySelector("[aria-selected=true]")?.textContent).toBe("进行中");
      expect(panel()?.querySelector(".new-topic")).toBeNull();
      expect(host.querySelector(".chat-signal")?.textContent).toBe("进行中");
      expect(host.querySelector(".chat-signal svg")).toBeNull();
      expect(panel()?.querySelectorAll("[data-kind=device]")).toHaveLength(1);
      await click(panel()!.querySelector<HTMLButtonElement>("[role=tab]")!);
      await click(panel()!.querySelector<HTMLButtonElement>("header .icon-button")!);
    }
    await click(member("开发派派"));
    expect(host.querySelector(".chat-signal")).toBeNull();
    await click(host.querySelector<HTMLButtonElement>(".chat-avatar-entry")!);
    expect(panel()?.querySelector("[aria-selected=true]")?.textContent).toBe("会话");
    expect(panel()?.querySelector('[aria-label="主会话"]')).toBeNull();
    expect(panel()?.querySelector(".all-session-row.selected")).toBeNull();
    await click(panel()!.querySelector<HTMLButtonElement>('[aria-label="话题操作 Dev unread"]')!);
    expect(document.querySelector(".agent-menu")?.textContent).toContain("标为已读");
  });

  it("opens only this chat's current and finished tasks from the activity tabs", async()=>{
    const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const session=fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    const task={...previewStage2("zh").tasks[0],bot_id:session.bot_id,session_id:session.session_id};
    const past={...task,id:"past",title:"历史工作",status:"done" as const};
    fixture.tasks=[task,{...task,id:"other",session_id:"Dev recent",title:"别的话题"}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify({...fixture,task_history:[past,{...past,id:"foreign",bot_id:"another"}]}));
    await render();
    const panel=await openHistory();
    const tabs=panel.querySelectorAll<HTMLButtonElement>("[role=tab]");
    await act(async()=>tabs[0].dispatchEvent(new KeyboardEvent("keydown",{key:"End",bubbles:true})));
    expect(document.activeElement).toBe(tabs[2]);
    expect(panel.querySelector(".new-topic")).toBeNull();
    const rows=panel.querySelectorAll<HTMLButtonElement>(".chat-hub-row");
    expect([...rows].map(row=>row.querySelector("strong")?.textContent)).toEqual([task.title,past.title]);
    await click(rows[1]);
    expect(panel.isConnected).toBe(false);
    expect(document.querySelector(".task-detail")?.textContent).toContain(past.title);
  });
  it("does not invent an outbound message from current worker state alone", async () => {
    const fixture = activity("zh","single");
    Object.assign(fixture.workers[0], {progress:65, progress_known:true});
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await openSource();
    expect(host.querySelector(".worker-card,.activity-toggle,.chat-scroll progress")).toBeNull();
    expect(host.querySelector('.chat-signal')).toBeTruthy();
  });
  it("opens the source chat and preserves queue ownership", async () => {
    const fixture = activity("zh","dual");
    const sourceChat = fixture.sessions[0];
    const forward = sourceChat.messages[1];
    for (const channel of ["wechat", "webhook", "session"] as const) {
      sourceChat.messages.push({...forward, message_id:channel, source:{...forward.source!, channel}});
    }
    sourceChat.messages.push({...forward, message_id:"ordinary", source:null});
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await openSource();
    expect(selected()).toBe(sourceChat.session_id);
    expect(heading()).toBe("开发派派");
    const message = (id:string) => host.querySelector(`[data-message-id="${id}"]`)!;
    expect(message("release-collaboration").querySelector(".message-source")?.textContent).toBe("来自 负责人");
    expect(message("release-collaboration").querySelector("button")).toBeNull();
    for (const [id, label] of [["release-forward","来自飞书"],["wechat","来自企业微信"],["webhook","来自 Webhook"],["session","来自其他会话"]]) {
      expect(message(id).querySelector(".message-source")?.textContent).toBe(label);
      expect(message(id).querySelectorAll(".queue-more")).toHaveLength(1);
    }
    expect(message("ordinary").querySelector(".message-source")).toBeNull();
    expect(message("ordinary").querySelectorAll(".queue-more")).toHaveLength(1);
    expect(host.querySelector(".attention-bookmark")).toBeNull();
    expect(host.querySelector("[data-kind=queue]")).not.toBeNull();
    expect(host.querySelector(".composer-overlay + form.composer")).not.toBeNull();
  });

  it("retries the original failed queued message without re-posting it",async()=>{
    const state=await api.load();
    state.sessions[0].messages=[{message_id:"original",content:"queue",role:"user",created_at:new Date().toISOString(),status:"failed"}];
    const mutate=vi.spyOn(api,"mutate").mockResolvedValue(state);
    bridge.apiOverride={...api,load:async()=>state};
    await render();
    const button=host.querySelector<HTMLButtonElement>(".user-message .failed-turn button");
    expect(button).toBeTruthy();
    await click(button!);
    expect(mutate).toHaveBeenCalledWith({type:"session.retry",session_id:state.sessions[0].session_id,message_id:"original"});
  });

  it("retains the failure status but offers retry only for forwarded and ordinary input", async () => {
    const fixture = activity("en","single");
    const chat = fixture.sessions[0];
    const plain = {...chat.messages[1], source:null, message_id:"plain"};
    chat.messages = [...chat.messages, plain].flatMap(m => [{...m, status:"sent"}, {
      message_id:"reply-"+m.message_id, role:"assistant" as const, reply_to_message_id:m.message_id,
      source:m.source, content:m===plain?"Legacy":"", error:m===plain?" ":m.source?.kind==="forward"?"Timed out":"", created_at:m.created_at, status:"failed"
    }]);
    localStorage.setItem("skiff.language", "en");
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await openSource("Tasks");
    expect(host.querySelector(".user-message .failed-turn")).toBeNull();
    const rows = [...host.querySelectorAll<HTMLElement>('.assistant-message[data-message-status="failed"]')];
    expect(rows.map(row => row.querySelector(".failed-turn [role=status]")?.textContent)).toEqual(["The reply failed. Try again.", "Timed out", "Legacy"]);
    expect(rows[2].textContent?.split("Legacy")).toHaveLength(2);
    const retries = rows.map(row => row.querySelector<HTMLButtonElement>(".failed-turn button"));
    expect(retries.map(button => button?.textContent)).toEqual([undefined, "Retry", "Retry"]);
    const mutate = vi.spyOn(api, "mutate");
    await click(retries[1]!);
    expect(mutate).toHaveBeenCalledWith({type:"session.retry", session_id:chat.session_id, message_id:"reply-release-forward"});
    await expect(api.mutate({type:"session.retry", session_id:chat.session_id, message_id:"reply-release-collaboration"})).rejects.toMatchObject({status:409});
  });

  it.each([false, true])("resolves a missing source chat for its owner and respects leaving tasks (%s)", async leave => {
    const full = activity("zh","dual");
    const cached = {...full, sessions:full.sessions.slice(1)};
    localStorage.setItem("skiff.preview.v2", JSON.stringify(cached));
    await render();
    await click(titleButton("任务"));
    let finish!: (next:Workspace) => void;
    const load = vi.spyOn(api,"load").mockImplementationOnce(() => new Promise(resolve => { finish=resolve; }));
    await click(host.querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(host.querySelector<HTMLButtonElement>(".task-timeline button")!);
    expect(host.querySelector(".task-detail")).not.toBeNull();
    expect(load).toHaveBeenCalledOnce();
    if (leave) {
      await click(titleButton("技能"));
    }
    await act(async () => finish(full));
    if (leave) expect(document.querySelector(".task-detail")).toBeNull();
    else {
      expect(selected()).toBe("session-release");
      expect(heading()).toBe("开发派派");
    }
  });

  it("never restores a reopened task from a stale history request", async () => {
    const fixture=previewStage2("zh");
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    let finish!: (result:{tasks:Workspace["tasks"]})=>void;
    vi.spyOn(api,"listWorkspaceTasks").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}));
    await render();await click(titleButton("任务"));
    await filterTasks("done");
    const past=fixture.task_history!.pop()!;
    fixture.tasks.push({...past,status:"doing",closed_at:null});
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    await act(async()=>{window.dispatchEvent(new StorageEvent("storage",{key:"skiff.preview.v2"}));await vi.advanceTimersByTimeAsync(150);});
    await act(async()=>finish({tasks:[past]}));
    expect(host.querySelector(".structured-task")).toBeNull();
    await filterTasks("active");
    expect(host.querySelector('[data-task-id="task-preview-history"]')?.getAttribute("data-status")).toBe("doing");
  });
});

describe("chat activity", () => {
  const bookmark = () => host.querySelector<HTMLButtonElement>(".chat-signal");
  const popover = () => document.querySelector(".chat-hub [role=tabpanel]");

  it("hides other chats' work in an idle topic and Main", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.sessions.find(s=>s.session_id==="Dev running")!.last_message_at=new Date().toISOString();
    fixture.workers = ["Dev running","Research history"].map(session_id=>({...previewSeed().workers[0],session_id,worker_id:session_id}));
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派","Dev recent"));
    expect(selected()).toBe("Dev recent");
    expect(findSession("开发派派","Dev running").querySelector('.sidebar-status-mark[data-status="running"]')).not.toBeNull();
    expect(bookmark()).toBeNull();
    await click(findSession("开发派派","Dev running"));
    expect(bookmark()?.textContent).toBe("进行中");
    await click(bookmark()!);
    await click(member("开发派派"));
    expect(selected()).toBe("Dev main");
    expect(host.querySelector(".composer")).not.toBeNull();
    expect(bookmark()).toBeNull();
    expect(popover()).toBeNull();
  });

  it.each(["loaded","paged","403","404","switch"])("locates the receipt's original message in its own session: %s",async mode=>{
    const fixture:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const chat=fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    const original={message_id:"original",role:"assistant" as const,content:"原派发",created_at:chat.updated_at};
    chat.messages=[{message_id:"reply",role:"assistant",content:"",created_at:chat.updated_at,
      task_card:{kind:"receipt",id:"receipt",from_kind:"device",to_kind:"pai",status:"done",receipt_source:"reply",
        reply_to_message_id:original.message_id,created_at:chat.updated_at,created_seq:2,description:"核对结果",need_callback:false}}];
    if(mode==="loaded") chat.messages.unshift(original);
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    const sync=vi.fn<NonNullable<SkiffApi["sync"]>>();
    bridge.apiOverride={...createPreviewApi(storage),sync};
    await render();
    const page={...fixture,sessions:fixture.sessions.map(s=>s===chat?{...s,historyFocus:{messages:[original],before:"",after:"p"}}:s)};
    let finish!: (next:Workspace)=>void;
    if(mode==="switch") sync.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}));
    else if(mode==="403" || mode==="404") sync.mockRejectedValueOnce(new RemoteRequestError("Message unavailable",Number(mode)));
    else sync.mockResolvedValueOnce(page);
    await click(host.querySelector<HTMLButtonElement>(".activity-toggle")!);
    await click(host.querySelector<HTMLButtonElement>(".activity-locate")!);
    if(mode==="loaded") expect(sync).not.toHaveBeenCalled();
    else expect(sync).toHaveBeenCalledWith(expect.objectContaining({history:{id:chat.session_id,through:"original"}}));
    if(mode==="switch"){
      await click(member("开发派派"));
      expect(sync.mock.calls[0][0]?.signal?.aborted).toBe(true);
      await act(async()=>finish(page));
      expect(selected()).toBe("Dev main");
      expect(host.querySelector(".search-message-highlight")).toBeNull();
    } else if(mode==="403" || mode==="404"){
      expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("找不到这条消息");
      expect(host.querySelector(".activity-content")).toBeTruthy();
    } else expect(document.activeElement).toBe(host.querySelector("#message-original.search-message-highlight"));
  });

  it("opens chat task links locally or by exact code, including the full message reader",async()=>{
    const fixture:ReturnType<typeof previewStage2>=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const live=previewStage2("zh").tasks[0], past=previewStage2("zh").task_history![0];
    fixture.tasks=[live];fixture.task_history=[past];
    const chat=fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    chat.messages=[
      {message_id:"reply",role:"assistant",created_at:chat.updated_at,
        content:`[${live.code}](TaSk:${live.code.toLowerCase()}) [失效](task:T-12345) [网页](https://example.org) \n`+
          "[假](task:T-001#x) [恶意](javascript:alert) [伪造](task://example.org) ![图](task:T-001) `[例](task:T-001)`"},
      {message_id:"long",role:"user",content:"预览",created_at:chat.updated_at,full_text_length:2020},
    ];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    const read=vi.spyOn(api,"listWorkspaceTasks");
    bridge.apiOverride={...api,messageFullText:async()=>"文".repeat(2001)+`[${past.code} 历史任务](task:${past.code})`};
    await render();
    const links=()=>document.querySelectorAll<HTMLElement>(".markdown [role=link]");
    const close=()=>click(document.querySelector<HTMLElement>('.task-detail [aria-label="关闭"]')!);
    expect(links()).toHaveLength(2);
    expect(Array.from(host.querySelectorAll(".markdown a"),a=>a.getAttribute("href"))).toEqual(["https://example.org"]);
    await click(links()[0]);
    expect(read).not.toHaveBeenCalled();
    expect(document.querySelector("dialog.message-task .task-detail h2")?.textContent).toBe(live.title);
    expect(document.querySelector("dialog.message-task button.task-owner")).toBeTruthy();
    await close();
    await click(host.querySelector(".read-message")!);
    await click(document.querySelector(".message-reader [role=link]")!);
    expect(read).toHaveBeenCalledWith(expect.any(AbortSignal),undefined,past.code);
    expect(document.querySelector(".message-reader")).toBeNull();
    expect(document.querySelector("dialog.message-task .task-detail h2")?.textContent).toBe(past.title);
    await close();
    let finish!:(result:{tasks:typeof past[]})=>void;
    read.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    await click(links()[1]);
    await click(links()[0]);
    await act(async()=>finish({tasks:[{...past,code:"T-12345"}]}));
    expect(document.querySelectorAll("dialog.message-task")).toHaveLength(1);
    expect(document.querySelector(".task-detail h2")?.textContent).toBe(live.title);
    await close();
    for(const rows of [[],[past],null]){
      if(rows)read.mockResolvedValueOnce({tasks:rows});
      else read.mockRejectedValueOnce(new Error("403"));
      await click(links()[1]);
      expect(document.querySelector(".task-detail")).toBeNull();
      expect(document.querySelector(".toast")?.textContent).toContain("任务不存在或无法查看");
    }
  });

  it("opens a closed handoff task by ID and returns to this chat without entering search or the active list",async()=>{
    const fixture:ReturnType<typeof previewStage2>=JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const past=previewStage2("zh").task_history![0];
    past.activities=["other","file"].map(id=>({id,activity_id:id,task_id:past.id,action_title:"校验插画",activity_type:"device_run",summary:id,status:"done",updated_at:past.updated_at}));
    fixture.task_history=[past];
    const chat=fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    chat.messages=[{message_id:"archive",role:"assistant",content:"",created_at:chat.updated_at,
      task_card:{kind:"request",id:"other",activity_id:"file",task_id:past.id,from_kind:"pai",to_kind:"device",status:"done",
        created_at:chat.updated_at,created_seq:1,description:"校验插画",need_callback:true}}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    const read=vi.spyOn(api,"listWorkspaceTasks");
    await render();
    expect(read).not.toHaveBeenCalled();
    const toggle=host.querySelector<HTMLButtonElement>(".activity-toggle")!;
    await click(toggle);
    const link=host.querySelector<HTMLButtonElement>(".activity-task");
    expect(link?.textContent).toBe("查看动态详情");
    expect(read).toHaveBeenCalledWith(expect.any(AbortSignal),past.id);
    await click(link!);
    expect(document.querySelectorAll(".timeline-detail")).toHaveLength(1);
    expect(document.querySelector(".timeline-detail")?.textContent).toContain("file");
    expect(document.querySelector("dialog.drawer-wide .task-detail h2")?.textContent).toBe(past.title);
    await click(document.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    expect(selected()).toBe(chat.session_id);
    expect(host.querySelector(".activity-content")).toBeTruthy();
    expect(document.querySelector(".task-detail,.global-search")).toBeNull();
    for(const result of [{tasks:[]},{tasks:[{...past,activities:past.activities.slice(0,1)}]},null]) {
      await click(toggle);
      if(result) read.mockResolvedValueOnce(result);
      else read.mockRejectedValueOnce(new Error("403"));
      await click(toggle);
      expect(host.querySelector(".activity-task")).toBeNull();
    }
    await click(toggle);
    let finish!: (result:{tasks:Workspace["tasks"]})=>void;
    read.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}));
    await click(toggle);
    expect(host.querySelector(".activity-task")).toBeNull();
    await click(member("开发派派"));
    await act(async()=>finish({tasks:[past]}));
    expect(selected()).toBe("Dev main");
    expect(document.querySelector(".task-detail")).toBeNull();
  });

  it("counts a device request once, honors workspace ownership and jumps to the existing card", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const chat = fixture.sessions.find(s => s.session_id === "Secretary chat")!;
    const worker = {worker_id:"run", node_id:"node-mac", session_id:chat.session_id, bot_id:chat.bot_id, status:"running" as const,
      title:"整理发布资料", agent_id:"agent", progress:0, detail:""};
    fixture.workers = [worker, {...worker,worker_id:"other",session_id:"Dev running"}];
    chat.messages = [{message_id:"anchor",role:"assistant",content:"",created_at:chat.updated_at,
      task_card:{kind:"request",id:"run",from_kind:"pai",to_kind:"device",status:"running",phase:"running",
        created_seq:1,created_at:chat.updated_at,description:"",need_callback:true}}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    expect(host.querySelector(".composer-overlay [data-kind=device]")).toBeNull();
    expect(bookmark()?.textContent).toBe("进行中");
    expect(host.querySelectorAll(".chat-scroll .handoff-card")).toHaveLength(1);
    expect(host.querySelector(".chat-scroll .worker-card, #message-run, #message-other")).toBeNull();
    await click(bookmark()!);
    await click(popover()!.querySelector<HTMLButtonElement>(".runtime-title")!);
    expect(host.querySelector("#message-anchor.search-message-highlight")).toBeTruthy();
  });

  it("leaves unbound work stoppable without linking to an invented message", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const origin = fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    fixture.workers = [{...previewSeed().workers[0],worker_id:"standalone",bot_id:origin.bot_id,session_id:origin.session_id}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(bookmark()!);
    expect(popover()!.querySelector("button.runtime-title")).toBeNull();
    expect(popover()!.querySelector("button.runtime-stop")).toBeTruthy();
    expect(selected()).toBe(origin.session_id);
    expect(document.querySelector(".task-detail,#message-standalone")).toBeNull();
  });

  it("counts each current background item, jumps to the receiving chat and closes when switching between active chats", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const origin = fixture.sessions.find(s => s.session_id === "Secretary chat")!;
    const target = fixture.sessions.find(s => s.session_id === "Dev recent")!;
    fixture.workers = [origin.session_id,target.session_id,"Dev previous"].map(session_id=>({
      ...previewSeed().workers[0],worker_id:session_id,bot_id:fixture.sessions.find(s=>s.session_id===session_id)!.bot_id,session_id,status:session_id===target.session_id?"running":"queued"}));
    const order = {id:"order",kind:"ask" as const,title:"Review release",status:"running" as const,
      from_bot_id:origin.bot_id,to_bot_id:target.bot_id,origin_session_id:origin.session_id,target_session_id:target.session_id};
    fixture.collaborations = [order,{...order,id:"one-way",title:"One-way notice",expect_reply:false}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    expect(host.querySelectorAll(".composer-overlay [data-kind]")).toHaveLength(0);
    expect(bookmark()?.textContent).toBe("进行中");
    await click(bookmark()!);
    expect(popover()?.querySelectorAll(".chat-hub-row")).toHaveLength(2);
    expect(popover()?.querySelectorAll("[data-kind=device]")).toHaveLength(1);
    const link = popover()?.querySelector<HTMLButtonElement>('[data-kind="collaboration"] button.runtime-title')!;
    expect(link.textContent).toContain(order.title);
    expect(link.textContent).toContain("开发派派");
    expect(popover()?.querySelectorAll('[data-kind="collaboration"]')).toHaveLength(1);
    expect(popover()?.textContent).not.toContain("One-way notice");
    await click(link);
    expect(selected()).toBe(target.session_id);
    expect(bookmark()?.textContent).toBe("进行中");
    expect(popover()).toBeNull();
    await click(bookmark()!);
    expect(popover()?.querySelectorAll("[data-kind=device]")).toHaveLength(1);
    expect(popover()?.querySelector("[data-kind=collaboration]")).toBeNull();
    expect(popover()?.closest("dialog")).not.toBeNull();
    await click(document.querySelector<HTMLButtonElement>(".chat-hub [role=tab]")!);
    await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!);
    expect(selected()).toBe("Dev previous");
    expect(bookmark()?.getAttribute("aria-expanded")).toBe("false");
    expect(popover()).toBeNull();
  });

  it("does not show a pill for an active one-way collaboration alone", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.collaborations = [{id:"one-way",kind:"delegate",title:"Notify design",status:"running",expect_reply:false,
      from_bot_id:"bot-secretary",to_bot_id:"bot-orange",origin_session_id:"Secretary chat",target_session_id:"Dev recent"}];
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    expect(selected()).toBe("Secretary chat");
    expect(bookmark()).toBeNull();
    expect(host.querySelector(".send-button")).not.toBeNull();
    const css = readFileSync(stylesPath,"utf8");
    expect(css).toMatch(/\.send-button\s*\{[^}]*width: 30px;[^}]*height: 30px;[^}]*border-radius: 9999px;/);
    const pill = css.match(/\.runtime-tabs\s+\.running-bookmark\s*\{([^}]*)\}/)?.[1];
    expect(pill).toContain("border-radius:7px;");
    expect(pill).toContain("background:var(--chat-tab);");
    expect(pill).toContain("border:0;");
    expect(pill).not.toContain("box-shadow");
    const runtime = css.match(/\.runtime-panel\s*\{([^}]*)\}/)?.[1];
    expect(runtime).toContain("border-radius:10px;");
    expect(runtime).toContain("background:var(--chat-panel);");
    expect(css).toMatch(/\.composer-overlay\s*\{[^}]*position: absolute;[^}]*pointer-events: none;/);
    expect(css).toContain("box-shadow: var(--chat-panel-shadow)");
  });
});


it.each([true, false])("shows and announces one live list status (compact=%s)", async compact => {
  const base = emptySession("chat", "bot", "Planning");
  const rows = [
    ...(compact ? [] : [{...base, is_main:true}]),
    {...base, session_id:"topic", is_main:false, topic_status:"active" as const},
    {...base, session_id:"archive", is_main:false, topic_status:"archived" as const},
  ];
  const update = async (patch: Partial<Session>, label: string | null) => {
    await act(async () => root.render(<AllSessions lang="en" compact={compact}
      sessions={rows.map(row=>({...row,...patch}))} select={vi.fn()} mutate={vi.fn()}/>));
    const buttons = host.querySelectorAll(".all-session-row .session-row");
    expect(buttons).toHaveLength(rows.length);
    for (const button of buttons) {
      expect(button.getAttribute("aria-description")).toBe(label);
      expect(button.querySelectorAll(".session-status-ring circle")).toHaveLength(label ? 1 : 0);
      expect(button.querySelector("desc, [role=img]")).toBeNull();
    }
  };
  const busy = {status:"running" as const, unread_count:2};
  await update({...busy, needs_you:true}, "Needs you");
  await update(busy, "Running");
  await update({unread_count:2}, "Completed (unread)");
  await update({status:"running"}, "Running");
  await update({}, null);
});

it("protects populated and empty topics and translates the entire delete dialog", async () => {
  const mutate = vi.fn(async () => true);
  const session = {...emptySession("history", "bot", "Release notes"),is_main:false,topic_status:"active" as const};
  for (const empty of [false, true]) {
    const messages = empty ? [] : [{message_id:"m", role:"user" as const, content:"Hello", created_at:session.updated_at}];
    await act(async () => root.render(<AllSessions lang="en" sessions={[{...session, messages}]}
      select={vi.fn()} mutate={mutate}/>));
    await click(host.querySelector<HTMLButtonElement>(".topic-more")!);
    await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
    const dialog = document.querySelector<HTMLDialogElement>("dialog.modal[open]")!;
    expect(dialog.textContent).toContain("Delete topic?");
    expect(dialog.textContent).toContain("Release notes");
    for (const text of ["permanently", "all devices", "Offline devices", "long-term memory stay"]) expect(dialog.textContent).toContain(text);
    expect(dialog.querySelector(".danger")?.textContent).toBe("Delete topic");
    expect(dialog.querySelector(".secondary")?.textContent).toBe("Cancel");
    expect(dialog.querySelector('[aria-label="Close"]')).toBeTruthy();
    await click(dialog.querySelector<HTMLButtonElement>(".secondary")!);
    expect(mutate).not.toHaveBeenCalled();
  }
  await act(async () => root.render(<AllSessions lang="en" sessions={[{...session,unread_count:1,needs_you:true}]} select={vi.fn()} mutate={mutate}/>));
  await click(titleButton("Mark as read"));
  await click(titleButton("Mark as resolved"));
  expect(mutate).toHaveBeenCalledWith({type:"session.read",session_id:"history",through_revision:session.revision});
  expect(mutate).toHaveBeenCalledWith({type:"session.state",session_id:"history",patch:{needs_you:false}});
});

it("keeps only titles in service order and opens the second chat with the same title", async () => {
  const select = vi.fn();
  const rows = ["A", "B", "C"].map((id, i) => ({
    ...emptySession(id, "bot", i===1 ? "A" : id), is_main:false, topic_status:"active" as const, last_message_at: new Date(Date.now()-i*hour).toISOString(),
    last_message_preview: ["A", "Summary", ""][i],
  }));
  await act(async () => root.render(<AllSessions sessions={rows} selected="A" select={select} mutate={vi.fn()}/>));
  const buttons = host.querySelectorAll<HTMLButtonElement>(".all-session-row .session-row");
  expect(buttons[0].getAttribute("aria-current")).toBe("true");
  expect(host.querySelector(".all-sessions time,.all-session-text small")).toBeNull();
  expect([...host.querySelectorAll(".history-title strong")].map(n=>n.textContent)).toEqual(["A","A","C"]);
  await click(buttons[1]);
  expect(select).toHaveBeenCalledWith("B");
});

it("keeps phone history actions separate from the row and confirms a nonempty deletion", async () => {
  const select = vi.fn(), mutate = vi.fn();
  const row = {...emptySession("history", "bot", "Review"), is_main:false, topic_status:"active" as const, last_message_preview: "Ready"};
  await act(async () => root.render(<AllSessions sessions={[row]} select={select} mutate={mutate}/>));
  const action = titleButton("话题操作 Review");
  expect(action.querySelector(".lucide-trash2")).toBeNull();
  await click(action);
  expect(action.getAttribute("aria-expanded")).toBe("true");
  await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
  expect(document.querySelector("dialog.modal")?.textContent).toContain("删除话题？");
  expect(select).not.toHaveBeenCalled();
  expect(mutate).not.toHaveBeenCalled();
});

it("stops a history delete click at the trash button instead of bubbling to row selection", async () => {
  const parentClick = vi.fn(), select = vi.fn(), mutate = vi.fn(async () => true);
  const session = {...emptySession("history", "bot", "已保存的话题"),is_main:false,topic_status:"active" as const};
  await act(async () => root.render(<div onClick={parentClick}><AllSessions sessions={[session]} selected="history" select={select} mutate={mutate}/></div>));
  const row = host.querySelector(".all-session-row.selected")!;
  expect(row.contains(host.querySelector(".session-status-ring"))).toBe(true);
  expect(row.contains(host.querySelector(".all-session-text"))).toBe(true);
  await click(row.querySelector<HTMLButtonElement>(".topic-more")!);
  const remove = document.querySelector<HTMLButtonElement>(".agent-menu .danger")!;
  expect(remove.querySelector(".lucide-trash2")).not.toBeNull();
  await click(remove);
  expect(mutate).not.toHaveBeenCalled();
  await click(document.querySelector<HTMLButtonElement>(".storage-confirm .danger")!);
  expect(mutate).toHaveBeenCalledWith({type:"session.delete",session_id:"history"});
  expect(parentClick).not.toHaveBeenCalled();
  expect(select).not.toHaveBeenCalled();
});

it("opens the embedded account center in preview without navigating or signing out",async()=>{
  await render();const external=vi.spyOn(window,"open");
  await click(host.querySelector<HTMLButtonElement>(".account-button")!);
  await click([...document.querySelectorAll<HTMLButtonElement>(".account-options button")].find(b=>b.textContent?.includes("账号"))!);
  const dialog=document.querySelector<HTMLDialogElement>(".account-center-modal")!;
  expect(dialog.open).toBe(true);expect(dialog.textContent).toContain("昵称 · 点击修改");
  expect(dialog.textContent).toContain("个人访问令牌");
  await click(dialog.querySelector<HTMLButtonElement>(".modal-title button")!);
  expect(document.querySelector(".account-center-modal")).toBeNull();
  expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
  expect(external).not.toHaveBeenCalled();
});

it("does not expose or refresh retired usage on a shortcut or SSE",async()=>{
  let emit:(event?:WorkspaceEvent)=>void=()=>{};
  vi.spyOn(api as Required<SkiffApi>,"subscribe").mockImplementation(async (_user,_signal,listener)=>{emit=listener;});
  const load=vi.spyOn(api,"load");
  localStorage.setItem("skiff.language","en");
  await render();
  await act(async()=>window.dispatchEvent(new KeyboardEvent("keydown",{key:",",ctrlKey:true,bubbles:true,cancelable:true})));
  const dialog=document.querySelector(".settings-dialog")!;
  expect(dialog.textContent).not.toMatch(/Token Usage|Personal Cloud Space/);
  const loads=load.mock.calls.length;
  await act(async()=>{emit({event_id:"1",type:"token_usage.updated",user_id:"fixture",resource_type:"token_usage",resource_id:"fixture",occurred_at:"",payload:{}});});
  expect(api).not.toHaveProperty("tokenUsage");
  expect(load).toHaveBeenCalledTimes(loads);
});

it("opens the central settings dialog by shortcut, switches language on one page without exposing retired directory controls",async()=>{
  bridge.desktop={isDesktop:true,hostname:"Local",appVersion:"0.1.0",runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac",allowed_repos:["/test/desktop"]})} as unknown as DesktopBridge;
  await render();
  const shortcut=(metaKey:boolean)=>act(async()=>window.dispatchEvent(new KeyboardEvent("keydown",{key:",",metaKey,ctrlKey:!metaKey,bubbles:true,cancelable:true})));
  await shortcut(true);await shortcut(false);
  await settlePanels();
  const dialog=document.querySelector<HTMLDialogElement>(".settings-dialog")!;
  expect(document.querySelectorAll(".settings-dialog")).toHaveLength(1);
  expect(dialog.open).toBe(true);expect(dialog.querySelector(".profile-identity")).toBeNull();
  const button=(label:string)=>[...dialog.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent===label)!;
  expect(dialog.querySelector(".account-center-nav")).toBeNull();
  await click(dialog.querySelector<HTMLButtonElement>('[data-detail="language"]')!);
  await click([...dialog.querySelectorAll<HTMLButtonElement>(".language-page button")].find(b=>b.textContent==="English")!);
  await click(dialog.querySelector<HTMLButtonElement>('[aria-label="Back"]')!);
  expect(localStorage.getItem("skiff.language")).toBe("en");expect(dialog.textContent).toContain("Settings");
  expect(dialog.textContent).toContain("Prevent computer sleep");expect(dialog.textContent).toContain("Incoming files directory");expect(dialog.textContent).not.toContain("/test/desktop");
  expect(dialog.textContent).not.toContain("Authorized working directories");
  expect(button("Add directory")).toBeUndefined();
  await click(dialog.querySelector<HTMLButtonElement>('[data-detail="updates"]')!);
  const about = document.querySelector(".about-dialog")!;
  expect(about.textContent).toContain("0.1.0");
  await click(about.querySelector<HTMLButtonElement>('button[aria-label="Back"]')!);
  await click(button("Privacy Policy"));expect(document.body.textContent).toContain("Workspace data");
});

it("uses the system for favicon and the effective app theme for branding, with no icon setting",async()=>{
  document.head.innerHTML=
    '<meta name="theme-color" content="#08090a">'+
    '<link rel="icon" data-app-favicon href="/icon-light.svg">'+
    '<link rel="icon" data-system-dark-favicon media="(prefers-color-scheme: dark)" href="/icon-dark.svg">';
  localStorage.setItem("skiff.appIconVariant.v2","light");
  localStorage.setItem("skiff.appIconVariant","dark");
  await render();
  const assertIcons=(system: "light" | "dark", app = "system")=>{
    expect(document.documentElement.dataset.theme).toBe(app);
    expect(document.querySelector("link[data-app-favicon]")?.getAttribute("href")).toBe(`/icon-${system}.svg`);
  };
  const setSystem=async(light:boolean)=>act(async()=>{systemLight=light;themeListeners.forEach(fn=>fn());});
  assertIcons("dark");
  expect(document.querySelector("link[data-system-dark-favicon]")).toBeNull();
  await setSystem(true);
  assertIcons("light");
  expect(document.querySelector('meta[name="theme-color"]')?.getAttribute("content")).toBe("#ffffff");

  await act(async()=>window.dispatchEvent(new KeyboardEvent("keydown",{key:",",ctrlKey:true,bubbles:true,cancelable:true})));
  const dialog=document.querySelector<HTMLDialogElement>(".settings-dialog")!;
  const selectTheme=async(value:string)=>{
    const open=dialog.querySelector<HTMLButtonElement>('[data-detail="appearance"]');
    if(open) await click(open);
    await click(dialog.querySelector<HTMLButtonElement>(`.theme-options [value="${value}"]`)!);
  };
  expect(dialog.textContent).not.toContain("应用图标");
  await selectTheme("dark");
  assertIcons("light","dark");
  await setSystem(false);
  assertIcons("dark","dark");
  await selectTheme("light");
  assertIcons("dark","light");
  await click(dialog.querySelector<HTMLButtonElement>('[aria-label="返回"]')!);
  await click(dialog.querySelector<HTMLButtonElement>('[data-detail="language"]')!);
  await click([...dialog.querySelectorAll<HTMLButtonElement>(".language-page button")].find(b=>b.textContent==="English")!);
  await click(dialog.querySelector<HTMLButtonElement>('[aria-label="Back"]')!);
  expect(dialog.textContent).not.toContain("App Icon");
  await selectTheme("system");
  assertIcons("dark");

  expect(document.querySelectorAll('link[rel="icon"]')).toHaveLength(1);
  expect(localStorage.getItem("skiff.appIconVariant.v2")).toBe("light");
  expect(localStorage.getItem("skiff.appIconVariant")).toBe("dark");
});

it("shows the managed host with a status dot and excludes temporary browsers", async () => {
  localStorage.setItem("skiff.language","en");
  await render();
  await click(titleButton("Devices"));
  const rows = [...host.querySelectorAll(".context-sidebar .device-node-card")];
  const names = rows.map(row => row.querySelector("strong")!.textContent!);
  expect(names.indexOf("Android")).toBeGreaterThanOrEqual(0);
  expect(names[0]).toBe(previewSeed().nodes.find(n=>n.type==="cloud")!.name);
  expect(rows[0].textContent).not.toContain(" / ");
  expect(rows[0].querySelector(".status-dot")).not.toBeNull();
  expect(names).not.toContain("Safari · iPad");
  expect(rows[0].classList.contains("selected")).toBe(true);
});

it("shows remote devices without duplicate detail headers or lost actions",async()=>{
  await render();
  await click(titleButton("设备"));
  const devices=[...host.querySelectorAll(".device-node-card")];
  const labels = devices.map(row => row.querySelector("strong")!.textContent!);
  expect(labels[0]).toBe("云电脑");
  expect(labels.slice(1)).toEqual(labels.slice(1).sort((a,b)=>a.localeCompare(b,"zh",{numeric:true})));
  expect(host.querySelector(".cloud-computer,.cloud-storage")).toBeNull();
  for(const row of devices.slice(1)){
    expect(row.querySelector(".linear-pill,.node-metrics-line")).toBeNull();
    expect(row.querySelector(".node-card-heading strong")).not.toBeNull();
    expect(row.querySelector(".device-status")!.textContent).toMatch(/^(正在执行|在线|离线)$/);
    expect(row.querySelector(".status-dot")).not.toBeNull();
  }
  const css=readFileSync(stylesPath,"utf8");
  expect(css).toMatch(/\.sidebar-head\.workspace-page-header\s*\{[^}]*box-shadow:\s*none/);
  expect(css).toMatch(/\.workspace-page-header\s*\{[^}]*height:\s*var\(--titlebar-height\)[^}]*inset 0 -1px/);
  await click([...host.querySelectorAll<HTMLButtonElement>(".list-row")].find(b=>b.textContent?.includes("MacBook Pro"))!);
  expect(host.querySelector(".detail-view > header")).toBeNull();
  expect(host.querySelector(".work-directory-list")).toBeNull();
  expect(host.textContent).not.toContain("在设置中管理");
  expect([...host.querySelectorAll(".section-heading h3")].map(h=>h.textContent)).toEqual(["设备信息","存储空间","智能体","第三方工具"]);
  expect(host.querySelector(".working-folders")).toBeNull();
  expect(host.querySelector(".node-title-row .node-more")).not.toBeNull();
  expect(host.querySelector(".node-title-row .toggle")).toBeNull();
  expect(host.querySelector(".node-add-agent")?.getAttribute("title")).toBe("管理智能体");
  await click(host.querySelector<HTMLButtonElement>(".node-more")!);
  expect([...document.querySelectorAll(".node-menu button")].map(b=>b.textContent)).toEqual(["暂停使用","客户端更新","发送文件","开启终端","远程桌面","修改设备名称","删除设备"]);
  const remove=document.querySelector<HTMLButtonElement>(".node-menu .device-delete")!;
  expect(remove.disabled).toBe(true);
  await click(remove);
  expect(document.querySelector("dialog")).toBeNull();
  await click(host.querySelector<HTMLButtonElement>(".node-more")!);
  expect(host.querySelector(".node-more")).not.toBeNull();
  await click(titleButton("技能"));
  await click([...host.querySelectorAll<HTMLButtonElement>(".list-row")].find(b=>b.textContent?.includes("代码审查"))!);
  expect(host.querySelector(".detail-view > header")).toBeNull();expect(host.querySelector('.detail-title-row button[aria-label="技能更多操作"]')).not.toBeNull();
});

it("pauses and restores the local device without stopping its host",async()=>{
  const stopRunner=vi.fn(),startRunner=vi.fn();
  bridge.desktop={isDesktop:true,hostname:"MacBook Pro",runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),stopRunner,startRunner} as unknown as DesktopBridge;
  await render();await click(titleButton("设备"));
  const row=()=>[...host.querySelectorAll<HTMLButtonElement>(".device-node-card")].find(b=>b.textContent?.includes("MacBook Pro"))!;
  await click(row());
  for (const label of ["暂停使用","允许使用"]) {
    expect(host.querySelector('.node-title-row [role=switch],.device-work')).toBeNull();
    await click(host.querySelector<HTMLButtonElement>(".node-title-row .node-more")!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".node-menu button")].find(b=>b.textContent===label)!);
    await act(async()=>{await vi.advanceTimersByTimeAsync(140);});
    expect(row().textContent?.includes("已暂停使用")).toBe(label==="暂停使用");
    expect(host.querySelector(".device-runtime")?.textContent?.includes("已暂停使用")).toBe(label==="暂停使用");
  }
  expect(stopRunner).not.toHaveBeenCalled();expect(startRunner).not.toHaveBeenCalled();
});

it("routes desktop receive success and failure into the unified toast queue",async()=>{
  let receive:(event:{message:string;record?:import("./api/nodeCapabilities").Transfer})=>void=()=>{};
  bridge.desktop={isDesktop:true,hostname:"Local",runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"}),onTransferResult:listener=>{receive=listener;return()=>{};}} as DesktopBridge;
  await render();
  const record={id:"receive-1",file_name:"report.txt",file_size:5,source_node_id:null,target_node_id:"node-mac",sha256:"fixture",status:"completed" as const,saved_path:"/tmp/report.txt",error_message:"",created_at:new Date().toISOString()};
  await act(async()=>receive({message:"complete",record}));
  const toast=()=>document.querySelector(".toast");
  expect(toast()?.textContent).toContain("已接收「report.txt」");expect(toast()?.textContent).toContain("/tmp/report.txt");
  await click(toast()!.querySelector("button")!);
  await act(async()=>receive({message:"failed",record:{...record,id:"receive-2",status:"failed",saved_path:"",error_message:"直连失败"}}));
  expect(toast()?.getAttribute("data-tone")).toBe("error");expect(toast()?.textContent).toContain("点对点连接失败，请检查双方网络后重试。");
});

it("opens Updates from mobile Me without identifying the browser as an installed client",async()=>{
  localStorage.setItem("skiff.language","en");
  await render(390);
  await click([...host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")].find(b=>b.textContent==="Me")!);
  const links = [...host.querySelectorAll<HTMLButtonElement>(".profile-page button")].filter(b=>b.getAttribute("aria-label")==="PaiCo");
  expect(links).toHaveLength(1);
  await click(links[0]);
  const dialog = document.querySelector(".about-dialog")!;
  expect(dialog.querySelector(".updates")).toBeTruthy();
  expect(dialog.textContent).toContain("Web version");
  expect(dialog.textContent).not.toMatch(/Update and restart|Up to date/);
});

it("does not expose native local-device permissions in a regular Web settings dialog",async()=>{
  const {SettingsDialog}=await import("./components/SettingsDialog");
  await act(async()=>root.render(<SettingsDialog lang="en" preview={false} initialTab="device" close={()=>{}} language="system" setLanguage={()=>{}} theme="system" setTheme={()=>{}}/>));
  const dialog=document.querySelector(".settings-dialog")!;
  expect(dialog.querySelector(".account-center-nav,.receive-directory,.folder-permissions-setting,.storage-more")).toBeNull();
  await click(dialog.querySelector<HTMLButtonElement>('[data-settings="about"] button')!);
  expect(document.querySelector(".about-dialog")?.textContent).toContain("Web version");
});

it("resolves both preview worker questions in the conversation and replaces the controls with final status",async()=>{
  const state = previewSeed();
  localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派","文档访问权限"));
  const card = () => host.querySelector<HTMLElement>(".worker-decision-card")!;
  expect(card().textContent).toContain("系统权限受阻");
  expect((host.querySelector(".composer-attach") as HTMLButtonElement).disabled).toBe(false);
  await click(host.querySelector<HTMLButtonElement>(".decision-option")!);
  await click(card().querySelector("button.primary")!);
  expect(card().querySelector("button")).toBeNull();
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("已完成决策");
  expect(host.textContent).toContain("任务已恢复并模拟完成");
  expect(storedSessions().find(s=>s.session_id==="session-preview-permission")?.needs_you).toBe(false);
  await click(findSession("开发派派","文档整理方案"));
  expect(card().textContent).toContain("需要决策");
  await typeText(card().querySelector("input")!, "保留文档日期");
  await click(card().querySelector(".worker-decision-cancel")!);
  expect(card().querySelector("button")).toBeNull();
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("已取消");
  expect(host.textContent).toContain("任务已取消");
});

it("resolves two waiting worker cards independently, including the earlier card and a fallback cancellation",async()=>{
  const state=previewSeed();
  const first=state.sessions.find(s=>s.session_id==="session-preview-permission")!;
  const second=state.sessions.find(s=>s.session_id==="session-preview-decision")!.messages[1];
  const decision=second.question_card!.worker_decision!;
  decision.options=decision.options.filter(o=>o.id!=="cancel");
  first.messages.push(second);
  state.sessions=state.sessions.filter(s=>s.session_id!=="session-preview-decision");
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派","文档访问权限"));
  const cards=()=>[...host.querySelectorAll<HTMLElement>(".worker-decision-card:has(button)")];
  const primary=()=>cards().map(c=>c.querySelector<HTMLButtonElement>("button.primary")!);
  expect(cards()).toHaveLength(2);
  expect(primary().every(b=>b.disabled)).toBe(true);
  const mutate=vi.spyOn(api,"mutate");
  await click(host.querySelector<HTMLButtonElement>(".decision-option")!);
  await click(primary()[0]);
  expect(mutate).toHaveBeenCalledWith(expect.objectContaining({type:"worker.decision",worker_id:first.messages[1].question_card!.worker_decision!.worker_id}));
  expect(cards()).toHaveLength(1);
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("已完成决策");
  expect(primary()[0].disabled).toBe(true);
  expect((host.querySelector(".composer-attach") as HTMLButtonElement).disabled).toBe(false);
  await click(cards()[0].querySelector<HTMLButtonElement>(".worker-decision-cancel")!);
  expect(mutate).toHaveBeenCalledWith(expect.objectContaining({type:"worker.decision",worker_id:decision.worker_id,question_id:decision.question_id,option_id:"cancel"}));
  expect(cards()).toHaveLength(0);
  expect([...host.querySelectorAll(".worker-decision-badge")].map(c=>c.textContent)).toEqual(["已完成决策","已取消"]);
  expect((host.querySelector(".composer-attach") as HTMLButtonElement).disabled).toBe(false);
});

it("disables waiting worker controls when this conversation is actively sending", async()=>{
  const state=previewSeed();
  const session=state.sessions.find(s=>s.session_id==="session-preview-permission")!;
  session.status="running";
  session.active_turn_id="turn-in-progress";
  session.messages.push(state.sessions.find(s=>s.session_id==="session-preview-decision")!.messages[1]);
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派","文档访问权限"));
  expect(host.querySelectorAll(".worker-decision-card")).toHaveLength(2);
  expect([...host.querySelectorAll<HTMLButtonElement>(".worker-decision-actions button")].every(b=>b.disabled)).toBe(true);
});

it("renders an expired worker decision as status rather than offering another answer", async () => {
  const state = previewSeed();
  const session = state.sessions.find(s=>s.session_id==="session-preview-permission")!;
  session.messages[1].card_status = "expired";
  session.unread_count = 1;
  session.needs_you = false;
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派","文档访问权限"));
  expect(host.querySelector(".worker-decision-card button")).toBeNull();
  expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("已失效");
  expect((host.querySelector(".composer-attach") as HTMLButtonElement).disabled).toBe(false);
});

describe("active Worker cancellation from chat and activity bookmark", () => {
  const confirmStop=()=>click(document.querySelector<HTMLButtonElement>(".chat-stop .danger")!);
  it.each(["queued","running"] as const)("cancels a %s Worker from the activity bar by ID, even while the session is running", async status => {
    const fixture = previewSeed();
    const session = fixture.sessions.find(s => s.session_id === "session-preview-decision")!;
    const id = session.messages[1].question_card!.worker_decision!.worker_id;
    session.messages[1].card_status = "confirmed";
    fixture.workers.find(w => w.worker_id === id)!.status = status;
    session.status = "running";
    session.needs_you = false;
    session.last_message_at = new Date().toISOString();
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派","文档整理方案"));
    expect(host.querySelector(".worker-card")).toBeNull();
    await click(host.querySelector<HTMLButtonElement>('.chat-signal')!);
    const cancel = document.querySelector<HTMLButtonElement>(".runtime-stop")!;
    expect(cancel.title).toMatch(/^停止 .+ 执行$/);
    expect(cancel.disabled).toBe(false);
    expect(host.querySelectorAll(".worker-card .worker-cancel")).toHaveLength(0);
    const spy = vi.spyOn(api,"cancelWorkers");
    await click(cancel);
    expect(spy).not.toHaveBeenCalled();
    await confirmStop();
    expect(spy).toHaveBeenCalledExactlyOnceWith(session.session_id,[id]);
    expect(host.querySelector(".worker-card")).toBeNull();
    expect(host.querySelectorAll(".worker-card .worker-cancel")).toHaveLength(0);
    expect(host.querySelector(".worker-decision-badge")?.textContent).toBe("已完成决策");
    expect(storedSessions().find(s=>s.session_id===session.session_id)).toMatchObject({status:"idle",needs_you:false});
  });

  it("keeps the composer clear when only a background report is pending", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const session = fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    session.status="running";
    session.runtime_activity={running:true,active_turn:false,running_workers:0,active_collaborations:0,pending_receipts:1,queued_messages:0};
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    localStorage.setItem("skiff.language","en");
    await render();
    expect(host.querySelector(".session-runtime,.stop-response")).toBeNull();
    expect(host.querySelector(".runtime-stop,.assistant-message[aria-hidden=true],[data-live-stream=true]")).toBeNull();
    expect(host.querySelector<HTMLTextAreaElement>(".composer textarea")?.disabled).toBe(false);
  });

  it("lists each active Worker in a conversation, cancels the selected queued task without navigating, and preserves the other running task", async () => {
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    const session = fixture.sessions.find(s=>s.session_id==="Secretary chat")!;
    const run = {...previewSeed().workers[0],bot_id:session.bot_id,session_id:session.session_id};
    fixture.workers = [{...run,worker_id:"queue-id",status:"queued"},{...run,worker_id:"qa",status:"queued",stop_id:"resumed"},
      {...run,worker_id:"running-id",node_id:"dev",started_at:new Date(Date.now()-93000).toISOString()},
      {...run,worker_id:"finished",status:"completed"},{...run,worker_id:"waiting",node_id:"other",status:"waiting_user"}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    localStorage.setItem("skiff.language","en");
    await render();
    const before = selected();
    const bookmark = host.querySelector<HTMLButtonElement>(".chat-signal")!;
    expect(bookmark.textContent).toBe("In progress");
    await click(bookmark);
    const popover = document.querySelector(".chat-hub [role=tabpanel]")!;
    const rows = [...popover.querySelectorAll(".chat-hub-row")];
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain("Queued");
    expect(rows[1].querySelector("time")?.textContent).toBe("01:33");
    expect(popover.closest("dialog")).not.toBeNull();
    expect(rows[1].querySelector(".runtime-stop")?.getAttribute("title")).toMatch(/^Stop .+ execution$/);
    const spy = vi.spyOn(api,"cancelWorkers");
    await click(rows[0].querySelector<HTMLButtonElement>(".runtime-stop")!);
    await click(document.querySelector<HTMLButtonElement>(".chat-stop .secondary")!);
    expect(spy).not.toHaveBeenCalled();
    await click(rows[0].querySelector<HTMLButtonElement>(".runtime-stop")!);
    await confirmStop();
    expect(spy).toHaveBeenCalledExactlyOnceWith(session.session_id,["queue-id","resumed"]);
    expect(selected()).toBe(before);
    expect((await api.load()).workers.map(w=>w.status)).toEqual(["canceled","canceled","running","completed","waiting_user"]);
    expect(document.querySelectorAll(".chat-hub .chat-hub-row")).toHaveLength(1);
    await click(document.querySelector<HTMLButtonElement>("dialog .runtime-stop")!);
    await confirmStop();
    expect(spy).toHaveBeenLastCalledWith(session.session_id,["running-id"]);
    expect(selected()).toBe(before);
    expect(document.querySelector(".chat-hub .chat-hub-row")).toBeNull();
    expect(host.querySelector(".chat-signal")).toBeNull();
  });

  it("retains a cancellation entry after a decision is handled even without a message-level Worker summary, shares pending state and allows retry after failure", async () => {
    const fixture=previewSeed();
    const session=fixture.sessions.find(s=>s.session_id==="session-preview-decision")!;
    const id=session.messages[1].question_card!.worker_decision!.worker_id;
    localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
    // Model a server that accepts Continue but has not dispatched the resumed Worker yet.
    const originalMutate=api.mutate;
    vi.spyOn(api,"mutate").mockImplementation(async action=>{
      const next=await originalMutate(action);
      if(action.type==="worker.decision"){
        const resumed=next.sessions.find(s=>s.session_id===session.session_id)!;
        resumed.status="running";
        resumed.messages.pop(); // No final result yet.
        const worker=next.workers.find(w=>w.worker_id===id)!;
        Object.assign(worker,{status:"queued",progress:0,progress_known:false,detail:""});
        localStorage.setItem("skiff.preview.v2",JSON.stringify(next));
      }
      return next;
    });
    await render();
    await click(member("开发派派"));
    await click(findSession("开发派派","文档整理方案"));
    await click(host.querySelector<HTMLButtonElement>(".decision-option")!);
    await click(host.querySelector<HTMLButtonElement>(".worker-decision-card button.primary")!);
    expect(host.querySelector(".worker-decision-card button")).toBeNull();
    expect(host.querySelector(".worker-card")).toBeNull();
    await click(host.querySelector<HTMLButtonElement>('.chat-signal')!);
    const cancel=document.querySelector<HTMLButtonElement>("dialog .runtime-stop")!;
    const original=api.cancelWorkers;
    let reject!: (reason: Error)=>void;
    const spy=vi.spyOn(api,"cancelWorkers").mockImplementationOnce(()=>new Promise<number>((_,fail)=>{reject=fail;}));
    await click(cancel);
    await confirmStop();
    expect(cancel.disabled).toBe(true);
    await click(cancel);
    expect(spy).toHaveBeenCalledExactlyOnceWith(session.session_id,[id]);
    await act(async()=>reject(Error("offline")));
    expect(cancel.disabled).toBe(false);
    expect(document.body.textContent).toContain("无法取消任务，请重试。");
    spy.mockImplementation(original);
    await click(cancel);
    await confirmStop();
    expect(spy).toHaveBeenCalledTimes(2);
    expect(host.querySelectorAll(".worker-card .worker-cancel")).toHaveLength(0);
    expect(document.querySelector("dialog .runtime-stop")).toBeNull();
  });
});


describe("foreground workspace recovery",()=>{
  it("keeps a healthy visible stream across focus and replaces it after suspension",async()=>{
    const signals:AbortSignal[]=[];
    const activeStreams=vi.fn(async()=>[]);
    bridge.apiOverride={...api,activeStreams,subscribe:async(_user,signal,emit,_lost,ready)=>{
      signals.push(signal);ready?.();emit();
    }};
    const hidden=vi.spyOn(document,"hidden","get").mockReturnValue(false);
    await render();
    const focus=()=>act(async()=>{window.dispatchEvent(new Event("focus"));await vi.advanceTimersByTimeAsync(1500);});
    await focus();
    await focus();
    expect(signals).toHaveLength(1);
    expect(activeStreams).toHaveBeenCalledOnce();
    hidden.mockReturnValue(true);
    await act(async()=>{document.dispatchEvent(new Event("visibilitychange"));});
    hidden.mockReturnValue(false);
    await focus();
    expect(signals[0].aborted).toBe(true);
    expect(signals).toHaveLength(2);
    expect(activeStreams).toHaveBeenCalledTimes(2);
  });

  it.each(["visibilitychange","pageshow","focus","online"])("interrupts 15s backoff and replaces the dormant stream on %s",async event=>{
    const fixture=previewSeed();
    const load=vi.spyOn(api,"load").mockResolvedValueOnce(fixture).mockRejectedValue(Error("offline"));
    const attempts:{signal:AbortSignal;emit:(event?:WorkspaceEvent)=>void}[]=[];
    vi.spyOn(api as Required<SkiffApi>,"subscribe").mockImplementation((_uid,signal,emit)=>new Promise(resolve=>{
      attempts.push({signal,emit});signal.addEventListener("abort",()=>resolve(),{once:true});
    }));
    const hidden=vi.spyOn(document,"hidden","get").mockReturnValue(true);
    await render();
    expect(attempts).toHaveLength(1);
    await act(async()=>attempts[0].emit());
    for(const ms of [100,1000,2000,4000,8000])await act(async()=>vi.advanceTimersByTimeAsync(ms));
    expect(load).toHaveBeenCalledTimes(6);
    const latest={...fixture,nodes:fixture.nodes.map(node=>({...node,online:true}))};
    load.mockResolvedValue(latest);
    hidden.mockReturnValue(false);
    await act(async()=>{(event==="visibilitychange"?document:window).dispatchEvent(new Event(event));});
    expect(load).toHaveBeenCalledTimes(7);
    expect(attempts).toHaveLength(2);
    expect(attempts[0].signal.aborted).toBe(true);
    expect(attempts[1].signal.aborted).toBe(false);
    await act(async()=>{window.dispatchEvent(new Event("focus"));window.dispatchEvent(new Event("pageshow"));document.dispatchEvent(new Event("visibilitychange"));});
    expect(load).toHaveBeenCalledTimes(7);
    expect(attempts).toHaveLength(2);
    await act(async()=>vi.advanceTimersByTimeAsync(15_000));
    expect(load).toHaveBeenCalledTimes(7);
  });
});

it("localizes only the default protected member, without renaming it or changing its avatar",async()=>{
  const state=previewSeed(), ella=state.bots.find(b=>b.kind==="secretary")!;
  expect(memberDisplayName({...ella,name:"我的助手"},"en")).toBe("我的助手");
  expect(memberDisplayName({...ella,kind:"member",name:"小秘书"},"en")).toBe("小秘书");
  ella.name="小秘书";state.sessions=[];
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));localStorage.setItem("skiff.language","en");
  await render();
  expect(member("Ella")).toBeTruthy();
  expect(heading()).toBe("Ella");
  expect(member("Ella").querySelector(":scope > svg")).toBeNull();
  expect(ownList("Ella")).toBeNull();
  expect(host.querySelector(".chat-sidebar .sidebar-head h2")?.textContent).toBe("Chats");
  expect(host.querySelectorAll(".context-sidebar .sidebar-head")).toHaveLength(1);
  const panel=await openDetails("en");
  expect(panel.querySelector(".tabs")).toBeNull();
  expect(panel.querySelector(".member-profile-heading strong")?.textContent).toBe("Ella");
  expect((await api.load()).bots.find(b=>b.kind==="secretary")).toMatchObject({name:"小秘书",avatar:ella.avatar});
});

describe("workspace delta and multi-device streaming renderer",()=>{
  const streamID="Dev recent",turn="turn-live",at=()=>new Date().toISOString();
  const event=(type:string,seq:number,payload:Record<string,unknown>={},id=streamID):WorkspaceEvent=>({event_id:type+seq,type:"chat.stream."+type,user_id:"user-owner",resource_type:"session",resource_id:id,occurred_at:at(),payload:{session_id:id,bot_id:"bot-orange",turn_id:turn,seq,...payload}});
  function fixture() {
    let state:Workspace=JSON.parse(localStorage.getItem("skiff.preview.v2")!),emit!:(event?:WorkspaceEvent)=>void;
    const load=vi.fn(async()=>state),sync=vi.fn(async()=>state),activeStreams=vi.fn(async()=>[] as NonNullable<Awaited<ReturnType<NonNullable<SkiffApi["activeStreams"]>>>>);
    let disconnect:(()=>void)|undefined;
    bridge.apiOverride={...api,load,sync,activeStreams,subscribe:async (_uid,_signal,listener,lost)=>{emit=listener;disconnect=lost;}};
    const revise=(patch:Partial<Session>,id=streamID)=>{state={...state,sessions:state.sessions.map(s=>s.session_id===id?{...s,...patch}:s)};return state;};
    const sendEvent=async (change?:WorkspaceEvent,advance=0)=>act(async()=>{emit(change);if(advance)await vi.advanceTimersByTimeAsync(advance);});
    return {load,sync,activeStreams,revise,sendEvent,disconnect:()=>act(()=>disconnect?.()),state:()=>state};
  }
  const userMessage=()=>({message_id:"live-user",role:"user" as const,turn_id:turn,content:"从另一个端发来的问题",created_at:at()});
  const finalMessage=()=>({message_id:"live-assistant",role:"assistant" as const,turn_id:turn,content:"第一段第二段",created_at:at()});
  const bubbles=()=>host.querySelectorAll(".assistant-message[data-live-stream=true]");
  const elapsed=()=>host.querySelector(".stream-thinking .thinking-time")?.textContent || "";
  const tick=(ms:number)=>act(async()=>vi.advanceTimersByTimeAsync(ms));
  const compaction=()=>({message_id:"m1",role:"system",status:"sent",content:"",created_at:at(),
    context_compaction:{summarized_messages:18}} as const);
  it("recovers a stream gap after a rejected first read without another event",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    f.revise({status:"running",active_turn_id:turn,messages:[userMessage()]});
    await f.sendEvent(event("start",0),150);
    f.activeStreams.mockClear().mockRejectedValueOnce(Error("offline"))
      .mockResolvedValue([{session_id:streamID,bot_id:"bot-orange",turn_id:turn,seq:3,text:"完整正文"}]);
    await f.sendEvent(event("delta",3,{delta:"文"}),2000);
    expect(f.activeStreams).toHaveBeenCalledTimes(2);
    expect(bubbles()[0].textContent).toContain("完整正文");
  });
  it("bounds gap reads and takes the final transcript even after exhausted retries",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    f.revise({status:"running",active_turn_id:turn,messages:[userMessage()]});
    await f.sendEvent(event("start",0),150);
    f.activeStreams.mockClear().mockRejectedValue(Error("offline"));
    await f.sendEvent(event("delta",3,{delta:"文"}),10000);
    expect(f.activeStreams).toHaveBeenCalledTimes(4);
    f.revise({status:"idle",active_turn_id:null,messages:[userMessage(),finalMessage()]});
    await f.sendEvent(event("end",4,{status:"completed",message_id:"live-assistant"}),150);
    expect(bubbles()).toHaveLength(0);
    expect(host.querySelector(".chat-scroll")?.textContent).toContain(finalMessage().content);
  });
  it("shows thinking time only after three active seconds and keeps it across sessions, reconnect and context compaction",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    const user=userMessage();
    f.revise({status:"running",messages:[{...user,status:"queued"}]});
    await f.sendEvent(undefined,5000);
    expect(elapsed()).toBe("");
    f.revise({active_turn_id:turn,messages:[user]});
    await f.sendEvent(event("start",0),150);
    await tick(2849);
    expect(elapsed()).toBe("");
    const dots=host.querySelector(".stream-thinking");
    vi.mocked(HTMLElement.prototype.scrollTo).mockClear();
    f.sync.mockClear();
    await tick(1);
    expect(elapsed()).toBe("已思考 3 秒");
    await f.sendEvent(event("start",0));
    await tick(1000);
    expect(elapsed()).toBe("已思考 4 秒");
    expect(host.querySelector(".stream-thinking")).toBe(dots);
    expect(HTMLElement.prototype.scrollTo).not.toHaveBeenCalled();
    expect(f.sync).not.toHaveBeenCalled();
    await f.disconnect();
    await tick(65000);
    expect(elapsed()).toBe("");
    f.revise({messages:[user,compaction()]});
    f.activeStreams.mockResolvedValue([{session_id:streamID,bot_id:"bot-orange",turn_id:turn,seq:0,text:""}]);
    await f.sendEvent(undefined);
    expect(elapsed()).toBe("");
    await tick(150);
    expect(elapsed()).toBe("已思考 4 秒");
    expect(host.querySelector('[role="note"]')?.textContent).toBe("已整理较早对话上下文");
    await click(member("开发派派"));
    expect(elapsed()).toBe("");
    await tick(56000);
    await click(findSession("开发派派",streamID));
    expect(elapsed()).toBe("已思考 1 分");
    await tick(23000);
    expect(elapsed()).toBe("已思考 1 分 23 秒");
    await tick(3600000);
    expect(elapsed()).toBe("已思考 1 小时 1 分 23 秒");
    const hidden=vi.spyOn(document,"hidden","get").mockReturnValue(true);
    await act(async()=>{document.dispatchEvent(new Event("visibilitychange"));});
    await tick(9000);
    expect(elapsed()).toBe("");
    hidden.mockReturnValue(false);
    await act(async()=>{document.dispatchEvent(new Event("visibilitychange"));});
    await f.sendEvent(undefined,150);
    expect(elapsed()).toBe("已思考 1 小时 1 分 23 秒");
    f.revise({needs_you:true,messages:[user,{...finalMessage(),content:"",question_card:{kind:"agent-approval",approval_id:"approval"}}]});
    await f.sendEvent(undefined,150);
    expect(elapsed()).toBe("");
    expect(host.querySelector(".stream-thinking")).toBeNull();
    expect(host.querySelector(".chat-area")?.getAttribute("data-active-turn")).toBe("false");
    f.revise({needs_you:false,messages:[user]});
    await f.sendEvent(undefined,4000);
    expect(elapsed()).toBe("");
  });
  it("keeps tool progress off the transcript, including old groups and streamed replies",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    const user=userMessage();
    const one={id:"a",label:"查看设备",label_en:"Checking devices",status:"succeeded" as const};
    const group={message_id:"tools",role:"system" as const,status:"sent",content:"",activity_turn_id:turn,
      created_at:at(),tool_steps:[{...one,status:"running" as const}]};
    const change={...event("start",0),type:"message.created",resource_type:"message",resource_id:"tools",payload:{session_id:streamID}};
    f.revise({status:"running",active_turn_id:turn,messages:[user]});
    await f.sendEvent(event("start",0),150);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    f.revise({messages:[{...group,message_id:"stale",activity_turn_id:"old"},user,group]});
    await f.sendEvent(change,150);
    expect(host.querySelector('#message-tools,#message-stale,.tool-steps,.memory-update')).toBeNull();
    const thinking=host.querySelector(".stream-thinking");
    expect(thinking).toBeTruthy();
    await tick(12000);
    expect(elapsed()).toBe("已思考 12 秒");
    const failure={...one,id:"b",label:"读取技能",label_en:"Reading skill",status:"failed" as const};
    const completed={...group,tool_steps:[one,failure,{...one,id:"c",status:"canceled" as const}]};
    f.revise({messages:[user,completed]});
    await f.sendEvent({...change,event_id:"finish"},150);
    expect(host.querySelector("#message-tools,.tool-steps")).toBeNull();
    expect(host.querySelector(".stream-thinking")).toBe(thinking);
    expect(elapsed()).toBe("已思考 12 秒");
    expect(host.querySelector(".chat-scroll")?.textContent).not.toMatch(/读取技能|查看设备/);
    let reads=0;
    const old=Array.from({length:1000},(_,i)=>({...completed,message_id:"old"+i,activity_turn_id:"old"+i,
      tool_steps:[one,{...one,id:"d",get label(){reads++;return "核对文件";}}]}));
    f.revise({messages:[...old,user,completed]});
    await f.sendEvent({...change,event_id:"history"},150);
    expect(host.querySelector(".tool-steps")).toBeNull();
    reads=0;
    await f.sendEvent(event("delta",1,{delta:"第一段"}));
    await f.sendEvent(event("delta",2,{delta:"第二段"}));
    expect(bubbles()[0].textContent).toContain("第一段第二段");
    expect(reads).toBe(0);
  });
  it("memory update and context compaction refresh only the original session and preserve live text, focus and reading position",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    const user=userMessage();
    f.revise({status:"running",active_turn_id:turn,messages:[user]});
    await f.sendEvent(event("start",0),150);
    await f.sendEvent(event("delta",1,{delta:"第一段"}));
    const bubble=bubbles()[0], input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    input.focus();
    vi.mocked(HTMLElement.prototype.scrollTo).mockClear();
    const memory={message_id:"memory",role:"system",status:"sent",content:"",created_at:at(),
      memory_update:{added:1,edited:1,removed:2}} as const;
    const change={...event("start",0),type:"message.created",resource_type:"message",resource_id:"memory",
      payload:{session_id:streamID,operation:"insert",role:"system",created_at:memory.created_at,memory_update:memory.memory_update}};
    const pills=()=>host.querySelectorAll(".memory-update");
    await f.sendEvent({...change,type:"bot.updated",resource_type:"bot",resource_id:"bot-orange",payload:{}},150);
    expect(pills()).toHaveLength(0);
    expect(f.sync).toHaveBeenLastCalledWith(expect.objectContaining({domains:expect.arrayContaining(["bots"]),sessionIds:[]}));
    f.revise({messages:[user,memory]});
    await f.sendEvent(change,150);
    expect(f.sync).toHaveBeenLastCalledWith(expect.objectContaining({sessionIds:[streamID]}));
    expect(pills()).toHaveLength(1);
    expect(pills()[0].textContent).toBe("记忆已更新 · 共变更 4 项");
    expect(pills()[0].getAttribute("aria-label")).toBe("记忆已更新 · 已添加 1 项、已更正 1 项、已移除 2 项");
    expect(HTMLElement.prototype.scrollTo).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(input);
    const summary=compaction();
    const insert={...change,event_id:"42",resource_id:"m1",payload:{session_id:streamID,operation:"insert",
      role:"system",created_at:summary.created_at,context_compaction:summary.context_compaction}};
    await f.sendEvent(insert,150);
    expect(pills()).toHaveLength(1); // SSE alone cannot commit a summary.
    f.revise({messages:[user,memory,summary]});
    await f.sendEvent({...insert,event_id:"43"},150);
    const note=host.querySelector('[data-message-id="m1"] [role="note"]');
    expect(note?.textContent).toBe("已整理较早对话上下文");
    expect(note?.getAttribute("aria-label")).toBe(note?.textContent);
    expect(HTMLElement.prototype.scrollTo).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(input);
    await f.sendEvent({...change,event_id:"another-cursor"},150);
    await f.sendEvent(event("delta",2,{delta:"第二段"}));
    expect(bubbles()[0]).toBe(bubble);
    expect(bubble.textContent).toContain("第一段第二段");
    expect(host.querySelector(".toast,.memory-save-hint,.memory-update button")).toBeNull();
    await click(member("艾拉"));
    expect(pills()).toHaveLength(0);
    await f.sendEvent(undefined,150);
    await act(async()=>{window.dispatchEvent(new Event("focus"));await vi.advanceTimersByTimeAsync(150);});
    await click(findSession("开发派派",streamID));
    expect(pills()).toHaveLength(2);
  });
  it("syncs node and session events without a full load, keeps the selected draft, and renders a remote prefix on opening its session",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派","Dev recent"));
    await openDetails();
    await openHistory();
    await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!);
    const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input(),"未发送的草稿");
    f.revise({status:"running",active_turn_id:turn,messages:[userMessage()]});
    await f.sendEvent(event("start",0));
    await f.sendEvent(event("delta",1,{delta:"第一段"}));
    await f.sendEvent({event_id:"node-change",type:"node.updated",user_id:"user-owner",resource_type:"node",resource_id:"node",occurred_at:at(),payload:{}},150);
    expect(f.load).toHaveBeenCalledTimes(1);expect(f.sync).toHaveBeenCalledWith(expect.objectContaining({domains:["nodes"],sessionIds:[streamID]}));
    expect(input().value).toBe("未发送的草稿");expect(selected()).toBe("Dev previous");expect(bubbles()).toHaveLength(0);
    expect(host.querySelector(".running-bookmark")).toBeNull();
    await click(findSession("开发派派",streamID));
    expect(bubbles()).toHaveLength(1);expect(bubbles()[0].textContent).toContain("第一段");
    expect(host.querySelector(".session-runtime")).toBeNull();
    expect(host.querySelector(".stop-response")).toBeTruthy();
    const history=host.querySelector<HTMLDivElement>(".chat-scroll")!;
    Object.defineProperties(history,{scrollHeight:{value:1200,configurable:true},clientHeight:{value:500,configurable:true},scrollTop:{value:0,writable:true}});
    await act(async()=>history.dispatchEvent(new Event("scroll",{bubbles:true})));
    expect(host.querySelector(".bot-workspace > .bot-panel")).not.toBeNull();
    vi.mocked(HTMLElement.prototype.scrollTo).mockClear();
    await f.sendEvent(event("delta",2,{delta:"第二段"}));await f.sendEvent(event("delta",2,{delta:"第二段"}));
    expect(HTMLElement.prototype.scrollTo).not.toHaveBeenCalled();
    expect(bubbles()[0].textContent).toContain("第一段第二段");expect(bubbles()[0].textContent).not.toContain("第二段第二段");
    expect(host.querySelector(".bot-workspace > .bot-panel")).not.toBeNull();
    await closeDetails();
    expect(host.querySelector(".chat-scroll")).toBe(history);
    expect(host.querySelectorAll(".user-message")).toHaveLength(1);
    const count=f.sync.mock.calls.length;await act(async()=>vi.advanceTimersByTimeAsync(1000));expect(f.sync).toHaveBeenCalledTimes(count);
    f.revise({status:"idle",active_turn_id:null,messages:[userMessage(),finalMessage()]});
    // The durable message can beat the ephemeral end event. Only one bubble
    // should survive the authoritative session merge in either order.
    await f.sendEvent({event_id:"final",type:"message.created",user_id:"user-owner",resource_type:"message",resource_id:"live-assistant",occurred_at:at(),payload:{session_id:streamID}},150);
    expect(bubbles()).toHaveLength(0);expect(host.querySelectorAll(".assistant-message")).toHaveLength(1);
    await f.sendEvent(event("end",3,{status:"completed",message_id:"live-assistant"}),150);
    expect(host.querySelectorAll(".assistant-message")).toHaveLength(1);expect(f.load).toHaveBeenCalledTimes(1);
  });
  it("conversation order keeps unrelated devices out of the foreground, and retires waiting at its own handoff", async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    const worker={...previewSeed().workers[0],session_id:streamID,status:"running" as const};
    const update=async (workers:Workspace["workers"],active_turn_id:string|null,messages:Session["messages"]=[userMessage()])=>{
      f.revise({status:"running",active_turn_id,messages}).workers=workers;
      await f.sendEvent({event_id:at(),type:"worker.updated",user_id:"user-owner",resource_type:"worker",
        resource_id:worker.worker_id,occurred_at:at(),payload:{session_id:streamID}},150);
    };
    await update([{...worker,session_id:"elsewhere"}],turn);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await update([worker,{...worker,worker_id:"two"}],turn);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    expect(host.querySelector(".stop-response")).toBeTruthy();
    await update([worker,{...worker,worker_id:"two",status:"canceled"}],turn);
    await click(host.querySelector<HTMLButtonElement>(".chat-signal")!);
    expect(document.querySelectorAll(".chat-hub [data-kind=device]")).toHaveLength(1);
    await closeHistory();
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    const card={id:"one",kind:"request",from_kind:"pai",to_kind:"device",status:"running",description:"Inspect",created_at:at(),created_seq:1,need_callback:true} as const;
    const handoff={...finalMessage(),turn_id:undefined,content:"",task_card:card,activity_turn_id:turn};
    f.revise({messages:[userMessage(),handoff]});
    await f.sendEvent(event("start",0),150);
    // Another job in this chat cannot retire the foreground turn's waiting row.
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await update([{...worker,worker_id:card.id}],turn,[userMessage(),handoff]);
    expect(bubbles()).toHaveLength(0);
    expect(host.querySelector(".stop-response")).toBeTruthy();
    await f.sendEvent(event("delta",1,{delta:"Checking"}));
    expect(bubbles()[0].textContent).toContain("Checking");
    await f.sendEvent(event("end",2,{status:"completed"}));
    await update([worker],null);
    expect(host.querySelector(".stop-response,.stream-thinking")).toBeNull();
    await update([],null);
    expect(bubbles()).toHaveLength(0);
    await update([],"receipt");
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await update([{...worker,worker_id:card.id}],"receipt",[userMessage(),handoff]);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await update([{...worker,worker_id:card.id,status:"completed"}],"receipt",[userMessage(),{...handoff,task_card:{...card,status:"done"}}]);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
  });
  it.each(["failed","canceled"])("does not revive %s thinking after device work or reconnect", async status=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    f.revise({status:"running",active_turn_id:turn,messages:[userMessage()]});
    await f.sendEvent(event("start",0),150);
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await openHistory();
    await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!);
    expect(bubbles()).toHaveLength(0);
    await f.sendEvent(event("end",1,{status}));
    await click(findSession("开发派派",streamID));
    expect(host.querySelector(".stop-response,.stream-thinking")).toBeNull();
    f.revise({status:"idle",active_turn_id:null});
    await f.sendEvent(undefined,150);
    expect(host.querySelector(".stop-response,.stream-thinking")).toBeNull();
  });
  it.each(["zh","en"] as const)("replaces the %s waiting dots in place with a streaming reply",async lang=>{
    localStorage.setItem("skiff.language",lang);
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    const name=heading();
    f.revise({status:"running",active_turn_id:turn,messages:[userMessage()]});
    await f.sendEvent(event("start",0),150);
    expect(bubbles()).toHaveLength(1);
    const waiting = bubbles()[0];
    expect(waiting.querySelectorAll(".stream-thinking i")).toHaveLength(3);
    expect(waiting.querySelector(".avatar")).toBeNull();
    expect(host.querySelector(".session-runtime")).toBeNull();
    expect(host.querySelector(".stop-response")?.getAttribute("aria-label")).toBe(lang==="zh"?"停止回复":"Stop response");
    await tick(3000);
    expect(elapsed()).toBe(lang==="zh"?"已思考 3 秒":"Thinking · 3s");
    await f.sendEvent(event("delta",1,{delta:"First token"}));
    expect(elapsed()).toBe("");
    const bubble=bubbles()[0];
    expect(bubble).toBe(waiting);
    expect(bubble.querySelector(".message-author")).toBeNull();
    expect(heading()).toBe(name);
    expect(bubble.querySelector(".stream-thinking")).toBeNull();
    expect(bubble.querySelector(".markdown")?.textContent).toBe("First token");
    expect(bubble.querySelector("p > .stream-cursor")).toBeTruthy();
    await act(async()=>vi.advanceTimersByTimeAsync(2100));
    expect(bubble.querySelector(".stream-cursor")).toBeNull();
    await f.sendEvent(event("delta",2,{delta:"\n\n- **More**"}));
    expect(bubble.querySelector("li strong > .stream-cursor")).toBeTruthy();
    await f.sendEvent(event("snapshot",3,{text:""}));
    expect(host.querySelector(".stream-thinking")).toBeTruthy();
    await f.sendEvent(event("end",4,{status:"canceled"}));
    expect(host.querySelector(".stop-response,.stream-thinking")).toBeNull();
    expect(bubble.querySelector(".message-author")).toBeNull();
    expect(heading()).toBe(name);
  });
  it("restores a mid-generation prefix on ready and immediately hands off to durable rows before the final response",async()=>{
    const f=fixture();await render();await click(member("开发派派"));await click(findSession("开发派派",streamID));
    let resolveSend!:(state:Workspace)=>void;
    const send=vi.fn((_request:{client_message_id?:string})=>new Promise<Workspace>(resolve=>{resolveSend=resolve;}));
    bridge.apiOverride!.send=send;
    const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input,"本端问题");await click(host.querySelector<HTMLButtonElement>(".send-button")!);
    expect(send).toHaveBeenCalledOnce();expect(bubbles()).toHaveLength(0);expect(host.querySelectorAll(".user-message")).toHaveLength(1);
    expect(host.querySelector('[data-local-send="sending"] [role=status]')?.textContent).toBe("发送中");
    const bubble = host.querySelector(".user-bubble");
    expect(bubble?.querySelector(".send-failure")).toBeNull();
    const admitted={...userMessage(),client_message_id:send.mock.calls[0][0].client_message_id,content:"本端问题"};
    f.revise({status:"idle",active_turn_id:null,messages:[{...admitted,status:"queued",awaiting_claim:true,turn_id:null}]});
    await f.sendEvent(undefined,150);
    expect(host.querySelector(".user-bubble")).toBe(bubble);
    expect(host.querySelector(".composer-overlay,.stream-thinking")).toBeNull();
    await f.sendEvent(event("start",0,{}));
    await f.sendEvent(event("delta",1,{delta:"第"}));
    expect(host.querySelector(".user-bubble")).toBe(bubble);
    expect(host.querySelector(".queued-turn,.queue-actions")).toBeNull();
    f.revise({status:"running",active_turn_id:turn,messages:[admitted]});
    f.activeStreams.mockResolvedValue([{session_id:streamID,bot_id:"bot-orange",turn_id:turn,seq:3,text:"第一段"}]);
    await f.sendEvent(undefined,150);
    expect(bubbles()[0].textContent).toContain("第一段");expect(host.querySelectorAll(".user-message")).toHaveLength(1);
    await f.sendEvent(event("delta",4,{delta:"第二段"}));expect(bubbles()[0].textContent).toContain("第一段第二段");
    const done=f.revise({status:"idle",active_turn_id:null,messages:[admitted,finalMessage()]});
    await f.sendEvent(event("end",5,{status:"completed",message_id:"live-assistant"}),150);
    // The authoritative assistant row takes over before the synchronous POST returns.
    expect(bubbles()).toHaveLength(0);
    expect(host.querySelector(".chat-scroll")?.textContent).toContain("第一段第二段");expect(host.querySelectorAll(".user-message")).toHaveLength(1);
    await act(async()=>resolveSend(done));
    expect(bubbles()).toHaveLength(0);expect(host.querySelectorAll(".assistant-message")).toHaveLength(1);expect(host.querySelectorAll(".user-message")).toHaveLength(1);
  });
});

it("chat reply leaves an interrupted question visible without a reply action",async()=>{
  const state=await api.load(),session=state.sessions[0];
  session.messages=[{message_id:"q",role:"assistant",reply_kind:"question",interrupted:true,content:"When?",created_at:""}];
  bridge.apiOverride={...api,load:async()=>state};
  await render();
  expect(host.querySelector("#message-q .stopped-turn")?.textContent).toContain("已停止");
  expect(host.querySelector("#message-q :is(button,.message-time,.reply-status)")).toBeNull();
  expect(host.querySelector(".reply-bookmark")?.textContent).toContain("1");
});

it("chat reply keeps a question open until the service confirms it",async()=>{
  const state=await api.load(),session=state.sessions[0];
  session.messages=[{message_id:"q",role:"assistant",reply_kind:"question",created_at:session.updated_at,content:"When?"}];
  let admit!:()=>void;
  const send=vi.fn<SkiffApi["send"]>(req=>new Promise(resolve=>{
    admit=()=>{
      session.messages.push({message_id:"answer",role:"user",created_at:session.updated_at,content:req.content,
        client_message_id:req.client_message_id,quote:{message_id:"q",role:"assistant",content:"When?"}});
      resolve(structuredClone(state));
    };
  }));
  bridge.apiOverride={...api,load:async()=>structuredClone(state),send};
  await render();
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  await click(host.querySelector<HTMLButtonElement>(".reply-bookmark")!);
  await typeText(input,"Monday");
  const button=host.querySelector<HTMLButtonElement>(".send-button")!;
  await act(async()=>{for(let i=0;i<5;i++)button.click();});
  expect(send).toHaveBeenCalledTimes(1);
  expect(input.value).toBe("");
  expect(host.querySelector(".composer .quote-link")).toBeNull();
  expect(button.disabled).toBe(true);
  expect(host.querySelector(".message-reply .pending")?.textContent).toBe("回复");
  await typeText(input,"Different draft");
  await act(async()=>admit());
  expect(input.value).toBe("Different draft");
  expect(host.querySelector(".message-reply .pending")?.textContent).toBe("回复");
  expect(host.querySelector(".reply-bookmark")?.textContent).toContain("1");
  expect(host.querySelectorAll("#message-answer")).toHaveLength(1);
});

it.each(["retry","host offline","lost","same-key conflict","second client","changed version"])("chat reply handles %s without retargeting",async scenario=>{
  const state=await api.load(),session=state.sessions[0];
  session.messages=["one","two"].map(message_id=>({message_id,role:"assistant",reply_kind:"question",
    created_at:session.updated_at,content:message_id,question_card:{kind:"item-decision",version:7}}));
  const sync=vi.fn(async()=>structuredClone(state));
  const send=vi.fn<SkiffApi["send"]>().mockImplementation(async req=>{
    const conflict=scenario==="same-key conflict" || scenario==="second client";
    if(scenario==="changed version")session.messages[0].question_card!.version=8;
    if(scenario==="lost" || conflict || send.mock.calls.length===2){
      const id=scenario==="same-key conflict"?"two":req.reply!.id;
      session.messages.find(m=>m.message_id===id)!.card_status="confirmed";
      session.messages.push({message_id:"answer",role:"user",created_at:session.updated_at,content:req.content,
        client_message_id:scenario==="second client"?"other":req.client_message_id,quote:{message_id:id,role:"assistant",content:id}});
    }
    if(send.mock.calls.length===1 && scenario==="host offline")throw new RemoteRequestError("fixture",409,undefined,"PAI_HOST_OFFLINE");
    if(send.mock.calls.length===1)throw new RemoteRequestError("failure",conflict || scenario==="changed version"?409:502);
    return structuredClone(state);
  });
  bridge.apiOverride={...api,load:async()=>structuredClone(state),sync,send};
  await render();
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const submit=()=>click(host.querySelector<HTMLButtonElement>(".send-button")!);
  await click(host.querySelector<HTMLButtonElement>("#message-one .message-reply")!);
  await typeText(input,"ok");
  await submit();
  expect(send).toHaveBeenCalledTimes(1);
  if(scenario==="host offline")expect(sync).not.toHaveBeenCalled();
  else expect(sync).toHaveBeenCalledWith(expect.objectContaining({sessionIds:[session.session_id],domains:["tasks"]}));
  const first=send.mock.calls[0][0];
  expect(first.reply).toEqual({id:"one",kind:"question",version:7});
  expect(input.value).toBe(scenario==="lost"?"":"ok");
  const quote=host.querySelector(".composer .quote-link");
  if(scenario==="lost")expect(quote).toBeNull();
  else expect(quote?.textContent).toContain(scenario==="changed version" || scenario==="second client"?"原文不可用":"one");
  if(scenario==="retry" || scenario==="host offline"){
    expect(host.querySelector(".user-bubble .quote-link")?.textContent).toContain("one");
    await click(host.querySelector<HTMLButtonElement>(".send-failure")!);
    if(scenario==="host offline")expect(document.querySelector(".resend-dialog p")?.textContent).toContain("设备已离线");
    await confirmResend();
    expect(send).toHaveBeenCalledTimes(2);
    expect(send.mock.calls[1][0]).toMatchObject({reply:first.reply,client_message_id:first.client_message_id});
    expect(input.value).toBe("");
  }
  if(scenario==="lost" || scenario==="retry")expect(host.querySelectorAll("#message-answer")).toHaveLength(1);
});

it.each([false,true])("keeps failed sends, retrying the immutable intent or reconciling a lost receipt (%s)",async committed=>{
  let state=await api.load(),reject!:(e:Error)=>void;
  const send=vi.fn<SkiffApi["send"]>().mockImplementationOnce(()=>new Promise((_resolve,no)=>{reject=no;}));
  bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send};
  await render();
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const text="Prepare a weekly summary";
  await typeText(input,text);await click(host.querySelector<HTMLButtonElement>(".send-button")!);
  const req=send.mock.calls[0][0];
  const local=host.querySelector('[data-local-send="sending"]');
  expect(local?.textContent).toContain(text);expect(input.value).toBe("");
  const admit=()=>{
    const message={message_id:"confirmed",client_message_id:req.client_message_id,role:"user" as const,content:text,created_at:new Date().toISOString(),status:"sent" as const};
    const session=state.sessions.find(s=>s.session_id===req.session_id)!;
    const row={...session,messages:[...session.messages,message]};
    state={...state,sessions:state.sessions.map(s=>s===session?row:s)};
    return {message,row};
  };
  if(committed)admit();
  await act(async()=>reject(new RemoteRequestError("Connection closed",499)));
  if(!committed){
    expect(local?.getAttribute("data-local-send")).toBe("failed");
    expect(local?.querySelector("button")?.getAttribute("aria-label")).toBe("发送失败");
    await typeText(input,"new draft");
    send.mockImplementationOnce(async retry=>{
      expect(retry.client_message_id).toBe(req.client_message_id);
      expect(retry.content).toBe(text);
      const {message,row}=admit();
      retry.onAccepted!(message,row);
      return state;
    });
    await click(local!.querySelector("button")!);
    expect(document.querySelector(".resend-dialog p")?.textContent).toContain("未能确认");
    expect(send).toHaveBeenCalledTimes(1);
    await confirmResend();
    expect(input.value).toBe("new draft");
  }
  expect(send).toHaveBeenCalledTimes(committed?1:2);
  expect(host.querySelector("[data-local-send]")).toBeNull();
  expect(host.querySelectorAll("#message-confirmed")).toHaveLength(1);
  expect(host.querySelector("#message-confirmed")).toBe(local);
});
it.each(["isolated","snapshot","denied","inactive"])("718 hosts %s in the real conversation",async mode=>{
  const workspace=await api.load(), owner=workspace.account!.user_id;
  const session=workspace.sessions.find(s=>s.session_id==="Secretary chat")!, id=session.session_id;
  const message=structuredClone(fixture718);
  if (mode==="snapshot") Object.assign(message.resource_card.versions[1].canvas!,{mode,kind:"snapshot"});
  session.messages=[message as Session["messages"][number]];
  const state=new CanvasState(owner,id,()=>mode!=="inactive",vi.fn(),vi.fn());
  const flush=vi.fn(async()=>{}), restore=vi.fn(), source={}, close=vi.fn();
  const authorize=vi.fn<CanvasClient["authorize"]>(async(spec,instance)=>{
    let seq=0;
    return {
      grant:{...spec,owner:mode==="denied"?"other":owner,session:id,instance,schema:1,verified:true,assets:[]},
      source,origin:"test",saved:{...spec,state_rev:2,edit_id:"old",state:'{"focus":"A"}'},
      theme:vi.fn(),restore,flush,close,
      present(node,receive){
        Object.defineProperty(node,"getClientRects",{value:()=>[{}],configurable:true});
        node.getBoundingClientRect=()=>({top:0,bottom:100}) as DOMRect;
        const button=document.createElement("button");
        button.textContent="B";
        button.className="fixture-718";
        button.onclick=()=>receive({source,origin:"test",instance,version:spec.version,seq:++seq,change:"public-user",
          data:JSON.stringify({type:"state",json:'{"focus":"B"}'})});
        node.replaceChildren(button);
      }
    };
  });
  const client={state,authorize}, resources={current:()=>true,bytes:vi.fn(),transfer:vi.fn(),files:vi.fn(),preview:vi.fn(),range:vi.fn()};
  const delivered=vi.fn();
  const send=vi.fn<SkiffApi["send"]>(async req=>{
    const edits=req.canvas?.payload(owner,id,req.client_message_id!);
    delivered(edits);
    const receipt={message_id:"reply",role:"user" as const,content:req.content,created_at:new Date().toISOString(),
      client_message_id:req.client_message_id,canvas_ack:edits?.map(e=>({...e,state_rev:3}))};
    session.messages=[...session.messages,receipt];
    req.onAccepted!(receipt,session);
    return {...workspace};
  });
  bridge.apiOverride={...api,canvas:()=>client,resourceClient:()=>resources,load:async()=>workspace,sync:async()=>workspace,send};
  await render();
  expect(authorize).not.toHaveBeenCalled();
  expect(host.querySelector(".fixture-718,dialog.preview-surface")).toBeNull();
  await click(host.querySelector<HTMLButtonElement>(".inline-result-link")!);
  if(mode==="inactive"){
    expect(authorize).not.toHaveBeenCalled();
    expect(document.querySelector(".preview-surface .lucide-code-xml")).toBeTruthy();
    expect(resources.bytes).not.toHaveBeenCalled();
    return;
  }
  expect(authorize).toHaveBeenCalledOnce();
  const button=document.querySelector<HTMLButtonElement>(".fixture-718");
  if(mode==="denied"){
    expect(button).toBeNull();
    expect(close).toHaveBeenCalledOnce();
    expect(host.textContent).toContain("style.html");
    expect(resources.bytes).not.toHaveBeenCalled();
    vi.stubGlobal("Blob",NodeBlob);
    resources.bytes.mockResolvedValue(new TextEncoder().encode("<script>bad()</script>"));
    await click(document.querySelector<HTMLButtonElement>("button:has(.lucide-code-xml)")!);
    expect(document.querySelector("dialog pre")?.textContent).toContain("<script>");
    expect(document.querySelector("dialog :is(script,iframe)")).toBeNull();
    return;
  }
  const dialog=button!.closest("dialog")!;
  expect(dialog.querySelector("select")).toBeTruthy();
  await click(dialog.querySelector<HTMLButtonElement>('[aria-label="更多"]')!);
  expect(document.querySelector(".agent-menu .lucide-download")).toBeTruthy();
  await click(dialog.querySelector<HTMLButtonElement>('[aria-label="更多"]')!);
  expect(dialog.querySelector(".lucide-code-xml")).toBeTruthy();
  expect(dialog.open).toBe(true);
  await click(button!);
  await act(async()=>{dialog.dispatchEvent(new Event("cancel",{cancelable:true}));});
  expect(dialog.open).toBe(false);
  expect(document.querySelector(".fixture-718")).toBeNull();
  expect(close).toHaveBeenCalledOnce();
  await typeText(host.querySelector<HTMLTextAreaElement>(".composer textarea")!,"就按我调好的继续");
  await click(host.querySelector<HTMLButtonElement>(".send-button")!);
  expect(send).toHaveBeenCalledOnce();
  expect(host.querySelector(".send-failure")).toBeNull();
  if(mode==="snapshot"){
    expect(restore).not.toHaveBeenCalled();
    expect(flush).not.toHaveBeenCalled();
    expect(delivered).toHaveBeenCalledWith(undefined);
  }else{
    expect(restore).toHaveBeenCalledWith('{"focus":"A"}');
    expect(flush).toHaveBeenCalledOnce();
    expect(delivered).toHaveBeenCalledWith([expect.objectContaining({message_id:"m",version:2,state:{focus:"B"}})]);
  }
  expect(resources.bytes).not.toHaveBeenCalled();
});
it.each(["missing ACK","snapshot only"])("718 preserves the frozen canvas after %s",async scenario=>{
  const workspace=await api.load(), owner=workspace.account!.user_id;
  const session=workspace.sessions.find(s=>s.session_id==="Secretary chat")!, id=session.session_id;
  const state=new CanvasState(owner,id,()=>true,vi.fn(),vi.fn());
  const work={message_id:"work",version:1};
  const entry=state.open(work,{...work,state_rev:0,edit_id:"",state:"{}"},async()=>{},vi.fn());
  entry.edit('{"focus":"B"}');
  const send=vi.fn<SkiffApi["send"]>(async req=>{
    const snapshots=req.canvas!.payload(owner,id,req.client_message_id!);
    const row={message_id:"confirmed",role:"user" as const,client_message_id:req.client_message_id,
      content:req.content,created_at:new Date().toISOString(),canvas_ack:scenario==="missing ACK" && send.mock.calls.length===1?[]:
        snapshots.map(s=>({...s,state_rev:1}))};
    session.messages=[row];
    if (scenario==="snapshot only" && send.mock.calls.length===1) throw Error("Lost receipt");
    req.onAccepted!(row,session);
    return {...workspace};
  });
  bridge.apiOverride={...api,canvas:()=>({state,authorize:vi.fn()}),load:async()=>workspace,sync:async()=>workspace,send};
  await render();
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  await typeText(input,"就按我调好的继续");
  await click(host.querySelector<HTMLButtonElement>(".send-button")!);
  expect(send).toHaveBeenCalledOnce();
  expect(host.querySelectorAll(".user-bubble")).toHaveLength(1);
  entry.edit('{"focus":"C"}');
  await click(host.querySelector<HTMLButtonElement>(".send-failure")!);
  await confirmResend();
  expect(send).toHaveBeenCalledTimes(2);
  expect(send.mock.calls[1][0].canvas).toBe(send.mock.calls[0][0].canvas);
  expect(send.mock.calls[1][0].client_message_id).toBe(send.mock.calls[0][0].client_message_id);
  expect(host.querySelector(".send-failure")).toBeNull();
  expect((await state.freeze("later"))!.payload(owner,id,"later")[0].state).toEqual({focus:"C"});
});
it("710 blocks offline resend, waits for confirmation after reconnect and single-flights a second failure",async()=>{
  const state=await api.load();
  const send=vi.fn<SkiffApi["send"]>().mockRejectedValueOnce(new TypeError("timeout")).mockImplementation(api.send.bind(api));
  bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send};
  await render();
  const online=vi.spyOn(navigator,"onLine","get").mockReturnValue(false);
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const open=()=>click(host.querySelector<HTMLButtonElement>(".send-failure")!);
  await typeText(input,"original");
  await click(host.querySelector<HTMLButtonElement>(".send-button")!);
  await open();
  expect(document.querySelector(".resend-dialog p")?.textContent).toContain("网络未连接");
  await confirmResend();
  online.mockReturnValue(true);
  await act(async()=>{window.dispatchEvent(new Event("online"));await vi.advanceTimersByTimeAsync(200);});
  expect(send).not.toHaveBeenCalled();
  await typeText(input,"future");
  await open();
  const retry=document.querySelector<HTMLButtonElement>(".resend-dialog .primary")!;
  await act(async()=>{retry.click();retry.click();});
  expect(send).toHaveBeenCalledOnce();
  await open();
  expect(document.querySelector(".resend-dialog p")?.textContent).toContain("未能确认");
  await confirmResend();
  expect(send).toHaveBeenCalledTimes(2);
  expect(send.mock.calls[1][0]).toMatchObject({content:"original",client_message_id:send.mock.calls[0][0].client_message_id});
  expect(input.value).toBe("future");
  expect(host.querySelector(".send-failure")).toBeNull();
  online.mockRestore();
});

it("locks one admission per conversation even on repeated clicks and preserves later edits",async()=>{
  const state=await api.load();
  let reject!:(e:Error)=>void;
  const send=vi.fn<SkiffApi["send"]>(()=>new Promise((_resolve,no)=>{reject=no;}));
  bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send};
  const session=state.sessions.find(s=>s.session_id==="Secretary chat")!;
  session.active_turn_id="current";
  await render();
  const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const button=()=>host.querySelector<HTMLButtonElement>(".send-button")!;
  await typeText(input,"same question");
  await act(async()=>{for(let i=0;i<5;i++)button().click();});
  expect(send).toHaveBeenCalledTimes(1);
  expect(input.value).toBe("");
  expect(button().disabled).toBe(true);
  await typeText(input,"next question");
  expect(button().disabled).toBe(true);
  await act(async()=>reject(new RemoteRequestError("rejected",400)));
  expect(input.value).toBe("next question");
  expect(host.querySelector('[data-local-send="failed"]')?.textContent).toContain("same question");
  expect(button().disabled).toBe(false);
});
it("allows independent foreground turns in different conversations and keeps each in its original transcript", async () => {
  let state: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
  const readers = new Map<string, (v:Workspace) => void>();
  const send = vi.fn<SkiffApi["send"]>(req => new Promise(resolve => readers.set(req.session_id!, resolve)));
  bridge.apiOverride = {...api, load: async()=>state, sync:async()=>state, send};
  await render();await click(member("开发派派"));
  const composer = () => host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const button = () => host.querySelector<HTMLButtonElement>(".send-button")!;
  await click(findSession("开发派派","Dev recent"));
  await typeText(composer(), "first");await click(button());
  await typeText(composer(), "pending draft");expect(button().disabled).toBe(true);
  await openHistory();
  await click(document.querySelector<HTMLButtonElement>('[aria-label="打开话题 Dev previous"]')!);
  await typeText(composer(), "second");expect(button().disabled).toBe(false);await click(button());
  expect([...readers.keys()]).toEqual(["Dev recent","Dev previous"]);
  const finish = async (id:string) => {
    state = {...state, sessions:state.sessions.map(s => s.session_id === id ? {...s, messages:[
      ...s.messages, {message_id:"reply-"+id,role:"assistant",content:"reply for "+id,created_at:new Date().toISOString()}]} : s)};
    await act(async()=>readers.get(id)!(state));
  };
  await finish("Dev previous");expect(host.querySelector(".chat-scroll")?.textContent).toContain("reply for Dev previous");
  await click(findSession("开发派派","Dev recent"));
  expect(host.querySelector('[data-local-send="sending"]')).not.toBeNull();
  await finish("Dev recent");expect(host.querySelector(".chat-scroll")?.textContent).toContain("reply for Dev recent");
  expect(host.querySelector(".chat-scroll")?.textContent).not.toContain("reply for Dev previous");
});

it.each(["refresh failed","claimed","read failed","composition","switch topic"])("queued withdrawal with long text: %s",async scenario=>{
  const state=await api.load();
  const session=state.sessions[0], alpha="Alpha"+"长文🌙".repeat(2000);
  session.messages=[
    {message_id:"original",role:"assistant",content:"Original",reply_kind:"message",created_at:session.updated_at},
    {message_id:"long",role:"user",status:"queued",content:"Alpha",full_text_length:Array.from(alpha).length,created_at:session.updated_at}
  ];
  let finish!:()=>void;
  const read=vi.fn(async()=>{if(scenario==="read failed")throw Error("read");return alpha;});
  const mutate=vi.fn<SkiffApi["mutate"]>(async(action,confirmed)=>{
    expect(action.type).toBe("session.queue.cancel");
    expect(read).toHaveBeenCalledOnce();
    if(scenario==="claimed")throw new RemoteRequestError("claimed",409);
    await new Promise<void>(resolve=>{finish=resolve;});
    confirmed?.();
    if(scenario==="refresh failed")throw Error("sync");
    session.messages=session.messages.filter(m=>m.message_id!=="long");
    return structuredClone(state);
  });
  const send=vi.fn<SkiffApi["send"]>();
  bridge.apiOverride={...api,load:async()=>structuredClone(state),sync:async()=>structuredClone(state),messageFullText:read,mutate,send};
  await render();
  const field=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const press=(selector:string)=>click(host.querySelector<HTMLButtonElement>(selector)!);
  await press("#message-original .message-reply");
  await press(".queue-more");
  await press(".queue-withdraw");
  await typeText(field(),"Beta");
  if(scenario==="claimed"||scenario==="read failed"){
    expect(field().value).toBe("Beta");
    expect(mutate).toHaveBeenCalledTimes(scenario==="claimed"?1:0);
    expect(host.querySelector(".queued-turn")).toBeTruthy();
    return;
  }
  if(scenario==="switch topic"){await click(member("开发派派"));await typeText(field(),"Other");}
  if(scenario==="composition")await act(async()=>{field().dispatchEvent(new CompositionEvent("compositionstart",{bubbles:true}));});
  await act(async()=>finish());
  if(scenario==="switch topic"){
    expect(field().value).toBe("Other");
    await click(member(state.bots.find(b=>b.bot_id===session.bot_id)!.name));
  }
  if(scenario==="composition"){
    expect(field().value).toBe("Beta");
    await act(async()=>{field().dispatchEvent(new CompositionEvent("compositionend",{bubbles:true}));});
  }
  expect(field().value).toBe(alpha+"\nBeta");
  expect(host.querySelector(".queued-turn")).toBeNull();
  expect(host.querySelector(".composer-quote")?.textContent).toBe("Original");
  await press(".quote-cancel");
  expect(field().value).toBe(alpha+"\nBeta");
  expect(send).not.toHaveBeenCalled();
});

it("keeps compose and attachments interactive during a reply, queues real rows, cancels, interrupts, and stops without losing background tasks",async()=>{
  const initial=JSON.parse(localStorage.getItem("skiff.preview.v2")!) as Workspace;
  const session_id="Dev recent";
  initial.workers.find(w=>w.worker_id==="worker-web")!.session_id=session_id;
  localStorage.setItem("skiff.preview.v2",JSON.stringify(initial));
  await render();await click(member("开发派派"));await click(findSession("开发派派",session_id));
  const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
  const button=(label:string)=>host.querySelector<HTMLButtonElement>(`.composer-bar button[aria-label="${label}"]`)!;
  const textSend=async(content:string)=>{await typeText(input(),content);await click(button("发送消息"));};
  const advance=async(ms:number)=>act(async()=>{await vi.advanceTimersByTimeAsync(ms);});
  const stored=()=>storedSessions().find(s=>s.session_id===session_id)!;
  const queued=(text:string)=>[...host.querySelectorAll<HTMLElement>('.queued-turn')].find(el=>el.textContent?.includes(text))!;
  const rowAction=(text:string,label:string)=>[...queued(text).querySelectorAll("button")].find(b=>b.textContent===label || b.ariaLabel===label)!;
  const performRow=async(text:string,label:string)=>{
    await click(queued(text).querySelector<HTMLButtonElement>(".queue-more")!);
    await click(rowAction(text,label));
  };
  await textSend("First reply");await advance(300);
  const first=stored().active_turn_id!;
  expect(first).toBeTruthy();expect(button("停止生成")).toBeNull();expect(button("添加附件").disabled).toBe(false);
  await typeText(input(),"Cancel this");expect(button("发送消息").disabled).toBe(false);expect(button("打断并发送")).toBeNull();
  await click(host.querySelector<HTMLButtonElement>(".composer-queue")!);expect(input().value).toBe("");
  const queueTab=()=>host.querySelector<HTMLButtonElement>('[data-kind="queue"]');
  expect(queueTab()).toBeNull();
  expect(queued("Cancel this").querySelectorAll("button")).toHaveLength(1);
  await typeText(input(),"Send now");
  await click(host.querySelector<HTMLButtonElement>(".composer-queue")!);
  expect(queueTab()?.getAttribute("aria-expanded")).toBe("true");
  await click(queueTab()!);
  expect(queueTab()?.textContent).toContain("2");
  expect(host.querySelector(".queued-turn")).toBeNull();
  await click(queueTab()!);
  expect(host.querySelector(".runtime-panel .runtime-stop")).toBeNull();
  const realId=stored().messages.find(m=>m.content==="Send now")!.message_id;
  expect(queued("Send now").dataset.messageId).toBe(realId);
  expect(host.querySelectorAll('.queued-turn')).toHaveLength(2);
  expect(host.querySelectorAll(".user-message")).toHaveLength(1);
  const perform=api.mutate.bind(api);
  vi.spyOn(api,"mutate").mockImplementationOnce(async action=>{
    expect(action.type).toBe("session.queue.cancel");
    throw new RemoteRequestError("Attachment cleanup failed",503);
  }).mockImplementation(perform);
  await performRow("Cancel this","撤回");expect(queued("Cancel this")).toBeTruthy();
  expect(document.body.textContent).toContain("附件暂时无法清理，请重试取消");
  await performRow("Cancel this","撤回");expect(queued("Cancel this")).toBeUndefined();
  expect(input().value).toBe("Cancel this");await typeText(input(),"");
  vi.mocked(api.mutate).mockRejectedValueOnce(new RemoteRequestError("fixture",409,undefined,"TURN_CHANGED"));
  await performRow("Send now","引导");
  expect(api.mutate).toHaveBeenLastCalledWith(expect.objectContaining({type:"session.queue.interrupt",turn_id:first}));
  expect(document.body.textContent).toContain("轮次已变化");
  expect(queued("Send now")).toBeTruthy();
  await performRow("Send now","引导");await advance(250);
  expect(stored().active_turn_id).not.toBe(first);
  expect(stored().messages.find(m=>m.message_id===realId)).toMatchObject({status:"sending"});
  expect(host.querySelector(".stopped-turn")?.textContent).toBe("已停止");
  expect(input().value).toBe("");expect(host.textContent).not.toContain("发送失败");
  const second=stored().active_turn_id;
  await typeText(input(),"Another queued message");
  await click(host.querySelector<HTMLButtonElement>(".composer-queue")!);await advance(250);
  expect(stored().active_turn_id).toBe(second);
  expect(queued("Another queued message").closest(".runtime-panel")).toBeTruthy();
  expect(queued("Another queued message").querySelector("time")).toBeNull();
  await performRow("Another queued message","撤回");
  expect(input().value).toBe("Another queued message");await typeText(input(),"");
  expect(queueTab()).toBeNull();
  expect(host.querySelector(".runtime-panel")).toBeNull();
  expect(host.querySelector(".user-message .queued-turn")).toBeNull();
  await click(document.querySelector<HTMLButtonElement>('.stop-response')!);await advance(250);
  expect(stored().active_turn_id).toBeNull();expect(stored().status).toBe("running");
  expect(host.querySelector(".chat-signal")).toBeTruthy();
  expect(host.querySelectorAll(".stopped-turn")).toHaveLength(2);
  expect(button("停止生成")).toBeNull();expect(button("发送消息")).toBeTruthy();
  expect(input().value).toBe("");expect(host.textContent).not.toContain("发送失败");
  expect(initial.workers.find(w=>w.worker_id==="worker-web")?.status).toBe("running");
  expect(stored().messages.filter(m=>m.status==="failed")).toHaveLength(0);
});

it("renames personal devices, uses the live display name on task cards, and clears back to the original",async()=>{
  const fixture=previewStage2("zh");fixture.nodes.find(n=>n.node_id==="node-mac")!.alias="";
  localStorage.setItem("skiff.preview.v2",JSON.stringify(fixture));
  await render();
  await click(titleButton("设备"));
  const device=(name:string)=>[...host.querySelectorAll<HTMLButtonElement>(".device-node-card")].find(row=>row.querySelector("strong")?.textContent===name)!;
  const detailTitle=()=>host.querySelector("h1")?.textContent;
  const rename=async()=>{
    await click(host.querySelector<HTMLButtonElement>(".node-more")!);
    await click([...document.querySelectorAll<HTMLButtonElement>(".node-menu button")].find(b=>b.textContent==="修改设备名称")!);
    return document.querySelector("dialog")!;
  };
  const submit=(dialog:HTMLDialogElement)=>act(async()=>dialog.querySelector("form")!.dispatchEvent(new Event("submit",{bubbles:true,cancelable:true})));
  await click(device("MacBook Pro"));
  let dialog=await rename();
  let input=dialog.querySelector("input")!;
  expect(input.value).toBe("");expect(input.placeholder).toBe("MacBook Pro");
  await typeText(input,"🧭".repeat(61));await submit(dialog);
  expect(dialog.querySelector("[role=alert]")?.textContent).toContain("60");
  await typeText(input,"  工作电脑  ");await submit(dialog);
  expect(document.querySelector("dialog")).toBeNull();
  expect(detailTitle()).toBe("工作电脑");expect(device("工作电脑")).toBeTruthy();
  expect(document.querySelectorAll(".toast")).toHaveLength(1);
  expect(document.querySelector(".toast")!.textContent).toContain("设备名称已更新");
  expect(host.querySelector(".device-original-name")?.textContent).toBe("原名称MacBook Pro");
  await click(titleButton("任务"));
  await click(host.querySelector<HTMLButtonElement>('[data-task-id="task-preview-docs"] .structured-task-link')!);
  expect(document.querySelector(".task-timeline")?.textContent).toContain("工作电脑");
  await click(titleButton("设备"));await click(device("工作电脑"));
  dialog=await rename();input=dialog.querySelector("input")!;
  expect(input.value).toBe("工作电脑");
  await typeText(input,"");
  // Failed writes leave the name unchanged and keep the dialog available for retry.
  const mocked=vi.spyOn(api,"mutate").mockRejectedValueOnce(Error("保存失败，请重试"));
  await submit(dialog);
  expect(dialog.querySelector(".toast [role=alert]")?.textContent).toContain("保存失败");
  expect(detailTitle()).toBe("工作电脑");
  mocked.mockRestore();
  await submit(dialog);
  expect(detailTitle()).toBe("MacBook Pro");expect(host.querySelector(".device-original-name")).toBeNull();
  expect(device("MacBook Pro")).toBeTruthy();
  const ios=fixture.nodes.find(n=>n.node_id==="node-ios")!;
  await click(device(ios.alias!));
  dialog=await rename();input=dialog.querySelector("input")!;
  expect(input.value).toBe(ios.alias);expect(input.placeholder).toBe("iPhone");
  await typeText(input,"");await submit(dialog);
  expect(detailTitle()).toBe("iPhone");expect(device("iPhone")).toBeTruthy();
  expect(device("Safari · iPad")).toBeUndefined();
});

it("updates pending worker and execution confirmation cards using current device aliases, not stale card snapshots",async()=>{
  const state=previewSeed();
  const session=state.sessions.find(s=>s.session_id==="session-preview-permission")!;
  const routeMessage="已锁定设备 MacBook Pro · codex";
  session.messages.push({
    message_id:"pending-execution",role:"assistant",content:routeMessage+"。请确认提交本次任务。",created_at:new Date().toISOString(),
    execution_route:{status:"ready",node_id:"node-mac",node_name:"MacBook Pro",engine:"codex",message:routeMessage}
  });
  localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  await render();
  await click(member("开发派派"));
  await click(findSession("开发派派","文档访问权限"));
  const decision=()=>host.querySelector(".worker-decision-node")?.textContent;
  const route=()=>host.querySelector("#message-pending-execution .markdown")?.textContent;
  expect(decision()).toBe("MacBook Pro");expect(route()).toContain("MacBook Pro");
  const device=state.nodes.find(n=>n.node_id==="node-mac")!;
  const update=async(alias:string)=>{
    device.alias=alias;
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await act(async()=>{window.dispatchEvent(new StorageEvent("storage",{key:"skiff.preview.v2"}));await vi.advanceTimersByTimeAsync(150);});
  };
  // Markdown metacharacters in a user-chosen alias must be literal.
  await update("研发 [A]* &amp;");
  expect(decision()).toBe("研发 [A]* &amp;");
  expect(route()).toContain("研发 [A]* &amp;");expect(route()).not.toContain("MacBook Pro");
  await update("");
  expect(decision()).toBe("MacBook Pro");expect(route()).toContain("MacBook Pro");
});

describe("global workspace search", () => {
  function dialog() { return document.querySelector<HTMLDialogElement>("dialog.global-search[open]")!; }
  function searchInput() { return dialog().querySelector<HTMLInputElement>('input[role="combobox"]')!; }
  function result(id:string) { return dialog().querySelector<HTMLButtonElement>(`[data-search-hit="${id}"]`)!; }
  async function shortcut(meta = true) {
    await act(async()=>window.dispatchEvent(new KeyboardEvent("keydown",{key:"k",metaKey:meta,ctrlKey:!meta,bubbles:true,cancelable:true})));
    await settlePanels();
  }
  async function submit(query:string) { await typeText(searchInput(),query); await act(async()=>vi.advanceTimersByTimeAsync(225)); }
  it("updates visible search titles on session changes without stale highlight offsets",async()=>{
    const state=previewSeed();
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await render();
    await shortcut();
    await submit("飞书 release");
    const session=state.sessions.find(s=>s.session_id==="session-search-history")!;
    const title=(id:string)=>result(id).querySelector(".search-hit-title")!;
    expect(title(session.session_id).querySelector("mark")).not.toBeNull();
    await act(async()=>{
      await api.updateChatSession(session,"New title",new AbortController().signal);
      await vi.advanceTimersByTimeAsync(500);
    });
    expect(title(session.session_id).textContent).toBe("New title");
    expect(title(session.session_id+"-user").textContent).toBe("New title");
    expect(title(session.session_id).querySelector("mark")).toBeNull();
  });
  it("opens with both shortcuts, highlights code points safely and jumps to the exact historical user message",async()=>{
    localStorage.setItem("skiff.preview.v2",JSON.stringify(previewSeed()));
    HTMLElement.prototype.scrollIntoView=vi.fn();
    const mutate=vi.spyOn(api,"mutate");
    await render();
    await shortcut(); expect(dialog()).not.toBeNull();
    await shortcut(false); expect(dialog()).toBeNull();
    await click(host.querySelector<HTMLButtonElement>(".search-rail-button")!);
    await submit("飞书 Release");
    const hit=result("session-search-history-user");
    expect(hit.querySelectorAll("mark")).toHaveLength(2);
    expect([...hit.querySelectorAll("mark")].map(m=>m.textContent)).toEqual(["飞书","Release"]);
    expect(hit.textContent).toContain("😀");
    await act(async()=>searchInput().dispatchEvent(new KeyboardEvent("keydown",{key:"ArrowDown",bubbles:true,cancelable:true})));
    expect(hit.getAttribute("aria-selected")).toBe("true");
    await act(async()=>searchInput().dispatchEvent(new KeyboardEvent("keydown",{key:"Enter",bubbles:true,cancelable:true})));
    expect(dialog()).toBeNull();expect(selected()).toBe("session-search-history");expect(heading()).toBe("研究员");
    const bubble=host.querySelector<HTMLDivElement>('[data-message-id="session-search-history-user"]')!;
    expect(bubble.classList.contains("search-message-highlight")).toBe(true);
    expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledWith({block:"center",behavior:"smooth"});
    expect(storedSessions().some(s=>s.session_id==="session-search-history")).toBe(true);
    expect(mutate.mock.calls.some(([a])=>a.type==="session.create")).toBe(false);
    await act(async()=>vi.advanceTimersByTimeAsync(1800));
    expect(bubble.classList.contains("search-message-highlight")).toBe(false);
  });
  it("restores filtered results and scroll after a jump and clears conditions without losing the query",async()=>{
    localStorage.setItem("skiff.preview.v2",JSON.stringify(previewStage2("zh")));
    await render(390);
    await shortcut();
    const trigger=()=>dialog().querySelector<HTMLButtonElement>(".search-toolbar .search-filter-button")!;
    const chips=()=>dialog().querySelectorAll<HTMLButtonElement>(".search-chips button");
    const list=()=>dialog().querySelector(".search-results")!;
    expect(dialog().querySelector('[data-scene="lookout"]')).not.toBeNull();
    expect(dialog().querySelector(".search-scopes, select")).toBeNull();
    await click(trigger());
    const panel=document.querySelector("dialog.search-options[open]")!;
    await click(panel.querySelectorAll<HTMLButtonElement>(".search-scopes button")[1]);
    const [member,channel]=panel.querySelectorAll("select");
    await act(async()=>{
      member.value="bot-research";member.dispatchEvent(new Event("change",{bubbles:true}));
      channel.value="manual";channel.dispatchEvent(new Event("change",{bubbles:true}));
    });
    expect(chips()).toHaveLength(0);
    await click(panel.querySelector<HTMLButtonElement>('button[type=submit]')!);
    expect(trigger().getAttribute("data-active")).toBe("true");
    await submit("飞书 release");
    expect(chips()).toHaveLength(3);
    expect(dialog().querySelectorAll("[data-search-hit]")).toHaveLength(2);
    list().scrollTop=72;
    await click(result("session-search-history-user"));
    await shortcut();await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(searchInput().value).toBe("飞书 release");
    expect(list().scrollTop).toBe(72);
    expect(result("session-search-history-user").getAttribute("aria-selected")).toBe("true");
    await click(chips()[0]);await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(chips()).toHaveLength(2);
    await click(chips()[1]);expect(chips()).toHaveLength(0);
    expect(searchInput().value).toBe("飞书 release");
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(dialog().querySelectorAll("[data-search-hit]")).toHaveLength(7);
    await submit("no-such-thing-737");
    expect(dialog().querySelector('[data-scene="drift"]')).not.toBeNull();
    await click(dialog().querySelector<HTMLButtonElement>(".search-input-row button")!);
    expect(dialog().querySelector('[data-scene="lookout"]')).not.toBeNull();
  });
  it("drops the saved search and a pending restore response when the account changes",async()=>{
    let state=previewSeed(),emit!: (event?:WorkspaceEvent)=>void;
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    const search=vi.fn(api.search);
    bridge.apiOverride={...api,search,load:async()=>state,sync:async()=>state,
      subscribe:async(_uid,_signal,listener)=>{emit=listener;}};
    await render();await shortcut();await submit("飞书 release");
    await click(result("session-search-history-user"));
    expect(dialog()).toBeNull();
    let respond!: (value:Awaited<ReturnType<SkiffApi["search"]>>)=>void;
    search.mockImplementationOnce(()=>new Promise(resolve=>{respond=resolve;}));
    await shortcut();await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(searchInput().value).toBe("飞书 release");
    const signal=search.mock.calls.at(-1)?.[1];
    state={...state,account:{...state.account!,user_id:"account-b"}};
    await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
    expect(dialog()).toBeNull();
    expect(signal?.aborted).toBe(true);
    await shortcut();
    await act(async()=>respond(await search.mock.results[0].value));
    expect(searchInput().value).toBe("");
    expect(dialog().querySelector("[data-search-hit]")).toBeNull();
    expect(dialog().querySelector('[data-scene="lookout"]')).not.toBeNull();
  });
  it("keeps the selected task after a reorder and refreshes a historical drawer on external changes",async()=>{
    const state=previewStage2("zh");
    let emit!: (event?:WorkspaceEvent)=>void;
    localStorage.setItem("skiff.preview.v2", JSON.stringify(state));
    bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,
      subscribe:async(_uid,_signal,listener)=>{emit=listener;}};
    await render();await shortcut();await submit("飞书 12小时");
    await click(dialog().querySelectorAll<HTMLButtonElement>(".search-scopes button")[3]);
    const id="task-preview-history", history=state.task_history![0];
    await click(result(id));
    expect(document.querySelector(".task-detail")?.textContent).toContain(history.title);
    const update=async()=>{
      localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
      await act(async()=>{
        emit({event_id:"external",type:"task.updated",user_id:state.account!.user_id,resource_type:"task",resource_id:id,occurred_at:new Date().toISOString(),payload:{}});
        await vi.advanceTimersByTimeAsync(150);
      });
    };
    history.title="更新的任务名称";history.updated_at="2020-01-01T00:00:00Z";
    await update();
    expect(document.querySelector(".task-detail")?.textContent).toContain(history.title);
    await click(document.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(dialog().querySelector("[data-search-hit]")?.getAttribute("data-search-hit")).toBe("task-preview-release");
    expect(result(id).getAttribute("aria-selected")).toBe("true");
    await click(result(id));state.task_history=[];
    await update();
    expect(document.querySelector(".task-detail")).toBeNull();
    expect(searchInput().value).toBe("飞书 12小时");
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(result(id)).toBeNull();
  });
  it("refreshes the source transcript even when absent, navigates closed chats, and opens historical tasks by ID",async()=>{
    const full=previewStage2("zh"), cached={...full,sessions:full.sessions.filter(s=>s.session_id!=="session-search-closed")};
    localStorage.setItem("skiff.preview.v2",JSON.stringify(cached));
    await render();
    // Search and refresh see the closed chat from another client.
    localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    await shortcut();await submit("飞书 release");
    await click(result("session-search-closed-user"));
    expect(dialog()).toBeNull();expect(selected()).toBe("session-search-closed");expect(heading()).toBe("开发派派");
    expect(host.querySelector(".session-tabs")).toBeNull();
    expect(host.querySelector(".chat-area .session-channel")?.textContent).toContain("已关闭");
    const lookup=vi.spyOn(api,"listWorkspaceTasks");
    await shortcut();await submit("t-005");
    await click(dialog().querySelectorAll<HTMLButtonElement>(".search-scopes button")[3]);
    dialog().querySelector(".search-results")!.scrollTop=83;
    await click(result("task-preview-history"));
    expect(lookup).toHaveBeenCalledWith(expect.any(AbortSignal),"task-preview-history");
    expect(document.querySelector(".task-detail")?.textContent).toContain("完成任务接口接入");
    await click(document.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(searchInput().value).toBe("t-005");
    expect(dialog().querySelector(".search-results")!.scrollTop).toBe(83);
    expect(dialog().querySelectorAll(".search-scopes button")[3].getAttribute("aria-pressed")).toBe("true");
    expect(result("task-preview-history").getAttribute("aria-selected")).toBe("true");
    full.task_history=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    await click(result("task-preview-history"));
    expect(dialog().textContent).toContain("此内容已删除或不可访问");
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(result("task-preview-history")).toBeNull();
  });
  it("cancels stale queries, scopes exact server counts, and refreshes a deleted hit with friendly feedback",async()=>{
    const full=previewSeed();
    localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    await render();
    const realSearch=api.search;
    let finish!: (value:Awaited<ReturnType<SkiffApi["search"]>>)=>void;
    const stale=await realSearch({q:"飞书 release"});
    const request=vi.spyOn(api,"search").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    await shortcut();
    await typeText(searchInput(),"old");
    expect(request).not.toHaveBeenCalled();
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(request).toHaveBeenCalledOnce();
    await submit("飞书 release");
    expect(request.mock.calls[0][1]?.aborted).toBe(true);
    expect(result("session-search-history-user")).not.toBeNull();
    await act(async()=>finish(stale));
    expect(result("session-search-history-user")).not.toBeNull();
    const scopes=dialog().querySelectorAll<HTMLButtonElement>(".search-scopes button");
    await click(scopes[1]);await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(request).toHaveBeenCalledTimes(2);
    expect(request.mock.calls.at(-1)?.[0].scope).toBe("all");
    expect(scopes[1].getAttribute("aria-pressed")).toBe("true");
    expect(dialog().querySelector(".search-chips")).toBeNull();
    expect(dialog().querySelectorAll('[data-search-group="sessions"]')).toHaveLength(0);
    expect(scopes[2].textContent).toContain("2");
    localStorage.setItem("skiff.preview.v2",JSON.stringify({...full,sessions:full.sessions.filter(s=>s.session_id!=="session-search-history")}));
    await click(result("session-search-history-user"));
    expect(dialog().textContent).toContain("此内容已删除或不可访问");
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(result("session-search-history-user")).toBeNull();
    expect(result("session-search-closed-user")).not.toBeNull();
  });
  it("cancels navigation when filters change and ignores its late workspace response",async()=>{
    const full=previewSeed();localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    await render();
    await shortcut();await submit("飞书 release");
    const initial=selected();
    let finish!: (value:Workspace)=>void;
    const load=vi.spyOn(api,"load").mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
    await click(result("session-search-closed-user"));
    const signal=load.mock.calls[0][0];
    await click(dialog().querySelectorAll<HTMLButtonElement>(".search-scopes button")[2]);
    expect(signal?.aborted).toBe(true);
    await act(async()=>finish(full));
    expect(selected()).toBe(initial);
    expect(dialog()).not.toBeNull();
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(result("session-search-closed")).not.toBeNull();
  });
  it("scrolls to and highlights a Pai message rather than the user bubble",async()=>{
    const full=previewSeed(), session=full.sessions.find(s=>s.session_id==="session-search-history")!;
    session.messages[1].content="😀定位 assistant";
    localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    await render();
    await shortcut();await submit("定位 assistant");
    const hit=result(session.messages[1].message_id);
    expect(hit.querySelector(".search-role")?.textContent).toContain("派派");
    await click(hit);
    const bubble=host.querySelector(`[data-message-id="${session.messages[1].message_id}"]`)!;
    expect(bubble.classList.contains("assistant-message")).toBe(true);
    expect(bubble.classList.contains("search-message-highlight")).toBe(true);
    await act(async()=>vi.advanceTimersByTimeAsync(1800));
    expect(bubble.classList.contains("search-message-highlight")).toBe(false);
  });
  it("offers retry on search failure and a concise result limit notice",async()=>{
    const full=previewSeed();localStorage.setItem("skiff.preview.v2",JSON.stringify(full));await render();
    const current=await api.search({q:"飞书 release",limit:1});
    const search=vi.spyOn(api,"search").mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(current);
    await shortcut();await submit("飞书 release");
    expect(dialog().querySelector('[role="alert"]')?.textContent).toContain("搜索失败");
    await click(dialog().querySelector<HTMLButtonElement>('.search-empty button')!);
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    expect(search).toHaveBeenCalledTimes(2);
    expect(dialog().querySelector(".search-more")?.textContent).toBe("仅显示前 1 条，请缩小关键词");
  });
  it("rejects invalid length and safely renders result HTML as text with invalid offsets",async()=>{
    const full=previewSeed();localStorage.setItem("skiff.preview.v2",JSON.stringify(full));
    const real=api.search;const response=await real({q:"飞书 release"});
    response.messages[0].snippet="<img src=x>😀飞书";
    response.messages[0].highlights=[{start:100,end:200}];
    const search=vi.spyOn(api,"search").mockResolvedValue(response);
    await render();
    await shortcut();
    await submit("😀".repeat(201));
    expect(dialog().textContent).toContain("1–200");
    expect(search).not.toHaveBeenCalled();
    await submit("飞书 release");
    const hit=result(response.messages[0].message_id)!;
    expect(hit.textContent).toContain("<img src=x>😀飞书");
    expect(hit.querySelector(".search-hit-snippet")!.querySelector("img, mark")).toBeNull();
    expect(hit.querySelector('img[src="x"]')).toBeNull();
    await act(async()=>dialog().dispatchEvent(new Event("cancel",{cancelable:true})));
    expect(dialog()).toBeNull();
  });
  it("opens mobile search beside New Pai and restores the search after returning from a chat",async()=>{
    localStorage.setItem("skiff.preview.v2",JSON.stringify(previewStage2("zh")));
    await render(390);
    const mobileTabs=()=>[...host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")];
    expect(mobileTabs().map(b=>b.textContent)).toEqual(["对话","设备","通知","我的"]);
    const search=host.querySelector<HTMLButtonElement>(".sidebar-search")!;
    expect(search.nextElementSibling?.getAttribute("aria-label")).toBe("新建派派");
    await click(search);
    expect(document.activeElement).toBe(dialog().querySelector("input"));
    await submit("飞书 release");
    await click(result("task-preview-release"));
    expect(dialog()).toBeNull();
    await click(document.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    await act(async()=>vi.advanceTimersByTimeAsync(225));
    await click(result("session-search-closed-user"));
    expect(dialog()).toBeNull();
    expect(host.querySelector(".mobile-nav")).toBeNull();
    await openDrawer();
    expect(dialog().querySelector("input")?.value).toBe("飞书 release");
    await act(async()=>dialog().dispatchEvent(new Event("cancel",{cancelable:true})));
    expect(host.querySelector(".sidebar-search")).toBeTruthy();
  });
  it("keeps mobile search accessible without Pais",async()=>{
    const empty=previewSeed();
    empty.bots=[];empty.sessions=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(empty));
    await render(390);
    expect(host.querySelector(".sidebar-search")).toBeTruthy();
    expect([...host.querySelectorAll("button")].filter(b=>(b.getAttribute("aria-label")||b.textContent)==="新建派派")).toHaveLength(1);
  });
});

describe("tasks and workspace configuration",()=>{
  const button=(scope:ParentNode,label:string)=>[...scope.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent?.trim()===label)!;
  const openTasks=()=>click(titleButton("任务"));
  const list=()=>host.querySelector(".workspace-tasks")!;
  const card=(scope:ParentNode,id:string)=>scope.querySelector<HTMLElement>(`[data-task-id="${id}"]`)!;
  const menu=async(scope:ParentNode,id:string)=>click(card(scope,id).querySelector<HTMLButtonElement>(".task-more")!);
  const modal=()=>document.querySelector("dialog.modal[open]")!;
  function fixture(){
    const state=previewStage2("zh");localStorage.setItem("skiff.preview.v2",JSON.stringify(state));return state;
  }
  it("keeps the task sidebar and starts with an unselected detail pane",async()=>{
    fixture();await render(820);await openTasks();
    const sidebar=host.querySelector(".app-shell > .context-sidebar.tasks-page")!;
    expect(sidebar.querySelector("button[aria-label=新建任务]")?.textContent).toBe("");
    expect(sidebar.querySelector(".primary, [aria-current=true]")).toBeNull();
    expect(host.querySelector(".main-area > .river-empty h3")?.textContent).toBe("选择一个任务");
    await click(card(list(),"task-preview-release").querySelector<HTMLButtonElement>(".structured-task-link")!);
    expect(host.querySelector(".app-shell > .context-sidebar")).toBe(sidebar);
    expect(host.querySelector(".main-area > .task-detail h2")?.textContent).toBe(card(list(),"task-preview-release").querySelector("strong")?.textContent);
    expect(host.querySelector("dialog.drawer")).toBeNull();
    await click(host.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    expect(host.querySelector(".main-area > .river-empty")).not.toBeNull();
  });
  it("keeps mobile navigation under Me and refreshes task attention on reconnect",async()=>{
    let state:Workspace=fixture(), emit!:(event?:WorkspaceEvent)=>void;
    const sync=vi.fn(async()=>state);
    bridge.apiOverride={...api,load:async()=>state,sync,subscribe:async(_uid,_signal,callback)=>{emit=callback;}};
    await render(390);
    const tabs=host.querySelector(".mobile-nav")!;
    await click(button(tabs,"我的"));
    expect(titleButton("任务").textContent).toContain("待你处理");
    expect(sync).not.toHaveBeenCalled();
    await openTasks();
    expect(button(tabs,"我的").getAttribute("aria-current")).toBe("page");
    await filterTasks("needs-you");
    host.querySelector(".tasks-scroll")!.scrollTop=105;
    await click(card(list(),"task-preview-config").querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(host.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    expect(taskFilter().value).toBe("needs-you");
    expect(host.querySelector(".tasks-scroll")!.scrollTop).toBe(105);
    await click(titleButton("返回我的"));
    expect(titleButton("任务").textContent).toContain("待你处理");
    state={...state,tasks:state.tasks.filter(task=>task.status==="doing")};
    await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
    expect(sync).toHaveBeenCalledOnce();
    expect(titleButton("任务").textContent).toBe("任务");
    await openTasks();
    expect(taskFilter().value).toBe("needs-you");
  });
  it("isolates mobile navigation when accounts share a task ID",async()=>{
    let state:Workspace=fixture(),emit!:(event?:WorkspaceEvent)=>void;
    bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,subscribe:async(_uid,_signal,callback)=>{emit=callback;}};
    await render(390);
    await click(button(host.querySelector(".mobile-nav")!,"我的"));
    await openTasks();
    await filterTasks("needs-you");
    await typeText(list().querySelector("input")!,"T-002");
    await click(list().querySelector<HTMLButtonElement>(".structured-task-link")!);
    expect(host.querySelector(".task-detail")).not.toBeNull();
    const other={...state.tasks.find(t=>t.code==="T-002")!,title:"另一个账号",status:"doing" as const,activities:[]};
    state={...state,account:{...state.account!,user_id:"other"},tasks:[other]};
    await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
    expect(host.querySelector(".task-detail")).toBeNull();
    expect(list().querySelector("input")?.value).toBe("");
    expect(taskFilter().value).toBe("active");
    expect(list().textContent).toContain(other.title);
    await click(titleButton("返回我的"));
    expect(titleButton("任务").textContent).toBe("任务");
  });
  it("groups unassigned and delegated tasks, keeps blocked visible and returns to the same filter", async()=>{
    const state=fixture();
    state.tasks.push({...state.tasks[0],id:"personal",code:"T-012",bot_id:"",bot_name:"",session_id:"",activities:[]});
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await render();
    await click(host.querySelector<HTMLButtonElement>('.rail button[aria-label="任务"]')!);
    const view=host.querySelector(".workspace-tasks")!;
    expect([...view.querySelectorAll(".task-group > .task-label")].map(el=>el.textContent))
      .toEqual(["待你处理2","进行中3","待办1","待规划2"]);
    expect(card(view,"personal").querySelector(".avatar")).toBeNull();
    await filterTasks("doing");
    const blocked=card(view,"task-preview-api");
    expect(blocked.textContent).toContain("受阻");
    await click(blocked.querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(host.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    expect(taskFilter().value).toBe("doing");
  });
  it.each([true,false])("river empties distinguish a closed-only list (%s), load failure and no matches",async closed=>{
    const state=fixture();
    state.tasks=[];
    if(!closed)state.task_history=[];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    vi.spyOn(api,"listWorkspaceTasks").mockRejectedValueOnce({status:502});
    await render();await click(titleButton("任务"));
    const view=host.querySelector(".workspace-tasks")!;
    expect(view.querySelector(".river-empty")).toBeNull();
    expect(view.textContent).not.toContain("重试");
    await act(async()=>window.dispatchEvent(new Event("online")));
    expect(host.querySelector(".main-area > .river-empty h3")?.textContent).toBe("未选择任务");
    expect(view.querySelector('[data-scene="summit"] h3')?.textContent).toBe(closed?"暂无未完成的任务":"暂无任务");
    await typeText(view.querySelector("input")!,"T-9999");
    expect(view.querySelector('[data-scene="drift"] h3')?.textContent).toBe("没有匹配的任务");
    await click(button(view,"清除搜索"));
    await filterTasks("needs-you");
    expect(view.querySelector('[data-scene="drift"] h3')?.textContent).toBe("没有符合条件的任务");
    await click(button(view,"清除筛选"));
    expect(view.querySelector('[data-scene="summit"]')).not.toBeNull();
  });
  it("loads history on demand in the task view and moves reopened tasks back to Open",async()=>{
    fixture();
    const load=vi.spyOn(api,"listWorkspaceTasks");
    await render();await openTasks();
    const view=host.querySelector(".workspace-tasks")!;
    expect(load).not.toHaveBeenCalled();
    await filterTasks("done");
    const id="task-preview-history";
    expect(card(view,id).dataset.status).toBe("done");
    expect(card(view,id).closest("ul")?.getAttribute("aria-label")).toBe("已完成");
    await menu(view,id);
    await click(button(document,"重新打开"));
    expect(card(view,id)).toBeNull();
    await filterTasks("active");
    expect(card(view,id).dataset.status).toBe("doing");
  });
  it("separates planned tasks and lets owners find, start, create and cancel them",async()=>{
    fixture(); await render(); await openTasks();
    const view=host.querySelector(".workspace-tasks")!;
    await filterTasks("planned");
    expect(view.querySelectorAll("[data-task-id]")).toHaveLength(2);
    const search=view.querySelector<HTMLInputElement>("input[type=search]")!;
    await typeText(search,"t-006");
    expect(view.querySelectorAll(".task-code")).toHaveLength(1);
    expect(card(view,"task-preview-plan").textContent).toContain("T-006");
    await menu(view,"task-preview-plan");await click(button(document,"开始执行"));
    expect(card(view,"task-preview-plan")).toBeNull();
    await filterTasks("doing");
    expect(card(view,"task-preview-plan").dataset.status).toBe("doing");
    await typeText(search,""); await filterTasks("active");
    await click(titleButton("新建任务"));
    await typeText(modal().querySelector("input")!,"整理变更记录");
    await click(button(modal(),"创建"));
    const created=list().querySelector<HTMLElement>('[data-task-code="T-011"]')!;
    expect(created.dataset.status).toBe("planned");
    await menu(list(),created.dataset.taskId!);
    await click(button(document,"取消任务"));
    await click(button(modal(),"取消任务"));
    await filterTasks("canceled");
    expect(card(list(),created.dataset.taskId!).dataset.status).toBe("canceled");
  });
  it("keeps one timeline row per activity, in stable order, with links only on sourced rows",async()=>{
    const state=fixture(), task=state.tasks!.find(t=>t.id==="task-preview-release")!;
    const [run,collab]=task.activities;
    task.activities=[
      {...run,id:"failed",status:"failed",summary:"未连上设备",session_id:null,updated_at:"2026-12-07T00:00:00Z"},
      run,collab,
      {...run,id:"queued",status:"queued",summary:"排队中"},
      {...run,id:"complete",status:"succeeded",summary:"检查完成"},
      {...run,id:task.id,activity_type:"needs_you",status:"needs-you",summary:"确认继续？"},
    ];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    await render();
    await click(host.querySelector<HTMLButtonElement>('.rail button[aria-label="任务"]')!);
    await click(card(host,task.id).querySelector<HTMLButtonElement>(".structured-task-link")!);
    const rows=[...document.querySelectorAll<HTMLElement>(".task-timeline li")];
    expect(rows.map(r=>r.dataset.tone)).toEqual(Array(7).fill("neutral"));
    expect(rows.slice(1).map(r=>r.querySelector(".timeline-action")?.textContent)).toEqual([
      expect.stringContaining("发起请求"),expect.stringContaining("负责人"),expect.stringContaining("发起请求"),
      expect.stringContaining("发起请求"),"发起确认",expect.stringContaining("发起请求")
    ]);
    expect(rows.map(r=>r.textContent).join("")).not.toMatch(/未连上设备|检查完成|已完成|排队中|失败/);
    expect(rows.map(r=>!!r.querySelector("button"))).toEqual([false,true,true,true,true,false,false]);
    expect(rows.map(r=>!!r.querySelector(".timeline-end svg"))).toEqual([false,true,true,true,true,false,false]);
    expect(rows[5].textContent).not.toContain("去处理");
    expect(rows[1].querySelector("button time")).not.toBeNull();
    expect(rows[1].querySelector("button")?.textContent).not.toContain(run.summary);
    expect(rows[1].textContent).not.toContain("查看对话");
  });
  it("shows task activity only in details, supports edit, complete, cancel, source chat and history",async()=>{
    fixture();
    await render();await openTasks();
    expect(list().querySelector(".task-timeline")).toBeNull();
    await menu(list(),"task-preview-release");
    await click(button(document,"编辑标题/摘要"));
    await typeText(modal().querySelector("input")!,"新的任务标题");
    await typeText(modal().querySelector("textarea")!,"进展更新");
    await click(button(modal(),"保存"));
    expect(card(list(),"task-preview-release").textContent).toContain("新的任务标题");
    expect(list().querySelectorAll("[data-task-id]")).toHaveLength(7);
    expect(card(list(),"task-preview-release").textContent).not.toContain("动态");
    expect(card(list(),"task-preview-release").textContent).not.toContain("进展更新");
    await click(card(list(),"task-preview-release").querySelector("button")!);
    expect(document.querySelector(".task-timeline")?.textContent).toContain("研发 Mac");
    expect(document.querySelector(".task-detail")?.textContent).toContain("进展更新");
    expect(document.querySelector(".task-timeline li:first-child button")).toBeNull();
    await click(document.querySelector<HTMLButtonElement>('.task-detail [aria-label="关闭"]')!);
    await menu(list(),"task-preview-docs");await click(button(document,"标记完成"));
    expect(card(list(),"task-preview-docs")).toBeNull();
    await filterTasks("done");
    expect(card(list(),"task-preview-docs").dataset.status).toBe("done");
    await filterTasks("active");await menu(list(),"task-preview-release");await click(button(document,"取消任务"));
    expect(modal().textContent).toContain("不会停止");
    await click(button(modal(),"取消任务"));
    expect((await api.load()).workers.find(w=>w.worker_id==="worker-stage2")?.status).toBe("running");
    await filterTasks("canceled");expect(card(list(),"task-preview-release").dataset.status).toBe("canceled");
    expect(card(list(),"task-preview-release").textContent).not.toContain("执行中");
    await filterTasks("active");await click(card(list(),"task-preview-config").querySelector<HTMLButtonElement>(".structured-task-link")!);
    await click(document.querySelector<HTMLButtonElement>(".task-timeline button")!);
    expect(selected()).toBe("session-workspace-stage2");
    expect(host.querySelector(".workspace-action-card")?.textContent).toContain("涉及的派派：研究员、负责人");
  });
  it.each([false,true])("reopens done and canceled tasks from history without duplicates or lost activity (desktop=%s)",async(electron)=>{
    if(electron)bridge.desktop={isDesktop:true,hostname:"Local",appVersion:"0.1.0",runnerStatus:async()=>({running:true,configured:true,node_id:"node-mac"})} as unknown as DesktopBridge;
    const initial=fixture();
    const done=initial.task_history![0],canceled=initial.tasks!.find(t=>t.id==="task-preview-release")!;
    await api.mutate({type:"task.cancel",task_id:canceled.id});
    const reopen=vi.spyOn(api,"mutate").mockClear();
    await render();await openTasks();
    const view=list();
    await menu(view,"task-preview-config");
    expect(button(document,"重新打开")).toBeUndefined();
    for(const label of ["标记完成","编辑标题/摘要","取消任务"])expect(button(document,label)).toBeTruthy();
    await click(card(view,"task-preview-config").querySelector<HTMLButtonElement>(".task-more")!);
    await filterTasks("done");
    expect(card(view,done.id).dataset.status).toBe("done");
    await menu(view,done.id);expect(button(document,"重新打开")).toBeTruthy();
    expect(button(document,"取消任务")).toBeUndefined();
    await click(button(document,"重新打开"));
    expect(reopen).toHaveBeenCalledWith({type:"task.reopen",task_id:done.id,expected_version:done.version});
    await filterTasks("active");
    expect(card(view,done.id).dataset.status).toBe("doing");
    expect(card(view,done.id).textContent).not.toContain(done.summary);
    expect(view.querySelectorAll(`[data-task-id="${done.id}"]`)).toHaveLength(1);
    await filterTasks("canceled");
    expect(card(list(),canceled.id).dataset.status).toBe("canceled");
    // Simulate a delayed rejection. No optimistic status change, and the
    // original task remains available for retry.
    let reject!:(error:Error)=>void;
    reopen.mockImplementationOnce(()=>new Promise((_resolve,fail)=>{reject=fail;}));
    await menu(list(),canceled.id);
    expect(button(document,"重新打开")).toBeTruthy();
    expect(button(document,"标记完成")).toBeUndefined();
    await click(button(document,"重新打开"));
    const more=card(list(),canceled.id).querySelector<HTMLButtonElement>(".task-more")!;
    expect(more.disabled).toBe(true);
    await click(more);
    expect(reopen.mock.calls.filter(([a])=>a.type==="task.reopen")).toHaveLength(2);
    expect(card(list(),canceled.id).dataset.status).toBe("canceled");
    await act(async()=>reject(Error("offline")));
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("无法重新打开任务");
    expect(more.disabled).toBe(false);
    expect(card(list(),canceled.id).textContent).not.toContain(canceled.summary);
    await menu(list(),canceled.id);await click(button(document,"重新打开"));
    expect(reopen.mock.calls.filter(([a])=>a.type==="task.reopen")).toHaveLength(3);
    await filterTasks("active");expect(card(list(),canceled.id).dataset.status).toBe("doing");
    expect(card(list(),canceled.id).textContent).not.toContain(canceled.summary);
    expect(card(list(),canceled.id).textContent).not.toContain("执行中");
    expect(list().querySelectorAll(`[data-task-id="${canceled.id}"]`)).toHaveLength(1);
    const saved=await api.load();
    expect(saved.workers.find(w=>w.worker_id==="worker-stage2")?.status).toBe("running");
    expect(saved.tasks?.find(t=>t.id===canceled.id)).toMatchObject({status:"doing",closed_at:null,summary:canceled.summary,activities:canceled.activities});
  });
  it("refreshes active tasks on task and item events without a full load",async()=>{
    let state:Workspace=fixture(),emit!:(event:WorkspaceEvent)=>void;
    const sync=vi.fn(async()=>state),load=vi.fn(async()=>state);
    bridge.apiOverride={...api,load,sync,subscribe:async(_uid,_signal,callback)=>{emit=callback;}};
    await render();await openTasks();
    expect(card(list(),"task-preview-release")).not.toBeNull();
    state={...state,tasks:state.tasks.filter(t=>t.id!=="task-preview-release")};
    await act(async()=>{emit({event_id:"task",type:"task.updated",user_id:state.account!.user_id,resource_type:"task",resource_id:"task-preview-release",occurred_at:new Date().toISOString(),payload:{}});await vi.advanceTimersByTimeAsync(150);});
    expect(sync).toHaveBeenCalledWith(expect.objectContaining({domains:["tasks"]}));
    expect(load).toHaveBeenCalledTimes(1);expect(card(list(),"task-preview-release")).toBeNull();
    state={...state,tasks:[]};
    await act(async()=>{emit({event_id:"item",type:"item.updated",user_id:state.account!.user_id,resource_type:"item",resource_id:"updated",occurred_at:new Date().toISOString(),payload:{}});await vi.advanceTimersByTimeAsync(150);});
    expect(sync).toHaveBeenLastCalledWith(expect.objectContaining({domains:["tasks"]}));
    expect(list().querySelectorAll(".structured-task")).toHaveLength(0);
  });
  it("merges a burst of independent events and refreshes tasks after reconnection",async()=>{
    const state=fixture(),sync=vi.fn(async()=>state);
    let emit!: (event?:WorkspaceEvent)=>void;
    bridge.apiOverride={...api,load:async()=>state,sync,subscribe:async(_uid,_signal,callback)=>{emit=callback;}};
    await render();await openTasks();
    await act(async()=>{
      for(const kind of ["worker","item","collaboration","bot","task","session"]) emit({
        event_id:kind,type:kind+".updated",user_id:state.account!.user_id,resource_type:kind,resource_id:"event-id",
        occurred_at:new Date().toISOString(),payload:{}
      });
      await vi.advanceTimersByTimeAsync(150);
    });
    expect(sync).toHaveBeenCalledOnce();
    expect(sync).toHaveBeenCalledWith(expect.objectContaining({domains:["workers","tasks","collaborations","bots"],sessionIds:["event-id"]}));
    await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
    expect(sync).toHaveBeenLastCalledWith(expect.objectContaining({domains:["nodes","profile","tasks"]}));
  });
  it("refreshes expanded history on task events even when active projections are identical",async()=>{
    const state=fixture();
    let emit!:(event:WorkspaceEvent)=>void;
    let past=state.task_history![0];
    const listWorkspaceTasks=vi.fn(async()=>({tasks:[past]}));
    bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,listWorkspaceTasks,subscribe:async(_uid,_signal,callback)=>{emit=callback;}};
    await render();await openTasks();
    const view=list();
    await filterTasks("done");
    expect(card(view,past.id).textContent).toContain(past.title);
    past={...past,title:"历史任务进展已更新"};
    await act(async()=>{emit({event_id:"past",type:"task.updated",user_id:state.account!.user_id,resource_type:"task",resource_id:past.id,occurred_at:new Date().toISOString(),payload:{}});await vi.advanceTimersByTimeAsync(150);});
    expect(card(view,past.id).textContent).toContain("历史任务进展已更新");
    expect(listWorkspaceTasks).toHaveBeenCalledTimes(2);
  });
  it("preserves workspace action on a busy-device conflict, disables repeats and reconciles expired cards",async()=>{
    const state=fixture();
    let reject!:(e:Error)=>void;
    const writes=vi.fn(()=>new Promise<Workspace>((_resolve,fail)=>{reject=fail;}));
    bridge.apiOverride={...api,load:async()=>state,mutate:async a=>a.type==="workspace.action.answer"?writes():state};
    await render();await openTasks();await click(card(list(),"task-preview-config").querySelector("button")!);
    await click(document.querySelector<HTMLButtonElement>(".task-timeline button")!);
    const question=()=>host.querySelector(".workspace-action-card")!;
    expect(question().querySelector(".worker-decision-node")).toBeNull();
    expect(question().textContent).toContain("研究员、负责人");
    await click(button(question(),"确认"));
    expect(button(question(),"取消").disabled).toBe(true);
    await act(async()=>reject(new RemoteRequestError("ACTIVE_WORKERS_EXIST",409)));
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("设备智能体仍有任务执行");
    expect(button(question(),"确认").disabled).toBe(false);
    await click(button(question(),"确认"));
    await act(async()=>reject(new RemoteRequestError("changed",409,undefined,undefined,"expired")));
    expect(question().textContent).toContain("已失效");
    expect(question().querySelector("button")).toBeNull();
    expect(writes).toHaveBeenCalledTimes(2);
  });
});

it.each(["PAI_HOST_OFFLINE","HOST_AGENT_UNAVAILABLE","HOST_STORAGE_UNAVAILABLE","HOST_TIMEOUT","device_paused","UNKNOWN"])(
  "keeps the Pai proposal actionable and shows only safe errors for %s",async code=>{
    const state=previewSeed();
    const s=emptySession("main-bot-secretary","bot-secretary","Proposal");
    s.is_main=true;
    s.last_message_at=new Date().toISOString();
    s.needs_you=true;
    s.messages=[{message_id:"a",role:"assistant",content:"",created_at:s.last_message_at,
      question_card:{kind:"pai-create",task_id:"t",activity_id:"a",title:"QA",description:"Review",device:"Desk",revision:1,expires_at:"2099-01-01T00:00:00Z"}}];
    state.sessions=[s];
    const done=structuredClone(state);
    done.sessions[0].messages[0].card_status="confirmed";
    done.sessions[0].messages[0].question_card!.bot_id=state.bots[1].bot_id;
    const confirm=vi.fn(async()=>done).mockRejectedValueOnce(new RemoteRequestError("ACTIVE_WORKERS_EXIST: untrusted detail",code==="HOST_TIMEOUT"?504:code==="device_paused"?403:409,undefined,code));
    bridge.apiOverride={...api,mode:"remote",load:async()=>state,sync:async()=>state,paiPreview:async()=>"Full profile",
      mutate:async a=>a.type==="pai.decide"?confirm():state,subscribe:async(_user,_signal,_change,_disconnect,ready)=>ready?.()};
    vi.spyOn(document,"hidden","get").mockReturnValue(false);
    await render();
    const button=(name:string)=>[...host.querySelectorAll<HTMLButtonElement>(".question-card button")].find(b=>b.textContent===name)!;
    await click(button("查看完整人设"));
    await click(button("确认创建"));
    const alert=document.querySelector(".toast [role=alert]")?.textContent;
    expect(alert).not.toContain("untrusted detail");
    expect(alert).toContain(code==="UNKNOWN"?"创建申请未更新":"设备暂不可用");
    expect(button("确认创建").disabled).toBe(false);
    await click(button("确认创建"));
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(button("打开对话")).toBeTruthy();
    expect(document.querySelector(".toast [role=alert]")).toBeNull();
  });

it("enables remote approvals only after SSE ready and invalidates a stale stream on reconnect",async()=>{
  const state=previewSeed();
  const session=emptySession("main-bot-secretary","bot-secretary","Approval");
  session.is_main=true;
  session.last_message_at=new Date().toISOString();
  session.needs_you=true;
  session.messages=[{message_id:"m",role:"assistant",content:"",created_at:session.last_message_at,
    question_card:{kind:"agent-approval",approval_id:"a",task_id:"t",activity_id:"m",target:"workspace",
      operation:"command",expires_at:new Date(Date.now()+60_000).toISOString()}}];
  state.sessions=[session];
  const streams:{ready:()=>void;disconnect:()=>void}[]=[];
  const mutate=vi.fn(async()=>state);
  bridge.apiOverride={...api,mutate,mode:"remote",load:async()=>state,sync:async()=>state,
    subscribe:async(_user,_signal,_change,disconnect,ready)=>{streams.push({ready:ready!,disconnect:disconnect!})}};
  vi.spyOn(document,"hidden","get").mockReturnValue(false);
  await render();
  const disabled=()=>host.querySelector<HTMLButtonElement>(".agent-approval button")!.disabled;
  expect(disabled()).toBe(true);
  const first=streams.at(-1)!;
  await act(async()=>first.ready());
  expect(disabled()).toBe(false);
  const button=host.querySelector<HTMLButtonElement>(".agent-approval button")!;
  const blocked=async()=>{
    expect(disabled()).toBe(false);
    expect(button.isConnected).toBe(true);
    mutate.mockClear();
    await click(button);
    expect(mutate).not.toHaveBeenCalled();
  };
  await act(async()=>first.disconnect());
  await blocked();
  await act(async()=>first.ready());
  expect(disabled()).toBe(false);
  await act(async()=>{window.dispatchEvent(new Event("offline"))});
  await blocked();
  await act(async()=>{window.dispatchEvent(new Event("online"))});
  await act(async()=>first.ready());
  await blocked();
  await act(async()=>streams.at(-1)!.ready());
  expect(disabled()).toBe(false);
});

describe("unused chat drafts",()=>{
 const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
 const main=()=>member("艾拉");
 const sendButton=()=>host.querySelector<HTMLButtonElement>(".send-button")!;
 const temporary=()=>host.querySelectorAll(".session-tab[data-temporary=true]");
 const selectFiles=async(files:File[])=>{
   const picker=host.querySelector<HTMLInputElement>('.composer input[type=file]')!;
   Object.defineProperty(picker,"files",{value:files,configurable:true});
   await act(async()=>picker.dispatchEvent(new Event("change",{bubbles:true})));
 };
 it.each(["", "   \n\t"])("keeps Main IDs and omits empty draft previews (%j) across switches", async text => {
   await render();
   const first=selected();
   await typeText(input(),text);
   expect(member("艾拉").textContent).not.toContain("草稿");
    expect(host.querySelector(".session-tabs")).toBeNull();
   await click(findSession("开发派派","Dev recent"));
   expect(temporary()).toHaveLength(0);
   expect(input().value).toBe("");
   await click(main());
   expect(selected()).toBe(first);
   expect(input().value).toBe(text);
   await click(member("负责人"));
   const other=selected();
   await typeText(input(),text);
   await click(main());
   expect(temporary()).toHaveLength(0);
   expect(member("负责人").textContent).not.toContain("草稿");
   await click(member("负责人"));
   expect(selected()).toBe(other);
   expect(input().value).toBe(text);
 });
 it.each(["zh", "en"] as const)("keeps %s phone drafts in the composer without replacing topic titles", async lang => {
   localStorage.setItem("skiff.language", lang);
   await render(390);
   const topic=()=>findSession("开发派派","Dev recent");
   await click(topic());
   const check = async () => {
     const draft = input().value;
     const panel = await openHistory();
     expect(panel.querySelector(".draft-preview,.history-meta,time")).toBeNull();
     expect(panel.querySelector(".all-session-row.selected strong")?.textContent).toBe("Dev recent");
     await closeHistory();
     await openDrawer();
     expect(topic().querySelector(".session-label")?.textContent).toBe("Dev recent");
     expect(member("开发派派").textContent).not.toMatch(/草稿|Draft/);
     await click(topic());
     expect(input().value).toBe(draft);
   };
   await typeText(input(), "  Align\n  toast  ");
   await check();
   await typeText(input(), "  ");
   await check();
   await typeText(input(), "Ready");
   await check();
   await click(sendButton());
   await check();
 });
 it("counts a one-character draft once without displacing any of the four recent topics", async () => {
   const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
   fixture.sessions = [...fixture.sessions,
     ...[5, 3, 1, 6, 2, 4].map(day => ({
       ...emptySession(`h${day}`, "bot-secretary", `History ${day}`),
       last_message_at:new Date(Date.now() - (day + 2) * 24 * hour).toISOString(),
     }))];
   localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
   await render();
   const rows = () => [...ownList("艾拉")!.querySelectorAll(".session-name")].map(row => row.textContent);
   expect(selected()).toBe("Secretary chat");
   await click(findSession("艾拉","History 1"));
   const id = selected();
   expect(rows()).toEqual(["History 1", "History 2", "History 3", "History 4"]);
   await typeText(input(), "字");
   expect(member("艾拉").textContent).not.toContain("草稿");
   expect(findSession("艾拉","History 1").getAttribute("aria-current")).toBe("true");
   expect(rows()).toEqual(["History 1", "History 2", "History 3", "History 4"]);
   await click(member("负责人"));
   expect(member("艾拉").textContent).not.toContain("草稿");
   await click(findSession("艾拉","History 1"));
   expect(selected()).toBe(id);
   expect(input().value).toBe("字");
   await typeText(input(), "");
   expect(member("艾拉").textContent).not.toContain("草稿");
    expect(host.querySelector(".session-tabs")).toBeNull();
   expect(rows()).toEqual(["History 1", "History 2", "History 3", "History 4"]);
   await click(findSession("艾拉", "History 1"));
   expect(temporary()).toHaveLength(0);
 });
 it("keeps Main and topic drafts separate without changing the four-topic limit", async () => {
   await render();
   await click(member("开发派派"));
   await click(findSession("开发派派", "Dev recent"));
   await typeText(input(),"topic draft");
   await click(member("开发派派"));
   await typeText(input(), "a");
   expect(findSession("开发派派", "Dev recent")).toBeTruthy();
   expect(ownList("开发派派")?.querySelectorAll(".session-row")).toHaveLength(4);
   await click(findSession("开发派派","Dev recent"));
   expect(selected()).toBe("Dev recent");
   expect(input().value).toBe("topic draft");
   await click(member("开发派派"));
   expect(input().value).toBe("a");
   await typeText(input(), " ");
   expect(findSession("开发派派", "Dev recent")).toBeTruthy();
   expect(member("开发派派").textContent).not.toContain("草稿");
 });
 it.each(["untouched","edited","deleted"] as const)("settles a failed durable send in the original chat after navigation (%s)",async edit=>{
   let fail!:(error:Error)=>void;
   vi.spyOn(api,"send").mockImplementationOnce(()=>new Promise((_resolve,reject)=>{fail=reject;}));
   await render();await typeText(input(),"  first message\n");await click(sendButton());
   expect(input().value).toBe("");
   if(edit!=="untouched")await typeText(input(),"new text");
   if(edit==="deleted")await typeText(input(),"");
   await click(member("开发派派"));await click(findSession("开发派派","Dev recent"));
   await typeText(input(),"another session");await act(async()=>fail(new Error("offline")));
   expect(input().value).toBe("another session");await click(member("艾拉"));
   expect(input().value).toBe(edit==="edited"?"new text":"");
   expect(host.querySelector('[data-local-send="failed"]')?.textContent).toContain("first message");
   await click(host.querySelector<HTMLButtonElement>(".send-failure")!);
   await click(document.querySelector<HTMLButtonElement>(".resend-dialog .ghost")!);
   expect(host.querySelector("[data-local-send]")?.textContent).toContain("first message");
   expect(input().value).toBe(edit==="edited"?"new text":"");
 });

 it("reuses the selected topic from every desktop entrance, isolates local drafts by session and discards them on refresh",async()=>{
   const mutate=vi.spyOn(api,"mutate");
   const prepare=vi.spyOn(api,"prepareSession");
   const before=localStorage.getItem("skiff.preview.v2");
   await render();
   const topic=()=>findSession("开发派派","Dev recent");
   await click(topic());const draft=selected()!;
   expect(draft).toBe("Dev recent");
   expect(temporary()).toHaveLength(0);
   expect(host.querySelector("[data-testid=composer-model-status]")).toBeNull();
   await typeText(input(),"not in history 226");
   await click(topic());
   expect(selected()).toBe(draft);expect(input().value).toBe("not in history 226");
   expect(ownList("开发派派")!.querySelectorAll(".session-row")).toHaveLength(4);
   const panel=await openHistory();
   expect(panel.querySelector(".draft-preview,.history-meta,time")).toBeNull();
   expect(topic().querySelector(".session-name")?.textContent).toBe("Dev recent");
   await click(titleButton("打开话题 Dev recent"));
   expect(selected()).toBe(draft);expect(input().value).toBe("not in history 226");
   expect(document.querySelector(".chat-hub")).toBeNull();
   expect((await api.search({q:"not in history 226"})).messages).toEqual([]);
   expect((await api.search({q:"新会话"})).sessions).toEqual([]);
   expect(localStorage.getItem("skiff.preview.v2")).toBe(before);
   await click(main());expect(temporary()).toHaveLength(0);
   await click(topic());expect(selected()).toBe(draft);expect(input().value).toBe("not in history 226");
   await click(member("负责人"));const other=selected();
   await typeText(input(),"research unsent");
   expect(other).not.toBe(draft);expect(member("负责人").textContent).not.toContain("[草稿]");
   await click(main());await click(topic());
   expect(selected()).toBe(draft);expect(input().value).toBe("not in history 226");
   await click(member("负责人"));expect(selected()).toBe(other);expect(input().value).toBe("research unsent");
   expect(titleButton("关闭会话 主会话")).toBeNull();
   expect(document.querySelector("dialog[open]")).toBeNull();
   await click(member("开发派派"));
   expect(selected()).not.toBe(other);expect(input().value).toBe("");
   expect(temporary()).toHaveLength(0);
   await typeText(input(),"discard on reload");
   expect(mutate.mock.calls.some(([action])=>action.type==="session.create"||action.type==="session.close")).toBe(false);
   expect(prepare).not.toHaveBeenCalled();
   const beforeReload=selected();
   await act(async()=>root.unmount());root=createRoot(host);await render();
   expect(temporary()).toHaveLength(0);
   expect(selected()).not.toBe(beforeReload);expect(input().value).toBe("");
   expect(localStorage.getItem("skiff.preview.v2")).not.toContain("discard on reload");
 });
 it.each([false,true])("opens device setup from either New Pai entry without losing the form (desktop=%s)",async desktop=>{
   const state=previewSeed();
   state.bots=[];state.sessions=[];state.nodes=[];
   storage.setItem("skiff.preview.v2",JSON.stringify(state));
   if(desktop)bridge.desktop={isDesktop:true,hostname:"Local",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
   await render();
   const sync=api.hosts!,ready=fixtureHosts(previewSeed()).snapshot!;
   for(const opener of [".main-area .river-empty button",".sidebar-new-pai"]){
     await click(host.querySelector<HTMLButtonElement>(opener)!);
     const form=document.querySelector<HTMLDialogElement>("dialog:has(.pai-create)")!;
     await typeText(form.querySelector("input")!,"小禾");
     await typeText(form.querySelector("textarea")!,"整理周报");
     expect(form.querySelector("select")!.selectedOptions[0].textContent).toBe("暂无可用设备");
     expect(form.querySelector<HTMLButtonElement>("button[type=submit]")!.disabled).toBe(true);
     const configure=[...form.querySelectorAll("button")].find(b=>b.textContent===(desktop?"配置本机智能体":"添加设备"));
     expect(configure).toBeDefined();
     await click(configure!);
     expect(document.querySelector(".host-onboarding")?.textContent).toContain(desktop?"在这台电脑上运行派派":"自己的电脑");
     if(opener===".sidebar-new-pai"){
       act(()=>sync.begin().publish(ready));
       expect(configure!.isConnected).toBe(false);
       expect(form.querySelector<HTMLButtonElement>("button[type=submit]")!.disabled).toBe(false);
     }else await click(document.querySelector<HTMLButtonElement>(".host-onboarding .ghost")!);
     expect(document.querySelector(".host-onboarding")).toBeNull();
     expect(form.querySelector("input")!.value).toBe("小禾");
     expect(form.querySelector("textarea")!.value).toBe("整理周报");
     await click(form.querySelector<HTMLButtonElement>("header [aria-label=关闭]")!);
   }
 });
 it.each([
   ["zh",1440,false],["en",390,false],["en",1440,true],
 ] as const)("creates a hosted Pai without sending or losing the existing draft (%s, %i, desktop=%s)",async(lang,width,desktop)=>{
   const zh=lang==="zh",label=zh?"新建派派":"New Pai";
   localStorage.setItem("skiff.language",lang);
   if(desktop)bridge.desktop={isDesktop:true,hostname:"Local",runnerStatus:async()=>({running:false,configured:false})} as DesktopBridge;
   const create=vi.fn().mockResolvedValue({id:"designer",status:"ready"}),send=vi.spyOn(api,"send");
   const state=await api.load();
   const load=vi.fn(async()=>state);
   bridge.apiOverride={...api,load,hostCommands:{create} as unknown as SkiffApi["hostCommands"]};
   await render(width);
   await click(member(zh?"艾拉":"Ella"));
   const draft=selected();
   await typeText(input(),"Keep this unrelated draft");
   if(width<768)await openDrawer();
   await click(document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!);
   const dialog=document.querySelector("dialog:has(.host-creation)")!;
   expect(dialog.textContent).not.toMatch(/艾拉|Ella/);
   const submit=dialog.querySelector<HTMLButtonElement>("button.primary")!;
   expect(submit.disabled).toBe(true);
   expect(dialog.querySelector<HTMLImageElement>(".member-avatar-button img")?.src).toMatch(/jelly-avatar\/first-pai\.png$/);
   let avatar: string | undefined;
   if (desktop) {
     await click(dialog.querySelector<HTMLButtonElement>(".member-avatar-button")!);
     expect(document.querySelector(".pai-avatar-modal .tabs")).toBeNull();
     await confirmAvatarPhoto();
     avatar=avatarPhoto;
     expect(create).not.toHaveBeenCalled();
     expect(dialog.querySelector<HTMLElement>(".avatar")!.dataset.avatarMode).toBe("photo");
   }
   await typeText(dialog.querySelector("input")!,"  Designer  ");
   expect(submit.disabled).toBe(true);
   await typeText(dialog.querySelector("textarea")!,"  Design icons  ");
   const hosts=api.hosts!,current=hosts.confirmed!;
   state.bots.push({...state.bots[0],bot_id:"designer",name:"Designer",setup_status:"ready"});
   act(()=>hosts.begin().publish({...current,bots:[...current.bots,{...current.bots[0],id:"designer",setup_status:"ready"}]}));
   await click(submit);
   expect(create).toHaveBeenCalledExactlyOnceWith({name:"Designer",purpose:"Design icons",host_node_id:"node-mac",avatar,idempotency_key:expect.any(String)},expect.any(AbortSignal));
   expect(send).not.toHaveBeenCalled();
   expect(heading()).toBe("Designer");
   if(width<768)await openDrawer();
   await click(member(zh?"艾拉":"Ella"));
   expect(selected()).toBe(draft);expect(input().value).toBe("Keep this unrelated draft");
 });
 it("does not submit to another device on an ambiguous creation result",async()=>{
   const create=vi.fn().mockRejectedValue(Error("timeout"));
   bridge.apiOverride={...api,hostCommands:{create} as unknown as SkiffApi["hostCommands"]};
   await render();await click(titleButton("新建派派"));
   const dialog=document.querySelector("dialog[open]")!;
   await typeText(dialog.querySelector("input")!,"设计派派");
   await typeText(dialog.querySelector("textarea")!,"Design icons");
   await click(dialog.querySelector<HTMLButtonElement>("button.primary")!);
   expect(dialog.querySelector("input")!.matches(":disabled")).toBe(true);
   expect(dialog.querySelector("[role=alert]")!.textContent).toContain("确认");
   expect(create).toHaveBeenCalledOnce();
 });
 it("only offers setup actions on a confirmed failure and withdraws them immediately on retry",async()=>{
   const state=await api.load();
   const pai={...state.bots[0],bot_id:"pending",name:"Designer",host_node_id:"node-mac",
     setup_status:"failed" as const,setup_error:"设备离线"};
   state.bots.push(pai);
   let reject!:()=>void;
   const retrySetup=vi.fn(()=>new Promise<void>((_,fail)=>{reject=()=>fail(Error("timeout"));}));
   const load=vi.fn(async()=>state);
   bridge.apiOverride={...api,load,hostCommands:{retrySetup} as unknown as SkiffApi["hostCommands"]};
   await render();
   await click(member("Designer"));
   const hosts=api.hosts!, current=hosts.confirmed!;
   const publish=(setup_status?:"failed"|"initializing")=>act(()=>hosts.begin().publish({...current,onboarding:{...current.onboarding},
     bots:[...current.bots,{...current.bots[0],id:pai.bot_id,setup_status}]}));
   const progress=()=>{
     expect(host.querySelector(".pai-setup [role=status]")).toBeTruthy();
     expect(document.querySelector(".pai-setup :is(button,a,[tabindex],[role=button]),.member-delete-modal")).toBeNull();
     expect(member(pai.name).textContent).toContain("配置中");
   };
   progress();
   publish("failed");
   expect(host.querySelector(".pai-setup [role=alert]")?.textContent).toContain(pai.setup_error);
   await click(host.querySelector(".pai-setup .text-button")!);
   expect(document.querySelector(".member-delete-modal .danger:disabled")).toBeTruthy();
   const modal=document.querySelector(".member-delete-modal");
   act(()=>hosts.connection(false));
   expect(document.querySelector(".member-delete-modal")).toBe(modal);
   expect(host.querySelector(".pai-setup [role=alert]")).toBeTruthy();
   act(()=>hosts.connection(true));
   publish();
   progress();
   publish("failed");
   const retry=host.querySelector<HTMLButtonElement>(".pai-setup .secondary")!;
   act(()=>{retry.click();retry.click();});
   expect(retrySetup).toHaveBeenCalledExactlyOnceWith(pai.bot_id,expect.any(AbortSignal));
   progress();
   publish("initializing");
   await act(async()=>reject());
   progress();
   publish("failed");
   expect(host.querySelectorAll(".pai-setup button:enabled")).toHaveLength(2);
   load.mockRejectedValueOnce(Error("offline"));
   await click(host.querySelector(".pai-setup .secondary")!);
   await act(async()=>reject());
   progress();
   act(()=>hosts.event({type:"bot.updated",resource_id:current.bots[0].id}));
   progress();
   act(()=>hosts.event({type:"bot.updated",resource_id:pai.bot_id}));
   progress();
   publish("failed");
   expect(host.querySelectorAll(".pai-setup button:enabled")).toHaveLength(2);
 });
 it("keeps setup out of chat and does not jump back on a late ready event",async()=>{
   let state=await api.load();
   let emit!:(event:WorkspaceEvent)=>void;
   const pending={...state.bots[0],bot_id:"pending",name:"Designer",setup_status:"initializing" as const};
   state={...state,bots:[...state.bots,pending]};
   bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,subscribe:async(_user,_signal,listener)=>{emit=listener;}};
   await render();
   await click(member("Designer"));
   expect(host.querySelector(".pai-setup [role=status]")).toBeTruthy();
   expect(host.querySelector(".pai-setup button")).toBeNull();
   expect(host.querySelector(".chat-area")).toBeNull();
   await click(findSession("开发派派","Dev recent"));
   expect(heading()).toBe("开发派派");
   state={...state,bots:state.bots.map(b=>b.bot_id==="pending"?{...b,setup_status:"ready"}:b)};
   await act(async()=>{
     emit({event_id:"bot-ready",type:"bot.updated",user_id:state.account!.user_id,resource_type:"bot",resource_id:"pending",occurred_at:new Date().toISOString(),payload:{}});
     await vi.advanceTimersByTimeAsync(150);
   });
   expect(heading()).toBe("开发派派");
   await click(member("Designer"));
   expect(heading()).toBe("Designer");
 });
 it("refreshes a newly created Pai without switching the active chat",async()=>{
   let state=await api.load();const sync=vi.fn(async()=>state);
   let emit!:(event:WorkspaceEvent)=>void;
   bridge.apiOverride={...api,load:async()=>state,sync,subscribe:async(_user,_signal,listener)=>{emit=listener;}};
   await render();const id=selected();
   state={...state,bots:[...state.bots,{...state.bots[0],bot_id:"created",name:"新设计派派"}]};
   await act(async()=>{
     emit({event_id:"bot-created",type:"bot.created",user_id:state.account!.user_id,resource_type:"bot",resource_id:"created",occurred_at:new Date().toISOString(),payload:{}});
     await vi.advanceTimersByTimeAsync(150);
   });
   expect(sync).toHaveBeenCalledWith(expect.objectContaining({domains:["bots","tasks"]}));
   expect(member("新设计派派")).toBeTruthy();
   expect(selected()).toBe(id);
 });
 it("locks duplicate first sends in Main, reconciles early SSE, sends a follow-up conventionally and does not let a late response steal selection",async()=>{
   let state=await api.load(),emit!:(event?:WorkspaceEvent)=>void;
   let finishFirst!:(value:Workspace)=>void;
   let acceptFirst!:NonNullable<Parameters<SkiffApi["send"]>[0]["onAccepted"]>;
   const send=vi.fn<SkiffApi["send"]>(req=>{
     if(!acceptFirst){acceptFirst=req.onAccepted!;return new Promise(resolve=>{finishFirst=resolve;});}
     return Promise.resolve(state);
   });
   bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send,
     subscribe:async(_user,_signal,listener)=>{emit=listener;}};
   await render();const id=selected()!;
   await typeText(input(),"First message");await click(sendButton());
   expect(send.mock.calls[0][0]).toMatchObject({session_id:id,client_message_id:expect.stringMatching(/^[a-f0-9]{32}$/),bot_id:"bot-secretary",content:"First message"});
   expect(send.mock.calls[0][0].new_session_id).toBeUndefined();
   expect(sendButton().disabled).toBe(true);expect(input().readOnly).toBe(false);
   await click(main());expect(selected()).toBe(id);expect(send).toHaveBeenCalledOnce();
   expect(document.activeElement).not.toBe(input());
   input().blur(); // A later SSE admission must never replay the compose focus.
   const stamp=new Date().toISOString(),message={message_id:"first-durable",client_message_id:send.mock.calls[0][0].client_message_id,role:"user" as const,content:"First message",created_at:stamp,status:"sending" as const,turn_id:"turn-first"};
   const real={...state.sessions.find(s=>s.session_id===id)!,active_turn_id:"turn-first",status:"running" as const,messages:[message],last_message_preview:message.content};
   state={...state,sessions:state.sessions.map(s=>s.session_id===real.session_id ? real : s)};
   await act(async()=>{
     emit({event_id:"first-start",user_id:state.account!.user_id,type:"chat.stream.start",resource_type:"session",resource_id:id,occurred_at:stamp,payload:{session_id:id,bot_id:"bot-secretary",turn_id:"turn-first",seq:0}});
     await vi.advanceTimersByTimeAsync(150);
   });
   expect(temporary()).toHaveLength(0);expect(selected()).toBe(id);
   expect(document.activeElement).not.toBe(input());
   expect(input().value).toBe("");expect(host.querySelectorAll(".user-message")).toHaveLength(1);
   expect(ownList("艾拉")).toBeNull();
   await typeText(input(),"Follow-up");await click(titleButton("发送消息"));
   expect(send.mock.calls[1][0]).toMatchObject({session_id:id,delivery:"interrupt",turn_id:"turn-first",content:"Follow-up"});
   expect(send.mock.calls[1][0].new_session_id).toBeUndefined();
   await click(findSession("开发派派","Dev recent"));
   await act(async()=>{acceptFirst(message,real);finishFirst(state);});
   expect(selected()).toBe("Dev recent");expect(temporary()).toHaveLength(0);
   expect(ownList("艾拉")).toBeNull();
 });
 it.each([["TURN_CHANGED","轮次已变化"],["TOPIC_ARCHIVED","话题已归档"]])("retains the draft and explains %s",async(code,hint)=>{
   vi.spyOn(api,"send").mockRejectedValueOnce(new RemoteRequestError("fixture",409,undefined,code));
   await render();
   await typeText(input(),"Late");await click(sendButton());
   expect(input().value).toBe("Late");
   expect(document.body.textContent).toContain(hint);
 });
 it.each(["SESSION_ID_CONFLICT","INTENT_CONFLICT","INTENT_CANCELED","DELETION_IN_PROGRESS","VERSION_CONFLICT"])("710 reads back %s without switching sessions or resending",async code=>{
   const send=vi.spyOn(api,"send").mockRejectedValueOnce(new RemoteRequestError("fixture",409,undefined,code));
   await render();const id=selected();
   await typeText(input(),"Review this");await click(sendButton());
   expect(selected()).toBe(id);
   expect(input().value).toBe("Review this");
   expect(send).toHaveBeenCalledOnce();
   expect(host.querySelector(".send-failure")).toBeNull();
 });
 it("keeps the logical ID and text on uncertain failure, permits editing on definitive rejection, and commits once on retry",async()=>{
   const original=api.send.bind(api);
   const send=vi.spyOn(api,"send").mockRejectedValueOnce(new TypeError("network down"))
     .mockRejectedValueOnce(new RemoteRequestError("配额不足",413,undefined,"CLOUD_STORAGE_QUOTA_EXCEEDED"))
     .mockImplementation(original);
   await render();const id=selected();
   await typeText(input(),"Retry me");await click(sendButton());
   expect(input().value).toBe("");expect(input().readOnly).toBe(false);
   expect(host.querySelector(".send-failure")?.textContent).toBe("");expect(temporary()).toHaveLength(0);
   const first=send.mock.calls[0][0];
   await click(main());expect(selected()).toBe(id);await click(host.querySelector<HTMLButtonElement>(".send-failure")!);await confirmResend();
   expect(send.mock.calls[1][0]).toMatchObject({session_id:id,client_message_id:first.client_message_id});
   expect(input().value).toBe("Retry me");expect(storedSessions().find(s=>s.session_id===id)?.messages).toEqual([]);
   await typeText(input(),"Edited after rejection");await click(sendButton());
   expect(send.mock.calls[2][0].session_id).toBe(id);
   expect(send.mock.calls.every(([req])=>!req.new_session_id)).toBe(true);
   expect(send.mock.calls[2][0].client_message_id).not.toBe(first.client_message_id);
   expect(temporary()).toHaveLength(0);expect(input().value).toBe("");
   expect(storedSessions().find(s=>s.session_id===id)?.messages.filter(m=>m.role==="user").map(m=>m.content)).toEqual(["Edited after rejection"]);
 });
 it("keeps rejected attachments with the failed message while the next draft is edited",async()=>{
   mockImageUrls();
   let reject!:(e:Error)=>void;
   const send=vi.spyOn(api,"send").mockImplementationOnce(()=>new Promise((_,no)=>{reject=no;}));
   await render();
   await selectFiles([new File(["a"],"first.png",{type:"image/png"})]);
   await act(async()=>vi.advanceTimersByTimeAsync(150));
   await typeText(input(),"first");await click(sendButton());
   await typeText(input(),"second");
   await act(async()=>reject(new RemoteRequestError("rejected",400)));
   expect(input().value).toBe("second");
   expect(send.mock.calls[0][0].attachment_ids).toHaveLength(1);
   await click(host.querySelector<HTMLButtonElement>(".send-failure")!);
   await confirmResend();
   expect(send.mock.calls[1][0]).toMatchObject({content:"first",attachment_ids:send.mock.calls[0][0].attachment_ids});
   expect(input().value).toBe("second");
   await click(sendButton());
   expect(send.mock.calls[2][0]).toMatchObject({content:"second",attachment_ids:[]});
 });
 it("710 resends the same Main session and ordered attachments without a second upload",async()=>{
   mockImageUrls();
   const upload=vi.spyOn(api,"uploadAttachment");
   const send=vi.spyOn(api,"send").mockRejectedValueOnce(new RemoteRequestError("fixture",409,undefined,"PAI_HOST_OFFLINE"));
   await render();const id=selected();
   await selectFiles(["a","b"].map(name=>new File([name],name+".png",{type:"image/png"})));
   await act(async()=>vi.advanceTimersByTimeAsync(150));
   await typeText(input(),"Original");
   await click(sendButton());
   const first=send.mock.calls[0][0];
   expect(first.attachment_ids).toHaveLength(2);
   await typeText(input(),"Future draft");
   await click(host.querySelector<HTMLButtonElement>(".send-failure")!);
   await confirmResend();
   expect(send.mock.calls[1][0]).toMatchObject({session_id:id,content:"Original",
     attachment_ids:first.attachment_ids,client_message_id:first.client_message_id});
   expect(send.mock.calls[1][0].new_session_id).toBeUndefined();
   expect(upload).toHaveBeenCalledTimes(2);
   expect(input().value).toBe("Future draft");
   expect(host.querySelector(".send-failure")).toBeNull();
 });
 it("does not allocate on picker cancellation, uploads only valid files to Main and preserves the topic after removing its only attachment",async()=>{
   mockImageUrls();
   const original=api.uploadAttachment.bind(api);
   let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;});
   const prepare=vi.spyOn(api,"prepareSession"),send=vi.spyOn(api,"send");
   const upload=vi.spyOn(api,"uploadAttachment").mockImplementation(async(...args)=>{await gate;return original(...args);});
   await render();const id=selected()!;
   await typeText(input(),"text follows uploaded draft");
   const picker=host.querySelector<HTMLInputElement>('.composer input[type=file]')!;
   const pickerClick=vi.spyOn(picker,"click");await click(titleButton("添加附件"));expect(pickerClick).toHaveBeenCalledOnce();
   await selectFiles([]);await selectFiles([new File([],"empty.txt")]);
   const large=new File(["a"],"huge.png",{type:"image/png"});Object.defineProperty(large,"size",{value:21*1024**2});
   await selectFiles([large]);expect(prepare).not.toHaveBeenCalled();expect(upload).not.toHaveBeenCalled();
   await selectFiles([new File(["a"],"one.png",{type:"image/png"})]);
   await selectFiles([new File(["b"],"two.png",{type:"image/png"})]);expect(prepare).not.toHaveBeenCalled();
   expect(sendButton().disabled).toBe(true);
   expect(storedSessions().find(s=>s.session_id===id)?.messages).toEqual([]);
   await click(main());expect(selected()).toBe(id);
   await act(async()=>{release();await vi.advanceTimersByTimeAsync(150);});
   expect(upload).toHaveBeenCalledTimes(2);
   for(const [,scope] of upload.mock.calls)expect(scope).toMatchObject({bot_id:"bot-secretary",session_id:id});
   expect(temporary()).toHaveLength(0);await click(main());expect(selected()).toBe(id);expect(input().value).toBe("text follows uploaded draft");
   expect(host.querySelectorAll(".draft-attachment")).toHaveLength(2);
   await click(sendButton());expect(send.mock.calls[0][0]).toMatchObject({session_id:id,attachment_ids:expect.arrayContaining([expect.any(String),expect.any(String)])});
   expect(send.mock.calls[0][0].new_session_id).toBeUndefined();
   await click(findSession("开发派派","Dev previous"));const empty=selected();
   await selectFiles([new File(["x"],"only.png",{type:"image/png"})]);await act(async()=>vi.advanceTimersByTimeAsync(150));
   expect(storedSessions().some(s=>s.session_id===empty)).toBe(true);
   expect(member("开发派派").textContent).not.toContain("草稿");
   expect(findSession("开发派派", "新会话")).toBeUndefined();
   expect(findSession("开发派派", "Dev previous").textContent).not.toContain("草稿");
   expect(upload.mock.calls.at(-1)?.[1]).toMatchObject({bot_id:"bot-orange",session_id:empty});
   await click(main());
   expect(titleButton("移除附件 only.png")).toBeNull();
   await click(findSession("开发派派","Dev previous"));
   expect(selected()).toBe(empty);
   await click(titleButton("移除附件 only.png"));await act(async()=>vi.advanceTimersByTimeAsync(150));
   expect(storedSessions().some(s=>s.session_id===empty)).toBe(true);
   expect(titleButton("移除附件 only.png")).toBeNull();
   expect(member("开发派派").textContent).not.toContain("草稿");
    expect(host.querySelector(".session-tabs")).toBeNull();
   expect(selected()).toBe(empty);await click(findSession("开发派派","Dev previous"));expect(selected()).toBe(empty);
 });
 it("clears memory on sign-out and does not restore it when the same account signs in again",async()=>{
   await render();expect(selected()).toBe("Secretary chat");await typeText(input(),"private unsent");
   await click(host.querySelector<HTMLButtonElement>(".account-button")!);
   await click(document.querySelector<HTMLButtonElement>(".account-options button")!);
   await click(document.querySelector<HTMLButtonElement>(".profile-signout")!);
    expect(host.querySelector('[data-auth-state="signed-in"]')).not.toBeNull();
    await click(document.querySelector<HTMLButtonElement>("dialog[open] .primary")!);
   const login=[...host.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent==="进入预览")!;
   await click(login);await click(main());
   expect(input().value).toBe("");
 });
});

it("invalidates the member's in-memory chat draft on deletion and all draft text on an account change",async()=>{
 let state=await api.load(),emit!:(event?:WorkspaceEvent)=>void;
 bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,subscribe:async(_uid,_signal,listener)=>{emit=listener;}};
 const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
 await render();await typeText(input(),"private text in a durable chat");await click(member("研究员"));const removed=selected();await typeText(input(),"deleted member text");
 expect(findSession("研究员","Research history")).toBeTruthy();
 const original=state;
 state={...state,bots:state.bots.filter(b=>b.bot_id!=="bot-research"),sessions:state.sessions.filter(s=>s.bot_id!=="bot-research")};
 await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
 expect(selected()).not.toBe(removed);expect(document.querySelector(".sidebar-pai-main.selected")?.textContent??"").not.toContain("研究员");
 state=original;
 await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
 expect(findSession("研究员","Research history")).toBeTruthy();
 await click(member("研究员"));expect(selected()).toBe(removed);expect(input().value).toBe("");
 await typeText(input(),"account A draft");const accountA=selected();
 state={...state,account:{...state.account!,user_id:"account-b"}};
 await act(async()=>{emit();await vi.advanceTimersByTimeAsync(150);});
 await click(member("研究员"));expect(selected()).toBe(accountA);expect(input().value).toBe("");
 expect(findSession("研究员","Research history")).toBeTruthy();
 await click(member("艾拉"));expect(input().value).toBe("");
});

it("merges the first 202 after navigating away without changing the selected member",async()=>{
 let state=await api.load(),complete!:(state:Workspace)=>void,accept!:NonNullable<Parameters<SkiffApi["send"]>[0]["onAccepted"]>;
 const send=vi.fn<SkiffApi["send"]>(req=>{accept=req.onAccepted!;return new Promise(resolve=>{complete=resolve;});});
 bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send};
 await render();const id=selected()!;
 await typeText(host.querySelector<HTMLTextAreaElement>(".composer textarea")!,"Late receipt");
 await click(titleButton("发送消息"));await click(member("开发派派"));await click(findSession("开发派派","Dev recent"));
 const message={message_id:"late",role:"user" as const,content:"Late receipt",created_at:new Date().toISOString(),status:"queued" as const};
 const real={...state.sessions.find(s=>s.session_id===id)!,messages:[message]};
 state={...state,sessions:state.sessions.map(s=>s.session_id===real.session_id ? real : s)};
 await act(async()=>{accept(message,real);complete(state);});
 expect(selected()).toBe("Dev recent");expect(heading()).toBe("开发派派");expect(ownList("艾拉")).toBeNull();
 await click(member("艾拉"));
 expect(selected()).toBe(id);expect(host.querySelectorAll(".session-tab[data-temporary=true]")).toHaveLength(0);
 expect(host.querySelector(".queued-turn")?.textContent).toContain("Late receipt");
});

it("preserves edits when an uncertain first send is replayed with the original server receipt",async()=>{
 let state=await api.load();const send=vi.fn<SkiffApi["send"]>()
  .mockRejectedValueOnce(new TypeError("network down"))
  .mockImplementationOnce(async req=>{
   const message={message_id:"old-first",role:"user" as const,content:"Initial message",created_at:new Date().toISOString(),status:"queued" as const};
   const real={...state.sessions.find(s=>s.session_id===req.session_id)!,messages:[message]};
   state={...state,sessions:state.sessions.map(s=>s.session_id===real.session_id ? real : s)};
   req.onAccepted!(message,real);return state;
  });
 bridge.apiOverride={...api,load:async()=>state,sync:async()=>state,send};
 await render();
 const input=()=>host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
 await typeText(input(),"Initial message");await click(titleButton("发送消息"));
 await typeText(input(),"Edited draft");await click(host.querySelector<HTMLButtonElement>(".send-failure")!);await confirmResend();
 expect(send.mock.calls[1][0].content).toBe("Initial message");
 expect(send.mock.calls[1][0].session_id).toBe("Secretary chat");
 expect(send.mock.calls[1][0].session_id).toBe(send.mock.calls[0][0].session_id);
 expect(send.mock.calls.every(([req])=>!req.new_session_id)).toBe(true);
 expect(send.mock.calls[1][0].client_message_id).toBe(send.mock.calls[0][0].client_message_id);
 expect(host.querySelector(".session-tab[data-temporary=true]")).toBeNull();
 expect(input().value).toBe("Edited draft");expect(host.querySelector(".queued-turn")?.textContent).toContain("Initial message");
});

function mockImageUrls(){
  vi.stubGlobal("URL",class extends URL {
    static createObjectURL=vi.fn(()=>"blob:picture");
    static revokeObjectURL=vi.fn();
  });
}

describe("desktop local file references", () => {
  const archive = {node_id:"node-mac",device_name:"MacBook Pro",name:"build.tar",path:"/Users/test/work/build.tar",size_bytes:80*1024**2,is_directory:false};
  const folder = {device_name:"MacBook Pro",name:"assets",path:"/Users/test/work/assets",size_bytes:0,is_directory:true};
  const png = new Uint8Array([137,80,78,71,13,10,26,10]);
  beforeEach(()=>{
    let index=0;
    vi.mocked(nodeApi.send).mockReset().mockImplementation(async(file,target)=>({
      status:"completed",target_node_id:target,file_size:file.size,
      saved_path:"/devices/"+(index++?file.name.replace("."," (1)."):file.name),
    } as import("./api/nodeCapabilities").Transfer));
  });
  function markLocalNode() {
    const state=JSON.parse(localStorage.getItem("skiff.preview.v2")!) as Workspace;
    state.nodes.find(node=>node.node_id==="node-mac")!.local=true;
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
  }
  function transfer(form:HTMLElement, event:"drop"|"paste", files:File[]) {
    const e=new Event(event,{bubbles:true,cancelable:true});
    Object.defineProperty(e,event==="drop"?"dataTransfer":"clipboardData",{value:{files,items:[],types:["Files"]}});
    return act(async()=>{form.dispatchEvent(e);});
  }
  it("pastes the file list once instead of its image and text alternatives", async () => {
    markLocalNode();
    const inspectLocalPaths=vi.fn(async()=>({local_files:[archive,folder],skipped:false}));
    vi.stubGlobal("skiffDesktop",{isDesktop:true,inspectLocalPaths});
    const send=vi.spyOn(api,"send");
    await render();
    const input=host.querySelector<HTMLTextAreaElement>(".composer textarea")!;
    await typeText(input,"draft");
    input.setSelectionRange(1,3);
    const files=[new File(["data"],archive.name),new File([],folder.name)];
    const thumbnail=vi.fn(()=>new File([png],"image.png",{type:"image/png"}));
    const event=new Event("paste",{bubbles:true,cancelable:true});
    Object.assign(event,{clipboardData:{files,items:[{kind:"string",type:"text/plain"},{kind:"file",type:"image/png",getAsFile:thumbnail}]}});
    await act(async()=>{input.dispatchEvent(event);});
    expect(event.defaultPrevented).toBe(true);
    expect(inspectLocalPaths).toHaveBeenCalledExactlyOnceWith(files);
    expect(thumbnail).not.toHaveBeenCalled();
    await transfer(input,"paste",files);
    expect(host.querySelectorAll(".draft-local-file")).toHaveLength(2);
    expect([input.value,input.selectionStart,input.selectionEnd]).toEqual(["draft",1,3]);
    expect(send).not.toHaveBeenCalled();
    expect(nodeApi.send).not.toHaveBeenCalled();
  });
  it("pastes item-only documents to the original Main draft while switching to a topic",async()=>{
    markLocalNode();
    let release!:()=>void;
    const gate=new Promise<void>(resolve=>{release=resolve;});
    const inspectLocalPaths=vi.fn(async()=>{await gate;return {local_files:[archive],skipped:false};});
    vi.stubGlobal("skiffDesktop",{isDesktop:true,inspectLocalPaths});
    await render();
    await click(member("开发派派"));
    const file=new File(["data"],archive.name);
    const event=new Event("paste",{bubbles:true,cancelable:true});
    Object.assign(event,{clipboardData:{items:[{kind:"file",getAsFile:()=>null},{kind:"file",getAsFile:()=>file}]}});
    await act(async()=>{host.querySelector(".composer textarea")!.dispatchEvent(event);});
    expect(inspectLocalPaths).toHaveBeenCalledExactlyOnceWith([file]);
    await click(findSession("开发派派","Dev recent"));
    await act(async()=>{release();});
    expect(host.querySelector(".draft-local-file")).toBeNull();
    await click(member("开发派派"));
    expect(host.querySelector(".draft-local-file")?.textContent).toContain(archive.name);
  });
  it("rejects too many pasted documents without starting a transfer",async()=>{
    await render();
    await transfer(host.querySelector(".composer textarea")!,"paste",Array.from({length:11},(_,i)=>new File(["data"],i+".txt")));
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("最多添加 10");
    expect(nodeApi.send).not.toHaveBeenCalled();
  });
  it("keeps a local reference in Main and removes just the attachment", async () => {
    markLocalNode();
    vi.stubGlobal("skiffDesktop", {isDesktop:true, pickChatFiles:async () => ({
      local_files:[archive], skipped:false,
    })});
    await render();
    const id = selected();
    await click(titleButton("添加附件"));
    expect(member("艾拉").textContent).not.toContain("草稿");
    await click(member("负责人"));
    await click(member("艾拉"));
    expect(selected()).toBe(id);
    await click(titleButton("移除本机文件 build.tar"));
    expect(member("艾拉").textContent).not.toContain("草稿");
    await click(member("艾拉"));
    expect(host.querySelector(".session-tab[data-temporary]")).toBeNull();
  });
  it("picks metadata instantly, restores a rejected draft, and sends it alone without an upload or shell reservation", async () => {
    markLocalNode();
    const pickChatFiles=vi.fn(async()=>({local_files:[archive,folder],skipped:false}));
    const revealLocalFile=vi.fn(async()=>{});
    vi.stubGlobal("skiffDesktop",{isDesktop:true,pickChatFiles,revealLocalFile});
    const prepare=vi.spyOn(api,"prepareSession"),upload=vi.spyOn(api,"uploadAttachment");
    const send=vi.spyOn(api,"send").mockRejectedValueOnce(new TypeError("network down"));
    await render();
    const id=selected();
    await click(titleButton("添加附件"));
    expect(pickChatFiles).toHaveBeenCalledOnce();
    expect(host.querySelector(".composer input[type=file]")).toBeNull();
    expect(host.querySelectorAll(".draft-local-file")).toHaveLength(2);
    expect(host.querySelector(".draft-attachments")?.textContent).toContain("文件夹");
    expect(host.querySelector(".draft-attachments")?.textContent).toContain("本机");
    await click(titleButton("移除本机文件 assets"));
    expect(titleButton("发送消息").disabled).toBe(false);
    await click(titleButton("发送消息"));
    expect(host.querySelector(".draft-local-file")).toBeNull();
    expect(host.querySelector('[data-local-send="failed"] .local-file-card')?.textContent).toContain(archive.name);
    await click(host.querySelector<HTMLButtonElement>(".send-failure")!);await confirmResend();
    expect(send.mock.calls[1][0]).toMatchObject({session_id:id,content:"",local_files:[archive],client_message_id:send.mock.calls[0][0].client_message_id});
    expect(prepare).not.toHaveBeenCalled();
    expect(upload).not.toHaveBeenCalled();
    expect(host.querySelector(".draft-local-file")).toBeNull();
    expect(host.querySelector(".local-file-card")?.textContent).toContain("…/test/work");
    await click(titleButton("定位本机文件 build.tar"));
    expect(revealLocalFile).toHaveBeenCalledWith(archive.path,"node-mac");
  });
  it("references local picks and uploads clipboard screenshots with their original bytes", async () => {
    markLocalNode();
    const pickChatFiles=vi.fn(async()=>({local_files:[archive,{...archive,name:"picked.png",path:"/picked.png"}],skipped:false}));
    const pickedFolder=new File([],"assets");
    const droppedPhoto=new File([png],"dropped.png",{type:"image/png"});
    const pastedPhoto=new File([png],"pasted.png",{type:"image/png"});
    mockImageUrls();
    const inspectLocalPaths=vi.fn(async(files:File[])=>files.includes(pastedPhoto)?{local_files:[],skipped:true}:{local_files:[folder,{...archive,name:"dropped.png",path:"/dropped.png"}],skipped:false});
    vi.stubGlobal("skiffDesktop",{isDesktop:true,pickChatFiles,inspectLocalPaths});
    const upload=vi.spyOn(api,"uploadAttachment");
    const send=vi.spyOn(api,"send");
    await render();await click(titleButton("添加附件"));
    const form=host.querySelector<HTMLElement>(".composer")!;
    await transfer(form,"drop",[pickedFolder,droppedPhoto]);
    await transfer(form.querySelector("textarea")!,"paste",[pastedPhoto]);
    expect(inspectLocalPaths).toHaveBeenNthCalledWith(1,[pickedFolder,droppedPhoto]);
    expect(inspectLocalPaths).toHaveBeenCalledOnce();
    expect(upload).toHaveBeenCalledOnce();
    expect(upload.mock.calls[0][0]).toBe(pastedPhoto);
    expect(nodeApi.send).not.toHaveBeenCalled();
    expect(form.querySelectorAll(".draft-local-file")).toHaveLength(4);
    await click(titleButton("发送消息"));
    expect(send.mock.calls[0][0].attachment_ids).toHaveLength(1);
    expect(send.mock.calls[0][0]).toMatchObject({local_files:[archive,{name:"picked.png"},{...folder,node_id:"node-mac"},{name:"dropped.png"}]});
  });
  it("shows historical references as read-only in Web and routes ordinary Web drops to the Pai host", async () => {
    const state=JSON.parse(localStorage.getItem("skiff.preview.v2")!) as Workspace;
    state.sessions[0].messages=[{message_id:"local-history",role:"user",content:"",created_at:new Date().toISOString(),local_files:[archive]}];
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    const upload=vi.spyOn(api,"uploadAttachment");
    await render();
    const card=host.querySelector(".local-file-card")!;
    expect(card.tagName).toBe("DIV");
    expect(card.textContent).toContain("MacBook Pro");
    expect(card.querySelector(".local-file-path")?.getAttribute("title")).toBe(archive.path);
    expect(host.querySelector(".composer input[type=file]")).not.toBeNull();
    const text=new File(["notes"],"notes.txt",{type:"text/plain"});
    await transfer(host.querySelector(".composer")!,"drop",[text]);
    expect(upload).not.toHaveBeenCalled();
    expect(host.querySelector(".draft-local-file")?.textContent).toContain("MacBook Pro");
    expect(host.querySelector(".draft-local-file")?.getAttribute("title")).toContain("/devices/");
  });
  it("protects an otherwise empty history row during and after a document upload", async () => {
    const upload = vi.mocked(nodeApi.send).getMockImplementation()!;
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    vi.mocked(nodeApi.send).mockImplementationOnce(async (...args) => {
      await gate;
      return upload(...args);
    });
    const fixture: Workspace = JSON.parse(localStorage.getItem("skiff.preview.v2")!);
    fixture.sessions.push({...emptySession("document", "bot-secretary", "Report"), is_main:false, topic_status:"active"});
    localStorage.setItem("skiff.preview.v2", JSON.stringify(fixture));
    await render();
    await click(findSession("艾拉", "Report"));
    await transfer(host.querySelector(".composer")!, "drop", [new File(["test"], "report.pdf")]);
    const panel = await openHistory();
    for (const uploading of [true, false]) {
      if (!uploading) {
        await act(async () => { release(); await vi.advanceTimersByTimeAsync(150); });
        expect(host.querySelector(".draft-local-file")?.textContent).toContain("report.pdf");
      }
      await click(panel.querySelector<HTMLButtonElement>('[aria-label="话题操作 Report"]')!);
      await click(document.querySelector<HTMLButtonElement>(".agent-menu .danger")!);
      const dialog = document.querySelector<HTMLDialogElement>("dialog.storage-confirm[open]")!;
      expect(dialog.textContent).toContain("Report");
      await click(dialog.querySelector<HTMLButtonElement>(".secondary")!);
    }
  });

  it("keeps a document-only draft while its device upload finishes in the background", async () => {
    const upload = vi.mocked(nodeApi.send).getMockImplementation()!;
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    vi.mocked(nodeApi.send).mockImplementationOnce(async (...args) => {
      await gate;
      return upload(...args);
    });
    await render();
    const id = selected();
    await transfer(host.querySelector(".composer")!, "drop", [new File(["test"], "report.pdf")]);
    expect(member("艾拉").textContent).not.toContain("草稿");
    await click(member("负责人"));
    await act(async () => { release(); await vi.advanceTimersByTimeAsync(150); });
    await click(member("艾拉"));
    expect(selected()).toBe(id);
    expect(host.querySelector(".draft-local-file")?.textContent).toContain("report.pdf");
  });
  it("uses the existing Main for image drafts and submits images and device receipts separately",async()=>{
    mockImageUrls();
    const prepare=vi.spyOn(api,"prepareSession"),send=vi.spyOn(api,"send");
    await render();
    const id=selected();
    const form=host.querySelector<HTMLElement>(".composer")!;
    const file=new File(["test"],"report.pdf");
    await transfer(form,"drop",[file,file,new File([png],"photo.png",{type:"image/png"})]);
    expect(prepare).not.toHaveBeenCalled();
    expect(nodeApi.send).toHaveBeenCalledTimes(2);
    expect(host.querySelectorAll(".draft-local-file")).toHaveLength(2);
    await click(titleButton("发送消息"));
    expect(send.mock.calls[0][0]).toMatchObject({session_id:id,attachment_ids:[expect.any(String)],local_files:[
      {node_id:"node-mac",path:"/devices/report.pdf"},{node_id:"node-mac",path:"/devices/report (1).pdf"}]});
  });
  it("sends cross-computer desktop files to the current cloud Pai without invoking the local picker",async()=>{
    markLocalNode();
    const state=JSON.parse(localStorage.getItem("skiff.preview.v2")!) as Workspace;
    const cloud=state.nodes.find(n=>n.type==="cloud")!;
    cloud.owned=true;
    state.bots.forEach(b=>b.host_node_id=cloud.node_id);
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    const pickChatFiles=vi.fn();
    vi.stubGlobal("skiffDesktop",{isDesktop:true,pickChatFiles});
    const upload=vi.spyOn(api,"uploadAttachment");
    await render();
    const file=new File(["data"],"cloud.txt");
    await transfer(host.querySelector(".composer")!,"drop",[file]);
    expect(upload).toHaveBeenCalledWith(file,expect.objectContaining({target_node_id:cloud.node_id,session_id:selected()}));
    expect(pickChatFiles).not.toHaveBeenCalled();
    expect(nodeApi.send).not.toHaveBeenCalled();
  });
  it("shows a local error and never switches to cloud when the Pai host is offline",async()=>{
    const state=JSON.parse(localStorage.getItem("skiff.preview.v2")!) as Workspace;
    state.bots.forEach(b=>b.host_node_id="node-linux");
    localStorage.setItem("skiff.preview.v2",JSON.stringify(state));
    const image=vi.spyOn(api,"uploadAttachment");
    await render();
    await transfer(host.querySelector(".composer")!,"drop",[new File(["notes"],"notes.txt")]);
    expect(document.querySelector(".toast [role=alert]")?.textContent).toContain("已离线");
    expect(nodeApi.send).not.toHaveBeenCalled();expect(image).not.toHaveBeenCalled();
  });
});

it("Updates exposes the installed desktop version", async () => {
  bridge.desktop = {
    isDesktop: true, hostname: "Local", appVersion: "1.2.3", appBuild: 12,
    runnerStatus: async () => ({ running: false, configured: false }),
  } as unknown as DesktopBridge;
  const workspace = previewSeed();
  localStorage.setItem("skiff.preview.v2", JSON.stringify({ ...workspace, account: null }));
  await render();
  expect(host.querySelector(".loading-screen")).not.toBeNull();
  await click(host.querySelector<HTMLButtonElement>(".loading-screen button.primary")!);
  expect(host.querySelector("[data-auth-state=signed-in]")).not.toBeNull();
  // Settings shortcut works independently of the sidebar layout.
  await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: ",", ctrlKey: true })));
  await settlePanels();
  const settings = document.querySelector(".settings-dialog")!;
  expect(settings).not.toBeNull();
  await click(settings.querySelector<HTMLButtonElement>('[data-settings="about"] button')!);
  expect(document.querySelector(".about-dialog")?.textContent).toContain("1.2.3 (12)");
});

it.each([[390,true],[390,false],[1440,true],[1440,false]] as const)("mounts one authorized list banner after devices at %i, empty=%s",async(width,empty)=>{
  const state=await api.load();
  if(empty)state.nodes=[];
  const action=vi.fn();
  storage.setItem("skiff.preview.v2",JSON.stringify(state));
  vi.spyOn(hostRegistry,"hostExtensions").mockImplementation(sync=>({sync,registered:{
    "node.list.banner":()=> <HostActionRow icon={Server} title="Test" onClick={action}/>,
  }}));
  await render(width);
  await click(width===390 ? [...host.querySelectorAll<HTMLButtonElement>(".mobile-nav button")].find(b=>b.textContent==="设备")! : titleButton("设备"));
  const sync=api.hosts!,snapshot=sync.snapshot!;
  const banner=()=>host.querySelectorAll<HTMLButtonElement>(".host-action-row");
  const devices=()=>[...host.querySelectorAll(".device-row")].map(row=>[row.textContent,row.className]);
  expect(banner()).toHaveLength(0);
  const before=devices();
  expect(before.length===0).toBe(empty);
  const granted={...snapshot,onboarding:{...snapshot.onboarding,extensions:{...snapshot.onboarding.extensions,"node.list.banner":true}}};
  act(()=>sync.begin().publish(granted));
  expect(banner()).toHaveLength(1);
  expect(banner()[0].matches(".sidebar-scroll > :last-child")).toBe(true);
  if (empty) {
    const add=host.querySelector<HTMLButtonElement>(".river-empty button")!;
    expect(add.textContent).toBe("添加设备");
    await click(add);
    expect(document.querySelectorAll(".host-onboarding .host-action-row")).toHaveLength(2);
    await click(document.querySelector<HTMLButtonElement>(".host-onboarding .ghost")!);
    expect(host.querySelector(".nodes-shell")).not.toBeNull();
  }
  await click(banner()[0]);
  expect(action).toHaveBeenCalledOnce();
  expect(devices()).toEqual(before);
  act(()=>sync.begin().publish(snapshot));
  expect(banner()).toHaveLength(0);
  act(()=>sync.begin().publish(granted));
  const mounted=banner()[0];
  act(()=>sync.connection(false));
  expect(banner()[0]).toBe(mounted);
  expect(mounted.disabled).toBe(false);
  act(()=>sync.reset());
  expect(banner()).toHaveLength(0);
});

it("routes the list action once to the acquired device after SSE removes the slot",async()=>{
  const fixture=createPreviewApi(storage);
  bridge.apiOverride=fixture;
  const workspace=await fixture.load();
  const refresh=vi.fn(async()=>workspace);
  let finish!:()=>void;
  refresh.mockImplementationOnce(()=>new Promise(resolve=>{finish=()=>resolve(workspace);}));
  fixture.sync=refresh;
  let acquired!:(id:string)=>void;
  const Entry=({onHostAcquired}:{onHostAcquired:(id:string)=>void})=>{
    acquired=onHostAcquired;
    return <button>Test acquisition</button>;
  };
  vi.spyOn(hostRegistry,"hostExtensions").mockImplementation(sync=>({sync,registered:{"node.list.banner":Entry}}));
  await render();
  await click(titleButton("设备"));
  const sync=api.hosts!,base=sync.snapshot!;
  const publish=(grant:boolean)=>act(()=>sync.begin().publish({...base,onboarding:{...base.onboarding,
    extensions:{...base.onboarding.extensions,host_acquisition:grant,"node.list.banner":grant}}}));
  publish(true);
  expect(document.body.textContent).toContain("Test acquisition");
  publish(false);
  expect(document.body.textContent).not.toContain("Test acquisition");
  act(()=>{acquired("node-mac");acquired("node-linux");});
  await act(async()=>vi.advanceTimersByTimeAsync(160));
  expect(refresh).toHaveBeenCalledOnce();
  expect(host.querySelector(".device-row.selected")?.textContent).not.toContain("MacBook Pro");
  await act(async()=>finish());
  publish(false);
  await act(async()=>vi.advanceTimersByTimeAsync(160));
  expect(refresh).toHaveBeenCalledOnce();
  expect(host.querySelector(".device-row.selected")?.textContent).toContain("MacBook Pro");
  expect(host.querySelector(".node-detail-main h1")?.textContent).toContain("MacBook Pro");
  expect(document.querySelector("dialog,.acquired-refresh")).toBeNull();
  await click(titleButton("对话"));
  act(()=>acquired("node-mac"));
  publish(false);
  expect(host.querySelector(".chat-area")).not.toBeNull();
});
