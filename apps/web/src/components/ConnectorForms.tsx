import { useCopyText } from "./useCopyText";
import { useEffect, useState } from "react";
import { recoverRead } from "../api/recoverRead";
import { useTopics } from "../api/topics";
import type { Session } from "../api/models";
import { Copy } from "lucide-react";
import type { ConnectorEvent, ConnectorKind, MemberConnector, MemberConnectorInput, MemberConnectorPatch, WebhookAdapter } from "../api/types";
import type { Lang } from "../preferences";
import { Field, IconButton, Modal, Toggle } from "./ui";

export const connectorName = (kind: ConnectorKind, lang: Lang) =>
  ({feishu: lang === "zh" ? "飞书" : "Feishu", wechat: lang === "zh" ? "企业微信" : "WeCom", webhook: "Webhook"})[kind];

const adapters: Record<WebhookAdapter, string> = {
  standard: "Generic", github: "GitHub", gitlab: "GitLab", sentry: "Sentry", linear: "Linear", pagerduty: "PagerDuty", stripe: "Stripe",
};
const events: [ConnectorEvent, string, string][] = [
  ["worker.completed", "任务完成", "Task completed"],
  ["worker.failed", "任务失败", "Task failed"],
  ["schedule.failed", "定时任务失败", "Scheduled task failed"],
  ["bot.send", "允许派派主动外发", "Allow Pai to send"],
];

export function CopyValue({label, value, lang}: {label: string; value: string; lang: Lang}) {
  const copy = useCopyText(lang, true);
  return <div className="webhook-credential">
    <div className="webhook-credential-label">{label}</div>
    <div className="webhook-credential-value"><pre>{value}</pre>
      <IconButton label={lang === "zh" ? "复制" + label : "Copy " + label.toLowerCase()} onClick={() => void copy(value)}><Copy size={15}/></IconButton>
    </div>
  </div>;
}

function SwitchRow({label, checked, change}: {label: string; checked: boolean; change: (v: boolean) => void}) {
  return <div className="connector-enable"><span>{label}</span><Toggle label={label} checked={checked} onChange={change}/></div>;
}

type FormProps = {
  botId: string; kind: ConnectorKind; lang: Lang; row?: MemberConnector; busy: boolean; close: () => void;
  save: (input: MemberConnectorInput, patch: MemberConnectorPatch) => void;
};

export function ConnectorForm({botId, kind, lang, row, busy, close, save}: FormProps) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [base] = useState(row);
  const original = base?.config;
  const [name, setName] = useState(base?.name || "");
  const [enabled, setEnabled] = useState(base?.enabled ?? true);
  const [providerId, setProviderId] = useState((kind === "wechat" ? original?.bot_id : original?.app_id) || "");
  const [providerSecret, setProviderSecret] = useState("");
  const [senders, setSenders] = useState(original?.allowed_senders?.join("\n") || "");
  const [inbound, setInbound] = useState(original?.inbound_enabled ?? true);
  const [outbound, setOutbound] = useState(original?.outbound_enabled ?? false);
  const [adapter, setAdapter] = useState(original?.adapter || "standard");
  const incoming = kind !== "webhook" || inbound;
  const {page, version} = useTopics();
  const [topics, setTopics] = useState<Session[] | null>();
  const [choice, setChoice] = useState<string>();
  const topic = choice ?? row?.default_topic_id ?? "";
  useEffect(() => {
    if (!incoming) return;
    return recoverRead(async signal => {
      const all: Session[] = [];
      while (!signal.aborted) {
        const next = await page(botId, "active", all.length);
        all.push(...next.items);
        if (!next.has_more) break;
      }
      return all;
    }, setTopics, () => setTopics(null));
  }, [botId, incoming, page, version]);
  const [trust, setTrust] = useState(base?.trust_mode || "require_approval");
  const [proof,setProof]=useState("");
  const [rate, setRate] = useState(String(original?.rate_limit_per_hour ?? 60));
  const [target, setTarget] = useState(original?.target_url || "");
  const [method, setMethod] = useState(original?.http_method || "POST");
  const [header, setHeader] = useState(original?.signing_header || "X-Skiff-Signature-256");
  const [signingSecret, setSigningSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const [callback, setCallback] = useState(original?.reply_callback || false);
  const [selected, setSelected] = useState(original?.events || []);
  const configured = kind === "wechat" ? original?.has_secret : original?.has_app_secret;
  const keepSecret = t("已配置，留空保留", "Configured · leave blank to keep");
  const title = (base ? t("编辑", "Edit ") : t("添加", "Add ")) + (lang === "zh" && kind === "webhook" ? " " : "") + connectorName(kind, lang);
  const invalidDirection = kind === "webhook" && !inbound && !outbound;
  function submit() {
    if (!name.trim() || invalidDirection || busy) return;
    const config: MemberConnectorInput["config"] = {};
    if (kind === "webhook") {
      config.inbound_enabled = inbound;
      config.outbound_enabled = outbound;
      if (inbound) Object.assign(config, {adapter, rate_limit_per_hour: Number(rate)});
      config.reply_callback = inbound && outbound && callback;
      if (outbound) {
        Object.assign(config, {target_url: target.trim(), http_method: method, signing_header: header.trim(), events: selected});
        if (clearSecret || signingSecret) config.outbound_secret = clearSecret ? "" : signingSecret;
      }
    } else {
      config[kind === "wechat" ? "bot_id" : "app_id"] = providerId.trim();
      if (providerSecret.trim()) config[kind === "wechat" ? "secret" : "app_secret"] = providerSecret;
      config.allowed_senders = [...new Set(senders.split(/[,，\n]/).map(s => s.trim()).filter(Boolean))];
    }
    const input = {kind, name: name.trim(), enabled, config, trust_mode:trust,
      ...(incoming && topic ? {default_topic_id:topic} : {})};
    const changed = Object.fromEntries(Object.entries(config).filter(([k, v]) =>
      JSON.stringify(v) !== JSON.stringify(original?.[k as keyof typeof original])));
    const patch = {
      ...(incoming && topic !== (row?.default_topic_id ?? "") ? {default_topic_id:topic} : {}),
      ...(trust !== (base?.trust_mode||"require_approval") ? {trust_mode: trust} : {}),
      ...(trust==="full_trust"&&proof.trim()?{binding_code:proof.trim()}:{}),
      ...(Object.keys(changed).length ? {config: changed} : {}),
      ...(enabled !== base?.enabled ? {enabled} : {}),
      ...(input.name !== base?.name ? {name: input.name} : {}),
    };
    save(input, patch);
  }
  return <Modal className="connector-config-modal" title={title} closeLabel={t("关闭", "Close")} close={close} dismissible={!busy}
    onSubmit={e => {e.preventDefault(); submit();}}
    footer={<><button type="button" className="secondary ghost" disabled={busy} onClick={close}>{t("取消", "Cancel")}</button>
      <button className="primary" type="submit" disabled={busy || invalidDirection || !name.trim()}>
        {base ? t("保存", "Save") : t("创建", "Create")}</button></>}>
    <fieldset disabled={busy} className="member-connector-fields">
      <Field label={t("名称", "Name")}><input autoFocus required maxLength={120} value={name} onChange={e => setName(e.target.value)}/></Field>
      <SwitchRow label={t("启用连接器", "Enable connector")} checked={enabled} change={setEnabled}/>
      {incoming && <>
        <Field label={t("默认入口","Default destination")}>
          <select aria-label={t("默认入口","Default destination")} value={topic} disabled={!topics} onChange={e=>setChoice(e.target.value)}>
            <option value="">{t("主会话","Main")}</option>
            {topics?.map(s=><option key={s.session_id} value={s.session_id}>{s.title}</option>)}
          </select>
        </Field>
        {topics === null && <small role="alert">{t("话题加载失败，请重新打开。","Couldn't load topics. Reopen to retry.")}</small>}
        {row?.topic_unavailable && !topic && <small>{t("原话题不可用，已恢复主会话，可重新选择。","The topic is unavailable. New messages go to Main until you choose another.")}</small>}
        <Field label={t("入口信任","Incoming requests")}><select aria-label={t("入口信任","Incoming requests")} value={trust} onChange={e=>setTrust(e.target.value as typeof trust)}>
          <option value="require_approval">{t("需要审批","Require approval")}</option>
          <option value="bot_judged">{t("替我判断","Let Pai decide")}</option>
          <option value="full_trust" disabled={kind==="webhook"||!base}>{t("完全信任","Full trust")}</option>
        </select></Field>
        {trust==="bot_judged"&&<small>{t("派派可读取记忆并直接处理请求。请只接入可信来源。","Pai can read memory and handle requests directly. Use trusted sources only.")}</small>}
        {trust==="full_trust"&&<>
          <small>{t("此私聊等同本人操作。","This private chat acts as you.")} {base?.bound_sender}</small>
          {!base?.bound_sender&&<Field label={t("私聊发送 /bind 获取验证码","Send /bind in private chat for a code")}><input type="password" autoComplete="off" required value={proof} onChange={e=>setProof(e.target.value)}/></Field>}
        </>}
      </>}
      {kind !== "webhook" ? <>
        <Field label={kind === "wechat" ? t("智能机器人 ID", "WeCom bot ID") : "App ID"}>
          <input required={enabled} maxLength={256} value={providerId} onChange={e => setProviderId(e.target.value)}/></Field>
        <Field label={kind === "wechat" ? "Secret" : "App Secret"}><input required={enabled && !configured} type="password" autoComplete="new-password"
          value={providerSecret} placeholder={configured ? keepSecret : undefined} onChange={e => setProviderSecret(e.target.value)}/></Field>
        <Field label={t("允许发送者（可选）", "Allowed senders (optional)")}><textarea rows={2} value={senders}
          placeholder={t("发送者 ID，以逗号或换行分隔", "Sender IDs, separated by commas or new lines")} onChange={e => setSenders(e.target.value)}/></Field>
      </> : <>
        <div className="connector-direction">
          <SwitchRow label={t("接收外部调用", "Receive incoming requests")} checked={inbound} change={setInbound}/>
          {inbound && <div className="connector-field-grid">
            <Field label={t("来源适配器", "Source adapter")}><select aria-label={t("来源适配器", "Source adapter")} value={adapter} onChange={e => setAdapter(e.target.value as WebhookAdapter)}>
              {Object.entries(adapters).map(([id, label]) => <option key={id} value={id}>{id === "standard" ? t("通用", "Generic") : label}</option>)}</select></Field>
            <Field label={t("每小时调用上限", "Calls per hour")}><input type="number" min={1} max={300} step={1} required value={rate} onChange={e => setRate(e.target.value)}/></Field>
            {row?.config.inbound_url && <div className="connector-wide-field">
              <CopyValue label={t("接收 URL", "Receiving URL")} value={row.config.inbound_url} lang={lang}/>
              <small>{t("入站签名密钥", "Inbound signing secret")} · {row.config.inbound_secret_hint}</small>
            </div>}
          </div>}
        </div>
        <div className="connector-direction">
          <SwitchRow label={t("向外发送消息", "Send outgoing messages")} checked={outbound} change={setOutbound}/>
          {outbound && <div className="connector-field-grid connector-outgoing-fields">
            <div className="connector-wide-field"><Field label={t("目标 HTTPS URL", "Target HTTPS URL")}><input required type="url" pattern="https://.+" placeholder="https://"
              value={target} onChange={e => setTarget(e.target.value)}/></Field></div>
            <Field label={t("请求方法", "HTTP method")}><select aria-label={t("请求方法", "HTTP method")} value={method} onChange={e => setMethod(e.target.value as typeof method)}><option>POST</option><option>PUT</option></select></Field>
            <Field label={t("签名请求头", "Signature header")}><input required value={header} onChange={e => setHeader(e.target.value)}/></Field>
            <div className="connector-wide-field"><Field label={t("出站签名密钥（可选）", "Outbound signing secret (optional)")}><input type="password" autoComplete="new-password"
              disabled={clearSecret} placeholder={original?.has_outbound_secret && !clearSecret ? keepSecret : undefined}
              value={signingSecret} onChange={e => setSigningSecret(e.target.value)}/></Field>
              {original?.has_outbound_secret && <label className="check-row"><input type="checkbox" checked={clearSecret} onChange={e => setClearSecret(e.target.checked)}/>{t("清除已存密钥", "Clear saved secret")}</label>}
            </div>
            <fieldset className="connector-subscriptions connector-wide-field"><legend>{t("推送时机", "Send on")}</legend>
              {inbound && <label className="check-row"><input type="checkbox" checked={callback} onChange={e => setCallback(e.target.checked)}/>{t("入站完成后回传回复", "Return reply after an incoming request")}</label>}
              <div className="connector-events">{events.map(([id, zh, en]) => <label key={id} className="check-row">
                <input type="checkbox" checked={selected.includes(id)} onChange={e => setSelected(e.target.checked ? [...selected, id] : selected.filter(v => v !== id))}/>{t(zh, en)}
              </label>)}</div>
            </fieldset>
          </div>}
        </div>
        {invalidDirection && <small className="webhook-error" role="alert">{t("请选择至少一个方向。", "Choose at least one direction.")}</small>}
      </>}
    </fieldset>
  </Modal>;
}
