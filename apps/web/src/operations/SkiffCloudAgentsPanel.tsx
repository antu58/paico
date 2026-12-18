import { ScanLine } from "lucide-react";
import { Button, Field, Switch, Refresh, PageHeader, ResponsiveTable, Status, PaginatedList, formatDate } from "./ui";
import { AccountError, type PanelProps } from "./api";
import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { t, ADMIN_CLOUD_AGENTS, ADMIN_CLOUD_CHAT_DEFAULTS, resourcePath } from "./api";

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
export interface CloudAgentModel {
  id: string;
  name?: string;
  supported_thinking_levels?: string[];
  default_thinking?: string;
}
export interface CloudAgentEntry {
  engine: string;
  name: string;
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
  if (t("zh", "en") === "en") return `Resets in ${days ? `${days}d ` : ""}${hours}h ${rest}m`;
  return `${days ? `${days}天${hours ? `${hours}小时` : ""}` : `${hours ? `${hours}小时` : ""}${rest ? `${rest}分钟` : ""}`}后重置`;
}

function quotaWindowLabel(window: CloudAgentQuotaWindow) {
  const minutes = window.window_minutes;
  if (!minutes || minutes < 1) return window.name;
  if (minutes % 1440 === 0) return `${minutes / 1440}${t("天", "d")}`;
  if (minutes % 60 === 0) return `${minutes / 60}${t("小时", "h")}`;
  return `${minutes}${t("分钟", "m")}`;
}

function QuotaWindow({ window, label, now, stale = false }: { window: CloudAgentQuotaWindow; label: string; now: number; stale?: boolean }) {
  const remaining = remainingPercent(window.used_percent);
  const resetTime = quotaTimestamp(window.resets_at);
  const expired = resetTime <= now;
  const reset = stale || expired ? "" : resetCountdown(resetTime, now);
  const percent = remaining === undefined ? t("额度未知", "Unknown quota") : `${Number(remaining.toFixed(1))}%`;
  const usage = remaining === undefined ? "" : `${t("已使用", "Used")} ${Number((100 - remaining).toFixed(1))}%`;
  return <div className="cloud-agent-quota-window">
    <span className="cloud-agent-quota-label" title={window.name}>{quotaWindowLabel(window)}</span>
    {remaining !== undefined && !expired && !stale ? <progress max={1} value={remaining / 100} aria-label={`${label} ${window.name} ${t("剩余用量", "remaining")}`} aria-valuetext={percent} /> : null}
    <span className="cloud-agent-quota-value" title={usage || undefined}>{percent}</span>
    {expired && !stale ? <span className="cloud-agent-secondary cloud-agent-quota-reset" title={formatDate(window.resets_at)}>{t("上次记录 · 已过重置时间", "Previous usage · reset time passed")}</span> : null}
    {reset ? <span className="cloud-agent-secondary cloud-agent-quota-reset" title={formatDate(window.resets_at)}>{reset}</span> : null}
  </div>;
}


function SharedQuota({ agent, now }: { agent: CloudAgentEntry; now: number }) {
  if (!agent.quota?.windows?.length || agent.quota.scope === "user") return <>—</>;
  const groups = new Map<string, CloudAgentQuotaWindow[]>();
  for (const window of agent.quota.windows) {
    const group = window.group?.trim() || "";
    groups.set(group, [...(groups.get(group) || []), window]);
  }
  return <div className="cloud-agent-quota">
    {[...groups].map(([group, windows]) => <div className="cloud-agent-quota-group" key={group}>
      {group ? <span  className="ops-strong">{group}</span> : null}
      {windows.map((window, index) => <QuotaWindow key={`${window.name}-${index}`} window={window} label={group ? `${agent.name} ${group}` : agent.name} now={now} />)}
    </div>)}
  </div>;
}

function AgentStatus({ agent }: { agent: CloudAgentEntry }) {
  return <Status active={agent.found && agent.available}>
    {!agent.found ? t("未安装", "Not installed") : agent.available ? t("已就绪", "Ready") : t("已安装 · 未就绪", "Not ready")}
  </Status>;
}

// Runtime failures can include local paths or credentials. Keep the account
// session handling, but never pass backend diagnostic text into the UI.
function safeError(cause: unknown, message: string) {
  return new AccountError(message, cause instanceof AccountError ? cause.status : 0);
}

const thinkingNames: Record<string, string> = { off: t("关闭", "Off"), minimal: t("极低", "Minimal"), low: t("低", "Low"), medium: t("中", "Medium"), high: t("高", "High"), xhigh: t("极高", "Extra high"), max: t("最高", "Max") };
const engineName = (agent?: CloudAgentEntry) => agent?.engine === "agy" ? "Google" : agent?.name || "—";
const chatReady = (agent?: CloudAgentEntry) => !!agent?.found && agent.available;
function chatUnavailableReason(agent: CloudAgentEntry) {
  return agent.found ? t("未就绪", "Not ready") : t("未安装", "Not installed");
}
function modelName(agent: CloudAgentEntry | undefined, id: string) {
  return agent?.models?.find(model => model.id === id)?.name || id || "—";
}
function ChatDefaultsForm({ data, busy, save, execution, children }: { children: ReactNode; data: CloudAgentsResponse; busy: boolean; save: (value: ChatDefaults) => void; execution: boolean }) {
  const config = execution && data.exec_defaults ? data.exec_defaults : data.chat_defaults;
  const [draft, setDraft] = useState<ChatDefaults>(config);
  const { engine, model, thinking } = config;
  useEffect(() => setDraft({ engine, model, thinking }), [engine, model, thinking]);
  const choices = data.agents.filter(agent => execution ? agent.enabled || agent.engine === draft.engine : agent.engine === "agy");
  const active = choices.find(agent => agent.engine === config.effective_engine);
  const selected = choices.find(agent => agent.engine === draft.engine);
  const models = selected?.models || [];
  const selectedModel = models.find(model => model.id === (draft.model || selected?.default_model));
  const levels = selectedModel?.supported_thinking_levels || [];
  const missingModel = !!draft.model && !models.some(model => model.id === draft.model);
  const missingThinking = !!draft.thinking && !levels.includes(draft.thinking);
  const ready = chatReady(selected) && (!execution || !!selected?.enabled);
  const dirty = draft.engine !== engine || draft.model !== model || draft.thinking !== thinking;
  const blocked = busy || !ready || (missingModel && models.length > 0) || missingThinking || !dirty;
  return <section className="cloud-chat-defaults" aria-labelledby="cloud-chat-defaults-title">
    <div className="cloud-config-header">
    <div className="cloud-chat-defaults-heading">
      <h2 id="cloud-chat-defaults-title">{execution ? t("平台默认执行引擎", "Execution defaults") : t("平台默认对话引擎", "Chat defaults")}</h2>
      <span className="cloud-agent-secondary">{config.available && !data.user_managed_models ? t("当前生效", "Active") : t("当前配置", "Configured")}{t("：", ": ")}{engineName(active)} / {modelName(active, config.effective_model)}{config.effective_thinking ? ` / ${thinkingNames[config.effective_thinking] || config.effective_thinking}` : ""}</span>
    </div>
    {children}
    </div>
    {!config.available && !data.user_managed_models ? <p className="ops-warning">{t("当前平台默认配置暂不可用，请选择就绪的智能体和模型。", "Select an available agent and model.")}</p> : null}
    <div className="cloud-chat-defaults-form">
      <Field label={execution ? t("默认执行引擎", "Execution engine") : t("默认对话引擎", "Chat engine")}>
        <select value={draft.engine} disabled={busy} onChange={event => setDraft({ engine: event.target.value, model: "", thinking: "" })}>
          {!selected && <option value={draft.engine} disabled>{t("请选择", "Choose")}</option>}
          {choices.map(agent => <option key={agent.engine} value={agent.engine} disabled={!chatReady(agent)}>
            {engineName(agent)}{chatReady(agent) ? "" : ` · ${chatUnavailableReason(agent)}`}
          </option>)}
        </select>
      </Field>
      <Field label={t("默认模型", "Default model")}>
        <select value={draft.model} disabled={busy || !ready} onChange={event => setDraft({ ...draft, model: event.target.value, thinking: "" })}>
          <option value="">{selected?.default_model ? modelName(selected, selected.default_model) : t("选择模型", "Select a model")}</option>
          {models.map(model => <option key={model.id} value={model.id}>{model.name || model.id}</option>)}
          {missingModel ? <option value={draft.model} disabled={models.length > 0}>{draft.model}{models.length ? t(" · 不可用", " · Unavailable") : ""}</option> : null}
        </select>
      </Field>
      {(levels.length > 0 || missingThinking) && <Field label={t("思考强度", "Reasoning effort")}>
        <select value={draft.thinking} disabled={busy || !ready || (!levels.length && !missingThinking)} onChange={event => setDraft({ ...draft, thinking: event.target.value })}>
          <option value="">{levels.length ? (thinkingNames[selectedModel?.default_thinking || ""] || t("选择思考强度", "Select effort")) : t("不可调节", "Not adjustable")}</option>
          {levels.map(level => <option key={level} value={level}>{thinkingNames[level] || level}</option>)}
          {missingThinking ? <option value={draft.thinking} disabled>{thinkingNames[draft.thinking] || draft.thinking}{t(" · 不可用", " · Unavailable")}</option> : null}
        </select>
      </Field>}
      <Button appearance="primary" disabled={blocked} onClick={() => save({ engine: draft.engine, model: draft.model, thinking: draft.thinking })}>{t("保存默认配置", "Save defaults")}</Button>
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
    catch (error) { onError(safeError(error, t("无法读取云端智能体，请稍后重试", "Unable to load agents. Try again."))); }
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
      if (result.runtime_reachable) notify(`${t("扫描完成", "Scan complete")} · ${formatDate(result.scanned_at) === "-" ? t("扫描时间未知", "Unknown scan time") : formatDate(result.scanned_at)}`);
      else notify(t("扫描未完成，云端运行时暂不可达", "Scan incomplete. Runtime unavailable."), "warning");
    } catch (error) { onError(safeError(error, t("重新扫描失败，请稍后重试", "Scan failed. Try again."))); }
    finally { pending.current = false; setMutating(false); }
  }

  async function toggle(agent: CloudAgentEntry, enabled: boolean) {
    if (busy || pending.current || (enabled && !agent.available) || agent.enabled === enabled) return;
    pending.current = true;
    setMutating(true);
    try {
      const result = await client.request<CloudAgentsResponse>(resourcePath(ADMIN_CLOUD_AGENTS, agent.engine), { method: "PATCH", body: JSON.stringify({ enabled }) });
      setData(result);
      notify(enabled ? t("已开放派派引擎智能体", "Agent enabled") : t("已关闭派派引擎智能体", "Agent disabled"));
    } catch (error) {
      if (error instanceof AccountError && error.payload?.code === "PLATFORM_MODEL_REQUIRED") onError(t("请先选择替代模型，或切回用户自行配置", "Select a replacement model or switch to personal configuration."));
      else onError(safeError(error, enabled ? t("开放智能体失败，请稍后重试", "Could not enable agent") : t("关闭智能体失败，请稍后重试", "Could not disable agent")));
    }
    finally { pending.current = false; setMutating(false); }
  }

  async function saveDefaults(value: ChatDefaults | {exec: ChatDefaults} | {user_managed_models: boolean}) {
    if (busy || pending.current) return;
    pending.current = true;
    setMutating(true);
    try {
      setData(await client.request<CloudAgentsResponse>(ADMIN_CLOUD_CHAT_DEFAULTS, { method: "PATCH", body: JSON.stringify(value) }));
      notify("user_managed_models" in value ? (value.user_managed_models ? t("已切换为用户自行配置", "Personal configuration enabled") : t("已切换为平台统一配置", "Platform configuration enabled")) :
        "exec" in value ? t("已保存平台默认执行引擎", "Execution defaults saved") : data?.user_managed_models ? t("已保存平台默认对话引擎", "Chat defaults saved") : t("已保存平台默认对话引擎，所有派派后续对话将自动生效", "Chat defaults saved for future conversations"));
    } catch (error) {
      if (error instanceof AccountError && error.payload?.code === "PLATFORM_MODEL_REQUIRED") {
        onError(t("请先配置可用的对话和执行模型，并开放执行引擎", "Configure both models and enable the execution engine first."));
        return;
      }
      onError(safeError(error, t("保存失败，请确认智能体和模型仍然可用", "Check that the agent and model are still available.")));
    } finally {
      pending.current = false;
      setMutating(false);
    }
  }

  return <PaginatedList items={data?.agents || []} loading={loading} label={t("云端智能体列表", "Cloud agents")} emptyText={t("暂无云端智能体", "No cloud agents")} className="cloud-agents-panel" header={<>
    <PageHeader title={t("云端智能体", "Cloud agents")} loading={busy} description={data?.scanned_at && formatDate(data.scanned_at) !== "-" ? `${t("扫描时间：", "Scanned: ")}${formatDate(data.scanned_at)}` : undefined} actions={<>
      <Refresh onClick={() => void load()} disabled={busy} />
      <Button icon={<ScanLine />} disabled={busy} onClick={() => void rescan()}>{t("重新扫描", "Rescan")}</Button>
    </>} />
    {data?.runtime_reachable === false ? <div className="cloud-agent-runtime-notice"><p className="ops-warning">{t("云端运行时暂不可达，当前显示持久化配置", "Runtime unavailable. Showing saved settings.")}</p></div> : null}
  </>}>
    {rows => <>
      {data?.chat_defaults ? <ChatDefaultsForm key={String(execution)} data={data} busy={busy} execution={execution}
        save={value => void saveDefaults(execution ? { exec: value } : value)}>
      {data.exec_defaults ? <div className="cloud-model-mode">
        <Switch label={t("用户自行配置模型", "Personal models")} checked={!!data.user_managed_models} disabled={busy}
          onChange={user_managed_models => void saveDefaults({user_managed_models})} />
        <div role="group" aria-label={t("平台默认模型", "Platform defaults")}>
          <Button aria-pressed={!execution} disabled={busy} onClick={() => setExecution(false)}>{t("对话", "Chat")}</Button>
          <Button aria-pressed={execution} disabled={busy} onClick={() => setExecution(true)}>{t("执行", "Execution")}</Button>
        </div>
      </div> : null}
      </ChatDefaultsForm> : null}
      <ResponsiveTable headers={[t("智能体", "Agent"), t("状态", "Status"), t("版本", "Version"), t("可用模型", "Models"), t("共享剩余用量", "Shared quota remaining"), t("对用户开放", "Enabled")]}>
      {rows.map(agent => {
        return <tr key={agent.engine}>
          <td data-label={t("智能体", "Agent")}><div className="cloud-agent-cell">
            <span className="ops-strong">{engineName(agent)}</span>
            </div></td>
          <td data-label={t("状态", "Status")}><AgentStatus agent={agent} /></td>
          <td data-label={t("版本", "Version")}>{agent.version || "—"}</td>
          <td data-label={t("可用模型", "Models")}><div className="cloud-agent-cell">
            <span>{agent.model_count > 0 ? String(agent.model_count) : "—"}</span>
            {agent.default_model ? <span className="cloud-agent-secondary">{agent.default_model}</span> : null}
          </div></td>
          <td data-label={t("共享剩余用量", "Shared quota remaining")}><SharedQuota agent={agent} now={now} /></td>
          <td data-label={t("对用户开放", "Enabled")}><Switch checked={agent.enabled} disabled={busy || (!agent.enabled && !agent.available)} aria-label={`${t("对用户开放", "Enable")} ${engineName(agent)}`} onChange={enabled => void toggle(agent, enabled)} /></td>
        </tr>;
      })}
    </ResponsiveTable></>}
  </PaginatedList>;
}
