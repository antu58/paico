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
