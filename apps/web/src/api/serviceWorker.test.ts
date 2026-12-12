import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import manifest from "../../../../packages/flat-avatars/manifest.json";
import { describe, expect, it, vi } from "vitest";

describe("PWA scope and public pages", () => {
  it("precaches the SVGs and both PNG resolutions from the catalogue relative to the /skiff/ scope", async () => {
    const scope = "https://skiff.example.test/skiff/";
    const handlers: Record<string, (event: unknown) => void> = {};
    const addAll = vi.fn(async (_paths: string[]) => {});
    const open = vi.fn(async (_key: string) => ({addAll}));
    const skipWaiting = vi.fn();
    const fetch = vi.fn(async () => Response.json(manifest));
    runInNewContext(readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8"), {
      URL, Response, fetch, caches:{open},
      self:{registration:{scope},skipWaiting,addEventListener:(name:string,handler:(event:unknown)=>void)=>{handlers[name]=handler;}},
    });
    const waitUntil = vi.fn();
    handlers.install({waitUntil});
    await waitUntil.mock.calls[0][0];
    expect(open.mock.calls).toEqual([["skiff-shell-v15"], ["skiff-shell-v15"]]);
    expect(fetch.mock.calls[0]).toEqual([new URL("flat-avatars/manifest.json",scope)]);
    const paths = addAll.mock.calls.flatMap(([paths]) => paths);
    expect(paths.filter(path=>path.endsWith(".png")&&path.includes("flat-avatars"))).toHaveLength(50);
    expect(paths.filter(path=>path.endsWith(".svg")&&path.includes("flat-avatars"))).toHaveLength(25);
    expect(paths).toContain("./flat-avatars/svg/00-ella.svg");
    expect(paths).toContain("./flat-avatars/png-256/00-ella.png");
    expect(paths).toContain("./flat-avatars/png-512/00-ella.png");
    expect(paths.some(path=>path.includes("opaque-curated")||path.includes("soft-avatars"))).toBe(false);
    expect(paths).toEqual(expect.arrayContaining([
      "./favicon.svg", "./favicon.ico", "./favicon-16.png", "./favicon-32.png", "./favicon-48.png",
      "./apple-touch-icon.png", "./apple-touch-icon-dark.png", "./apple-touch-icon-light.png", "./icon.svg", "./icon-dark.svg", "./icon-light.svg",
      "./icon-192.png", "./icon-512.png", "./icon-dark-192.png", "./icon-dark-512.png", "./icon-light-192.png", "./icon-light-512.png", "./icon-maskable-192.png", "./icon-maskable-512.png",
      "./icon-maskable-192-dark.png", "./icon-maskable-512-dark.png", "./icon-maskable-192-light.png", "./icon-maskable-512-light.png",
    ]));
    expect(paths.every(path=>!path.startsWith("/"))).toBe(true);
    expect(skipWaiting).toHaveBeenCalledOnce();
  });
  it("replaces the previous avatar precache without deleting unrelated caches", async () => {
    const handlers: Record<string, (event: unknown) => void> = {};
    const remove = vi.fn(async (_key: string) => true);
    const claim = vi.fn();
    runInNewContext(readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8"), {
      caches: {keys: async () => ["skiff-shell-v6", "skiff-shell-v7", "skiff-shell-v8", "skiff-shell-v9", "skiff-shell-v10", "skiff-shell-v11", "skiff-shell-v12", "skiff-shell-v13", "skiff-shell-v14", "unrelated-cache"], delete: remove},
      self: {clients: {claim}, addEventListener: (name: string, handler: (event: unknown) => void) => {handlers[name] = handler;}},
    });
    const waitUntil = vi.fn();
    handlers.activate({waitUntil});
    await waitUntil.mock.calls[0][0];
    expect(remove.mock.calls).toEqual([["skiff-shell-v6"], ["skiff-shell-v7"], ["skiff-shell-v8"], ["skiff-shell-v9"], ["skiff-shell-v10"], ["skiff-shell-v11"], ["skiff-shell-v12"], ["skiff-shell-v13"], ["skiff-shell-v14"]]);
    expect(claim).toHaveBeenCalledOnce();
  });
  it("leaves identity operations, public download page and OAuth callbacks on the network, while caching the app shell", async () => {
    const origin = "https://skiff.example.test:8443";
    const handlers: Record<string, (event: unknown) => void> = {};
    const source = readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8");
    const fetch = vi.fn(async () => new Response("test"));
    const put = vi.fn();
    runInNewContext(source, {
      URL, Response, fetch, caches: {open: async () => ({put})},
      self: {
        location: {origin}, registration: {scope: origin + "/skiff/"},
        addEventListener: (name: string, handler: (event: unknown) => void) => { handlers[name] = handler; },
      },
    });
    const request = (path: string, destination = "document", referrer = "") => {
      const respondWith = vi.fn();
      handlers.fetch({
        request: {method:"GET", url:origin + path, destination, mode: "navigate", referrer},
        respondWith,
      });
      return respondWith;
    };
    for (const path of ["/skiff/operations", "/skiff/operations/", "/skiff/operations/?code=abc", "/skiff/callback", "/skiff/download", "/skiff/download/", "/skiff/download/index.html", "/release/v1/public/apps/skiff/check"]) {
      expect(request(path)).not.toHaveBeenCalled();
    }
    expect(request("/skiff/operations/assets/missing.js", "script")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/config.js", "script")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/favicon.svg", "image")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/favicon.ico", "image")).not.toHaveBeenCalled();
    expect(request("/skiff/assets/download.js", "script", origin + "/skiff/download")).not.toHaveBeenCalled();
    expect(request("/skiff/flat-avatars/svg/01-cloudlet.svg", "image", origin + "/skiff/download/")).not.toHaveBeenCalled();
    expect(fetch).not.toHaveBeenCalled();
    expect(put).not.toHaveBeenCalled();
    const shell = request("/skiff/");
    expect(shell).toHaveBeenCalledOnce();
    await shell.mock.calls[0][0];
    expect(fetch).toHaveBeenCalledOnce();
  });
});
