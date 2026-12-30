// @vitest-environment jsdom
import { act } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

vi.mock("./App", () => ({ default: () => <main>Workspace</main> }));
const initialize = vi.fn(async () => {});
vi.mock("./api/auth", () => ({ getAuth: () => null, initializeDesktopAuth: initialize }));

const reload = vi.fn();
const missing = new TypeError("Failed to fetch dynamically imported module: /assets/AccountCenter-old.js");

async function openTab(pathname = "/") {
  vi.resetModules();
  const events = new EventTarget();
  vi.spyOn(window, "addEventListener").mockImplementation(events.addEventListener.bind(events));
  vi.stubGlobal("location", { pathname, href: location.origin + pathname, origin: location.origin, hash: "", reload });
  document.body.innerHTML = '<div id="root"></div>';
  await act(async () => {
    await import("./main");
    await vi.dynamicImportSettled();
  });
  return (type: string, error: unknown) => {
    const event = Object.assign(new Event(type, { cancelable: true }), { payload: error, reason: error, error });
    act(() => { events.dispatchEvent(event); });
    return event;
  };
}

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  localStorage.setItem("skiff.language", "zh");
  sessionStorage.clear();
  reload.mockClear();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  sessionStorage.clear();
});

it("refreshes a stale Vite import once, then offers a manual retry in the reloaded tab", async () => {
  const notify = await openTab();
  notify("vite:preloadError", missing);
  notify("error", missing);
  expect(reload).toHaveBeenCalledOnce();
  const again = await openTab();
  again("vite:preloadError", new Error("Unable to preload CSS for /assets/App-old.css"));
  expect(reload).toHaveBeenCalledOnce();
  expect(document.querySelector('[role="alert"]')?.textContent).toContain("加载");
  expect(document.body.textContent).not.toContain("assets");
  const retry = document.querySelector("button")!;
  expect(retry.textContent).toContain("刷新");
  retry.click();
  expect(reload).toHaveBeenCalledTimes(2);
});

it.each([
  ["unhandledrejection", new TypeError("Importing a module script failed.")],
  ["error", new TypeError("error loading dynamically imported module: /assets/invites-old.js")],
  ["error", new TypeError("Failed to load module script: server responded with a status of 404")],
  ["error", Object.assign(new Error("Loading chunk 12 failed."), { name: "ChunkLoadError" })],
])("recovers a lazy import reported via %s without Vite", async (type, error) => {
  const notify = await openTab();
  notify(type, error);
  expect(reload).toHaveBeenCalledOnce();
});

it("scopes the 15 second limit to the tab path and lets it expire", async () => {
  const now = vi.spyOn(Date, "now").mockReturnValue(100000);
  (await openTab())("error", missing);
  (await openTab("/skiff/"))("error", missing);
  now.mockReturnValue(114999);
  const next = await openTab();
  next("click", null);
  next("error", missing);
  expect(reload).toHaveBeenCalledTimes(2);
  now.mockReturnValue(115000);
  const later = await openTab();
  later("keydown", null);
  later("error", missing);
  expect(reload).toHaveBeenCalledTimes(3);
});

it.each(["bootstrap", "login"])("does not loop when the next %s import takes over 15 seconds to fail", async stage => {
  const start = Math.floor(performance.timeOrigin);
  const now = vi.spyOn(Date, "now").mockReturnValue(start - 100);
  (await openTab())("vite:preloadError", missing);
  now.mockReturnValue(start + 16000);
  if (stage === "bootstrap") initialize.mockRejectedValueOnce(missing);
  const notify = await openTab();
  if (stage === "login") notify("vite:preloadError", missing);
  expect(reload).toHaveBeenCalledOnce();
  expect(document.querySelector("button")?.textContent).toContain("刷新");
});

it("keeps the retry button available offline even with a cold browser cache", async () => {
  const notify = await openTab();
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  notify("vite:preloadError", missing);
  expect(reload).not.toHaveBeenCalled();
  expect(document.querySelector("button")?.textContent).toContain("刷新");
});

it("does not reload when the guard cannot be saved", async () => {
  const notify = await openTab();
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("full"); });
  notify("vite:preloadError", missing);
  expect(reload).not.toHaveBeenCalled();
  expect(document.querySelector("button")?.textContent).toContain("刷新");
});

it("leaves business exceptions and ordinary network failures untouched", async () => {
  const notify = await openTab();
  for (const [type, error] of [
    ["error", new Error("Account request returned 404")],
    ["unhandledrejection", new TypeError("Failed to fetch")],
    ["vite:preloadError", new Error("Module initialization failed")],
  ] as const) expect(notify(type, error).defaultPrevented).toBe(false);
  expect(document.body.textContent).toBe("Workspace");
  expect(reload).not.toHaveBeenCalled();
});
