import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import manifest from "../../../../packages/flat-avatars/manifest.json";
import { describe, expect, it, vi } from "vitest";

describe("PWA scope and public pages", () => {
  it("precaches both PNG resolutions from the catalogue relative to the /skiff/ scope", async () => {
    const scope = "https://skiff.example.test/skiff/";
    const handlers: Record<string, (event: unknown) => void> = {};
    const catalogue = new URL("flat-avatars/manifest.json",scope).href;
    const cache = new Map<string,Response>();
    const requests: string[] = [];
    const fetch = vi.fn(async (input: URL | string) => {
      const url = new URL(input,scope).href;
      requests.push(url);
      return url===catalogue ? Response.json(manifest) : new Response();
    });
    const old = new Map<string,Response>();
    const open = async (name: string) => {
      const bucket = name==="skiff-shell-v24" ? old : cache;
      return {
        addAll: async (paths: string[]) => {
          const responses = await Promise.all(paths.map(fetch));
          if (responses.some(response=>!response.ok)) throw new TypeError("Cache.addAll failed");
          paths.forEach((path,i)=>bucket.set(new URL(path,scope).href,responses[i]));
        },
        match: async (input: URL) => bucket.get(input.href)?.clone(),
      };
    };
    const skipWaiting = vi.fn();
    runInNewContext(readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8"), {
      URL, Response, fetch, caches:{open},
      self:{registration:{scope},skipWaiting,addEventListener:(name:string,handler:(event:unknown)=>void)=>{handlers[name]=handler;}},
    });
    const waitUntil = vi.fn();
    handlers.install({waitUntil});
    await waitUntil.mock.calls[0][0];
    expect(old.size).toBe(0);
    expect(requests.filter(url=>url===catalogue)).toHaveLength(1);
    expect([...cache.keys()].every(url=>url.startsWith(scope))).toBe(true);
    const paths = [...cache.keys()].map(url=>"./"+url.slice(scope.length));
    expect(paths).toContain("./jelly-avatar/editor.html");
    expect(paths).toContain("./jelly-avatar/first-pai.png");
    expect(paths.filter(path=>path.endsWith(".png")&&path.includes("flat-avatars"))).toHaveLength(64);
    expect(paths.filter(path=>path.endsWith(".svg")&&path.includes("flat-avatars"))).toHaveLength(0);
    expect(paths).toContain("./flat-avatars/png-512/02-design.png");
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

    const editor = new URL("jelly-avatar/editor.html",scope).href;
    old.set(editor,new Response("previous"));
    for (const unavailable of [catalogue, new URL("flat-avatars/png-256/00-ella.png",scope).href]) {
      cache.clear();
      fetch.mockImplementation(async input=>{
        const url=new URL(input,scope).href;
        if(url===unavailable)return new Response(null,{status:503});
        return url===catalogue ? Response.json(manifest) : new Response("updated");
      });
      handlers.install({waitUntil});
      await expect(waitUntil.mock.calls.at(-1)![0]).rejects.toThrow("Cache.addAll failed");
      expect(await old.get(editor)!.clone().text()).toBe("previous");
      expect(skipWaiting).toHaveBeenCalledOnce();
    }
  });
  it("replaces the previous avatar precache without deleting unrelated caches", async () => {
    const handlers: Record<string, (event: unknown) => void> = {};
    const remove = vi.fn(async (_key: string) => true);
    const claim = vi.fn();
    runInNewContext(readFileSync(new URL("../../public/sw.js", import.meta.url), "utf8"), {
      caches: {keys: async () => ["skiff-shell-v6", "skiff-shell-v24", "skiff-shell-v25", "unrelated-cache"], delete:remove},
      self: {clients: {claim}, addEventListener: (name: string, handler: (event: unknown) => void) => {handlers[name] = handler;}},
    });
    const waitUntil = vi.fn();
    handlers.activate({waitUntil});
    await waitUntil.mock.calls[0][0];
    expect(remove.mock.calls).toEqual([["skiff-shell-v6"], ["skiff-shell-v24"]]);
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
