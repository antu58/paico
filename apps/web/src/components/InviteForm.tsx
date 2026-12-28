import { useCooldown } from "./useCooldown";
import { useEffect, useRef, useState } from "react";
import { AuthRequestError, type PendingInvite } from "../api/auth";
import { inviteHint, normalizeInvite } from "../api/loginInvite";
import type { Lang } from "../preferences";

export function InviteForm({pending, lang, done, close}: {
  pending: PendingInvite; lang: Lang; done: () => Promise<void>; close: () => void;
}) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [code, setCode] = useState(inviteHint);
  const [error, setError] = useState("");
  const [expired, setExpired] = useState(() => Date.now() >= pending.expiresAt);
  const [seconds, cooldown] = useCooldown();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (expired) return;
    const timer = setTimeout(() => setExpired(true), Math.max(0, pending.expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [pending, expired]);
  useEffect(() => {
    if (error && !busy) input.current?.select();
  }, [error, busy]);

  async function activate() {
    if (busy || seconds || expired || !normalizeInvite(code)) return;
    setBusy(true);
    setError("");
    try {
      await pending.activate(code);
      await done();
    } catch (e) {
      const request = e instanceof AuthRequestError ? e : undefined;
      if (request?.status === 429) cooldown(request.retryAfter || 60);
      else if (request?.code === "invalid_invite_code") setError("code");
      else if (request && ["invalid_invite_ticket", "registration_mode_changed", "login_context_expired"].includes(request.code)) setExpired(true);
      else setError("network");
    } finally { setBusy(false); }
  }

  if (expired && !busy) return <div className="login-form">
    <p role="alert">{t("登录验证已失效，请重新登录。", "Your sign-in has expired. Sign in again.")}</p>
    <button className="primary full-width" onClick={close} autoFocus>{t("重新登录", "Sign in again")}</button>
  </div>;
  return <form className="login-form" onSubmit={e => {e.preventDefault(); void activate();}}
    onKeyDown={e => {if (e.key === "Escape" && !busy) close();}}>
    <label className="field">
      <span>{t("输入邀请码完成注册", "Enter your invite code to register")}</span>
      <input id="login-invite-code" autoFocus autoComplete="off" autoCapitalize="characters" spellCheck={false}
        ref={input} placeholder={t("邀请码", "Invite code")} value={code} disabled={busy}
        aria-invalid={error === "code"} onChange={e => {setCode(e.target.value); setError("");}}/>
    </label>
    {seconds > 0 && <p role="status">{t(`尝试过于频繁，请 ${seconds} 秒后再试。`, `Too many attempts. Try again in ${seconds}s.`)}</p>}
    {error && <p role="alert" className="danger-text">{error === "code"
      ? t("邀请码不正确或已失效，请核对后重试。", "This invite code is incorrect or unavailable. Try another code.")
      : t("暂时无法完成注册，请稍后再试。", "Could not register. Try again shortly.")}</p>}
    <button className="primary full-width" disabled={busy || seconds > 0 || !normalizeInvite(code)}>
      {busy ? t("注册中…", "Registering…") : t("完成注册", "Complete registration")}
    </button>
    <button type="button" className="text-button login-method-switch" disabled={busy} onClick={close}>{t("取消", "Cancel")}</button>
  </form>;
}
