import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, Bell, HardDrive, Cpu, Puzzle, Users, Sun, Moon } from "lucide-react";
import { RemoteAuth } from "../api/auth";
import { basePath } from "../routes";
import { AppIcon } from "../components/AppIcon";
import { LoginScreen } from "../components/WorkspaceDialogs";
import { Modal } from "../components/overlays";
import { useLanguagePreference, useThemePreference } from "../preferences";
import { AccountError, authorizeOperations, t, type AccountClient } from "./api";
import { Button, Field } from "./ui";
import { UsersPanel } from "./UsersPanel";
import { PushPanel } from "./PushPanel";
import { SkiffCloudStoragePanel } from "./SkiffCloudStoragePanel";
import { SkiffCloudAgentsPanel } from "./SkiffCloudAgentsPanel";
import { SkiffRecommendedSkillsPanel } from "./SkiffRecommendedSkillsPanel";
import "./operations.css";

const panels = [
  {id: "users-panel", label: t("用户管理", "Users"), icon: Users, Panel: UsersPanel},
  {id: "skiff-cloud-storage-panel", label: t("云存储", "Cloud storage"), icon: HardDrive, Panel: SkiffCloudStoragePanel},
  {id: "skiff-cloud-agents-panel", label: t("云端智能体", "Cloud agents"), icon: Cpu, Panel: SkiffCloudAgentsPanel},
  {id: "skiff-skills-panel", label: t("推荐技能", "Recommended skills"), icon: Puzzle, Panel: SkiffRecommendedSkillsPanel},
  {id: "push-panel", label: t("消息推送", "Push notifications"), icon: Bell, Panel: PushPanel},
];
const currentPanel = () => panels.find(panel => location.hash === `#${panel.id}`) || panels[0];
const message = (error: unknown) => error instanceof AccountError ? error.message : typeof error === "string" ? error : t("连接失败，请重试", "Connection failed. Please retry.");
type Verification = {resolve: () => void; reject: (error: Error) => void};
function Verify({client, pending, close}: {client: AccountClient; pending: Verification; close: () => void}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function verify(code: string) {
    setBusy(true);
    try {
      await client.request("/api/reauth", {method: "POST", body: JSON.stringify({verification_code: code})}, false);
      close(); pending.resolve();
    } catch (cause) { setError(message(cause)); }
    finally { setBusy(false); }
  }
  return <Modal closeLabel={t("关闭", "Close")} className="ops-modal" title={t("验证身份", "Verify your identity")} dismissible={!busy}
    close={() => {close(); pending.reject(new AccountError(t("已取消", "Canceled")));}}
    onSubmit={event => {event.preventDefault(); void verify(String(new FormData(event.currentTarget).get("code")));}}
    footer={<Button type="submit" appearance="primary" disabled={busy}>{t("确认", "Confirm")}</Button>}>
    <Field label={t("验证码", "Verification code")} validationMessage={error}><input autoFocus name="code" autoComplete="one-time-code" required pattern="[0-9]{6}" inputMode="numeric" /></Field>
  </Modal>;
}

export function IdentityPage({login}: {login: boolean}) {
  const [language, setLanguage, lang] = useLanguagePreference();
  const [, setTheme, theme] = useThemePreference();
  const [auth] = useState(() => {
    const challenge = new URLSearchParams(location.search).get("login_challenge");
    const remote = new RemoteAuth("");
    return challenge ? remote.browserLogin(challenge) : remote;
  });
  const [panel, setPanel] = useState(currentPanel);
  const [session, setSession] = useState<Awaited<ReturnType<typeof authorizeOperations>>>();
  const [notFound, setNotFound] = useState(false);
  const [pending, setPending] = useState<Verification>();
  const [notice, setNotice] = useState<{text: string; host: Element; warning: boolean}>();
  const started = useRef(false);
  const notify = useCallback((text: string, intent?: "warning") => {
    setNotice({text, warning: !!intent, host: (intent && document.querySelector("dialog[open]:last-of-type")) || document.body});
  }, []);
  const onError = useCallback((cause: unknown) => notify(message(cause), "warning"), [notify]);
  useEffect(() => {
    if (!notice) return;
    const timer = setTimeout(() => setNotice(undefined), 4000);
    return () => clearTimeout(timer);
  }, [notice]);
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
    authorizeOperations(() => new Promise<void>((resolve, reject) => setPending({resolve, reject})), deny)
      .then(result => {setPanel(currentPanel()); setSession(result);})
      .catch(deny);
  }, [login]);
  useEffect(() => {
    const change = () => setPanel(currentPanel());
    window.addEventListener("hashchange", change);
    return () => window.removeEventListener("hashchange", change);
  }, []);
  useEffect(() => {
    if (session) document.querySelector(".ops-shell nav [aria-current]")?.scrollIntoView({block: "nearest", inline: "nearest"});
  }, [panel, session]);
  if (login) return <LoginScreen auth={auth} lang={lang} language={language} setLanguage={setLanguage} theme={theme}
    callbackError={null} login={async () => {if (auth instanceof RemoteAuth) location.replace(basePath);}} />;
  if (notFound) return <main className="ops-center">404 · {t("页面不存在", "Page not found")}</main>;
  if (!session) return null;
  return <div className="ops-shell">
    <aside><div className="ops-brand"><AppIcon theme={theme} />{t("派派协作", "PaiCo")}<span>{t("运维台", "Operations")}</span>
      <button className="icon-button" aria-label={t("切换主题", "Toggle theme")} onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>{theme === "dark" ? <Sun /> : <Moon />}</button></div>
      <nav>{panels.map(({id, label, icon: Icon}) => <a key={id} href={`#${id}`} aria-current={panel.id === id ? "page" : undefined}><Icon />{label}</a>)}</nav>
      <a className="ops-back" href={basePath}><ArrowLeft />{t("返回工作台", "Back to workspace")}</a>
    </aside>
    <main key={panel.id} id={panel.id}><panel.Panel {...session} notify={notify} onError={onError} /></main>
    {pending && <Verify client={session.client} pending={pending} close={() => setPending(undefined)} />}
    {notice && createPortal(<div className="ops-toast" role={notice.warning ? "alert" : "status"}>{notice.text}</div>, notice.host)}
  </div>;
}
