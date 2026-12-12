import { DialogActions } from "./overlays";
import { useEffect, useRef, useState } from "react";
import { ChevronDown, Languages } from "lucide-react";
import { api } from "../api";
import { desktop } from "../desktop";
import type { Settings } from "../api/models";
import { AuthRequestError } from "../api/auth";
import { RemoteRequestError } from "../api/remote";
import type { Mutate } from "./BotView";
import { Field, Modal } from "./ui";
import { LanguageOptions } from "./LanguageOptions";
import { AppIcon } from "./AppIcon";
import type { LanguagePreference, ResolvedTheme } from "../preferences";
import { defaultPhoneRegion, phoneIdentifier, type PhoneInput } from "../api/phoneNumber";
import { PhoneNumberField } from "./PhoneNumberField";

export type Creation = "bot" | "project" | "group" | "skill";
export type SimpleCreation = "bot" | "skill";
type Lang = "zh" | "en";

export function CreateDialog({
  type,
  close,
  create,
  lang="zh",
}: {
  type: Exclude<SimpleCreation, "skill">;
  lang?:Lang;
  close: () => void;
  create: (
    t: SimpleCreation,
    n: string,
    l: string,
    b: string,
    onError: (message: string) => void,
  ) => Promise<boolean>;
}) {
  const [body, setBody] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const title = {
    bot: lang==="zh"?"新建派派":"New Pai",
  }[type];
  return (
    <Modal
      title={title}
      className={type==="bot"?"new-member-modal":""}
      closeLabel={lang==="en"?"Close":"关闭"}
      close={close}
      dismissible={!busy}
      onSubmit={async (e) => {
        e.preventDefault();
        if(busy||!body.trim())return;
        setError("");
        setBusy(true);
        try {
          await create(type,"","",body,setError);
        } finally {
          setBusy(false);
        }
      }}
    >
      <>
        {type==="bot"&&<textarea className="new-member-description" aria-label={lang==="zh"?"派派描述":"Pai description"} autoFocus required rows={4} value={body} onChange={e=>{setBody(e.target.value);setError("");}} placeholder={lang==="zh"?"描述新派派的职责和风格，艾拉会帮你创建。":"Describe the new Pai’s responsibilities and style. Ella will create it for you."}/>}
        {error&&<p className="danger-text small" role="alert">{error}</p>}
        <DialogActions>
          <button
            type="button"
            className="secondary"
            disabled={busy}
            onClick={close}
          >
            {lang==="en"?"Cancel":"取消"}
          </button>
          <button className="primary" disabled={busy || !body.trim()}>
            {busy ? (lang==="en"?"Creating…":"创建中…") : (lang==="en"?"Create":"创建")}
          </button>
        </DialogActions>
      </>
    </Modal>
  );
}
export function SettingsDialog({
  settings,
  close,
  mutate,
}: {
  settings: Settings;
  close: () => void;
  mutate: Mutate;
}) {
  const [draft, setDraft] = useState(settings);
  return (
    <Modal
      title="全局模型 / API 设置"
      close={close}
      onSubmit={async (e) => {
        e.preventDefault();
        if (
          await mutate({
            type: "settings.save",
            settings: draft,
          })
        )
          close();
      }}
    >
      <>
        <Field label="默认模型">
          <input
            value={draft.model}
            onChange={(e) => setDraft({ ...draft, model: e.target.value })}
          />
        </Field>
        <div className="notice">
          模型供应商凭据仅由服务端托管；此处仅设置本窗口添加派派的默认模型。
          {api.mode === "preview" && " 预览模式不会调用真实模型。"}
        </div>
        <DialogActions>
          <button className="secondary" type="button" onClick={close}>
            取消
          </button>
          <button className="primary">保存</button>
        </DialogActions>
      </>
    </Modal>
  );
}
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
    sent: phone ? t("若该手机号已开通账号，请查收验证码短信。", "If this phone number has an active account, look for a text message with your code.")
      : t("若该邮箱已开通账号，验证码将发送至邮箱，请查收。", "If this email has an active account, a verification code has been sent."),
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
export function LoginScreen({
  login,
  callbackError,
  lang,
  language,
  setLanguage,
  theme = "light",
  checkUpdates,
}: {
  login: () => Promise<void>;
  callbackError: unknown;
  lang: Lang;
  language: LanguagePreference;
  setLanguage: (value: LanguagePreference) => void;
  theme?: ResolvedTheme;
  checkUpdates?: () => void;
}) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [usePhone, setUsePhone] = useState(false);
  const [phone, setPhone] = useState<PhoneInput>({region: defaultPhoneRegion, number: ""});
  const [email, setEmail] = useState(""),
    [code, setCode] = useState(""),
    [sentIdentifier, setSentIdentifier] = useState(""),
    [cooldownUntil, setCooldownUntil] = useState(0),
    [seconds, setSeconds] = useState(0),
    [busy, setBusy] = useState<"send" | "login" | null>(null),
    [feedback, setFeedback] = useState<LoginFeedback | null>(null),
    [retryAfter, setRetryAfter] = useState(0),
    [dismissedCallback, setDismissedCallback] = useState(false),
    [languageOpen, setLanguageOpen] = useState(false);
  const identifierRef = useRef<HTMLInputElement>(null), languageRef = useRef<HTMLDivElement>(null), languageButton = useRef<HTMLButtonElement>(null);
  const requestInFlight = useRef(false);
  const identifier = usePhone ? phoneIdentifier(phone) : email.trim().toLowerCase();
  const codeReady = !!sentIdentifier && sentIdentifier === identifier;
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      const remaining = Math.max(0, Math.ceil((cooldownUntil - Date.now()) / 1000));
      setSeconds(remaining);
      if (remaining) timer = setTimeout(tick, Math.min(1000, cooldownUntil - Date.now()));
      else setFeedback(previous => previous === "rate" ? null : previous);
    };
    tick();
    return () => clearTimeout(timer);
  }, [cooldownUntil]);
  useEffect(() => {
    if (!languageOpen) return;
    const outside = (event: PointerEvent) => { if (!languageRef.current?.contains(event.target as Node)) setLanguageOpen(false); };
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") { setLanguageOpen(false); languageButton.current?.focus(); } };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => { document.removeEventListener("pointerdown", outside); document.removeEventListener("keydown", escape); };
  }, [languageOpen]);
  function cooldown(duration = resendSeconds) {
    setSeconds(duration);
    setCooldownUntil(Date.now() + duration * 1000);
  }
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
      await api.auth!.requestCode(identifier);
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
      await api.auth!.verifyCode(identifier, code);
      await login();
    } catch (error) { failure(error); }
    finally { requestInFlight.current = false; setBusy(null); }
  }
  return (
    <div className={"login-screen" + (desktop?.windowChrome?.immersive ? " immersive-login" : "")} data-auth-state="signed-out">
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
          <form className="login-form" onSubmit={(e) => { e.preventDefault(); void submit(); }}>
            {usePhone ? <PhoneNumberField label={t("手机号", "Phone number")} value={phone} disabled={!!busy} t={t} inputRef={identifierRef}
              onChange={value => { setPhone(value); resetCode(); }} /> : <Field label={t("邮箱", "Email")}>
              <input ref={identifierRef} type="email" required autoComplete="email" value={email} disabled={!!busy} placeholder="you@example.com" onChange={(e) => { setEmail(e.target.value); resetCode(); }} />
            </Field>}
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
          </form>
        </div>
      </main>
      {desktop?.isDesktop && checkUpdates && <div className="login-update-entry"><span className="muted">v{desktop.appVersion || "—"}</span><button onClick={checkUpdates}>{t("检查更新", "Check for Updates")}</button></div>}
    </div>
  );
}
