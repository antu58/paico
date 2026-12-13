import { useCallback, useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { Modal } from "../components/overlays";
import { t, writeJSON, type PanelProps, type Profile } from "./api";
import { Button, ConfirmDialog, Field, PageHeader, Refresh, ResponsiveTable, Status, EmptyList } from "./ui";

const path = "/admin/users";
const limit = 20;
export function UsersPanel({client, profile, onError, notify}: PanelProps & {profile: Profile}) {
  const [page, setPage] = useState({users: [] as Profile[], total: 0, offset: 0});
  const [busy, setBusy] = useState(true);
  const [create, setCreate] = useState(false);
  const [target, setTarget] = useState<Profile>();
  const load = useCallback(async (offset: number) => {
    setBusy(true);
    try { setPage(await client.request<typeof page>(`${path}?limit=${limit}&offset=${offset}`)); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }, [client, onError]);
  useEffect(() => { void load(0); }, [load]);
  async function save(id: string, data: object) {
    setBusy(true);
    try {
      await writeJSON(client, path, id, data);
      setCreate(false); setTarget(undefined);
      notify(id ? t("账号已更新", "Account updated") : t("账号已开通", "Account created"));
      await load(id ? page.offset : 0);
    } catch (error) { onError(error); }
    finally { setBusy(false); }
  }
  const add = t("开通账号", "Create account");
  const disable = t("禁用", "Disable");
  const headers = [t("用户", "User"), t("联系方式", "Contact"), t("角色", "Role"), t("状态", "Status"), t("操作", "Actions")];
  return <>
    <PageHeader loading={busy} title={t("用户管理", "Users")} actions={<>
      <Refresh disabled={busy} onClick={() => void load(page.offset)} />
      <Button appearance="primary" icon={<Plus />} onClick={() => setCreate(true)}>{add}</Button>
    </>} />
    {page.users.length ? <ResponsiveTable headers={headers}>{page.users.map(user => <tr key={user.id}>
      <td data-label={headers[0]}>{user.name}</td><td data-label={headers[1]}>{user.email || user.phone}</td>
      <td data-label={headers[2]}>{user.is_admin ? t("管理员", "Administrator") : t("用户", "User")}</td>
      <td data-label={headers[3]}><Status active={!user.disabled}>{user.disabled ? t("已禁用", "Disabled") : t("正常", "Active")}</Status></td>
      <td data-label={headers[4]}><Button disabled={busy || user.id === profile.id} onClick={() => user.disabled ? void save(user.id, {disabled: false}) : setTarget(user)}>{user.disabled ? t("启用", "Enable") : disable}</Button></td>
    </tr>)}</ResponsiveTable> : <EmptyList loading={busy} text={t("暂无用户", "No users")} />}
    {page.total > limit && <div className="ops-pages">
      <Button disabled={!page.offset || busy} onClick={() => void load(page.offset - limit)}>{t("上一页", "Previous")}</Button>
      {1 + page.offset / limit} / {Math.ceil(page.total / limit)}
      <Button disabled={page.offset + limit >= page.total || busy} onClick={() => void load(page.offset + limit)}>{t("下一页", "Next")}</Button>
    </div>}
    {create && <Modal closeLabel={t("关闭", "Close")} className="ops-modal" title={add} close={() => setCreate(false)} dismissible={!busy}
      onSubmit={event => {
        event.preventDefault();
        const data = new FormData(event.currentTarget);
        void save("", {name: String(data.get("name")).trim(), email: String(data.get("email")).trim()});
      }} footer={<Button type="submit" appearance="primary" disabled={busy}>{add}</Button>}>
      <Field label={t("姓名", "Name")}><input required name="name" autoFocus pattern=".*\S.*" /></Field>
      <Field label={t("邮箱", "Email")}><input required type="email" name="email" /></Field>
    </Modal>}
    <ConfirmDialog open={!!target} busy={busy} title={t("禁用账号", "Disable account")} confirmLabel={disable}
      detail={t(`禁用后，${target?.name} 将无法登录。`, `${target?.name} will no longer be able to sign in.`)}
      onCancel={() => setTarget(undefined)} onConfirm={() => target && void save(target.id, {disabled: true})} />
  </>;
}
