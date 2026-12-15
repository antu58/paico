import flatManifest from "../../../../packages/flat-avatars/manifest.json";
import manifest from "../../../../packages/soft-avatars/manifest.json";
import mapping from "../../../../packages/soft-avatars/legacy-mapping.json";
import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { authorizedFetch } from "./auth";

export type SoftAvatar = typeof manifest.avatars[number];
export const defaultAvatarId = mapping.defaultId;
export const ellaAvatarId = "mascot:" + flatManifest.exclusiveAvatar.id;
export const mascotIds = manifest.avatars.map(avatar => avatar.id);
export const mascotAvatars = mascotIds.map(id => "mascot:" + id);
const catalogue = new Map(manifest.avatars.map(avatar => ["mascot:" + avatar.id, avatar]));
const legacy = new Map(Object.entries(mapping.legacyToCanonical));

export function canonicalAvatarId(id?: string | null, ella = false): string {
  return id && (id === ellaAvatarId || catalogue.has(id) ? id : legacy.get(id)) || (ella ? ellaAvatarId : defaultAvatarId);
}
export function softAvatar(id?: string | null): SoftAvatar {
  return catalogue.get(canonicalAvatarId(id)) ?? catalogue.get(defaultAvatarId)!;
}
const flatCatalogue = new Map([...flatManifest.avatars, flatManifest.exclusiveAvatar].map(avatar => ["mascot:" + avatar.id, avatar]));
const backgrounds = new Map(Object.entries(flatManifest.backgrounds));
export function avatarBackground(id?: string | null) {
  return id ? backgrounds.get(legacy.get(id) ?? id) : undefined;
}
export function flatAvatar(id?: string | null) {
  return flatCatalogue.get(canonicalAvatarId(id))!;
}
export function avatarImage(id?: string | null, highResolution = false): string {
  const avatar = flatAvatar(id);
  return import.meta.env.BASE_URL + "flat-avatars/" + (highResolution ? avatar.svg : avatar.png256);
}
export function avatarRasterFallback(id?: string | null): string {
  return import.meta.env.BASE_URL + "flat-avatars/" + flatAvatar(id).png512;
}
export function isFlatAvatarFile(id: string | null | undefined, filename: string | undefined): boolean {
  const avatar = flatAvatar(id);
  const metadata = (flatManifest.files as Record<string, {sha256: string}>)[avatar.png256];
  return filename === avatar.id + "-" + metadata.sha256 + ".png";
}
export function softAvatarImage(id?: string | null, highResolution = false): string {
  const avatar = softAvatar(id);
  return import.meta.env.BASE_URL + "soft-avatars/" + (highResolution ? avatar.png512 : avatar.png);
}
export const roleAvatars: Record<string,string> = {
  secretary: ellaAvatarId, group_manager:"mascot:lion", manager:"mascot:seraph", project_manager:"mascot:seraph",
  development:"mascot:cat", developer:"mascot:cat", design:"mascot:jellyfish", product:"mascot:starling",
  testing:"mascot:snowpuff", qa:"mascot:snowpuff", operations:"mascot:cactus", ops:"mascot:cactus", growth:"mascot:ember",
};
export function unusedAvatar(used: string[]): string {
  const taken = new Set(used.map(id => canonicalAvatarId(id)));
  return mascotAvatars.find(id => !taken.has(id)) || defaultAvatarId;
}

const pngName = /^[a-z0-9]+(?:-[a-z0-9]+)*-([a-f0-9]{64})\.png$/;
const webpName = /^[A-Z][0-9]+-([a-f0-9]{64})\.webp$/;
const maxAvatarBytes = 262144;
const pngMagic = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
function avatarFormat(filename: string) {
  const png = pngName.exec(filename), webp = webpName.exec(filename);
  return png?.[0] === filename ? {type: "image/png", hash: png[1]} : webp?.[0] === filename ? {type: "image/webp", hash: webp[1]} : undefined;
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
  const format = typeof filename === "string" && filename.length <= 255 && avatarFormat(filename);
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
