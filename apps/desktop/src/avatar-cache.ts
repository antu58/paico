import { createHash, randomUUID } from "node:crypto";
import { mkdirSync, readdirSync, readFileSync, renameSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const pngName = /^[a-z0-9]+(?:-[a-z0-9]+)*-([a-f0-9]{64})\.png$/;
const webpName = /^[A-Z][0-9]+-([a-f0-9]{64})\.webp$/;
const maxAvatarBytes = 262144;
const maxUserAvatarBytes = 524288;
const userIdPattern = /^[A-Za-z0-9_-]{1,128}$/;
const sha256Pattern = /^[a-f0-9]{64}$/;
const pngMagic = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
function validName(filename: unknown): filename is string {
  return typeof filename === "string" && filename.length <= 255 && (pngName.exec(filename)?.[0] === filename || webpName.exec(filename)?.[0] === filename);
}
function matches(filename: string, bytes: Buffer): boolean {
  const png = pngName.exec(filename), match = png || webpName.exec(filename);
  if (!match || bytes.length > maxAvatarBytes) return false;
  const magic = png ? bytes.subarray(0, 8).equals(pngMagic) :
    bytes.length >= 12 && bytes.toString("ascii", 0, 4) === "RIFF" && bytes.toString("ascii", 8, 12) === "WEBP";
  return magic && createHash("sha256").update(bytes).digest("hex") === match[1];
}
function validUserId(userId: unknown): userId is string {
  return typeof userId === "string" && userIdPattern.test(userId);
}
function validSha256(sha256: unknown): sha256 is string {
  return typeof sha256 === "string" && sha256Pattern.test(sha256);
}
function matchesUserAvatar(sha256: string, bytes: Buffer): boolean {
  if (bytes.length === 0 || bytes.length > maxUserAvatarBytes) return false;
  if (bytes.length < 8 || !bytes.subarray(0, 8).equals(pngMagic)) return false;
  return createHash("sha256").update(bytes).digest("hex") === sha256;
}

// The local desktop HTTP origin uses a random port on each launch. Use a
// narrowly scoped, content-addressed disk cache instead of origin-bound Cache API.
export function readAvatarCache(root: string, filename: string): Uint8Array | null {
  if (!validName(filename)) return null;
  try {
    const bytes = readFileSync(join(root, filename));
    return matches(filename, bytes) ? new Uint8Array(bytes) : null;
  } catch { return null; }
}

export function writeAvatarCache(root: string, filename: string, input: Uint8Array): boolean {
  if (!validName(filename) ||
      !(input instanceof Uint8Array) || input.byteLength > maxAvatarBytes) return false;
  const bytes = Buffer.from(input);
  if (!matches(filename, bytes)) return false;
  const temp = join(root, randomUUID() + ".tmp");
  try {
    mkdirSync(root, { recursive: true, mode: 0o700 });
    writeFileSync(temp, bytes, { mode: 0o600, flag: "wx" });
    renameSync(temp, join(root, filename));
    return true;
  } catch {
    try { unlinkSync(temp); } catch { /* no temporary file */ }
    return false;
  }
}

export function readUserAvatarCache(root: string, userId: string, sha256: string): Uint8Array | null {
  if (!validUserId(userId) || !validSha256(sha256)) return null;
  try {
    const bytes = readFileSync(join(root, userId, sha256 + ".png"));
    return matchesUserAvatar(sha256, bytes) ? new Uint8Array(bytes) : null;
  } catch { return null; }
}

export function clearUserAvatarCache(root: string, userId?: string, keepSha256?: string | null): boolean {
  try {
    if (userId === undefined) {
      rmSync(root, { recursive: true, force: true });
      return true;
    }
    if (!validUserId(userId)) return false;
    const dir = join(root, userId);
    if (!keepSha256) {
      rmSync(dir, { recursive: true, force: true });
      return true;
    }
    if (!validSha256(keepSha256)) return false;
    const keepFile = keepSha256 + ".png";
    let entries: string[];
    try { entries = readdirSync(dir); } catch { return true; }
    for (const entry of entries) {
      if (entry !== keepFile) {
        try { rmSync(join(dir, entry), { recursive: true, force: true }); } catch { /* best effort */ }
      }
    }
    return true;
  } catch {
    return false;
  }
}

export function writeUserAvatarCache(root: string, userId: string, sha256: string, input: Uint8Array): boolean {
  if (!validUserId(userId) || !validSha256(sha256) ||
      !(input instanceof Uint8Array) || input.byteLength === 0 || input.byteLength > maxUserAvatarBytes) return false;
  const bytes = Buffer.from(input);
  if (!matchesUserAvatar(sha256, bytes)) return false;
  const dir = join(root, userId);
  const temp = join(dir, randomUUID() + ".tmp");
  try {
    mkdirSync(dir, { recursive: true, mode: 0o700 });
    writeFileSync(temp, bytes, { mode: 0o600, flag: "wx" });
    renameSync(temp, join(dir, sha256 + ".png"));
    clearUserAvatarCache(root, userId, sha256);
    return true;
  } catch {
    try { unlinkSync(temp); } catch { /* no temporary file */ }
    return false;
  }
}
