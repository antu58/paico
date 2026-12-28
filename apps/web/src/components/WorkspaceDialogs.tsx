import { useCooldown } from "./useCooldown";
import { useEffect, useRef, useState, type CSSProperties } from "react";
import { ChevronDown, Languages } from "lucide-react";
import { basePath, nativeCallback } from "../routes";
import { clearInviteHint, nativeSignInLink } from "../api/loginInvite";
import { InviteForm } from "./InviteForm";
import { ToastProvider } from "./Toast";
import { desktop } from "../desktop";
import { RemoteAuth, AuthRequestError, type PendingInvite, type LoginOption } from "../api/auth";
import { RemoteRequestError } from "../api/clientErrors";
import { useLanguagePreference, useThemePreference } from "../preferences";
import { LanguageOptions } from "./LanguageOptions";
import { AvailableUpdate } from "./AppUpdate";
import { AppIcon } from "./AppIcon";
import type { LanguagePreference, ResolvedTheme } from "../preferences";
import { defaultPhoneRegion, phoneIdentifier, type PhoneInput } from "../api/phoneNumber";
import { PhoneNumberField } from "./PhoneNumberField";

export type Creation = "bot" | "skill";
type Lang = "zh" | "en";

const resendSeconds = 60;
type LoginFeedback = "sent" | "rate" | "identifier" | "account" | "code" | "challenge" | "delivery" | "network" | "failed";
function loginFeedback(error: unknown): LoginFeedback {
  const request = error instanceof AuthRequestError ? error : undefined;
  const status = request?.status ?? (error instanceof RemoteRequestError ? error.status : undefined);
  const message = [request?.code, request?.detail, error instanceof Error ? error.message : String(error)]
    .join(" ").toLowerCase().replace(/[_-]/g, " ");
  if (status === 429 || /too soon|rate limit|too many requests/.test(message)) return "rate";
  if (/delivery failed/.test(message)) return "delivery";
  if ((status !== undefined && (status >= 500 || status === 0)) || error instanceof TypeError || /server error|temporarily unavailable|persist verification code|network error/.test(message)) return "network";
  if (/identifier must be a valid|identifier is required|invalid (email|phone)|email is required/.test(message)) return "identifier";
  if (/user not found|account disabled|account not|not registered|not enabled|registration disabled|auto registration|access denied/.test(message)) return "account";
  if (/invalid login challenge|missing login challenge|login context expired/.test(message)) return "challenge";
  if (/invalid verification code|verification code does not match|verification code expired/.test(message) || (request?.path === "/login" && /invalid grant/.test(message))) return "code";
  return "failed";
}
function loginMessage(feedback: LoginFeedback, lang: Lang, retryAfter: number, phone: boolean): string {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  return {
    sent: phone ? t("若该手机号可用于登录，请查收短信验证码。", "If this phone number can be used to sign in, look for a text message with your code.")
      : t("若该邮箱可用于登录，请查收验证码。", "If this email can be used to sign in, check your inbox for a code."),
    rate: retryAfter > 0 ? t(`发送过于频繁，请 ${retryAfter} 秒后再试。`, `Too many requests. Try again in ${retryAfter}s.`) : t("发送过于频繁，请稍后再试。", "Too many requests. Please try again later."),
    account: phone ? t("该手机号尚未开通账号或已被停用，请检查号码或联系管理员。", "This phone number does not have an active account. Check the number or contact your administrator.")
      : t("该邮箱尚未开通账号或已被停用，请检查是否输错或联系管理员。", "This email does not have an active account. Check for typos or contact your administrator."),
    identifier: phone ? t("请检查手机号和区号。", "Check the phone number and calling code.")
      : t("请输入正确的邮箱地址。", "Please enter a valid email address."),
    code: t("验证码错误或已过期，请核对后重试或重新获取。", "Verification code is invalid or expired. Check it or request a new code."),
    challenge: t("登录验证已失效，请重新发送验证码。", "Sign-in session expired. Please request a new verification code."),
    delivery: phone ? t("短信发送失败，请核对区号和号码后重试。", "Could not send a text message. Check the calling code and number, then try again.")
      : t("验证码发送失败，请检查邮箱地址或稍后重试。", "Failed to send verification code. Check your email address or try again later."),
    network: t("网络连接失败或服务暂不可用，请检查网络后稍后重试。", "Network error or service unavailable. Check your connection and try again."),
    failed: phone ? t("登录失败，请核对手机号或重新获取验证码。", "Sign-in failed. Check your phone number or request a new code.")
      : t("登录失败，请检查邮箱或重新发送验证码后重试。", "Sign-in failed. Check your email or request a new code and try again."),
  }[feedback];
}
function restartBrowserLogin() {
  const restart = new URLSearchParams(location.search).get("restart_url");
  if (restart && URL.canParse(restart)) {
    const original = new URL(restart);
    if (original.origin === location.origin && original.pathname === "/oauth2/authorize" &&
        original.searchParams.get("redirect_uri") === location.origin + nativeCallback) {
      const cancelled = new URL(nativeCallback, location.origin);
      cancelled.searchParams.set("error", "access_denied");
      cancelled.searchParams.set("state", original.searchParams.get("state") || "");
      if (nativeSignInLink(cancelled)) return location.replace(cancelled.href);
    }
  }
  location.replace(basePath);
}

export function LoginPage({ticket = ""}: {ticket?: string}) {
  const [language, setLanguage, lang] = useLanguagePreference();
  const [, , theme] = useThemePreference();
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    document.documentElement.lang = lang;
    document.title = lang === "zh" ? "登录 · 派派协作" : "Sign in · PaiCo";
  }, [theme, lang]);
  const [{auth, pending}] = useState(() => {
    const query = new URLSearchParams(location.search);
    const challenge = query.get("login_challenge"), mode = query.get("mode");
    const remote = new RemoteAuth("");
    if (mode === "invite" || ticket) return {auth:remote.browserLogin(""), pending:remote.invite(ticket)};
    return {auth:challenge || mode === "providers" ? remote.browserLogin(challenge || "", mode === "providers" ? query : undefined) : remote};
  });
  return <ToastProvider lang={lang}><LoginScreen auth={auth} lang={lang} language={language} setLanguage={setLanguage} theme={theme}
    initialInvite={pending} restartLogin={auth instanceof RemoteAuth ? undefined : restartBrowserLogin}
    callbackError={null} login={async () => {if (auth instanceof RemoteAuth) location.replace(basePath);}} /></ToastProvider>;
}

export function LoginScreen({
  auth,
  login,
  restartLogin,
  initialInvite,
  callbackError,
  lang,
  language,
  setLanguage,
  theme = "light",
}: {
  auth: Pick<RemoteAuth, "requestCode" | "verifyCode"> & Partial<Pick<RemoteAuth, "beginLogin" | "loginOptions">>;
  initialInvite?: PendingInvite;
  login: () => Promise<void>;
  restartLogin?: () => void;
  callbackError: unknown;
  lang: Lang;
  language: LanguagePreference;
  setLanguage: (value: LanguagePreference) => void;
  theme?: ResolvedTheme;
}) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [pending, setPending] = useState(initialInvite);
  const [options, setOptions] = useState<LoginOption[]>();
  useEffect(() => {
    let active = true;
    auth.loginOptions?.().then(list => { if (active) setOptions(list); }).catch(() => {});
    return () => {active = false;};
  }, [auth]);
  const [usePhone, setUsePhone] = useState(false);
  const [phone, setPhone] = useState<PhoneInput>({region: defaultPhoneRegion, number: ""});
  const [email, setEmail] = useState(""),
    [code, setCode] = useState(""),
    [sentIdentifier, setSentIdentifier] = useState(""),
    [busy, setBusy] = useState<"send" | "login" | null>(null),
    [feedback, setFeedback] = useState<LoginFeedback | null>(null),
    [retryAfter, setRetryAfter] = useState(0),
    [dismissedCallback, setDismissedCallback] = useState(false),
    [languageOpen, setLanguageOpen] = useState(false);
  const identifierRef = useRef<HTMLInputElement>(null), languageRef = useRef<HTMLDivElement>(null), languageButton = useRef<HTMLButtonElement>(null);
  const requestInFlight = useRef(false);
  const identifier = usePhone ? phoneIdentifier(phone) : email.trim().toLowerCase();
  const codeReady = !!sentIdentifier && sentIdentifier === identifier;
  const [seconds, cooldown] = useCooldown();
  useEffect(() => {
    if (!seconds) setFeedback(previous => previous === "rate" ? null : previous);
  }, [seconds]);
  useEffect(() => {
    if (!languageOpen) return;
    const outside = (event: PointerEvent) => { if (!languageRef.current?.contains(event.target as Node)) setLanguageOpen(false); };
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") { setLanguageOpen(false); languageButton.current?.focus(); } };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => { document.removeEventListener("pointerdown", outside); document.removeEventListener("keydown", escape); };
  }, [languageOpen]);
  function failure(error: unknown) {
    const result = loginFeedback(error);
    const retry = error instanceof AuthRequestError ? error.retryAfter : 0;
    if (result === "rate") cooldown(Math.max(resendSeconds, retry));
    if (result === "challenge") { setSentIdentifier(""); setCode(""); }
    setRetryAfter(retry);
    setFeedback(result);
  }
  function resetCode() {
    setSentIdentifier(""); setCode(""); setFeedback(null); setDismissedCallback(true);
  }
  async function sendCode() {
    if (requestInFlight.current || seconds) return;
    if (!identifier || !identifierRef.current?.validity.valid) {
      setFeedback("identifier"); setDismissedCallback(true); identifierRef.current?.focus(); return;
    }
    requestInFlight.current = true;
    setBusy("send"); resetCode();
    try {
      await auth.requestCode(identifier);
      setSentIdentifier(identifier);
      cooldown();
      setFeedback("sent");
    } catch (error) { failure(error); }
    finally { requestInFlight.current = false; setBusy(null); }
  }
  async function submit() {
    if (requestInFlight.current || !codeReady || feedback === "rate" && seconds > 0 || !/^[0-9]{6}$/.test(code)) return;
    requestInFlight.current = true;
    setBusy("login"); setFeedback(null); setDismissedCallback(true);
    try {
      const invite = await auth.verifyCode(identifier, code);
      if (invite) { resetCode(); setPending(invite); }
      else await login();
    } catch (error) { failure(error); }
    finally { requestInFlight.current = false; setBusy(null); }
  }
  const chrome = desktop?.windowChrome;
  return (
    <div className={"login-screen" + (chrome?.immersive ? " immersive-login" : "")} data-auth-state="signed-out"
      style={chrome?.immersive ? { "--titlebar-height": `${chrome.titleBarHeight}px` } as CSSProperties : undefined}>
      <header className="login-controls">
        <div className="login-language" ref={languageRef}>
          <button type="button" className="secondary" ref={languageButton} aria-expanded={languageOpen} aria-controls="login-language-options" onClick={() => setLanguageOpen(!languageOpen)}>
            <Languages size={16} />{t("语言", "Language")}<ChevronDown size={13} />
          </button>
          {languageOpen && <div className="login-language-menu" id="login-language-options" role="group" aria-label={t("选择语言", "Choose language")}>
            <LanguageOptions lang={lang} value={language} onChange={(value) => { setLanguage(value); setLanguageOpen(false); languageButton.current?.focus(); }} />
          </div>}
        </div>
      </header>
      <main className="login-main">
        <div className="login-card">
          <div className="login-brand"><div className="brand-mark"><AppIcon theme={theme} /></div><h1>{t("派派协作", "PaiCo")}</h1></div>
          {pending ? <InviteForm pending={pending} lang={lang} done={login} close={() => {
            clearInviteHint(); setPending(undefined); resetCode(); restartLogin?.();
          }}/> : feedback === "challenge" && restartLogin ? (
            <div className="login-form">
              <p className="danger-text" role="alert">{t("登录链接已失效，请返回工作台重新登录。", "This sign-in link has expired. Return to the workspace to sign in again.")}</p>
              <button type="button" className="primary full-width" onClick={restartLogin} autoFocus>{t("返回工作台", "Back to workspace")}</button>
            </div>
          ) : <>
          {(!options || options.some(option => option.type === "self")) ? <form className="login-form" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
            {usePhone ? <PhoneNumberField label={t("手机号", "Phone number")} value={phone} disabled={!!busy} t={t} inputRef={identifierRef}
              onChange={value => { setPhone(value); resetCode(); }} /> : <label className="field"><span>{t("邮箱", "Email")}</span>
              <input ref={identifierRef} type="email" required autoComplete="email" value={email} disabled={!!busy} placeholder="you@example.com" onChange={(e) => { setEmail(e.target.value); resetCode(); }} />
            </label>}
            <div className="login-code-field field">
              <label htmlFor="login-verification-code">{t("验证码", "Verification code")}</label>
              <div className="login-code-row">
                <input id="login-verification-code" type="text" required inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} value={code} disabled={!!busy || usePhone && !codeReady} onChange={(e) => setCode(e.target.value.replace(/[^0-9]/g, "").slice(0, 6))} placeholder={t("六位验证码", "Six-digit code")} />
                <button type="button" className="secondary" disabled={!!busy || seconds > 0} onClick={() => void sendCode()}>
                  {busy === "send" ? t("发送中…", "Sending…") : seconds > 0 ? t(`${seconds} 秒后重发`, `Resend in ${seconds}s`) : t("发送验证码", "Send code")}
                </button>
              </div>
            </div>
            {feedback && <p className={feedback === "sent" ? "login-success" : "danger-text"} role={feedback === "sent" ? "status" : "alert"}>{loginMessage(feedback, lang, retryAfter, usePhone)}</p>}
            {!feedback && !dismissedCallback && !!callbackError && <p className="danger-text" role="alert">{loginMessage(loginFeedback(callbackError), lang, callbackError instanceof AuthRequestError ? callbackError.retryAfter : 0, usePhone)}</p>}
            <button className="primary full-width" disabled={!!busy || !codeReady || feedback === "rate" && seconds > 0 || !/^[0-9]{6}$/.test(code)}>
              {busy === "login" ? t("登录中…", "Signing in…") : t("登录", "Sign in")}
            </button>
            <button type="button" className="text-button login-method-switch" disabled={!!busy} onClick={() => { setUsePhone(!usePhone); resetCode(); }}>
              {usePhone ? t("邮箱登录", "Sign in with email") : t("手机号登录", "Sign in with phone")}
            </button>
          </form> : (feedback || (!dismissedCallback && !!callbackError)) &&
            <p className="danger-text" role="alert">{t("登录失败，请重试。", "Sign-in failed. Please try again.")}</p>}
          {options?.filter(option => option.type !== "self").map(option => {
            const name = option.type === "apple" ? "Apple" : "Google";
            return <button key={option.provider_id} type="button" className="secondary full-width login-provider" disabled={!!busy}
              onClick={() => void auth.beginLogin?.(option).catch(failure)}>{t(`使用 ${name} 登录`, `Sign in with ${name}`)}</button>;
          })}
          </>}
          <AvailableUpdate zh={lang === "zh"}/>
        </div>
      </main>
    </div>
  );
}
