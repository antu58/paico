import flatManifest from "../../../../packages/flat-avatars/manifest.json";
import backups from "../../../../packages/flat-avatars/fallback.json";
import mapping from "../../../../packages/soft-avatars/legacy-mapping.json";
import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { authorizedFetch } from "./auth";
import type { Bot } from "./models";

export const defaultAvatarId = mapping.defaultId;
export const ellaAvatarId = "mascot:" + flatManifest.exclusiveAvatar.id;
export const mascotAvatars = flatManifest.avatars.map(avatar => "mascot:" + avatar.id);
export function transparentScale(id: string) {
  const headphones = id.startsWith("jelly:") ? id.split(":", 4)[3] === "1" : preset(id).ornament === 1;
  return headphones ? flatManifest.headphoneScale : flatManifest.paiScale;
}
const legacy = new Map(Object.entries(mapping.legacyToCanonical));

// The fixed PNG prefix includes the 128×128 IHDR dimensions. Never accept
// arbitrary URLs or pass the stored data through to a CSS property.
export function jellyImage(value: unknown, ella = false): string | undefined {
  if (typeof value !== "string" || value.length > 49152 || !value.startsWith("jelly:")) return;
  const match = /^jelly:1:([A-F0-9]{6}):[0-8]:(-?\d{1,5}):(-?\d{1,4}):(iVBORw0KGgoAAAANSUhEUgAAAIAAAACA[A-Za-z0-9+/]{48,}={0,2})$/.exec(value);
  if (!match || (!ella && match[1] === "6068DE") || Math.abs(+match[2]) > 18000 ||
      Math.abs(+match[3]) > 9000 || match[4].length % 4 !== 0) return;
  return "data:image/png;base64," + match[4];
}

const presets = [...flatManifest.avatars, ...flatManifest.retiredAvatars, flatManifest.exclusiveAvatar];
const catalogue = new Map(presets.map(avatar => ["mascot:" + avatar.id, avatar]));
const hashes: Record<string, {sha256:string}> = flatManifest.files;
const thumbnails: Record<string,string> = backups;
function knownPreset(id?: string | null) {
  if (id) return catalogue.has(id) ? id : legacy.get(id);
}
export function canonicalAvatarId(id?: string | null, ella = false): string {
  return knownPreset(id) ?? (ella ? ellaAvatarId : defaultAvatarId);
}
function preset(id?: string | null) {
  return catalogue.get(canonicalAvatarId(id))!;
}

// A historical filename identifies the preset only. Its cached pixels are not trusted.
export function paiPortrait({avatar, avatar_filename, kind}: Partial<Pick<Bot,"avatar"|"avatar_filename"|"kind">>) {
  const ella = kind === "secretary";
  const photo = jellyImage(avatar, ella);
  const shot = photo ? avatar!.split(":", 4) : undefined;
  const file = avatar_filename && avatarFormat(avatar_filename);
  const match = shot && presets.find(a => a.color === "#" + shot[2] && String(a.ornament) === shot[3]);
  const known = match ? "mascot:" + match.id : knownPreset(avatar) ?? (file ? knownPreset("mascot:" + file.slug) : undefined);
  const id = known ?? (ella ? ellaAvatarId : defaultAvatarId);
  const look = catalogue.get(id)!;
  return {
    id, photo, editor:photo ? avatar! : id, thumbnail:thumbnails[id],
    color:shot?.[2] ?? look.color.slice(1), ornament:shot?.[3] ?? String(look.ornament),
    animate:!!(photo || (known && (ella || known !== ellaAvatarId))),
    original:ella && (photo ? avatar!.startsWith("jelly:1:6068DE:0:-3300:-1600:") : known === ellaAvatarId),
  };
}
export function avatarImage(id?: string | null, highResolution = false): string {
  const avatar = preset(id);
  const path = highResolution ? avatar.png512 : avatar.png256;
  return import.meta.env.BASE_URL + "flat-avatars/" + path + "?v=" + hashes[path].sha256;
}
export function isFlatAvatarFile(id: string | null | undefined, filename: string | undefined): boolean {
  const avatar = preset(id);
  return filename === avatar.id + "-" + hashes[avatar.png256].sha256 + ".png";
}
export function unusedAvatar(used: string[]): string {
  const ids = used.filter(id => !id?.startsWith("jelly:"));
  const taken = new Set(ids.map(id => canonicalAvatarId(id)));
  return mascotAvatars.find(id => !taken.has(id)) || mascotAvatars[ids.length % mascotAvatars.length];
}

const pngName = /^([a-z0-9]+(?:-[a-z0-9]+)*)-([a-f0-9]{64})\.png$/;
const webpName = /^([A-Z][0-9]+)-([a-f0-9]{64})\.webp$/;
const maxAvatarBytes = 262144;
const pngMagic = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
function avatarFormat(filename: string) {
  if (typeof filename !== "string" || filename.length > 255) return;
  const png = pngName.exec(filename), webp = webpName.exec(filename);
  return png?.[0] === filename ? {type: "image/png", slug: png[1], hash: png[2]} : webp?.[0] === filename ? {type: "image/webp", slug: webp[1], hash: webp[2]} : undefined;
}
function validBytes(bytes: Uint8Array, format: NonNullable<ReturnType<typeof avatarFormat>>): boolean {
  if (bytes.byteLength > maxAvatarBytes) return false;
  const magic = format.type === "image/png"
    ? pngMagic.every((byte, i) => bytes[i] === byte)
    : bytes.length >= 12 && String.fromCharCode(...bytes.slice(0, 4)) === "RIFF" && String.fromCharCode(...bytes.slice(8, 12)) === "WEBP";
  return magic && bytesToHex(sha256(bytes)) === format.hash;
}

const pending = new Map<string, Promise<string>>();
const base = (import.meta.env.VITE_API_BASE || "").replace(/\/$/, "");
// Only called when the bundled PNG cannot be decoded or loaded.
export async function loadAvatar(fileId: string, filename: string): Promise<string> {
  const format = avatarFormat(filename);
  if (!fileId || !format) throw Error("Invalid avatar reference");
  const hit = pending.get(filename);
  if (hit) return hit;
  const work = (async () => {
    const desktop = globalThis.window?.skiffDesktop;
    try {
      const local = await desktop?.readAvatarCache(filename);
      if (local && validBytes(new Uint8Array(local), format))
        return URL.createObjectURL(new Blob([new Uint8Array(local)], {type: format.type}));
    } catch { /* fall back to browser cache */ }
    const key = new Request(location.origin + "/__skiff_avatar_cache__/" + encodeURIComponent(filename));
    let cache: Cache | undefined;
    try {
      cache = await globalThis.caches?.open("skiff.bot-avatars.v1");
      const local = await cache?.match(key);
      if (local) {
        const blob = await local.blob();
        if (blob.size <= maxAvatarBytes && blob.type === format.type && validBytes(new Uint8Array(await blob.arrayBuffer()), format))
          return URL.createObjectURL(blob);
      }
    } catch { /* use memory if persistent cache is unavailable */ }
    const grant = await authorizedFetch(base + "/api/v1/bot-avatar-files/" + encodeURIComponent(fileId) + "/download", {method: "POST"});
    if (!grant.ok) throw Error("Avatar credential refused");
    const {url, filename: returned} = await grant.json() as {url: string; filename: string};
    if (returned !== filename || !/^\/api\/v1\/bot-avatar-content\/[a-f0-9]{64}$/.test(url)) throw Error("Invalid avatar credential");
    const response = await fetch(base + url);
    if (!response.ok || response.headers.get("content-type")?.split(";")[0].trim() !== format.type) throw Error("Avatar unavailable");
    if (Number(response.headers.get("content-length")) > maxAvatarBytes) throw Error("Avatar too large");
    const blob = await response.blob();
    if (blob.size > maxAvatarBytes) throw Error("Avatar too large");
    const bytes = new Uint8Array(await blob.arrayBuffer());
    if (!validBytes(bytes, format)) throw Error("Invalid avatar content");
    try { await desktop?.writeAvatarCache(filename, bytes); } catch { /* browser cache remains */ }
    try { await cache?.put(key, new Response(blob, {headers: {"Content-Type": format.type}})); } catch { /* memory cache remains */ }
    return URL.createObjectURL(blob);
  })();
  pending.set(filename, work);
  work.catch(() => pending.delete(filename));
  return work;
}
