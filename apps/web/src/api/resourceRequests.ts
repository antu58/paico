import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import { authorizedFetch } from "./auth";
import { validResourceId, parseResourceCard, type ResourceCard, type ResourceFile, type ResourceVersion } from "./messageResources";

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

export async function readResourceBytes(response: Response, limit: number, signal: AbortSignal) {
  const reader = response.body?.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  if (reader) {
    try {
      while (true) {
        signal.throwIfAborted();
        const {done, value} = await reader.read();
        if (done) break;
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
  async function request(id: string, path: string, signal: AbortSignal, rev?: number) {
    check(signal);
    const url = base.replace(/\/$/, "") + "/api/v1/message-resources/" + segment(id) + path;
    const response = await authorizedFetch(url, {
      signal, credentials: "omit", redirect: "error", cache: "no-store", referrerPolicy: "no-referrer",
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
  return {
    current,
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
