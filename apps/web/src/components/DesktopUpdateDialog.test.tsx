// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import { DesktopUpdateDialog, useDesktopUpdates } from "./DesktopUpdateDialog";
import type { DesktopBridge, DesktopUpdateCheck, UpdateProgress } from "../desktop";
import type { Lang } from "../preferences";

const installer = {
  id: "a".repeat(32), filename: "PaiCo-arm64.dmg", kind: "dmg", arch: "arm64",
  size_bytes: 10485760, sha256: "b".repeat(64), sha512: "c".repeat(88),
  download_url: "/release/v1/public/apps/skiff/artifacts/" + "a".repeat(32) + "/download",
};
const current: DesktopUpdateCheck = { current_version: "1.0.0", has_update: false, force_update: false, latest: null, artifact: null };
const available: DesktopUpdateCheck = {
  ...current, has_update: true, artifact: installer,
  latest: { release_id: "d".repeat(32), version: "1.1.0", build_number: 2, channel: "stable", platform: "macos",
    arch: "arm64", release_notes: "### Improvements\n- Faster startup", published_at: "2026-12-10T00:00:00Z", artifacts: [installer] },
};
let host: HTMLDivElement, root: Root;
let tray: (() => void) | undefined, progress: ((value: UpdateProgress) => void) | undefined;
const fixture = () => ({
  isDesktop: true as const, appVersion: "1.0.0", checkForUpdates: vi.fn(async () => current),
  downloadUpdate: vi.fn(async (_artifact: typeof installer) => ({ filePath: "/tmp/verified/PaiCo-arm64.dmg" })),
  cancelUpdateDownload: vi.fn(async () => {}),
  openDownloadedUpdate: vi.fn(async (_path: string) => {}),
  openExternalReleaseUrl: vi.fn(async (_url: string) => {}),
  onUpdateCheckRequested: (listener: () => void) => { tray = listener; return () => { tray = undefined; }; },
  onUpdateProgress: (listener: (value: UpdateProgress) => void) => { progress = listener; return () => { progress = undefined; }; },
});
function Example({ bridge, lang = "en" }: { bridge?: DesktopBridge; lang?: Lang }) {
  const updates = useDesktopUpdates(bridge);
  return <>{updates.enabled && <button onClick={() => void updates.check()}>manual</button>}<DesktopUpdateDialog updates={updates} lang={lang}/></>;
}
const mount = (bridge?: ReturnType<typeof fixture>, lang: Lang = "en") => act(async () => root.render(<Example bridge={bridge as unknown as DesktopBridge} lang={lang}/>));
const dialog = () => document.querySelector<HTMLDialogElement>(".desktop-update-modal");
const button = (name: string) => [...document.querySelectorAll<HTMLButtonElement>("button")].find(b => b.textContent === name)!;
const click = (name: string) => act(async () => button(name).click());
beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.useFakeTimers();
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount()); host.remove(); vi.useRealTimers(); vi.unstubAllGlobals();
  expect(tray).toBeUndefined(); expect(progress).toBeUndefined();
});

it("browser is inert; desktop startup checks once, silently when current, and manual reports the version", async () => {
  await mount();
  expect(button("manual")).toBeUndefined();
  const bridge = fixture();
  await mount(bridge, "zh");
  await act(async () => vi.advanceTimersByTimeAsync(3500));
  expect(bridge.checkForUpdates).toHaveBeenCalledOnce();
  expect(dialog()).toBeNull();
  await click("manual");
  expect(dialog()?.textContent).toContain("已是最新版本 v1.0.0");
  await click("完成"); expect(dialog()).toBeNull();
  await act(async () => vi.advanceTimersByTimeAsync(15000));
  expect(bridge.checkForUpdates).toHaveBeenCalledTimes(2);
});

it("manual/tray share one in-flight check, even during the startup check", async () => {
  const bridge = fixture();
  let resolve!: (value: DesktopUpdateCheck) => void;
  bridge.checkForUpdates.mockImplementation(() => new Promise(done => { resolve = done; }));
  await mount(bridge);
  await act(async () => vi.advanceTimersByTimeAsync(3500));
  expect(dialog()).toBeNull();
  await act(async () => tray!());
  expect(dialog()?.textContent).toContain("Checking for updates");
  expect(bridge.checkForUpdates).toHaveBeenCalledOnce();
  await act(async () => resolve(available));
  expect(dialog()?.textContent).toContain("New version v1.1.0");
  expect(dialog()?.textContent).toContain("Faster startup");
  expect(dialog()?.textContent).toContain("10.0 MB");
  expect(dialog()?.textContent).toContain("PaiCo-arm64.dmg");
});

it("force update cannot be dismissed or skipped, but allows cancel and retry", async () => {
  const bridge = fixture();
  bridge.checkForUpdates.mockResolvedValue({ ...available, force_update: true });
  await mount(bridge);
  await act(async () => vi.advanceTimersByTimeAsync(3500));
  expect(dialog()?.textContent).toContain("Update required to continue");
  expect(dialog()?.querySelector<HTMLButtonElement>("[aria-label=Close]")?.disabled).toBe(true);
  act(() => dialog()!.dispatchEvent(new Event("cancel", { cancelable: true })));
  expect(dialog()?.open).toBe(true);
  let reject!: (error: Error) => void;
  bridge.downloadUpdate.mockImplementation(() => new Promise((_, fail) => { reject = fail; }));
  await click("Download installer");
  await click("Cancel download");
  expect(bridge.cancelUpdateDownload).toHaveBeenCalledOnce();
  await act(async () => reject(Error("UPDATE_CANCELLED")));
  expect(dialog()?.open).toBe(true);
  expect(button("Download installer")).toBeTruthy();
});

it("stream progress, verification failure, retry and one-click open", async () => {
  const bridge = fixture();
  bridge.checkForUpdates.mockResolvedValue(available);
  let reject!: (error: Error) => void;
  bridge.downloadUpdate.mockImplementationOnce(() => new Promise((_, fail) => { reject = fail; }));
  await mount(bridge); await click("manual"); await click("Download installer");
  expect(bridge.downloadUpdate).toHaveBeenCalledWith(installer);
  act(() => progress!({ received: 5242880, total: 10485760, percent: 50, verifying: false }));
  expect(dialog()?.querySelector("progress")?.value).toBe(50);
  expect(dialog()?.textContent).toContain("5.0 MB / 10.0 MB");
  act(() => progress!({ received: 10485760, total: 10485760, percent: 100, verifying: true }));
  expect(dialog()?.textContent).toContain("Verifying");
  await act(async () => reject(Error("Error invoking remote method: UPDATE_INTEGRITY")));
  expect(dialog()?.querySelector("[role=alert]")?.textContent).toContain("Installer verification failed");
  expect(button("Open installer")).toBeUndefined();
  await click("Download again");
  expect(dialog()?.textContent).toContain("SHA-256 verified");
  await click("Open installer");
  expect(bridge.openDownloadedUpdate).toHaveBeenCalledWith("/tmp/verified/PaiCo-arm64.dmg");
});

it("manual failure offers retry, and external-only releases offer an HTTPS download page", async () => {
  const bridge = fixture();
  bridge.checkForUpdates.mockRejectedValueOnce(Error("UPDATE_UNAVAILABLE"));
  bridge.checkForUpdates.mockResolvedValue({ ...available, artifact: null,
    latest: { ...available.latest!, artifacts: [], external_url: "https://example.test/download" } });
  await mount(bridge); await click("manual");
  expect(dialog()?.textContent).toContain("Release information is unavailable");
  await click("Retry");
  await click("Open download page");
  expect(bridge.openExternalReleaseUrl).toHaveBeenCalledWith("https://example.test/download");
});
