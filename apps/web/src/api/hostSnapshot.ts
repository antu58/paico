import {declaredLevels,modelSpeed} from "./agentModels";
const slots = ["host_acquisition","node_detail","node.list.banner","account_extensions","operations_panels"] as const;
const capabilities = ["chat","memory_read","worker","manage_cli","probe_agents","configure_agents","configure_chat","register_models","move"] as const;
const states = ["ready","host_offline","host_initializing","storage_unavailable","agent_unavailable","model_unavailable","moving"] as const;
const stages = ["host_required","first_pai_required","complete"] as const;
export const hostDomains = ["onboarding","nodes","bots"];
export type ExtensionKey = typeof slots[number];
type Row = Record<string, unknown>;
export class InvalidHostSnapshot extends Error {}
function check(ok: unknown): asserts ok {
  if (!ok) throw new InvalidHostSnapshot("Invalid host snapshot");
}
function row(value: unknown): Row {
  check(value && typeof value === "object" && !Array.isArray(value));
  return value as Row;
}
function list<T>(value: unknown, decode: (item: unknown) => T): T[] {
  check(Array.isArray(value));
  return value.map(decode);
}
function oneOf<T extends string>(value: unknown, allowed: readonly T[]): T {
  check(allowed.includes(value as T));
  return value as T;
}
function string(value: unknown) {
  check(typeof value === "string");
  return value;
}
function required(value: unknown) {
  const text = string(value);
  check(text.trim());
  return text;
}
function flag(value: unknown) {
  check(typeof value === "boolean");
  return value;
}
function unique(ids: string[]) {
  check(new Set(ids).size === ids.length);
  return ids;
}
function bits<T extends string>(raw: unknown, fields: readonly T[]) {
  const values = raw == null ? {} : row(raw);
  return Object.fromEntries(fields.map(k => [k, Object.hasOwn(values,k) && values[k] === true])) as Record<T,boolean>;
}
function id(value: unknown) {
  const key = string(value);
  check(/^[a-f0-9]{32}$/.test(key));
  return key;
}
export function validNodeId(value:unknown):value is string {
  return typeof value==="string" && /^[a-zA-Z0-9_-]{1,64}$/.test(value) && !value.startsWith("browser-");
}
function nodeId(value: unknown) {
  check(validNodeId(value));
  return value;
}
function chat(value: unknown) {
  if (value === null) return null;
  const r = row(value);
  return {engine:required(r.engine), model:string(r.model ?? ""), thinking:string(r.thinking ?? "")};
}
export type ModelSelection = {provider:string; model:string; engine?:string; thinking?:string; speed?:string; permission?:string};
export type ModelOption = ModelSelection & {
  agent?:string;
  permissions?:{key:string;label:string;label_en:string;default?:boolean}[];
  provider_label:string; model_label:string; custom_provider?:boolean; thinking_levels:string[]; speed_levels:string[];
  supports_chat:boolean; supports_worker:boolean;
};

export function matchesOption(value:ModelSelection,option:ModelOption) {
  return option.provider===value.provider && option.engine===value.engine && option.model===value.model &&
    (!value.permission || !!option.permissions?.some(m=>m.key===value.permission)) &&
    (option.thinking_levels.length ? option.thinking_levels.includes(value.thinking ?? "") : value.thinking===undefined) &&
    (option.speed_levels.length ? option.speed_levels.includes(value.speed ?? "") : value.speed===undefined);
}

function modelFields(r:Row):ModelSelection {
  const thinking=r.thinking || r.reasoning || r.reasoning_effort;
  return {provider:required(r.provider),model:required(r.model),...(r.engine == null ? {} : {engine:required(r.engine)}),
    ...(!!r.permission && {permission:required(r.permission)}),...(thinking ? {thinking:required(thinking)} : {}),...(r.speed ? {speed:modelSpeed(required(r.speed))} : {})};
}
export function selection(value:unknown) {
  return value == null ? value : modelFields(row(value));
}
export function modelOption(value:unknown):ModelOption {
  const m=row(value);
  return {...modelFields(m),...(!!m.agent && {agent:required(m.agent)}),provider_label:string(m.provider_label ?? ""),model_label:string(m.model_label ?? ""),
    ...(m.custom_provider===true && {custom_provider:true}),
    ...(!!m.permissions && {permissions:list(m.permissions,v=>{
      const p=row(v);
      return {key:required(p.key),label:required(p.label),label_en:required(p.label_en),default:p.default===true};
    })}),
    thinking_levels:declaredLevels(unique(list(m.thinking_levels,required))),speed_levels:unique(list(m.speed_levels ?? [],required)).some(v=>modelSpeed(v)==="fast") ? ["standard","fast"] : [],
    supports_chat:flag(m.supports_chat),supports_worker:flag(m.supports_worker)};
}
function catalog(value: unknown): ModelOption[] | null | undefined {
  if (value === undefined) return;
  try {
    const options = list(value,modelOption);
    unique(options.map(m => JSON.stringify([m.provider,m.engine,m.model])));
    return options;
  } catch (error) {
    if (!(error instanceof InvalidHostSnapshot)) throw error;
    return null;
  }
}
export type EffectiveModel = ModelSelection & {provider_label?:string; model_label?:string; inherited:boolean; inherited_from?:"platform"|"device"};
function effectiveModel(raw:unknown):EffectiveModel|undefined {
  if (raw == null) return;
  const m=row(raw);
  return {...modelFields(m),inherited:flag(m.inherited),
    provider_label:string(m.provider_label ?? ""),model_label:string(m.model_label ?? ""),
    inherited_from:m.inherited_from==null ? undefined : oneOf(m.inherited_from,["platform","device"] as const)};
}

export function setupStatus(value:unknown) {
  return oneOf(value,["initializing","ready","failed"] as const);
}

function bot(value: unknown) {
  const b = row(value);
  const epoch = b.host_epoch;
  check(typeof epoch === "number" && Number.isSafeInteger(epoch) && epoch > 0);
  const chat_model = typeof b.chat_model==="string" ? undefined : selection(b.chat_model);
  const legacy = (value:unknown) => chat(value===undefined && chat_model!==undefined ? null : value);
  const effective = legacy(b.effective_chat);
  const availability = oneOf(b.availability,states);
  const online = flag(b.online), host_online = flag(b.host_online);
  check(online === (availability === "ready") && (!online || host_online));
  return {id:id(b.id), host_node_id:nodeId(b.host_node_id), host_epoch:epoch, host_online, online, availability,
    memory_updated_at:b.memory_updated_at===null || typeof b.memory_updated_at==="string" ? b.memory_updated_at : undefined,
    setup_status:b.setup_status===undefined ? undefined : setupStatus(b.setup_status),
    effective_chat_model:effectiveModel(b.effective_chat_model),
    chat_model, chat:legacy(b.chat), effective_chat:effective && {...effective,source:oneOf(row(b.effective_chat).source,["host_default","bot"] as const)}};
}
function model(value: unknown) {
  const m = row(value);
  return {id:required(m.id), name:string(m.name ?? ""), is_default:m.is_default === true,
    supported_thinking_levels:declaredLevels(list(m.supported_thinking_levels ?? [],required)), default_thinking:string(m.default_thinking ?? "")};
}
function agent(value: unknown) {
  const a = row(value);
  return {id:id(a.id),engine:required(a.engine),name:string(a.name ?? ""),enabled:a.enabled === true,ready:a.ready === true,
    auth_status:string(a.auth_status ?? ""),model:string(a.model ?? ""),thinking:string(a.thinking ?? "")};
}
function probe(value: unknown) {
  const p = row(value);
  const models = list(p.models ?? [], model);
  unique(models.map(m => m.id));
  return {engine:required(p.engine), managed:p.managed === true, found:p.found === true, available:p.available === true,
    runnable:p.runnable === true, supports_chat:p.supports_chat === true, status:string(p.status ?? ""),
    default_model:string(p.default_model ?? ""),models};
}
function node(value: unknown) {
  const n = row(value);
  const attached = n.host_attached === true;
  const type = string(n.device_type);
  const key = required(n.node_id);
  const online = flag(n.online);
  const configured = n.host_configured === true, ready = n.host_ready === true, disabled = n.all_agents_disabled === true;
  if (attached) {
    nodeId(key);
    // The abbreviated onboarding projection carries no ownership or permissions.
    const summary = n.host_protocol === undefined && n.owned === undefined && n.capabilities === undefined;
    check((summary || n.host_protocol === 1) && ["desktop","server","cloud"].includes(type));
    flag(n.host_configured); flag(n.host_ready); flag(n.all_agents_disabled);
  }
  check(attached || (!configured && !disabled && n.host_protocol !== 1));
  check(!ready || (configured && online && !disabled));
  const cloud = type === "cloud";
  const caps = bits(attached && n.host_protocol === 1 && n.owned === true ? n.capabilities : undefined, capabilities);
  const managed_models = cloud && n.managed_models === true;
  if (cloud) {
    if (!managed_models) caps.configure_chat = false;
    caps.manage_cli = caps.probe_agents = caps.configure_agents = caps.register_models = false;
  }
  const agents = attached ? list(n.agents ?? [],agent) : [];
  const probes = attached && !cloud ? list(n.agent_probes ?? [],probe) : [];
  unique(agents.map(a => a.id)); unique(agents.map(a => a.engine)); unique(probes.map(p => p.engine));
  const models = attached && n.owned === true ? catalog(n.model_catalog) : undefined;
  const defaults = attached && n.owned === true ? {
    effective_chat_model:effectiveModel(n.effective_chat_model), effective_worker_model:effectiveModel(n.effective_worker_model),
    default_chat_model:selection(n.default_chat_model), default_worker_model:selection(n.default_worker_model)
  } : {};
  if (cloud) check(!models?.some(m=>m.engine) && !defaults.default_chat_model?.engine && !defaults.default_worker_model?.engine);
  return {is_cloud_pc:n.is_cloud_pc===undefined ? cloud : flag(n.is_cloud_pc),
    ready_for_bots:n.ready_for_bots===undefined ? undefined : flag(n.ready_for_bots),
    has_configured_agent:n.has_configured_agent===undefined ? undefined : flag(n.has_configured_agent),
    managed_models, worker_enabled:managed_models && typeof n.worker_enabled==="boolean" ? n.worker_enabled : undefined,
    model_catalog:models, ...defaults,
    node_id:key, device_type:type, host_protocol:n.host_protocol === 1 ? 1 : undefined, owned:n.owned === true,
    ownershipKnown:typeof n.owned === "boolean", ephemeral:n.ephemeral === true,
    host_bot_ids:n.host_bot_ids === undefined ? undefined : unique(list(n.host_bot_ids,id)),
    supports_file_transfer:n.supports_file_transfer === true, supports_terminal:n.supports_terminal === true,
    supports_remote_desktop:n.supports_remote_desktop === true, supports_agents:n.supports_agents === true,
    worker_selection_required:!cloud && n.worker_selection_required===true,
    default_worker_engine:n.default_worker_engine == null || cloud ? null : string(n.default_worker_engine),
    name:string(n.alias ?? "").trim() || string(n.name ?? ""),
    host_revision:attached ? required(n.host_revision) : null, host_attached:attached, host_configured:configured,
    host_ready:ready, all_agents_disabled:disabled, online, capabilities:caps,
    default_chat_engine:attached && n.default_chat_engine != null && (!cloud || n.default_chat_engine === "managed")
      ? required(n.default_chat_engine) : null,
    agents:cloud ? agents.filter(a=>a.engine==="managed").map(a=>({...a,model:"",thinking:""})) : agents,
    agent_probes:probes};
}
function onboarding(value: unknown) {
  const o = row(value);
  return {stage:oneOf(o.stage,stages), ever_configured:flag(o.ever_configured),
    setup_host_node_id:o.setup_host_node_id === null ? null : nodeId(o.setup_host_node_id),
    configured_host_node_ids:unique(list(o.configured_host_node_ids,nodeId)),
    ready_host_node_ids:unique(list(o.ready_host_node_ids,nodeId)),
    first_bot_id:o.first_bot_id === null ? null : id(o.first_bot_id),
    first_session_id:o.first_session_id === null ? null : id(o.first_session_id),
    can_create_first:flag(o.can_create_first), extensions:bits(o.extensions,slots)};
}

export type HostSnapshot = {
  cursor: string;
  onboarding: ReturnType<typeof onboarding>;
  nodes: ReturnType<typeof node>[];
  bots: ReturnType<typeof bot>[];
};

// Only the serial workspace reader may publish a result. A rejected batch
// advances neither the durable cursor nor any of the three host domains.
export function decodeHosts(raw: unknown, previous?: HostSnapshot, delta = false, forced = false): HostSnapshot {
  const r = row(raw);
  check(r.host_schema_version === 1 && (r.resync_required === undefined || r.resync_required === false));
  const cursor = required(r.cursor);
  if (delta) {
    check(previous);
    if (!forced && !hostDomains.some(k=>Object.hasOwn(r,k))) return {...previous,cursor};
  }
  const nodes = list(r.nodes,node), bots = list(r.bots,bot), o = onboarding(r.onboarding);
  unique(nodes.map(n=>n.node_id)); unique(bots.map(b=>b.id));
  const byNode = new Map(nodes.map(n=>[n.node_id,n]));
  const old = new Map(previous?.bots.map(b=>[b.id,b]));
  for (const b of bots) {
    const host = byNode.get(b.host_node_id), before = old.get(b.id);
    check(host?.host_attached && host.host_configured && b.host_online === host.online);
    // host_ready describes the device default, not a Pai's explicit choice.
    if (b.online && !host.host_ready)
      check(!host.all_agents_disabled && (b.effective_chat?.source === "bot" || b.effective_chat_model?.inherited === false));
    check(host.online || b.availability === "host_offline" || b.availability === "moving");
    check(!host.host_bot_ids || host.host_bot_ids.includes(b.id));
    if (host.device_type === "cloud") {
      check(b.chat === null && !b.chat_model?.engine);
      if (b.effective_chat) {
        check(b.effective_chat.engine === "managed" && b.effective_chat.source === "host_default");
        b.effective_chat.model = b.effective_chat.thinking = "";
      }
    }
    if (before) check(b.host_epoch > before.host_epoch ||
      (b.host_epoch === before.host_epoch && b.host_node_id === before.host_node_id));
  }
  const configured = new Set(o.configured_host_node_ids), ready = new Set(o.ready_host_node_ids);
  check([...configured].every(k=>byNode.has(k)) && [...ready].every(k=>configured.has(k)));
  const byBot = new Map(bots.map(b=>[b.id,b.host_node_id]));
  for (const n of nodes) {
    check(n.host_configured === configured.has(n.node_id) && n.host_ready === ready.has(n.node_id));
    check(!n.host_bot_ids || n.host_bot_ids.every(k => byBot.get(k) === n.node_id));
  }
  check(o.setup_host_node_id === (o.configured_host_node_ids[0] ?? null));
  check(!configured.size || o.ever_configured);
  check(o.first_bot_id ? bots.some(b=>b.id === o.first_bot_id) : !o.first_session_id && !bots.length);
  if(o.stage==="complete")check(o.ever_configured && !o.can_create_first);
  else check(!o.first_bot_id && o.stage===(configured.size ? "first_pai_required" : "host_required"));
  check(!o.can_create_first || (!o.first_bot_id && ready.size));
  return {cursor,onboarding:o,nodes,bots};
}

// An authorized attempt may still be rejected as offline by Core.
export function canSubmitChat(hosts:HostSnapshot|undefined, bot:string) {
  const pai=hosts?.bots.find(b=>b.id===bot);
  return !!pai && (!pai.setup_status || pai.setup_status==="ready") && hosts?.nodes.some(n=>n.node_id===pai.host_node_id && n.capabilities.chat)===true;
}
