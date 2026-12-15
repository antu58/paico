import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowUpRight, Check, ChevronRight, Copy, Terminal } from "lucide-react";
import { cloudErrorCode, cloudErrorStatus, installedCloudAgents, isCloudConflict, type CloudAgent, type CloudAgentsApi, type CloudCatalog, type CloudEngine, type CloudLoginSession } from "../api/cloudAgents";
import { loginPoll } from "./loginPoll";
import { desktop } from "../desktop";
import { CloudAgentMark } from "./CloudAgentMark";
import type { Lang } from "../preferences";

export function cloudText(lang: Lang) {
  return (zh: string, en: string) => lang === "zh" ? zh : en;
}
export function cloudError(error: unknown, lang: Lang) {
  const t = cloudText(lang);
  switch (cloudErrorCode(error)) {
    case "INVALID_CLI_CALLBACK": return t("回调链接或授权码不正确，请检查后重试。","Check the callback link or authorization code and try again.");
    case "INVALID_CLOUD_SELECTION": return t("模型或思考强度已不可用，请重新选择。","That model or thinking level is no longer available. Choose another.");
    case "CLOUD_AGENT_NOT_FOUND": return t("此智能体已不可用，请刷新后重试。","This agent is no longer available. Refresh and try again.");
    case "CLOUD_AGENT_UNAVAILABLE": return t("智能体暂不可用，请稍后重试。","The agent is temporarily unavailable. Try again shortly.");
  }
  if ([401,403].includes(cloudErrorStatus(error) ?? 0)) return t("请重新登录派派协作后重试。","Sign back in to PaiCo and try again.");
  return t("暂时无法完成操作，请重试。","Could not complete the action. Try again.");
}
export function cloudAuthorizationURL(raw?: string) {
  if (!raw) return undefined;
  try {
    const url = new URL(raw);
    if (url.protocol === "https:" && url.hostname && !url.username && !url.password) return url.href;
  } catch { /* An unusable link is never rendered. */ }
}

type LoginProps = {
  client: CloudAgentsApi;
  catalog?: CloudCatalog;
  catalogLoading: boolean;
  catalogError: string;
  lang: Lang;
  disabled?: boolean;
  mode: "onboarding" | "add";
  onRefresh: () => void;
  onModeChange: () => void;
  onComplete: (engine: CloudEngine, catalog?: CloudCatalog) => void;
  onActiveChange?: (active: boolean) => void;
};

// Mounted only on the first wizard step or inside Add Agent. Login material is
// intentionally never shared with Workspace, events, alerts, or storage.
export function CloudLogin({client,catalog,catalogLoading,catalogError,lang,disabled,mode,onRefresh,onModeChange,onComplete,onActiveChange}: LoginProps) {
  const t = cloudText(lang);
  const onboarding = mode === "onboarding";
  const [engine,setEngine] = useState<CloudEngine>();
  const [session,setSession] = useState<CloudLoginSession>();
  const [starting,setStarting] = useState(false);
  const [submitting,setSubmitting] = useState(false);
  const [submitted,setSubmitted] = useState(false);
  const [callback,setCallback] = useState("");
  const [copied,setCopied] = useState(false);
  const [error,setError] = useState("");
  const operation = useRef(0);
  const replacing = useRef(false);
  const pending = useRef<string | undefined>(undefined);
  const submission = useRef<AbortController | undefined>(undefined);
  const heading = useRef<HTMLHeadingElement>(null);
  const props = useRef({onModeChange,onComplete,onActiveChange});
  props.current = {onModeChange,onComplete,onActiveChange};
  const cancel = (id: string) => { void client.cancelCloudLogin(id).catch(() => {}); };
  function invalidate() {
    operation.current++;
    submission.current?.abort();
    submission.current = undefined;
    const id = pending.current;
    pending.current = undefined;
    if (id) cancel(id);
  }
  function closeLogin() {
    invalidate();
    setEngine(undefined); setSession(undefined); setCallback(""); setError("");
    setStarting(false); setSubmitting(false); setSubmitted(false); setCopied(false);
    props.current.onActiveChange?.(false);
  }
  useLayoutEffect(() => {
    window.addEventListener("pagehide",closeLogin);
    const unlisten = desktop?.onWindowHidden?.(closeLogin);
    return () => {
      window.removeEventListener("pagehide",closeLogin);
      unlisten?.();
      invalidate();
    };
  }, [client]);
  useEffect(() => { if (engine) heading.current?.focus({preventScroll:true}); }, [engine]);

  function accept(value: CloudLoginSession) {
    pending.current = value.status === "pending" ? value.session_id : undefined;
    if (value.status !== "pending") {
      setCallback(""); setCopied(false); setError(""); setSubmitted(false);
    }
    if (value.status === "completed" || value.status === "succeeded") {
      closeLogin();
      props.current.onComplete(value.engine,value.agents);
    } else if (value.status === "pending") setSession(value);
    else setSession({session_id:value.session_id,engine:value.engine,expires_at:value.expires_at,status:value.status});
  }
  function expire(value: CloudLoginSession) {
    invalidate();
    setSubmitting(false);
    accept({session_id:value.session_id,engine:value.engine,expires_at:value.expires_at,status:"expired"});
  }
  function blocked(cause: unknown) {
    if (!isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) return false;
    closeLogin();
    props.current.onModeChange();
    return true;
  }
  async function start(target: CloudEngine) {
    invalidate();
    replacing.current = installedCloudAgents(catalog).some(a => a.engine === target && a.logged_in);
    const current = operation.current;
    props.current.onActiveChange?.(true);
    setEngine(target); setStarting(true); setSession(undefined); setError(""); setCallback(""); setCopied(false); setSubmitted(false);
    try {
      const value = await client.startCloudLogin(target);
      if (current !== operation.current) {
        // Closing before the start response must not orphan a server session.
        if (value.status === "pending") cancel(value.session_id);
        return;
      }
      accept(value);
    } catch (cause) {
      if (current === operation.current && !blocked(cause)) setError(cloudError(cause,lang));
    } finally { if (current === operation.current) setStarting(false); }
  }
  useEffect(() => {
    if (session?.status !== "pending") return;
    const value = session;
    const current = operation.current;
    const expires = Date.parse(session.expires_at);
    const timer = setTimeout(() => { if (current === operation.current) expire(value); }, Number.isFinite(expires) ? Math.max(0, expires-Date.now()) : 300_000);
    return () => clearTimeout(timer);
  }, [client,session?.session_id,session?.status,session?.expires_at]);
  useEffect(() => {
    if (session?.status !== "pending" || pending.current !== session.session_id || submitting || disabled) return;
    // App already refreshes the catalog on foreground and cloud node updates.
    if (!replacing.current && installedCloudAgents(catalog).some(agent => agent.engine === session.engine && agent.logged_in)) {
      accept({...session,status:"completed",agents:catalog});
    }
  }, [catalog,session,submitting,disabled]);

  useEffect(() => {
    if (session?.status !== "pending" || submitting || disabled) return;
    const value = session;
    const control = new AbortController();
    const current = operation.current;
    const id = session.session_id;
    let delay = 600;
    const schedule = loginPoll(control.signal, poll);
    async function poll(signal: AbortSignal) {
      const alive = () => !signal.aborted && current === operation.current && pending.current === id;
      if (!alive() || submission.current) return;
      try {
        const result = await client.getCloudLogin(id,signal);
        if (!alive() || submission.current) return;
        accept(result);
        if (result.status !== "pending") return;
      } catch (cause) {
        if (!alive() || submission.current || blocked(cause)) return;
        const status = cloudErrorStatus(cause);
        if (status === 404) { expire(value); return; }
        if (status === 401 || status === 403) {
          cancel(id);
          accept({session_id:id,engine:value.engine,expires_at:value.expires_at,status:"failed"});
          setError(cloudError(cause,lang));
          return;
        }
      }
      delay = Math.min(4000,Math.ceil(delay*1.6));
      schedule(delay);
    }
    schedule(delay);
    return () => control.abort();
  }, [client,session?.session_id,session?.status,submitting,disabled,lang]);

  async function submit() {
    if (session?.status !== "pending" || submission.current || submitted || disabled) return;
    const value = callback.trim();
    const bytes = new TextEncoder();
    if (!value || bytes.encode(value).length > 8192 || bytes.encode(JSON.stringify({callback:value})).length > 16384) {
      setError(t("请检查回调链接或授权码的长度。","Check the length of the callback link or authorization code."));
      return;
    }
    const current = operation.current;
    const control = new AbortController();
    submission.current = control;
    setSubmitting(true); setError("");
    try {
      const result = await client.submitCloudLogin(session.session_id,value,control.signal);
      if (current !== operation.current) return;
      setCallback("");
      setSubmitted(result.status === "pending");
      accept(result);
    } catch (cause) {
      if (current !== operation.current || blocked(cause)) return;
      if (cloudErrorStatus(cause) === 404) {
        expire(session);
      } else if (isCloudConflict(cause,"CLI_LOGIN_NOT_PENDING")) {
        setCallback(""); setSubmitted(true); // Let the authoritative session read settle it.
      } else setError(cloudError(cause,lang));
    } finally {
      if (submission.current === control) { submission.current = undefined; setSubmitting(false); }
    }
  }

  if (engine) {
    const name = installedCloudAgents(catalog).find(agent => agent.engine === engine)?.name ?? engine;
    const url = cloudAuthorizationURL(session?.auth_url);
    const pending = session?.status === "pending";
    const code = pending && session.flow === "device_code" ? session.user_code : undefined;
    const terminal = !starting && !pending;
    const status = (starting || pending) && <p className="cloud-status" role="status"><span className="cloud-spinner" aria-hidden="true"/>{starting || !url ? t("正在准备授权…","Preparing authorization…") : t("等待授权完成…","Waiting for authorization…")}</p>;
    return <section className="cloud-login-card" aria-label={t("授权登录","Agent authorization")}>
      <h3 ref={heading} tabIndex={-1}>
        {onboarding ? <><CloudAgentMark engine={engine}/>{t(`${name} 授权登录`,`Authorize ${name}`)}</> : <><Terminal size={16} aria-hidden="true"/>{name}</>}
      </h3>
      {pending && url && <>
        {session.instructions?.[lang] ? <p className="cloud-help">{session.instructions[lang]}</p> :
          session.flow === "device_code" && <p className="cloud-help">{code ? t("打开授权页，输入设备码。","Open the authorization page and enter the device code.") : t("在授权页登录后返回。","Sign in on the authorization page, then return.")}</p>}
        {code && <div className="cloud-device-code"><code>{code}</code>
          <button type="button" className="secondary ghost" onClick={async () => {
            const current = operation.current;
            try { await navigator.clipboard.writeText(code); if (current === operation.current) setCopied(true); }
            catch { if (current === operation.current) setError(t("无法自动复制，请选中设备码复制。","Could not copy automatically. Select and copy the code.")); }
          }}>{copied ? <Check size={14}/> : <Copy size={14}/>} {copied?t("已复制","Copied"):t("复制设备码","Copy code")}</button>
        </div>}
        {/* Electron's existing window-open handler dispatches HTTP(S) to shell.openExternal. */}
        <a className={onboarding ? "primary cloud-auth-link" : "secondary cloud-auth-link"} href={url} target="_blank" rel="noopener noreferrer">{t("前往官方授权页","Open authorization page")}<ArrowUpRight size={15}/></a>
        {session.flow === "callback_url" && !submitted && <form className="cloud-inline-form" autoComplete="off" onSubmit={e=>{e.preventDefault();void submit();}}>
          <input className="cloud-callback-input" type="text" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={8192} aria-label={t("回调链接或授权码","Callback link or authorization code")}
            placeholder={t("粘贴回调链接或授权码","Paste callback link or code")} value={callback} disabled={submitting||disabled}
            onChange={event=>{setCallback(event.target.value);setError("");}} />
          <button type="submit" className="primary" disabled={disabled||submitting||!callback.trim()}>{submitting?t("提交中…","Submitting…"):t("提交","Submit")}</button>
        </form>}
      </>}
      {!onboarding && status}
      {terminal && !error && <p className="cloud-help" role="status">{session?.status === "expired"?t("授权已超时，请重试。","Authorization expired. Try again."):session?.status === "canceled"?t("登录已取消。","Sign-in canceled."):t("登录未完成，请重试。","Sign-in did not finish. Try again.")}</p>}
      {error && <p className="cloud-error" role="alert">{error}</p>}
      <div className="cloud-login-actions">
        {onboarding && status}
        <button type="button" className="secondary ghost" onClick={closeLogin}>{terminal?t("返回列表","Back to agents"):t("取消登录","Cancel sign-in")}</button>
        {terminal && <button type="button" className="primary" disabled={disabled} onClick={()=>void start(engine)}>{t("重试","Retry")}</button>}
      </div>
    </section>;
  }
  const rows = installedCloudAgents(catalog);
  if (catalogError) return <div className="cloud-empty">
    <p role="alert" className="cloud-error">{catalogError}</p>
    <button type="button" className="secondary" disabled={disabled} onClick={onRefresh}>{t("刷新","Refresh")}</button>
  </div>;
  if (!rows.length) return <div className="cloud-empty">
    <p role="status">{catalogLoading ? t("正在加载智能体…","Loading agents…") : t("云电脑尚未安装智能体。","No agents are installed on Cloud Computer.")}</p>
    {!catalogLoading && <button type="button" className="secondary" disabled={disabled} onClick={onRefresh}>{t("刷新","Refresh")}</button>}
  </div>;

  const login = (agent: CloudAgent) => ({
    disabled: disabled || catalogLoading,
    "aria-label": agent.logged_in?t(`重新登录 ${agent.name}`,`Sign in to ${agent.name} again`):t(`登录 ${agent.name}`,`Sign in to ${agent.name}`),
    onClick: () => void start(agent.engine),
  });
  if (!onboarding) return <ul className="cloud-agent-list">{rows.map(agent => <li key={agent.engine}>
    <Terminal size={16} aria-hidden="true"/>
    <strong title={agent.name}>{agent.name}</strong>
    <button type="button" className="secondary" {...login(agent)}>{agent.logged_in?t("重新登录","Sign in again"):t("登录","Sign in")}</button>
  </li>)}</ul>;

  return <AgentTiles count={rows.length} lang={lang}>
    {rows.map(agent => {
      const identity = <><CloudAgentMark engine={agent.engine}/><strong title={agent.name}>{agent.name}</strong></>;
      return <li key={agent.engine}>
        {agent.logged_in ? <div className="cloud-agent-tile is-signed">
          {identity}
          <span className="cloud-connected"><Check size={13} strokeWidth={2.4} aria-hidden="true"/>{t("已登录","Signed in")}</span>
        </div> : <button type="button" className="cloud-agent-tile" {...login(agent)}>
          {identity}
          <span className="cloud-tile-action">{t("登录","Sign in")}<ChevronRight size={14} aria-hidden="true"/></span>
        </button>}
      </li>;
    })}
  </AgentTiles>;
}

function AgentTiles({count,lang,children}: {count: number; lang: Lang; children: React.ReactNode}) {
  const [atEnd,setAtEnd] = useState(false);
  return <>
    <ul className={count >= 4 ? "cloud-agent-tiles cloud-agent-tiles--grid" : "cloud-agent-tiles"}
      onScroll={({currentTarget: list}) => setAtEnd(list.scrollHeight - list.clientHeight - list.scrollTop <= 1)}>
      {children}
    </ul>
    {count > 6 && <p className="cloud-scroll-hint" aria-hidden="true" style={{visibility:atEnd ? "hidden" : "visible"}}>
      {cloudText(lang)(`向上滑动查看更多（共 ${count} 家智能体）`,`Scroll for more (${count} agents)`)}
    </p>}
  </>;
}
