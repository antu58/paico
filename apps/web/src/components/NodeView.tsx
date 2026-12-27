import { ServiceMark, agentModelMark } from "./ServiceMark";
import { HostModels } from "./ModelPicker";
import { canRegisterModels } from "../api/hostCommands";
import { AgentHelp } from "./AgentHelp";
import { SkillCacheSetting } from "./SkillCacheSetting";
import { FolderPermissionsSetting } from "./FolderPermissionsSetting";
import { addedCLI, useDesktopInstalls } from "./useDesktopInstalls";
import { ManagedCLI, useAgentLogin } from "./ManagedCLI";
import { useToast } from "./Toast";
import { aliasValidationError, nodeDisplayName } from "../api/nodeNames";
import { DialogActions, Popover } from "./overlays";
import { useEffect, useRef, useState } from "react";
import { Plus, Ellipsis } from "lucide-react";
import {
  type Agent,
  type Node,
  type Workspace,
  type AgentKind,
  type AgentCapability,
  type AgentQuota,
} from "../api/models";
import { desktop, type RunnerState } from "../desktop";
import { deviceEngineNames, effectiveConfig, probeCatalog, thinkingLabel, supportedAgents } from "../api/agentModels";
import { api } from "../api";
import { authGeneration } from "../api/auth";
import type { Mutate } from "./BotView";
import { Field, Modal, Section, Toggle } from "./ui";
import { deviceType, NodeActions } from "./NodeActions";
import { hostExtensions } from "#host-mode";
import { DeviceSecretsSection } from "./DeviceSecretsSection";
import { DeviceToolsSection } from "./DeviceToolsSection";
import { DeviceDisks } from "./StorageMeter";
import { AgentQuotaLine, DeviceRuntime } from "./NodeTelemetry";
import { DetailHeader } from "./DetailHeader";
import { useClientUpdate } from "./ClientUpdate";
import { ResetCardsDialog } from "./ResetCardsDialog";
import { DeviceNotice, useDeviceConnection, AgentSummary, canManageDevice, DeviceExtension, DeviceSummary, deviceAvailability, hostDeviceName,
  useDeviceDisplay, useHostBaseline, useHostValue, useWorkspaceNode, type Device } from "./HostDevices";

export function NodeView(props:Omit<React.ComponentProps<typeof DeviceDetail>,"device"|"pending"|"interrupted">) {
  const {state,lang,mobile,openList,notificationEntry} = props;
  const node=useWorkspaceNode(props.node);
  const connection=useDeviceConnection(state.offline);
  const offline=state.offline || connection==="network";
  const device = useDeviceDisplay()?.nodes.find(d => d.node_id === node.node_id);
  const live = useHostValue(s=>s?.nodes.find(n=>n.node_id===node.node_id));
  const snapshot = useHostBaseline();
  const baseline = snapshot?.nodes.find(d => d.node_id === node.node_id);
  // The snapshot only keeps the mounted section in place. Requests require a live grant.
  const cloud = node.device_type==="cloud" && baseline?.device_type==="cloud" && baseline.owned &&
    baseline.host_attached && baseline.managed_models && snapshot?.onboarding.extensions.node_detail &&
    (!connection || connection !== "denied" && node.owned && !node.ephemeral && !baseline.ephemeral) &&
    api.hosts && hostExtensions(api.hosts).registered?.["node.detail"]?.({slot:"node.detail",nodeId:node.node_id,deviceType:"cloud",lang,
      owner:state.account?.user_id,createdAt:node.created_at,readOnly:!!connection});
  const computer = node.type==="device" && !node.ephemeral && ["desktop","server"].includes(node.device_type ?? "");
  const cached = canManageDevice(node,baseline) ? baseline : undefined;
  const physical = offline ? undefined : cached;
  const managed = !!physical && live===physical;
  const pending = baseline?.owned && !live && (!!physical || !connection);
  const title = managed || (computer && pending) ? (lang==="zh" ? "设备" : "Devices") : hostDeviceName(node,lang);
  return <div className="detail-view">
    {mobile && <DetailHeader title={title} openList={openList} notificationEntry={notificationEntry}/>}
    <div className="detail-scroll node-detail-scroll"><div className="detail-inner">
      {/* A targeted SSE refresh suspends commands (including portalled menus), not the controls' appearance. */}
      <div className="node-detail-main" aria-busy={pending} onSubmitCapture={pending ? e=>{e.preventDefault();e.stopPropagation();} : undefined}
        onClickCapture={pending ? e=>{e.preventDefault();e.stopPropagation();} : undefined}>
        {physical ? <DeviceDetail key={JSON.stringify([state.account?.user_id,node.node_id,node.created_at,authGeneration()])}
          {...props} node={node} device={physical} pending={!managed} interrupted={!!connection}/> :
          <DeviceSummary {...props} node={node} connection={connection} device={connection ? cached : device}>{cloud}</DeviceSummary>}
      </div>
      {((computer && node.accepting_work!==false) || cloud) && <DeviceSecretsSection node={node} lang={lang} offline={offline} userId={state.account?.user_id}/>}
    </div></div>
  </div>;
}

function DeviceDetail({
  node,
  device,
  pending,
  interrupted,
  state,
  lang,
  mutate,
  transferRevision = 0,
  onUpdateAccepted,
}: {
  node: Node;
  device: Device;
  pending: boolean;
  interrupted: boolean;
  state: Workspace;
  lang: "zh" | "en";
  mutate: Mutate;
  openList: () => void;
  transferRevision?: number;
  notificationEntry?: React.ReactNode;
  mobile?: boolean;
  onUpdateAccepted?:()=>void;
}) {
  const {show} = useToast();
  const connected=!!useDeviceDisplay();
  const unavailable = pending && !connected;
  const [probeOpen,setProbeOpen]=useState(false);
  const [runnerState,setRunnerState]=useState<RunnerState>();
  const [busy, setBusy] = useState(false);
  const runnerBusy=useRef(false);
  const runnerRevision=useRef(0);
  // Workspace SSE changes, visibility restoration and the IPC result are the
  // synchronization points; no business-state polling is needed.
  useEffect(()=>{
    if(!connected||!desktop||deviceType(node)!=="desktop")return;
    let live=true;
    const sync=()=>{
      if(runnerBusy.current)return;
      const revision=++runnerRevision.current;
      void desktop?.runnerStatus().then(r=>{if(live&&!runnerBusy.current&&revision===runnerRevision.current)setRunnerState(r);}).catch(()=>{});
    };
    const foreground=()=>{if(!document.hidden)sync();};
    const unsubscribe=desktop.onRunnerChange?.(sync);
    sync();window.addEventListener("focus",foreground);window.addEventListener("pageshow",foreground);document.addEventListener("visibilitychange",foreground);
    return()=>{live=false;unsubscribe?.();window.removeEventListener("focus",foreground);window.removeEventListener("pageshow",foreground);document.removeEventListener("visibilitychange",foreground);};
  },[node.node_id,node.online,node.device_type,busy,connected]);
  const [agentDraft, setAgentDraft] = useState<Agent | null>(null);
  const [agentDelete, setAgentDelete] = useState<Agent | null>(null);
  const [resetId,setResetId]=useState<string>();
  const [resetQuota,setResetQuota]=useState<{agentId:string;quota:AgentQuota;agents:Agent[]}|null>(null);
  const [defaultSaving, setDefaultSaving] = useState(false);
  const t = (zh: string, en: string) => lang === "en" ? en : zh;
  const managed = node.agent_probes?.filter(p=>p.managed) || [];
  const writable = Boolean(desktop?.isDesktop && runnerState?.node_id===node.node_id && deviceType(node)==="desktop" && node.local);
  const caps = device.capabilities;
  const paused=node.accepting_work===false;
  const manageable = !paused && node.supports_agents!==false && device.online && device.supports_agents && caps.configure_agents;
  const {signIn,dialog}=useAgentLogin(node,state.account?.user_id,lang,manageable && device.supports_terminal);
  const update=useClientUpdate({...node,
    node_update:node.node_update?.self_update ? node.node_update : undefined,
    update_status:writable && runnerState?.draining ? "draining" : node.update_status,
  },!!state.offline,lang,onUpdateAccepted,pending);
  const modelDefaults = device.model_catalog !== undefined || device.default_chat_model !== undefined || device.default_worker_model !== undefined;
  const desktopAgents = manageable && writable && caps.manage_cli;
  const canAdd = manageable && (desktopAgents || caps.probe_agents);
  const visibleAgents=desktopAgents?[]:node.agents.filter(agent=>agent.enabled&&!managed.some(p=>p.engine===agent.kind));
  const installs = useDesktopInstalls(node,desktopAgents,!!state.offline,lang,node.local||writable?state.account?.user_id:undefined);
  const detailCLIs=desktopAgents ? installs.visible : managed.filter(row=>addedCLI(node,row) || (!canAdd && row.found));
  const manageLabel=desktopAgents?t("启用智能体","Enable agent"):t("管理智能体","Manage agents");
  const codex=node.agents.find(a=>a.kind==="codex");
  const codexProbe=managed.find(row=>row.engine==="codex");
  const resetDisabled=!manageable||!node.online||state.offline||update.active||!codex?.enabled||codex.ready===false||
    codex.runnable===false||codex.auth_status==="unauthenticated"||api.mode==="remote"&&(!node.owned||!codex.record_id||!codex.ready)||
    !!codexProbe&&(!codexProbe.available||!!codexProbe.progress&&!codexProbe.progress.error);
  const target=resetDisabled?undefined:codex.record_id||codex.agent_id;
  useEffect(()=>{if(resetId!==target)setResetId(undefined);},[resetId,target]);
  function withQuota(a:Agent) {
    return resetQuota?.agents===node.agents&&resetQuota.agentId===a.agent_id&&
      (Date.parse(resetQuota.quota.updated_at||"")||0)>=(Date.parse(a.quota?.updated_at||"")||0)?{...a,quota:resetQuota.quota}:a;
  }
  const storageAction = writable && desktop?.skillCacheStats && desktop.clearSkillCache && <SkillCacheSetting lang={lang}/>;
  const runnerLabel=t("本机设备","Local device");
  const workLabel=t("允许接单","Accept work");
  async function runner(start: boolean) {
    if (pending || !desktop || !writable || runnerBusy.current) return;
    runnerBusy.current=true;runnerRevision.current++;setBusy(true);
    const failed=()=>start?t("本机设备启用失败，请重试。","Could not start the local device. Please try again."):t("本机设备停止失败，请重试。","Could not stop the local device. Please try again.");
    try {
      let r=await desktop.runnerStatus();
      if(r.running!==start){
        // Stopping clears the native runner configuration. Reuse the existing
        // authenticated node.save path before restarting, not stale credentials.
        if(start&&!r.configured&&api.mode==="remote"&&!await mutate({type:"node.save",node:{...node,local:true}},()=>{})){
          setRunnerState(r);show(failed(), {tone:"error"});return;
        }
        r=await (start?desktop.startRunner():desktop.stopRunner());
      }
      setRunnerState(r);
      if(r.running!==start){
        show(start&&!r.configured?t("本机设备尚未配置，无法启用。","The local device is not configured yet."):failed(), {tone:"error"});return;
      }
      if(api.mode==="preview"&&node.online!==r.running)await mutate({type:"node.save",node:{...node,online:r.running}},()=>{});
      show(start?t("本机设备已启用","Local device started"):t("本机设备已停止","Local device stopped"), {tone:"success"});
    } catch {
      // A failed IPC can still have changed the native state. Re-read it.
      try{setRunnerState(await desktop.runnerStatus());}catch{/* keep the last confirmed value */}
      show(failed(), {tone:"error"});
    } finally {
      runnerBusy.current=false;setBusy(false);
    }
  }
  return (
    <>
          <ManagedNodeActions key={node.node_id} node={node} lang={lang} transferRevision={transferRevision} mutate={mutate} onUpdate={paused?undefined:update.onUpdate} updateAvailable={!paused && update.updateAvailable}>
            {menu=><>
              <div className="detail-title-row node-title-row">
                <h1>{hostDeviceName(node,lang)}</h1>
                {(writable||menu)&&<div className="node-title-actions">
                  {writable&&<div className="device-process" title={runnerLabel}>{t("本机进程","Local process")}<Toggle label={runnerLabel} checked={runnerState!.running} disabled={unavailable||busy||state.offline} onChange={value=>void runner(value)}/></div>}
                  {menu}
                </div>}
              </div>
              {["desktop","server"].includes(device.device_type) && <div className="device-work">
                <span>{paused?t("接单已暂停","Work paused"):workLabel}</span>
                <Toggle label={workLabel} checked={!paused} disabled={pending||busy||state.offline}
                  onChange={accepting_work=>{void mutate({type:"node.work",node_id:node.node_id,accepting_work});}}/>
              </div>}
              {!device.online || interrupted ? <>
                <DeviceNotice reason={interrupted ? "interrupted" : "device"} lang={lang}/>
                {node.os_version && <span className="muted small">{node.os_version}</span>}
                {update.notice}
              </> : <Section title={t("设备信息", "Device Info")}>
                {node.alias?.trim()&&node.alias.trim()!==node.name&&<p className="device-original-name muted"><span>{t("原名称","Original name")}</span><span>{node.name}</span></p>}
                <DeviceRuntime node={node} lang={lang}/>
                {!paused && device.host_attached && !device.host_ready && <p className="muted" role="status">{deviceAvailability(device,lang)}</p>}
                {update.notice}
              </Section>}
            </>}
          </ManagedNodeActions>
          {((device.online && ["desktop","server"].includes(device.device_type)) || storageAction) &&
            <DeviceDisks node={node} lang={lang} pending={!connected} quiet={interrupted}
              action={storageAction}/>}
          {writable && <FolderPermissionsSetting lang={lang}/>}
          {!paused && <>
          {(modelDefaults || device.effective_chat_model || device.effective_worker_model || (device.device_type==="desktop" && canRegisterModels(device))) && <HostModels node={device} lang={lang} pending={pending}/>}
              {!manageable ? <AgentSummary device={device} lang={lang}/> : node.supports_agents !== false && <Section title={t("智能体", "Agents")} action={<>
                <AgentHelp key={node.node_id} lang={lang}/>
                {canAdd && <button disabled={unavailable} type="button" className="icon-button node-add-agent" title={manageLabel}
                  aria-label={manageLabel} onClick={()=>setProbeOpen(true)}><Plus size={15}/></button>}
              </>}>
                {detailCLIs.map(row=>{
                  const a=node.agents.find(agent=>agent.kind===row.engine);
                  const name=agentLabel(row.engine);
                  const current=!modelDefaults && node.default_worker_engine===row.engine;
                  if (restrictedAgent(device,row,writable))
                    return <HostAgentRow key={row.engine} row={row} node={node} lang={lang} disabled={unavailable||update.active}
                      save={enabled=>mutate({type:"node.agent.enable",node_id:node.node_id,engine:row.engine,enabled})}/>;
                  return <ManagedCLI key={row.engine} row={row} name={name} node={node} lang={lang} disabled={unavailable||!!state.offline||update.active} signIn={signIn}
                    installPhase={desktopAgents&&!row.found ? installs.pending.includes(row)?"requesting":"installing" : undefined}
                    toggle={enabled=>mutate({type:"node.agent.enable",node_id:node.node_id,engine:row.engine,enabled})}
                    menu={close=>a&&<>
                      {row.available&&<button onClick={()=>{close();setAgentDraft(a);}}>{t("模型设置","Model")}</button>}
                      {a.kind==="codex"&&<button disabled={unavailable||resetDisabled} onClick={()=>{close();setResetId(target);}}>{t("查看重置卡","View reset cards")}</button>}
                      {!modelDefaults&&(current||a.enabled&&row.available)&&<button disabled={state.offline} onClick={()=>{close();void mutate({type:"node.default-worker",node_id:node.node_id,engine:current?null:a.kind});}}>{current?t("取消默认","Clear default"):t("设为默认","Set as default")}</button>}
                    </>}>
                    {a?.enabled&&<>{(a.model?.trim()||current)&&<small className="muted">{[a.model?.trim(),a.thinking?.trim()&&thinkingLabel(a.thinking,lang),current&&t("默认执行","Default")].filter(Boolean).join(" · ")}</small>}<AgentQuotaLine agent={withQuota(a)} lang={lang}/></>}
                  </ManagedCLI>;
                })}
                {visibleAgents.map(a=>{
                  return <AgentRow key={a.agent_id} agent={withQuota(a)} node={node} multipleAgents={!modelDefaults && visibleAgents.length>1} lang={lang} saving={defaultSaving}
                    edit={()=>setAgentDraft(a)} remove={()=>setAgentDelete(a)}
                    resetCards={a.kind==="codex"?()=>setResetId(target):undefined} resetDisabled={resetDisabled}
                    setDefault={async()=>{setDefaultSaving(true);try{await mutate({type:"node.default-worker",node_id:node.node_id,engine:a.kind});}finally{setDefaultSaving(false);}}}/>;
                })}
                {!detailCLIs.length && !visibleAgents.length && <p className="section-empty">{canAdd?t("暂无智能体，点击右上角 + 添加","No agents. Select + at the top right to add one."):t("暂无智能体","No agents")}</p>}
              </Section>}
              {!!node.tools?.length && ["server","desktop"].includes(deviceType(node)) &&
                <DeviceToolsSection key={`${state.account?.user_id}:${node.node_id}`} client={api} node={node} lang={lang} offline={!connected||state.offline} pending={unavailable} paused={pending}/>}
          <DeviceExtension device={device} lang={lang}/>
          {canAdd && probeOpen && (desktopAgents ?
            <Modal title={manageLabel} close={()=>setProbeOpen(false)} closeLabel={t("关闭","Close")} className="manage-agents-modal">
              {!node.online || state.offline ? <p role="status">{t("设备离线，连接后可启用智能体。","Reconnect the device to enable agents.")}</p> :
                installs.waiting ? null : !installs.candidates || installs.failed ? <p role="status">{t("暂时无法获取智能体状态","Agent status is unavailable")}</p> :
                !installs.candidates.length ? <p role="status">{t("暂无可启用的智能体","No agents to enable")}</p> :
                <div className="manage-agent-list">{installs.candidates.map(row=>
                  <ManagedCLI key={row.engine} row={row} name={agentLabel(row.engine)} node={node} lang={lang} disabled={unavailable||update.active}
                    signIn={signIn}
                    toggle={enabled=>mutate({type:"node.agent.enable",node_id:node.node_id,engine:row.engine,enabled})}
                    install={row.found?undefined:candidate=>{setProbeOpen(false);void installs.install(candidate);}}/>
                )}</div>}
            </Modal> :
            <ProbeAgentsDialog signIn={signIn} node={node} lang={lang} readOnly={unavailable||state.offline} device={device} local={writable} close={()=>setProbeOpen(false)}
              scan={()=>api.probeNodeAgents(node.node_id)}
              save={(engine,enabled)=>mutate({type:"node.agent.enable",node_id:node.node_id,engine,enabled})}/>)}
          {dialog}
          {manageable && agentDraft && (
            <AgentConfigDialog
              key={agentDraft.agent_id} pending={unavailable}
              agent={agentDraft}
              lang={lang}
              close={() => setAgentDraft(null)}
              probe={node.agent_probes?.find(p=>p.engine===agentDraft.kind)}
              save={agent=>mutate({type:"node.agent.save",node_id:node.node_id,agent})}
            />
          )}
          {update.panel}
          {target&&target===resetId&&codex&&<ResetCardsDialog pending={pending} key={target} device={nodeDisplayName(node,lang)} quota={withQuota(codex).quota} nodeId={node.node_id} agentId={target} lang={lang} close={()=>setResetId(undefined)} onQuota={quota=>setResetQuota({agentId:codex.agent_id,quota,agents:node.agents})}/>}
          {manageable && agentDelete && (
            <Modal title={t("删除智能体", "Delete agent")} closeLabel={t("关闭", "Close")} close={() => setAgentDelete(null)}>
              <p>{t("移除","Remove")} {agentDelete.name || agentDelete.kind}{t(" 的登记？"," from this device?")}</p>
              <DialogActions>
                <button
                  className="secondary ghost"
                  onClick={() => setAgentDelete(null)}
                >
                  {t("取消", "Cancel")}
                </button>
                <button
                  className="danger" disabled={unavailable}
                  onClick={async () => {
                    if (
                      await mutate({
                        type: "node.agent.delete",
                        node_id: node.node_id,
                        agent_id: agentDelete.agent_id,
                      })
                    )
                      setAgentDelete(null);
                  }}
                >
                  {t("确认删除", "Confirm deletion")}
                </button>
              </DialogActions>
            </Modal>
          )}
          </>}
    </>
  );
}

type ActionProps = React.ComponentProps<typeof NodeActions> & {mutate: Mutate};
export function ManagedNodeActions(props: ActionProps) {
  const {node} = props;
  const snapshot = useHostBaseline();
  const live = useHostValue(s=>s?.nodes.find(n=>n.node_id===node.node_id));
  const device = snapshot?.nodes.find(d => d.node_id === node.node_id);
  if (!canManageDevice(node,device)) return props.children?.(null) ?? null;
  return <DeviceActions {...props}
    protectedNode={props.protectedNode || snapshot?.bots.some(b => b.host_node_id === node.node_id)}
    pending={live!==device} node={{...node,supports_file_transfer:device.supports_file_transfer,supports_terminal:device.supports_terminal,
      supports_remote_desktop:device.supports_remote_desktop}}/>;
}

function DeviceActions({mutate, ...props}: ActionProps) {
  const {node,lang="zh"}=props;
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [nodeDelete, setNodeDelete] = useState(false);
  const [renaming,setRenaming]=useState(false);

  return <>
    <NodeActions {...props} onDelete={()=>setNodeDelete(true)} onRename={()=>setRenaming(true)}/>
    {renaming&&<RenameDeviceDialog pending={props.pending} node={node} lang={lang} close={()=>setRenaming(false)} save={(alias,onError)=>mutate({type:"node.rename",node_id:node.node_id,alias},onError)}/>}
    {nodeDelete && !props.protectedNode && (
      <Modal title={t("删除设备","Delete device")} closeLabel={t("关闭","Close")} close={() => setNodeDelete(false)}>
        <p>
          {t(`确认删除 ${nodeDisplayName(node,lang)}？设备本地文件不受影响，再次登录将作为新设备加入。`,`Delete ${nodeDisplayName(node,lang)}? Local files will not be affected. The device will join as a new device when it signs in again.`)}
        </p>
        <DialogActions>
          <button
            className="secondary ghost"
            onClick={() => setNodeDelete(false)}
          >
            {t("取消","Cancel")}
          </button>
          <button
            className="danger" disabled={props.pending && !api.hosts?.deviceDisplay}
            onClick={async () => {
              if (props.pending) return;
              if (
                await mutate({
                  type: "node.delete",
                  node_id: node.node_id,
                })
              )
                setNodeDelete(false);
            }}
          >
            {t("确认删除设备","Confirm deletion")}
          </button>
        </DialogActions>
      </Modal>
    )}
  </>;
}

function RenameDeviceDialog({node,lang,close,save,pending}:{
  pending?:boolean;
  node:Node;lang:"zh"|"en";close:()=>void;save:(alias:string,onError:(message:string)=>void)=>Promise<boolean>;
}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const {show} = useToast();
  const [alias,setAlias]=useState(node.alias||"");
  const [saving,setSaving]=useState(false);
  const [error,setError]=useState("");
  return <Modal title={t("修改设备名称","Rename device")} close={close} closeLabel={t("关闭","Close")} dismissible={!saving}
    onSubmit={async e=>{
      e.preventDefault();
      if(pending||saving)return;
      const invalid=aliasValidationError(alias,lang);
      if(invalid){setError(invalid);return;}
      setSaving(true);setError("");
      try{
        if(await save(alias.trim(), () => {})) {
          show(t("设备名称已更新","Device name updated"), {tone:"success"});
          close();
        } else show(t("设备名称保存失败，请重试。","Could not save the device name. Try again."), {tone:"error"});
      }catch{show(t("设备名称保存失败，请重试。","Could not save the device name. Try again."), {tone:"error"});}
      finally{setSaving(false);}
    }}>
    <input autoFocus type="text" aria-label={t("设备名称","Device name")} placeholder={node.name} value={alias}
      disabled={saving} onChange={e=>{setAlias(e.target.value);setError("");}}/>
    {error&&<p className="danger-text small" role="alert">{error}</p>}
    <DialogActions>
      <button className="secondary ghost" type="button" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
      <button className="primary" disabled={pending&&!api.hosts?.deviceDisplay||saving}>{t("保存","Save")}</button>
    </DialogActions>
  </Modal>;
}

function AgentRow({agent,node,multipleAgents,lang,saving,edit,remove,setDefault,resetCards,resetDisabled}:{agent:Agent;node:Node;multipleAgents:boolean;lang:"zh"|"en";saving:boolean;edit:()=>void;remove:()=>void;setDefault:()=>void;resetCards?:()=>void;resetDisabled?:boolean}){
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const anchor=useRef<HTMLButtonElement>(null);
  const [open,setOpen]=useState(false);
  const name=agent.name||agent.kind[0].toUpperCase()+agent.kind.slice(1);
  const reason=!node.online?t("设备离线","Device offline"):!agent.enabled?t("未启用","Disabled"):agent.runnable===false?t("不可用","Unavailable"):agent.ready===false||agent.auth_status==="unauthenticated"?(agent.auth_status==="unauthenticated"?t("尚未登录","Sign-in required"):t("尚未就绪","Not ready")):undefined;
  const probe=node.agent_probes?.find(p=>p.engine===agent.kind);
  const capabilities=probeCatalog(probe);
  const config=effectiveConfig(agent,capabilities);
  const current=node.default_worker_engine===agent.kind;
  const close=()=>setOpen(false);
  const model=[config.model,config.thinking && thinkingLabel(config.thinking,lang)].filter(Boolean).join(" · ");
  return <div className="agent-compact-row">
    <div className="agent-card-header">
      <ServiceMark engine={agent.kind}/>
      <div className="agent-card-info">
        <div className="agent-name-line"><strong className="agent-name" title={name}>{name}</strong>{model&&<small className="agent-model-line" title={model}>{model}</small>}{current&&multipleAgents&&<span className="linear-pill agent-default-pill">{t("默认执行","Default")}</span>}{reason&&<span className="linear-pill agent-status-pill" role="status">{reason}</span>}</div>
      </div>
      <button type="button" ref={anchor} className="icon-button agent-more" aria-label={name+" · "+t("更多","More")} aria-expanded={open} aria-haspopup="true" onClick={()=>setOpen(value=>!value)}><Ellipsis size={18}/></button>
    </div>
    <AgentQuotaLine agent={agent} lang={lang}/>
  {open&&<Popover className="agent-menu" anchor={anchor} label={name+" · "+t("操作","Actions")} close={close} placement="below">
    {probe?.version&&<div className="agent-menu-version">{name} · {probe.version}</div>}
    <button onClick={()=>{close();edit();}}>{t("模型设置","Model")}</button>
    {resetCards&&<button disabled={resetDisabled} title={resetDisabled?t("Codex 暂不可用","Codex is unavailable"):undefined} onClick={()=>{close();resetCards();}}>{t("查看重置卡","View reset cards")}</button>}
    {multipleAgents&&!current&&agent.enabled&&!reason&&<button disabled={saving} onClick={()=>{close();setDefault();}}>{t("设为默认","Set as default")}</button>}
    {node.type!=="cloud"&&<><div className="node-menu-divider"/><button className="danger" onClick={()=>{close();remove();}}>{t("删除","Delete")}</button></>}
  </Popover>}</div>;
}

export function AgentConfigDialog({agent,lang,close,save,probe,pending}:{
 pending?:boolean;
 agent:Agent;lang:"zh"|"en";close:()=>void;save:(agent:Agent)=>Promise<boolean>;probe?:AgentCapability;
}) {
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const catalog=probeCatalog(probe);
 const [draft,setDraft]=useState(()=>({model:agent.model||"",thinking:agent.thinking||""}));
 const [saving,setSaving]=useState(false);
 const config=effectiveConfig(draft,catalog);
 const available=catalog.data.some(m=>m.id===config.model);
 const levels=config.levels;
 const withdrawn=!!config.thinking && !levels.includes(config.thinking);
 const disabled=pending || saving || !available || withdrawn;
 return <Modal className="agent-model-modal" title={t("模型设置","Model")} close={close} closeLabel={t("关闭","Close")} onSubmit={async e=>{e.preventDefault();if(disabled)return;setSaving(true);try{if(await save({...agent,model:config.model,thinking:config.thinking || undefined}))close();}finally{setSaving(false);}}}>
  <Field label={t("模型","Model")}>
    <select className="brand-select" data-mark={agentModelMark(agent.kind,config.model)} aria-label={t("模型","Model")} value={config.model} disabled={!catalog?.data.length} onChange={e=>setDraft({model:e.target.value,thinking:""})}>
      {config.model&&!available&&<option value={config.model} disabled>{config.model}</option>}
      {catalog?.data.map(m=><option data-mark={agentModelMark(agent.kind,m.id)} key={m.id} value={m.id}>{m.name||m.id}</option>)}
    </select>
  </Field>
  {(levels.length>0 || withdrawn) && <Field label={t("思考","Thinking")}>
    <select aria-label={t("思考","Thinking")} disabled={!available || (!withdrawn && levels.length===1)}
      value={config.thinking} onChange={e=>setDraft({model:config.model,thinking:e.target.value})}>
      {withdrawn && <option disabled value={config.thinking}>{thinkingLabel(config.thinking,lang)} · {t("不可用","Unavailable")}</option>}
      {!levels.length && <option value="">{t("使用模型默认值","Use model default")}</option>}
      {levels.map(level=><option key={level} value={level}>{thinkingLabel(level,lang)}</option>)}
    </select>
  </Field>}
  {!catalog.data.length&&<p className="section-empty">{t("暂无可用模型","No models available")}</p>}
  <DialogActions><button type="button" className="secondary ghost" onClick={close}>{t("取消","Cancel")}</button><button className="primary" disabled={disabled}>{t("保存","Save")}</button></DialogActions>
 </Modal>;
}

function agentLabel(engine:AgentKind) {
 return engine==="custom"?engine:deviceEngineNames[engine]||engine;
}

function restrictedAgent(device: Device, row: AgentCapability, local = false) {
  return !device.capabilities.manage_cli || (row.status === "needs_login" && (!local && device.device_type!=="desktop" || !device.supports_terminal));
}

function HostAgentRow({row,node,lang,save,disabled}:{
  row: AgentCapability; node: Node; lang: "zh"|"en"; save:(enabled:boolean)=>Promise<boolean>; disabled:boolean;
}) {
  const [busy,setBusy] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const [open,setOpen] = useState(false);
  const enabled = node.agents.some(a => a.kind === row.engine && a.enabled);
  const name = agentLabel(row.engine);
  const zh = lang === "zh";
  return <div className="manage-agent-row">
    <div><ServiceMark engine={row.engine}/><strong>{name}</strong></div>
    {row.status === "needs_login" ? <small className="muted">{zh ? "请在设备上登录" : "Sign in on the device"}</small>
      : <button ref={anchor} className="icon-button agent-more" aria-label={name+" · "+(zh?"更多":"More")} aria-expanded={open}
          disabled={disabled || busy} onClick={()=>setOpen(!open)}><Ellipsis size={18}/></button>}
    {open && row.status !== "needs_login" && <Popover className="agent-menu" anchor={anchor} label={name} close={()=>setOpen(false)} placement="below">
      <button disabled={disabled || busy || (!enabled && !(row.found && row.available && row.runnable))}
        onClick={async()=>{setOpen(false);setBusy(true);try{await save(!enabled);}finally{setBusy(false);}}}>
        {enabled ? (zh?"禁用":"Disable") : (zh?"启用":"Enable")}
      </button>
    </Popover>}
  </div>;
}

export function ProbeAgentsDialog({node,lang,close,scan,save,readOnly=false,device,local,signIn}:{signIn?:(engine:AgentKind)=>void;node:Node;lang:"zh"|"en";close:()=>void;scan:()=>Promise<AgentCapability[]>;save:(engine:AgentKind,enabled:boolean)=>Promise<boolean>;readOnly?:boolean;device?:Device;local?:boolean}) {
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const {show} = useToast();
 const [rows,setRows]=useState<AgentCapability[]>(node.agent_probes||[]),[scanning,setScanning]=useState(false),[busy,setBusy]=useState(false);
 const [enabled,setEnabled]=useState<Record<string,boolean>>(()=>Object.fromEntries(node.agents.map(agent=>[agent.kind,agent.enabled])));
 useEffect(()=>setEnabled(Object.fromEntries(node.agents.map(agent=>[agent.kind,agent.enabled]))),[node.agents]);
 useEffect(()=>setRows(node.agent_probes||[]),[node.agent_probes]);
 const canScan=node.online&&!readOnly;
 const scanRevision=useRef(0);
 const rescan=async()=>{
  if(!canScan)return;
  const revision=++scanRevision.current;
  const current=()=>revision===scanRevision.current;
  setScanning(true);
  try{
   const result=await scan();
   if(current())setRows(result);
  }catch{
   if(current())show(t("扫描失败，请重试。","Scan failed. Try again."), {tone:"error"});
  }finally{
   if(current())setScanning(false);
  }
 };
 useEffect(()=>()=>{scanRevision.current++;},[]);
 return <Modal title={t("管理智能体","Manage agents")} close={close} closeLabel={t("关闭","Close")} className="manage-agents-modal">
  <div className="manage-agent-list">{supportedAgents.map(({engine,name})=>{
   const row=rows.find(p=>p.engine===engine);
   if(device&&!row)return null;
   if(device&&row?.managed&&restrictedAgent(device,row,local))
     return <HostAgentRow key={engine} row={row} node={node} lang={lang} disabled={scanning||readOnly} save={value=>save(engine,value)}/>;
   if(row?.managed)return <ManagedCLI key={engine} row={row} name={name} node={node} lang={lang} disabled={readOnly||scanning} signIn={signIn} toggle={value=>save(engine,value)}/>;
   const available=row?.status==="available"||row?.available===true||(row?.status===undefined&&row?.runnable===true);
   const installed=available||row?.status==="unavailable"||(row?.status===undefined&&row?.found===true);
   const checked=!!enabled[engine];
   const showSwitch=installed||checked;
   const status=available?t("可用","Available"):installed?(t("需登录","Sign in required")):row?t("未检测到","Not detected"):t("未扫描","Not scanned");
   return <div className="manage-agent-row" key={engine}><div><ServiceMark engine={engine}/><strong>{name}</strong>{showSwitch&&<span className="linear-pill">{status}</span>}{available&&row?.version&&<small className="muted manage-agent-version">{row.version}</small>}{available&&!!row?.models?.length&&<small className="muted manage-agent-models" title={row.models.map(model=>model.name||model.id).join(" · ")}>{t(`${row.models.length} 个模型`,row.models.length===1?"1 model":`${row.models.length} models`)}</small>}</div>
    {showSwitch?<Toggle label={name} checked={checked} disabled={scanning||busy||readOnly||(!checked&&(!node.online||!available))} onChange={async value=>{setBusy(true);try{
      if(!await save(engine,value))throw new Error();
      setEnabled(old=>({...old,[engine]:value}));show(t("智能体设置已更新","Agent settings updated"), {tone:"success"});
    }catch{show(t("更新失败，请重试。","Update failed. Try again."), {tone:"error"});}finally{setBusy(false);}}}/>:<span className="muted small">{!row&&scanning?t("扫描中…","Scanning…"):status}</span>}
   </div>;
  })}</div>
  {!canScan&&<p className="muted small">{!node.online?t("设备离线，上线后可重新扫描或启用。","Device is offline. Rescan or enable agents when it is online."):t("网络暂不可用，请在连接恢复后重试。","Network unavailable. Try again when connected.")}</p>}
  <DialogActions><button type="button" className="secondary" disabled={!canScan||scanning||busy} onClick={()=>void rescan()}>{scanning?t("扫描中…","Scanning…"):t("重新扫描","Rescan")}</button><button type="button" className="primary" disabled={busy} onClick={close}>{t("完成","Done")}</button></DialogActions>
 </Modal>;
}
