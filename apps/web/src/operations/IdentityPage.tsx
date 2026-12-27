import {useOperationsExtensions, type HostExtensions, type OperationsPanel} from "../components/HostExtensions";
import { useCallback, useEffect, useRef, useState } from "react";
import { Bell, Puzzle, Users, Sun, Moon } from "lucide-react";
import { RemoteAuth } from "../api/auth";
import { basePath } from "../routes";
import { AppIcon } from "../components/AppIcon";
import { LoginScreen } from "../components/WorkspaceDialogs";
import { ToastProvider, useToast } from "../components/Toast";
import { Modal } from "../components/overlays";
import { useLanguagePreference, useThemePreference } from "../preferences";
import { AccountError, authorizeOperations, t, type AccountClient, type VerificationReceipt } from "./api";
import { Button, Field } from "./ui";
import { UsersPanel } from "./UsersPanel";
import { PushPanel } from "./PushPanel";
import { SkiffRecommendedSkillsPanel } from "./SkiffRecommendedSkillsPanel";
import "./operations.css";

const builtins = [
  {id: "users-panel", label: t("用户管理", "Users"), icon: Users, Panel: UsersPanel},
  {id: "skiff-skills-panel", label: t("推荐技能", "Recommended skills"), icon: Puzzle, Panel: SkiffRecommendedSkillsPanel},
  {id: "push-panel", label: t("消息推送", "Push notifications"), icon: Bell, Panel: PushPanel},
];
const message = (error: unknown) => error instanceof AccountError ? error.message : typeof error === "string" ? error : t("连接失败，请重试", "Connection failed. Please retry.");
type Verification = {receipt: VerificationReceipt; resolve: () => void; reject: (error: Error) => void};

export function verificationDestination(receipt: VerificationReceipt) {
  const recipient = receipt?.identifier?.trim();
  if (!recipient || !/[*•]/.test(recipient)) return t("验证码已发送至已验证的联系方式。", "A code was sent to your verified contact.");
  if (recipient.includes("@")) return t("验证码已发送至邮箱 ", "Code sent by email to ") + recipient;
  if (/^[+0-9*• -]+$/.test(recipient) && /[0-9]/.test(recipient)) return t("验证码已通过短信发送至 ", "Code sent by SMS to ") + recipient;
  return t("验证码已发送至已验证的联系方式。", "A code was sent to your verified contact.");
}

function Verify({client, pending, close}: {client: AccountClient; pending: Verification; close: () => void}) {
  const [busy, setBusy] = useState<"sending" | "verifying" | null>(null);
  const [error, setError] = useState("");
  const [receipt, setReceipt] = useState(pending.receipt);
  const [until, setUntil] = useState(() => Date.now() + 60_000);
  const [remaining, setRemaining] = useState(60);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    function tick() {
      const seconds = Math.max(0, Math.ceil((until - Date.now()) / 1000));
      setRemaining(seconds);
      if (seconds) timer = setTimeout(tick, 1000);
    }
    tick();
    return () => clearTimeout(timer);
  }, [until]);

  async function resend() {
    if (busy || remaining) return;
    setBusy("sending");
    setError("");
    try {
      setReceipt(await client.sendVerificationCode());
      setUntil(Date.now() + 60_000);
      if (input.current) {
        input.current.value = "";
        input.current.focus();
      }
    } catch (cause) { setError(message(cause)); }
    finally { setBusy(null); }
  }

  async function verify(code: string) {
    if (busy) return;
    setBusy("verifying");
    setError("");
    try {
      await client.request("/api/reauth", {method: "POST", body: JSON.stringify({verification_code: code})}, false);
      close(); pending.resolve();
    } catch (cause) { setError(message(cause)); input.current?.select(); }
    finally { setBusy(null); }
  }
  return <Modal closeLabel={t("关闭", "Close")} className="ops-modal ops-verify" title={t("验证身份", "Verify your identity")} dismissible={!busy}
    close={() => {close(); pending.reject(new AccountError(t("已取消", "Canceled")));}}
    onSubmit={event => {event.preventDefault(); void verify(String(new FormData(event.currentTarget).get("code")));}}
    footer={<>
      <Button appearance="quiet" disabled={!!busy || remaining > 0} onClick={resend}>
        {busy === "sending" ? t("发送中…", "Sending…") : t("重新发送", "Resend code") + (remaining ? " (" + remaining + "s)" : "")}
      </Button>
      <Button type="submit" appearance="primary" disabled={!!busy}>{busy === "verifying" ? t("验证中…", "Verifying…") : t("确认", "Confirm")}</Button>
    </>}>
    <p role="status">{verificationDestination(receipt)}</p>
    <Field label={t("验证码", "Verification code")} validationMessage={error}><input ref={input} autoFocus name="code" readOnly={!!busy} autoComplete="one-time-code" required pattern="[0-9]{6}" maxLength={6} inputMode="numeric" /></Field>
  </Modal>;
}

type IdentityProps = {login: boolean; extensions?:HostExtensions; authorize?:typeof authorizeOperations};
export function IdentityPage({login,extensions,authorize=authorizeOperations}: IdentityProps) {
  const language = useLanguagePreference();
  return <ToastProvider lang={language[2]}><IdentityContent extensions={extensions} authorize={authorize} login={login} languagePreference={language}/></ToastProvider>;
}

function IdentityContent({login, extensions, authorize, languagePreference}: IdentityProps & {authorize:typeof authorizeOperations; languagePreference: ReturnType<typeof useLanguagePreference>}) {
  const [language, setLanguage, lang] = languagePreference;
  const {show} = useToast();
  const [, setTheme, theme] = useThemePreference();
  const [auth] = useState(() => {
    const challenge = new URLSearchParams(location.search).get("login_challenge");
    const remote = new RemoteAuth("");
    return challenge ? remote.browserLogin(challenge) : remote;
  });
  const [hash, setHash] = useState(location.hash);
  const [session, setSession] = useState<Awaited<ReturnType<typeof authorizeOperations>>>();
  const slots = useOperationsExtensions(extensions, session?.profile.is_admin === true);
  const extra: OperationsPanel[] = [];
  const ids = new Set(builtins.map(p => p.id));
  for (const page of slots?.["operations.panels"] ?? []) {
    if (!/^[a-z][a-z0-9-]*$/.test(page.id) || ids.has(page.id)) continue;
    ids.add(page.id);
    extra.push(page);
  }
  const extension = extra.find(p => hash === `#${p.id}`);
  const builtin = builtins.find(p => hash === `#${p.id}`) ?? builtins[0];
  const panel = extension ?? builtin;
  const [notFound, setNotFound] = useState(false);
  const [pending, setPending] = useState<Verification>();
  const started = useRef(false);
  const notify = useCallback((text: string, intent?: "warning") => {
    show(text, {tone:intent ? "error" : "success"});
  }, [show]);
  const onError = useCallback((cause: unknown) => {
    if (cause instanceof AccountError && (cause.status === 401 || cause.status === 403)) return;
    notify(message(cause), "warning");
  }, [notify]);
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    document.documentElement.lang = lang;
    document.title = login ? t("登录 · 派派协作", "Sign in · PaiCo") : notFound ? "404" :
      session ? t("运维台 · 派派协作", "Operations · PaiCo") : t("派派协作", "PaiCo");
  }, [theme, lang, login, notFound, session]);
  useEffect(() => {
    if (login || started.current) return;
    started.current = true;
    const deny = () => { setSession(undefined); setNotFound(true); };
    authorize(receipt => new Promise<void>((resolve, reject) => setPending({receipt, resolve, reject})), deny)
      .then(result => {setHash(location.hash); setSession(result);})
      .catch(deny);
  }, [login]);
  useEffect(() => {
    const change = () => setHash(location.hash);
    window.addEventListener("hashchange", change);
    return () => window.removeEventListener("hashchange", change);
  }, []);
  useEffect(() => {
    if (session && hash && hash !== `#${panel.id}`) {
      history.replaceState(null, "", `#${panel.id}`);
      setHash(location.hash);
    }
    if (session) document.querySelector(".ops-shell nav [aria-current]")?.scrollIntoView({block: "nearest", inline: "nearest"});
  }, [hash, panel, session]);
  if (login) return <LoginScreen auth={auth} lang={lang} language={language} setLanguage={setLanguage} theme={theme}
    restartLogin={auth instanceof RemoteAuth ? undefined : () => location.replace(basePath)}
    callbackError={null} login={async () => {if (auth instanceof RemoteAuth) location.replace(basePath);}} />;
  if (notFound) return <main className="ops-center">404 · {t("页面不存在", "Page not found")}</main>;
  if (!session) return null;
  const themeLabel = theme === "dark" ? t("切换到浅色模式", "Switch to light mode") : t("切换到深色模式", "Switch to dark mode");
  return <div className="ops-shell">
    <aside><div className="ops-brand"><AppIcon theme={theme} />{t("派派协作", "PaiCo")}<span>{t("运维台", "Operations")}</span></div>
      <nav>{[...builtins, ...extra].map(({id, label, icon: Icon}) => <a key={id} href={`#${id}`} aria-current={panel.id === id ? "page" : undefined}><Icon />{typeof label === "string" ? label : label[lang]}</a>)}
      </nav>
      <button className="icon-button ops-theme" title={themeLabel} aria-label={themeLabel} onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>
        {theme === "dark" ? <Sun /> : <Moon />}
      </button>
    </aside>
    <main key={panel.id} id={panel.id} className={extension && "ops-extension"}>
      {extension ? <extension.Panel lang={lang} />
        : <builtin.Panel {...session} notify={notify} onError={onError}
            rowActions={slots?.["operations.userRowActions"]} />}
    </main>
    {pending && <Verify client={session.client} pending={pending} close={() => setPending(undefined)} />}
  </div>;
}
