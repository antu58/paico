import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";
import mapping from "../../../../packages/soft-avatars/legacy-mapping.json";
import { avatarImage, paiPortrait, canonicalAvatarId, isFlatAvatarFile, jellyImage, transparentScale, mascotAvatars, unusedAvatar } from "./avatars";
import { afterEach, describe, expect, it, vi } from "vitest";

afterEach(() => vi.unstubAllGlobals());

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
    // Exercise the large-file cache path even as the bundled artwork shrinks.
    let bytes = Buffer.concat([readFileSync(new URL("../../../../packages/soft-avatars/avatars-512/07-flutter.png", import.meta.url)), Buffer.alloc(65536)]);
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
  it("recovers historical files without letting them override a preset or a custom shot", () => {
    const hash = "a".repeat(64);
    const old = {avatar:"", avatar_filename:"design-" + hash + ".png"};
    expect(paiPortrait(old)).toMatchObject({id:"mascot:design", editor:"mascot:design", color:"FA795E", ornament:"0", animate:true});
    expect(paiPortrait({...old, avatar:"mascot:product"})).toMatchObject({id:"mascot:product", color:"F5B537"});
    expect(paiPortrait({...old, avatar_filename:"H1-" + hash + ".webp"})).toMatchObject({id:"mascot:cat", ornament:"1"});
    const photos = JSON.parse(readFileSync(new URL("../../../../server/assets/default-photos.json", import.meta.url), "utf8"));
    const avatar = photos["mascot:panda"];
    expect(paiPortrait({...old, avatar})).toMatchObject({photo:jellyImage(avatar), editor:avatar, id:"mascot:panda", color:avatar.split(":")[2], ornament:"1", animate:true});
    expect(paiPortrait({...old, avatar:"mascot:ella", kind:"secretary"}).original).toBe(true);
    expect(paiPortrait({avatar:"mascot:ella", kind:"member"})).toMatchObject({original:false, animate:false});
    for (const avatar of ["", "mascot:unknown", "jelly:1:6068DE:1:-3300:-1600:"]) {
      expect(paiPortrait({avatar, avatar_filename:"../" + old.avatar_filename})).toMatchObject({id:"mascot:cloudlet", animate:false});
      expect(paiPortrait({avatar, kind:"secretary"})).toMatchObject({id:"mascot:ella", animate:false});
    }
  });
  it("resolves every historical id deterministically, and serves 26 unique PNG presets", () => {
    expect(new Set(mascotAvatars).size).toBe(26);
    for (const id of mapping.ids) expect(canonicalAvatarId(id)).toBe(id);
    for (const id of ["scallop", "shroom", "flutter", "wisp", "seraph"]) expect(mascotAvatars).not.toContain("mascot:" + id);
    expect(avatarImage("mascot:D1")).toContain("/02-scallop.png");
    expect(avatarImage("mascot:design")).toContain("/02-design.png");
    for (const [old, canonical] of Object.entries(mapping.legacyToCanonical)) expect(canonicalAvatarId(old)).toBe(canonical);
    expect(canonicalAvatarId("mascot:unknown")).toBe("mascot:cloudlet");
    expect(canonicalAvatarId("mascot:ella")).toBe("mascot:ella");
    expect(canonicalAvatarId("", true)).toBe("mascot:ella");
    expect(canonicalAvatarId("mascot:cloudlet", true)).toBe("mascot:cloudlet");
    expect(mascotAvatars).not.toContain("mascot:ella");
    expect(avatarImage("mascot:ella", true)).toContain("flat-avatars/png-512/00-ella.png");
    expect(avatarImage("mascot:H1")).toContain("flat-avatars/png-256/18-cat.png");
    expect(avatarImage("mascot:H1", true)).toContain("flat-avatars/png-512/18-cat.png");
    const flatHash = createHash("sha256").update(readFileSync(new URL("../../../../packages/flat-avatars/png-256/01-cloudlet.png", import.meta.url))).digest("hex");
    expect(avatarImage("mascot:A1")).toContain("?v=" + flatHash);
    const oldHash = createHash("sha256").update("previous-artwork").digest("hex");
    expect(isFlatAvatarFile("mascot:A1", "cloudlet-" + flatHash + ".png")).toBe(true);
    expect(isFlatAvatarFile("mascot:A1", "cloudlet-" + oldHash + ".png")).toBe(false);
    expect(unusedAvatar(["mascot:A1"])).toBe("mascot:product");
    expect(unusedAvatar(mascotAvatars)).toBe(mascotAvatars[0]);
  });
});

it("only accepts bounded 128px jelly snapshots with valid camera and reserved color", () => {
  const png = "iVBORw0KGgoAAAANSUhEUgAAAIAAAACA" + "A".repeat(80);
  const value = "jelly:1:6068DE:8:-3300:-1600:" + png;
  expect(transparentScale(value)).toBe(1.18);
  expect(transparentScale("mascot:D1")).toBe(1.18);
  expect(transparentScale("mascot:H1")).toBe(1.12);
  expect(transparentScale(value.replace(":8:", ":1:"))).toBe(1.12);
  expect(jellyImage(value, true)).toBe("data:image/png;base64," + png);
  expect(jellyImage(value)).toBeUndefined();
  expect(jellyImage(value.replace("6068DE","F3892E"))).toBeTruthy();
  for (const bad of [value+"A", value+"A".repeat(49152), value.replace(":8:",":9:"),
    value.replace("-3300","18001"), value.replace("-1600","-9001"), value.replace("IAAAACA","EAAAABA"),
    value.replace("6068DE","6068de"), "jelly:1:FFFFFF:0:0:0:https://example.invalid"]) {
    expect(jellyImage(bad,true)).toBeUndefined();
  }
  expect(unusedAvatar([...mascotAvatars.filter(id=>id!=="mascot:cloudlet"),value])).toBe("mascot:cloudlet");
});

it("renders the server default photos in preset order and reserves Ella", () => {
  const photos = JSON.parse(readFileSync(new URL("../../../../server/assets/default-photos.json", import.meta.url), "utf8"));
  expect(Object.keys(photos)).toEqual([...mascotAvatars, "mascot:ella"]);
  for (const id of mascotAvatars) expect(jellyImage(photos[id])).toBeDefined();
  expect(jellyImage(photos["mascot:ella"])).toBeUndefined();
  expect(jellyImage(photos["mascot:ella"], true)).toBeDefined();
});
