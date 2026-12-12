import { Button, Field, Input, ProgressBar, Select, Text } from "@fluentui/react-components";
import { useCallback, useEffect, useRef, useState } from "react";
import { PaginatedList } from "../../shared/ListView";
import { AccountError } from "../identity/auth";
import { AutoRevalidate, FormDialog, PageHeader, ResponsiveTable } from "../identity/components";
import { type PanelProps } from "../identity/panels/common";
import { ADMIN_CLOUD_STORAGE, resourcePath } from "./api";
import "./cloud-agents.css";
import "./cloud-storage.css";

interface Account {
  user_id: string;
  subject: string;
  display_name: string;
  email: string;
  custom_quota_bytes: number | null;
  effective_quota_bytes: number;
  used_bytes: number;
  bot_used_bytes: number;
  worker_used_bytes: number;
  free_bytes: number;
  updated_at: string;
}
interface Snapshot { default_quota_bytes: number; users: Account[] }
const GiB = 2 ** 30;
const units = {GiB, MiB: 2 ** 20};
type Unit = keyof typeof units;
const t = (zh: string, en: string) => navigator.language.startsWith("en") ? en : zh;
const belowUsed = t("新容量必须大于该用户当前已用空间", "New capacity must exceed this user’s current usage");
function size(bytes: number) {
  const unit = bytes >= GiB ? GiB : bytes >= 2 ** 20 ? 2 ** 20 : bytes >= 1024 ? 1024 : 1;
  return `${Number((bytes / unit).toFixed(2))} ${unit === GiB ? "GiB" : unit === 2 ** 20 ? "MiB" : unit === 1024 ? "KiB" : "B"}`;
}
const name = (user: Account) => user.display_name || user.email || user.subject || user.user_id;

export function SkiffCloudStoragePanel({client, onError, notify}: PanelProps) {
  const [data, setData] = useState<Snapshot>();
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [editing, setEditing] = useState<{user?: Account; value: string; unit: Unit; error?: string}>();
  const load = useCallback(async (q: string) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    try {
      const result = await client.request<Snapshot>(ADMIN_CLOUD_STORAGE + (q ? `?q=${encodeURIComponent(q)}` : ""));
      setData(result);
      setQuery(q);
    } catch (error) { onError(error); }
    finally { pending.current = false; setBusy(false); }
  }, [client, onError]);
  useEffect(() => { void load(""); }, [load]);

  function edit(user?: Account) {
    if (!data) return;
    const bytes = user?.effective_quota_bytes ?? data.default_quota_bytes;
    const unit = bytes >= GiB ? "GiB" : "MiB";
    setEditing({user, unit, value: String(bytes / units[unit])});
  }
  async function save(restore: boolean) {
    if (!editing || !data || pending.current) return;
    const {user, value, unit} = editing;
    const bytes = restore ? data.default_quota_bytes : Math.round(Number(value) * units[unit]);
    const attempted = restore ? String(bytes / units[unit]) : value;
    if (user && attempted.trim() && bytes <= user.used_bytes) return setEditing({...editing, value: attempted, error: belowUsed});
    if (!Number.isSafeInteger(bytes) || bytes < GiB / 16 || bytes > 10240 * GiB) {
      return setEditing({...editing, error: t("容量范围为 64 MiB 至 10 TiB", "Use a capacity between 64 MiB and 10 TiB")});
    }
    pending.current = true;
    setBusy(true);
    try {
      const path = user ? resourcePath(`${ADMIN_CLOUD_STORAGE}/users`, user.user_id) : `${ADMIN_CLOUD_STORAGE}/default`;
      const body = user ? {quota_bytes: restore ? null : bytes} : {default_quota_bytes: bytes};
      await client.request(path, {method: "PATCH", body: JSON.stringify(body)});
      setEditing(undefined);
      notify(t("容量已更新", "Capacity updated"));
    } catch (error) {
      if (error instanceof AccountError && error.payload?.code === "QUOTA_BELOW_USED") {
        const used = error.payload.used_bytes;
        setEditing({...editing, value: attempted, user: user && typeof used === "number" ? {...user, used_bytes: used} : user, error: belowUsed});
      } else onError(error);
      return;
    } finally { pending.current = false; setBusy(false); }
    await load(query);
  }
  const headers = [t("用户", "User"), t("已用 / 容量", "Used / capacity"), t("派派", "Pais"), "Worker", t("可用", "Free"), t("配置", "Source"), t("操作", "Actions")];
  const title = t("云存储", "Cloud storage");
  const user = editing?.user;
  return <>
    <PaginatedList items={data?.users ?? []} label={title} resetKey={query} loading={busy} className="cloud-storage-panel"
      emptyText={t("没有匹配的用户", "No matching users")} header={<>
        <PageHeader title={title} loading={busy} actions={<>
          <AutoRevalidate disabled={busy || !!editing} onClick={() => void load(query)} />
          <Button disabled={!data || busy} onClick={() => edit()}>{t("默认容量", "Default capacity")}{data ? ` · ${size(data.default_quota_bytes)}` : ""}</Button>
        </>} />
        <form className="storage-search" onSubmit={event => { event.preventDefault(); void load(search.trim()); }}>
          <Input type="search" aria-label={t("搜索用户", "Search users")} placeholder={t("用户或 ID", "User or ID")} value={search} onChange={(_, field) => setSearch(field.value)} />
          <Button type="submit" disabled={busy}>{t("搜索", "Search")}</Button>
          {query && <Button disabled={busy} onClick={() => { setSearch(""); void load(""); }}>{t("清除", "Clear")}</Button>}
        </form>
      </>}>
      {rows => <ResponsiveTable headers={headers}>{rows.map(row => <tr key={row.user_id}>
        <td data-label={headers[0]}><div className="storage-user"><Text weight="semibold">{name(row)}</Text><Text size={200}>{row.email && row.email !== name(row) ? row.email : row.user_id}</Text></div></td>
        <td data-label={headers[1]}><div className="storage-meter">{size(row.used_bytes)} / {size(row.effective_quota_bytes)}
          <ProgressBar aria-label={name(row)} value={Math.min(1, row.used_bytes / row.effective_quota_bytes)} color={row.used_bytes > row.effective_quota_bytes ? "error" : "brand"} />
        </div></td>
        <td data-label={headers[2]}>{size(row.bot_used_bytes)}</td><td data-label={headers[3]}>{size(row.worker_used_bytes)}</td>
        <td data-label={headers[4]}>{size(row.free_bytes)}</td>
        <td data-label={headers[5]}>{row.custom_quota_bytes == null ? t("默认", "Default") : t("自定义", "Custom")}</td>
        <td data-label={headers[6]}><Button size="small" disabled={busy} onClick={() => edit(row)}>{t("调容", "Resize")}</Button></td>
      </tr>)}</ResponsiveTable>}
    </PaginatedList>
    {editing && <FormDialog open size="small" onClose={() => !busy && setEditing(undefined)} title={user ? t("调整容量", "Resize storage") : t("默认容量", "Default capacity")}>
      <form className="storage-form" onSubmit={event => {event.preventDefault(); void save(false);}}>
        {user && <div className="storage-user"><Text weight="semibold">{name(user)}</Text><Text>{t("已用", "Used")} {size(user.used_bytes)} · {user.used_bytes.toLocaleString()} B</Text></div>}
        <div className="storage-capacity">
          <Field label={t("容量", "Capacity")} validationMessage={editing.error}>
            <Input autoFocus type="number" step="any" value={editing.value} disabled={busy} onChange={(_, input) => setEditing({user, unit: editing.unit, value: input.value})} />
          </Field>
          <Field label={t("单位", "Unit")}>
            <Select value={editing.unit} disabled={busy} onChange={event => {
              const unit = event.target.value as Unit;
              const value = editing.value ? String(Number(editing.value) * units[editing.unit] / units[unit]) : "";
              setEditing({user, value, unit});
            }}>
              <option>GiB</option><option>MiB</option>
            </Select>
          </Field>
        </div>
        <div className="storage-presets">{[1, 2, 5, 10, 20, 50].map(n => <Button size="small" key={n} disabled={busy} aria-pressed={Number(editing.value) * units[editing.unit] === n * GiB} onClick={() => setEditing({user, unit: "GiB", value: String(n)})}>{n} GiB</Button>)}</div>
        <div className="storage-actions">
          {user?.custom_quota_bytes != null && <Button appearance="subtle" disabled={busy} onClick={() => void save(true)}>{t("恢复默认", "Restore default")}</Button>}
          <Button disabled={busy} onClick={() => setEditing(undefined)}>{t("取消", "Cancel")}</Button>
          <Button type="submit" appearance="primary" disabled={busy}>{t("保存", "Save")}</Button>
        </div>
      </form>
    </FormDialog>}
  </>;
}
