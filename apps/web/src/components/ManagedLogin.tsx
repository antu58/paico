import { ArrowUpRight, Copy } from "lucide-react";
import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { api } from "../api";
import type { Terminal } from "@xterm/xterm";
import type { Lang } from "../preferences";
import { useCopyText } from "./useCopyText";
import "./device-tools.css";

export type Challenge = { url: string; code?: string };

// Read logical lines after xterm has decoded partial UTF-8, ANSI and soft wraps.
// Never turn arbitrary terminal output into a clickable URL.
export function loginChallenge(engine: string, buffer: Terminal["buffer"]["active"]): Challenge | undefined {
  const end = buffer.baseY + buffer.cursorY;
  let text = "";
  for (let i = Math.max(0,end-32); i<=end; i++) {
    const line = buffer.getLine(i);
    if (line) text += (line.isWrapped ? "" : "\n") + line.translateToString(true);
  }
  const device = engine === "codex" ? "https://auth.openai.com/codex/device" : "https://github.com/login/device";
  // Hard CRLFs can split either token; only reassemble the fixed
  // authorization URL and a complete, bounded device code.
  if (engine==="codex") {
    const words=text.trim().split(/\s+/);
    const tokens=words.flatMap((word,i)=>[word,word+(words[i+1]??"")]);
    const code=tokens.find(s=>/^[A-Z0-9]{4}-[A-Z0-9]{4,5}$/.test(s));
    return code && tokens.includes(device) ? {url:device,code} : undefined;
  }
  const lines = text.trim().split(/\r?\n/);
  for (const line of lines.reverse()) {
    const raw = line.match(/(?:^|\s)(https:\/\/[^\s<>"']+)/)?.[1];
    if (!raw || !URL.canParse(raw)) continue;
    if (raw === device) {
      const code = text.match(/(?:^|[\s:])([A-Z0-9]{4}-[A-Z0-9]{4,5})(?=\s|$)/m)?.[1];
      if (code) return {url:device,code};
    }
    const url = new URL(raw);
    if (url.username || url.password || url.port || url.protocol !== "https:") continue;
    const route = url.hostname + url.pathname;
    if (/^(?:(?:claude\.ai|console\.anthropic\.com|platform\.claude\.com)\/oauth\/authorize|accounts\.google\.com\/o\/oauth2\/(?:v2\/)?auth|auth\.openai\.com\/oauth\/authorize|github\.com\/login\/oauth\/authorize)$/.test(route)
      && url.searchParams.has("client_id") && url.searchParams.has("redirect_uri")) return {url:raw};
    if (/^(?:chat\.qwen\.ai|www\.kimi\.com|kimi\.com)\/(?:authorize|device)$/.test(route)) {
      const code = url.searchParams.get("user_code") || text.match(/\b[A-Z0-9]{4}-[A-Z0-9]{4,5}\b/)?.[0];
      if (code && /^[A-Z0-9-]{6,12}$/.test(code)) return {url:raw,code};
    }
  }
}

export function loginEnd(current:string|undefined, next:string) {
  return current ?? next;
}

export function loginResult(code:string,lang:Lang) {
  switch(code) {
    case "": return lang==="zh" ? "正在确认授权…" : "Confirming authorization…";
    case "login_forbidden": return lang==="zh" ? "提供商拒绝访问（HTTP 403）。" : "The provider denied access (HTTP 403).";
    case "login_timeout": return lang==="zh" ? "登录超时，请重试。" : "Sign-in timed out. Try again.";
    case "login_cancelled": return lang==="zh" ? "登录已取消。" : "Sign-in cancelled.";
    case "login_start_failed": return lang==="zh" ? "无法启动登录进程。" : "Could not start sign-in.";
    case "login_unavailable": return lang==="zh" ? "智能体暂不可用。" : "Agent unavailable.";
    case "login_disconnected": return lang==="zh" ? "登录连接已断开，请重试。" : "Sign-in disconnected. Try again.";
    default: return lang==="zh" ? "登录失败，请重试。" : "Sign-in failed. Try again.";
  }
}

export function ManagedLogin({engine,challenge,ended,online,lang,children}:{
  engine:string;
  challenge?:Challenge; ended?:string; online:boolean; lang:Lang; children:ReactNode;
}) {
  const sync=api.hosts;
  const live=useSyncExternalStore(sync?.observe ?? (()=>()=>{}),()=>!sync || !!sync.deviceDisplay) && online;
  const [confirming,setConfirming]=useState(false);
  useEffect(()=>{
    const resume=()=>{if(!document.hidden && challenge)setConfirming(true);};
    document.addEventListener("visibilitychange",resume);
    return ()=>document.removeEventListener("visibilitychange",resume);
  },[challenge]);
  const copy=useCopyText(lang,true);
  const [fallback,setFallback]=useState(false);
  const [manual,setManual]=useState(false);
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  useEffect(()=>{
    const id=setTimeout(()=>setFallback(true),4000);
    return ()=>clearTimeout(id);
  },[]);
  const code=challenge?.code;
  return <div className="device-tool-login">
    {ended!==undefined ? <p role="status">{loginResult(ended,lang)}</p> : <>
      {challenge && <div className="agent-login-challenge" hidden={!live}>
        {code ? <>
          <p>{t("复制一次性验证码，在授权页输入后返回。","Copy the code, enter it in your browser, then return here.")}</p>
          <div className="device-tool-code"><code>{code}</code>
            <button type="button" className="secondary ghost" onClick={()=>void copy(code)}><Copy size={14}/>{t("复制验证码","Copy code")}</button>
          </div>
        </> : <p>{t("在浏览器中完成登录后返回。","Sign in using your browser, then return here.")}</p>}
        <a className="primary device-auth-link" target="_blank" rel="noopener noreferrer" href={challenge.url}>
          {t("打开授权页","Open authorization page")}<ArrowUpRight size={15}/>
        </a>
      </div>}
      <p role="status" className="device-auth-status"><span className="device-auth-spinner"/>
        {!live?t("等待重新连接…","Waiting to reconnect…"):confirming?t("正在确认授权…","Confirming authorization…"):
          challenge?t("等待授权…","Waiting for authorization…"):t("正在获取授权码…","Getting an authorization code…")}</p>
      {live && fallback && engine!=="codex" && (!code || manual) && <button type="button" className="secondary" onClick={()=>setManual(!manual)}>
        {manual?t("收起交互登录","Hide interactive sign-in"):t("继续交互登录","Continue interactive sign-in")}
      </button>}
    </>}
    {children && <div hidden={!live || !manual || ended!==undefined}>{children}</div>}
  </div>;
}
