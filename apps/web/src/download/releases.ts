import manifest from "./release-manifest.json";

// The operations console publishes to the same anonymous release API.
export const TARGETS = {
  "mac-arm": { platform: "macos", arch: "arm64", channel: "stable", label: "Apple Silicon", kinds: ["dmg", "pkg", "zip"] },
  "mac-x64": { platform: "macos", arch: "x64", channel: "stable", label: "Intel 芯片", kinds: ["dmg", "pkg", "zip"] },
  "win-x64": { platform: "windows", arch: "x64", channel: "stable", label: "Windows x64", kinds: ["exe", "msi"] },
  "win-arm": { platform: "windows", arch: "arm64", channel: "stable", label: "Windows ARM64", kinds: ["exe", "msi"] },
  android: { platform: "android", arch: "arm64", channel: "stable", label: "Android APK", kinds: ["apk"] },
  "ios-stable": { platform: "ios", arch: "arm64", channel: "stable", label: "iOS App Store", kinds: [] },
  "ios-beta": { platform: "ios", arch: "arm64", channel: "beta", label: "iOS TestFlight", kinds: [] },
  "ipados-stable": { platform: "ipados", arch: "arm64", channel: "stable", label: "iPadOS App Store", kinds: [] },
  "ipados-beta": { platform: "ipados", arch: "arm64", channel: "beta", label: "iPadOS TestFlight", kinds: [] },
} as const;
export type Target = keyof typeof TARGETS;
export type Platform = "macos" | "windows" | "android" | "ios" | "ipados" | "web";
export type Channel = {
  state: "available"; url: string; version?: string; filename?: string;
  sizeBytes?: number; sha256?: string; sha512?: string;
  source: "release" | "manifest";
} | { state: "unpublished" | "unavailable" };
export type Channels = Record<Target, Channel>;
type Available = Extract<Channel, { state: "available" }>;
type Json = Record<string, unknown>;

const targetKeys = Object.keys(TARGETS) as Target[];
const record = (value: unknown): Json | undefined =>
  value !== null && typeof value === "object" && !Array.isArray(value) ? value as Json : undefined;
const text = (value: unknown) => typeof value === "string" && value.trim() ? value.trim() : undefined;
const hash = (value: unknown, length: number) =>
  typeof value === "string" && value.length === length && /^[0-9a-f]+$/i.test(value) ? value : undefined;
const size = (value: unknown) => typeof value === "number" && Number.isSafeInteger(value) && value > 0 ? value : undefined;
const isCompatible = (arch: unknown, target: Target) => arch === TARGETS[target].arch || arch === "universal" || arch === "any";
const isApple = (target: Target) => TARGETS[target].platform === "ios" || TARGETS[target].platform === "ipados";

function externalUrl(value: unknown, target: Target): string | undefined {
  const raw = text(value);
  if (!raw) return;
  try {
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.username || url.password) return;
    if (isApple(target)) {
      const hosts = TARGETS[target].channel === "beta" ? ["testflight.apple.com"] : ["apps.apple.com", "itunes.apple.com"];
      if (!hosts.includes(url.hostname) || url.pathname === "/") return;
    }
    return url.href;
  } catch { return; }
}

// The service may return an absolute URL, gateway-relative URL, or the
// release service's own /v1/public path. Never accept an unrelated route.
export function artifactUrl(value: unknown, origin: string): string | undefined {
  const raw = text(value);
  if (!raw) return;
  try {
    const url = new URL(raw.startsWith("/v1/public/") ? "/release" + raw : raw, origin);
    if (url.origin !== origin || url.username || url.password || url.search || url.hash) return;
    if (!/^\/release\/v1\/public\/apps\/skiff\/artifacts\/[^/]+\/download(?:\/[^/]+)?$/.test(url.pathname)) return;
    return url.href;
  } catch { return; }
}

export function parseManifest(value: unknown): Partial<Record<Target, Available>> {
  const root = record(value);
  const entries = record(root?.overrides);
  const result: Partial<Record<Target, Available>> = {};
  if (root?.schemaVersion !== 1 || !entries) return result;
  for (const target of targetKeys) {
    const entry = record(entries[target]);
    if (!entry) continue;
    const url = externalUrl(entry.url, target);
    if (!url) continue;
    result[target] = {
      state: "available", source: "manifest", url,
      version: text(entry.version), filename: text(entry.filename),
      sizeBytes: size(entry.size_bytes), sha256: hash(entry.sha256, 64), sha512: hash(entry.sha512, 128),
    };
  }
  return result;
}

export function parseRelease(value: unknown, target: Target, origin: string): Channel {
  const envelope = record(value);
  if (!envelope || !("latest" in envelope)) return { state: "unavailable" };
  if (envelope.latest === null) return { state: "unpublished" };
  const release = record(envelope.latest);
  const config = TARGETS[target];
  const version = text(release?.version);
  if (!release || !version || release.platform !== config.platform ||
      release.channel !== config.channel || !isCompatible(release.arch, target)) return { state: "unavailable" };
  if (isApple(target)) {
    const url = externalUrl(release.external_url, target);
    return url ? { state: "available", url, version, source: "release" } : { state: "unpublished" };
  }
  // Prefer an installer over an archive. The API already filters published
  // releases; recheck each artifact's architecture and format.
  const artifacts = Array.isArray(release.artifacts) ? release.artifacts.map(record) : [];
  for (const kind of config.kinds) {
    for (const artifact of artifacts) {
      if (!artifact || artifact.kind !== kind || !isCompatible(artifact.arch, target)) continue;
      const url = artifactUrl(artifact.download_url, origin);
      const filename = text(artifact.filename);
      const sizeBytes = size(artifact.size_bytes);
      const sha256 = hash(artifact.sha256, 64);
      if (url && filename && sizeBytes && sha256) return {
        state: "available", source: "release", url, version, filename, sizeBytes, sha256,
        sha512: hash(artifact.sha512, 128),
      };
    }
  }
  // A release may instead link to a platform's official external channel.
  const url = externalUrl(release.external_url, target);
  return url ? { state: "available", source: "release", url, version } : { state: "unpublished" };
}

export function releaseCheckPath(target: Target) {
  const { platform, arch, channel } = TARGETS[target];
  return "/release/v1/public/apps/skiff/check?" + new URLSearchParams({
    platform, arch, channel, current_version: "0.0.0", current_build: "0",
  });
}

export async function loadChannels(origin: string, request: typeof fetch = fetch, staticManifest: unknown = manifest): Promise<Channels> {
  const overrides = parseManifest(staticManifest);
  const channels = await Promise.all(targetKeys.map(async target => {
    let channel: Channel;
    // AbortSignal.timeout is not present in earlier Safari versions. Keep the
    // anonymous release check available on those iPhones/iPads as well.
    const controller = new AbortController();
    const deadline = setTimeout(() => controller.abort(), 8000);
    try {
      const response = await request(releaseCheckPath(target), {
        credentials: "omit", cache: "no-store", signal: controller.signal,
      });
      channel = response.ok ? parseRelease(await response.json(), target, origin) : { state: "unavailable" };
    } catch {
      channel = { state: "unavailable" };
    } finally {
      clearTimeout(deadline);
    }
    // An explicit, verified external override is handled per target; otherwise
    // the published service response remains the source of truth.
    return [target, overrides[target] ?? channel] as const;
  }));
  return Object.fromEntries(channels) as Channels;
}

export function formatSize(bytes: number) {
  return bytes >= 1024 ** 3 ? (bytes / 1024 ** 3).toFixed(1) + " GB" :
    bytes >= 1024 ** 2 ? (bytes / 1024 ** 2).toFixed(1) + " MB" :
      Math.max(1, Math.round(bytes / 1024)) + " KB";
}
