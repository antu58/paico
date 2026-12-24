import { execFile } from "node:child_process";
import { watch } from "node:fs";
import { readdir } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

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
type Target = Omit<FolderPermission, "status"> & { path: string; identity: string };
type Dependencies = {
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

export class FolderPermissions {
  private readonly deps: Dependencies;
  private readonly results = new Map<string, { identity: string; status: FolderPermissionStatus }>();
  private pending: Promise<unknown> = Promise.resolve();

  constructor(deps: Pick<Dependencies, "openExternal"> & Partial<Dependencies>) {
    this.deps = {
      platform: process.platform,
      home: homedir(),
      fs: { listVolumes: listVolumeEntries, readDirectory: path => readdir(path) },
      // No shell or renderer-supplied arguments; mount with no arguments reads
      // the kernel's mount table without opening the mounted filesystems.
      mountTable: async () => (await promisify(execFile)("/sbin/mount", [], { timeout: 5000 })).stdout,
      ...deps,
    };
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
      targets.push({ id: "volume:" + entry.name, kind: "volume", name: entry.name, path, identity: source + "\0" + path });
    }
    const current = new Map(targets.map(target => [target.id, target.identity]));
    for (const [id, result] of this.results) {
      if (current.get(id) !== result.identity) this.results.delete(id);
    }
    return targets;
  }

  private snapshot(targets: Target[]): FolderPermissionsResult {
    return {
      supported: this.deps.platform === "darwin",
      entries: targets.map(({ id, kind, name, identity }) => {
        const cached = this.results.get(id);
        return { id, kind, name, status: cached?.identity === identity ? cached.status : "unchecked" };
      }),
    };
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

  // Main-process startup only. Renderer IPC cannot initiate a batch probe.
  startup() {
    if (this.deps.platform !== "darwin") return;
    this.pending = this.pending.then(async () => {
      for (const target of await this.targets()) await this.probe(target);
    }).catch(() => {});
  }

  async list(): Promise<FolderPermissionsResult> {
    await this.pending;
    if (this.deps.platform !== "darwin") return this.snapshot([]);
    return this.snapshot(await this.targets());
  }

  private async probe(target: Target): Promise<void> {
    let status: FolderPermissionStatus;
    try {
      // Deliberately discard filenames; the only result is readability.
      await this.deps.fs.readDirectory(target.path);
      status = "granted";
    } catch (error) {
      switch ((error as NodeJS.ErrnoException).code) {
        case "EPERM": case "EACCES": status = "denied"; break;
        case "ENOENT": status = "missing"; break;
        default: status = "error";
      }
    }
    this.results.set(target.id, { identity: target.identity, status });
  }

  check(id: unknown): Promise<FolderPermissionsResult> {
    const result = this.pending.then(async () => {
      if (this.deps.platform !== "darwin") return this.snapshot([]);
      const targets = await this.targets();
      // Resolve only a current, main-process-discovered target, never a path
      // supplied by the renderer.
      const target = targets.find(item => item.id === id);
      if (!target) throw Error("Unknown folder permission target");
      await this.probe(target);
      return this.snapshot(targets);
    });
    this.pending = result.catch(() => {});
    return result;
  }

  async openSystemPrivacySettings(target: unknown): Promise<void> {
    const url = systemPrivacyUrl(target);
    if (this.deps.platform !== "darwin") throw Error("Unsupported platform");
    await this.deps.openExternal(url);
  }
}
