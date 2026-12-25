import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { authorizedFetch } from "./auth";
import { previewKind, validResourceId, parseResourceCard, type ResourceCard, type ResourceFile, type ResourceVersion } from "./messageResources";

export type ResourceEntry = ResourceFile | ResourceVersion;
export type Transfer = Extract<ResourceCard, {kind: "transfer"}>;
export type Action = "confirm" | "cancel" | "retry";
export type ResourceClient = ReturnType<typeof createResourceClient>;
export const previewLimit = 1024 ** 2;

export function actions(card: Transfer): Action[] {
  if (card.status === "pending") return card.items.some(item => item.status === "pending") ? ["confirm", "cancel"] : ["cancel"];
  if (card.status === "running") return ["cancel"];
  return ["failed", "partial", "canceled"].includes(card.status) && card.items.some(item =>
    item.retryable === true && (item.status === "failed" || item.status === "canceled") &&
    !["SOURCE_RETAINED", "DELIVERY_UNKNOWN"].includes(item.error_code ?? "")) ? ["retry"] : [];
}

function segment(id: string) {
  if (!validResourceId(id)) throw Error("NOT_FOUND");
  return encodeURIComponent(id);
}

export async function readResourceBytes(response: Response, limit: number, signal: AbortSignal, prefix = false) {
  const reader = response.body?.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  if (reader) {
    try {
      while (true) {
        signal.throwIfAborted();
        const {done, value} = await reader.read();
        if (done) break;
        if (prefix && size + value.length >= limit) {
          chunks.push(value.subarray(0,limit-size));
          size = limit;
          break;
        }
        size += value.length;
        if (size > limit) throw Error("TOO_LARGE");
        chunks.push(value);
      }
    } finally {
      await reader.cancel().catch(() => {});
    }
  }
  const bytes = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
  return bytes;
}

export function createResourceClient(base: string, current: () => boolean, digests?:ReadonlyMap<string,string>) {
  const check = (signal: AbortSignal) => {
    signal.throwIfAborted();
    if (!current()) throw new DOMException("Account changed", "AbortError");
  };
  async function request(id: string, path: string, signal: AbortSignal, rev?: number, range?: string) {
    check(signal);
    const url = base.replace(/\/$/, "") + "/api/v1/message-resources/" + segment(id) + path;
    const response = await authorizedFetch(url, {
      signal, credentials: "omit", redirect: "error", cache: "no-store", referrerPolicy: "no-referrer",
      ...(range && {headers:{Range:range}}),
      ...(rev === undefined ? {} : {
        method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({rev}),
      }),
    }, rev === undefined);
    check(signal);
    return response;
  }
  async function json(response: Response, signal: AbortSignal, refreshConflict = false) {
    const bytes = await readResourceBytes(response, response.ok ? 4 * previewLimit : 65536, signal);
    check(signal);
    let body;
    try { body = JSON.parse(new TextDecoder().decode(bytes)); }
    catch { throw Error("INTERRUPTED"); }
    if (!response.ok && !refreshConflict) throw Error(typeof body?.code === "string" ? body.code : "");
    return body;
  }
  async function readPreview(id:string, file:ResourceFile, signal:AbortSignal, range?:string) {
    if (file.size_bytes > 512 * previewLimit) throw Error("TOO_LARGE");
    const response = await request(id, "/files/" + segment(file.id) + "?preview=1", signal, undefined, range);
    if (response.status===401 || response.status===403) {
      await response.body?.cancel();
      throw Error("ACCESS_REVOKED");
    }
    if (!response.ok) await json(response,signal);
    return {response,type:response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase() ?? ""};
  }
  return {
    current,
    async files(id:string, rev:number, signal:AbortSignal) {
      const next = parseResourceCard(await json(await request(id,"",signal),signal),id);
      if (next?.kind !== "files" || next.rev < rev) throw Error("CONFLICT");
      return next;
    },
    async range(id:string, file:ResourceFile, start:number, end:number, signal:AbortSignal) {
      const kind = previewKind(file);
      if (kind !== "video" && kind !== "pdf") throw Error("UNSUPPORTED");
      if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end) || start < 0 || end < start || end >= file.size_bytes)
        throw Error("INTERRUPTED");
      const {response,type} = await readPreview(id,file,signal,`bytes=${start}-${end}`);
      const length = end-start+1;
      if (response.status !== 206 || response.headers.get("Accept-Ranges") !== "bytes" ||
          response.headers.get("Content-Range") !== `bytes ${start}-${end}/${file.size_bytes}` ||
          Number(response.headers.get("Content-Length")) !== length ||
          !(kind === "pdf" ? type === "application/pdf" : /^video\/(mp4|quicktime|webm)$/.test(type))) {
        await response.body?.cancel();
        throw Error("INTERRUPTED");
      }
      const bytes = await readResourceBytes(response,length,signal);
      check(signal);
      if (bytes.length !== length) throw Error("INTERRUPTED");
      return {bytes,type};
    },
    async preview(id:string,file:ResourceFile,signal:AbortSignal):Promise<{image?:Blob;text?:string;truncated:boolean}> {
      const kind = previewKind(file);
      if (kind !== "text" && kind !== "markdown" && kind !== "image") throw Error("UNSUPPORTED");
      const {response,type} = await readPreview(id,file,signal);
      const image = kind === "image";
      if (response.status !== 200 || (image ? !/^image\/(png|jpeg|webp|gif|bmp|heic|heif|avif)$/.test(type) : type !== "text/plain")) {
        await response.body?.cancel();
        throw Error("UNSUPPORTED");
      }
      const bytes = await readResourceBytes(response,image ? file.size_bytes : previewLimit,signal,!image);
      check(signal);
      if (image) {
        if (bytes.length !== file.size_bytes) throw Error("INTERRUPTED");
        return {image:new Blob([bytes],{type}),truncated:false};
      }
      const truncated = file.size_bytes > previewLimit || response.headers.get("X-Preview-Truncated")?.toLowerCase() === "true";
      const text = new TextDecoder().decode(bytes,{stream:truncated});
      return {text,truncated};
    },
    async transfer(card: Transfer, action: Action, signal: AbortSignal) {
      if (!actions(card).includes(action)) throw Error("CONFLICT");
      let response = await request(card.id, "/" + action, signal, card.rev);
      let conflict: string | undefined;
      if (response.status === 409) {
        const error = await json(response, signal, true).catch(()=>null);
        conflict = typeof error?.code === "string" ? error.code : "CONFLICT";
        response = await request(card.id, "", signal);
      }
      const next = parseResourceCard(await json(response, signal), card.id);
      if (next?.kind !== "transfer" || next.rev <= card.rev) throw Error(conflict || "CONFLICT");
      return {next, conflict};
    },
    async bytes(id: string, file: ResourceEntry, signal: AbortSignal) {
      const path = "id" in file ? "/files/" + segment(file.id) : "/versions/" + segment(String(file.version));
      const hash = "version" in file && digests?.get(id+"/"+file.version);
      const response = await request(id, path, signal);
      if (!response.ok) await json(response, signal);
      const length = response.headers.get("Content-Length");
      if (response.status !== 200 || (length !== null && !response.headers.has("Content-Encoding") && Number(length) !== file.size_bytes)) {
        await response.body?.cancel();
        throw Error("INTERRUPTED");
      }
      const bytes = await readResourceBytes(response, file.size_bytes, signal);
      check(signal);
      if (bytes.length !== file.size_bytes || hash && bytesToHex(sha256(bytes))!==hash) throw Error("INTERRUPTED");
      return bytes;
    },
  };
}
