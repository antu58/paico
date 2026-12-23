import { createHash } from "node:crypto";
import { mkdtemp, open, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { pipeline } from "node:stream/promises";
import { patchDesktopSettings, readDesktopSettings } from "./desktop-settings";
import { installArchive, type Build, type InstallTarget } from "./app-install";
import type { UpdateState } from "../../web/src/update-state";

type Artifact = { filename: string; arch: string; size_bytes: number; sha256: string; download_url: string };
type Latest = Build & { release_id: string; channel: string; release_notes?: string; artifacts: Artifact[] };
type ReleaseCheck = { has_update: boolean; force_update: boolean; latest?: Latest };
type Check = { origin: string; beta: boolean; explicit: boolean; result?: Promise<UpdateState["release"] | "current"> };
type Request = (url: string, init: RequestInit) => Promise<Response>;
const options = { redirect: "error", credentials: "omit", cache: "no-store" } as const;

export function newer(current: Build, next: Build) {
  if (!Number.isSafeInteger(next.build_number) || next.build_number < 0 || typeof next.version !== "string" ||
      !/^\d+\.\d+\.\d+$/.test(next.version)) return false;
  const installed = current.version.split(".").map(Number);
  for (const [index, part] of next.version.split(".").entries()) {
    if (+part !== installed[index]) return +part > installed[index];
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

export async function download(artifact: Artifact, gateway: string, request: Request, zip: string, progress: (percent: number) => void) {
  const url = downloadURL(artifact.download_url, gateway);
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
  manualVersion?: string;

  constructor(private config: {
    gateway: () => string; settings: string; platform: "macos" | "windows"; arch: string; current: Build;
    target: InstallTarget; drain?: () => Promise<boolean>; request: Request; publish: (state: UpdateState) => void;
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

  get busy() { return ["downloading", "verifying", "draining", "installing"].includes(this.state.status); }

  async remote(connected: () => boolean) {
    if (this.busy || !this.config.target.packaged) return "failed";
    const result = await this.check(true);
    if (!connected() || !result) return "failed";
    if (result === "current") return result;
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

  private async fetchRelease(check: Check) {
    const { current, gateway, platform, arch, request, settings, notify } = this.config;
    const { origin, beta } = check;
    this.manualVersion = undefined;
    const channel = beta ? "beta" : "stable";
    const query = new URLSearchParams({ platform, arch, channel, current_version: current.version, current_build: String(current.build_number) });
    if (origin !== this.state.origin) {
      this.candidate = undefined;
      this.set({ origin, required: false, beta, status: "checking" });
    } else if (!this.state.release) this.set({ beta, status: "checking" });
    try {
      if (!origin.startsWith("https://") || new URL(origin).origin !== origin) return;
      const response = await request(`${origin}/release/v1/public/apps/paico/check?${query}`, { ...options, signal: AbortSignal.timeout(15000) });
      if (response.redirected || check !== this.checking || origin !== gateway()) return;
      if (response.status === 426) {
        this.candidate = undefined;
        this.set({ beta, status: "idle", required: true });
        return;
      }
      if (!response.ok) return;
      const { has_update, force_update, latest } = await response.json() as ReleaseCheck;
      if (check !== this.checking || origin !== gateway()) return;
      const prefs = readDesktopSettings(settings);
      if (has_update !== true || !latest || latest.channel !== channel || !latest.release_id || !newer(current, latest) ||
          (!check.explicit && prefs.dismissedUpdate === latest.release_id && !force_update && !this.state.required)) {
        this.candidate = undefined;
        this.set({ beta, status: "idle" });
        return has_update === false && !force_update ? "current" as const : undefined;
      }
      if (force_update === true) {
        this.candidate = undefined;
        this.set({ beta, required: true, status: "checking" });
      }
      const files = (Array.isArray(latest.artifacts) ? latest.artifacts : []).filter(file => /\.zip$/i.test(file.filename));
      const artifact = files.find(file => file.arch === arch) ?? files.find(file => file.arch === "universal");
      const label = `${latest.version} (${latest.build_number})`;
      if (!artifact) {
        // A published build may have only a standalone installer for this platform.
        this.candidate = undefined;
        this.manualVersion = label;
        this.set({ beta, status: "idle" });
        return;
      }
      const download_url = downloadURL(artifact.download_url, origin);
      const release = { id: latest.release_id, label, forced: force_update === true,
        notes: latest.release_notes?.trim().slice(0, 240) || "" };
      this.candidate = { build: latest, artifact: { ...artifact, download_url } };
      this.set({ beta, release, status: "available" });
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
    if (this.busy || this.state.required || !this.state.release || id !== this.state.release.id) return;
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
