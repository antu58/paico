import { useCallback, useEffect, useState } from "react";
import { Modal } from "../components/overlays";
import { t, type PanelProps } from "./api";
import { Button, Field, PageHeader, Refresh, ResponsiveTable, Status, Switch } from "./ui";

const path = "/push/v1/admin/apps/skiff/channels";
const channels = [
  {key: "apns", name: "APNs", fields: ["bundle_id", "team_id", "key_id", "sandbox_key_id"], secrets: ["private_key_p8", "sandbox_private_key_p8"]},
  {key: "fcm", name: "FCM", fields: ["project_id"], secrets: ["service_account_json"]},
  {key: "xiaomi", name: "Xiaomi", fields: ["package_name"], secrets: ["app_secret"]},
  {key: "oppo", name: "OPPO", fields: [], secrets: ["app_key", "master_secret"]},
  {key: "vivo", name: "vivo", fields: ["app_id"], secrets: ["app_key", "app_secret"]},
  {key: "honor", name: "HONOR", fields: ["app_id", "client_id"], secrets: ["client_secret"]},
];
const labels: Record<string, string> = {
  bundle_id: "Bundle ID", team_id: "Team ID", key_id: "Key ID", sandbox_key_id: "Sandbox Key ID",
  private_key_p8: "APNs .p8", sandbox_private_key_p8: "Sandbox .p8", service_account_json: "Service account JSON",
  project_id: "Project ID", package_name: "Package name", app_key: "App Key", master_secret: "Master Secret",
  app_id: "App ID", app_secret: "App Secret", client_id: "Client ID", client_secret: "Client Secret",
};
interface Config {
  channel: string; enabled: boolean; environment: string; credentials_configured: boolean;
  public_config: Record<string, string>;
}
export function PushPanel({client, notify, onError}: PanelProps) {
  const [configs, setConfigs] = useState<Config[]>();
  const [busy, setBusy] = useState(true);
  const [editing, setEditing] = useState<typeof channels[number]>();
  const [enabled, setEnabled] = useState(false);
  const [clearSandbox, setClearSandbox] = useState(false);
  const load = useCallback(async () => {
    setBusy(true);
    try { setConfigs((await client.request<{channels: Config[]}>(path)).channels || []); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }, [client, onError]);
  useEffect(() => { void load(); }, [load]);
  const config = configs?.find(row => row.channel === editing?.key);
  async function save(data: FormData) {
    if (!editing || busy) return;
    const read = (key: string) => String(data.get(key) || "").trim();
    const public_config = {...config?.public_config};
    for (const key of editing.fields) public_config[key] = read(key);
    const credentials = Object.fromEntries(editing.secrets.filter(read).map(key => [key, read(key)]));
    setBusy(true);
    try {
      await client.request(`${path}/${editing.key}`, {method: "PUT", body: JSON.stringify({
        enabled, environment: read("environment") || config?.environment || "production",
        public_config, credentials, clear_sandbox_credentials: clearSandbox,
      })});
      setEditing(undefined); notify(t("已保存", "Saved")); await load();
    } catch (error) { onError(error); }
    finally { setBusy(false); }
  }
  const headers = [t("通道", "Channel"), t("凭据", "Credentials"), t("状态", "Status"), t("操作", "Actions")];
  return <>
    <PageHeader loading={busy} title={t("消息推送", "Push notifications")} actions={<Refresh disabled={busy} onClick={() => void load()} />} />
    <ResponsiveTable headers={headers}>{channels.map(channel => {
      const row = configs?.find(item => item.channel === channel.key);
      return <tr key={channel.key}><td data-label={headers[0]}>{channel.name}</td>
        <td data-label={headers[1]}>{!configs ? "—" : row?.credentials_configured ? t("已配置", "Configured") : t("未配置", "Not configured")}</td>
        <td data-label={headers[2]}>{!configs ? "—" : <Status active={!!row?.enabled}>{row?.enabled ? t("已启用", "Enabled") : t("已停用", "Off")}</Status>}</td>
        <td data-label={headers[3]}><Button disabled={busy || !configs} onClick={() => {
          setEditing(channel); setEnabled(!!row?.enabled); setClearSandbox(false);
        }}>{t("配置", "Configure")}</Button></td></tr>;
    })}</ResponsiveTable>
    {editing && <Modal closeLabel={t("关闭", "Close")} title={editing.name} className="ops-modal" close={() => setEditing(undefined)} dismissible={!busy}
      onSubmit={event => {event.preventDefault(); void save(new FormData(event.currentTarget));}}
      footer={<Button type="submit" appearance="primary" disabled={busy}>{t("保存", "Save")}</Button>}>
      <Switch label={t("启用", "Enabled")} checked={enabled} onChange={setEnabled} />
      {editing.key === "apns" && <Field label={t("环境", "Environment")}><select name="environment" defaultValue={config?.environment || "production"}>
        <option value="production">Production</option><option value="sandbox">Sandbox</option></select></Field>}
      {editing.fields.map(key => <Field key={key} label={labels[key]}><input name={key} disabled={clearSandbox && key === "sandbox_key_id"} defaultValue={config?.public_config?.[key] || ""} /></Field>)}
      {editing.secrets.map(key => {
        const props = {name: key, autoComplete: "off", placeholder: config?.credentials_configured ? t("留空保留原凭据", "Leave blank to keep") : ""};
        return <Field key={key} label={labels[key]}>{/p8|json/.test(key) ? <textarea {...props} spellCheck={false} disabled={clearSandbox && key.startsWith("sandbox")} /> : <input {...props} type="password" />}</Field>;
      })}
      {editing.key === "apns" && config?.public_config?.sandbox_key_id && <Switch label={t("移除沙箱凭据", "Remove sandbox credentials")} checked={clearSandbox} onChange={setClearSandbox} />}
    </Modal>}
  </>;
}
