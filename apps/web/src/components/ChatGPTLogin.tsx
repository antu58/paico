import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowUpRight, ChevronLeft, ChevronRight, CircleAlert, Clock, Copy, Globe, Link } from "lucide-react";
import type { CloudLoginSession, LoginMethod } from "../api/cloudAgents";
import { desktop } from "../desktop";
import type { Lang } from "../preferences";
import { Modal } from "./overlays";
import { ServiceMark } from "./ServiceMark";
import { useCopyText } from "./useCopyText";
import { useToast } from "./Toast";
import "./chatgpt-login.css";

type Props = {
  lang:Lang; method:"device_code"|"browser"; methods:LoginMethod[]; session?:CloudLoginSession;
  code?:string; url?:string; error:string; disabled?:boolean; confirming:boolean; pollFailed:boolean;
  callback:string; edit:(text:string)=>void; submit:()=>void;
  close:()=>void; check:()=>void; start:(method:LoginMethod)=>void;
};

// Reserve a tab in the click handler, before awaiting clipboard permission.
// Keep it detached and empty until the write succeeds.
function reserveTab() {
  if (desktop) return;
  let tab: Window|null = null;
  try {
    tab=window.open("about:blank","_blank");
    if (!tab) return;
    tab.opener=null;
    const meta=tab.document.createElement("meta");
    meta.name="referrer";
    meta.content="no-referrer";
    tab.document.head.append(meta);
    return tab;
  } catch { tab?.close(); }
}

export function ChatGPTLogin({lang,method,methods,session,code,url,error,disabled,confirming,pollFailed,
  callback,edit,submit,close,check,start}:Props) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const device=method==="device_code";
  const pending=session?.status==="pending";
  const expired=device&&session?.status==="expired";
  const canSwitch=methods.includes(device?"browser":"device_code");
  const [page,show]=useState<"main"|"help"|"address"|"paste">("main");
  const [waiting,wait]=useState(false);
  const [copyFailed,failed]=useState(false);
  const [openFailed,blocked]=useState(false);
  const copy=useCopyText(lang,true);
  const toast=useToast();
  const action=useRef<AbortController>(undefined);
  useLayoutEffect(()=>()=>action.current?.abort(),[pending,confirming,page]);

  async function pasteRedirect() {
    action.current?.abort();
    const control=action.current=new AbortController();
    try {
      const text=await navigator.clipboard.readText();
      if (!control.signal.aborted) edit(text);
    } catch {
      if (!control.signal.aborted) toast.show(t("请在输入框中手动粘贴。","Paste into the field manually."),{tone:"error",scope:"clipboard"});
    } finally {
      if (action.current===control) action.current=undefined;
    }
  }

  async function visit(mode:"copy"|"open"|"both"|"url") {
    if (!url || !session || disabled || Date.parse(session.expires_at)<=Date.now()) return;
    if (action.current && !action.current.signal.aborted) return;
    const control=action.current=new AbortController();
    const signal=control.signal;
    const open=mode==="both"||mode==="open";
    const copied=mode==="url"?copy(url,t("授权网址已复制","Authorization URL copied"),signal):
      mode!=="open"&&code?copy(code,t("设备码已复制","Device code copied"),signal):undefined;
    const tab=open?reserveTab():undefined;
    const cancel=()=>tab?.close();
    signal.addEventListener("abort",cancel);
    try {
      if (copied) {
        const ok=await copied;
        if (signal.aborted||mode==="url") return;
        failed(!ok);
        if (!ok) { cancel(); return; }
      }
      if (!open || Date.parse(session.expires_at)<=Date.now()) { cancel(); return; }
      signal.removeEventListener("abort",cancel);
      let opened=false;
      try {
        if (desktop?.openCloudAuthorization) opened=await desktop.openCloudAuthorization(url);
        else if (desktop) window.open(url,"_blank","noopener,noreferrer");
        else if (tab && !tab.closed) { tab.location.replace(url); opened=true; }
      } catch { cancel(); }
      if (signal.aborted) return;
      blocked(!opened);
      wait(opened);
      show(device?opened?"main":"address":"paste");
    } finally {
      if (action.current===control) action.current=undefined;
    }
  }

  const help=t("登录遇到问题？","Trouble signing in?");
  const go=t("前往 ChatGPT","Open ChatGPT");
  const address=page==="address"&&pending&&code&&url;
  const paste=page==="paste"&&pending;
  const link=(text:string,click:()=>void)=><button className="chatgpt-help" disabled={disabled} onClick={click}>{text}<ChevronRight size={15}/></button>;
  const primary=(text:string,click:()=>void,external=false)=><button className="primary" disabled={disabled} onClick={click}>{text}{external&&<ArrowUpRight size={17}/>}</button>;
  const warning=(title:string,note:string)=><div role="alert"><strong><CircleAlert size={18}/>{title}</strong><p>{note}</p></div>;
  const status=(text:string)=><div className="chatgpt-status" role="status"><Clock size={17}/>{text}</div>;
  const network=warning(t("暂时无法确认登录状态","Can’t check sign-in status"),t("请检查网络连接，无需重复授权。","Check your connection. You don’t need to authorize again."));
  const retry=primary(t("重新检查","Check again"),check);
  const helpLink=device&&(canSwitch||code&&url)&&link(help,()=>show("help"));
  const switchBack=!device&&canSwitch&&link(t("使用设备码","Use device code"),()=>start("device_code"));
  let title=t("登录 ChatGPT 账号","Sign in to ChatGPT");
  let back: (()=>void)|undefined;
  let body:ReactNode;
  if (confirming) {
    body=pollFailed?<>{network}{retry}</>:status(t("正在确认授权…","Confirming authorization…"));
  } else if (page==="help"&&helpLink) {
    title=help;
    back=()=>show("main");
    body=<div className="chatgpt-panel">
      {pending&&code&&url&&<button className="cloud-choice" onClick={()=>show("address")}><Link size={20}/>
        <span>{t("网页没打开","Page didn’t open")}<small>{t("复制授权网址，在浏览器中打开。","Copy the authorization URL and open it in a browser.")}</small></span><ChevronRight size={16}/>
      </button>}
      {canSwitch&&<button className="cloud-choice" disabled={disabled} onClick={()=>start("browser")}><Globe size={20}/>
        <span>{t("无法使用设备码","Can’t use the device code")}<small>{t("改用浏览器登录，手动粘贴返回链接。","Sign in with a browser and paste the redirect URL here.")}</small></span><ChevronRight size={16}/>
      </button>}
    </div>;
  } else if (!pending && (session||error)) {
    body=<>{expired?status(t("设备码已过期","Device code expired")):
      <span className="cloud-error" role="alert">{error||t("未完成登录","Sign-in incomplete")}</span>}
      {primary(expired?t("获取新设备码","Get a new code"):t("重试","Retry"),()=>start(method))}
      {helpLink}{switchBack}</>;
  } else if (!url || (device&&!code)) {
    body=pollFailed?<>{network}{retry}{helpLink}{switchBack}</>:status(device?t("正在获取设备码…","Getting a device code…"):t("正在准备授权页…","Preparing authorization…"));
  } else if (device) {
    const pin=<div className="chatgpt-panel">
      <span>{t("设备码","Device code")}</span>
      <button className="chatgpt-code" aria-label={t("复制设备码","Copy code")} aria-describedby="login-device-code" onClick={()=>void visit("copy")}>
        <code id="login-device-code">{code}</code><Copy size={20}/>
      </button>
      {address&&<div className="chatgpt-address"><span>{t("授权网址","Authorization URL")}</span><bdi>{url}</bdi></div>}
    </div>;
    if (address||copyFailed) back=()=>{show("main");failed(false);};
    if (address) body=<>
      {warning(t("未能自动打开网页","Couldn’t open the page"),t("在浏览器打开下方网址，输入设备码并确认。","Open this URL in a browser, enter the device code and confirm."))}
      {pin}
      {primary(t("复制授权网址","Copy authorization URL"),()=>void visit("url"))}
      {link(t("重新打开网页","Reopen page"),()=>void visit("open"))}
    </>;
    else if (pollFailed) body=<>{network}{pin}{retry}{helpLink}</>;
    else if (copyFailed) body=<>
      {warning(t("设备码未能复制","Couldn’t copy device code"),t("点设备码重试，或在 ChatGPT 手动输入。","Tap the code to retry or enter it manually in ChatGPT."))}
      {pin}{primary(go,()=>void visit("open"),true)}{helpLink}
    </>;
    else body=<>
      {waiting&&status(t("等待 ChatGPT 确认","Waiting for ChatGPT"))}
      {pin}
      {!waiting&&<p>{t("在 ChatGPT 粘贴设备码并确认授权。","Paste the device code in ChatGPT and confirm authorization.")}</p>}
      {primary(waiting?t("重新复制并前往 ChatGPT","Copy again and open ChatGPT"):t("复制设备码并前往 ChatGPT","Copy code and open ChatGPT"),()=>void visit("both"),true)}
      {helpLink}
    </>;
  } else if (paste) {
    title=t("粘贴返回链接","Paste redirect URL");
    back=()=>{edit("");show("main");};
    const label=t("完整返回链接","Full redirect URL");
    body=<>
      {openFailed&&<span role="alert">{t("未能自动打开网页","Couldn’t open the page")}</span>}
      <p>{t("授权后，粘贴浏览器地址栏里的完整链接。即使返回页无法打开，也请复制完整地址。","After authorizing, paste the full URL from the address bar, even if the redirect page doesn’t load.")}</p>
      <form autoComplete="off" onSubmit={e=>{e.preventDefault();submit();}}>
        <div className="cloud-inline-form">
          <input type="password" className="cloud-callback-input" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={8192}
            aria-label={label} placeholder={label} value={callback} disabled={disabled} onChange={e=>{action.current?.abort();edit(e.target.value);}}/>
          {typeof navigator.clipboard?.readText==="function"&&<button type="button" className="secondary ghost" disabled={disabled} onClick={pasteRedirect}>{t("粘贴","Paste")}</button>}
        </div>
        {error&&<span className="cloud-error" role="alert">{error}</span>}
        <button className="primary" disabled={disabled||!callback.trim()}>{t("完成登录","Finish sign-in")}</button>
      </form>
      {link(t("重新打开授权页","Reopen authorization page"),()=>void visit("open"))}
      {pollFailed&&<>{network}{retry}</>}
    </>;
  } else {
    title=t("不用设备码登录","Sign in without a device code");
    body=<>
      <ol><li>{t("在浏览器登录 ChatGPT 并确认授权。","Sign in to ChatGPT in your browser and approve access.")}</li>
        <li>{t("复制地址栏的完整返回链接，回到这里粘贴。","Copy the full redirect URL from the address bar and paste it here.")}</li></ol>
      {primary(go,()=>void visit("open"),true)}{switchBack}
    </>;
  }
  return <Modal className="cloud-modal chatgpt-login" close={close} closeLabel={t("关闭","Close")}
    back={back?<button className="icon-button" aria-label={t("返回","Back")} onClick={back}><ChevronLeft size={20}/></button>:<span/>}
    title={<><ServiceMark provider="openai-codex"/>{title}</>}>
    <div className="cloud-login-card">{body}</div>
  </Modal>;
}
