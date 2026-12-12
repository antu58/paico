import { Badge, Button, Checkbox, DialogActions, Field, Input, Select, Switch, Text } from "@fluentui/react-components";
import { Add20Regular, ArrowSync20Regular, Edit20Regular } from "@fluentui/react-icons";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { PaginatedList, PageTabs } from "../../shared/ListView";
import { AutoRevalidate, ConfirmDialog, FormDrawer, HeaderAction, PageHeader, ResponsiveTable, StatusBadge } from "../identity/components";
import type { PanelProps } from "../identity/panels/common";
import { ADMIN_LLM, resourcePath, toggleValue, writeJSON } from "./api";

const PROVIDERS = `${ADMIN_LLM}/providers`;
const MODELS = `${ADMIN_LLM}/models`;
const levels = ["off", "minimal", "low", "medium", "high", "xhigh", "max"] as const;
type Thinking = typeof levels[number];
const thinkingNames: Record<Thinking, string> = { off: "关闭", minimal: "极低", low: "低", medium: "中", high: "高", xhigh: "极高", max: "最大" };
type Modality = "text" | "image";

interface Provider {
  id: string;
  slug: string;
  name: string;
  base_url: string;
  api: string;
  api_key_env?: string;
  api_key_masked?: string;
  api_key_source?: "custom" | "env" | "none";
  has_api_key?: boolean;
  supports_usage_in_streaming: boolean;
  enabled: boolean;
}

interface Model {
  id: string;
  provider_id: string;
  upstream_id: string;
  name: string;
  context_window: number;
  max_tokens: number;
  reasoning: boolean;
  supported_thinking_levels: Thinking[];
  default_thinking: Thinking;
  input: Modality[];
  is_default: boolean;
  sort_order: number;
  enabled: boolean;
}

interface Config { version: string; default_model: string; providers: Provider[]; models: Model[] }
interface ProviderForm {
  id: string; slug: string; name: string; base_url: string; api: string; api_key_env: string;
  api_key: string; clear_api_key: boolean; supports_usage_in_streaming: boolean; enabled: boolean;
}
interface ModelForm extends Omit<Model, "context_window" | "max_tokens" | "sort_order"> {
  context_window: string; max_tokens: string; sort_order: string;
}
const validProviderURL = (value: string) => {
  const raw = value.trim();
  try {
    const url = new URL(raw);
    if (!url.hostname || url.username || url.password || url.search || url.hash || /[\r\n]/.test(raw)) return false;
    if (raw.startsWith("https://")) return true;
    // URL normalizes alternative IPv4 notation, so check the literal host too.
    return /^http:\/\/(?:127\.0\.0\.1|localhost|\[::1\])(?::[0-9]+)?(?:\/|$)/.test(raw);
  } catch { return false; }
};
const newProvider = (): ProviderForm => ({ id: "", slug: "", name: "", base_url: "", api: "openai-completions", api_key_env: "", api_key: "", clear_api_key: false, supports_usage_in_streaming: true, enabled: true });
const newModel = (providerID: string): ModelForm => ({ id: "", provider_id: providerID, upstream_id: "", name: "", context_window: "128000", max_tokens: "8192", reasoning: false, supported_thinking_levels: ["off"], default_thinking: "off", input: ["text"], is_default: false, sort_order: "0", enabled: true });

function keyStatus(provider: Provider) {
  // Never render arbitrary API key strings, even if an unexpected response
  // mistakenly returns a raw value in the preview field.
  const preview = provider.api_key_masked || "";
  const masked = /^(?:sk-)?\*{4}[\w-]{0,4}$/.test(preview) ? preview : "";
  const env = provider.api_key_env || "";
  if (provider.api_key_source === "custom") return <Badge appearance="tint" color="success">{masked || "已配置"}</Badge>;
  if (provider.api_key_source === "env" && /^[A-Z_][A-Z0-9_]*$/.test(env)) return <Badge appearance="outline" color={provider.has_api_key ? "brand" : "warning"}>{`env:$${env}`}</Badge>;
  return <Badge appearance="outline" color="subtle">未配置</Badge>;
}

function positiveInteger(value: string) { return /^\d+$/.test(value) && Number.isSafeInteger(Number(value)) && Number(value) > 0; }
function integer(value: string) { return /^-?\d+$/.test(value) && Number.isSafeInteger(Number(value)); }
function modelKey(model: Model, providers: Provider[]) {
  return `${providers.find(provider => provider.id === model.provider_id)?.slug || model.provider_id}/${model.upstream_id}`;
}

export function SkiffModelsPanel({ client, notify, onError }: PanelProps) {
  const [config, setConfig] = useState<Config>({ version: "", default_model: "", providers: [], models: [] });
  const [tab, setTab] = useState<"providers" | "models">("providers");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [providerForm, setProviderForm] = useState<ProviderForm | null>(null);
  const [modelForm, setModelForm] = useState<ModelForm | null>(null);
  const [deleting, setDeleting] = useState<{ base: string; id: string; name: string } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const result = await client.request<Config>(`${ADMIN_LLM}/config`);
      setConfig({ ...result, providers: result.providers || [], models: result.models || [] });
    } catch (error) { onError(error); }
    finally { setLoading(false); }
  }, [client, onError]);
  useEffect(() => { void load(); }, [load]);

  function changeProvider<K extends keyof ProviderForm>(key: K, value: ProviderForm[K]) {
    setProviderForm(current => current ? { ...current, [key]: value } : current);
  }
  function changeModel<K extends keyof ModelForm>(key: K, value: ModelForm[K]) {
    setModelForm(current => current ? { ...current, [key]: value } : current);
  }
  function editProvider(provider: Provider) {
    // Copy metadata explicitly, never a key or preview into an input.
    setProviderForm({ id: provider.id, slug: provider.slug, name: provider.name, api: provider.api || "openai-completions", base_url: provider.base_url, api_key_env: provider.api_key_env || "", api_key: "", clear_api_key: false, supports_usage_in_streaming: provider.supports_usage_in_streaming, enabled: provider.enabled });
  }
  function isDefault(model: Model) { return config.default_model === modelKey(model, config.providers); }
  function editModel(model: Model) {
    const supported = model.supported_thinking_levels?.length ? model.supported_thinking_levels : ["off" as const];
    setModelForm({ ...model, supported_thinking_levels: supported, default_thinking: supported.includes(model.default_thinking) ? model.default_thinking : supported[0], input: model.input?.length ? model.input : ["text"], context_window: String(model.context_window), max_tokens: String(model.max_tokens), sort_order: String(model.sort_order ?? 0) });
  }
  async function mutate(action: () => Promise<unknown>, close?: () => void, message = "已保存并热生效") {
    if (busy) return;
    setBusy(true);
    try { await action(); close?.(); await load(); notify(message); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }

  const providerValid = providerForm && /^[a-z0-9][a-z0-9_-]{0,95}$/.test(providerForm.slug.trim()) && providerForm.name.trim() && validProviderURL(providerForm.base_url) && providerForm.api.trim() && ((!providerForm.api_key_env.trim()) || /^[A-Z_][A-Z0-9_]*$/.test(providerForm.api_key_env.trim()));
  async function saveProvider(event: FormEvent) {
    event.preventDefault();
    if (!providerForm || !providerValid) return;
    const { id, api_key, clear_api_key, ...metadata } = providerForm;
    await mutate(() => writeJSON(client, PROVIDERS, id, { ...metadata, slug: metadata.slug.trim(), name: metadata.name.trim(), api: metadata.api.trim(), base_url: metadata.base_url.trim(), api_key_env: metadata.api_key_env.trim(), ...(clear_api_key ? { clear_api_key: true } : api_key ? { api_key } : {}) }), () => setProviderForm(null));
  }

  const modelValid = modelForm && modelForm.provider_id && modelForm.upstream_id.trim() && modelForm.name.trim() && positiveInteger(modelForm.context_window) && positiveInteger(modelForm.max_tokens) && Number(modelForm.max_tokens) <= Number(modelForm.context_window) && integer(modelForm.sort_order) && modelForm.input.length > 0 && modelForm.supported_thinking_levels.length > 0 && modelForm.supported_thinking_levels.includes(modelForm.default_thinking);
  async function saveModel(event: FormEvent) {
    event.preventDefault();
    if (!modelForm || !modelValid) return;
    const { id, context_window, max_tokens, sort_order, ...metadata } = modelForm;
    await mutate(() => writeJSON(client, MODELS, id, { ...metadata, upstream_id: metadata.upstream_id.trim(), name: metadata.name.trim(), context_window: Number(context_window), max_tokens: Number(max_tokens), sort_order: Number(sort_order) }), () => setModelForm(null));
  }

  const header = <>
    <PageHeader title="模型配置" loading={loading} actions={<>
      <AutoRevalidate onClick={() => void load()} disabled={loading || busy || Boolean(providerForm || modelForm || deleting)} />
      <HeaderAction label="刷新" appearance="secondary" icon={<ArrowSync20Regular />} onClick={() => { if (!busy && !loading) void load(); }} />
      <HeaderAction label={tab === "providers" ? "新建供应商" : "新建模型"} icon={<Add20Regular />} onClick={() => {
        if (busy) return;
        if (tab === "providers") setProviderForm(newProvider());
        else if (config.providers.length) setModelForm(newModel(config.providers[0].id));
        else notify("请先新建供应商", "info");
      }} />
    </>} />
    <PageTabs id="skiff-model-config" label="模型配置分类" value={tab} tabs={[{ value: "providers", label: "上游供应商", count: config.providers.length }, { value: "models", label: "托管模型", count: config.models.length }]} onChange={setTab} />
  </>;

  return <>
    {tab === "providers" ? <PaginatedList key="providers" items={config.providers} loading={loading} header={header} label="上游供应商列表" emptyText="暂无供应商">
      {rows => <ResponsiveTable headers={["名称", "API 类型", "Base URL", "密钥", "状态", "操作"]}>
        {rows.map(provider => <tr key={provider.id}>
          <td data-label="名称"><div className="primary-cell"><Text weight="semibold">{provider.name}</Text><span className="user-contact">{provider.slug}</span></div></td>
          <td data-label="API 类型"><code>{provider.api}</code></td>
          <td data-label="Base URL"><code>{provider.base_url}</code></td>
          <td data-label="密钥">{keyStatus(provider)}</td>
          <td data-label="状态"><StatusBadge active={provider.enabled} /></td>
          <td data-label="操作" className="action-cell"><Button appearance="subtle" icon={<Edit20Regular />} disabled={busy} onClick={() => editProvider(provider)}>编辑</Button><Button appearance="subtle" className="row-delete" disabled={busy} onClick={() => setDeleting({ base: PROVIDERS, id: provider.id, name: provider.name })}>删除</Button></td>
        </tr>)}
      </ResponsiveTable>}
    </PaginatedList> : <PaginatedList key="models" items={config.models} loading={loading} header={header} label="托管模型列表" emptyText="暂无托管模型">
      {rows => <ResponsiveTable headers={["模型", "供应商", "思考档位", "上下文 / 最大输出", "状态", "操作"]}>
        {rows.map(model => <tr key={model.id}>
          <td data-label="模型"><div className="primary-cell"><Text weight="semibold">{model.name} {isDefault(model) ? <Badge color="brand" appearance="tint">默认</Badge> : null}</Text><code>{modelKey(model, config.providers)}</code></div></td>
          <td data-label="供应商">{config.providers.find(provider => provider.id === model.provider_id)?.name || model.provider_id}</td>
          <td data-label="思考档位"><div className="primary-cell"><span>{(model.supported_thinking_levels || []).map(level => thinkingNames[level] || level).join("、") || "关闭"}</span><Text size={200}>默认：{thinkingNames[model.default_thinking] || "关闭"}</Text></div></td>
          <td data-label="上下文 / 最大输出">{model.context_window?.toLocaleString()} / {model.max_tokens?.toLocaleString()}</td>
          <td data-label="状态"><Switch aria-label={`启用 ${model.name}`} checked={model.enabled} disabled={busy} onChange={(_, data) => void mutate(() => writeJSON(client, MODELS, model.id, { enabled: data.checked }))} /></td>
          <td data-label="操作" className="action-cell">{!isDefault(model) ? <Button appearance="subtle" disabled={busy || !model.enabled || !config.providers.find(provider => provider.id === model.provider_id)?.enabled} onClick={() => void mutate(() => writeJSON(client, MODELS, model.id, { is_default: true }))}>设为默认</Button> : null}<Button appearance="subtle" icon={<Edit20Regular />} disabled={busy} onClick={() => editModel(model)}>编辑</Button><Button appearance="subtle" className="row-delete" disabled={busy} onClick={() => setDeleting({ base: MODELS, id: model.id, name: model.name })}>删除</Button></td>
        </tr>)}
      </ResponsiveTable>}
    </PaginatedList>}

    <FormDrawer open={Boolean(providerForm)} title={providerForm?.id ? "编辑供应商" : "新建供应商"} size="large" onClose={() => !busy && setProviderForm(null)} onSubmit={saveProvider} actions={<DialogActions><Button type="button" disabled={busy} onClick={() => setProviderForm(null)}>取消</Button><Button appearance="primary" type="submit" disabled={busy || !providerValid}>{busy ? "保存中..." : "保存"}</Button></DialogActions>}>
      {providerForm ? <div className="dialog-form form-grid">
        <Field label="名称" required><Input value={providerForm.name} onChange={(_, data) => changeProvider("name", data.value)} /></Field>
        <Field label="Slug" required><Input value={providerForm.slug} placeholder="openai" onChange={(_, data) => changeProvider("slug", data.value)} /></Field>
        <Field className="form-wide" label="Base URL" required validationState={providerForm.base_url && !validProviderURL(providerForm.base_url) ? "error" : "none"} validationMessage={providerForm.base_url && !validProviderURL(providerForm.base_url) ? "远程供应商地址必须以 https:// 开头，仅本机回环地址允许 http://" : undefined}><Input type="url" value={providerForm.base_url} placeholder="https://api.example.com/v1" onChange={(_, data) => changeProvider("base_url", data.value)} /></Field>
        <Field label="API 类型" required><Input value={providerForm.api} maxLength={64} onChange={(_, data) => changeProvider("api", data.value)} /></Field>
        <Field label="API Key 环境变量" hint="例如 OPENAI_API_KEY"><Input value={providerForm.api_key_env} onChange={(_, data) => changeProvider("api_key_env", data.value)} /></Field>
        <Field className="form-wide" label="自定义 API Key" hint={providerForm.id ? "留空保持原密钥" : undefined}><Input type="password" autoComplete="new-password" disabled={providerForm.clear_api_key} value={providerForm.api_key} onChange={(_, data) => changeProvider("api_key", data.value)} /></Field>
        {providerForm.id ? <Checkbox className="form-wide" checked={providerForm.clear_api_key} label="清除自定义密钥" onChange={(_, data) => setProviderForm(current => current ? { ...current, clear_api_key: Boolean(data.checked), api_key: "" } : current)} /> : null}
        <Switch checked={providerForm.supports_usage_in_streaming} label="支持流式用量统计" onChange={(_, data) => changeProvider("supports_usage_in_streaming", data.checked)} />
        <Switch checked={providerForm.enabled} label="启用供应商" onChange={(_, data) => changeProvider("enabled", data.checked)} />
      </div> : null}
    </FormDrawer>

    <FormDrawer open={Boolean(modelForm)} title={modelForm?.id ? "编辑模型" : "新建模型"} size="large" onClose={() => !busy && setModelForm(null)} onSubmit={saveModel} actions={<DialogActions><Button type="button" disabled={busy} onClick={() => setModelForm(null)}>取消</Button><Button appearance="primary" type="submit" disabled={busy || !modelValid}>{busy ? "保存中..." : "保存"}</Button></DialogActions>}>
      {modelForm ? <div className="dialog-form form-grid">
        <Field label="所属供应商" required><Select value={modelForm.provider_id} onChange={event => changeModel("provider_id", event.target.value)}>{config.providers.map(provider => <option key={provider.id} value={provider.id}>{provider.name} ({provider.slug})</option>)}</Select></Field>
        <Field label="上游模型 ID" required><Input value={modelForm.upstream_id} onChange={(_, data) => changeModel("upstream_id", data.value)} /></Field>
        <Field className="form-wide" label="展示名称" required><Input value={modelForm.name} onChange={(_, data) => changeModel("name", data.value)} /></Field>
        <Field label="上下文长度（Token）" required><Input type="number" min={1} value={modelForm.context_window} onChange={(_, data) => changeModel("context_window", data.value)} /></Field>
        <Field label="最大输出（Token）" required><Input type="number" min={1} value={modelForm.max_tokens} onChange={(_, data) => changeModel("max_tokens", data.value)} /></Field>
        <Switch className="form-wide" checked={modelForm.reasoning} label="支持推理" onChange={(_, data) => setModelForm(current => current ? { ...current, reasoning: data.checked, ...(data.checked ? {} : { supported_thinking_levels: ["off"], default_thinking: "off" }) } : current)} />
        <div className="form-wide" role="group" aria-label="支持的思考档位"><div><Text>支持的思考档位</Text></div><div>{levels.map(level => <Checkbox key={level} label={thinkingNames[level]} checked={modelForm.supported_thinking_levels.includes(level)} disabled={!modelForm.reasoning} onChange={(_, data) => setModelForm(current => {
          if (!current) return current;
          const selected = levels.filter(value => toggleValue(current.supported_thinking_levels, level, Boolean(data.checked)).includes(value));
          return { ...current, supported_thinking_levels: selected, default_thinking: selected.includes(current.default_thinking) ? current.default_thinking : selected[0] || "off" };
        })} />)}</div></div>
        <Field label="默认思考档位"><Select value={modelForm.default_thinking} onChange={event => changeModel("default_thinking", event.target.value as Thinking)}>{modelForm.supported_thinking_levels.map(level => <option key={level} value={level}>{thinkingNames[level]}</option>)}</Select></Field>
        <div role="group" aria-label="输入模态"><div><Text>输入模态</Text></div><div>{(["text", "image"] as const).map(mode => <Checkbox key={mode} label={mode === "text" ? "文本" : "图像"} checked={modelForm.input.includes(mode)} onChange={(_, data) => changeModel("input", toggleValue(modelForm.input, mode, Boolean(data.checked)))} />)}</div></div>
        <Field label="排序权重"><Input type="number" value={modelForm.sort_order} onChange={(_, data) => changeModel("sort_order", data.value)} /></Field>
        <div><Switch checked={modelForm.enabled} label="启用模型" onChange={(_, data) => changeModel("enabled", data.checked)} /><Switch checked={modelForm.is_default} disabled={!modelForm.is_default && (!modelForm.enabled || !config.providers.find(provider => provider.id === modelForm.provider_id)?.enabled)} label="设为平台默认模型" onChange={(_, data) => changeModel("is_default", data.checked)} /></div>
      </div> : null}
    </FormDrawer>
    <ConfirmDialog open={Boolean(deleting)} title={deleting?.base === PROVIDERS ? "删除供应商" : "删除模型"} detail={deleting?.base === PROVIDERS ? `确认删除“${deleting.name}”？所属的 ${config.models.filter(model => model.provider_id === deleting.id).length} 个模型将一并删除，后续任务无法再使用。` : `确认删除“${deleting?.name || "该模型"}”？删除后该模型不再可用于后续任务。`} destructive confirmLabel="删除" busy={busy} onCancel={() => !busy && setDeleting(null)} onConfirm={() => { if (deleting) void mutate(() => client.request(resourcePath(deleting.base, deleting.id), { method: "DELETE" }), () => setDeleting(null), "已删除并热生效"); }} />
  </>;
}
