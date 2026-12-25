import { realpathSync, statSync } from "node:fs";
import { basename, posix } from "node:path";

export type LocalFileRef = {
  node_id?: string;
  device_name: string;
  name: string;
  path: string;
  size_bytes: number;
  is_directory: boolean;
};
export type ChatFileDevice = { node_id?: string; device_name: string };
export type ChatFileSelection = { local_files: LocalFileRef[]; skipped: boolean };

export const maxChatFileSelection = 10;
const controls = /\p{Cc}/u;

export function checkChatPath(value: unknown, platform = process.platform): string {
  // Reject Windows drive-relative paths, device namespaces and UNC paths:
  // this is a local-file operation and must not initiate network lookups.
  const absolute = typeof value === "string" && (platform === "win32"
    ? /^[a-z]:[\\/]/i.test(value) && !value.slice(2).includes(":")
    : posix.isAbsolute(value));
  if (!absolute || [...value].length > 2048 || controls.test(value)) throw Error("Invalid local path");
  if (platform === "win32" && value.split(/[\\/]/).some(part => /^(con|prn|aux|nul|conin\$|conout\$|com[1-9¹²³]|lpt[1-9¹²³])(?:[. ]|$)/i.test(part))) throw Error("Invalid local path");
  return value;
}

function inspectPath(value: unknown) {
  const selected = checkChatPath(value);
  const path = checkChatPath(realpathSync.native(selected));
  const stat = statSync(path);
  if (!stat.isDirectory() && !stat.isFile()) throw Error("Not a file or folder");
  const name = basename(selected);
  if (!name || name === "." || name === ".." || [...name].length > 255 || controls.test(name)) throw Error("Invalid local file name");
  return { path, name, size_bytes: stat.isDirectory() ? 0 : stat.size, is_directory: stat.isDirectory() };
}

export function revealChatPath(value: unknown, nodeId: unknown, localNodeId: string | undefined) {
  if (!localNodeId || nodeId !== localNodeId) throw Error("Not on this device");
  try {
    const {path} = inspectPath(value);
    if (path !== value) throw Error("ACCESS_REVOKED");
    return path;
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    throw Error(code === "ENOENT" || code === "ENOTDIR" ? "NOT_FOUND" : "ACCESS_REVOKED");
  }
}

export function selectChatPaths(paths: unknown, device: ChatFileDevice): ChatFileSelection {
  if (!Array.isArray(paths) || paths.length > maxChatFileSelection + 1) throw Error("Invalid file selection");
  const files = new Map<string, LocalFileRef>();
  let skipped = paths.length > maxChatFileSelection;
  for (const path of paths.slice(0, maxChatFileSelection)) {
    try {
      const meta = inspectPath(path);
      if (!files.has(meta.path)) files.set(meta.path, {...device, ...meta});
    } catch { skipped = true; }
  }
  return {local_files: [...files.values()], skipped};
}
