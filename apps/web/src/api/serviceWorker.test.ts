import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import manifest from "../../../../packages/flat-avatars/manifest.json";
import { describe, expect, it, vi } from "vitest";

describe("PWA scope and public pages", () => {
  it("precaches only the smaller PNGs from the catalogue relative to the /skiff/ scope", async () => {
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
    expect(open.mock.calls).toEqual([["skiff-shell-v25"], ["skiff-shell-v25"]]);
    expect(fetch.mock.calls[0]).toEqual([new URL("flat-avatars/manifest.json",scope), {cache:"reload"}]);
    const paths = addAll.mock.calls.flatMap(([paths]) => paths);
    expect(paths).toContain("./jelly-avatar/editor.html");
    expect(paths).toContain("./jelly-avatar/first-pai.png");
    const images = paths.filter(path=>path.includes("flat-avatars/") && !path.endsWith(".json"));
    expect(images).toHaveLength(32);
    for (const [path, {sha256}] of Object.entries(manifest.files)) {
      expect(images.includes("./flat-avatars/" + path + "?v=" + sha256)).toBe(path.startsWith("png-256/"));
    }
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
      caches: {keys: async () => ["skiff-shell-v24", "skiff-shell-v25", "unrelated-cache"], delete: remove},
      self: {clients: {claim}, addEventListener: (name: string, handler: (event: unknown) => void) => {handlers[name] = handler;}},
    });
    const waitUntil = vi.fn();
    handlers.activate({waitUntil});
    await waitUntil.mock.calls[0][0];
    expect(remove.mock.calls).toEqual([["skiff-shell-v24"]]);
    expect(claim).toHaveBeenCalledOnce();
  });
  it.each(["/", "/skiff/", "/teams/pai/"])("only caches the public shell at %s", async base => {
    const origin = "https://skiff.example.test:8443";
    const handlers: Record<string, (event: unknown) => void> = {};
    const source = readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8");
    const fetch = vi.fn(async () => new Response("test"));
    const put = vi.fn();
    const match = vi.fn(async () => new Response("preview"));
    runInNewContext(source, {
      URL, Response, fetch, caches: {open: async () => ({put,match})},
      self: {
        location: {origin}, registration: {scope: origin + base},
        addEventListener: (name: string, handler: (event: unknown) => void) => { handlers[name] = handler; },
      },
    });
    const request = (path: string, destination = "document", headers = new Headers()) => {
      const respondWith = vi.fn();
      handlers.fetch({
        request: {method:"GET", url:origin + path, destination, mode: "navigate", headers},
        respondWith,
      });
      return respondWith;
    };
    for (const path of [base+"operations", base+"operations/", base+"callback", "/login/", "/account/", "/oauth2/authorize", "/identity-api/api/me", "/api/v1/workspace", "/file/a", "/ws/", "/push/", "/v1/", "/__gateway/", "/skiff/operations", "/skiff/operations/", "/skiff/operations/?code=abc", "/skiff/callback"]) {
      expect(request(path)).not.toHaveBeenCalled();
    }
    expect(request("/skiff/operations/assets/missing.js", "script")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/config.js", "script")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/favicon.svg", "image")).not.toHaveBeenCalled();
    expect(request("/skiff/operations/favicon.ico", "image")).not.toHaveBeenCalled();
    expect(request(base+"jelly-avatar/other.png", "image")).not.toHaveBeenCalled();
    for (const headers of [new Headers({Authorization:"Bearer fixture"}), new Headers({Range:"bytes=0-3"})]) {
      expect(request(base+"jelly-avatar/first-pai.png", "image", headers)).not.toHaveBeenCalled();
      expect(request(base+"api/v1/message-resources/c/files/f?preview=1", "", headers)).not.toHaveBeenCalled();
    }
    const preview = request(base+"jelly-avatar/first-pai.png", "image");
    expect(await (await preview.mock.calls[0][0]).text()).toBe("preview");
    expect(fetch).not.toHaveBeenCalled();
    expect(put).not.toHaveBeenCalled();
    const shell = request(base);
    expect(shell).toHaveBeenCalledOnce();
    await shell.mock.calls[0][0];
    expect(fetch).toHaveBeenCalledOnce();
  });
});
