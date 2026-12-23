import { authorizedFetch, authGeneration } from "./auth";
import type { MemoryLease } from "./hostSync";

export type ReadHostMemory = (lease: MemoryLease, signal: AbortSignal, entry?: string) => Promise<string>;

export async function readHostMemory(base: string, lease: MemoryLease, cancel: AbortSignal, entry?: string): Promise<string> {
  const signal = AbortSignal.any([lease.signal,cancel]);
  const generation = authGeneration();
  signal.throwIfAborted();
  const hex = /^[a-f0-9]{32}$/;
  if (!hex.test(lease.bot) || (entry !== undefined && !hex.test(entry) && !/^m_[a-f0-9]{6,16}$/.test(entry))) throw Error("Invalid memory ID");
  const path = "/api/v1/bots/" + lease.bot + "/memory" + (entry ? "?entry_id=" + entry : "");
  const response = await authorizedFetch(base.replace(/\/$/,"") + path, {
    cache:"no-store", redirect:"error", signal, headers:{Accept:"application/json"},
  });
  if (response.status !== 200) throw Error("Memory unavailable");
  const data = await response.json();
  signal.throwIfAborted();
  if (generation !== authGeneration() || data?.host_node_id !== lease.node ||
      data.host_epoch !== lease.epoch || data.host_revision !== lease.revision) throw Error("Memory scope changed");
  const entries = data.entries;
  const body = entry ? (Array.isArray(entries) && entries.length === 1 &&
    entries[0]?.entry_id === entry ? entries[0].body : undefined) : data.content;
  if (typeof body !== "string") throw Error("Invalid memory response");
  return body;
}
