import { closeSync, constants, fstatSync, openSync, readSync, realpathSync, statSync } from "node:fs";
import { basename, extname, posix } from "node:path";

export type LocalFileRef = {
  node_id?: string;
  device_name: string;
  name: string;
  path: string;
  size_bytes: number;
  is_directory: boolean;
};
export type ChatFileDevice = { node_id?: string; device_name: string };
export type PickedImage = { name: string; mime_type: string; bytes: Uint8Array };
export type ChatFileSelection<Image> = { local_files: LocalFileRef[]; images: Image[]; skipped: boolean; image_limit: boolean };

export const maxChatFileSelection = 15; // up to 10 references and 5 image attachments
const maxImageBytes = 20 * 1024 * 1024;
const maxBatchImageBytes = 40 * 1024 * 1024;
const controls = /\p{Cc}/u;
const imageExtensions = new Set([".png", ".jpg", ".jpeg", ".webp", ".gif"]);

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
  return inspectPath(value).path;
}

function imageMimeType(header: Buffer) {
  if (header.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]))) return "image/png";
  if (header[0] === 255 && header[1] === 216 && header[2] === 255) return "image/jpeg";
  if (/^GIF8[79]a/.test(header.toString("ascii", 0, 6))) return "image/gif";
  if (header.toString("ascii", 0, 4) === "RIFF" && header.toString("ascii", 8, 12) === "WEBP") return "image/webp";
  return undefined;
}

type PathMetadata = ReturnType<typeof inspectPath>;

// Folders and non-image extensions never open a file descriptor. Candidates
// get a signature check so a renamed document cannot become an image attachment.
function inspectImage(meta: PathMetadata, includeBytes: boolean, remaining: number) {
  if (meta.is_directory || ![meta.name, meta.path].some(name => imageExtensions.has(extname(name).toLowerCase()))) return undefined;
  const fd = openSync(meta.path, constants.O_RDONLY | (constants.O_NONBLOCK ?? 0) | (constants.O_NOFOLLOW ?? 0));
  try {
    const stat = fstatSync(fd);
    if (!stat.isFile() || stat.size !== meta.size_bytes) throw Error("File changed");
    const header = Buffer.alloc(12);
    const mime = imageMimeType(header.subarray(0, readSync(fd, header, 0, header.length, 0)));
    if (!mime) return undefined;
    if (stat.size > maxImageBytes || stat.size > remaining) return "limit";
    if (!includeBytes) return { mime_type: mime };
    const bytes = new Uint8Array(stat.size);
    let read = 0;
    while (read < bytes.length) {
      const n = readSync(fd, bytes, read, bytes.length - read, read);
      if (!n) throw Error("File changed");
      read += n;
    }
    if (imageMimeType(Buffer.from(bytes.subarray(0, 12))) !== mime) throw Error("File changed");
    return { mime_type: mime, bytes };
  } finally { closeSync(fd); }
}

export function selectChatPaths(paths: unknown, device: ChatFileDevice, includeBytes: true): ChatFileSelection<PickedImage>;
export function selectChatPaths(paths: unknown, device: ChatFileDevice, includeBytes: false): ChatFileSelection<number>;
export function selectChatPaths(paths: unknown, device: ChatFileDevice, includeBytes: boolean): ChatFileSelection<PickedImage | number> {
  if (!Array.isArray(paths) || paths.length > maxChatFileSelection + 1) throw Error("Invalid file selection");
  const result: ChatFileSelection<PickedImage | number> = {local_files: [], images: [], skipped: paths.length > maxChatFileSelection, image_limit: false};
  const seen = new Set<string>();
  let imageBytes = 0;
  for (const [index, path] of paths.slice(0, maxChatFileSelection).entries()) {
    try {
      const meta = inspectPath(path);
      if (seen.has(meta.path)) continue;
      seen.add(meta.path);
      const image = inspectImage(meta, includeBytes, result.images.length >= 5 ? 0 : maxBatchImageBytes - imageBytes);
      if (image === "limit") { result.image_limit = true; continue; }
      if (image) {
        imageBytes += meta.size_bytes;
        result.images.push(includeBytes && image.bytes ? {name: meta.name, mime_type: image.mime_type, bytes: image.bytes} : index);
      } else if (result.local_files.length < 10) {
        result.local_files.push({...device, ...meta});
      } else result.skipped = true;
    } catch { result.skipped = true; }
  }
  return result;
}
