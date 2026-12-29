import { now, uid } from "./models";
import type { MemberConnector, MemberConnectorApi, MemberConnectorConfig, MemberConnectorPatch, MemberConnectorResult } from "./types";
import type { PreviewWorkspace } from "./previewAttachments";
import { currentLanguage } from "../preferences";

function memberRows(state: PreviewWorkspace, botId: string) {
  const bot = state.bots.find(b => b.bot_id === botId && !b.deleting_at);
  if (!state.account || !bot) throw Error("Pai unavailable");
  return bot.connectors ?? [];
}

function withSecret(row: MemberConnector, secret = uid("whsec")): MemberConnectorResult {
  if ([...secret].length < 8 || [...secret].length > 512 || secret.trim() !== secret || /\p{Cc}/u.test(secret)) throw Error("invalid inbound secret");
  return {...row, config: {...row.config, inbound_secret_hint: "••••" + secret.slice(-4)}, inbound_secret: secret};
}

function configure(row: MemberConnector, patch: MemberConnectorPatch): MemberConnectorResult {
  const {app_secret, secret, outbound_secret, ...settings} = patch.config ?? {};
  const config: MemberConnectorConfig = {...row.config, ...settings};
  const name = (patch.name ?? row.name).trim(), enabled = patch.enabled ?? row.enabled;
  if (!name || [...name].length > 120) throw Error("invalid connector name");
  let configured = false, firstInbound = false;
  if (row.kind === "webhook") {
    config.adapter ??= "standard";
    delete config.permission;
    config.session_mode ??= "reuse";
    config.rate_limit_per_hour ??= 60;
    config.http_method ??= "POST";
    config.signing_header ??= "X-Skiff-Signature-256";
    config.events ??= [];
    config.has_outbound_secret = outbound_secret === undefined ? !!config.has_outbound_secret : !!outbound_secret;
    if (!config.inbound_enabled && !config.outbound_enabled) throw Error("at least one webhook direction is required");
    if (config.outbound_enabled) {
      const target = new URL(config.target_url || "");
      if (target.protocol !== "https:" || !target.hostname || target.username || target.password) throw Error("target_url must be a public HTTPS URL");
    }
    if (!Number.isInteger(config.rate_limit_per_hour) || config.rate_limit_per_hour < 1 || config.rate_limit_per_hour > 300) throw Error("invalid rate_limit_per_hour");
    if (config.inbound_enabled && !config.public_id) {
      firstInbound = true;
      config.public_id = uid("wh");
      config.inbound_url = "https://preview.invalid/api/v1/webhooks/inbound/" + config.public_id;
    }
    configured = true;
  } else {
    config.allowed_senders ??= [];
    if (row.kind === "feishu") {
      config.has_app_secret = !!app_secret?.trim() || !!config.has_app_secret;
      configured = !!config.app_id && config.has_app_secret;
    } else {
      config.has_secret = !!secret?.trim() || !!config.has_secret;
      configured = !!config.bot_id && config.has_secret;
    }
    if (enabled && !configured) throw Error("provider credentials required");
  }
  const reset = !!app_secret || !!secret || outbound_secret !== undefined || JSON.stringify(config) !== JSON.stringify(row.config);
  const updated: MemberConnector = {...row,
    ...(patch.default_topic_id !== undefined && {default_topic_id:patch.default_topic_id, topic_unavailable:false}),
    trust_mode:patch.trust_mode??row.trust_mode??"require_approval", config, enabled, name, configured,
    ...(reset && {last_test_ok:null, last_test_error:null, last_tested_at:null}),
    status: !enabled ? "disabled" : row.kind !== "webhook" || (!reset && row.last_test_ok) ? "connected" : "configured"};
  return firstInbound ? withSecret(updated) : updated;
}

export function previewConnectors(
  load: () => PreviewWorkspace,
  save: (state: PreviewWorkspace, botId: string, id: string, rows: MemberConnector[]) => void,
): MemberConnectorApi {
  function find(state: PreviewWorkspace, botId: string, id: string) {
    const row = memberRows(state, botId).find(c => c.id === id);
    if (!row) throw Error("connector not found");
    return row;
  }
  function store(state: PreviewWorkspace, result: MemberConnectorResult) {
    const {inbound_secret: _oneTime, ...row} = result;
    if (row.default_topic_id && !state.sessions.some(s=>s.bot_id===row.bot_id && s.session_id===row.default_topic_id &&
      s.topic_status==="active" && !s.deleting_at)) throw Error("Active topic required");
    const rows = memberRows(state, row.bot_id);
    save(state, row.bot_id, row.id, [...rows.filter(c => c.id !== row.id), row].sort((a,b) => a.name.localeCompare(b.name)));
    return result;
  }
  return {
    async listBotConnectors(botId) { return memberRows(load(), botId); },
    async createBotConnector(botId, input) {
      const state = load();
      const row: MemberConnector = {id:uid("connector"), bot_id:botId, kind:input.kind, name:"", enabled:false, configured:false, status:"disabled", config:{}};
      return store(state, configure(row, input));
    },
    async updateBotConnector(botId, id, patch) {
      const state = load();
      return store(state, configure(find(state, botId, id), patch));
    },
    async rotateBotConnectorSecret(botId, id, secret) {
      const state = load(), row = find(state, botId, id);
      if (!row.config.inbound_enabled) throw Error("inbound webhook required");
      return store(state, withSecret(row, secret));
    },
    async deleteBotConnector(botId, id) {
      const state = load();
      find(state, botId, id);
      save(state, botId, id, memberRows(state, botId).filter(row => row.id !== id));
    },
    async getBotConnectorStatus(botId, id) {
      const {configured, enabled, status, last_test_ok, last_test_error, last_tested_at} = find(load(), botId, id);
      return {configured, enabled, status, last_test_ok, last_test_error, last_tested_at};
    },
    async testBotConnector(botId, id) {
      const state = load(), row = find(state, botId, id);
      const ok = row.configured, tested_at = now(), status = row.enabled ? ok ? "connected" : "error" : "disabled";
      const message = currentLanguage() === "zh" ? ok ? "测试通过" : "请补全连接配置" : ok ? "Test passed" : "Complete the connector settings";
      store(state, {...row, status, last_tested_at:tested_at, last_test_ok:ok, last_test_error:ok ? null : message});
      return {ok, status, tested_at, message, ...(ok && row.config.outbound_enabled && {http_status:200})};
    },
  };
}

// Older preview caches stored IM channels at workspace scope and inbound hooks on members.
type LegacyChannel = Omit<Partial<MemberConnector>, "config"> & {
  connector_id?: string; app_id?: string; credentials_configured?: boolean; sender_open_id?: string;
  bindings?: {bot_id: string; sender_open_id?: string; valid?: boolean}[];
  config?: MemberConnectorConfig & {has_signing_secret?:boolean};
};
type LegacyHook = Pick<MemberConnector, "id" | "name" | "enabled"> & {
  public_id: string; url: string; secret_hint: string; callback_url?: string; last_session_id?: string;
  recent_deliveries?: MemberConnector["deliveries"];
} & Pick<MemberConnectorConfig, "adapter" | "permission" | "session_mode" | "rate_limit_per_hour">;

export function migratePreviewConnectors(state: PreviewWorkspace & {connectors?: LegacyChannel[]}): PreviewWorkspace {
  const {connectors: legacy, ...workspace} = state;
  const fallback = workspace.bots.find(bot => bot.kind === "secretary") ?? workspace.bots[0];
  const historical = new Map<string, string>();
  const bots = workspace.bots.map((member: typeof state.bots[number] & {webhooks?: LegacyHook[]}) => {
    const {webhooks, ...bot} = member;
    if (!legacy && !webhooks) return bot;
    const rows = new Map((bot.connectors ?? []).map(c => [c.id,c]));
    for (const channel of legacy ?? []) {
      const bindings = channel.bindings ?? (channel.bot_id ? [{bot_id:channel.bot_id,sender_open_id:channel.sender_open_id}] : []);
      const owners = new Set(bindings.filter(b => b.valid !== false && workspace.bots.some(m => m.bot_id === b.bot_id)).map(b => b.bot_id));
      const owner = owners.size === 1 ? [...owners][0] : fallback?.bot_id;
      const id = channel.id || channel.connector_id;
      if (!id || owner !== bot.bot_id || rows.has(id)) continue;
      const kind = channel.kind || "feishu";
      const senders = [...new Set(bindings.flatMap(b => b.sender_open_id ? [b.sender_open_id] : []))];
      const config: MemberConnectorConfig = kind === "feishu" ? {app_id:channel.app_id,has_app_secret:!!(channel.configured ?? channel.credentials_configured),allowed_senders:senders}
        : kind === "wechat" ? {has_secret:false,allowed_senders:senders}
        : {outbound_enabled:true,inbound_enabled:false,target_url:channel.config?.target_url,http_method:channel.config?.http_method,
          signing_header:channel.config?.signing_header,events:channel.config?.events,has_outbound_secret:channel.config?.has_signing_secret};
      rows.set(id,{id, bot_id:owner, name:channel.name || kind, kind, config, enabled:false, status:"disabled",configured:kind !== "wechat" && !!(channel.configured ?? channel.credentials_configured)});
    }
    for (const hook of webhooks ?? []) {
      if (rows.has(hook.id)) continue;
      const {adapter, permission, session_mode, rate_limit_per_hour} = hook;
      rows.set(hook.id, {id:hook.id, bot_id:bot.bot_id, kind:"webhook", name:hook.name, enabled:hook.enabled, configured:true, status:hook.enabled ? "configured" : "disabled",
        config:{inbound_enabled:true, outbound_enabled:!!hook.callback_url, target_url:hook.callback_url, reply_callback:!!hook.callback_url,
          adapter, permission, session_mode, rate_limit_per_hour, public_id:hook.public_id, inbound_url:hook.url, inbound_secret_hint:hook.secret_hint},
        deliveries:hook.recent_deliveries});
      for (const record of hook.recent_deliveries || []) if (record.session_id) historical.set(record.session_id, hook.id);
      if (hook.last_session_id) historical.set(hook.last_session_id, hook.id);
    }
    return {...bot, connectors:[...rows.values()]};
  });
  return {...workspace,bots,sessions:workspace.sessions.map(s=>historical.has(s.session_id) && !s.connector_kind
    ? {...s,connector_kind:"webhook",connector_id:historical.get(s.session_id)} : s)};
}
