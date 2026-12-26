import { shareRows, sameSnapshot } from "./workspaceSync";
import type { Node } from "./models";
import { desktop } from "../desktop";
import { decodeHosts, hostDomains, type HostSnapshot } from "./hostSnapshot";
import type { WorkspaceEvent } from "./notifications";

const ordinary = new Set(["session.updated","message.created","task.updated","worker.updated","question.updated",
  "notice.ready","notice.closed","notification.created","notification.updated","toast",
  "chat.stream.start","chat.stream.delta","chat.stream.snapshot","chat.stream.end",
  "transfer.signal","transfer.completed","transfer.failed","transfer.updated","schedule.updated","attachment.updated",
  "connector.updated","skill.updated","item.updated","collaboration.updated","cloud_storage.updated"]);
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
  constructor(readonly device?: (id:string)=>Node|undefined) {}
  projection = 0;
  usageRevision = 0;
  private reconnecting = false;
  private presented = false;
  private denied = false;
  private leases = new Map<string,number>();
  private epoch = 0;
  lease(id:string) {
    return this.confirmed?.nodes.some(n=>n.node_id===id) ? this.leases.get(id) ?? this.epoch : undefined;
  }
  private current?: HostSnapshot;
  private presence = new Map<string,PaiPresence>();
  private sequence = 0;
  private connected = false;
  private suspended = false;
  private dirty = true;
  private changes = new Map<string,number>();
  private change = 0;
  private grant?: HostSnapshot;
  private full = false;
  private reads = new Map<string,{controller: AbortController; generation: number}>();

  private listeners = new Set<() => void>();
  observe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  // Display only. Never derive command or memory permissions from this getter.
  get deviceIssue() { return this.denied ? "denied" : this.reconnecting && !this.presented ? "interrupted" : undefined; }
  get snapshot() { return this.current; }
  get requiresFull() { return this.full; }
  get deviceDisplay() { return this.presented ? this.current : undefined; }
  get live() { return this.connected && !this.dirty; }
  // A grant is a view, not a second editable snapshot. Never expose a blocked
  // device or a Pai whose host is being revalidated to command handlers.
  get confirmed() {
    const state = this.live ? this.current : undefined;
    if (!state || !this.changes.size) return state;
    return this.grant ??= {...state,
      nodes:state.nodes.filter(n=>!this.changes.has("n:"+n.node_id)),
      bots:state.bots.filter(b=>!this.changes.has("b:"+b.id) && !this.changes.has("n:"+b.host_node_id))};
  }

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

  invalidate(full = false) {
    this.sequence++;
    this.epoch=++this.change;
    this.leases.clear();
    this.grant = undefined;
    this.dirty = true;
    this.full ||= full;
    this.retire();
    this.listeners.forEach(notify => notify());
  }

  connection(ready: boolean, interrupted=false) {
    this.reconnecting = interrupted || ready && this.reconnecting;
    this.connected = ready && !this.suspended;
    if (this.connected) this.usageRevision++;
    this.invalidate();
  }

  revoke(denied = true) {
    this.denied = denied;
    this.current = undefined;
    this.presented = false;
    this.reconnecting = false;
    this.presence.clear();
    this.changes.clear();
    this.invalidate(true);
  }

  reset = () => {
    this.connected = false;
    this.revoke(false);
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

  event({type,resource_id,payload}: Pick<WorkspaceEvent,"type" | "resource_id"> & Partial<Pick<WorkspaceEvent,"payload">>) {
    if (type === "token_usage.updated") {
      this.usageRevision++;
      this.listeners.forEach(notify => notify());
    } else if (type === "bot.memory.changed") {
      this.retire(resource_id);
      this.grant = undefined;
      this.listeners.forEach(notify => notify());
    }
    else if (hostEvents.has(type)) {
      if (type==="profile.updated") return this.invalidate();
      const node = type.startsWith("node.");
      const id = type==="node.agent.updated" ? payload?.node_id : resource_id;
      if (typeof id !== "string" || !id) return this.invalidate(true);
      const key=(node?"n:":"b:")+id;
      const repeated=this.changes.has(key);
      this.changes.set(key,++this.change);
      if(node)this.leases.set(id,this.change);
      if (repeated && !type.endsWith(".deleted")) return;
      this.grant = undefined;
      if (type==="bot.created" && !this.current?.onboarding.first_bot_id) this.full=true;
      const state=this.current;
      if (!state) return;
      const affected=state.bots.filter(b=>node ? b.host_node_id===id : b.id===id);
      for (const bot of affected) this.retire(bot.id);
      if (type.endsWith(".deleted")) {
        this.sequence++;
        for (const bot of affected) this.presence.delete(bot.id);
        this.current={...state,nodes:node ? state.nodes.filter(n=>n.node_id!==id) : state.nodes,
          bots:state.bots.filter(b=>!affected.includes(b))};
      }
      this.listeners.forEach(notify => notify());
    }
    else if (!ordinary.has(type)) this.invalidate(true);
  }

  begin(domains: string[] = [], receipt?:string) {
    const before = this.current;
    const sequence = ++this.sequence;
    const change = this.change;
    const force = this.dirty || this.changes.size>0 || domains.some(d => hostDomains.includes(d));
    const current = () => sequence === this.sequence && before?.cursor === this.current?.cursor;
    return {
      domains: force ? [...new Set([...domains,...hostDomains])] : domains,
      decode: (raw: unknown, delta: boolean) => decodeHosts(raw,before,delta,force),
      publish: (result: HostSnapshot, commit?:()=>void) => {
        if (!current() || receipt && (this.changes.get("b:"+receipt)??0)>change) throw new DOMException("Stale host response","AbortError");
        if(result.onboarding!==before?.onboarding)this.projection++;
        if (before) {
          const nodes=shareRows(before.nodes,result.nodes,n=>n.node_id);
          const bots=shareRows(before.bots,result.bots,b=>b.id);
          const onboarding=sameSnapshot(before.onboarding,result.onboarding) ? before.onboarding : result.onboarding;
          result=result.cursor===before.cursor && nodes===before.nodes && bots===before.bots && onboarding===before.onboarding ? before :
            {...result,nodes,bots,onboarding};
        }
        commit?.();
        this.sequence++;
        this.current = result;
        this.grant = undefined;
        for (const [id,version] of this.changes) if(version<=change)this.changes.delete(id);
        this.dirty = this.full = this.denied = false;
        if (this.connected) {
          this.presented = true;
          this.reconnecting = false;
        }
        for (const id of this.leases.keys()) if(!result.nodes.some(n=>n.node_id===id))this.leases.delete(id);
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

  displaysMemory(bot:string) {
    return !!this.deviceDisplay && !!readable(this.deviceDisplay,bot);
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
