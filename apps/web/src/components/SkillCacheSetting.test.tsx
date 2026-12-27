// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { DesktopBridge, SkillCacheResult, SkillCacheStats } from "../desktop";
import { ToastProvider } from "./Toast";
import { SkillCacheSetting } from "./SkillCacheSetting";

const bridge = vi.hoisted(() => ({ desktop: undefined as DesktopBridge | undefined }));
vi.mock("../desktop", () => ({ get desktop() { return bridge.desktop; } }));
const empty: SkillCacheStats = { bytes: 0, versions: 0, protectedVersions: 0, skippedVersions: 0, skippedNodes: 0 };
const initial: SkillCacheStats = { ...empty, bytes: 24 * 1024, versions: 2, protectedVersions: 1 };
let host: HTMLDivElement, root: Root;
const render = (lang: "zh" | "en" = "zh") => act(async () => {
  root.render(<ToastProvider lang={lang}><SkillCacheSetting lang={lang}/></ToastProvider>);
});
const panel = () => document.querySelector<HTMLElement>(".skill-cache-setting")!;
const button = () => panel().querySelector<HTMLButtonElement>("button")!;
const click = (element: HTMLElement) => act(async () => element.click());
const more=()=>document.querySelector<HTMLButtonElement>(".storage-more")!;
const confirm=async()=>{await click(button());await click(document.querySelector<HTMLButtonElement>("dialog .primary")!);};
function mock(stats: () => Promise<SkillCacheStats>, clear: () => Promise<SkillCacheResult>) {
  bridge.desktop = { isDesktop: true, skillCacheStats: stats, clearSkillCache: clear } as DesktopBridge;
}
beforeEach(() => {
  vi.stubGlobal("ResizeObserver",class{observe(){}disconnect(){}});
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host=document.createElement("div"); document.body.append(host); root=createRoot(host);
  bridge.desktop=undefined;
});
afterEach(() => { act(()=>root.unmount());host.remove();vi.unstubAllGlobals(); });

it("shows local usage, handles clearing, preserves active versions and translates the feedback", async () => {
  let finish!: (value: SkillCacheResult) => void;
  const clear=vi.fn(()=>new Promise<SkillCacheResult>(resolve=>{finish=resolve;}));
  const stats=vi.fn(async()=>initial);
  mock(stats,clear);
  await render();
  expect(stats).not.toHaveBeenCalled();
  expect(panel()).toBeNull();
  await click(more());
  await click(button());
  await click(document.querySelector<HTMLButtonElement>("dialog .secondary")!);
  expect(clear).not.toHaveBeenCalled();
  await click(more());
  expect(panel().textContent).toContain("技能缓存 · 24 KB");expect(button().textContent).toBe("清理缓存");
  await confirm();expect(more().disabled).toBe(true);
  await act(async()=>finish({...empty,bytes:12*1024,versions:1,protectedVersions:1,releasedBytes:12*1024,clearedVersions:1}));
  expect(clear).toHaveBeenCalledTimes(1);
  expect(panel()).toBeNull();
  expect(document.querySelector('.toast [role="status"]')?.textContent).toContain("已清理 12 KB 技能缓存");
  expect(document.querySelector('.toast small')?.textContent).toContain("已保留 1 项正在使用的缓存");
  await render("en");
  expect(more().getAttribute("aria-label")).toContain("Storage");
});

it("disables an empty cache and does not expose device-only cache on ordinary Web", async () => {
  const clear=vi.fn(async()=>({...empty,releasedBytes:0,clearedVersions:0}));
  mock(async()=>empty,clear);await render("en");await click(more());
  expect(panel().textContent).toContain("Skill cache · 0 B");
  expect(button().disabled).toBe(true);await click(button());expect(clear).not.toHaveBeenCalled();
  bridge.desktop=undefined;await render("en");expect(panel()).toBeNull();
});

it("retries failed reads and clear failures without exposing raw errors", async () => {
  const stats=vi.fn().mockRejectedValueOnce(Error("private/path")).mockResolvedValue(initial);
  const clear=vi.fn().mockRejectedValueOnce(Error("private/path")).mockResolvedValue({...empty,releasedBytes:initial.bytes,clearedVersions:2});
  mock(stats,clear);await render();await click(more());expect(panel().querySelector('[role="alert"]')?.textContent).toContain("无法读取技能缓存");
  expect(panel().textContent).not.toContain("private/path");await click(button());expect(stats).toHaveBeenCalledTimes(2);
  await confirm();expect(document.querySelector('.toast [role="alert"]')?.textContent).toContain("缓存清理失败");
  await click(more());await confirm();expect(document.querySelector(".toast [role=status]")?.textContent).toContain("已清理 24 KB 技能缓存");expect(clear).toHaveBeenCalledTimes(2);
});

it("reports uncertain state separately from active tasks and keeps it retryable", async () => {
  const retained = {...empty,bytes:1024,versions:1,skippedVersions:1,skippedNodes:1};
  mock(async()=>retained,async()=>({...retained,releasedBytes:0,clearedVersions:0}));
  await render();await click(more());await confirm();expect(document.querySelector(".toast [role=status]")?.textContent).toContain("部分缓存无法安全清理，已保留");
  await click(more());expect(panel().textContent).not.toContain("正在使用");expect(button().disabled).toBe(false);
});

it("never reads stats with an incomplete bridge", async()=>{
  const stats=vi.fn();
  bridge.desktop={isDesktop:true,skillCacheStats:stats} as unknown as DesktopBridge;
  await render();
  expect(more()).toBeNull();
  expect(stats).not.toHaveBeenCalled();
});
