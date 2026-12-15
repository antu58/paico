import {useEffect, useLayoutEffect, useRef, useState} from "react";
import {ArrowUpRight, Check, Copy, Github, Plug} from "lucide-react";
import {deviceChallenge, githubAuthorizationPage, type DeviceTool, type DeviceToolsApi, type ToolLogin} from "../api/deviceTools";
import type {Node} from "../api/models";
import {loginPoll} from "./loginPoll";
import {desktop} from "../desktop";
import type {Lang} from "../preferences";
import {DialogActions, Modal} from "./overlays";
import {Section} from "./ui";
import "./device-tools.css";

type Props = {client: DeviceToolsApi & {mode:"preview" | "remote"}; node:Node; lang:Lang; offline?:boolean};
export function DeviceToolsSection({client,node,lang,offline}:Props) {
  const t = (zh:string,en:string) => lang==="zh" ? zh : en;
  const [result,setResult] = useState<{base:Node["tools"]; tools:DeviceTool[]}>();
  const tools = result && result.base===node.tools ? result.tools : node.tools;
  const id = node.node_id;
  const available = node.online && !offline;
  const [dialog,setDialog] = useState<DeviceTool>();
  const [code,setCode] = useState("");
  const [copied,setCopied] = useState(false);
  const [error,setError] = useState("");
  const [busy,setBusy] = useState(false);
  const [copyFailed,setCopyFailed] = useState(false);
  const active = useRef<{control:AbortController; session?:string} | undefined>(undefined);
  const current = useRef(node.tools);
  current.current = node.tools;
  const cancel = (session:string) => { void client.cancelDeviceToolLogin(id,session).catch(()=>{}); };
  function invalidate() {
    const attempt = active.current;
    active.current = undefined;
    attempt?.control.abort();
    if (attempt?.session) cancel(attempt.session);
  }
  function close() {
    invalidate(); setDialog(undefined); setCode(""); setCopied(false); setError(""); setCopyFailed(false); setBusy(false);
  }
  useLayoutEffect(()=>{
    if (!available) close();
    window.addEventListener("pagehide",close);
    const unlisten = desktop?.onWindowHidden?.(close);
    return () => { window.removeEventListener("pagehide",close); unlisten?.(); invalidate(); };
  },[available,client,id]);

  // A new cloud registration can be visible before the first tool snapshot.
  // Fetch once for that gap only; later changes come through node.updated.
  useEffect(()=>{
    if (!available || node.tools?.length !== 0) return;
    const control = new AbortController();
    void client.listDeviceTools(id,control.signal).then(value=>{
      if (!control.signal.aborted && value.node_id===id) setResult({base:current.current,tools:value.tools});
    }).catch(()=>{});
    return ()=>control.abort();
  },[id,client,available,node.tools?.length]);

  useEffect(()=>{
    const attempt = active.current;
    if (attempt?.session && dialog && tools?.some(tool=>tool.id===dialog.id && tool.logged_in)) {
      attempt.session = undefined;
      close();
    }
  },[tools,dialog]);

  function open(tool:DeviceTool) {
    close();
    setDialog(tool);
    if (tool.logged_in) return;
    const control = new AbortController();
    const attempt = active.current = {control,session:undefined as string|undefined};
    const {signal} = control;
    let timeout:ReturnType<typeof setTimeout>;
    signal.addEventListener("abort",()=>clearTimeout(timeout),{once:true});
    const schedule = loginPoll(signal, async read => {
      if (!attempt.session) return;
      try {
        const result = await client.getDeviceToolLogin(id,attempt.session,read);
        if (!read.aborted) accept(result);
      } catch { if (!read.aborted) fail(); }
    });
    const fail = (expired=false) => {
      if(signal.aborted) return;
      invalidate(); setCode("");
      setError(expired?t("设备码已过期，请重新登录。","The code expired. Sign in again."):t("登录未完成，请重试。","Could not sign in. Try again."));
    };
    // Only the short-lived challenge is queried; workspace refresh stays on SSE.
    const accept = (value:ToolLogin) => {
      if (signal.aborted) return;
      if (value.node_id!==id || value.tool!==tool.id || !value.session_id || attempt.session && attempt.session!==value.session_id) return fail();
      attempt.session = value.status==="pending" ? value.session_id : undefined;
      if ((value.status==="completed" || value.status==="succeeded") && value.tools) {
        setResult({base:current.current,tools:value.tools}); close(); return;
      }
      if (value.status!=="pending") return fail(value.status==="expired");
      const remaining = Date.parse(value.expires_at)-Date.now();
      if (!(remaining>0)) return fail(true);
      const challenge = deviceChallenge(value);
      if ((value.user_code || value.auth_url) && !challenge) return fail();
      setCode(challenge||"");
      clearTimeout(timeout);
      timeout = setTimeout(()=>fail(true),Math.min(remaining,300000));
      schedule(challenge?1800:600);
    };
    void client.startDeviceToolLogin(id,tool.id).then(value=>{
      // A delayed start must not orphan a session after navigation.
      if (signal.aborted && value.status==="pending") cancel(value.session_id);
      else accept(value);
    },()=>fail());
  }
  async function logout(tool:DeviceTool) {
    setBusy(true); setError("");
    try {
      const value=await client.logoutDeviceTool(id,tool.id);
      setResult({base:current.current,tools:value.tools}); close();
    } catch { setError(t("断开失败，请重试。","Could not disconnect. Try again.")); setBusy(false); }
  }
  async function copy() {
    const attempt = active.current;
    try { await navigator.clipboard.writeText(code); if (attempt===active.current) {setCopied(true);setCopyFailed(false);} }
    catch { if (attempt===active.current) setCopyFailed(true); }
  }
  return <Section title={t("第三方工具","Third-Party Tools")}>
    {!tools?.length && <p className="section-empty">{t("暂时无法获取工具状态","Tool status unavailable")}</p>}
    {tools?.map(tool=><div className="device-tool" key={tool.id}>
      {tool.id==="github" ? <Github size={17} aria-hidden/> : <Plug size={17} aria-hidden/>}
      <div className="device-tool-name"><strong>{tool.name}</strong>
        {tool.logged_in ? <span className="device-tool-account" title={`@${tool.account_label}`}><i aria-hidden/>@{tool.account_label}</span> :
          <span>{tool.installed ? t("未登录","Signed out") : tool.id==="github" ? t("未安装 · 请安装 GitHub CLI (gh)","Not installed · Install GitHub CLI (gh)") : t("未安装","Not installed")}</span>}
      </div>
      {tool.installed && available && (tool.logged_in || tool.supports_remote_login) &&
        <button type="button" className={tool.logged_in ? "secondary ghost" : "secondary"} onClick={()=>open(tool)}>{tool.logged_in?t("断开","Disconnect"):t("登录","Sign in")}</button>}
    </div>)}
    {dialog && <Modal className="device-tool-modal" dismissible={!busy} close={close} closeLabel={t("关闭","Close")}
      title={dialog.logged_in?t(`断开 ${dialog.name}？`,`Disconnect ${dialog.name}?`):t(`登录 ${dialog.name}`,`Sign in to ${dialog.name}`)}>
      {dialog.logged_in ? <>
        <p>{t(`此设备将退出 @${dialog.account_label}。`,`This device will sign out of @${dialog.account_label}.`)}</p>
        <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
          <button type="button" className="primary danger" disabled={busy} onClick={()=>void logout(dialog)}>{t("断开","Disconnect")}</button></DialogActions>
      </> : !error && <div className="cloud-login-card">
        {code && <>
          <p className="cloud-help">{t("复制设备码，在 GitHub 授权页输入后返回。","Copy the code, enter it on GitHub, then return here.")}</p>
          <div className="cloud-device-code"><code>{code}</code>
            <button type="button" className="secondary ghost" onClick={()=>void copy()}>{copied?<Check size={14}/>:<Copy size={14}/>}{copied?t("已复制","Copied"):t("复制设备码","Copy code")}</button>
          </div>
          {copyFailed && <p role="alert" className="cloud-help">{t("请选中设备码手动复制。","Select the code to copy it manually.")}</p>}
          <a className="primary cloud-auth-link" target="_blank" rel="noopener noreferrer" href={githubAuthorizationPage} onClick={e=>{if(client.mode==="preview")e.preventDefault();}}>{t("打开授权页","Open authorization page")}<ArrowUpRight size={15}/></a>
        </>}
        <p role="status" className="cloud-status"><span className="cloud-spinner"/>{code?t("等待授权…","Waiting for authorization…"):t("正在获取设备码…","Getting a code…")}</p>
      </div>}
      {error && <p role="alert" className="cloud-error">{error}</p>}
      {error && !dialog.logged_in && <DialogActions><button type="button" className="secondary" onClick={()=>open(dialog)}>{t("重试","Try again")}</button></DialogActions>}
    </Modal>}
  </Section>;
}
