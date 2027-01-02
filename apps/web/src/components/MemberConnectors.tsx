import {InfoNew, useInfoList} from "./PaiInfo";
import { recoverRead } from "../api/recoverRead";
import { useToast } from "./Toast";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Link, Ellipsis, History, KeyRound, MessageSquare, MessagesSquare, Pencil, Send, Trash2, Webhook, Zap } from "lucide-react";
import type { ConnectorKind, ConnectorStatus, MemberConnector, MemberConnectorApi, MemberConnectorResult } from "../api/types";
import type { Lang } from "../preferences";
import { ConnectorForm, connectorName, CopyValue } from "./ConnectorForms";
import { Field, Modal, Section, Toggle } from "./ui";

const translate = (lang: Lang) => (zh: string, en: string) => lang === "zh" ? zh : en;

function signature(valid: boolean | null | undefined, lang: Lang) {
  const t = translate(lang);
  return valid === true ? t("验签通过", "Signature verified") : valid === false ? t("验签失败", "Invalid signature") : t("尚未验签", "Not verified");
}
function deliveryStatus(status: string, lang: Lang) {
  const t = translate(lang);
  if (["success", "succeeded", "completed", "processed", "delivered"].includes(status)) return t("已完成", "Completed");
  if (["accepted", "queued", "pending", "received"].includes(status)) return t("已接收", "Received");
  if (["running", "processing"].includes(status)) return t("处理中", "Processing");
  if (["duplicate", "ignored", "skipped"].includes(status)) return t("已忽略", "Ignored");
  if (["failed", "error", "rejected", "invalid_signature", "rejected_signature", "rate_limited"].includes(status)) return t("失败", "Failed");
  return t("未知状态", "Unknown status");
}
const validSecret = (value: string) => !value || ([...value].length >= 8 && [...value].length <= 512 && value.trim() === value && !/\p{Cc}/u.test(value));

function SecretReset({lang, row, busy, close, submit}: {
  lang: Lang; row: MemberConnector; busy: boolean; close: () => void; submit: (secret?: string) => void;
}) {
  const t = translate(lang);
  const [secret, setSecret] = useState("");
  const [validation, setValidation] = useState("");
  return <Modal className="webhook-form-modal" title={t("轮换密钥", "Rotate secret")} close={close} closeLabel={t("关闭", "Close")}
    dismissible={!busy} onSubmit={e => {
      e.preventDefault();
      if (!validSecret(secret)) {setValidation(t("密钥须为 8–512 字，且首尾不能有空格。", "Use 8–512 characters with no leading or trailing whitespace."));return;}
      setValidation("");submit(secret || undefined);
    }}
    footer={<><button type="button" className="secondary ghost" disabled={busy} onClick={close}>{t("取消", "Cancel")}</button>
      <button type="submit" className="primary" disabled={busy}>{busy ? t("轮换中…", "Rotating…") : t("轮换密钥", "Rotate secret")}</button></>}>
    <p>{t(`「${row.name}」原密钥将立即失效，请同步更新发送方。`, `The old secret for “${row.name}” will stop working immediately. Update the sender as well.`)}</p>
    <Field label={t("自定义签名密钥（可选）", "Custom signing secret (optional)")}><input type="password" autoComplete="new-password" value={secret} onChange={e => {setSecret(e.target.value);setValidation("");}} placeholder={t("留空自动生成", "Generated if left blank")} disabled={busy}/></Field>
    {validation && <p className="webhook-error" role="alert">{validation}</p>}
  </Modal>;
}
function DeleteConnector({lang, row, busy, close, submit}: {
  lang: Lang; row: MemberConnector; busy: boolean; close: () => void; submit: () => void;
}) {
  const t = translate(lang);
  const [confirmation, setConfirmation] = useState("");
  return <Modal className="webhook-form-modal" title={t("删除连接器", "Delete connector")} close={close} closeLabel={t("关闭", "Close")}
    dismissible={!busy} onSubmit={e => {e.preventDefault();if (confirmation === row.name) submit();}}
    footer={<><button type="button" className="secondary ghost" onClick={close} disabled={busy}>{t("取消", "Cancel")}</button>
      <button type="submit" className="danger" disabled={busy || confirmation !== row.name}>{busy ? t("删除中…", "Deleting…") : t("删除", "Delete")}</button></>}>
    <p>{t(`「${row.name}」将停止收发消息，连接配置和投递记录将永久删除。已有话题会保留。`, `The configuration and delivery history for “${row.name}” will be permanently deleted. Existing conversations are retained.`)}</p>
    <Field label={t("输入连接器名称确认删除", "Enter the connector name to confirm")}><input value={confirmation} onChange={e => setConfirmation(e.target.value)} placeholder={row.name} disabled={busy}/></Field>
  </Modal>;
}
function DeliveryHistory({lang, row, close, openSession}: {
  lang: Lang; row: MemberConnector; close: () => void; openSession: (id: string) => void;
}) {
  const t = translate(lang);
  const deliveries = row.deliveries || [];
  return <Modal className="webhook-history-modal" title={t("最近投递记录", "Recent deliveries")} close={close} closeLabel={t("关闭", "Close")}
    footer={<button className="secondary ghost" onClick={close}>{t("关闭", "Close")}</button>}>
    {!deliveries.length ? <p className="section-empty">{t("尚无调用记录", "No deliveries yet")}</p> : deliveries.map(delivery => <article className="webhook-delivery" key={delivery.id}>
      <div className="webhook-delivery-heading"><strong>{delivery.is_sample ? t("测试调用", "Sample call") : t("外部调用", "Webhook call")}</strong>
        <span className="webhook-tag">{deliveryStatus(delivery.status, lang)}</span>
      </div>
      <div className="webhook-delivery-meta"><time dateTime={delivery.created_at}>{new Date(delivery.created_at).toLocaleString(lang)}</time>
        <span className={delivery.signature_valid ? "webhook-verified" : "webhook-error"}>{signature(delivery.signature_valid, lang)}</span></div>
      <small className="muted webhook-event-key" title={delivery.event_key}>{delivery.event_key}</small>
      {delivery.payload_preview && <pre className="webhook-payload">{delivery.payload_preview}</pre>}
      {delivery.error_message && <p className="webhook-error">{delivery.error_message}</p>}
      {delivery.session_id && <button className="webhook-action" onClick={() => openSession(delivery.session_id!)}><MessageSquare size={14}/>{t("查看会话", "View conversation")}</button>}
    </article>)}
  </Modal>;
}

const channels = {feishu: Send, wechat: MessagesSquare, webhook: Webhook};
const states: Record<ConnectorStatus, [string, string]> = {
  connected: ["已连接", "Connected"], connecting: ["连接中", "Connecting"], reconnecting: ["重连中", "Reconnecting"],
  disconnected: ["已断开", "Disconnected"], disabled: ["未启用", "Disabled"], error: ["异常", "Connection error"],
  configured: ["已配置", "Configured"], unconfigured: ["待配置", "Setup required"],
};

function failure(error: unknown, lang: Lang) {
  const t = translate(lang);
  const e = error as {message?: string; status?: number};
  const message = e?.message || "";
  if (/account already connected/i.test(message)) return t("该机器人已连接到另一个连接器。", "This bot is already connected elsewhere.");
  if (/target_url|public HTTPS/i.test(message)) return t("请输入可公开访问的 HTTPS 地址。", "Enter a publicly accessible HTTPS URL.");
  if (/signing_header/i.test(message)) return t("请使用有效的签名请求头名称。", "Enter a valid signing header name.");
  if (/sender/i.test(message)) return t("请检查允许发送者列表，每个 ID 最长 256 字节，最多 1000 个。", "Check the sender list. Use up to 1,000 IDs of 256 bytes each.");
  if (/secret|credentials required/i.test(message)) return t("请检查账号和密钥。", "Check the account ID and secret.");
  if (e?.status === 404) return t("连接器已删除。", "This connector has been deleted.");
  if (e?.status === 409) return t("配置已更新，请重新测试。", "The settings changed. Test the connection again.");
  if (e?.status === 401 || e?.status === 403) return t("请重新登录并检查派派访问权限。", "Sign in again and check your access to this Pai.");
  return t("操作未完成，请检查连接器配置并重试。", "Check the connector settings and try again.");
}

function testFailure(message: string, lang: Lang) {
  const t = translate(lang);
  const http = message.match(/HTTP\s+(\d{3})/i);
  if (http) return t("测试失败", "Test failed") + " · HTTP " + http[1];
  if (/认证|凭据|auth|credential/i.test(message)) return t("认证失败，请检查账号和密钥", "Authentication failed. Check the ID and secret");
  if (/签名|signatur/i.test(message)) return t("签名验证失败", "Signature verification failed");
  if (/超时|timed out/i.test(message)) return t("请求失败或超时", "Request failed or timed out");
  return t("测试失败，请检查配置", "Test failed. Check the settings");
}

type MenuItem = {label: string; icon: ReactNode; action: () => void; danger?: boolean; disabled?: boolean};
function ConnectorMenu({label, children, items, disabled}: {label: string; children: ReactNode; items: MenuItem[]; disabled?: boolean}) {
  const [open, setOpen] = useState(false);
  const [above, setAbove] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!open) return;
    const button = trigger.current!, popup = menu.current!;
    const bounds = button.getBoundingClientRect();
    const panel = button.closest(".panel-scroll")?.getBoundingClientRect();
    const below = (panel?.bottom || window.innerHeight) - bounds.bottom;
    setAbove(below < popup.offsetHeight + 6 && bounds.top - (panel?.top || 0) > below);
    popup.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus({preventScroll: true});
    const outside = (e: Event) => {
      if (!button.contains(e.target as Node) && !popup.contains(e.target as Node)) setOpen(false);
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape") {e.preventDefault(); e.stopPropagation(); setOpen(false); button.focus();}
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
    document.addEventListener("keydown", escape, true);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("focusin", outside);
      document.removeEventListener("keydown", escape, true);
    };
  }, [open]);
  return <div className="connector-menu-wrap">
    <button type="button" ref={trigger} className="icon-button" disabled={disabled} title={label} aria-label={label}
      aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>{children}</button>
    {open && <div className={"connector-kind-menu" + (above ? " above" : "")} role="menu" ref={menu} aria-label={label}
      onKeyDown={e => {
        if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
        e.preventDefault();
        const choices = [...e.currentTarget.querySelectorAll<HTMLButtonElement>("button:not(:disabled)")];
        choices[(choices.indexOf(document.activeElement as HTMLButtonElement) + choices.length + (e.key === "ArrowUp" ? -1 : 1)) % choices.length]?.focus();
      }}>
      {items.map(item => <button type="button" role="menuitem" key={item.label} className={item.danger ? "danger-text" : undefined} disabled={item.disabled}
        onClick={() => {setOpen(false); trigger.current?.focus(); item.action();}}>{item.icon}{item.label}</button>)}
    </div>}
  </div>;
}

type Dialog = {kind: "create"; channel: ConnectorKind} | {kind: "edit" | "rotate" | "history" | "delete"; id: string}
  | {kind: "credentials"; url: string; secret: string};

export function MemberConnectors({phone, wide=false, botId, snapshot, api, lang, syncVersion, unavailable, openSession}: {
  phone?:boolean; wide?:boolean; botId: string; snapshot?: MemberConnector[]; api: MemberConnectorApi; lang: Lang; syncVersion: number;
  unavailable: string; openSession: (id: string) => Promise<boolean>;
}) {
  const t = translate(lang);
  const {show: toast} = useToast();
  const [rows, setRows] = useState(snapshot || []);
  const list=useInfoList(rows,4,wide,lang==="zh");
  const [loading, setLoading] = useState(!snapshot?.length);
  const [dialog, setDialog] = useState<Dialog>();
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState(false);
  const locked = useRef(false), mounted = useRef(true);
  useEffect(() => {mounted.current = true; return () => {mounted.current = false;};}, []);
  useEffect(() => {
    if (busy || unavailable) return;
    return recoverRead(() => api.listBotConnectors(botId), list => {
      setRows(list); setLoadError(false); setLoading(false);
    }, () => { setLoadError(true); setLoading(false); });
  }, [api, botId, syncVersion, busy, unavailable]);
  // The trigger may still be disabled when a save closes the form. Remember
  // the original menu across the one-time result and restore it after unlock.
  const opener = useRef<HTMLElement | null>(null);
  function show(next?: Dialog) {
    if (next && !dialog && document.activeElement instanceof HTMLElement) opener.current = document.activeElement;
    setDialog(next);
  }
  useLayoutEffect(() => {
    if (dialog || busy || !opener.current) return;
    opener.current.focus({preventScroll:true});
    opener.current = null;
  }, [dialog, busy]);
  async function run(action: () => Promise<void>) {
    if (locked.current || unavailable) return;
    locked.current = true; setBusy(true);
    try {await action();}
    catch (e) {if (mounted.current) toast(failure(e, lang), {tone:"error"});}
    finally {
      locked.current = false;
      if (mounted.current) setBusy(false);
    }
  }
  function put(result: MemberConnectorResult) {
    const {inbound_secret, ...row} = result;
    if(dialog?.kind==="create")list.expand();
    setRows(current => current.some(c => c.id === row.id) ? current.map(c => c.id === row.id ? row : c) : [...current, row]);
    show(inbound_secret ? {kind: "credentials", secret: inbound_secret, url: row.config.inbound_url || ""} : undefined);
  }
  async function test(row: MemberConnector) {
    const result = await api.testBotConnector(botId, row.id);
    setRows(current => current.map(c => c.id === row.id ? {...c, last_tested_at: result.tested_at,
      last_test_ok: result.ok, last_test_error: result.ok ? "" : result.message} : c));
    toast(result.ok ? t("连接测试通过", "Connection test passed") : testFailure(result.message, lang),
      {tone:result.ok ? "success" : "error"});
    const status = await api.getBotConnectorStatus(botId, row.id);
    setRows(current => current.map(c => c.id === row.id ? {...c, ...status} : c));
  }
  async function jump(id: string) {
    show();
    try {if (await openSession(id)) return;} catch { /* Show the same retryable message for an unavailable history item. */ }
    toast(t("暂时无法打开会话，请稍后重试。", "Could not open the conversation. Try again."), {tone:"error"});
  }
  const row = dialog && "id" in dialog ? rows.find(c => c.id === dialog.id) : undefined;
  const saving = busy || Boolean(unavailable);
  const status = unavailable || (loading ? t("加载中…", "Loading…") : "");
  const error = loadError && <small className="muted" role="alert">{t("暂不可用", "Unavailable")}</small>;
  const add = <ConnectorMenu label={t("添加连接器", "Add connector")} disabled={saving}
    items={Object.entries(channels).map(([id, Icon]) => {
      const channel = id as ConnectorKind;
      return {label: channel === "webhook" ? t("自定义 Webhook", "Custom Webhook") : connectorName(channel, lang),
        icon: <Icon size={16}/>, action: () => show({kind: "create", channel})};
    })}><InfoNew wide={wide} zh={lang==="zh"}/></ConnectorMenu>;
  const section = <Section title={t("连接器", "Connectors")} action={<>{list.count}{rows.length ? add :
    status ? <span className="muted">{status}</span> : error || add}</>}>
    {!!rows.length && <div className="member-connectors">{list.rows.map(c => {
      const Channel=channels[c.kind];
      const type=connectorName(c.kind,lang);
      const status = states[c.enabled ? c.status : "disabled"] || states.disconnected;
      const items: MenuItem[] = [
        {label: t("测试连接", "Test connection"), icon: <Zap size={15}/>, disabled: !c.configured || saving, action: () => void run(() => test(c))},
        {label: t("编辑", "Edit"), icon: <Pencil size={15}/>, disabled: saving, action: () => show({kind: "edit", id: c.id})},
      ];
      if (c.kind === "webhook" && c.config.inbound_enabled) items.push(
        {label: t("最近投递记录", "Recent deliveries"), icon: <History size={15}/>, action: () => show({kind: "history", id: c.id})},
        {label: t("轮换密钥", "Rotate secret"), icon: <KeyRound size={15}/>, disabled: saving, action: () => show({kind: "rotate", id: c.id})}
      );
      items.push({label: t("删除", "Delete"), icon: <Trash2 size={15}/>, danger: true, disabled: saving, action: () => show({kind: "delete", id: c.id})});
      return <article className="member-connector" key={c.id}>
        <div className="member-connector-heading">
          {wide && <span className="info-channel" title={type} role="img" aria-label={type}><Channel size={15}/></span>}
          <strong title={c.name}>{c.name}</strong>
          {wide ? <span className={"member-connector-status status-"+(c.enabled?c.status:"disabled")}>{t(...status)}</span>
            : !phone && <span className="webhook-tag">{type}</span>}
          <Toggle checked={c.enabled} disabled={saving} label={t("启用", "Enable ") + c.name}
            onChange={enabled => void run(async () => {
              put(await api.updateBotConnector(botId, c.id, {enabled}));
              toast(enabled ? t("连接器已启用", "Connector enabled") : t("连接器已停用", "Connector disabled"), {tone:"success"});
            })}/>
          <ConnectorMenu label={t(c.name + "的操作", c.name + " actions")} items={items} disabled={busy}><Ellipsis size={17}/></ConnectorMenu>
        </div>
        {!wide && <div className="member-connector-status"><span className={"connector-status-dot status-" + (c.enabled ? c.status : "disabled")}/>{phone && connectorName(c.kind, lang) + " · "}{t(...status)}</div>}
        {c.topic_unavailable && <small className="muted">{t("原话题不可用，已恢复主会话。可编辑重选。","The topic is unavailable. New messages go to Main. Edit to choose another.")}</small>}
        {c.last_tested_at && <div className={"member-connector-test" + (c.last_test_ok ? "" : " danger-text")} role="status">
          {c.last_test_ok ? t("测试通过", "Test passed") : testFailure(c.last_test_error || "", lang)}
          {" · "}<time dateTime={c.last_tested_at}>{new Date(c.last_tested_at).toLocaleString(lang, {dateStyle: "short", timeStyle: "short"})}</time>
        </div>}
      </article>;
    })}</div>}
    {list.toggle}
    {(dialog?.kind === "create" || (row && dialog?.kind === "edit")) &&
      <ConnectorForm botId={botId} kind={dialog.kind === "create" ? dialog.channel : row!.kind} row={row} lang={lang} busy={saving} close={() => show()}
        save={(input, patch) => void run(async () => {
          if (row && !Object.keys(patch).length) {show(); return;}
          const result = row ? await api.updateBotConnector(botId, row.id, patch) : await api.createBotConnector(botId, input);
          put(result);
          toast(t("连接器已保存", "Connector saved"), {tone:"success"});
        })}/>}
    {dialog?.kind === "rotate" && row && <SecretReset lang={lang} row={row} busy={saving} close={() => show()}
      submit={secret => void run(async () => {const result = await api.rotateBotConnectorSecret(botId, row.id, secret); put(result); toast(t("密钥已轮换", "Secret rotated"), {tone:"success"});})}/>}
    {dialog?.kind === "credentials" && <Modal className="webhook-credentials-modal" title={t("一次性签名密钥", "One-time signing secret")}
      close={() => show()} closeLabel={t("关闭", "Close")} footer={<button className="primary" onClick={() => show()}>{t("完成", "Done")}</button>}>
      <CopyValue label={t("接收 URL", "Receiving URL")} value={dialog.url} lang={lang}/>
      <CopyValue label={t("签名密钥", "Signing secret")} value={dialog.secret} lang={lang}/>
    </Modal>}
    {dialog?.kind === "history" && row && <DeliveryHistory row={row} lang={lang} close={() => show()} openSession={id => void jump(id)}/>}
    {dialog?.kind === "delete" && row && <DeleteConnector row={row} lang={lang} close={() => show()} busy={saving} submit={() => void run(async () => {
      await api.deleteBotConnector(botId, row.id); setRows(current => current.filter(c => c.id !== row.id)); show();
      toast(t("连接器已删除", "Connector deleted"), {tone:"success"});
    })}/>}
  </Section>;
  return phone ? <div className="pai-setting"><Link size={20}/>{section}</div> : section;
}
