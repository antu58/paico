import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { watch } from "node:fs";
import { readdir } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { patchDesktopSettings, readDesktopSettings } from "./desktop-settings";

export type FolderPermissionStatus = "unchecked" | "granted" | "denied" | "missing" | "error";
export type FolderPermissionKind = "desktop" | "documents" | "downloads" | "volume";
export type FolderPermission = {
  id: string;
  kind: FolderPermissionKind;
  name: string;
  status: FolderPermissionStatus;
};
export type FolderPermissionsResult = { supported: boolean; entries: FolderPermission[] };
export type SystemPrivacyTarget = "files_and_folders" | "full_disk_access";

const volumeRoot = "/Volumes";
type Target = Omit<FolderPermission, "status"> & { path: string; identity?: string };
type Profile = { root: string; node_id: string };
type Dependencies = {
  profile: () => Promise<Profile>;
  volumeUUID: (source: string) => Promise<string | undefined>;
  platform: NodeJS.Platform;
  home: string;
  fs: { listVolumes: (path: string) => ReturnType<typeof listVolumeEntries>; readDirectory: (path: string) => Promise<unknown> };
  mountTable: () => Promise<string>;
  openExternal: (url: string) => Promise<void>;
};

function listVolumeEntries(path: string) {
  // Only enumerate the parent; do not stat, resolve or read any mounted volume.
  return readdir(path, { withFileTypes: true });
}

export function systemPrivacyUrl(target: unknown): string {
  switch (target) {
    case "files_and_folders":
      return "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders";
    case "full_disk_access":
      return "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles";
    default:
      throw Error("Invalid system privacy settings target");
  }
}

// The OS mount table distinguishes visible mounted volumes from leftover
// directories and hidden system mounts (e.g. /Volumes/Recovery).
function visibleMounts(table: string): Map<string, string> {
  const mounts = new Map<string, string>();
  for (const line of table.split("\n")) {
    const marker = line.indexOf(" on /Volumes/");
    const optionsStart = line.lastIndexOf(" (");
    if (marker < 0 || optionsStart <= marker || !line.endsWith(")")) continue;
    const options = line.slice(optionsStart + 2, -1).split(", ");
    if (options.includes("nobrowse")) continue;
    mounts.set(line.slice(marker + 4, optionsStart), line.slice(0, marker));
  }
  return mounts;
}

// Device numbers and mount names are reusable. Query metadata only, never
// open the volume or pass its name/path to a process.
async function volumeUUID(source: string) {
  if (!/^\/dev\/disk\d+(s\d+)*$/.test(source)) return;
  const { stdout } = await promisify(execFile)("/usr/sbin/diskutil", ["info", "-plist", source], { timeout: 2000 });
  return stdout.match(/<key>VolumeUUID<\/key>\s*<string>([0-9a-f-]+)<\/string>/i)?.[1].toLowerCase();
}

export class FolderPermissions {
  private readonly deps: Dependencies;
  private pending: Promise<unknown> = Promise.resolve();

  constructor(deps: Pick<Dependencies, "openExternal" | "profile"> & Partial<Dependencies>) {
    this.deps = {
      platform: process.platform,
      volumeUUID,
      home: homedir(),
      fs: { listVolumes: listVolumeEntries, readDirectory: path => readdir(path) },
      // No shell or renderer-supplied arguments; mount with no arguments reads
      // the kernel's mount table without opening the mounted filesystems.
      mountTable: async () => (await promisify(execFile)("/sbin/mount", [], { timeout: 5000 })).stdout,
      ...deps,
    };
  }

  private async volumeIdentity(path: string, source?: string) {
    if (!source) return;
    return source.startsWith("/dev/")
      ? this.deps.volumeUUID(source).catch(() => undefined)
      : source + "\0" + path;
  }

  private async targets(): Promise<Target[]> {
    const targets: Target[] = (["Desktop", "Documents", "Downloads"] as const).map(name => {
      const kind = name.toLowerCase() as Exclude<FolderPermissionKind, "volume">;
      const path = join(this.deps.home, name);
      return { id: kind, kind, name, path, identity: path };
    });

    const [entries, table] = await Promise.all([
      this.deps.fs.listVolumes(volumeRoot).catch(error => {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
        throw error;
      }),
      this.deps.mountTable(),
    ]);
    const mounts = visibleMounts(table);
    for (const entry of entries.sort((a, b) => a.name.localeCompare(b.name))) {
      if (!entry.isDirectory() || entry.isSymbolicLink() ||
          !entry.name || entry.name === "." || entry.name === ".." || entry.name.includes("/")) continue;
      const path = join(volumeRoot, entry.name);
      const source = mounts.get(path);
      if (source === undefined) continue;
      const identity = await this.volumeIdentity(path, source);
      targets.push({ id: "volume:" + entry.name, kind: "volume", name: entry.name, path, identity });
    }
    return targets;
  }

  // Watch the parent only. A focus or mount change can refresh the list,
  // but must never initiate a TCC prompt or open a protected directory.
  observe(window: Pick<Electron.BrowserWindow, "on" | "off">, changed: () => void) {
    if (this.deps.platform !== "darwin") return () => {};
    let timer: NodeJS.Timeout | undefined;
    const refresh = () => {
      clearTimeout(timer);
      timer = setTimeout(changed, 300);
    };
    let watcher: ReturnType<typeof watch> | undefined;
    try {
      watcher = watch(volumeRoot, { persistent: false }, refresh);
      watcher.on("error", () => watcher?.close());
    } catch { /* Focus still refreshes mounts when /Volumes is unavailable. */ }
    window.on("focus", refresh);
    return () => {
      window.off("focus", refresh);
      watcher?.close();
      clearTimeout(timer);
    };
  }

  list() { return this.request(); }
  check(id: unknown) { return this.request({ id }); }

  private request(check?: { id: unknown }): Promise<FolderPermissionsResult> {
    if (this.deps.platform !== "darwin") return Promise.resolve({ supported: false, entries: [] });
    // Capture the login before queuing. A prompt can outlive its account.
    const login = this.deps.profile().catch(() => undefined);
    const result = this.pending.then(async () => {
      const owner = await login;
      if (!owner) throw Error("Login required");
      const targets = await this.targets();
      if (owner !== await this.deps.profile()) throw Error("Login changed");
      const selected = check && targets.find(target => target.id === check.id);
      if (check && !selected) throw Error("Unknown folder permission target");
      const file = join(owner.root, "folder-checks.json");
      const history = readDesktopSettings(file);
      const entries: FolderPermission[] = [];
      for (const target of targets) {
        const { id, kind, name, identity } = target;
        const key = identity && createHash("sha256").update(JSON.stringify([owner.node_id, kind, identity])).digest("hex");
        const last = key && history[key];
        const known = last === "granted" || last === "denied" || last === "missing" || last === "error";
        let status: FolderPermissionStatus = known ? last : "unchecked";
        if (target === selected) {
          status = await this.probe(target);
          if (kind === "volume") {
            const source = visibleMounts(await this.deps.mountTable()).get(target.path);
            if (!source || identity !== await this.volumeIdentity(target.path, source)) throw Error("Volume changed");
          }
          if (owner !== await this.deps.profile()) throw Error("Login changed");
          if (key && (status !== "error" || !known)) {
            try { patchDesktopSettings(file, { [key]: status }); }
            catch { throw Error("Could not save folder check"); }
          }
        }
        entries.push({ id, kind, name, status });
      }
      return { supported: true, entries };
    });
    this.pending = result.catch(() => {});
    return result;
  }

  private async probe(target: Target): Promise<FolderPermissionStatus> {
    try {
      // Deliberately discard filenames; the only result is readability.
      await this.deps.fs.readDirectory(target.path);
      return "granted";
    } catch (error) {
      switch ((error as NodeJS.ErrnoException).code) {
        case "EPERM": case "EACCES": return "denied";
        case "ENOENT": return "missing";
        default: return "error";
      }
    }
  }

  async openSystemPrivacySettings(target: unknown): Promise<void> {
    const url = systemPrivacyUrl(target);
    if (this.deps.platform !== "darwin") throw Error("Unsupported platform");
    await this.deps.openExternal(url);
  }
}
