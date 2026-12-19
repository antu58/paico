// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import {
  clearUserAvatarCache,
  loadUserAvatar,
  peekUserAvatarUrl,
  prepareUserAvatarUpload,
  readBlobBytes,
  reconcileUserAvatarCache,
  UserAvatarError,
  userAvatarErrorMessage,
} from "./userAvatar";
import { createPreviewApi } from "./preview";
import { createRemoteApi } from "./remote";
import { clearAuth } from "./auth";

function makePngBytes(tag: number): Uint8Array {
  // Minimal PNG header + distinct deterministic payload bytes
  return new Uint8Array([
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
    0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
    tag & 0xff, (tag >> 8) & 0xff, 0x01, 0x02, 0x03, 0x04,
  ]);
}

function createMemoryCacheStorage() {
  const buckets = new Map<string, Map<string, Response>>();
  const storage: CacheStorage = {
    async open(name: string) {
      let store = buckets.get(name);
      if (!store) {
        store = new Map();
        buckets.set(name, store);
      }
      return {
        async match(req: RequestInfo | URL) {
          const url = typeof req === "string" ? req : req instanceof URL ? req.href : req.url;
          const hit = store!.get(url);
          return hit ? hit.clone() : undefined;
        },
        async put(req: RequestInfo | URL, res: Response) {
          const url = typeof req === "string" ? req : req instanceof URL ? req.href : req.url;
          store!.set(url, res.clone());
        },
        async delete(req: RequestInfo | URL) {
          const url = typeof req === "string" ? req : req instanceof URL ? req.href : req.url;
          return store!.delete(url);
        },
        async keys() {
          return [...store!.keys()].map(url => new Request(url));
        },
      } as unknown as Cache;
    },
    async delete(name: string) {
      return buckets.delete(name);
    },
    async has(name: string) {
      return buckets.has(name);
    },
    async keys() {
      return [...buckets.keys()];
    },
    async match() {
      return undefined;
    },
  };
  return { storage, buckets };
}

describe("userAvatar private cache & preparation", () => {
  let createdUrls: string[] = [];
  let revokedUrls: string[] = [];
  let urlSeq = 0;
  const origCreateObjectURL = URL.createObjectURL;
  const origRevokeObjectURL = URL.revokeObjectURL;

  beforeEach(async () => {
    createdUrls = [];
    revokedUrls = [];
    urlSeq = 0;
    URL.createObjectURL = vi.fn(() => {
      const url = `blob:user-avatar-${++urlSeq}`;
      createdUrls.push(url);
      return url;
    });
    URL.revokeObjectURL = vi.fn((url: string) => {
      revokedUrls.push(url);
    });
    await clearUserAvatarCache();
  });

  afterEach(async () => {
    await clearUserAvatarCache();
    URL.createObjectURL = origCreateObjectURL;
    URL.revokeObjectURL = origRevokeObjectURL;
    delete (globalThis as { caches?: CacheStorage }).caches;
    delete (globalThis as { createImageBitmap?: unknown }).createImageBitmap;
    delete window.skiffDesktop;
    clearAuth();
    vi.restoreAllMocks();
  });

  it("caches by (userId, sha256), hits Cache Storage across reloads, and revokes old fingerprints", async () => {
    const { storage, buckets } = createMemoryCacheStorage();
    Object.defineProperty(globalThis, "caches", { value: storage, configurable: true, writable: true });

    const png1 = makePngBytes(1);
    const sha1 = bytesToHex(sha256(png1));
    const png2 = makePngBytes(2);
    const sha2 = bytesToHex(sha256(png2));

    const fetcher = vi.fn(async (_uid: string, sha: string) =>
      new Blob([sha === sha1 ? png1 : png2], { type: "image/png" }),
    );

    const url1 = await loadUserAvatar("user_a", sha1, fetcher);
    expect(url1).toBe("blob:user-avatar-1");
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(peekUserAvatarUrl("user_a", sha1)).toBe(url1);
    expect(peekUserAvatarUrl("user_b", sha1)).toBeNull();

    // L1 memory hit does not refetch
    const url1Again = await loadUserAvatar("user_a", sha1, fetcher);
    expect(url1Again).toBe(url1);
    expect(fetcher).toHaveBeenCalledTimes(1);

    // Replace with sha2: revokes old ObjectURL and evicts old Cache Storage key
    const url2 = await loadUserAvatar("user_a", sha2, fetcher);
    expect(url2).toBe("blob:user-avatar-2");
    expect(revokedUrls).toContain(url1);
    const cachedKeys = [...(buckets.get("skiff.user-avatars.v1")?.keys() || [])];
    expect(cachedKeys).toHaveLength(1);
    expect(cachedKeys[0]).toContain(sha2);

    // Reconcile to null (avatar cleared) revokes current ObjectURL and clears user cache
    await reconcileUserAvatarCache("user_a", null);
    expect(revokedUrls).toContain(url2);
    expect(peekUserAvatarUrl("user_a", sha2)).toBeNull();
    expect(buckets.get("skiff.user-avatars.v1")?.size ?? 0).toBe(0);
  });

  it("reuses persisted Cache Storage entry without network fetch when memory is empty", async () => {
    const { storage } = createMemoryCacheStorage();
    Object.defineProperty(globalThis, "caches", { value: storage, configurable: true, writable: true });
    const png = makePngBytes(9);
    const sha = bytesToHex(sha256(png));
    const origin = location.origin && location.origin !== "null" ? location.origin : "https://skiff.local";
    const cache = await storage.open("skiff.user-avatars.v1");
    await cache.put(
      new Request(`${origin}/__skiff_user_avatar__/user_persist/${sha}`),
      new Response(png as BodyInit, { headers: { "Content-Type": "image/png" } }),
    );

    const fetcher = vi.fn(async () => new Blob([png], { type: "image/png" }));
    const url = await loadUserAvatar("user_persist", sha, fetcher);
    expect(url).toMatch(/^blob:user-avatar-/);
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("clears all private caches on logout and discards in-flight fetches from prior sessions", async () => {
    const { storage, buckets } = createMemoryCacheStorage();
    Object.defineProperty(globalThis, "caches", { value: storage, configurable: true, writable: true });
    const clearDesktop = vi.fn(async () => true);
    window.skiffDesktop = {
      isDesktop: true,
      hostname: "test",
      authorize: async () => {},
      serverSettings: async () => ({ baseUrl: "", clientId: "", proxyMode: "direct", proxyUrl: "" }),
      readAvatarCache: async () => null,
      writeAvatarCache: async () => true,
      readUserAvatarCache: async () => null,
      writeUserAvatarCache: async () => true,
      clearUserAvatarCache: clearDesktop,
      runnerStatus: async () => ({ running: false, configured: false }),
      configureRunner: async () => ({ running: false, configured: false }),
      startRunner: async () => ({ running: false, configured: false }),
      stopRunner: async () => ({ running: false, configured: false }),
    };

    const png1 = makePngBytes(11);
    const sha1 = bytesToHex(sha256(png1));
    let resolveFetch!: (blob: Blob) => void;
    let fetchStarted!: () => void;
    const started = new Promise<void>(resolve => { fetchStarted = resolve; });
    const pending = loadUserAvatar(
      "user_a",
      sha1,
      () => {
        fetchStarted();
        return new Promise<Blob>(resolve => { resolveFetch = resolve; });
      },
    );

    await started;
    await clearUserAvatarCache();
    expect(clearDesktop).toHaveBeenCalledTimes(1);
    expect(buckets.has("skiff.user-avatars.v1")).toBe(false);

    // Resolving an old in-flight fetch after logout must not repopulate cache
    resolveFetch(new Blob([png1], { type: "image/png" }));
    await expect(pending).rejects.toThrow();
    expect(peekUserAvatarUrl("user_a", sha1)).toBeNull();
  });

  it("validates format, magic bytes, size and center-crops via offscreen canvas", async () => {
    const badFile = new File(["hello"], "note.txt", { type: "text/plain" });
    await expect(prepareUserAvatarUpload(badFile)).rejects.toMatchObject({ code: "invalid_type" });
    expect(userAvatarErrorMessage(new UserAvatarError("invalid_type"), "zh")).toContain("PNG");
    expect(userAvatarErrorMessage(new UserAvatarError("invalid_type"), "en")).toContain("PNG");

    const corruptPng = new File(["not-a-real-png"], "fake.png", { type: "image/png" });
    await expect(prepareUserAvatarUpload(corruptPng)).rejects.toMatchObject({ code: "decode_failed" });

    // Mock 1200x800 image + offscreen canvas 2d to verify centered 800x800 crop scaled to 512x512
    const drawCalls: unknown[][] = [];
    const croppedPng = makePngBytes(77);
    const originalCreateElement = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation(((tag: string) => {
      if (tag === "canvas") {
        return {
          width: 0,
          height: 0,
          getContext: () => ({
            imageSmoothingEnabled: false,
            imageSmoothingQuality: "low",
            drawImage: (...args: unknown[]) => { drawCalls.push(args); },
          }),
          toBlob: (cb: (b: Blob | null) => void, type?: string) => {
            cb(new Blob([croppedPng], { type: type || "image/png" }));
          },
        } as unknown as HTMLCanvasElement;
      }
      return originalCreateElement(tag);
    }) as typeof document.createElement);
    Object.defineProperty(globalThis, "createImageBitmap", {
      value: vi.fn(async () => ({ width: 1200, height: 800, close: vi.fn() })),
      configurable: true,
      writable: true,
    });

    const sourceFile = new File([makePngBytes(5)], "photo.png", { type: "image/png" });
    const prepared = await prepareUserAvatarUpload(sourceFile);
    expect(prepared.contentType).toBe("image/png");
    expect(prepared.width).toBe(512);
    expect(prepared.height).toBe(512);
    // Centered square crop from 1200x800 -> sx=200, sy=0, sw=800, sh=800 -> dst 512x512
    expect(drawCalls).toHaveLength(1);
    expect(drawCalls[0].slice(1)).toEqual([200, 0, 800, 800, 0, 0, 512, 512]);
  });

  it("supports remote API profile/avatar endpoints with Bearer auth and clears cache on logout", async () => {
    const png = makePngBytes(33);
    const sha = bytesToHex(sha256(png));
    sessionStorage.setItem("skiff.auth.session", JSON.stringify({
      token: "tok-secret-1",
      expiresAt: Date.now() + 600_000,
      email: "a@example.com",
      name: "Alice",
    }));

    const requests: Array<{ url: string; method: string; auth: string | null }> = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const headers = new Headers(init?.headers);
      const method = init?.method || "GET";
      requests.push({ url, method, auth: headers.get("Authorization") });

      if (url.endsWith("/api/me")) {
        return new Response(JSON.stringify({ user_id: "usr_1", subject: "sub_1" }), { status: 200 });
      }
      if (url.endsWith("/api/v1/workspace?message_limit=48")) {
        return new Response(JSON.stringify({
          profile: { user_id: "usr_1", avatar_url: `/api/v1/users/usr_1/avatar/${sha}`, avatar_sha256: sha, avatar_updated_at: "2026-12-10T10:00:00Z" },
          bots: [], projects: [], groups: [], skills: [], nodes: [], items: [], workers: [], sessions: [], schedules: [],
          cursor: "cur-1",
        }), { status: 200 });
      }
      if (url.endsWith("/api/v1/bot-avatars")) {
        return new Response(JSON.stringify([]), { status: 200 });
      }
      if (url.includes("/api/v1/workspace/delta")) {
        return new Response(JSON.stringify({
          profile: { user_id: "usr_1", avatar_url: null, avatar_sha256: null, avatar_updated_at: null },
          cursor: "cur-2",
        }), { status: 200 });
      }
      if (url.endsWith("/api/v1/me/profile") && method === "PATCH") {
        const patch = JSON.parse(String(init?.body));
        expect(headers.get("Accept-Language")).toBeTruthy();
        expect(patch).toEqual({preferred_locale: null, preferred_timezone: "America/Los_Angeles"});
        return Response.json({ ...patch, user_id: "usr_1", default_locale: "en-US", default_timezone: "UTC",
          avatar_url: null, avatar_sha256: null, avatar_updated_at: null });
      }
      if (url.endsWith("/api/v1/me/avatar") && method === "PUT") {
        return new Response(JSON.stringify({
          user_id: "usr_1",
          avatar_url: `/api/v1/users/usr_1/avatar/${sha}`,
          avatar_sha256: sha,
          avatar_updated_at: "2026-12-10T11:00:00Z",
        }), { status: 200 });
      }
      if (url.endsWith("/api/v1/me/avatar") && method === "DELETE") {
        return new Response(JSON.stringify({
          user_id: "usr_1", avatar_url: null, avatar_sha256: null, avatar_updated_at: null,
        }), { status: 200 });
      }
      if (url.endsWith(`/api/v1/users/usr_1/avatar/${sha}`)) {
        return new Response(png as BodyInit, {
          status: 200,
          headers: { "Content-Type": "image/png" },
        });
      }
      if (url.endsWith("/api/logout")) {
        return new Response("{}", { status: 200 });
      }
      return new Response("not found", { status: 404 });
    });

    const api = createRemoteApi("https://api.example.test");
    const ws = await api.load();
    expect(ws.profile?.avatar_sha256).toBe(sha);

    const blob = await api.readUserAvatar!("usr_1", sha);
    expect(blob.size).toBe(png.byteLength);
    const avatarReq = requests.find(r => r.url.includes(`/api/v1/users/usr_1/avatar/${sha}`));
    expect(avatarReq?.auth).toBe("Bearer tok-secret-1");

    // Populate L1 cache then verify delta clearing profile sets null fields
    const cachedUrl = await loadUserAvatar("usr_1", sha, api.readUserAvatar!);
    expect(peekUserAvatarUrl("usr_1", sha)).toBe(cachedUrl);

    const patch = {preferred_locale: null, preferred_timezone: "America/Los_Angeles"};
    expect(await api.updateRegion!(patch)).toMatchObject({...patch, default_locale: "en-US", default_timezone: "UTC"});
    const synced = await api.sync!({ domains: ["profile"] });
    expect(synced.profile).toEqual({
      user_id: "usr_1",
      avatar_url: null,
      avatar_sha256: null,
      avatar_updated_at: null,
    });

    const uploaded = await api.uploadUserAvatar!(new Blob([png], { type: "image/png" }), "image/png");
    expect(uploaded.avatar_sha256).toBe(sha);

    const deleted = await api.deleteUserAvatar!();
    expect(deleted.avatar_sha256).toBeNull();
    expect(peekUserAvatarUrl("usr_1", sha)).toBeNull();
  });

  it("supports complete Preview mode upload, read, event broadcast, and reset", async () => {
    const mem = new Map<string, string>();
    const previewStore = {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => { mem.set(k, v); },
      removeItem: (k: string) => { mem.delete(k); },
    };
    const api = createPreviewApi(previewStore);
    const events: string[] = [];
    const controller = new AbortController();
    void api.subscribe!("user-owner", controller.signal, evt => {
      if (evt) events.push(`${evt.type}:${evt.payload.operation}`);
    });

    const initial = await api.load();
    expect(initial.profile?.user_id).toBe("user-owner");
    expect(initial.profile?.avatar_sha256).toBeNull();

    const png = makePngBytes(42);
    const expectedSha = bytesToHex(sha256(png));
    const uploaded = await api.uploadUserAvatar!(new Blob([png], { type: "image/png" }), "image/png");
    expect(uploaded.avatar_sha256).toBe(expectedSha);
    expect(uploaded.avatar_url).toBe(`/api/v1/users/user-owner/avatar/${expectedSha}`);

    const loadedBlob = await api.readUserAvatar!("user-owner", expectedSha);
    expect(await readBlobBytes(loadedBlob)).toEqual(png);

    const reset = await api.deleteUserAvatar!();
    expect(reset.avatar_sha256).toBeNull();
    await expect(api.readUserAvatar!("user-owner", expectedSha)).rejects.toThrow();
    expect(events).toEqual(["profile.updated:update", "profile.updated:delete"]);
    controller.abort();
  });
});
