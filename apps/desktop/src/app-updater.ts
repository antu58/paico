import { createHash } from "node:crypto";
import { mkdtemp, open, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { pipeline } from "node:stream/promises";
import { patchDesktopSettings, readDesktopSettings } from "./desktop-settings";
import { installArchive, type Build, type InstallTarget } from "./app-install";
import type { UpdateState } from "../../web/src/update-state";

type Artifact = { id: string; kind: string; filename: string; arch: string; size_bytes: number; sha256: string; download_url: string };
type Latest = Build & { release_id: string; platform: string; arch: string; channel: "stable" | "beta"; release_notes?: string; artifacts: Artifact[] };
type ReleaseCheck = { has_update: boolean; force_update: boolean; latest?: Latest };
type Check = { origin: string; beta: boolean; explicit: boolean; result?: Promise<UpdateState["release"] | "current"> };
type Request = (url: string, init: RequestInit) => Promise<Response>;
const options = { redirect: "error", credentials: "omit", cache: "no-store" } as const;

export function newer(current: Build, next: Build) {
  if (!Number.isSafeInteger(next.build_number) || next.build_number < 0 || typeof next.version !== "string" ||
      !/^\d+\.\d+\.\d+$/.test(next.version)) return false;
  const installed = current.version.split(".").map(Number);
  const candidate = next.version.split(".").map(Number);
  if (!candidate.every(Number.isSafeInteger)) return false;
  for (const [index, part] of candidate.entries()) {
    if (part !== installed[index]) return part > installed[index];
  }
  return next.build_number > current.build_number;
}

export function downloadURL(raw: string, gateway: string) {
  if (typeof raw !== "string" || !/^(?:https:\/\/|\/(?!\/))/i.test(raw) || /[\\\s]/.test(raw)) throw Error("download");
  const url = new URL(raw, gateway);
  if (url.protocol !== "https:" || url.origin !== new URL(gateway).origin || url.username || url.password || url.hash)
    throw Error("download");
  return url.href;
}

function archiveURL(file: Artifact, origin: string) {
  if (typeof file.id !== "string" || !/^[a-f0-9]{32}$/.test(file.id)) return;
  const path = `/release/v1/public/apps/paico/artifacts/${file.id}/download`;
  if (file.download_url === path || file.download_url === origin + path) return origin + path;
}

export async function download(artifact: Artifact, gateway: string, request: Request, zip: string, progress: (percent: number) => void) {
  const url = archiveURL(artifact, gateway);
  if (!url || downloadURL(url, gateway) !== url) throw Error("download");
  if (!/^[a-f0-9]{64}$/i.test(artifact.sha256) || !Number.isSafeInteger(artifact.size_bytes) || artifact.size_bytes <= 0)
    throw Error("checksum");
  const response = await request(url, { ...options, signal: AbortSignal.timeout(30 * 60_000) });
  if (response.status !== 200 || !response.body || response.redirected) throw Error("download");
  const hash = createHash("sha256");
  let bytes = 0, last = 0;
  const file = await open(zip, "wx", 0o600);
  try {
    await pipeline(response.body, async function* (chunks) {
      for await (const chunk of chunks) {
        bytes += chunk.length;
        if (bytes > artifact.size_bytes) throw Error("checksum");
        hash.update(chunk);
        const percent = Math.floor(bytes * 100 / artifact.size_bytes);
        if (percent !== last) progress(last = percent);
        yield chunk;
      }
    }, file.createWriteStream());
    if (bytes !== artifact.size_bytes || hash.digest("hex") !== artifact.sha256.toLowerCase()) throw Error("checksum");
  } catch (error) {
    await rm(zip, { force: true });
    throw error;
  }
}

export class AppUpdater {
  state: UpdateState;
  private candidate?: { build: Build; artifact: Artifact };
  private checking?: Check;
  verifiedZip?: string;

  constructor(private config: {
    gateway: () => string; settings: string; platform: "macos" | "windows"; arch: string; current: Build;
    canInstall: Promise<boolean>; target: InstallTarget; drain?: () => Promise<boolean>; request: Request; publish: (state: UpdateState) => void;
    notify: (release: NonNullable<UpdateState["release"]>) => boolean; quit: () => void;
  }) {
    this.state = { status: "idle", beta: readDesktopSettings(config.settings).betaUpdates === true };
  }

  private set(state: UpdateState) {
    this.state = { origin: this.state.origin, required: this.state.required, ...state };
    this.config.publish(this.state);
  }

  requireUpdate() {
    if (!this.state.required) this.set({ ...this.state, required: true });
  }

  get available() { return this.state.release ?? this.state.manual; }
  get busy() { return ["downloading", "verifying", "draining", "installing"].includes(this.state.status); }

  async remote(connected: () => boolean) {
    if (this.busy || !this.config.target.packaged) return "failed";
    const result = await this.check(true);
    if (!connected() || !result) return "failed";
    if (result === "current") return result;
    if (result !== this.state.release) return "failed";
    await this.install(result.id);
    return this.state.status === "installing" ? "installing" : "failed";
  }

  async check(explicit = false) {
    if (this.busy) return;
    const origin = this.config.gateway();
    const { beta } = this.state;
    if (this.checking?.origin === origin && this.checking.beta === beta) {
      this.checking.explicit ||= explicit;
      return this.checking.result;
    }
    const check: Check = this.checking = { origin, beta, explicit };
    return check.result = this.fetchRelease(check);
  }

  private async query(origin: string, channel: Latest["channel"]) {
    const { current, platform, arch, request } = this.config;
    if (!origin.startsWith("https://") || new URL(origin).origin !== origin) throw Error("origin");
    const query = new URLSearchParams({ platform, arch, channel, current_version: current.version, current_build: String(current.build_number) });
    const response = await request(`${origin}/release/v1/public/apps/paico/check?${query}`, { ...options, signal: AbortSignal.timeout(15000) });
    if (response.redirected) throw Error("redirect");
    if (response.status === 426) return "required" as const;
    if (!response.ok) throw Error("check");
    const { has_update, force_update, latest } = await response.json() as ReleaseCheck;
    if (has_update === false && !force_update) return "current" as const;
    if (has_update !== true || !latest || latest.channel !== channel || latest.platform !== platform ||
        ![arch, "universal", "any"].includes(latest.arch) || (platform === "windows" ? arch !== "x64" : !["arm64", "x64"].includes(arch)) ||
        typeof latest.release_id !== "string" || !latest.release_id.trim() || !newer(current, latest)) throw Error("check");
    let artifact: Artifact | undefined;
    if (Array.isArray(latest.artifacts) && await this.config.canInstall) {
      for (const file of latest.artifacts) {
        if (file?.kind !== "zip" || (file.arch !== arch && !(platform === "macos" && file.arch === "universal")) ||
            typeof file.filename !== "string" || !/\.zip$/i.test(file.filename) ||
            !Number.isSafeInteger(file.size_bytes) || file.size_bytes <= 0 || typeof file.sha256 !== "string" || !/^[a-f0-9]{64}$/i.test(file.sha256)) continue;
        const download_url = archiveURL(file, origin);
        if (!download_url) continue;
        artifact = { ...file, download_url };
        if (file.arch === arch) break;
      }
    }
    return { latest, artifact, forced: force_update === true };
  }

  private async fetchRelease(check: Check) {
    const { gateway, settings, notify } = this.config;
    const { origin, beta } = check;
    this.candidate = undefined;
    this.set({ origin, required: origin === this.state.origin && this.state.required === true, beta, status: "checking" });
    try {
      // Stable first: a tie always stays on the stable channel.
      const requests = [this.query(origin, "stable")];
      if (beta) requests.push(this.query(origin, "beta"));
      const results = await Promise.all(requests.map(request => request.catch(() => undefined)));
      if (check !== this.checking || origin !== gateway()) return;
      const partial = results.includes(undefined);
      let required = this.state.required === true;
      let best;
      for (const result of results) {
        if (result === "required") required = true;
        if (!result || typeof result === "string") continue;
        required ||= result.forced;
        if (!best || newer(best.latest, result.latest)) best = result;
      }
      if (!best) {
        if (partial || required) {
          this.set({ beta, required, status: check.explicit ? "error" : "idle", error: "check" });
          return;
        }
        this.set({ beta, status: "current" });
        return "current" as const;
      }
      const { latest, artifact } = best;
      const prefs = readDesktopSettings(settings);
      if (!required && !check.explicit && prefs.dismissedUpdate === latest.release_id) {
        this.set({ beta, status: "idle" });
        return;
      }
      const release = { channel: latest.channel, label: `${latest.version} (${latest.build_number})`,
        id: latest.release_id, forced: required, notes: typeof latest.release_notes === "string" ? latest.release_notes.trim() : "" };
      if (artifact) this.candidate = { build: latest, artifact };
      this.set({ beta, required, partial, status: "available", ...(artifact ? { release } : { manual: release }) });
      const notified = Array.isArray(prefs.notifiedUpdates) ? prefs.notifiedUpdates : [];
      if (!check.explicit && !notified.includes(release.id) && notify(release))
        patchDesktopSettings(settings, { notifiedUpdates: [...notified, release.id] });
      return release;
    } catch { /* The release service is optional on self-hosted gateways. */ }
    finally {
      if (check === this.checking) {
        this.checking = undefined;
        if (this.state.status === "checking") this.set({ beta, status: "idle" });
      }
    }
  }

  setBeta(beta: boolean) {
    if (typeof beta !== "boolean" || beta === this.state.beta || this.busy || this.state.required) return;
    patchDesktopSettings(this.config.settings, { betaUpdates: beta, dismissedUpdate: undefined });
    this.candidate = undefined;
    this.set({ beta, status: "idle" });
    void this.check();
  }

  dismiss(id: string) {
    if (this.busy || this.state.required || !this.available || id !== this.available.id) return;
    patchDesktopSettings(this.config.settings, { dismissedUpdate: id });
    this.checking = undefined;
    this.candidate = undefined;
    this.set({ beta: this.state.beta, status: "idle" });
  }

  async install(id: string) {
    if (this.busy || !this.candidate || id !== this.state.release?.id) return;
    this.checking = undefined;
    const { beta, release } = this.state;
    const { artifact, build } = this.candidate;
    const { gateway, request, target, quit } = this.config;
    const progress = (percent: number) => this.set({ beta, release, status: "downloading", progress: percent });
    progress(0);
    let folder: string | undefined;
    try {
      if (this.verifiedZip) await rm(dirname(this.verifiedZip), { recursive: true, force: true });
      this.verifiedZip = undefined;
      folder = await mkdtemp(join(tmpdir(), "paico-update-"));
      const zip = join(folder, "PaiCo.zip");
      const origin = gateway();
      await download(artifact, origin, request, zip, progress);
      if (origin !== gateway()) throw Error("download");
      this.set({ beta, release, status: "verifying" });
      await installArchive(zip, build, target, async () => {
        this.set({ beta, release, status: "draining" });
        return await this.config.drain?.() ?? false;
      });
      this.set({ beta, release, status: "installing" });
      quit();
    } catch (err) {
      const reason = (err as Error).message;
      const error = reason === "checksum" || reason === "readonly" || reason === "development" || reason === "identity"
        ? reason : this.state.status === "downloading" ? "download" : "install";
      if (folder && error === "readonly") this.verifiedZip = join(folder, "PaiCo.zip");
      else if (folder) await rm(folder, { recursive: true, force: true }).catch(() => {});
      this.set({ beta, release, status: "error", error });
    }
  }
}
