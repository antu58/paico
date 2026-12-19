import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowUpRight, Check, Copy } from "lucide-react";
import { cloudErrorCode, cloudErrorStatus, accountName, isCloudConflict, type CloudAccount, type CloudAgentsApi, type LoginMethod, type CloudLoginSession } from "../api/cloudAgents";
import { loginPoll } from "./loginPoll";
import { desktop } from "../desktop";
import { Modal } from "./ui";
import type { Lang } from "../preferences";

export function cloudText(lang: Lang) {
  return (zh: string, en: string) => lang === "zh" ? zh : en;
}
export function cloudError(error: unknown, lang: Lang) {
  const t = cloudText(lang);
  switch (cloudErrorCode(error)) {
    case "CLI_AUTH_REQUIRED": return t("请重新连接该账号。","Reconnect this account.");
    case "INVALID_CLI_CALLBACK": return t("回调链接或授权码不正确，请检查后重试。","Check the callback link or authorization code and try again.");
    case "INVALID_CLOUD_SELECTION": return t("模型或思考强度已不可用，请重新选择。","That model or thinking level is no longer available. Choose another.");
    case "CLOUD_ACCOUNT_NOT_FOUND": return t("账号已移除，请刷新。","Account removed. Refresh the list.");
    case "CLOUD_KEY_REQUIRED": return t("请为新地址或厂商填写新密钥。","Enter a new key for this provider or URL.");
    case "CLOUD_TEST_LIMIT": return t("请稍后再测试。","Wait a moment before testing again.");
    case "CLOUD_TEST_FAILED": return t("连接失败，请核对账号与模型。","Connection failed. Check the account and model.");
    case "CLOUD_AGENT_UNAVAILABLE": return t("账号暂不可用，请稍后重试。","The account is temporarily unavailable. Try again shortly.");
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

export function CloudLogin({client,account,lang,disabled,onModeChange,onComplete,close}: {
  client:CloudAgentsApi; account:CloudAccount; lang:Lang; disabled?:boolean;
  onModeChange:()=>void; onComplete:()=>void; close:()=>void;
}) {
  const t=cloudText(lang);
  const [method,setMethod]=useState<LoginMethod>();
  const [session,setSession] = useState<CloudLoginSession>();
  const [starting,setStarting] = useState(false);
  const [submitting,setSubmitting] = useState(false);
  const [submitted,setSubmitted] = useState(false);
  const [callback,setCallback] = useState("");
  const [copied,setCopied] = useState(false);
  const [error,setError] = useState("");
  const operation = useRef(0);
  const pending = useRef<string | undefined>(undefined);
  const submission = useRef<AbortController | undefined>(undefined);
  const props = useRef({onModeChange,onComplete,close});
  props.current = {onModeChange,onComplete,close};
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
    setSession(undefined); setCallback(""); setError("");
    setStarting(false); setSubmitting(false); setSubmitted(false); setCopied(false);
    props.current.close();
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

  function accept(value: CloudLoginSession) {
    pending.current = value.status === "pending" ? value.session_id : undefined;
    if (value.status !== "pending") {
      setCallback(""); setCopied(false); setError(""); setSubmitted(false);
    }
    if (value.status === "completed") {
      closeLogin();
      props.current.onComplete();
    } else if (value.status === "pending") setSession(value);
    else setSession({session_id:value.session_id,expires_at:value.expires_at,status:value.status});
  }
  function expire(value: CloudLoginSession) {
    invalidate();
    setSubmitting(false);
    accept({session_id:value.session_id,expires_at:value.expires_at,status:"expired"});
  }
  function blocked(cause: unknown) {
    if (!isCloudConflict(cause,"CLOUD_MODE_PLATFORM_MANAGED")) return false;
    closeLogin();
    props.current.onModeChange();
    return true;
  }
  async function start(target: LoginMethod) {
    invalidate();
    const current = operation.current;
    setMethod(target); setStarting(true); setSession(undefined); setError(""); setCallback(""); setCopied(false); setSubmitted(false);
    try {
      const value = await client.startCloudLogin(account.id,target);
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
          accept({session_id:id,expires_at:value.expires_at,status:"failed"});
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
    setCallback("");
    const current = operation.current;
    const control = new AbortController();
    submission.current = control;
    setSubmitting(true); setError("");
    try {
      const result = await client.submitCloudLogin(session.session_id,value,control.signal);
      if (current !== operation.current) return;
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

  useEffect(()=>{
    if(account.methods?.length!==1)return;
    const id=setTimeout(()=>void start(account.methods![0]),0);
    return ()=>clearTimeout(id);
  },[]);
  const url=cloudAuthorizationURL(session?.auth_url);
  const code=session?.flow==="device_code"?session.user_code:undefined;
  const paste=session?.flow==="copy_code"?t("粘贴授权码 code#state","Paste code#state"):t("粘贴回跳链接","Paste redirect URL");
  return <Modal className="cloud-modal" title={accountName(account)} close={closeLogin} closeLabel={t("关闭","Close")}>
    <div className="cloud-login-card">
      {!method && account.methods?.length!==1 && account.methods?.map(m=><button key={m} className="secondary" disabled={disabled} onClick={()=>void start(m)}>
        {m==="browser"?t("浏览器登录","Browser sign-in"):m==="copy_code"?t("复制授权码","Copy authorization code"):t("使用设备码","Use device code")}
      </button>)}
      {starting && <span role="status">{t("正在连接…","Connecting…")}</span>}
      {session?.status==="pending" && <>
        {code && <div className="cloud-device-code"><code>{code}</code>
          <button className="secondary" onClick={async()=>{
            try{await navigator.clipboard.writeText(code);setCopied(true);}
            catch{setError(t("请手动复制设备码。","Select and copy the code."));}
          }}>{copied?<Check size={14}/>:<Copy size={14}/>} {copied?t("已复制","Copied"):t("复制设备码","Copy code")}</button>
        </div>}
        {url && <a className="primary cloud-auth-link" href={url} target="_blank" rel="noopener noreferrer">{t("打开授权页","Open authorization page")}<ArrowUpRight size={15}/></a>}
        {(session.flow==="callback_url"||session.flow==="copy_code")&&!submitted &&
          <form className="cloud-inline-form" autoComplete="off" onSubmit={e=>{e.preventDefault();void submit();}}>
            <input type="password" className="cloud-callback-input" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={8192} aria-label={paste}
              placeholder={paste} value={callback} disabled={submitting||disabled} onChange={e=>{setCallback(e.target.value);setError("");}}/>
            <button className="primary" disabled={disabled||submitting||!callback.trim()}>{t("提交","Submit")}</button>
          </form>}
        <div className="cloud-status"><span className="cloud-spinner"/>{t("等待授权…","Waiting for authorization…")}</div>
      </>}
      {session && session.status!=="pending"&&!error && <span role="alert">{session.status==="expired"?t("授权已超时","Authorization expired"):t("未完成登录","Sign-in incomplete")}</span>}
      {error && <span className="cloud-error" role="alert">{error}</span>}
      <div className="cloud-login-actions"><button className="secondary ghost" onClick={closeLogin}>{t("取消","Cancel")}</button>
        {method&&!starting&&session?.status!=="pending"&&<button className="primary" onClick={()=>void start(method)}>{t("重试","Retry")}</button>}
      </div>
    </div>
  </Modal>;
}
