import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";

const root = "/release/v1/public/apps/paico";
const anonymous = {cache:"no-store", credentials:"omit", redirect:"error", referrerPolicy:"no-referrer"} as const;
const platforms = new Map([
  ["macos", ["macOS", "dmg", "zip"]],
  ["windows", ["Windows", "exe", "zip"]],
  ["android", ["Android", "apk"]],
]);
type Artifact = { id:string; filename:string; arch:string; kind:string; size_bytes:number; sha256:string; download_url:string };
type Release = { release_id:string; channel:string; version:string; build_number:number; platform:string;
  arch:string; artifacts:Artifact[]; release_notes?:string };
export type Installer = { target:string; release:Release; file:Artifact };

function trusted(file:Artifact, origin:string) {
  const path = root + "/artifacts/" + file.id + "/download";
  return typeof file.id === "string" && /^[0-9a-f]{32}$/.test(file.id) && (file.download_url === path || file.download_url === origin + path)
    && typeof file.sha256 === "string" && /^[a-f0-9]{64}$/i.test(file.sha256) && Number.isSafeInteger(file.size_bytes) && file.size_bytes > 0
    && typeof file.filename === "string" && !/[/\\:\x00-\x1f\x7f]/.test(file.filename);
}

function compare(left:Release, right:Release) {
  return left.version.localeCompare(right.version,"en",{numeric:true}) ||
    left.build_number-right.build_number || Number(left.channel==="stable")-Number(right.channel==="stable");
}

// Browser installations are unknown. Keep one actual package per platform and architecture.
export function installers(releases:Release[], origin:string) {
  const choices = new Map<string,Installer>();
  for (const release of releases) {
    const {platform,arch,version,build_number,channel,artifacts} = release;
    const formats = platforms.get(platform);
    if (!formats || typeof version !== "string" || typeof release.release_id !== "string" || !release.release_id.trim() || !["stable","beta"].includes(channel) ||
        !/^\d+\.\d+\.\d+$/.test(version) || !Number.isSafeInteger(build_number) || build_number < 0 ||
        !Array.isArray(artifacts) || !["universal","any","arm64","x64"].includes(arch)) continue;
    for (const file of artifacts) {
      if (!file || !trusted(file, origin) || ![arch,"universal","any"].includes(file.arch) ||
          !formats.slice(1).includes(file.kind) || !file.filename.toLowerCase().endsWith("."+file.kind)) continue;
      const target = formats[0] + " · " + (arch === "any" ? "universal" : arch);
      const old = choices.get(target);
      if (old) {
        const order = compare(release,old.release) ||
          formats.indexOf(old.file.kind) - formats.indexOf(file.kind);
        if (order <= 0) continue;
      }
      choices.set(target, {target,release,file});
    }
  }
  // An older architecture-specific download must not hide a newer universal release.
  return [...choices.values()].filter(({release})=>{
    if (["universal","any"].includes(release.arch)) return true;
    const other = choices.get(platforms.get(release.platform)![0]+" · universal")?.release;
    return !other || compare(release,other) >= 0;
  });
}

export async function checkPackages(beta:boolean, signal:AbortSignal) {
  if (location.protocol !== "https:" && !(import.meta.env.DEV && location.hostname==="127.0.0.1")) throw Error();
  const results = await Promise.allSettled((beta ? ["stable","beta"] : ["stable"]).map(async channel=>{
    const response = await fetch(root+"/releases?channel="+channel+"&limit=1000", {
      ...anonymous,signal:AbortSignal.any([signal,AbortSignal.timeout(15000)])});
    if (!response.ok || response.redirected) throw Error();
    const {releases} = await response.json() as {releases:Release[]};
    if (!Array.isArray(releases) || releases.some(r=>r.channel!==channel)) throw Error();
    return releases;
  }));
  const releases = results.flatMap(r=>r.status==="fulfilled" ? r.value : []);
  const packages = installers(releases, location.origin);
  const partial = results.some(r=>r.status==="rejected");
  if (!packages.length && partial) throw Error();
  return {packages, partial};
}

export async function downloadPackage(file:Artifact, signal:AbortSignal, progress:(percent:number)=>void) {
  if (!trusted(file, location.origin)) throw Error();
  const response = await fetch(file.download_url, {...anonymous,signal:AbortSignal.any([signal,AbortSignal.timeout(1800000)])});
  if (response.status !== 200 || response.redirected || !response.body) throw Error();
  const reader = response.body.getReader();
  const hash = sha256.create();
  const chunks:BlobPart[] = [];
  let bytes = 0;
  for (;;) {
    const {done,value} = await reader.read();
    if (done) break;
    bytes += value.byteLength;
    if (bytes > file.size_bytes) { await reader.cancel(); throw Error(); }
    hash.update(value);
    chunks.push(value);
    signal.throwIfAborted();
    progress(Math.floor(bytes * 100 / file.size_bytes));
  }
  if (bytes !== file.size_bytes || bytesToHex(hash.digest()) !== file.sha256.toLowerCase()) throw Error();
  signal.throwIfAborted();
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob(chunks));
  link.download = file.filename;
  link.click();
  setTimeout(()=>URL.revokeObjectURL(link.href),60000);
}
