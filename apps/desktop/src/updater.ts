import { createHash } from "node:crypto";
import { createReadStream, createWriteStream } from "node:fs";
import { chmod, lstat, mkdtemp, rename, rm } from "node:fs/promises";
import { request as httpRequest, type Agent, type IncomingMessage } from "node:http";
import { request as httpsRequest } from "node:https";
import { join } from "node:path";
import { Transform } from "node:stream";
import { pipeline } from "node:stream/promises";

export type Platform = "macos" | "windows" | "linux";
export type Arch = "arm64" | "x64" | "universal" | "any";
export type Artifact = {
  id: string; filename: string; kind: string; arch: Arch; size_bytes: number;
  sha256: string; sha512: string; download_url: string;
};
export type PublicRelease = {
  release_id: string; version: string; build_number: number; channel: string;
  platform: Platform; arch: Arch; release_notes: string; published_at: string;
  external_url?: string; artifacts: Artifact[];
};
export type CheckResult = {
  current_version: string; has_update: boolean; force_update: boolean;
  latest: PublicRelease | null; artifact: Artifact | null;
};
export type DownloadProgress = { received: number; total: number; percent: number; verifying: boolean };
const PREFIX = "/release/v1/public/apps/skiff";
const order = {
  macos: ["dmg", "pkg", "zip"],
  windows: ["exe", "msi", "zip"],
  linux: ["appimage", "deb", "rpm", "tar_gz"],
};
const compatible = (arch: Arch, native: Arch) => [native, "universal", "any"].includes(arch);
export function updatePlatform(platform: NodeJS.Platform): Platform {
  if (platform === "darwin") return "macos";
  if (platform === "win32") return "windows";
  if (platform === "linux") return "linux";
  throw Error("UPDATE_UNSUPPORTED");
}
export function updateBuild(value: unknown): number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : 0;
}
export function selectArtifact(release: PublicRelease, platform: Platform, arch: Arch): Artifact | null {
  if (release.platform !== platform || !compatible(release.arch, arch)) return null;
  const rank = (a: Artifact) => a.arch === arch ? 0 : a.arch === "universal" ? 1 : 2;
  return release.artifacts.filter(a => compatible(a.arch, arch) && order[platform].includes(a.kind))
    .sort((a, b) => order[platform].indexOf(a.kind) - order[platform].indexOf(b.kind) || rank(a) - rank(b))[0] ?? null;
}
function safeFilename(filename: string, kind: string) {
  const extension = kind === "tar_gz" ? ".tar.gz" : "." + kind;
  return typeof filename === "string" && filename.length <= 255 &&
    !/[\\/<>:"|?*\x00-\x1f\x7f]/.test(filename) && !/^[. ]|[. ]$/.test(filename) &&
    !/^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(filename) &&
    filename.toLowerCase().endsWith(extension);
}
export function artifactURL(origin: string, artifact: Artifact): URL {
  const invalid = () => Error("UPDATE_INVALID_ARTIFACT");
  if (!/^[0-9a-f]{32}$/.test(artifact.id) || !safeFilename(artifact.filename, artifact.kind) ||
      !/^[0-9a-f]{64}$/.test(artifact.sha256) || !Number.isSafeInteger(artifact.size_bytes) || artifact.size_bytes < 1 ||
      typeof artifact.download_url !== "string") throw invalid();
  // PublicBaseURL can be empty at the service or /release at the gateway.
  // Only the exact contract path (optionally with its safe filename) is accepted.
  const raw = artifact.download_url;
  try {
    const url = new URL(raw.startsWith("/v1/public/") ? "/release" + raw : raw, origin);
    const path = PREFIX + "/artifacts/" + artifact.id + "/download";
    const named = url.pathname.startsWith(path + "/") &&
      decodeURIComponent(url.pathname.slice(path.length + 1)) === artifact.filename;
    if (url.origin !== origin || url.username || url.password || url.search || url.hash ||
        (url.pathname !== path && !named)) throw invalid();
    return url;
  } catch { throw invalid(); }
}
export function externalReleaseURL(input: unknown): string {
  if (typeof input !== "string") throw Error("UPDATE_INVALID_URL");
  try {
    const url = new URL(input);
    if (url.protocol !== "https:" || url.username || url.password) throw Error();
    return url.href;
  } catch { throw Error("UPDATE_INVALID_URL"); }
}
type Options = {
  origin: () => string;
  version: string;
  build: number;
  platform: Platform;
  arch: string;
  tempRoot: string;
  agent?: (url: URL) => Promise<Agent | undefined>;
  progress?: (progress: DownloadProgress) => void;
  openPath: (path: string) => Promise<string>;
  openExternal: (url: string) => Promise<void>;
};
export class DesktopUpdater {
  private checkController?: AbortController;
  private checkFlight?: Promise<CheckResult>;
  private downloadController?: AbortController;
  private downloadSettled?: Promise<void>;
  private selected?: { origin: string; artifact: Artifact };
  private verified = new Map<string, Artifact>();

  constructor(private readonly options: Options) {}
  private async request(url: URL, signal: AbortSignal, accept: string): Promise<IncomingMessage> {
    signal.throwIfAborted();
    // Resolve system proxy under the same deadline as the request.
    let onAbort: (() => void) | undefined;
    const agent = await Promise.race([
      this.options.agent?.(url),
      new Promise<never>((_, reject) => {
        onAbort = () => reject(signal.reason);
        signal.addEventListener("abort", onAbort, { once: true });
      }),
    ]).finally(() => { if (onAbort) signal.removeEventListener("abort", onAbort); });
    signal.throwIfAborted();
    return new Promise((resolve, reject) => {
      // Node HTTP is independent of Chromium cookies and login sessions.
      // Do not follow redirects, and never forward renderer headers.
      const req = (url.protocol === "https:" ? httpsRequest : httpRequest)(url, {
        method: "GET", signal, agent, headers: { Accept: accept, "Accept-Encoding": "identity" },
      }, resolve);
      req.once("error", reject);
      req.setTimeout(30_000, () => req.destroy(Error("UPDATE_TIMEOUT")));
      req.end();
    });
  }
  checkForUpdates(): Promise<CheckResult> {
    if (this.checkFlight) return this.checkFlight;
    const controller = this.checkController = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 15_000);
    this.checkFlight = this.check(controller.signal).catch(error => {
      if (controller.signal.aborted) throw Error("UPDATE_TIMEOUT");
      if (error instanceof Error && /^UPDATE_/.test(error.message)) throw error;
      throw Error("UPDATE_NETWORK");
    }).finally(() => {
      clearTimeout(timeout); this.checkController = undefined; this.checkFlight = undefined;
    });
    return this.checkFlight;
  }
  private async check(signal: AbortSignal): Promise<CheckResult> {
    const { version, build, platform, arch } = this.options;
    if (arch !== "arm64" && arch !== "x64") throw Error("UPDATE_UNSUPPORTED");
    const origin = this.options.origin();
    const url = new URL(PREFIX + "/check", origin);
    url.search = new URLSearchParams({ platform, arch, channel: "stable", current_version: version, current_build: String(build) }).toString();
    const response = await this.request(url, signal, "application/json");
    if (response.statusCode !== 200) {
      response.destroy();
      throw Error(response.statusCode === 404 ? "UPDATE_UNAVAILABLE" : "UPDATE_NETWORK");
    }
    const chunks: Buffer[] = [];
    let size = 0;
    for await (const chunk of response) {
      size += chunk.length;
      if (size > 2 * 1024 * 1024) { response.destroy(); throw Error("UPDATE_INVALID_RESPONSE"); }
      chunks.push(chunk);
    }
    let result: Omit<CheckResult, "artifact">;
    try {
      result = JSON.parse(Buffer.concat(chunks).toString("utf8"));
      if (!result || typeof result.current_version !== "string" || typeof result.has_update !== "boolean" ||
          typeof result.force_update !== "boolean" || (result.has_update && !result.latest) ||
          (result.force_update && !result.has_update) ||
          (result.latest !== null && (!result.latest || typeof result.latest.version !== "string" ||
            typeof result.latest.release_notes !== "string" || !Array.isArray(result.latest.artifacts) ||
            result.latest.platform !== platform || !compatible(result.latest.arch, arch)))) throw Error();
    } catch { throw Error("UPDATE_INVALID_RESPONSE"); }
    let artifact: Artifact | null = null;
    if (result.has_update && result.latest) {
      const candidates = result.latest.artifacts.filter(a => {
        try { artifactURL(origin, a); return true; } catch { return false; }
      });
      artifact = selectArtifact({ ...result.latest, artifacts: candidates }, platform, arch);
    }
    // Retain the fingerprint from the anonymous release response, not from IPC.
    this.selected = artifact ? { origin, artifact: { ...artifact } } : undefined;
    return { ...result, artifact };
  }
  async downloadUpdate(input: unknown): Promise<{ filePath: string }> {
    const selected = this.selected;
    if (!selected || selected.origin !== this.options.origin() ||
        !input || typeof input !== "object" ||
        (input as Artifact).id !== selected.artifact.id ||
        (input as Artifact).sha256 !== selected.artifact.sha256 ||
        (input as Artifact).filename !== selected.artifact.filename ||
        (input as Artifact).download_url !== selected.artifact.download_url) throw Error("UPDATE_INVALID_ARTIFACT");
    if (this.downloadController) throw Error("UPDATE_BUSY");
    const artifact = selected.artifact;
    const url = artifactURL(selected.origin, artifact);
    const controller = this.downloadController = new AbortController();
    const signal = controller.signal;
    let settle!: () => void;
    this.downloadSettled = new Promise(resolve => { settle = resolve; });
    let directory: string | undefined;
    let complete = false;
    try {
      directory = await mkdtemp(join(this.options.tempRoot, "paico-update-"));
      const partial = join(directory, ".download.part");
      const filePath = join(directory, artifact.filename);
      const response = await this.request(url, signal, "application/octet-stream");
      if (response.statusCode !== 200) { response.destroy(); throw Error("UPDATE_DOWNLOAD_FAILED"); }
      const hash = createHash("sha256");
      let received = 0;
      let last = 0;
      const emit = (verifying = false) => this.options.progress?.({
        received, total: artifact.size_bytes, percent: Math.min(100, Math.floor(received / artifact.size_bytes * 100)), verifying,
      });
      emit();
      await pipeline(response, new Transform({
        transform(chunk, _encoding, next) {
          received += chunk.length;
          if (received > artifact.size_bytes) return next(Error("UPDATE_INTEGRITY"));
          hash.update(chunk);
          if (Date.now() - last >= 100) { last = Date.now(); emit(); }
          next(null, chunk);
        },
      }), createWriteStream(partial, { flags: "wx", mode: 0o600 }), { signal });
      emit(true);
      if (received !== artifact.size_bytes || hash.digest("hex") !== artifact.sha256) throw Error("UPDATE_INTEGRITY");
      signal.throwIfAborted();
      if (artifact.kind === "appimage") await chmod(partial, 0o700);
      await rename(partial, filePath);
      signal.throwIfAborted();
      this.verified.set(filePath, artifact);
      complete = true;
      return { filePath };
    } catch (error) {
      if (signal.aborted) throw Error("UPDATE_CANCELLED");
      if (error instanceof Error && /^UPDATE_/.test(error.message)) throw error;
      throw Error("UPDATE_DOWNLOAD_FAILED");
    } finally {
      try { if (!complete && directory) await rm(directory, { recursive: true, force: true }); }
      finally { this.downloadController = undefined; this.downloadSettled = undefined; settle(); }
    }
  }
  cancelDownload() { this.downloadController?.abort(); }
  async dispose() {
    this.checkController?.abort();
    this.cancelDownload();
    // Do not exit the process before the canceled stream removes its partial.
    await Promise.allSettled([this.checkFlight, this.downloadSettled]);
  }
  async openDownloadedUpdate(input: unknown) {
    if (typeof input !== "string") throw Error("UPDATE_INVALID_ARTIFACT");
    const artifact = this.verified.get(input);
    if (!artifact) throw Error("UPDATE_INVALID_ARTIFACT");
    // The file must still match the checked release when installation is requested.
    try {
      const stat = await lstat(input);
      if (!stat.isFile() || stat.size !== artifact.size_bytes) throw Error("UPDATE_INTEGRITY");
      const hash = createHash("sha256");
      for await (const chunk of createReadStream(input)) hash.update(chunk);
      if (hash.digest("hex") !== artifact.sha256) throw Error("UPDATE_INTEGRITY");
    } catch { throw Error("UPDATE_INTEGRITY"); }
    try {
      if (await this.options.openPath(input)) throw Error();
    } catch { throw Error("UPDATE_OPEN_FAILED"); }
  }
  openExternalReleaseUrl(input: unknown) {
    return this.options.openExternal(externalReleaseURL(input));
  }
}
