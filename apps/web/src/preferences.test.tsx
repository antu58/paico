// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { runInNewContext } from "node:vm";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useSystemFavicon } from "./app-icon";
import { useThemePreference } from "./preferences";

const html = readFileSync(resolve(import.meta.dirname, "../index.html"), "utf8");
const init = readFileSync(resolve(import.meta.dirname, "../public/theme-init.js"), "utf8");
const favicon = () => document.querySelector("link[data-app-favicon]")?.getAttribute("href");
const darkFavicon = () => document.querySelector("link[data-system-dark-favicon]");
const staticHead = (base: string) => new DOMParser().parseFromString(html.replaceAll("%BASE_URL%", base), "text/html").head.innerHTML;

let root: Root, host: HTMLDivElement;
let systemDark: boolean;
let listeners: Set<() => void>;

function Probe() {
  const [, , resolved] = useThemePreference();
  useSystemFavicon();
  return <span>{resolved}</span>;
}
const mount = () => act(async () => root.render(<Probe />));
const systemAppearance = (dark: boolean) => act(async () => {
  systemDark = dark;
  listeners.forEach(listener => listener());
});

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  systemDark = false;
  listeners = new Set();
  vi.stubGlobal("matchMedia", vi.fn((query: string) => ({
    get matches() { return query.includes("prefers-color-scheme: dark") ? systemDark : !systemDark; },
    addEventListener: (_: string, listener: () => void) => listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
  })));
  const storage = new Map<string, string>();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
  });
  document.head.innerHTML = staticHead("/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.head.innerHTML = "";
  delete document.documentElement.dataset.theme;
  vi.unstubAllGlobals();
});

it("preserves the static default and dark system media link, including under a path prefix", () => {
  document.head.innerHTML = staticHead("/skiff/");
  expect(favicon()).toBe("/skiff/icon-light.svg");
  expect(darkFavicon()?.getAttribute("media")).toBe("(prefers-color-scheme: dark)");
  expect(darkFavicon()?.getAttribute("href")).toBe("/skiff/icon-dark.svg");
  expect(document.querySelectorAll('link[rel="icon"]')).toHaveLength(2);
  expect(document.querySelector('link[rel="apple-touch-icon"]:not([media])')?.getAttribute("href")).toBe("/skiff/apple-touch-icon.png");

  localStorage.setItem("skiff.theme", "dark");
  localStorage.setItem("skiff.appIconVariant.v2", "light");
  runInNewContext(init, { document, localStorage, matchMedia: window.matchMedia });
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(document.querySelector('meta[name="theme-color"]')?.getAttribute("content")).toBe("#08090a");
  expect(favicon()).toBe("/skiff/icon-light.svg");
});

it("updates the system theme and favicon when the OS changes and cleans up the listeners", async () => {
  await mount();
  expect(host.textContent).toBe("light");
  expect(favicon()).toBe("/icon-light.svg");
  expect(darkFavicon()).toBeNull();
  await systemAppearance(true);
  expect(host.textContent).toBe("dark");
  expect(favicon()).toBe("/icon-dark.svg");
  await systemAppearance(false);
  expect(host.textContent).toBe("light");
  expect(favicon()).toBe("/icon-light.svg");
  await act(async () => root.render(null));
  expect(listeners.size).toBe(0);
});

it.each(["light", "dark"] as const)("ignores legacy icon keys and leaves the explicit %s app theme independent of the favicon", async theme => {
  localStorage.setItem("skiff.theme", theme);
  localStorage.setItem("skiff.appIconVariant.v2", "dark");
  localStorage.setItem("skiff.appIconVariant", "light");
  await mount();
  expect(host.textContent).toBe(theme);
  expect(favicon()).toBe("/icon-light.svg");
  await systemAppearance(true);
  expect(host.textContent).toBe(theme);
  expect(favicon()).toBe("/icon-dark.svg");
  expect(localStorage.getItem("skiff.appIconVariant.v2")).toBe("dark");
  expect(localStorage.getItem("skiff.appIconVariant")).toBe("light");
});

it("falls back to a light favicon if matchMedia is unavailable", async () => {
  vi.stubGlobal("matchMedia", undefined);
  await mount();
  expect(favicon()).toBe("/icon-light.svg");
});
