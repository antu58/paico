import { useCopyText } from "./useCopyText";
import {useEffect, useLayoutEffect, useRef, useState} from "react";
import {ArrowUpRight, Copy, Ellipsis, Plug, Plus} from "lucide-react";
import {ServiceMark} from "./ServiceMark";
import {deviceChallenge, githubAuthorizationPage, type DeviceTool, type DeviceToolsApi, type ToolLogin} from "../api/deviceTools";
import type {Node} from "../api/models";
import {RemoteRequestError} from "../api/remote";
import {useToast} from "./Toast";
import {loginPoll} from "./loginPoll";
import type {Lang} from "../preferences";
import {DialogActions, Modal, Popover} from "./overlays";
import {DeviceSectionHelp} from "./AgentHelp";
import {Section} from "./ui";
import "./device-tools.css";

const signedIn = (tool:DeviceTool) => tool.installed===true && tool.logged_in===true && tool.status==="logged_in";
type Props = {client: DeviceToolsApi & {mode:"preview" | "remote"}; node:Pick<Node,"node_id"|"online"|"tools">; lang:Lang; offline?:boolean; pending?:boolean; resume?:boolean; paused?:boolean};
export function DeviceToolsSection({client,node,lang,offline,pending,resume,paused}:Props) {
  const t = (zh:string,en:string) => lang==="zh" ? zh : en;
  function failure(error:unknown, fallback:string) {
    if (error instanceof RemoteRequestError && (error.status===401 || error.status===403)) return t("无法操作此设备，请检查当前账号。","You can’t manage this device. Check which account is signed in.");
    switch (error instanceof RemoteRequestError ? error.code : error) {
      case "DEVICE_TOOL_NETWORK": return t("无法连接 GitHub，请检查设备网络后重试。","Can’t reach GitHub. Check the device’s network and try again.");
      case "DEVICE_TOOL_RATE_LIMIT": return t("GitHub 请求过于频繁，请稍后重试。","Too many GitHub requests. Try again later.");
      case "DEVICE_TOOL_AUTH": return t("GitHub 授权失败，请确认账号并重新授权。","GitHub authorization failed. Check your account and authorize again.");
      case "DEVICE_TOOL_NO_CODE": return t("GitHub 未发放设备码，可能已限流，请稍后重试。", "GitHub didn’t issue a code. You may have reached a request limit. Try again later.");
      case "DEVICE_TOOL_LOGIN_FAILED": return t("GitHub 登录失败，请检查设备上的 GitHub CLI 后重试。","GitHub sign-in failed. Check GitHub CLI on the device and try again.");
      case "operation_not_found":
      case "route_not_found": return t("服务端接口版本不匹配，请联系管理员更新网关。","Server API mismatch. Ask your administrator to update the gateway.");
      case "DEVICE_TOOL_BUSY": return t("工具正在处理另一项操作，请稍后重试。","The tool is busy. Try again in a moment.");
      case "DEVICE_TOOL_OFFLINE": return t("设备已离线，请在重新上线后重试。","The device is offline. Try again when it’s online.");
      case "DEVICE_TOOL_LOGIN_NOT_FOUND": return t("此次登录已结束，请重新登录。","This sign-in session has ended. Start again.");
      case "DEVICE_TOOL_NOT_FOUND": return t("未找到设备或工具。","The device or tool is no longer available.");
      case "DEVICE_TOOL_TIMEOUT": return t("设备响应超时，请重试。","The device took too long to respond. Try again.");
      case "DEVICE_TOOL_UNAVAILABLE": return t("此设备暂时无法操作该工具。","This tool isn’t available on the device right now.");
      default: return fallback;
    }
  }
  const [result,setResult] = useState<{base:Node["tools"]; tools:DeviceTool[]}>();
  const tools = result && result.base===node.tools ? result.tools : node.tools;
  const added = tools?.filter(tool=>tool.installed || tool.status==="installing" || tool.status==="install_failed") ?? [];
  const candidates = tools?.filter(tool=>tool.manageable && tool.status==="not_installed") ?? [];
  const addLabel=t("添加第三方工具","Add third-party tool");
  const [picker,setPicker]=useState(false);
  const [remove,setRemove]=useState<DeviceTool>();
  const [menu,setMenu]=useState<DeviceTool>();
  const anchor=useRef<HTMLButtonElement>(null);
  const id = node.node_id;
  const available = node.online && !offline;
  const canQuery = available && !paused && (!resume || !pending);
  const online = useRef(canQuery);
  const {show} = useToast();
  const [progress,setProgress] = useState<"fetching"|"confirming"|"reconnecting">("fetching");
  const recovery = useRef<AbortController | undefined>(undefined);
  const started = useRef(false);
  const [dialog,setDialog] = useState<DeviceTool>();
  const [code,setCode] = useState("");
  const copy = useCopyText(lang, true);
  const [error,setError] = useState("");
  const [busy,setBusy] = useState(false);
  const active = useRef<{control:AbortController; session?:string; resume?:()=>void} | undefined>(undefined);
  const current = useRef(node.tools);
  current.current = node.tools;
  const cancel = (session:string) => { void client.cancelDeviceToolLogin(id,session).catch(()=>{}); };
  function invalidate() {
    recovery.current?.abort();
    const attempt = active.current;
    active.current = undefined;
    attempt?.control.abort();
    if (attempt?.session) cancel(attempt.session);
  }
  function close() {
    invalidate(); setPicker(false); setRemove(undefined); setMenu(undefined); setDialog(undefined); setCode(""); setError(""); setBusy(false);
  }
  function succeed(name:string) {
    if (!active.current) return;
    active.current.session=undefined;
    close();
    show(t(`${name} 登录成功`,`Signed in to ${name}`),{tone:"success"});
  }
  useLayoutEffect(()=>{
    close(); started.current=false;
    window.addEventListener("pagehide",close);
    return () => {
      window.removeEventListener("pagehide",close);
      if(resume && active.current) active.current.session=undefined;
      invalidate();
    };
  },[client,id,resume]);

  // A new device can be visible before the first tool snapshot.
  // Fetch once for that gap only; later changes come through node.updated.
  useEffect(()=>{
    if (!canQuery || node.tools?.length !== 0) return;
    const control = new AbortController();
    const base=current.current;
    void client.listDeviceTools(id,control.signal).then(value=>{
      if (!control.signal.aborted && value.node_id===id && current.current===base) setResult({base,tools:value.tools});
    }).catch(()=>{});
    return ()=>control.abort();
  },[id,client,canQuery,node.tools?.length]);

  useLayoutEffect(()=>{
    const changed = online.current!==canQuery;
    online.current = canQuery;
    if (!available && active.current) { setCode(""); setProgress("reconnecting"); }
    else if (canQuery && active.current) setProgress(p=>p==="reconnecting"?"confirming":p);
    if (active.current && dialog && tools?.some(tool=>tool.id===dialog.id && signedIn(tool))) succeed(dialog.name);
    else if (changed) {
      if (active.current) active.current.resume?.();
      else if (!available && (!dialog || dialog.logged_in)) close();
    }
  },[tools,dialog,canQuery]);

  const recover = resume && canQuery && tools?.find(t=>t.id==="github" && t.installed && t.status==="logged_out" && !t.logged_in);
  useLayoutEffect(()=>{
    if(!recover || active.current || started.current) return;
    const controller=recovery.current=new AbortController();
    void client.getDeviceToolLogin(id,"current",controller.signal).then(value=>{
      const latest=current.current===node.tools ? recover : current.current?.find(t=>t.id===recover.id);
      if(!controller.signal.aborted && !active.current && latest?.status==="logged_out" && !latest.logged_in &&
          value && ["pending","completed","succeeded"].includes(value.status) && value.node_id===id && value.tool===recover.id)
        open(latest,value);
    }).catch(()=>{});
    return ()=>controller.abort();
  },[client,id,!!recover]);

  function open(tool:DeviceTool, restored?:ToolLogin) {
    if(paused)return;
    close();
    setDialog(tool);
    if (tool.logged_in) return;
    const control = new AbortController();
    started.current=true;
    setProgress(restored?"confirming":"fetching");
    const attempt:NonNullable<typeof active.current> = active.current = {control};
    const {signal} = control;
    let deadline=Date.now()+300000;
    let timeout=setTimeout(()=>fail(true),300000);
    signal.addEventListener("abort",()=>clearTimeout(timeout),{once:true});
    const {schedule,resume} = loginPoll(signal, async read => {
      if (!attempt.session || !online.current) return;
      try {
        const result = await client.getDeviceToolLogin(id,attempt.session,read);
        if (!read.aborted || result.status==="completed" || result.status==="succeeded") accept(result);
      } catch (error) {
        if (read.aborted) return;
        if (error instanceof TypeError || error instanceof RemoteRequestError &&
            (error.code==="DEVICE_TOOL_OFFLINE" || [502,503,504].includes(error.status))) {
          setCode(""); setProgress("reconnecting"); schedule(2000);
        } else fail(false,error);
      }
    },()=>{
      return online.current && !!attempt.session;
    });
    attempt.resume=resume;
    const fail = (expired=false,error?:unknown) => {
      if(signal.aborted) return;
      invalidate(); setCode("");
      setError(expired?t("设备码已过期，请重新登录。","The code expired. Sign in again."):failure(error,t("登录未完成，请重试。","Could not sign in. Try again.")));
    };
    // Only the short-lived challenge is queried; workspace refresh stays on SSE.
    const accept = (value:ToolLogin) => {
      if (signal.aborted) return;
      if (value.node_id!==id || value.tool!==tool.id || !value.session_id || attempt.session && attempt.session!==value.session_id) return fail();
      if (value.status==="completed" || value.status==="succeeded") {
        if (!Array.isArray(value.tools) || !value.tools.some(t=>t.id===tool.id && signedIn(t))) return fail();
        setResult({base:current.current,tools:value.tools}); succeed(tool.name); return;
      }
      if (value.status!=="pending") return fail(value.status==="expired",value.status==="failed"?value.error_code:undefined);
      attempt.session = value.session_id;
      deadline = Math.min(deadline,Date.parse(value.expires_at));
      const remaining = deadline-Date.now();
      if (!(remaining>0)) return fail(true);
      const challenge = deviceChallenge(value);
      if ((value.user_code || value.auth_url) && !challenge) return fail();
      if (online.current && !document.hidden) {
        setCode(challenge||"");
        setProgress(p=>p==="reconnecting"?"confirming":p);
      }
      clearTimeout(timeout);
      timeout = setTimeout(()=>fail(true),remaining);
      if (online.current) schedule(challenge?1800:600);
    };
    if(restored) return accept(restored);
    void client.startDeviceToolLogin(id,tool.id).then(value=>{
      // A delayed start must not orphan a session after navigation.
      if (signal.aborted && value.status==="pending") cancel(value.session_id);
      else accept(value);
    },error=>fail(false,error));
  }
  async function logout(tool:DeviceTool) {
    if(paused)return;
    const base=current.current;
    setBusy(true); setError("");
    try {
      const value=await client.logoutDeviceTool(id,tool.id);
      if(value.node_id!==id) throw Error("Invalid device");
      if(current.current===base) setResult({base,tools:value.tools});
      close();
    } catch (error) { setError(failure(error,t("断开失败，请重试。","Could not disconnect. Try again."))); setBusy(false); }
  }
  async function manage(tool:DeviceTool,action:"install"|"uninstall") {
    if(paused)return;
    const base=current.current;
    setBusy(true); setError("");
    try {
      const value=await client.manageDeviceTool(id,tool.id,action);
      if(value.node_id!==id) throw Error("Invalid device");
      if(current.current===base) setResult({base,tools:value.tools});
      close();
    } catch (error) { setError(failure(error,t("操作失败，请重试。","Could not complete the action. Try again."))); setBusy(false); }
  }
  return <Section title={t("第三方工具","Third-Party Tools")} action={<>
    <DeviceSectionHelp lang={lang} label={t("第三方工具使用说明", "About third-party tools")}
      title={t("第三方工具有什么用？", "What do third-party tools do?")}>
      <p>{t("连接后，派派可以在这台电脑上按你授权的范围使用 GitHub 等第三方服务。",
        "Once connected, Pai can use services like GitHub on this computer within the permissions you grant.")}</p>
    </DeviceSectionHelp>
    {tools?.some(tool=>tool.manageable) && <button type="button" className="icon-button node-add-tool" title={addLabel}
      aria-label={addLabel} onClick={()=>setPicker(true)} disabled={pending||busy||!available}><Plus size={15}/></button>}
  </>}>
    {added.map(tool=><div className="device-tool" key={tool.id} aria-busy={paused || busy}>
      {tool.id==="github" ? <ServiceMark provider={tool.id}/> : <Plug size={17} aria-hidden/>}
      <div className="device-tool-name"><strong>{tool.name}</strong>
        {tool.logged_in ? <span className="device-tool-account" title={`@${tool.account_label}`}><i aria-hidden/>@{tool.account_label}</span> :
          <span>{tool.installed ? t("未登录","Signed out") : tool.status==="installing" ? t("安装中…","Installing…") : t("安装失败","Installation failed")}</span>}
      </div>
      {tool.installed && available && (tool.logged_in || tool.supports_remote_login) &&
        <button type="button" className={tool.logged_in ? "secondary ghost" : "secondary"} disabled={pending} onClick={()=>open(tool)}>{tool.logged_in?t("断开","Disconnect"):t("登录","Sign in")}</button>}
      {tool.status==="install_failed" && available && <button className="secondary" disabled={busy||pending} onClick={()=>void manage(tool,"install")}>{t("重试","Retry")}</button>}
      {tool.manageable && available && tool.status!=="installing" && <button type="button" ref={anchor} className="icon-button tool-more" disabled={pending||busy}
        aria-label={tool.name+" · "+t("更多","More")} aria-expanded={menu===tool} onClick={()=>setMenu(menu?undefined:tool)}><Ellipsis size={18}/></button>}
    </div>)}
    {menu && <Popover className="agent-menu" anchor={anchor} label={menu.name} placement="below" close={()=>setMenu(undefined)}>
      <button className="danger" onClick={()=>{setRemove(menu);setMenu(undefined);}}>{t("移除","Remove")}</button>
    </Popover>}
    {picker && <Modal title={addLabel} close={close} dismissible={!busy} closeLabel={t("关闭","Close")} className="manage-agents-modal">
      {!candidates.length && <p role="status">{t("暂无可添加的工具","No tools to add")}</p>}
      {candidates.map(tool=><div className="device-tool" key={tool.id}>
        <ServiceMark provider={tool.id}/><div className="device-tool-name"><strong>{tool.name}</strong></div>
        <button type="button" className="secondary" disabled={busy||pending} onClick={()=>void manage(tool,"install")}>{busy?t("添加中…","Adding…"):t("添加","Add")}</button>
      </div>)}
      {error && <p role="alert">{error}</p>}
    </Modal>}
    {remove && <Modal title={t(`移除 ${remove.name}？`,`Remove ${remove.name}?`)} close={close} dismissible={!busy} closeLabel={t("关闭","Close")}>
      <p>{t("将断开此设备上的连接并移除工具。","This disconnects and removes the tool on this device.")}</p>
      {error && <p role="alert">{error}</p>}
      <DialogActions><button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
        <button className="primary danger" disabled={busy||pending} onClick={()=>void manage(remove,"uninstall")}>{t("移除","Remove")}</button></DialogActions>
    </Modal>}
    {!picker && !remove && !dialog && error && <p role="alert">{error}</p>}
    {dialog && <Modal explicitClose={!dialog.logged_in} className="device-tool-modal" dismissible={!busy} close={close} closeLabel={t("关闭","Close")}
      title={<><ServiceMark provider={dialog.id}/>{dialog.logged_in?t(`断开 ${dialog.name}？`,`Disconnect ${dialog.name}?`):t(`登录 ${dialog.name}`,`Sign in to ${dialog.name}`)}</>}>
      {dialog.logged_in ? <>
        <p>{t(`此设备将退出 @${dialog.account_label}。`,`This device will sign out of @${dialog.account_label}.`)}</p>
        <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
          <button type="button" className="primary danger" disabled={busy||pending} onClick={()=>void logout(dialog)}>{t("断开","Disconnect")}</button></DialogActions>
      </> : !error && <div className="device-tool-login">
        {code && <>
          <p>{t("复制设备码，在 GitHub 授权页输入后返回。","Copy the code, enter it on GitHub, then return here.")}</p>
          <div className="device-tool-code"><code>{code}</code>
            <button type="button" className="secondary ghost" onClick={()=>void copy(code)}><Copy size={14}/> {t("复制设备码","Copy code")}</button>
          </div>
          <a className="primary device-auth-link" target="_blank" rel="noopener noreferrer" href={githubAuthorizationPage} onClick={e=>{if(client.mode==="preview")e.preventDefault();}}>{t("打开授权页","Open authorization page")}<ArrowUpRight size={15}/></a>
        </>}
        <p role="status" className="device-auth-status"><span className="device-auth-spinner"/>{progress==="reconnecting"?t("等待重新连接…","Waiting to reconnect…"):
          code?t("等待授权…","Waiting for authorization…"):progress==="confirming"?t("正在确认授权…","Confirming authorization…"):t("正在获取授权码…","Getting an authorization code…")}</p>
      </div>}
      {error && <p role="alert" className="device-auth-error">{error}</p>}
      {!dialog.logged_in && <DialogActions><button type="button" className="secondary ghost" onClick={close}>{t("取消登录","Cancel sign-in")}</button>
        {error && <button type="button" className="secondary" disabled={!canQuery || pending} onClick={()=>open(dialog)}>{t("重试","Try again")}</button>}</DialogActions>}
    </Modal>}
  </Section>;
}
