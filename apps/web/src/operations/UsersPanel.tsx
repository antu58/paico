import type { UserRowAction, UserStatus } from "../components/HostExtensions";
import { currentLanguage } from "../preferences";
import { useCopyText } from "../components/useCopyText";
import { useCallback, useEffect, useRef, useState } from "react";
import { Plus } from "lucide-react";
import type { PersonalToken } from "../api/account";
import { Modal, Popover } from "../components/overlays";
import { resourcePath, t, writeJSON, type PanelProps, type Profile } from "./api";
import { Button, ConfirmDialog, Field, PageHeader, Refresh, ResponsiveTable, Status, EmptyList, formatDate } from "./ui";

const path = "/admin/users";
const limit = 20;
function More({subject, actions}: {subject: string; actions: readonly UserRowAction[]}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [selected, select] = useState<string>();
  const action = actions.find(a => a.id === selected);
  const lang = currentLanguage();
  const title = t("更多", "More");
  return <>
    <button ref={anchor} className="secondary" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>{title}</button>
    {open && <Popover className="agent-menu" anchor={anchor} label={title} placement="below" close={() => setOpen(false)}>
      {actions.map(a => <button key={a.id} onClick={() => {setOpen(false); select(a.id);}}>{a.label[lang]}</button>)}
    </Popover>}
    {action && <action.Dialog subject={subject} lang={lang} close={() => select(undefined)}/>}
  </>;
}

export function UsersPanel({client, profile, onError, notify, StatusExtra, rowActions}: PanelProps & {
  profile: Profile; StatusExtra?: UserStatus; rowActions?: readonly UserRowAction[];
}) {
  const [page, setPage] = useState({users: [] as Profile[], total: 0, offset: 0});
  const [busy, setBusy] = useState(true);
  const [create, setCreate] = useState(false);
  const [target, setTarget] = useState<Profile>();
  const [tokenUser, setTokenUser] = useState<Profile>();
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
      <td data-label={headers[3]}><Status active={!user.disabled}>{user.disabled ? t("已禁用", "Disabled") : t("正常", "Active")}</Status>
        {StatusExtra && user.sub && <StatusExtra subject={user.sub} lang={currentLanguage()} />}</td>
      <td data-label={headers[4]} className="action-cell">
        {user.sub && !!rowActions?.length && <More key={user.sub} subject={user.sub} actions={rowActions}/>}
        {!user.disabled && <Button appearance="quiet" disabled={busy} onClick={() => setTokenUser(user)}>{t("访问令牌", "Tokens")}</Button>}
        <Button disabled={busy || user.id === profile.id} onClick={() => user.disabled ? void save(user.id, {disabled: false}) : setTarget(user)}>{user.disabled ? t("启用", "Enable") : disable}</Button>
      </td>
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
    {tokenUser && <UserTokens user={tokenUser} client={client} notify={notify} onError={onError} close={() => setTokenUser(undefined)} />}
    <ConfirmDialog open={!!target} busy={busy} title={t("禁用账号", "Disable account")} confirmLabel={disable}
      detail={t(`禁用后，${target?.name} 将无法登录。`, `${target?.name} will no longer be able to sign in.`)}
      onCancel={() => setTarget(undefined)} onConfirm={() => target && void save(target.id, {disabled: true})} />
  </>;
}

function UserTokens({user, client, notify, onError, close}: PanelProps & {user: Profile; close: () => void}) {
  const url = `${resourcePath(path, user.id)}/personal-access-tokens`;
  const [tokens, setTokens] = useState<PersonalToken[]>();
  const [busy, setBusy] = useState(true);
  const [draft, setDraft] = useState<string>();
  const [secret, setSecret] = useState("");
  const [revoke, setRevoke] = useState<PersonalToken>();
  const run = useCallback(async (action: () => Promise<void>) => {
    setBusy(true);
    try { await action(); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }, [onError]);
  const load = useCallback(() => run(async () => {
    const data = await client.request<{personal_access_tokens: PersonalToken[]}>(url);
    setTokens(data.personal_access_tokens);
  }), [client, url, run]);
  useEffect(() => { void load(); }, [load]);

  const owner = user.email || user.phone || user.name;
  const title = `${t("个人访问令牌", "Personal access tokens")} · ${owner}`;
  const copy = useCopyText(currentLanguage(), true);
  const modal = {className: "ops-modal", closeLabel: t("关闭", "Close")};
  const never = t("长期有效", "Never");
  if (!tokens) return <Modal {...modal} title={title} close={close}>
    {busy ? <p role="status">{t("加载中…", "Loading…")}</p> : <Button onClick={load}>{t("重试", "Retry")}</Button>}
  </Modal>;
  if (revoke) return <ConfirmDialog open busy={busy} title={t("撤销令牌", "Revoke token")} confirmLabel={t("确认撤销", "Revoke")}
    detail={t(`撤销后，使用「${revoke.name}」的应用将无法继续访问。`, `Apps using “${revoke.name}” will no longer have access.`)}
    onCancel={() => setRevoke(undefined)} onConfirm={() => run(async () => {
      await client.request(resourcePath(url, revoke.id), {method: "DELETE"});
      setTokens(tokens.filter(row => row.id !== revoke.id));
      setRevoke(undefined);
      notify(t("令牌已撤销", "Token revoked"));
    })} />;
  if (secret) {
    const done = () => setSecret("");
    return <Modal {...modal} key="secret" title={t("个人访问令牌", "Personal access token")} close={done}
      footer={<Button appearance="primary" onClick={done}>{t("完成", "Done")}</Button>}>
      <p>{t("请立即复制并妥善保存，此令牌只显示一次。", "Copy and store this token securely. It is shown only once.")}</p>
      <div className="account-secret"><code>{secret}</code><Button appearance="quiet" onClick={()=>void copy(secret)}>{t("复制", "Copy")}</Button></div>
    </Modal>;
  }
  if (draft !== undefined) {
    const admin = user.is_admin === true;
    const name = draft.trim();
    const tooLong = new TextEncoder().encode(name).length > 100;
    const disabled = busy || !name || tooLong;
    const create = (data: FormData) => run(async () => {
      const {token, ...metadata} = await client.request<PersonalToken & {token: string}>(url, {method: "POST", body: JSON.stringify({
        name, expires_in_days: Number(data.get("days")), admin_enabled: admin && data.has("admin_enabled")
      })});
      setTokens([metadata, ...tokens]);
      setDraft(undefined);
      setSecret(token);
    });
    return <Modal {...modal} key="create" title={`${t("创建个人访问令牌", "Create personal access token")} · ${owner}`} close={() => setDraft(undefined)} dismissible={!busy}
      onSubmit={event => {event.preventDefault(); if (!disabled) void create(new FormData(event.currentTarget));}}
      footer={<Button type="submit" appearance="primary" disabled={disabled}>{busy ? t("创建中…", "Creating…") : t("创建", "Create")}</Button>}>
      <Field label={t("名称", "Name")} validationMessage={tooLong ? t("名称不能超过 100 字节。", "Name must be at most 100 bytes.") : undefined}>
        <input required autoFocus disabled={busy} value={draft} onChange={event => setDraft(event.target.value)} />
      </Field>
      <Field label={t("有效期", "Expiration")}><select name="days" defaultValue={90} disabled={busy}>
        {[30, 90, 180].map(days => <option key={days} value={days}>{t(`${days} 天`, `${days} days`)}</option>)}
        <option value={365}>{t("1 年", "1 year")}</option><option value={0}>{never}</option>
      </select></Field>
      {admin && <label className="check-row"><input type="checkbox" name="admin_enabled" disabled={busy} />{t("允许管理员权限", "Allow admin access")}</label>}
    </Modal>;
  }
  return <Modal {...modal} title={title} close={close}
    footer={<Button appearance="primary" icon={<Plus />} onClick={() => setDraft("")}>{t("创建", "Create")}</Button>}>
    {!tokens.length && <p className="muted">{t("暂无访问令牌", "No access tokens")}</p>}
    {tokens.map(token => <article className="account-token" key={token.id}>
      <div className="account-token-heading"><strong>{token.name}</strong>
        <Status active={token.status === "active"}>{token.status === "active" ? t("有效", "Active") : t("已过期", "Expired")}</Status>
        <Button appearance="quiet" className="danger-text" onClick={() => setRevoke(token)}>{t("撤销", "Revoke")}</Button>
      </div>
      <code>{token.token_prefix}…</code>
      <dl>
        <div><dt>{t("权限", "Permissions")}</dt><dd>{token.admin_enabled ? t("管理员", "Admin") : t("个人访问", "Personal access")}</dd></div>
        <div><dt>{t("有效期", "Expires")}</dt><dd>{token.expires_at ? formatDate(token.expires_at) : never}</dd></div>
        <div><dt>{t("最后使用", "Last used")}</dt><dd>{token.last_used_at ? formatDate(token.last_used_at) : t("从未使用", "Never used")}</dd></div>
      </dl>
    </article>)}
  </Modal>;
}
