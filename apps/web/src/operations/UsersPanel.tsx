import type { UserRowAction } from "../components/HostExtensions";
import { currentLanguage } from "../preferences";
import { useCopyText } from "../components/useCopyText";
import { recoverRead } from "../api/recoverRead";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { ChevronDown, Plus, Search } from "lucide-react";
import type { PersonalToken } from "../api/account";
import { Modal, Popover } from "../components/overlays";
import { resourcePath, t, writeJSON, type PanelProps, type Profile } from "./api";
import { Button, ConfirmDialog, Field, PageHeader, usePanelRead, ResponsiveTable, Status, EmptyList, formatDate } from "./ui";

const path = "/admin/users";
const limit = 20;
type Selection = {user: Profile; action: string; opener: HTMLButtonElement; scroll: number};
type Change = {user: Profile; kind: "grant" | "revoke" | "disable"};
const changeTitle = (kind: Change["kind"]) => ({
  grant: t("设为管理员", "Make administrator"),
  revoke: t("取消管理员", "Remove administrator"),
  disable: t("禁用账号", "Disable account"),
})[kind];

function More({user, busy, lock, actions, select, change, tokens, enable, roles}: {
  user: Profile; busy: boolean; lock?: string; actions?: readonly UserRowAction[];
  select: (selection: Selection) => void; change: (target: Change) => void; roles: () => void; tokens: () => void; enable: () => void;
}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const lang = currentLanguage();
  const title = t(user.name + "的更多操作", "More actions for " + user.name);
  const role = user.is_admin ? "revoke" : "grant";
  const roleLock = lock || (user.disabled ? t("账号已禁用", "Account disabled") : undefined);
  useLayoutEffect(() => {
    if (open) menu.current?.querySelector<HTMLButtonElement>("button:enabled")?.focus({preventScroll:true});
  }, [open, actions]);
  function choose(run?: () => void) {
    setOpen(false);
    anchor.current?.focus({preventScroll:true});
    run?.();
  }
  function navigate(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Tab") return choose();
    const options = [...event.currentTarget.querySelectorAll<HTMLButtonElement>("button:enabled")];
    const i = options.indexOf(document.activeElement as HTMLButtonElement);
    const next = {ArrowUp: i-1, ArrowDown: i+1, Home: 0, End: options.length-1}[event.key];
    if (next === undefined) return;
    event.preventDefault();
    options[(next + options.length) % options.length]?.focus();
  }
  return <>
    <button type="button" className="secondary ghost" ref={anchor} disabled={busy} aria-label={title} aria-haspopup="menu" aria-expanded={open}
      onKeyDown={event => { if (event.key === "ArrowDown") {event.preventDefault(); setOpen(true);} }}
      onClick={() => setOpen(!open)}>{t("更多", "More")}<ChevronDown aria-hidden /></button>
    {open && <Popover className="ops-user-menu" anchor={anchor} label={title} placement="below" autoFocus={false} close={() => setOpen(false)}>
      <div ref={menu} role="menu" aria-label={title} className="agent-menu" onKeyDown={navigate}>
        <button role="menuitem" disabled={!!roleLock} title={roleLock} onClick={() => choose(() => change({user, kind:role}))}>{changeTitle(role)}</button>
        {actions?.map(a => <button role="menuitem" key={a.id} onClick={() => choose(() => select({action:a.id, user, opener:anchor.current!, scroll:anchor.current!.closest('main')?.scrollTop ?? 0}))}>{a.label[lang]}</button>)}
        <hr />
        {!user.disabled && <button role="menuitem" onClick={() => choose(tokens)}>{t("访问令牌", "Tokens")}</button>}
        {!user.disabled && !user.is_admin && <button role="menuitem" onClick={() => choose(roles)}>{t("运维权限","Operations roles")}</button>}
        <button role="menuitem" disabled={!!lock} title={lock} className={user.disabled ? undefined : "danger"}
          onClick={() => choose(user.disabled ? enable : () => change({user, kind:"disable"}))}>
          {user.disabled ? t("启用账号", "Enable account") : changeTitle("disable")}
        </button>
      </div>
    </Popover>}
  </>;
}

export function UsersPanel({client, profile, onError, notify, rowActions}: PanelProps & {
  profile: Profile; rowActions?: readonly UserRowAction[];
}) {
  const [page, setPage] = useState({users: [] as Profile[], total: 0, offset: 0});
  const [query, setQuery] = useState("");
  const [writing, setWriting] = useState(false);
  const [loading, setLoading] = useState(true);
  const busy = writing || loading;
  const [create, setCreate] = useState(false);
  const [selection, select] = useState<Selection>();
  const action = rowActions?.find(a => a.id === selection?.action);
  const closeAction = useCallback(() => {
    select(undefined);
    if (selection) requestAnimationFrame(() => {
      const main = selection.opener.closest("main");
      if (main) main.scrollTop = selection.scroll;
      selection.opener.focus({preventScroll:true});
    });
  }, [selection]);
  useLayoutEffect(() => {
    if (selection && !action) closeAction();
    else if (selection) {
      const main = selection.opener.closest("main");
      if (main) main.scrollTop = 0;
    }
  }, [selection, action, closeAction]);
  const [target, setTarget] = useState<Change>();
  const [roleUser, setRoleUser] = useState<Profile>();
  const [tokenUser, setTokenUser] = useState<Profile>();
  const [offset, setOffset] = useState(0);
  usePanelRead<typeof page>(client, `${path}?limit=${limit}&offset=${offset}`, data => {
    setPage(data); setLoading(false);
  }, error => { setLoading(false); onError(error); }, writing, Boolean(create || selection || target || tokenUser || roleUser));
  async function save(id: string, data: object) {
    if (busy) return;
    setWriting(true);
    try {
      const updated = await writeJSON<Profile>(client, path, id, data);
      if (id && updated?.id === id) {
        setPage(previous => ({...previous, users:previous.users.map(user => user.id === id ? updated : user)}));
      }
      setCreate(false);
      notify(id ? t("账号已更新", "Account updated") : t("账号已开通", "Account created"));
      if (!id) { setQuery(""); setOffset(0); }
    } catch (error) { onError(error); }
    finally { setTarget(undefined); setWriting(false); }
  }
  const add = t("开通账号", "Create account");
  const search = t("搜索本页姓名或联系方式", "Search this page by name or contact");
  const headers = [t("用户", "User"), t("联系方式", "Contact"), t("角色", "Role"), t("状态", "Status"), t("操作", "Actions")];
  // The API is paged. A single administrator on a partial page need not be the last one.
  const soleAdmin = page.total === page.users.length && page.users.filter(u => u.is_admin && !u.disabled).length === 1;
  const term = query.trim().toLowerCase();
  const users = page.users.filter(user => !term || [user.name,user.email,user.phone].some(value => value?.toLowerCase().includes(term)));
  const list = <>
    <PageHeader loading={busy} title={t("用户管理", "Users")} actions={<>
      <label className="task-search"><Search aria-hidden /><input type="search" placeholder={search} aria-label={search}
        value={query} onChange={event=>setQuery(event.target.value)} /></label>
      <Button appearance="primary" icon={<Plus />} disabled={busy && !create} onClick={() => setCreate(true)}>{add}</Button>
    </>} />
    {users.length ? <ResponsiveTable headers={headers}>{users.map(user => {
      const self = user.id === profile.id;
      const lock = soleAdmin && user.is_admin && !user.disabled ? t("需保留一名启用的管理员", "Keep at least one active administrator") :
        self ? t("不能更改自己的权限或禁用自己", "You cannot change your own role or disable your account") : undefined;
      return <tr key={user.id}>
        <td data-label={headers[0]}><div className="ops-user"><span aria-hidden>{Array.from(user.name || "")[0]}</span>
          {user.name}{self && <small>{t("我", "You")}</small>}</div></td>
        <td data-label={headers[1]}>{user.email || user.phone || "—"}</td>
        <td data-label={headers[2]}>{user.is_admin ? t("管理员", "Administrator") : t("用户", "User")}</td>
        <td data-label={headers[3]}><Status active={!user.disabled}>{user.disabled ? t("已禁用", "Disabled") : t("正常", "Active")}</Status></td>
        <td data-label={headers[4]} className="action-cell">
          <More key={user.sub} user={user} busy={busy && !target} lock={lock} actions={user.sub?.trim() ? rowActions : undefined}
            select={select} change={setTarget} roles={() => setRoleUser(user)} tokens={() => setTokenUser(user)} enable={() => void save(user.id, {disabled:false})} />
        </td>
      </tr>;
    })}</ResponsiveTable> : <EmptyList loading={busy} text={term ? t("本页没有匹配的用户", "No matches on this page") : t("暂无用户", "No users")} />}
    {page.total > limit && <div className="ops-pages">
      <Button disabled={!page.offset || busy} onClick={() => {setQuery(""); setOffset(page.offset - limit);}}>{t("上一页", "Previous")}</Button>
      {1 + page.offset / limit} / {Math.ceil(page.total / limit)}
      <Button disabled={page.offset + limit >= page.total || busy} onClick={() => {setQuery(""); setOffset(page.offset + limit);}}>{t("下一页", "Next")}</Button>
    </div>}
  </>;
  return <>
    <div hidden={!!action} style={action ? undefined : {display:"contents"}}>{list}</div>
    {selection && action && <action.Dialog subject={selection.user.sub!} name={selection.user.name} email={selection.user.email} lang={currentLanguage()} close={closeAction} />}
    {create && <Modal closeLabel={t("关闭", "Close")} className="ops-modal" title={add} close={() => setCreate(false)} dismissible={!busy}
      onSubmit={event => {
        event.preventDefault();
        const data = new FormData(event.currentTarget);
        void save("", {name: String(data.get("name")).trim(), email: String(data.get("email")).trim()});
      }} footer={<Button type="submit" appearance="primary" disabled={busy}>{add}</Button>}>
      <Field label={t("姓名", "Name")}><input required name="name" autoFocus pattern=".*\S.*" /></Field>
      <Field label={t("邮箱", "Email")}><input required type="email" name="email" /></Field>
    </Modal>}
    {roleUser && <UserRoles user={roleUser} client={client} notify={notify} onError={onError} close={() => setRoleUser(undefined)} />}
    {tokenUser && <UserTokens user={tokenUser} client={client} notify={notify} onError={onError} close={() => setTokenUser(undefined)} />}
    {target && <ConfirmDialog open busy={busy} title={changeTitle(target.kind)} confirmLabel={changeTitle(target.kind)}
      danger={target.kind !== "grant"}
      detail={target.kind === "disable" ? t(`禁用后，${target.user.name} 将无法登录。`, `${target.user.name} will no longer be able to sign in.`) :
        target.kind === "grant" ? t(`确认将 ${target.user.name} 设为管理员？`, `Make ${target.user.name} an administrator?`) :
        t(`取消 ${target.user.name} 的管理员权限？对方将立即下线。`, `Remove administrator access for ${target.user.name}? They will be signed out immediately.`)}
      onCancel={() => setTarget(undefined)}
      onConfirm={() => void save(target.user.id, target.kind === "disable" ? {disabled:true} : {is_admin:target.kind === "grant"})} />}
  </>;
}

function UserRoles({user,client,notify,onError,close}: PanelProps & {user:Profile; close:()=>void}) {
  const url = `${resourcePath(path,user.id)}/roles`;
  const [roles,setRoles] = useState<string[] | null>();
  const [saving,setSaving] = useState(false);
  useEffect(() => recoverRead(signal => client.request<{roles:string[]}>(url,{signal}),
    data => setRoles(data.roles), error => { setRoles(null); onError(error); }), [client,url,onError]);
  async function save(data: FormData) {
    if (!roles || saving) return;
    setSaving(true);
    try {
      await client.request(url,{method:"PUT",body:JSON.stringify({roles:data.getAll("role")})});
      notify(t("运维权限已更新","Operations roles updated"));
      close();
    } catch (error) { onError(error); setSaving(false); }
  }
  return <Modal className="ops-modal" closeLabel={t("关闭","Close")} close={close} dismissible={!saving}
    title={t("运维权限","Operations roles") + " · " + user.name}
    onSubmit={event => {event.preventDefault(); void save(new FormData(event.currentTarget));}}
    footer={<Button type="submit" appearance="primary" disabled={!roles || saving}>{saving ? t("保存中…","Saving…") : t("保存","Save")}</Button>}>
    {roles ? [["release",t("发布权限","Releases")],["model",t("模型管理","Model management")],["sales",t("销售管理","Sales management")]].map(([role,label]) =>
      <label key={role} className="check-row"><input type="checkbox" name="role" value={role} defaultChecked={roles.includes(role)} disabled={saving} />{label}</label>)
      : <p role="status">{roles === null ? t("暂不可用","Unavailable") : t("加载中…","Loading…")}</p>}
  </Modal>;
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
  useEffect(() => recoverRead(signal => client.request<{personal_access_tokens: PersonalToken[]}>(url, {signal}),
    data => { setTokens(data.personal_access_tokens); setBusy(false); },
    error => { onError(error); setBusy(false); }), [client, url, onError]);

  const owner = user.email || user.phone || user.name;
  const title = `${t("个人访问令牌", "Personal access tokens")} · ${owner}`;
  const copy = useCopyText(currentLanguage(), true);
  const modal = {className: "ops-modal", closeLabel: t("关闭", "Close")};
  const never = t("长期有效", "Never");
  if (!tokens) return <Modal {...modal} title={title} close={close}>
    {busy ? <p role="status">{t("加载中…", "Loading…")}</p> : <p role="alert">{t("暂不可用", "Unavailable")}</p>}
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
