import { useCopyText } from "./useCopyText";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowUpRight, ChevronRight, Copy, Globe, KeyRound } from "lucide-react";
import { cloudErrorCode, cloudErrorStatus, accountName, isCloudConflict, type CloudAccount, type CloudAgentsApi, type LoginMethod, type CloudLoginSession } from "../api/cloudAgents";
import { loginPoll } from "./loginPoll";
import { desktop } from "../desktop";
import { Modal } from "./ui";
import { ServiceMark } from "./ServiceMark";
import { ChatGPTLogin } from "./ChatGPTLogin";
import type { Lang } from "../preferences";

export function cloudText(lang: Lang) {
  return (zh: string, en: string) => lang === "zh" ? zh : en;
}
export function cloudError(error: unknown, lang: Lang) {
  const t = cloudText(lang);
  switch (cloudErrorCode(error)) {
    case "CLOUD_STORE_UNAVAILABLE": return t("密钥存储暂不可用，请稍后重试。","Key storage is unavailable. Try again later.");
    case "CLOUD_DIRECTORY_EMPTY": return t("此连接未返回可用模型。","This connection returned no models.");
    case "CLOUD_DIRECTORY_FAILED": return t("未能获取模型列表，请检查接口地址后重试。","Unable to fetch models. Check the URL and retry.");
    case "CLOUD_DIRECTORY_UNSUPPORTED": return t("此接口不支持获取模型列表，请核对地址。","This endpoint doesn’t list models. Check the URL.");
    case "CLOUD_DIRECTORY_DENIED": return t("无权获取模型列表，请核对密钥和套餐权限。","Access denied. Check the key and your plan’s permissions.");
    case "CLOUD_ACCOUNT_CHANGED": return t("账号已更改，请重新打开。","The account changed. Reopen it.");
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
  const chatGPT=account.provider==="openai-codex";
  const initial = account.methods?.includes("device_code") ? "device_code" :
    account.methods?.length === 1 ? account.methods[0] : undefined;
  const [method,setMethod]=useState<LoginMethod|undefined>(initial);
  const [session,setSession] = useState<CloudLoginSession>();
  const [starting,setStarting] = useState(false);
  const [submitting,setSubmitting] = useState(false);
  const [openAttempted,setOpenAttempted]=useState(false);
  const [submitted,setSubmitted] = useState(false);
  const [callback,setCallback] = useState("");
  const copy = useCopyText(lang, true);
  const [pollFailed,setPollFailed]=useState(false);
  const [error,setError] = useState("");
  const operation = useRef(0);
  const check = useRef<()=>void>(undefined);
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
    setStarting(false); setSubmitting(false); setSubmitted(false);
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

  function accept(value: CloudLoginSession, target=method) {
    setPollFailed(false);
    // A pending session can initially have no challenge. Once supplied it
    // must belong to the selected flow before exposing any link or code.
    const preparing=!value.auth_url&&!value.user_code&&!value.flow;
    const challenge=value.auth_url&&(target==="device_code"
      ? value.flow==="device_code"&&value.user_code : value.flow==="callback_url");
    const invalid=chatGPT&&(!Number.isFinite(Date.parse(value.expires_at))||!preparing&&!challenge);
    if(value.status==="pending"&&(invalid||value.auth_url&&!cloudAuthorizationURL(value.auth_url))){
      cancel(value.session_id);
      value={...value,status:"failed"};
    }
    pending.current = value.status === "pending" ? value.session_id : undefined;
    if (value.status !== "pending") {
      setCallback(""); setError(""); setSubmitted(false);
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
    setOpenAttempted(false); setPollFailed(false); setMethod(target); setStarting(true); setSession(undefined); setError(""); setCallback(""); setSubmitted(false);
    try {
      const value = await client.startCloudLogin(account.id,target);
      if (current !== operation.current) {
        // Closing before the start response must not orphan a server session.
        if (value.status === "pending") cancel(value.session_id);
        return;
      }
      accept(value,target);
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
    let failures=0;
    let delay = 600;
    const schedule = loginPoll(control.signal, poll);
    check.current = schedule.resume;
    if(chatGPT)window.addEventListener("online",schedule.resume,{signal:control.signal});
    async function poll(signal: AbortSignal) {
      const alive = () => !signal.aborted && current === operation.current && pending.current === id;
      if (!alive() || submission.current) return;
      try {
        const result = await client.getCloudLogin(id,signal);
        if (!alive() || submission.current) return;
        if (result.session_id !== id) throw Error();
        failures=0;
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
        if(++failures>=2||chatGPT)setPollFailed(true);
      }
      delay = Math.min(4000,Math.ceil(delay*1.6));
      schedule(delay);
    }
    schedule(delay);
    return () => {check.current=undefined;control.abort();};
  }, [client,session?.session_id,session?.status,submitting,disabled,lang]);

  async function submit(input=callback) {
    if (session?.status !== "pending" || submission.current || submitted || disabled) return;
    const value = input.trim();
    const bytes = new TextEncoder();
    if (!value || bytes.encode(value).length > 8192 || bytes.encode(JSON.stringify({callback:value})).length > 16384) {
      setError(t("请检查回调链接或授权码的长度。","Check the length of the callback link or authorization code."));
      return;
    }
    setCallback("");
    const current = operation.current;
    const control = new AbortController();
    submission.current = control;
    setSubmitting(true); setPollFailed(false); setError("");
    try {
      const result = await client.submitCloudLogin(session.session_id,value,control.signal);
      if (current !== operation.current) return;
      if (result.session_id !== session.session_id) throw Error();
      setSubmitted(result.status === "pending");
      accept(result);
    } catch (cause) {
      if (current !== operation.current || blocked(cause)) return;
      if (cloudErrorStatus(cause) === 404) {
        expire(session);
      } else if (isCloudConflict(cause,"CLI_LOGIN_NOT_PENDING")) {
        setCallback(""); setSubmitted(true); // Let the authoritative session read settle it.
      } else if(cloudErrorStatus(cause)===400&&cloudErrorCode(cause)==="CLOUD_LOGIN_FAILED"){
        setError(cloudError({code:"INVALID_CLI_CALLBACK"},lang));
      } else {
        setCallback(value); // Masked retry after an interrupted automatic handoff.
        setError(cloudError(cause,lang));
      }
    } finally {
      if (submission.current === control) { submission.current = undefined; setSubmitting(false); }
    }
  }

  useEffect(()=>{
    if(!initial)return;
    const id=setTimeout(()=>void start(initial),0);
    return ()=>clearTimeout(id);
  },[]);
  useEffect(()=>{
    if(!desktop?.waitCloudCallback || session?.status!=="pending" || session.flow!=="callback_url" ||
       !session.auth_url || disabled || submitting || submitted)return;
    const id=session.session_id;
    let active=true;
    void desktop.waitCloudCallback(session.auth_url,Date.parse(session.expires_at)).then(value=>{
      if(active && pending.current===id && value)void submit(value);
    }).catch(()=>{}); // Older shell or occupied port: the paste form stays available.
    return ()=>{active=false;void desktop?.closeCloudCallback?.().catch(()=>{});};
  },[session?.session_id,session?.auth_url,session?.status,session?.flow,session?.expires_at,disabled,submitting,submitted]);

  function labelFor(method:LoginMethod){
    return method==="browser"?t("浏览器登录","Browser sign-in"):method==="copy_code"?t("复制授权码","Copy authorization code"):t("使用设备码","Use device code");
  }
  function instructions(method:LoginMethod) {
    if(method==="device_code"&&["kimi-coding","xai"].includes(account.provider))
      return t("打开授权页确认，如有提示再输入设备码，返回后自动确认","Open the authorization page and approve. Enter the device code if prompted, then return here.");
    if(method==="device_code")return t("在授权页输入设备码，返回后自动确认","Enter the device code on the authorization page. Return here for automatic confirmation.");
    if(method==="copy_code")return t("授权后，复制完整授权码并粘贴到这里","After authorizing, copy the full code and paste it here.");
    if(account.provider==="google")return t("授权后，粘贴 Google 提供的授权码或完整返回链接","After authorizing, paste the code from Google or the full redirect URL.");
    if(desktop?.waitCloudCallback)return t("授权后返回派派协作。若未自动连接，请复制浏览器地址栏的完整链接，粘贴到下方。","Return to PaiCo after authorizing. If sign-in doesn’t finish, copy the full URL from the browser’s address bar and paste it below.");
    return t("授权后，即使页面打不开，也请复制浏览器地址栏的完整链接，粘贴到下方并提交。","After authorization, copy the full URL from the browser’s address bar, paste it below and submit, even if the page won’t load.");
  }
  const url=cloudAuthorizationURL(session?.auth_url);
  const code=session?.flow==="device_code"?session.user_code:undefined;
  const confirming=submitting||submitted;
  const paste=account.provider==="google"?t("授权码或完整返回链接","Code or full redirect URL"):session?.flow==="copy_code"?t("完整授权码","Full authorization code"):t("完整返回链接","Full redirect URL");
  if(chatGPT && (method==="device_code"||method==="browser")){
    return <ChatGPTLogin key={session?.session_id??method} lang={lang} methods={account.methods??[]} method={method}
      session={session} url={url} code={code} error={error} pollFailed={pollFailed} disabled={disabled||starting}
      confirming={confirming} close={closeLogin} start={start} check={()=>check.current?.()}
      callback={callback} edit={value=>{setCallback(value);setError("");}} submit={()=>void submit()}/>;
  }
  return <Modal className="cloud-modal" title={<><ServiceMark provider={account.provider}/>{accountName(account)}</>} close={closeLogin} closeLabel={t("关闭","Close")}>
    <div className="cloud-login-card">
      {!method && account.methods?.map(m=>{
        const label=labelFor(m);
        return <button key={m} className="cloud-choice" aria-label={label} disabled={disabled} onClick={()=>void start(m)}>
          {m==="browser"?<Globe size={19}/>:<KeyRound size={19}/>}
          <span>{label}<small>{instructions(m)}</small></span><ChevronRight size={16}/>
        </button>;
      })}
      {starting && <span role="status">{t("正在连接…","Connecting…")}</span>}
      {session?.status==="pending" && <>
        {!confirming&&<>
          {url && method && <p className="cloud-hint">{instructions(method)}</p>}
          {code && <div className="cloud-device-code"><code>{code}</code>
            <button className="secondary" onClick={()=>void copy(code)}><Copy size={14}/> {t("复制设备码","Copy code")}</button>
          </div>}
          {url && <a className="primary cloud-auth-link" href={url} onClick={()=>setOpenAttempted(true)} target="_blank" rel="noopener noreferrer">{t("打开授权页","Open authorization page")}<ArrowUpRight size={15}/></a>}
          {url&&openAttempted&&<p role="status" className="cloud-hint">{t("未打开？请再次点击「打开授权页」。","Didn’t open? Select “Open authorization page” again.")}</p>}
          {(session.flow==="callback_url"||session.flow==="copy_code") &&
            <form className="cloud-inline-form" autoComplete="off" onSubmit={e=>{e.preventDefault();void submit();}}>
              <input type="password" className="cloud-callback-input" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={8192} aria-label={paste}
                placeholder={paste} value={callback} disabled={submitting||disabled} onChange={e=>{setCallback(e.target.value);setError("");}}/>
              <button className="primary" disabled={disabled||submitting||!callback.trim()}>{t("提交","Submit")}</button>
            </form>}
        </>}
        {pollFailed?<span role="alert" className="cloud-error">{t("暂时无法确认授权状态，正在重试…","Unable to check authorization. Retrying…")}</span>:
          <div className="cloud-status" role="status"><span className="cloud-spinner"/>{confirming?t("正在确认授权…","Confirming authorization…"):url?t("等待授权…","Waiting for authorization…"):t("正在准备授权页…","Preparing authorization…")}</div>}
      </>}
      {session && session.status!=="pending"&&!error && <span role="alert">{session.status==="expired"?t("授权已超时","Authorization expired"):t("未完成登录","Sign-in incomplete")}</span>}
      {error && <span className="cloud-error" role="alert">{error}</span>}
      <div className="cloud-login-actions"><button className="secondary ghost" onClick={closeLogin}>{t("取消","Cancel")}</button>
        {method&&!starting&&!confirming&&account.methods?.filter(m=>m!==method).map(m=>
          <button key={m} className="secondary" aria-label={labelFor(m)} disabled={disabled} onClick={()=>void start(m)}>{labelFor(m)}</button>)}
        {method&&!starting&&session?.status!=="pending"&&<button className="primary" onClick={()=>void start(method)}>{t("重试","Retry")}</button>}
      </div>
    </div>
  </Modal>;
}
