import { desktop } from "../desktop";
import { decodeHosts, hostDomains, type HostSnapshot } from "./hostSnapshot";
import type { WorkspaceEvent } from "./notifications";

const ordinary = new Set(["session.updated","message.created","task.updated","worker.updated","question.updated",
  "notice.ready","notice.closed","notification.created","notification.updated","toast","memory.save.status",
  "chat.stream.start","chat.stream.delta","chat.stream.snapshot","chat.stream.end",
  "transfer.completed","transfer.failed","transfer.updated","schedule.updated","attachment.updated",
  "connector.updated","item.updated","collaboration.updated","token_usage.updated","cloud_storage.updated"]);
const hostEvents = new Set(["node.registered","node.updated","node.deleted","node.agent.updated",
  "bot.created","bot.updated","bot.deleted","profile.updated"]);

export type MemoryLease = {
  bot: string; node: string; epoch: number; revision: string; generation: number; signal: AbortSignal;
};
type PaiPresence = {host:string; epoch:number; status:"online"|"offline"|"unavailable"};
let nextRead = 0, nextSession = 0;

// One instance per authenticated service session. Replace it on account change.
// A generation fence is necessary even when the new opaque cursor is identical.
export class HostSync {
  readonly session = ++nextSession;
  private current?: HostSnapshot;
  private presence = new Map<string,PaiPresence>();
  private sequence = 0;
  private connected = false;
  private suspended = false;
  private dirty = true;
  private refreshingNodes = false;
  private full = false;
  private reads = new Map<string,{controller: AbortController; generation: number}>();

  private listeners = new Set<() => void>();
  observe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  // Display only. Never derive command or memory permissions from this getter.
  get snapshot() { return this.current; }
  get requiresFull() { return this.full; }
  // Node events do not undo the last confirmed display. Commands and memory
  // still require a fresh grant, even when the cursor or revision repeats.
  get deviceDisplay() { return this.connected && !this.dirty ? this.current : undefined; }
  get confirmed() { return this.refreshingNodes ? undefined : this.deviceDisplay; }

  // Display only. A snapshot can arrive before the notification stream is ready.
  paiPresence(id:string, host:string) {
    const pai = this.presence.get(id);
    return pai?.host === host ? pai.status : undefined;
  }

  private retire(bot?: string) {
    for (const [key,read] of this.reads) {
      if (bot && key !== bot) continue;
      this.reads.delete(key);
      read.controller.abort();
    }
  }

  invalidate(full = false, nodesOnly = false) {
    this.sequence++;
    this.refreshingNodes = nodesOnly;
    if (!nodesOnly) this.dirty = true;
    this.full ||= full;
    this.retire();
    this.listeners.forEach(notify => notify());
  }

  connection(ready: boolean) {
    this.connected = ready && !this.suspended;
    this.invalidate();
  }

  revoke() {
    this.current = undefined;
    this.presence.clear();
    this.invalidate(true);
  }

  reset = () => {
    this.connected = false;
    this.revoke();
  };

  watchLifecycle(signal: AbortSignal) {
    const stop = () => this.connection(false);
    const hidden = () => { if (document.hidden) stop(); };
    const offWindow = desktop?.onWindowHidden?.(stop);
    const offPower = desktop?.onViewChange?.(awake => {
      this.suspended = !awake;
      stop();
      if(awake)window.dispatchEvent(new Event("paico:host-resume"));
    });
    const events = ["pagehide","offline"];
    window.addEventListener("skiff:auth-cleared",this.reset);
    window.addEventListener("skiff:auth-restored",this.reset);
    for (const key of events) window.addEventListener(key,stop);
    document.addEventListener("visibilitychange",hidden);
    document.addEventListener("freeze",stop);
    const close = () => {
      stop();
      window.removeEventListener("skiff:auth-cleared",this.reset);
      window.removeEventListener("skiff:auth-restored",this.reset);
      for (const key of events) window.removeEventListener(key,stop);
      document.removeEventListener("visibilitychange",hidden);
      document.removeEventListener("freeze",stop);
      offWindow?.();
      offPower?.();
    };
    if (signal.aborted) close();
    else signal.addEventListener("abort",close,{once:true});
  }

  event({type,resource_id}: Pick<WorkspaceEvent,"type" | "resource_id">) {
    if (type === "bot.memory.changed") {
      this.retire(resource_id);
      if(this.current)this.current={...this.current};
      this.listeners.forEach(notify => notify());
    }
    else if (type==="node.deleted" && this.current?.nodes.some(n=>n.node_id===resource_id)) {
      this.revoke();
    }
    else if (hostEvents.has(type)) this.invalidate(type==="bot.created" && !this.current?.onboarding.first_bot_id,
      type==="node.updated" || type==="node.agent.updated" || type==="node.registered");
    else if (!ordinary.has(type)) this.invalidate(true);
  }

  begin(domains: string[] = []) {
    const before = this.current;
    const sequence = ++this.sequence;
    const force = this.dirty || this.refreshingNodes || domains.some(d => hostDomains.includes(d));
    const current = () => sequence === this.sequence && before?.cursor === this.current?.cursor;
    return {
      domains: force ? [...new Set([...domains,...hostDomains])] : domains,
      decode: (raw: unknown, delta: boolean) => decodeHosts(raw,before,delta,force),
      publish: (result: HostSnapshot) => {
        if (!current()) throw new DOMException("Stale host response","AbortError");
        this.sequence++;
        this.current = result;
        this.dirty = this.refreshingNodes = this.full = false;
        for (const id of this.reads.keys()) {
          const a = before && readable(before,id), b = readable(result,id);
          if (!a || !b || a.epoch !== b.epoch || a.node !== b.node || a.revision !== b.revision) this.retire(id);
        }
        const presence = new Map<string,PaiPresence>();
        for (const bot of result.bots) {
          const last = this.presence.get(bot.id);
          if (this.connected) presence.set(bot.id, {host:bot.host_node_id,epoch:bot.host_epoch,
            status:!bot.host_online ? "offline" : bot.online ? "online" : "unavailable"});
          else if (last?.epoch === bot.host_epoch && last.host === bot.host_node_id) presence.set(bot.id,last);
        }
        this.presence = presence;
        this.listeners.forEach(notify => notify());
      },
    };
  }

  memory(bot: string): MemoryLease | undefined {
    const state = this.confirmed;
    const target = state && readable(state,bot);
    if (!target) return;
    let read = this.reads.get(bot);
    if (!read) this.reads.set(bot,read = {controller:new AbortController(),generation:++nextRead});
    return {...target,bot,generation:read.generation,signal:read.controller.signal};
  }
}

function readable(state: HostSnapshot, id: string) {
  const bot = state.bots.find(b => b.id === id);
  if (!bot?.host_online || !["ready","agent_unavailable","model_unavailable"].includes(bot.availability)) return;
  const node = state.nodes.find(n => n.node_id === bot.host_node_id);
  if (node?.online && node.capabilities.memory_read && node.host_revision)
    return {node:node.node_id,epoch:bot.host_epoch,revision:node.host_revision};
}
