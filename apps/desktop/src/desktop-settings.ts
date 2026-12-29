import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, renameSync, writeFileSync, realpathSync, statSync } from "node:fs";
import { dirname, isAbsolute, relative, resolve, sep } from "node:path";

export function readDesktopSettings(path: string): Record<string, unknown> {
  try {
    const value = JSON.parse(readFileSync(path, "utf8"));
    return value && typeof value === "object" && !Array.isArray(value) ? value : {};
  } catch { return {}; }
}

export function patchDesktopSettings(path: string, patch: Record<string, unknown>) {
  mkdirSync(dirname(path), {recursive:true, mode:0o700});
  writeFileSync(path+".tmp", JSON.stringify({...readDesktopSettings(path), ...patch}), {mode:0o600});
  renameSync(path+".tmp", path);
}

// Renderer origins use ephemeral ports. Keep the one-time preference with the
// local desktop profile, independent of runner availability and sign-out.
export function claimSetupHint(path:string, gateway:string, node:string, user:unknown, mode?:"check"):boolean {
  if (typeof user !== "string" || !user || user.length > 128) return false;
  const id = createHash("sha256").update(JSON.stringify([gateway,node,user])).digest("hex");
  const seen = readDesktopSettings(path).setupHints;
  const ids = Array.isArray(seen) ? seen : [];
  if (ids.includes(id)) return false;
  if (mode !== "check") patchDesktopSettings(path, {setupHints:[...ids,id]});
  return true;
}

export function receiveDirectory(path: string, downloads: string): string {
  const value=readDesktopSettings(path).receiveDir;
  return typeof value==="string" && isAbsolute(value) && !value.includes("\0") ? resolve(value) : downloads;
}

export function revealableFile(directory:string, candidate:unknown): string {
  if(typeof candidate!=="string" || !isAbsolute(candidate)) throw Error("Invalid received file path");
  const root=realpathSync(directory), file=realpathSync(candidate), rel=relative(root,file);
  if(!rel || rel===".." || rel.startsWith(".."+sep) || isAbsolute(rel) || !statSync(file).isFile())
    throw Error("文件不在当前接收目录内");
  return file;
}
