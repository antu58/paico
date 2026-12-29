import { useState, type FormEvent } from "react";
import { Copy, Plus } from "lucide-react";
import { inviteStatus, inviteStatuses, type InviteCode, type InviteUse, type RegistrationMode } from "../api/invites";
import { Modal } from "../components/overlays";
import { useCopyText } from "../components/useCopyText";
import { currentLanguage } from "../preferences";
import { resourcePath, t, type PanelProps } from "./api";
import { Button, ConfirmDialog, EmptyList, Field, PageHeader, ResponsiveTable, Status, formatDate, usePanelRead } from "./ui";

const policyPath = "/admin/registration-policy", codesPath = "/admin/invite-codes";
const limit = 20, maxCount = 2147483647;
type Page = {total: number; offset: number};
type Policy = {registration_mode: RegistrationMode; user_invite_quota: number};
type Dialog = {kind: "create"} | {kind: "created" | "uses" | "revoke"; invite: InviteCode};

function Pagination({page, change}: {page: Page; change: (offset: number) => void}) {
  return page.total > limit && <div className="ops-pages">
    <Button disabled={!page.offset} onClick={() => change(page.offset - limit)}>{t("上一页", "Previous")}</Button>
    {1 + page.offset / limit} / {Math.ceil(page.total / limit)}
    <Button disabled={page.offset + limit >= page.total} onClick={() => change(page.offset + limit)}>{t("下一页", "Next")}</Button>
  </div>;
}

function Usage({client, onError, invite, close}: Pick<PanelProps,"client" | "onError"> & {invite: InviteCode; close: () => void}) {
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<Page & {uses: InviteUse[]}>();
  const url = `${resourcePath(codesPath,invite.id)}/uses?limit=${limit}&offset=${offset}`;
  usePanelRead(client, url, setPage, onError, false);
  const deleted = t("已注销用户", "Deleted user");
  return <Modal className="ops-modal ops-usage" title={t("使用明细", "Invite history") + " · " + invite.code_hint}
    close={close} closeLabel={t("关闭", "Close")}>
    <small>{t("创建者", "Created by")} · {invite.creator_user_id || deleted}</small>
    {invite.note && <p>{invite.note}</p>}
    {page?.uses.length ? <>
      <div className="ops-usage-labels"><small>{t("受邀用户", "Invited user")}</small><small>{t("注册时间", "Registered")}</small></div>
      <dl>{page.uses.map((row, i) => <div key={i}>
        <dt>{row.invited_user_id || deleted}</dt><dd>{formatDate(row.used_at)}</dd>
      </div>)}</dl>
    </> : <p role="status">{page ? t("暂无使用记录", "No invites used") : t("加载中…", "Loading…")}</p>}
    {page && <Pagination page={page} change={setOffset}/>}
  </Modal>;
}

export function RegistrationPanel({client, notify, onError, invitesOnly}: PanelProps & {invitesOnly?: boolean}) {
  const [policy, setPolicy] = useState<Policy>();
  const [draft, setDraft] = useState<{mode: RegistrationMode; quota: string}>();
  const [page, setPage] = useState<Page & {invite_codes: InviteCode[]}>();
  const [creator, setCreator] = useState(""), [status, setStatus] = useState("");
  const [offset, setOffset] = useState(0);
  const [dialog, setDialog] = useState<Dialog>();
  const [busy, setBusy] = useState(false);
  const [expired, setExpired] = useState(false);
  const copy = useCopyText(currentLanguage(), true);
  const mode = draft?.mode ?? policy?.registration_mode;
  const quota = draft?.quota ?? String(policy?.user_invite_quota ?? 0);
  const changed = mode !== policy?.registration_mode || (mode === "invite_only" && quota !== String(policy?.user_invite_quota));
  const query = new URLSearchParams({limit:String(limit), offset:String(offset)});
  if (creator) query.set("creator_type", creator);
  if (status) query.set("status", status);
  usePanelRead<Policy>(client, policyPath, data => {
    setPolicy(data);
    if (!changed) setDraft(undefined);
  }, onError, busy || !!invitesOnly, changed);
  usePanelRead<Page & {invite_codes: InviteCode[]}>(client, codesPath + "?" + query, data => {
    if (offset && offset >= data.total) setOffset(Math.max(0, Math.ceil(data.total / limit) - 1) * limit);
    else setPage(data);
  }, onError, busy, !!dialog);

  const close = () => {setDialog(undefined); setExpired(false);};
  const changePage = (start: number) => { setOffset(start); setPage(undefined); };
  async function write(action: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    try { await action(); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }
  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!policy || !changed) return;
    const body = JSON.stringify({registration_mode:mode,user_invite_quota:mode === "invite_only" ? Number(quota) : policy.user_invite_quota});
    void write(async () => {
      setPolicy(await client.request<Policy>(policyPath, {method:"PUT", body}));
      setDraft(undefined);
      setPage(undefined);
      notify(t("注册策略已更新", "Registration policy updated"));
    });
  }
  function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    const expires = data.get("expires_at") ? new Date(String(data.get("expires_at"))) : undefined;
    if (expires && !(expires.getTime() > Date.now())) {setExpired(true); return;}
    const body = JSON.stringify({max_uses:Number(data.get("max_uses")), expires_at:expires, note:String(data.get("note")).trim()});
    void write(async () => {
      const invite = await client.request<InviteCode>(codesPath, {method:"POST",body});
      setDialog({kind:"created",invite});
      setCreator(""); setStatus(""); changePage(0);
    });
  }
  const modes = {open:t("自动注册","Open registration"),invite_only:t("邀请码模式","Invite only"),admin_only:t("仅管理员注册","Admins only")};
  const add = t("创建邀请码", "Create invite code"), saveLabel = t("保存策略", "Save policy");
  const admin = t("管理员", "Admin"), user = t("用户", "User");
  const modal = {className:"ops-modal", close, closeLabel:t("关闭","Close")};
  const headers = [t("邀请码","Invite code"),t("创建者","Creator"),t("已用 / 上限","Used / limit"),t("剩余","Left"),
    t("到期时间","Expires"),t("状态","Status"),t("操作","Actions")];
  return <>
    <PageHeader title={invitesOnly ? t("邀请码发放","Invite codes") : t("注册策略与邀请码","Registration & invites")} loading={!invitesOnly && !policy || !page || busy}
      actions={<Button icon={<Plus aria-hidden/>} appearance={changed ? "secondary" : "primary"} disabled={busy && !dialog} onClick={() => setDialog({kind:"create"})}>{add}</Button>} />
    {!invitesOnly && policy && <form className="ops-policy" onSubmit={save}>
      <fieldset disabled={busy}>
        <legend>{t("注册方式","Registration mode")}</legend>
        <div className="ops-modes">{(Object.keys(modes) as RegistrationMode[]).map(value =>
          <label key={value}><input type="radio" name="registration_mode" value={value} checked={mode === value}
            onChange={() => setDraft({mode:value,quota})}/>{modes[value]}</label>)}</div>
        {mode === "invite_only" && <div className="ops-quota">
          <label>{t("普通用户邀请名额", "Invites per user")}<input type="number" name="user_invite_quota" inputMode="numeric" min={0}
            max={maxCount} required value={quota} aria-describedby="quota-help" onChange={e => setDraft({mode,quota:e.target.value})}/></label>
          <small id="quota-help">{t("调小立即生效。设为 0 时，所有普通用户码立即失效，管理员码不受影响。",
            "Lower limits apply immediately. Setting 0 disables all user codes, leaving admin codes unaffected.")}</small>
        </div>}
      </fieldset>
      <Button type="submit" appearance={changed ? "primary" : "secondary"} disabled={busy || !changed}>{busy && !dialog ? t("保存中…", "Saving…") : saveLabel}</Button>
    </form>}
    <div className="ops-invite-filters">
      <h2>{t("邀请码列表", "Invite codes")}</h2>
      <select name="creator_type" aria-label={t("创建者类型","Creator type")} value={creator}
        onChange={e => {setCreator(e.target.value); changePage(0);}}>
        <option value="">{t("全部创建者","All creators")}</option><option value="admin">{admin}</option><option value="user">{user}</option>
      </select>
      <select name="status" aria-label={t("邀请码状态","Code status")} value={status}
        onChange={e => {setStatus(e.target.value); changePage(0);}}>
        <option value="">{t("全部状态","All statuses")}</option>
        {inviteStatuses.map(value => <option key={value} value={value}>{inviteStatus(value)}</option>)}
      </select>
    </div>
    {page?.invite_codes.length ? <ResponsiveTable headers={headers}>
      {page.invite_codes.map(invite => <tr key={invite.id}>
        <td><div className="ops-invite-code"><code>{invite.code || invite.code_hint}</code>
          {invite.code && <Button appearance="quiet" aria-label={t("复制邀请码","Copy invite code")} onClick={() => void copy(invite.code!)}><Copy aria-hidden/></Button>}
        </div>{invite.note && <small className="user-contact" title={invite.note}>{invite.note}</small>}</td>
        <td data-label={headers[1]}>{invite.creator_type === "admin" ? admin : user}</td>
        <td data-label={headers[2]}>{invite.used_count} / {invite.effective_max_uses}</td>
        <td data-label={headers[3]}>{invite.remaining_uses}</td>
        <td data-label={headers[4]}>{invite.expires_at ? formatDate(invite.expires_at) : t("长期有效","Never")}</td>
        <td data-label={headers[5]}><Status active={invite.active}>{inviteStatus(invite.status)}</Status></td>
        <td className="action-cell"><Button appearance="quiet" disabled={busy && !dialog} onClick={() => setDialog({kind:"uses",invite})}>{t("使用明细","History")}</Button>
          {invite.status !== "revoked" && <Button appearance="quiet" className="danger-text" disabled={busy && !dialog}
            onClick={() => setDialog({kind:"revoke",invite})}>{t("作废","Revoke")}</Button>}</td>
      </tr>)}
    </ResponsiveTable> : <EmptyList loading={!page} text={t("暂无邀请码","No invite codes")}/>}
    {page && <Pagination page={page} change={changePage}/>}
    {dialog?.kind === "create" && <Modal {...modal} title={add} onSubmit={create} dismissible={!busy}
      footer={<Button type="submit" appearance="primary" disabled={busy}>{busy ? t("创建中…","Creating…") : add}</Button>}>
      <Field label={t("可用人数上限","Maximum uses")}><input type="number" autoFocus required name="max_uses" defaultValue={1} min={1} max={maxCount} inputMode="numeric"/></Field>
      <Field label={t("到期时间（可选）","Expires (optional)")} validationMessage={expired ? t("请选择未来的时间","Choose a future date and time") : undefined}>
        <input type="datetime-local" name="expires_at" onChange={() => setExpired(false)}/>
      </Field>
      <Field label={t("备注（可选）","Note (optional)")}><textarea rows={2} name="note" maxLength={500}/></Field>
    </Modal>}
    {dialog?.kind === "created" && <Modal {...modal} title={t("邀请码已创建","Invite code created")}
      footer={<Button appearance="primary" onClick={close}>{t("完成","Done")}</Button>}>
      <p>{t("仅创建者可查看完整邀请码。","Only the creator can see the full code.")}</p>
      <div className="account-secret ops-new-invite"><code>{dialog.invite.code || dialog.invite.code_hint}</code>
        {dialog.invite.code && <Button appearance="quiet" onClick={() => void copy(dialog.invite.code!)}>{t("复制","Copy")}</Button>}</div>
    </Modal>}
    {dialog?.kind === "uses" && <Usage client={client} onError={onError} invite={dialog.invite} close={close}/>}
    {dialog?.kind === "revoke" && <ConfirmDialog open busy={busy} title={t("作废邀请码","Revoke invite code")}
      detail={t(`作废 ${dialog.invite.code_hint} 后，此码将永久失效。`, `Revoking ${dialog.invite.code_hint} permanently disables this code.`)}
      confirmLabel={busy ? t("作废中…","Revoking…") : t("确认作废","Revoke")} onCancel={close} onConfirm={() => write(async () => {
        await client.request(resourcePath(codesPath,dialog.invite.id) + "/revoke",{method:"POST"});
        setPage(undefined);
        close();
        notify(t("邀请码已作废","Invite code revoked"));
      })}/>}
  </>;
}
