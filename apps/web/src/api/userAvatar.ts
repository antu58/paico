import { sha256 as hashSha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import type { Lang } from "../preferences";
import type { UserProfile } from "./models";

export const USER_AVATAR_ACCEPT = "image/png,image/jpeg,image/webp";
export const USER_AVATAR_MAX_UPLOAD_BYTES = Math.floor(1.8 * 1024 * 1024);
export const USER_AVATAR_MAX_SOURCE_BYTES = 20 * 1024 * 1024;
export const USER_AVATAR_MAX_REMOTE_BYTES = 512 * 1024;
export const USER_AVATAR_MAX_CACHED_BYTES = USER_AVATAR_MAX_UPLOAD_BYTES;
export const USER_AVATAR_TARGET_DIMENSION = 512;

const CACHE_NAME = "skiff.user-avatars.v1";
const CACHE_PREFIX = "/__skiff_user_avatar__/";
const USER_ID_PATTERN = /^[A-Za-z0-9_-]{1,128}$/;
const SHA256_PATTERN = /^[a-f0-9]{64}$/;
const ALLOWED_TYPES = new Set(["image/png", "image/jpeg", "image/webp"]);
const PNG_MAGIC = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];

export type UserAvatarErrorCode =
  | "invalid_type"
  | "file_too_large"
  | "decode_failed"
  | "upload_failed"
  | "delete_failed"
  | "service_unavailable";

export class UserAvatarError extends Error {
  constructor(
    readonly code: UserAvatarErrorCode,
    message?: string,
  ) {
    super(message || code);
    this.name = "UserAvatarError";
  }
}

export function userAvatarErrorMessage(error: unknown, lang: Lang): string {
  const t = (zh: string, en: string) => (lang === "zh" ? zh : en);
  if (error instanceof UserAvatarError) {
    switch (error.code) {
      case "invalid_type":
        return t("仅支持 PNG、JPG、WebP 格式的图片。", "Only PNG, JPEG, and WebP images are supported.");
      case "file_too_large":
        return t("图片体积超过 1.8 MB 限制，请换一张更小的图片。", "Image exceeds the 1.8 MB limit. Choose a smaller image.");
      case "decode_failed":
        return t("无法读取该图片，请确认文件完整后重试。", "Could not read this image. Please try another file.");
      case "service_unavailable":
        return t("头像服务暂不可用，请稍后重试。", "Avatar service is temporarily unavailable. Try again shortly.");
      case "delete_failed":
        return t("恢复默认头像失败，请稍后重试。", "Could not reset avatar. Please try again.");
      default:
        return t("上传头像失败，请稍后重试。", "Could not upload avatar. Please try again.");
    }
  }
  const status = typeof (error as { status?: unknown })?.status === "number"
    ? (error as { status: number }).status
    : undefined;
  if (status === 413) {
    return t("图片体积超出限制，请选择更小的图片。", "Image is too large. Choose a smaller image.");
  }
  if (status === 400) {
    return t("图片格式无效或尺寸超出限制，请选择 PNG、JPG 或 WebP 图片。", "Invalid image format or dimensions. Choose a PNG, JPEG, or WebP file.");
  }
  if (status === 401) {
    return t("登录已过期，请重新登录。", "Session expired. Please sign in again.");
  }
  if (status === 503) {
    return t("头像服务暂不可用，请稍后重试。", "Avatar service is temporarily unavailable. Try again shortly.");
  }
  if (error instanceof Error && error.message && /[\u4e00-\u9fa5]/.test(error.message) && lang === "zh") {
    return error.message;
  }
  return t("操作失败，请稍后重试。", "Something went wrong. Please try again.");
}

export function validUserAvatarId(userId: unknown): userId is string {
  return typeof userId === "string" && USER_ID_PATTERN.test(userId);
}

export function validUserAvatarSha256(sha256: unknown): sha256 is string {
  return typeof sha256 === "string" && SHA256_PATTERN.test(sha256);
}

export function normalizeUserProfile(raw: unknown, fallbackUserId = ""): UserProfile | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const row = raw as Record<string, unknown>;
  const user_id = typeof row.user_id === "string" && row.user_id ? row.user_id : fallbackUserId;
  if (!user_id) return undefined;
  const sha = typeof row.avatar_sha256 === "string" && validUserAvatarSha256(row.avatar_sha256)
    ? row.avatar_sha256
    : null;
  const url = sha && typeof row.avatar_url === "string" && row.avatar_url
    ? row.avatar_url
    : null;
  const updated = sha && typeof row.avatar_updated_at === "string" && row.avatar_updated_at
    ? row.avatar_updated_at
    : null;
  return {
    user_id,
    avatar_url: url,
    avatar_sha256: sha,
    avatar_updated_at: updated,
    ...("preferred_locale" in row && {preferred_locale: typeof row.preferred_locale === "string" ? row.preferred_locale : null}),
    ...("preferred_timezone" in row && {preferred_timezone: typeof row.preferred_timezone === "string" ? row.preferred_timezone : null}),
    ...(typeof row.default_locale === "string" && {default_locale: row.default_locale}),
    ...(typeof row.default_timezone === "string" && {default_timezone: row.default_timezone}),
  };
}

export async function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  if (typeof blob.arrayBuffer === "function") {
    return new Uint8Array(await blob.arrayBuffer());
  }
  if (typeof FileReader !== "undefined") {
    const buffer = await new Promise<ArrayBuffer>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result as ArrayBuffer);
      reader.onerror = () => reject(reader.error || new Error("Failed to read blob"));
      reader.readAsArrayBuffer(blob);
    });
    return new Uint8Array(buffer);
  }
  return new Uint8Array(await new Response(blob).arrayBuffer());
}

export function isPngBytes(bytes: Uint8Array): boolean {
  return bytes.length >= 8 && PNG_MAGIC.every((byte, i) => bytes[i] === byte);
}

export function isSupportedRasterBytes(bytes: Uint8Array): boolean {
  if (isPngBytes(bytes)) return true;
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) return true;
  if (
    bytes.length >= 12 &&
    bytes[0] === 0x52 && bytes[1] === 0x49 && bytes[2] === 0x46 && bytes[3] === 0x46 &&
    bytes[8] === 0x57 && bytes[9] === 0x45 && bytes[10] === 0x42 && bytes[11] === 0x50
  ) {
    return true;
  }
  return false;
}

export function resolveAvatarMimeType(file: Pick<File, "type" | "name">): string | null {
  const raw = (file.type || "").toLowerCase().split(";")[0].trim();
  if (raw === "image/jpg") return "image/jpeg";
  if (ALLOWED_TYPES.has(raw)) return raw;
  if (!raw && typeof file.name === "string") {
    const lower = file.name.toLowerCase();
    if (lower.endsWith(".png")) return "image/png";
    if (lower.endsWith(".jpg") || lower.endsWith(".jpeg")) return "image/jpeg";
    if (lower.endsWith(".webp")) return "image/webp";
  }
  return null;
}

type DecodedImage = {
  source: CanvasImageSource;
  width: number;
  height: number;
  cleanup: () => void;
};

async function decodeImageForCanvas(file: Blob): Promise<DecodedImage | null> {
  if (typeof globalThis.createImageBitmap === "function") {
    try {
      const bitmap = await globalThis.createImageBitmap(file);
      if (bitmap.width > 0 && bitmap.height > 0) {
        return {
          source: bitmap,
          width: bitmap.width,
          height: bitmap.height,
          cleanup: () => {
            try { bitmap.close(); } catch { /* noop */ }
          },
        };
      }
      bitmap.close();
    } catch {
      // Fall through to HTMLImageElement fallback.
    }
  }
  if (typeof Image === "undefined" || typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    return null;
  }
  const objectUrl = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error("decode_failed"));
      el.src = objectUrl;
    });
    const width = img.naturalWidth || img.width;
    const height = img.naturalHeight || img.height;
    if (width <= 0 || height <= 0) {
      URL.revokeObjectURL(objectUrl);
      throw new UserAvatarError("decode_failed");
    }
    return {
      source: img,
      width,
      height,
      cleanup: () => URL.revokeObjectURL(objectUrl),
    };
  } catch (error) {
    URL.revokeObjectURL(objectUrl);
    if (error instanceof UserAvatarError) throw error;
    return null;
  }
}

function canvasToBlob(canvas: HTMLCanvasElement, mimeType: string, quality?: number): Promise<Blob | null> {
  return new Promise(resolve => {
    try {
      canvas.toBlob(blob => resolve(blob), mimeType, quality);
    } catch {
      resolve(null);
    }
  });
}

function canUseCanvas2D(): boolean {
  if (typeof document === "undefined") return false;
  if (typeof navigator !== "undefined" && /jsdom/i.test(navigator.userAgent) && typeof globalThis.createImageBitmap !== "function") {
    return false;
  }
  try {
    const testCanvas = document.createElement("canvas");
    if (typeof testCanvas.toBlob !== "function") return false;
    return Boolean(testCanvas.getContext("2d"));
  } catch {
    return false;
  }
}

export type PreparedUserAvatar = {
  blob: Blob;
  contentType: string;
  width?: number;
  height?: number;
};

/**
 * Validates avatar format & size, then center-crops to a square and scales down
 * to at most 512x512 on an offscreen canvas while keeping output <= 1.8 MiB.
 */
export async function prepareUserAvatarUpload(file: File): Promise<PreparedUserAvatar> {
  const mimeType = resolveAvatarMimeType(file);
  if (!mimeType) {
    throw new UserAvatarError("invalid_type");
  }
  if (file.size <= 0) {
    throw new UserAvatarError("decode_failed");
  }
  if (file.size > USER_AVATAR_MAX_SOURCE_BYTES) {
    throw new UserAvatarError("file_too_large");
  }

  const rawBytes = await readBlobBytes(file);
  if (!isSupportedRasterBytes(rawBytes)) {
    throw new UserAvatarError("decode_failed");
  }

  if (!canUseCanvas2D()) {
    if (file.size > USER_AVATAR_MAX_UPLOAD_BYTES) {
      throw new UserAvatarError("file_too_large");
    }
    return {
      blob: new Blob([rawBytes], { type: mimeType }),
      contentType: mimeType,
    };
  }

  const decoded = await decodeImageForCanvas(file);
  if (!decoded) {
    // Some headless/test environments expose a stubbed canvas without image decoding.
    if (typeof globalThis.createImageBitmap !== "function" && file.size <= USER_AVATAR_MAX_UPLOAD_BYTES) {
      return {
        blob: new Blob([rawBytes], { type: mimeType }),
        contentType: mimeType,
      };
    }
    throw new UserAvatarError("decode_failed");
  }

  try {
    const side = Math.min(decoded.width, decoded.height);
    const sx = Math.floor((decoded.width - side) / 2);
    const sy = Math.floor((decoded.height - side) / 2);
    const dimensions = [Math.min(side, USER_AVATAR_TARGET_DIMENSION), Math.min(side, 256)];

    for (const target of dimensions) {
      const canvas = document.createElement("canvas");
      canvas.width = target;
      canvas.height = target;
      const ctx = canvas.getContext("2d");
      if (!ctx) break;
      ctx.imageSmoothingEnabled = true;
      ctx.imageSmoothingQuality = "high";
      ctx.drawImage(decoded.source, sx, sy, side, side, 0, 0, target, target);

      const png = await canvasToBlob(canvas, "image/png");
      if (png && png.size > 0 && png.size <= USER_AVATAR_MAX_UPLOAD_BYTES) {
        return { blob: png, contentType: "image/png", width: target, height: target };
      }

      for (const quality of [0.9, 0.82, 0.72]) {
        const jpeg = await canvasToBlob(canvas, "image/jpeg", quality);
        if (jpeg && jpeg.size > 0 && jpeg.size <= USER_AVATAR_MAX_UPLOAD_BYTES) {
          return { blob: jpeg, contentType: "image/jpeg", width: target, height: target };
        }
      }
    }
  } finally {
    decoded.cleanup();
  }

  if (file.size <= USER_AVATAR_MAX_UPLOAD_BYTES) {
    return { blob: new Blob([rawBytes], { type: mimeType }), contentType: mimeType };
  }
  throw new UserAvatarError("file_too_large");
}

// ============================================================================
// Private local strong cache keyed strictly by (userId, sha256)
// ============================================================================

type MemoryEntry = {
  userId: string;
  sha256: string;
  objectUrl: string;
};

export type UserAvatarFetcher = (userId: string, sha256: string, signal?: AbortSignal) => Promise<Blob>;

const memoryCache = new Map<string, MemoryEntry>();
const inFlight = new Map<string, Promise<string>>();
const activeFingerprints = new Map<string, string | null>();
let cacheEpoch = 0;

function memoryKey(userId: string, sha256: string): string {
  return userId + ":" + sha256;
}

function cacheOrigin(): string {
  try {
    if (typeof location !== "undefined" && location.origin && location.origin !== "null") {
      return location.origin;
    }
  } catch {
    /* fallback */
  }
  return "https://skiff.local";
}

function cacheRequestUrl(userId: string, sha256: string): string {
  return cacheOrigin() + CACHE_PREFIX + encodeURIComponent(userId) + "/" + sha256;
}

function cacheUserPrefix(userId: string): string {
  return cacheOrigin() + CACHE_PREFIX + encodeURIComponent(userId) + "/";
}

function revokeUrl(url: string) {
  try {
    if (typeof URL !== "undefined" && typeof URL.revokeObjectURL === "function") {
      URL.revokeObjectURL(url);
    }
  } catch {
    /* ignore */
  }
}

function evictMemoryForUser(userId: string, keepSha256: string | null) {
  for (const [key, entry] of memoryCache.entries()) {
    if (entry.userId === userId && entry.sha256 !== keepSha256) {
      revokeUrl(entry.objectUrl);
      memoryCache.delete(key);
    }
  }
  for (const key of inFlight.keys()) {
    if (key.startsWith(userId + ":") && (!keepSha256 || key !== memoryKey(userId, keepSha256))) {
      inFlight.delete(key);
    }
  }
}

async function openBrowserCache(): Promise<Cache | undefined> {
  try {
    if (typeof globalThis.caches?.open !== "function") return undefined;
    return await globalThis.caches.open(CACHE_NAME);
  } catch {
    return undefined;
  }
}

async function evictBrowserCacheForUser(userId: string, keepSha256: string | null): Promise<void> {
  const cache = await openBrowserCache();
  if (!cache) return;
  try {
    const keys = await cache.keys();
    const prefix = cacheUserPrefix(userId);
    const keepUrl = keepSha256 ? cacheRequestUrl(userId, keepSha256) : null;
    await Promise.all(
      keys
        .filter(req => req.url.startsWith(prefix) && req.url !== keepUrl)
        .map(req => cache.delete(req).catch(() => false)),
    );
  } catch {
    /* ignore cache storage failures */
  }
}

function validCachedBytes(bytes: Uint8Array, expectedSha256: string): boolean {
  if (bytes.byteLength === 0 || bytes.byteLength > USER_AVATAR_MAX_CACHED_BYTES) return false;
  if (!isSupportedRasterBytes(bytes)) return false;
  return bytesToHex(hashSha256(bytes)) === expectedSha256;
}

export function peekUserAvatarUrl(userId?: string | null, sha256?: string | null): string | null {
  if (!validUserAvatarId(userId) || !validUserAvatarSha256(sha256)) return null;
  return memoryCache.get(memoryKey(userId, sha256))?.objectUrl ?? null;
}

export async function reconcileUserAvatarCache(userId: string, activeSha256: string | null): Promise<void> {
  if (!validUserAvatarId(userId)) return;
  const normalized = validUserAvatarSha256(activeSha256) ? activeSha256 : null;
  activeFingerprints.set(userId, normalized);
  evictMemoryForUser(userId, normalized);
  const desktopBridge = globalThis.window?.skiffDesktop;
  await Promise.all([
    evictBrowserCacheForUser(userId, normalized),
    Promise.resolve(desktopBridge?.clearUserAvatarCache?.(userId, normalized)).catch(() => false),
  ]);
}

export async function clearUserAvatarCache(userId?: string): Promise<void> {
  cacheEpoch++;
  if (userId !== undefined) {
    if (!validUserAvatarId(userId)) return;
    activeFingerprints.delete(userId);
    evictMemoryForUser(userId, null);
    const desktopBridge = globalThis.window?.skiffDesktop;
    await Promise.all([
      evictBrowserCacheForUser(userId, null),
      Promise.resolve(desktopBridge?.clearUserAvatarCache?.(userId, null)).catch(() => false),
    ]);
    return;
  }
  for (const entry of memoryCache.values()) {
    revokeUrl(entry.objectUrl);
  }
  memoryCache.clear();
  inFlight.clear();
  activeFingerprints.clear();
  const desktopBridge = globalThis.window?.skiffDesktop;
  await Promise.all([
    (async () => {
      try {
        if (typeof globalThis.caches?.delete === "function") {
          await globalThis.caches.delete(CACHE_NAME);
        }
      } catch {
        /* ignore */
      }
    })(),
    Promise.resolve(desktopBridge?.clearUserAvatarCache?.()).catch(() => false),
  ]);
}

function storeMemoryUrl(userId: string, sha256: string, blob: Blob, epoch: number): string {
  if (epoch !== cacheEpoch) {
    throw new DOMException("Avatar cache cleared", "AbortError");
  }
  const active = activeFingerprints.get(userId);
  if (active !== undefined && active !== sha256) {
    throw new DOMException("Avatar fingerprint superseded", "AbortError");
  }
  const key = memoryKey(userId, sha256);
  const existing = memoryCache.get(key);
  if (existing) return existing.objectUrl;
  evictMemoryForUser(userId, sha256);
  const objectUrl = URL.createObjectURL(blob);
  memoryCache.set(key, { userId, sha256, objectUrl });
  return objectUrl;
}

export async function primeUserAvatarCache(userId: string, sha256: string, blob: Blob): Promise<string> {
  if (!validUserAvatarId(userId) || !validUserAvatarSha256(sha256)) {
    throw new Error("Invalid user avatar reference");
  }
  const epoch = cacheEpoch;
  activeFingerprints.set(userId, sha256);
  const bytes = await readBlobBytes(blob);
  if (!validCachedBytes(bytes, sha256)) {
    throw new Error("Invalid user avatar bytes");
  }
  const mime = isPngBytes(bytes) ? "image/png" : (blob.type || "image/png");
  const normalizedBlob = new Blob([bytes], { type: mime });
  const desktopBridge = globalThis.window?.skiffDesktop;
  if (isPngBytes(bytes)) {
    try { await desktopBridge?.writeUserAvatarCache?.(userId, sha256, bytes); } catch { /* noop */ }
  }
  const cache = await openBrowserCache();
  if (cache) {
    try {
      await cache.put(
        new Request(cacheRequestUrl(userId, sha256)),
        new Response(bytes as BodyInit, { headers: { "Content-Type": mime } }),
      );
      await evictBrowserCacheForUser(userId, sha256);
    } catch {
      /* noop */
    }
  }
  return storeMemoryUrl(userId, sha256, normalizedBlob, epoch);
}

export async function loadUserAvatar(
  userId: string,
  sha256: string,
  fetcher: UserAvatarFetcher,
  signal?: AbortSignal,
): Promise<string> {
  if (!validUserAvatarId(userId) || !validUserAvatarSha256(sha256)) {
    throw new Error("Invalid user avatar reference");
  }
  const key = memoryKey(userId, sha256);
  const memHit = memoryCache.get(key);
  if (memHit) return memHit.objectUrl;
  const existingWork = inFlight.get(key);
  if (existingWork) return existingWork;

  const epoch = cacheEpoch;
  activeFingerprints.set(userId, sha256);

  const work = (async (): Promise<string> => {
    const desktopBridge = globalThis.window?.skiffDesktop;
    // 1. Electron disk cache (survives random local origin port across restarts)
    try {
      const localBytes = await desktopBridge?.readUserAvatarCache?.(userId, sha256);
      if (localBytes) {
        const bytes = new Uint8Array(localBytes);
        if (validCachedBytes(bytes, sha256)) {
          return storeMemoryUrl(userId, sha256, new Blob([bytes], { type: "image/png" }), epoch);
        }
      }
    } catch {
      /* fall back to browser cache */
    }

    if (epoch !== cacheEpoch) throw new DOMException("Avatar cache cleared", "AbortError");

    // 2. Browser Cache Storage
    const cache = await openBrowserCache();
    const requestKey = cache ? new Request(cacheRequestUrl(userId, sha256)) : undefined;
    if (cache && requestKey) {
      try {
        const cached = await cache.match(requestKey);
        if (cached) {
          const blob = await cached.blob();
          const bytes = await readBlobBytes(blob);
          if (validCachedBytes(bytes, sha256)) {
            const mime = isPngBytes(bytes) ? "image/png" : (blob.type || "image/png");
            return storeMemoryUrl(userId, sha256, new Blob([bytes], { type: mime }), epoch);
          }
          await cache.delete(requestKey).catch(() => false);
        }
      } catch {
        /* fall back to authenticated network fetch */
      }
    }

    if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
    if (epoch !== cacheEpoch) throw new DOMException("Avatar cache cleared", "AbortError");

    // 3. Authenticated fetch via API client (never bare <img src="/api/v1/users/...">)
    const blob = await fetcher(userId, sha256, signal);
    const bytes = await readBlobBytes(blob);
    if (!validCachedBytes(bytes, sha256)) {
      throw new Error("Invalid user avatar content");
    }
    if (epoch !== cacheEpoch || activeFingerprints.get(userId) !== sha256) {
      throw new DOMException("Avatar fingerprint superseded", "AbortError");
    }
    const mime = isPngBytes(bytes) ? "image/png" : (blob.type || "image/png");
    const verifiedBlob = new Blob([bytes], { type: mime });

    if (isPngBytes(bytes)) {
      try { await desktopBridge?.writeUserAvatarCache?.(userId, sha256, bytes); } catch { /* noop */ }
    }
    if (cache && requestKey) {
      try {
        await cache.put(requestKey, new Response(bytes as BodyInit, { headers: { "Content-Type": mime } }));
        await evictBrowserCacheForUser(userId, sha256);
      } catch {
        /* noop */
      }
    }

    return storeMemoryUrl(userId, sha256, verifiedBlob, epoch);
  })();

  inFlight.set(key, work);
  const cleanup = () => {
    if (inFlight.get(key) === work) inFlight.delete(key);
  };
  work.then(cleanup, cleanup);
  return work;
}
