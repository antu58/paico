import { useEffect, useRef, useState } from "react";
import { AuthRequestError, gateway } from "../api/auth";
import type { AccountRequest } from "../api/account";
import { inviteStatus, type InviteCode, type InviteUse, type RegistrationMode } from "../api/invites";
import type { Lang } from "../preferences";
import { basePath } from "../routes";
import { useCopyText } from "./useCopyText";

type MyInvite = {
  registration_mode: RegistrationMode; enabled: boolean; user_invite_quota: number;
  invite_code: InviteCode | null; used_count: number; uses: InviteUse[]; total: number;
};

export function PersonalInvite({request, lang}: {request: AccountRequest; lang: Lang}) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const copy = useCopyText(lang, true);
  const [data, setData] = useState<MyInvite>();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const revision = useRef(0);

  async function load(method = "GET", offset = 0) {
    const current = ++revision.current;
    setBusy(true);
    setFailed(false);
    try {
      const result = await request<MyInvite>("/api/me/invite-code" + (offset ? "?offset=" + offset : ""), method);
      if (revision.current === current) setData(previous => offset && previous
        ? {...result, uses:[...previous.uses, ...result.uses]} : result);
    } catch (e) {
      if (revision.current !== current) return;
      if (method === "POST" && e instanceof AuthRequestError && e.status === 403) return load();
      setFailed(true);
    } finally {
      if (revision.current === current) setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    const refresh = () => { if (!document.hidden) void load(); };
    document.addEventListener("visibilitychange", refresh);
    return () => {revision.current++; document.removeEventListener("visibilitychange", refresh);};
  }, [request]);

  const invite = data?.invite_code;
  const enabled = data?.enabled && data.registration_mode === "invite_only" && data.user_invite_quota > 0;
  if (!data || (!enabled && !invite && !data.used_count)) return null;
  const code = enabled && !failed && invite?.active && invite.status === "active" ? invite.code : undefined;
  const limit = invite?.effective_max_uses ?? data.user_invite_quota;
  return <section className="profile-card personal-invite">
    <div className="personal-invite-row">
      <h3>{t("我的邀请码", "My invite code")}</h3>
      {enabled && !invite && <button disabled={busy} onClick={() => void load("POST")}>{t("领取邀请码", "Get invite code")}</button>}
      {invite && !code && !failed && <span className="muted">{inviteStatus(invite.status, lang)}</span>}
    </div>
    <div className="personal-invite-row">
      {code && <strong>{code}</strong>}
      <span className="muted">{limit > 0
        ? t(`已用 ${data.used_count} / ${limit}`, `Used ${data.used_count} / ${limit}`)
        : t(`已邀请 ${data.used_count} 人`, `${data.used_count} invited`)}</span>
    </div>
    {code && <div className="personal-invite-row">
      <button disabled={busy} onClick={() => void copy(code)}>{t("复制邀请码", "Copy code")}</button>
      <button disabled={busy} onClick={() => void copy(new URL(basePath + "?invite=" + encodeURIComponent(code), gateway).href)}>{t("复制邀请链接", "Copy invite link")}</button>
    </div>}
    {data.uses?.map(use => <div className="personal-invite-row invite-use" key={use.used_at + use.invited_user_id}>
      <span>{use.invited_user_id || t("已注销用户", "Deleted account")}</span>
      <time dateTime={use.used_at}>{new Date(use.used_at).toLocaleString(lang === "zh" ? "zh-CN" : "en-US", {dateStyle:"short", timeStyle:"short"})}</time>
    </div>)}
    {data.uses?.length < data.total && <button disabled={busy} onClick={() => void load("GET", data.uses.length)}>{t("查看更多", "Show more")}</button>}
    {failed && <div className="personal-invite-row"><span role="alert">{t("暂时无法获取邀请码", "Invite unavailable")}</span>
      <button disabled={busy} onClick={() => void load()}>{t("重试", "Retry")}</button></div>}
  </section>;
}
