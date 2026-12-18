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
  const folderPermissionsAuthorizeAll = vi.fn(async () => {
    entries = entries.map((entry, i) => ({ ...entry, status: (["granted", "denied", "missing", "error"] as const)[i] }));
    return response(entries);
  });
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
  await render("zh", false, "general");
  const toggle = button("接收测试版更新", document);
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  await click(toggle);
  expect(setBeta).toHaveBeenCalledWith(true);
  act(() => publish({ beta: true, status: "checking" }));
  await render("en", false, "general");
  expect(button("Receive beta updates", document).getAttribute("aria-checked")).toBe("true");
  act(() => publish({ beta: true, status: "downloading" }));
  expect(toggle.disabled).toBe(true);
});

it("loads the macOS directory list only on the device tab, without probing or opening System Settings", async () => {
  const calls = mock();
  await render("zh", false, "general");
  expect(panel()).toBeNull();
  expect(calls.folderPermissionsList).not.toHaveBeenCalled();
  await click(button("本机设备", document));
  expect(calls.folderPermissionsList).toHaveBeenCalledOnce();
  expect(panel().textContent).toContain("本机目录权限");
  const directory=document.querySelector(".receive-directory")!;
  expect(directory.compareDocumentPosition(panel()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(panel().querySelector("details")!.open).toBe(false);
  await click(panel().querySelector("summary")!);
  expect(panel().querySelector("details")!.open).toBe(true);
  expect(rows().map(row => row.querySelector(".folder-permissions-name")?.textContent)).toEqual(["桌面", "文稿", "下载", "Backup"]);
  expect(rows().every(row => row.textContent?.includes("未检测"))).toBe(true);
  expect(calls.folderPermissionCheck).not.toHaveBeenCalled();
  expect(calls.folderPermissionsAuthorizeAll).not.toHaveBeenCalled();
  expect(calls.openSystemPrivacySettings).not.toHaveBeenCalled();
});

it("updates individual and bulk results, exposes denied and full disk shortcuts, and rechecks", async () => {
  const calls = mock();
  await render();
  await click(button("检查 / 授权: 桌面"));
  expect(calls.folderPermissionCheck).toHaveBeenCalledWith("desktop");
  expect(rows()[0].textContent).toContain("已授权");
  await click(button("一键预授权"));
  expect(calls.folderPermissionsAuthorizeAll).toHaveBeenCalledOnce();
  expect(rows().map(row => row.querySelector(".folder-permissions-status")?.textContent)).toEqual(["已授权", "未授权", "不存在", "检查失败"]);
  expect(rows()[1].querySelector(".folder-permissions-status.denied")).not.toBeNull();
  await click(button("打开文件与文件夹：文稿"));
  expect(calls.openSystemPrivacySettings).toHaveBeenLastCalledWith("files_and_folders");
  await click(button("打开完全磁盘访问权限"));
  expect(calls.openSystemPrivacySettings).toHaveBeenLastCalledWith("full_disk_access");
  await click(button("重新检测: 文稿"));
  expect(calls.folderPermissionCheck).toHaveBeenLastCalledWith("documents");
  expect(rows()[1].textContent).toContain("已授权");
  expect(rows()[1].textContent).not.toContain("文件与文件夹");
});

it("keeps states during language and tab switches and translates all messages", async () => {
  const calls = mock();
  await render();
  await click(button("一键预授权"));
  await render("en");
  expect(panel().textContent).toContain("Local folder permissions");
  expect(panel().textContent).toContain("Authorize all");
  expect(rows().map(row => row.querySelector(".folder-permissions-status")?.textContent)).toEqual(["Granted", "Not granted", "Missing", "Check failed"]);
  expect(button("Open Files and Folders: Documents")).toBeTruthy();
  expect(button("Open Full Disk Access")).toBeTruthy();
  await click(button("General", document));
  expect(panel()).toBeNull();
  await click(button("Local Device", document));
  expect(rows()[1].textContent).toContain("Not granted");
  expect(calls.folderPermissionsList).toHaveBeenCalledTimes(2);
  expect(calls.folderPermissionsAuthorizeAll).toHaveBeenCalledOnce();
});

it("shows loading and retryable localized failures; prevents overlapping user actions", async () => {
  const calls = mock();
  let finish!: (value: FolderPermissionsResult) => void;
  calls.folderPermissionsList.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  await render("en");
  expect(panel().textContent).toContain("Loading folders…");
  expect(button("Authorize all").disabled).toBe(true);
  await act(async () => finish(response()));
  calls.folderPermissionCheck.mockRejectedValueOnce(Error("private path"));
  await click(button("Check / Allow: Desktop"));
  expect(document.querySelector('.toast [role="alert"]')?.textContent).toContain("Could not check this folder");
  expect(panel().textContent).not.toContain("private path");

  calls.folderPermissionsAuthorizeAll.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  await click(button("Authorize all"));
  expect(button("Authorizing…").disabled).toBe(true);
  expect(button("Check / Allow: Desktop").disabled).toBe(true);
  await click(button("Check / Allow: Desktop"));
  expect(calls.folderPermissionCheck).toHaveBeenCalledTimes(1);
  await act(async () => finish(response(initial.map(entry => ({...entry, status: "granted"})))));
  expect(rows().every(row => row.textContent?.includes("Granted"))).toBe(true);
});

it("retries a failed list and handles System Settings errors without leaking details", async () => {
  const calls = mock();
  calls.folderPermissionsList.mockRejectedValueOnce(Error("private path"));
  await render();
  expect(panel().querySelector('[role="alert"]')?.textContent).toContain("无法读取目录清单");
  expect(panel().textContent).not.toContain("private path");
  await click(button("重试"));
  expect(calls.folderPermissionsList).toHaveBeenCalledTimes(2);
  expect(rows()).toHaveLength(4);
  calls.openSystemPrivacySettings.mockRejectedValueOnce(Error("private path"));
  await click(button("打开完全磁盘访问权限"));
  expect(document.querySelector('.toast [role="alert"]')?.textContent).toContain("无法打开系统设置");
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
it("standalone Preview can exercise the panel without a real system bridge", async () => {
  await render("zh", true);
  expect(rows().every(row => row.textContent?.includes("未检测"))).toBe(true);
  await click(button("一键预授权"));
  expect(rows()[0].textContent).toContain("已授权");
  expect(rows()[3].textContent).toContain("未授权");
  await render("en", true);
  expect(rows()[3].textContent).toContain("Not granted");
});
