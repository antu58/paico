import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Ellipsis } from "lucide-react";
import { api } from "../api";
import { deviceEngineNames } from "../api/agentModels";
import { desktop } from "../desktop";
import type { AgentCapability, AgentKind, CLIAction, Node } from "../api/models";
import { TerminalSession } from "./NodeActions";
import { ServiceMark } from "./ServiceMark";
import { Modal, Toggle } from "./ui";
import { DialogActions, Popover } from "./overlays";
import { useToast } from "./Toast";

function revealInstall(element: HTMLDivElement | null) {
  element?.scrollIntoView?.({block:"center"});
}

// The probe can replace the whole row while its terminal is still open.
export function useAgentLogin(node:Node|undefined,user:string|undefined,lang:"zh"|"en",allowed:boolean) {
  const {show}=useToast();
  const [attempt,setAttempt]=useState<{scope:string;engine:AgentKind}>();
  const scope=node?.owned ? JSON.stringify([user,node.node_id,node.created_at]) : "";
  const engine=scope && attempt?.scope===scope ? attempt.engine : undefined;
  const name=engine && (engine==="custom"?engine:deviceEngineNames[engine] || engine);
  const completed=engine && node?.agent_probes?.some(p=>p.engine===engine && (p.status==="ready" || p.status==="update_available"));
  const open=node && engine && !completed && (!node.online || (allowed && node.supports_terminal));
  const close=()=>setAttempt(undefined);
  useLayoutEffect(()=>{
    if(completed)show(lang==="zh"?`${name} 登录成功`:`Signed in to ${name}`,{tone:"success"});
    if(attempt && !open)close();
  },[attempt,open,completed]);
  return {signIn:(engine:AgentKind)=>setAttempt({scope,engine}),
    dialog:open && name && <AgentLoginDialog node={node} lang={lang} engine={engine} name={name} close={close}/>};
}

function AgentLoginDialog({engine, name, node, lang, close}: {
  engine:AgentKind; name:string; node:Node; lang:"zh"|"en"; close:()=>void;
}) {
  return <Modal explicitClose className="device-tool-modal" close={close} closeLabel={lang==="zh"?"关闭":"Close"}
    title={<><ServiceMark engine={engine}/>{lang==="zh" ? `登录 ${name}` : `Sign in to ${name}`}</>}>
    <TerminalSession node={node} lang={lang} login={engine} close={close}/>
  </Modal>;
}

export function ManagedCLI({row, name, node, lang, disabled, toggle, menu, children, install, installPhase, leading, signIn, toolbox, inlineToggle}: {
  row: AgentCapability; name: string; node: Node; lang: "zh"|"en"; disabled: boolean;
  install?: (row:AgentCapability)=>void; installPhase?: "requesting"|"installing";
  inlineToggle?:boolean; toolbox?:boolean; leading?: ReactNode; signIn?:(engine:AgentKind)=>void;
  toggle?: (value: boolean) => Promise<boolean>; menu?: (close:()=>void)=>ReactNode; children?: ReactNode;
}) {
  const t = (zh:string,en:string) => lang === "zh" ? zh : en;
  const { show } = useToast();
  const anchor = useRef<HTMLButtonElement>(null);
  const [open,setOpen] = useState(false), [confirm,setConfirm] = useState(false), [busy,setBusy] = useState(false);
  const {status,progress,engine,version,latest_version} = row;
  const enabled = !!node.agents.find(a=>a.kind===engine)?.enabled;
  const active = progress && !progress.error;
  const ready = status === "ready" || status === "update_available";
  useLayoutEffect(()=>{
    if(disabled)setOpen(false);
  },[disabled]);
  const update = status === "update_required" || status === "update_available";
  const blocked = busy || disabled || !node.online;
  const canUpdate=!blocked&&!!latest_version&&latest_version!==version&&node.node_update?.compatibility!=="update_required"&&(!node.update_status||["current","failed"].includes(node.update_status));
  const error = install ? row.reason : progress?.error || row.reason;
  const reinstall=!ready&&!update&&status!=="needs_login"&&error!=="checking"&&error!=="unsupported";
  const reason = error === "checking" ? t("检查中…","Checking…") : error === "unsupported" ? t("不支持此系统","Unsupported platform") :
    error === "network" ? t("下载失败，请检查网络","Download failed. Check your connection.") :
    error === "integrity" ? t("文件校验失败","File verification failed") :
    error === "package" ? t("安装包解压或安装失败","Package extraction or installation failed") :
    error === "self_test_missing" ? t("找不到工具文件","Tool files not found") :
    error === "self_test_denied" ? t("没有权限运行工具","Permission to run the tool denied") :
    error === "self_test_launch" ? t("无法启动工具","Couldn’t start the tool") :
    error === "self_test_timeout" ? t("工具版本检查超时","Version check timed out") :
    error === "self_test_exit" ? t("检查版本时工具异常退出","Tool exited during version check") :
    error === "self_test_output" ? t("无法识别工具版本","Unrecognized tool version") :
    error === "self_test_mismatch" ? t("工具版本与安装包不符","Tool version doesn’t match the package") :
    error === "busy" ? t("正在使用","In use") : error === "auth_check" ? t("登录检查失败","Sign-in check failed") :
    error === "storage" ? t("请检查磁盘空间和权限","Check disk space and permissions") : error ? t("工具自检失败","Self-test failed") : "";
  const unknown = desktop?.isDesktop && node.device_type==="desktop" && (error==="checking" || !row.found && status!=="not_installed");
  const starting = installPhase==="requesting";
  const download = installPhase==="installing" && active && progress.total && progress.bytes!=null && progress.bytes<progress.total;
  const label = starting ? t("正在请求启用…","Requesting activation…") :
    installPhase==="installing" && !download ? t("正在启用…","Enabling…") :
    active ? [progress.action === "logout" ? t("正在退出","Signing out") : progress.action === "uninstall" ? t("卸载中","Uninstalling") : progress.action === "update" ? t("更新中","Updating") : t("正在启用","Enabling"),
    progress.total ? `${Math.floor(100*(progress.bytes||0)/progress.total)}%` : progress.bytes ? `${(progress.bytes/1048576).toFixed(1)} MB` : ""].join(" ") :
    unknown ? "" : reason || (status==="update_required" ? t("需更新","Update required") : ready ? "" : status === "needs_login" ? t("需登录","Sign-in required") : t("未启用","Not enabled"));
  async function act(action: CLIAction | boolean) {
    if(blocked)return;
    setBusy(true);
    try {
      if(typeof action === "boolean") await toggle?.(action);
      else await api.manageNodeCLI(node.node_id,engine,action);
    } catch(e) {
      const message = String(e);
      show(message.includes("CLI_DEFAULT") ? t("请先更改默认智能体","Change the default agent first") : message.includes("ACTIVE_WORKERS_EXIST") ? t("请等待任务结束","Wait for active tasks to finish") : t("操作失败，请重试","Action failed. Try again."),{tone:"error"});
    } finally { setBusy(false); }
  }
  return <div className="agent-compact-row managed-cli" ref={starting ? revealInstall : undefined}>
    <div className="agent-card-header">
      {leading ?? <ServiceMark engine={engine}/>}
      <div className="agent-card-info"><strong>{name}</strong>
        {row.managed && row.supports_chat===false && ready && <div className="muted small">{t("仅执行任务","Tasks only")}</div>}
        {label&&<div className="muted small" role="status">{label}</div>}
      </div>
      {starting ? null : active ? progress.action !== "logout" && progress.action !== "uninstall" && <button className="secondary ghost" disabled={blocked} onClick={()=>act("cancel")}>{t("取消","Cancel")}</button> : <>
        {ready ? inlineToggle && <Toggle label={name} disabled={blocked} checked={enabled} onChange={act}/> :
          status === "needs_login" ? <button className="secondary" disabled={blocked || !signIn || !node.supports_terminal} title={!node.supports_terminal?t("请在电脑端开启终端","Enable terminal on this computer"):undefined} onClick={()=>signIn?.(engine)}>{t("登录","Sign in")}</button> :
          !unknown && !row.found && !update && error !== "checking" && error !== "unsupported" && <button className="secondary" disabled={blocked} title={t(`启用 ${name}`,`Enable ${name}`)} onClick={()=>install ? install(row) : act("install")}>{t("启用","Enable")}</button>}
        {row.found && toolbox && (reinstall || update && !ready) && <button className="secondary" disabled={blocked || (update && !canUpdate)}
          onClick={()=>act(update?"update":"install")}>{update?t("更新","Update"):t("重装","Reinstall")}</button>}
        {row.found && !toolbox && <button ref={anchor} disabled={disabled} className="icon-button agent-more" aria-label={`${name} · ${t("更多","More")}`} aria-expanded={open} onClick={()=>setOpen(!open)}><Ellipsis size={18}/>{update&&canUpdate&&<span className="update-dot" title={t("有更新","Update available")}/>}</button>}
      </>}
    </div>
    {ready && children}
    {open && row.found && !active && <Popover className="agent-menu" anchor={anchor} label={name} close={()=>setOpen(false)} placement="below">
      <div className="agent-menu-version">{[name,version].filter(Boolean).join(" · ")}</div>
      {ready && !inlineToggle && <button disabled={blocked} onClick={()=>{setOpen(false);void act(!enabled);}}>
        {enabled ? t("禁用","Disable") : t("启用","Enable")}
      </button>}
      {update&&<button disabled={!canUpdate} onClick={()=>{setOpen(false);void act("update");}}>
        {t("更新 ","Update ")}{name}
        <small>{!node.online?t("电脑上线后可更新","Reconnect to update"):node.node_update?.compatibility==="update_required"?t("请先更新客户端","Update the client first"):
          latest_version&&latest_version!==version?t("可更新至 ","Available version ")+latest_version:t("暂无可用版本","No release available")}</small>
      </button>}
      {reinstall&&<button disabled={blocked} onClick={()=>{setOpen(false);void act("install");}}>{t("重装","Reinstall")}</button>}
      {menu?.(()=>setOpen(false))}
      <div className="node-menu-divider"/>
      {ready && <button disabled={blocked} onClick={()=>{setOpen(false);void act("logout");}}>{t("退出登录","Sign out")}</button>}
      <button className="danger" disabled={blocked} onClick={()=>{setOpen(false);setConfirm(true);}}>{t("卸载","Uninstall")}</button>
    </Popover>}
    {confirm && <Modal title={t(`卸载 ${name}？`,`Uninstall ${name}?`)} close={()=>setConfirm(false)}>
      <p>{t("只移除托管程序，保留登录信息。","Only the managed program will be removed. Your sign-in data will be kept.")}</p>
      <DialogActions><button className="secondary ghost" onClick={()=>setConfirm(false)}>{t("取消","Cancel")}</button><button className="danger" disabled={blocked} onClick={()=>{setConfirm(false);void act("uninstall");}}>{t("卸载","Uninstall")}</button></DialogActions>
    </Modal>}
  </div>;
}
