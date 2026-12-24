// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { DesktopBridge, FolderPermission, FolderPermissionsResult } from "../desktop";
import { ToastProvider } from "./Toast";
import { SettingsDialog, type SettingsTab } from "./SettingsDialog";

const bridge = vi.hoisted(() => ({ desktop: undefined as DesktopBridge | undefined }));
vi.mock("../desktop", () => ({ get desktop() { return bridge.desktop; } }));
const initial: FolderPermission[] = [
  { id: "desktop", kind: "desktop", name: "Desktop", status: "unchecked" },
  { id: "documents", kind: "documents", name: "Documents", status: "unchecked" },
  { id: "downloads", kind: "downloads", name: "Downloads", status: "unchecked" },
  { id: "volume:Backup", kind: "volume", name: "Backup", status: "unchecked" },
];
const response = (entries = initial): FolderPermissionsResult => ({ supported: true, entries });
let host: HTMLDivElement, root: Root;
const render = (lang: "zh" | "en" = "zh", preview = false, initialTab: SettingsTab = "device") => act(async () => {
  root.render(<ToastProvider lang={lang}><SettingsDialog lang={lang} preview={preview} initialTab={initialTab} close={()=>{}} language={lang} setLanguage={()=>{}} theme="system" setTheme={()=>{}}/></ToastProvider>);
});
const panel = () => document.querySelector<HTMLElement>(".folder-permissions-setting")!;
const rows = () => [...panel().querySelectorAll<HTMLLIElement>("li")];
const button = (label: string, scope: ParentNode = panel()) =>
  [...scope.querySelectorAll<HTMLButtonElement>("button")].find(b => b.textContent === label || b.getAttribute("aria-label") === label)!;
const click = (element: HTMLElement) => act(async () => element.click());

function mock(platform = "darwin") {
  let entries = initial;
  const folderPermissionsList = vi.fn(async () => response(entries));
  const folderPermissionCheck = vi.fn(async (id: string) => {
    entries = entries.map(e => e.id === id ? { ...e, status: "granted" } : e);
    return response(entries);
  });
  const folderPermissionsAuthorizeAll = vi.fn();
  const openSystemPrivacySettings = vi.fn(async () => {});
  bridge.desktop = {
    isDesktop: true, windowChrome: { platform }, folderPermissionsList, folderPermissionCheck,
    folderPermissionsAuthorizeAll, openSystemPrivacySettings,
  } as unknown as DesktopBridge;
  return { folderPermissionsList, folderPermissionCheck, folderPermissionsAuthorizeAll, openSystemPrivacySettings };
}

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  bridge.desktop = undefined;
});
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });

it("synchronizes the beta channel switch with the native preference", async () => {
  mock();
  const setBeta = vi.fn(async () => {});
  let publish!: Parameters<NonNullable<DesktopBridge["onUpdate"]>>[0];
  bridge.desktop!.updateState = async () => ({ beta: false, status: "idle" });
  bridge.desktop!.onUpdate = listener => { publish = listener; return () => {}; };
  bridge.desktop!.setBetaUpdates = setBeta;
  const check = vi.fn(async()=>{});
  bridge.desktop!.checkUpdate = check;
  await render("zh", false, "general");
  expect(document.body.textContent).not.toContain("自动更新");
  expect(button("接收 Beta 版更新", document)).toBeUndefined();
  await click(button("更新",document));
  const toggle = button("接收 Beta 版更新", document);
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  await click(button("检查更新",document));
  expect(check).toHaveBeenCalledOnce();
  await click(toggle);
  expect(setBeta).toHaveBeenCalledWith(true);
  act(() => publish({ beta: true, status: "checking" }));
  await render("en", false, "general");
  expect(button("Receive Beta Updates", document).getAttribute("aria-checked")).toBe("true");
  act(() => publish({ beta: true, status: "downloading" }));
  expect(toggle.disabled).toBe(true);
});

it("discards a delayed Web Beta reply after opting out and restores the preference on remount",async()=>{
  const storage = new Map<string,string>();
  vi.stubGlobal("localStorage",{getItem:(k:string)=>storage.get(k),setItem:(k:string,v:string)=>storage.set(k,v)});
  vi.stubGlobal("location",new URL("https://updates.invalid"));
  let resolve!: (reply:Response)=>void;
  const delayed = new Promise<Response>(done=>{ resolve=done; });
  const request = vi.fn(async (url:string)=>url.includes("beta") ? delayed : Response.json({releases:[]}));
  vi.stubGlobal("fetch",request);
  await render("en",false,"updates");
  const toggle = ()=>button("Receive Beta Updates",document);
  await click(toggle());
  expect(request).toHaveBeenCalledTimes(2);
  await click(toggle());
  expect(request).toHaveBeenCalledTimes(3);
  expect(document.body.textContent).toContain("No installers available");
  await act(async()=>resolve(new Response("",{status:503})));
  expect(document.body.textContent).toContain("No installers available");
  expect(document.querySelector('[role="alert"]')).toBeNull();
  await click(toggle());
  await click(button("General",document));
  await click(button("Updates",document));
  expect(toggle().getAttribute("aria-checked")).toBe("true");
});

it("loads the macOS directory list only on the device tab, without probing or opening System Settings", async () => {
  const calls = mock();
  let changed!:()=>void;
  const off=vi.fn();
  bridge.desktop!.onFolderPermissionsChanged=notify=>{changed=notify;return off;};
  await render("zh", false, "general");
  expect(panel()).toBeNull();
  expect(calls.folderPermissionsList).not.toHaveBeenCalled();
  await click(button("本机设备", document));
  expect(calls.folderPermissionsList).toHaveBeenCalledOnce();
  const toggle = button("macOS 系统权限");
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(rows().map(row => row.querySelector(".folder-permissions-name")?.textContent)).toEqual(["桌面", "文稿", "下载", "Backup外置磁盘"]);
  expect(rows().every(row => row.textContent?.includes("未授权"))).toBe(true);
  await click(toggle);
  expect(rows()).toHaveLength(0);
  await click(toggle);
  expect(button("刷新列表")).toBeUndefined();
  calls.folderPermissionsList.mockResolvedValueOnce(response(initial.slice(0,3)));
  await act(async()=>changed());
  expect(rows()).toHaveLength(3);
  await click(button("通用",document));
  expect(off).toHaveBeenCalledOnce();
  expect(calls.folderPermissionsList).toHaveBeenCalledTimes(2);
  expect(calls.folderPermissionCheck).not.toHaveBeenCalled();
  expect(calls.folderPermissionsAuthorizeAll).not.toHaveBeenCalled();
  expect(calls.openSystemPrivacySettings).not.toHaveBeenCalled();
});

it("692 distinguishes last results and checks one location only after an explicit request", async () => {
  const calls = mock();
  const entries = initial.map((entry, i) => ({...entry, status:(["granted","denied","missing","error"] as const)[i]}));
  calls.folderPermissionsList.mockResolvedValue(response(entries));
  await render();
  expect(panel().textContent).not.toMatch(/一键预授权|完全磁盘访问|重新检查/);
  expect(rows().map(row => row.textContent)).toEqual(["桌面已授权","文稿未授权","下载未授权","Backup外置磁盘未授权"]);
  await render("en");
  expect(panel().textContent).toContain("Not authorized");
  expect(panel().textContent).not.toMatch(/Authorize all|Full Disk Access/);
  await click(button("How to allow · Documents · Not authorized"));
  const detail = document.querySelector("dialog:last-of-type")!;
  expect(detail.textContent).toContain("macOS may ask");
  calls.openSystemPrivacySettings.mockRejectedValueOnce(Error("private path"));
  await click(button("Open System Settings", detail));
  expect(document.body.textContent).toContain("Could not open System Settings");
  expect(calls.openSystemPrivacySettings).toHaveBeenCalledWith("files_and_folders");
  expect(calls.folderPermissionCheck).not.toHaveBeenCalled();
  await click(button("Check again", detail));
  expect(calls.folderPermissionCheck.mock.calls).toEqual([["documents"]]);
  expect(rows()[1].textContent).toContain("Authorized");
  expect(calls.folderPermissionsAuthorizeAll).not.toHaveBeenCalled();
  await click(button("General", document));
  expect(panel()).toBeNull();
  await click(button("Local Device", document));
  expect(calls.folderPermissionsList).toHaveBeenCalledTimes(2);
});

it("692 does not treat an unknown result as authorized", async () => {
  const calls = mock();
  calls.folderPermissionsList.mockResolvedValueOnce(response([{...initial[0],status:"unknown"} as unknown as FolderPermission]));
  await render();
  expect(panel().textContent).toContain("未授权");
  expect(panel().textContent).not.toMatch(/可访问|拒绝|如何开启/);
  expect(calls.folderPermissionCheck).not.toHaveBeenCalled();
});

it("692 retries a failed list without probing and prevents overlapping requests", async () => {
  const calls = mock();
  calls.folderPermissionsList.mockRejectedValueOnce(Error("private path"));
  await render("en");
  expect(panel().querySelector('[role="alert"]')?.textContent).toContain("Could not load locations");
  expect(panel().textContent).not.toContain("private path");
  let finish!: (value: FolderPermissionsResult) => void;
  calls.folderPermissionsList.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  await click(button("Retry"));
  expect(panel().textContent).toContain("Loading locations");
  await act(async () => finish(response()));
  expect(calls.folderPermissionCheck).not.toHaveBeenCalled();
  calls.folderPermissionCheck.mockRejectedValueOnce(Error("private path"));
  await click(button("How to allow · Desktop · Not authorized"));
  await click(button("Check again", document));
  expect(document.body.textContent).toContain("Could not check this location");
  expect(document.body.textContent).not.toContain("private path");
  calls.folderPermissionCheck.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  await click(button("How to allow · Desktop · Not authorized"));
  await click(button("Check again", document));
  expect(button("Refresh list")).toBeUndefined();
  expect(button("How to allow · Documents · Not authorized").disabled).toBe(true);
  await act(async () => finish(response()));
  expect(calls.folderPermissionCheck.mock.calls).toEqual([["desktop"],["desktop"]]);
});

it.each(["win32", "linux"])("hides the panel on %s desktop", async platform => {
  const calls = mock(platform);
  await render("en");
  expect(panel()).toBeNull();
  await render("zh", true);
  expect(panel()).toBeNull();
  expect(calls.folderPermissionsList).not.toHaveBeenCalled();
});
it("hides the panel on ordinary Web", async () => {
  await render("en");
  expect(panel()).toBeNull();
  expect(button("Local Device", document)).toBeUndefined();
});
it("hides the panel when the native response is unsupported", async () => {
  const calls = mock();
  calls.folderPermissionsList.mockResolvedValueOnce({ supported: false, entries: [] });
  await render("en");
  expect(panel()).toBeNull();
});
it("never simulates permissions in a Web preview", async () => {
  await render("zh", true);
  expect(panel()).toBeNull();
});
