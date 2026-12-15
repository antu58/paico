import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";
import mapping from "../../../../packages/soft-avatars/legacy-mapping.json";
import { avatarBackground, avatarImage, canonicalAvatarId, isFlatAvatarFile, mascotAvatars, unusedAvatar } from "./avatars";
import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => vi.unstubAllGlobals());

it("uses the same palette for all flat avatars and aliases", () => {
  for (const id of ["mascot:ella", ...mascotAvatars]) expect(avatarBackground(id)).toBeDefined();
  expect(avatarBackground("mascot:ella")).toEqual({light: "#E6E8FC", dark: "#25273D"});
  expect(avatarBackground("mascot:H1")).toEqual(avatarBackground("mascot:cat"));
  expect(avatarBackground("unknown")).toBeUndefined();
});

describe("avatar filename cache", () => {
  it("deduplicates exchange/download and preserves cached bytes across module reload", async () => {
    const stored = new Map<string, Response>();
    const cache = {
      match: async (key: Request) => stored.get(key.url)?.clone(),
      put: async (key: Request, value: Response) => {
        stored.set(key.url, value.clone());
      },
    };
    vi.stubGlobal("caches", { open: async () => cache });
    vi.stubGlobal("location", { origin: "http://127.0.0.1:5189" });
    vi.stubGlobal("sessionStorage", {
      getItem: () =>
        JSON.stringify({ token: "fixture", expiresAt: Date.now() + 100000 }),
      removeItem: () => {},
    });
    let bytes = readFileSync(new URL("../../../../packages/soft-avatars/avatars-512/07-flutter.png", import.meta.url));
    let type = "image/png";
    let filename = "flutter-" + createHash("sha256").update(bytes).digest("hex") + ".png";
    expect(bytes.length).toBeGreaterThan(65536);
    const fetchMock = vi.fn(async (path: string) =>
      path.includes("/download")
        ? new Response(
            JSON.stringify({
              url: "/api/v1/bot-avatar-content/" + "a".repeat(64),
              filename,
            }),
            { headers: { "Content-Type": "application/json" } },
          )
        : new Response(new Blob([new Uint8Array(bytes)], { type }), {
            headers: { "Content-Type": type },
          }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const first = await import("./avatars");
    const results = await Promise.all([
      first.loadAvatar("file-1", filename),
      first.loadAvatar("file-1", filename),
    ]);
    expect(results[0]).toBe(results[1]);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    vi.resetModules();
    const reloaded = await import("./avatars");
    await reloaded.loadAvatar("file-1", filename);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    bytes = readFileSync(new URL("../../../../packages/soft-avatars/avatars/02-scallop.png", import.meta.url));
    filename = "scallop-" + createHash("sha256").update(bytes).digest("hex") + ".png";
    await reloaded.loadAvatar("file-2", filename);
    expect(fetchMock).toHaveBeenCalledTimes(4);
    expect(stored.size).toBe(2);
    await expect(reloaded.loadAvatar("file-3", "../" + filename)).rejects.toThrow("Invalid avatar reference");
    await expect(reloaded.loadAvatar("file-3", filename + "\n")).rejects.toThrow("Invalid avatar reference");
    filename = "cloudlet-" + "0".repeat(64) + ".png";
    await expect(reloaded.loadAvatar("file-3", filename)).rejects.toThrow("Invalid avatar content");
    bytes = Buffer.from("RIFF1234WEBPlegacy");
    type = "image/webp";
    filename = "A1-" + createHash("sha256").update(bytes).digest("hex") + ".webp";
    await expect(reloaded.loadAvatar("legacy-file", filename)).resolves.toMatch(/^blob:/);
    bytes = Buffer.alloc(262145);
    type = "image/png";
    filename = "cloudlet-" + createHash("sha256").update(bytes).digest("hex") + ".png";
    await expect(reloaded.loadAvatar("oversize-file", filename)).rejects.toThrow("Avatar too large");
    expect([...stored.keys()].every(key => !key.includes("bot-avatar-content"))).toBe(true);
  });
});

describe("local avatar catalogue", () => {
  it("resolves every historical id deterministically, and serves 24 unique PNG presets", () => {
    expect(mascotAvatars).toEqual(mapping.ids);
    for (const [old, canonical] of Object.entries(mapping.legacyToCanonical)) expect(canonicalAvatarId(old)).toBe(canonical);
    expect(canonicalAvatarId("mascot:unknown")).toBe("mascot:cloudlet");
    expect(canonicalAvatarId("mascot:ella")).toBe("mascot:ella");
    expect(canonicalAvatarId("", true)).toBe("mascot:ella");
    expect(canonicalAvatarId("mascot:cloudlet", true)).toBe("mascot:cloudlet");
    expect(mascotAvatars).not.toContain("mascot:ella");
    expect(avatarImage("mascot:ella", true)).toContain("flat-avatars/svg/00-ella.svg");
    expect(avatarImage("mascot:H1")).toContain("flat-avatars/png-256/18-cat.png");
    expect(avatarImage("mascot:H1", true)).toContain("flat-avatars/svg/18-cat.svg");
    const flatHash = createHash("sha256").update(readFileSync(new URL("../../../../packages/flat-avatars/png-256/01-cloudlet.png", import.meta.url))).digest("hex");
    const oldHash = createHash("sha256").update(readFileSync(new URL("../../../../packages/soft-avatars/avatars/01-cloudlet.png", import.meta.url))).digest("hex");
    expect(isFlatAvatarFile("mascot:A1", "cloudlet-" + flatHash + ".png")).toBe(true);
    expect(isFlatAvatarFile("mascot:A1", "cloudlet-" + oldHash + ".png")).toBe(false);
    expect(unusedAvatar(["mascot:A1"])).toBe("mascot:scallop");
    expect(unusedAvatar(mascotAvatars)).toBe("mascot:cloudlet");
  });
});
