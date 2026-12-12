import { Badge, Button, Field, Select, ProgressBar, Switch, Text } from "@fluentui/react-components";
import { ArrowSync20Regular } from "@fluentui/react-icons";
import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { PaginatedList } from "../../shared/ListView";
import { AccountError } from "../identity/auth";
import { AutoRevalidate, Notice, PageHeader, ResponsiveTable } from "../identity/components";
import { formatDate, type PanelProps } from "../identity/panels/common";
import { ADMIN_CLOUD_AGENTS, ADMIN_CLOUD_CHAT_DEFAULTS, resourcePath } from "./api";
import "./cloud-agents.css";

export interface CloudAgentQuotaWindow {
  group?: string;
  name: string;
  used_percent?: number;
  window_minutes?: number;
  resets_at?: string;
}
export interface CloudAgentQuota {
  scope?: "shared" | "user";
  label?: string;
  summary?: string;
  updated_at?: string;
  windows?: CloudAgentQuotaWindow[];
}
type SharedQuotaStatus = "available" | "stale" | "not_configured" | "unsupported" | "permission_denied" | "unavailable" | "no_data";
interface ManagedQuotaGroup {
  provider?: string;
  plan?: string;
  status: SharedQuotaStatus;
  updated_at?: string;
  expires_at?: string;
  windows?: CloudAgentQuotaWindow[];
  balance?: { amount: string; currency: string };
}
export interface CloudAgentModel {
  id: string;
  name?: string;
  supported_thinking_levels?: string[];
  default_thinking?: string;
}
export interface CloudAgentEntry {
  engine: string;
  name: string;
  is_builtin: boolean;
  enabled: boolean;
  found: boolean;
  runnable: boolean;
  available: boolean;
  status: string;
  version?: string;
  default_model?: string;
  default_thinking?: string;
  model_count: number;
  models?: CloudAgentModel[];
  quota?: CloudAgentQuota | null;
  shared_quota?: ManagedQuotaGroup[];
}
interface ChatDefaults {
  engine: string;
  model: string;
  thinking: string;
}
interface ChatDefaultsView extends ChatDefaults {
  effective_engine: string;
  effective_model: string;
  effective_thinking: string;
  available: boolean;
}
export interface CloudAgentsResponse {
  scanned_at?: string;
  runtime_reachable: boolean;
  agents: CloudAgentEntry[];
  chat_defaults: ChatDefaultsView;
  exec_defaults?: ChatDefaultsView;
  user_managed_models?: boolean;
}

const isBuiltin = (agent: CloudAgentEntry) => agent.is_builtin || agent.engine === "pi";

function remainingPercent(used?: number) {
  return typeof used === "number" && used >= 0 && used <= 100 ? 100 - used : undefined;
}

function quotaTimestamp(value?: string) {
  return !value || value.startsWith("0001-") ? NaN : Date.parse(value);
}

function resetCountdown(time: number, now: number) {
  if (!Number.isFinite(time)) return "";
  const minutes = Math.ceil((time - now) / 60000);
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor(minutes % 1440 / 60);
  const rest = minutes % 60;
  return `${days ? `${days}天${hours ? `${hours}小时` : ""}` : `${hours ? `${hours}小时` : ""}${rest ? `${rest}分钟` : ""}`}后重置`;
}

function quotaWindowLabel(window: CloudAgentQuotaWindow) {
  const minutes = window.window_minutes;
  if (!minutes || minutes < 1) return window.name;
  if (minutes % 1440 === 0) return `${minutes / 1440}天`;
  if (minutes % 60 === 0) return `${minutes / 60}小时`;
  return `${minutes}分钟`;
}

function QuotaWindow({ window, label, now, stale = false }: { window: CloudAgentQuotaWindow; label: string; now: number; stale?: boolean }) {
  const remaining = remainingPercent(window.used_percent);
  const resetTime = quotaTimestamp(window.resets_at);
  const expired = resetTime <= now;
  const reset = stale || expired ? "" : resetCountdown(resetTime, now);
  const percent = remaining === undefined ? "额度未知" : `${Number(remaining.toFixed(1))}%`;
  const usage = remaining === undefined ? "" : `已使用 ${Number((100 - remaining).toFixed(1))}%`;
  return <div className="cloud-agent-quota-window">
    <span className="cloud-agent-quota-label" title={window.name}>{quotaWindowLabel(window)}</span>
    {remaining !== undefined && !expired && !stale ? <ProgressBar value={remaining / 100} aria-label={`${label} ${window.name} 剩余用量`} aria-valuetext={percent} /> : null}
    <span className="cloud-agent-quota-value" title={usage || undefined}>{percent}</span>
    {expired && !stale ? <span className="cloud-agent-secondary cloud-agent-quota-reset" title={formatDate(window.resets_at)}>上次记录 · 已过重置时间</span> : null}
    {reset ? <span className="cloud-agent-secondary cloud-agent-quota-reset" title={formatDate(window.resets_at)}>{reset}</span> : null}
  </div>;
}

const quotaStatuses: Partial<Record<SharedQuotaStatus, string>> = {
  stale: "数据已过期 · 上次记录",
  not_configured: "待配置额度来源",
  unsupported: "不支持查询共享额度",
  permission_denied: "额度查询未授权",
  unavailable: "暂时无法查询额度",
  no_data: "暂无共享额度数据",
};
const quotaPlans: Record<string, string> = { "token-plan": "Token Plan", "coding-plan": "Coding Plan", api: "API 按量" };

function ManagedQuota({ groups, now }: { groups: ManagedQuotaGroup[]; now: number }) {
  if (!groups.length) return <span className="cloud-agent-secondary">暂无共享额度数据</span>;
  return <div className="cloud-agent-quota">
    {groups.map(group => {
      const provider = group.provider === "bailian" ? "百炼" : group.provider;
      const title = [provider, group.plan && quotaPlans[group.plan]].filter(Boolean).join(" · ");
      const hasData = group.status === "available" || group.status === "stale";
      const stale = hasData && (group.status === "stale" || quotaTimestamp(group.expires_at) <= now);
      const status = quotaStatuses[stale ? "stale" : group.status];
      const balance = group.balance;
      const amount = balance && /^-?\d+(\.\d+)?$/.test(balance.amount) && /^[A-Z]{3}$/.test(balance.currency)
        ? `${balance.amount} ${balance.currency}` : "";
      return <div className="cloud-agent-quota-group" key={`${group.provider || ""}/${group.plan || ""}`}>
        {title ? <Text size={200} weight="semibold">{title}</Text> : null}
        {status ? <span className="cloud-agent-secondary" title={group.updated_at ? formatDate(group.updated_at) : undefined}>{status}</span> : null}
        {hasData && amount ? <span className="cloud-agent-quota-balance">剩余余额 {amount}</span> : null}
        {hasData && group.windows?.map((window, index) => <QuotaWindow key={`${window.name}-${index}`} window={window} label={title || "内置托管"} now={now} stale={stale} />)}
        {hasData && !amount && !group.windows?.length ? <span className="cloud-agent-secondary">额度未知</span> : null}
      </div>;
    })}
  </div>;
}

function SharedQuota({ agent, now }: { agent: CloudAgentEntry; now: number }) {
  if (isBuiltin(agent)) return <ManagedQuota groups={agent.shared_quota || []} now={now} />;
  if (!agent.quota?.windows?.length || agent.quota.scope === "user") return <>—</>;
  const groups = new Map<string, CloudAgentQuotaWindow[]>();
  for (const window of agent.quota.windows) {
    const group = window.group?.trim() || "";
    groups.set(group, [...(groups.get(group) || []), window]);
  }
  return <div className="cloud-agent-quota">
    {[...groups].map(([group, windows]) => <div className="cloud-agent-quota-group" key={group}>
      {group ? <Text size={200} weight="semibold">{group}</Text> : null}
      {windows.map((window, index) => <QuotaWindow key={`${window.name}-${index}`} window={window} label={group ? `${agent.name} ${group}` : agent.name} now={now} />)}
    </div>)}
  </div>;
}

function AgentStatus({ agent }: { agent: CloudAgentEntry }) {
  if (isBuiltin(agent)) {
    return <Badge appearance="tint" color={agent.available ? "success" : "warning"}>{agent.available ? "托管模型可用" : "待配置"}</Badge>;
  }
  if (!agent.found) return <Badge appearance="outline" color="subtle" className="cloud-agent-not-installed">未安装</Badge>;
  return agent.available
    ? <Badge appearance="tint" color="success">已就绪</Badge>
    : <Badge appearance="tint" color="warning">已安装 · 未就绪</Badge>;
}

// Runtime failures can include local paths or credentials. Keep the account
// session handling, but never pass backend diagnostic text into the UI.
function safeError(cause: unknown, message: string) {
  const error = new AccountError(message);
  if (cause instanceof AccountError) {
    error.authenticationExpired = cause.authenticationExpired;
    error.sessionChanged = cause.sessionChanged;
  }
  return error;
}

const thinkingNames: Record<string, string> = { off: "关闭", minimal: "极低", low: "低", medium: "中", high: "高", xhigh: "极高", max: "最高" };
const engineName = (agent?: CloudAgentEntry) => agent?.engine === "pi" ? "默认（内置托管）" : agent?.name || "—";
const chatReady = (agent?: CloudAgentEntry) => !!agent?.found && agent.available && (!isBuiltin(agent) || agent.enabled);
function chatUnavailableReason(agent: CloudAgentEntry) {
  if (isBuiltin(agent)) return agent.enabled ? "待配置模型" : "未开放";
  return agent.found ? "未就绪" : "未安装";
}
function modelName(agent: CloudAgentEntry | undefined, id: string) {
  return agent?.models?.find(model => model.id === id)?.name || id || "—";
}
function ChatDefaultsForm({ data, busy, save, execution, children }: { children: ReactNode; data: CloudAgentsResponse; busy: boolean; save: (value: ChatDefaults) => void; execution: boolean }) {
  const config = execution && data.exec_defaults ? data.exec_defaults : data.chat_defaults;
  const [draft, setDraft] = useState<ChatDefaults>(config);
  const { engine, model, thinking } = config;
  useEffect(() => setDraft({ engine, model, thinking }), [engine, model, thinking]);
  const active = data.agents.find(agent => agent.engine === config.effective_engine);
  const selected = data.agents.find(agent => agent.engine === draft.engine);
  const models = selected?.models || [];
  const selectedModel = models.find(model => model.id === (draft.model || selected?.default_model));
  const levels = selectedModel?.supported_thinking_levels || [];
  const missingModel = !!draft.model && !models.some(model => model.id === draft.model);
  const missingThinking = !!draft.thinking && !levels.includes(draft.thinking);
  const ready = chatReady(selected) && (!execution || !!selected?.enabled);
  const dirty = draft.engine !== engine || draft.model !== model || draft.thinking !== thinking;
  const blocked = busy || !ready || (missingModel && models.length > 0) || missingThinking || !dirty;
  const follow = selected?.engine === "pi" ? "跟随「模型配置」默认模型" : "跟随智能体默认";
  return <section className="cloud-chat-defaults" aria-labelledby="cloud-chat-defaults-title">
    <div className="cloud-config-header">
    <div className="cloud-chat-defaults-heading">
      <h2 id="cloud-chat-defaults-title">{execution ? "平台默认执行引擎" : "平台默认对话引擎"}</h2>
      <Text size={300} className="cloud-agent-secondary">{config.available && !data.user_managed_models ? "当前生效" : "当前配置"}：{engineName(active)} / {modelName(active, config.effective_model)}{config.effective_thinking ? ` / ${thinkingNames[config.effective_thinking] || config.effective_thinking}` : ""}</Text>
    </div>
    {children}
    </div>
    {!config.available ? <Notice intent="warning">当前平台默认配置暂不可用，请选择就绪的智能体和模型。</Notice> : null}
    <div className="cloud-chat-defaults-form">
      <Field label={execution ? "默认执行引擎" : "默认对话引擎"}>
        <Select value={draft.engine} disabled={busy} onChange={event => setDraft({ engine: event.target.value, model: "", thinking: "" })}>
          {data.agents.filter(agent => !execution || agent.enabled || agent.engine === draft.engine).map(agent => <option key={agent.engine} value={agent.engine} disabled={!chatReady(agent)}>
            {engineName(agent)}{chatReady(agent) ? "" : ` · ${chatUnavailableReason(agent)}`}
          </option>)}
        </Select>
      </Field>
      <Field label="默认模型">
        <Select value={draft.model} disabled={busy || !ready} onChange={event => setDraft({ ...draft, model: event.target.value, thinking: "" })}>
          <option value="">{follow}{selected?.default_model ? `（${modelName(selected, selected.default_model)}）` : ""}</option>
          {models.map(model => <option key={model.id} value={model.id}>{model.name || model.id}</option>)}
          {missingModel ? <option value={draft.model} disabled={models.length > 0}>{draft.model}{models.length ? " · 不可用" : ""}</option> : null}
        </Select>
      </Field>
      <Field label="思考强度">
        <Select value={draft.thinking} disabled={busy || !ready || (!levels.length && !missingThinking)} onChange={event => setDraft({ ...draft, thinking: event.target.value })}>
          <option value="">{levels.length ? "跟随模型默认" : "模型不支持调节"}</option>
          {levels.map(level => <option key={level} value={level}>{thinkingNames[level] || level}</option>)}
          {missingThinking ? <option value={draft.thinking} disabled>{thinkingNames[draft.thinking] || draft.thinking} · 不可用</option> : null}
        </Select>
      </Field>
      <Button appearance="primary" disabled={blocked} onClick={() => save({ engine: draft.engine, model: draft.model, thinking: draft.thinking })}>保存默认配置</Button>
    </div>
  </section>;
}

export function SkiffCloudAgentsPanel({ client, notify, onError }: PanelProps) {
  const [data, setData] = useState<CloudAgentsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [execution, setExecution] = useState(false);
  const [mutating, setMutating] = useState(false);
  const [now, setNow] = useState(Date.now);
  const pending = useRef(false);
  const busy = loading || mutating;

  const load = useCallback(async () => {
    if (pending.current) return;
    pending.current = true;
    setLoading(true);
    try { setData(await client.request<CloudAgentsResponse>(ADMIN_CLOUD_AGENTS)); }
    catch (error) { onError(safeError(error, "无法读取云端智能体，请稍后重试")); }
    finally { pending.current = false; setLoading(false); }
  }, [client, onError]);
  useEffect(() => { void load(); }, [load]);

  // Only update the displayed countdown; no timer requests or list polling.
  useEffect(() => {
    const timer = window.setTimeout(() => setNow(Date.now()), 60000 - now % 60000);
    return () => window.clearTimeout(timer);
  }, [now]);

  async function rescan() {
    if (busy || pending.current) return;
    pending.current = true;
    setMutating(true);
    try {
      const result = await client.request<CloudAgentsResponse>(`${ADMIN_CLOUD_AGENTS}/rescan`, { method: "POST" });
      setData(result);
      setNow(Date.now());
      if (result.runtime_reachable) notify(`扫描完成 · ${formatDate(result.scanned_at) === "-" ? "扫描时间未知" : formatDate(result.scanned_at)}`);
      else notify("扫描未完成，云端运行时暂不可达", "warning");
    } catch (error) { onError(safeError(error, "重新扫描失败，请稍后重试")); }
    finally { pending.current = false; setMutating(false); }
  }

  async function toggle(agent: CloudAgentEntry, enabled: boolean) {
    if (busy || pending.current || (enabled && !isBuiltin(agent) && !agent.available) || agent.enabled === enabled) return;
    pending.current = true;
    setMutating(true);
    try {
      const result = await client.request<CloudAgentsResponse>(resourcePath(ADMIN_CLOUD_AGENTS, agent.engine), { method: "PATCH", body: JSON.stringify({ enabled }) });
      setData(result);
      notify(enabled ? "已开放云电脑智能体" : "已关闭云电脑智能体");
    } catch (error) {
      const defaultInUse = !enabled && isBuiltin(agent) && error instanceof AccountError && error.payload?.code === "DEFAULT_CHAT_ENGINE_IN_USE";
      if (error instanceof AccountError && error.payload?.code === "PLATFORM_MODEL_REQUIRED") onError("请先选择替代模型，或切回用户自行配置");
      else onError(safeError(error, defaultInUse ? "请先保存可用的平台默认对话引擎，再关闭内置托管" : enabled ? "开放智能体失败，请稍后重试" : "关闭智能体失败，请稍后重试"));
    }
    finally { pending.current = false; setMutating(false); }
  }

  async function saveDefaults(value: ChatDefaults | {exec: ChatDefaults} | {user_managed_models: boolean}) {
    if (busy || pending.current) return;
    pending.current = true;
    setMutating(true);
    let builtinClosed = false;
    try {
      setData(await client.request<CloudAgentsResponse>(ADMIN_CLOUD_CHAT_DEFAULTS, { method: "PATCH", body: JSON.stringify(value) }));
      notify("user_managed_models" in value ? (value.user_managed_models ? "已切换为用户自行配置" : "已切换为平台统一配置") :
        "exec" in value ? "已保存平台默认执行引擎" : data?.user_managed_models ? "已保存平台默认对话引擎" : "已保存平台默认对话引擎，所有派派后续对话将自动生效");
    } catch (error) {
      if (error instanceof AccountError && error.payload?.code === "PLATFORM_MODEL_REQUIRED") {
        onError("请先配置可用的对话和执行模型，并开放执行引擎");
        return;
      }
      builtinClosed = error instanceof AccountError && error.payload?.code === "CLOUD_BUILTIN_CLOSED";
      onError(safeError(error, builtinClosed ? "请先开放内置托管，再设为平台默认对话引擎" : "保存失败，请确认智能体和模型仍然可用"));
    } finally {
      pending.current = false;
      setMutating(false);
      if (builtinClosed) void load();
    }
  }

  return <PaginatedList items={data?.agents || []} loading={loading} label="云端智能体列表" emptyText="暂无云端智能体" className="cloud-agents-panel" header={<>
    <PageHeader title="云端智能体" loading={busy} description={data?.scanned_at && formatDate(data.scanned_at) !== "-" ? `扫描时间：${formatDate(data.scanned_at)}` : undefined} actions={<>
      <AutoRevalidate onClick={() => void load()} disabled={busy} />
      <Button appearance="secondary" icon={<ArrowSync20Regular />} disabled={busy} onClick={() => void rescan()}>重新扫描</Button>
    </>} />
    {data?.runtime_reachable === false ? <div className="cloud-agent-runtime-notice"><Notice intent="warning">云端运行时暂不可达，当前显示持久化配置</Notice></div> : null}
  </>}>
    {rows => <>
      {data?.chat_defaults ? <ChatDefaultsForm key={String(execution)} data={data} busy={busy} execution={execution}
        save={value => void saveDefaults(execution ? { exec: value } : value)}>
      {data.exec_defaults ? <div className="cloud-model-mode">
        <Switch label="用户自行配置模型" checked={!!data.user_managed_models} disabled={busy}
          onChange={(_, change) => void saveDefaults({user_managed_models: change.checked})} />
        <div role="group" aria-label="平台默认模型">
          <Button size="small" appearance={execution ? "subtle" : "secondary"} aria-pressed={!execution} disabled={busy} onClick={() => setExecution(false)}>对话</Button>
          <Button size="small" appearance={execution ? "secondary" : "subtle"} aria-pressed={execution} disabled={busy} onClick={() => setExecution(true)}>执行</Button>
        </div>
      </div> : null}
      </ChatDefaultsForm> : null}
      <h2 className="cloud-agent-table-title">云电脑智能体列表</h2>
      <ResponsiveTable headers={["智能体", "状态", "版本", "可用模型", "共享剩余用量", "对用户开放"]}>
      {rows.map(agent => {
        const builtin = isBuiltin(agent);
        return <tr key={agent.engine} className={builtin ? "cloud-agent-managed" : undefined}>
          <td data-label="智能体"><div className="cloud-agent-cell">
            <Text weight="semibold">{builtin ? "默认" : agent.name}</Text>
            {!builtin ? <span className="cloud-agent-secondary">{agent.engine}</span> : null}
          </div></td>
          <td data-label="状态"><AgentStatus agent={agent} /></td>
          <td data-label="版本">{builtin ? "内置托管" : agent.version || "—"}</td>
          <td data-label="可用模型"><div className="cloud-agent-cell">
            <span>{builtin ? `${agent.model_count} 个托管模型` : agent.model_count > 0 ? `${agent.model_count} 个` : "—"}</span>
            {agent.default_model ? <span className="cloud-agent-secondary">{agent.default_model}</span> : null}
          </div></td>
          <td data-label="共享剩余用量"><SharedQuota agent={agent} now={now} /></td>
          <td data-label="对用户开放"><Switch checked={agent.enabled} disabled={busy || (!builtin && !agent.enabled && !agent.available)} aria-label={`对用户开放 ${builtin ? "默认（内置托管）" : agent.name}`} onChange={(_, change) => void toggle(agent, change.checked)} /></td>
        </tr>;
      })}
    </ResponsiveTable></>}
  </PaginatedList>;
}
