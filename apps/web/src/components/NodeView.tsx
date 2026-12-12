import { aliasValidationError, nodeDisplayName } from "../api/nodeNames";
import { DialogActions, Popover } from "./overlays";
import { useEffect, useRef, useState } from "react";
import { Plus, Ellipsis } from "lucide-react";
import {
  type Agent,
  type ManagedModelList,
  type Node,
  type Workspace,
  type AgentKind,
  type AgentCapability,
  type AgentQuota,
} from "../api/models";
import { desktop, type RunnerState } from "../desktop";
import { effectiveConfig, probeCatalog, thinkingLabel, supportedAgents, isBuiltinAgent, isReadyAgent } from "../api/agentModels";
import { api } from "../api";
import type { Mutate } from "./BotView";
import { Field, Modal, Section, Toggle } from "./ui";
import { deviceType, NodeActions } from "./NodeActions";
import { CloudStorage } from "./CloudStorage";
import { AgentQuotaLine, DeviceRuntime } from "./NodeTelemetry";
import { DetailHeader } from "./DetailHeader";
import { cleanClientError } from "../api/clientErrors";
import { ResetCardsDialog } from "./ResetCardsDialog";
import { CloudModelReadOnly, CloudModelSettings, type CloudProjectionChange } from "./CloudModels";
export function NodeView({
  node,
  state,
  lang,
  mutate,
  openList,
  transferRevision = 0,
  notificationEntry,
  onNotice,
  cloudRevision = 0,
  cloudSuppressed = false,
  onCloudProjection = () => {},
  onCloudModeChange = () => {},
  onCloudConfigure = () => {},
  mobile = false,
}: {
  node: Node;
  state: Workspace;
  lang: "zh" | "en";
  mutate: Mutate;
  openList: () => void;
  transferRevision?: number;
  notificationEntry?: React.ReactNode;
  onNotice?: (message:string)=>void;
  cloudRevision?: number;
  cloudSuppressed?: boolean;
  onCloudProjection?: CloudProjectionChange;
  onCloudModeChange?: () => void;
  onCloudConfigure?: () => void;
  mobile?: boolean;
}) {
  const [probeOpen,setProbeOpen]=useState(false);
  const [catalog,setCatalog]=useState<ManagedModelList>();
  const cloudSetup = node.type === "cloud" ? state.cloud_setup : undefined;
  const modernCloud = node.type === "cloud" && (cloudSetup !== undefined || cloudSuppressed);
  const hasBuiltin=!modernCloud && node.agents.some(agent=>isBuiltinAgent(node,agent));
  useEffect(()=>{const control=new AbortController();if(hasBuiltin)void api.managedModels(control.signal).then(value=>{if(!control.signal.aborted)setCatalog(value);}).catch(()=>{});return()=>control.abort();},[node.node_id,hasBuiltin]);
  const [runnerState,setRunnerState]=useState<RunnerState>();
  const [busy, setBusy] = useState(false);
  const runnerBusy=useRef(false);
  const runnerRevision=useRef(0);
  // Workspace SSE changes, visibility restoration and the IPC result are the
  // synchronization points; no business-state polling is needed.
  useEffect(()=>{
    if(!desktop||deviceType(node)!=="desktop")return;
    let live=true;
    const sync=()=>{
      if(runnerBusy.current)return;
      const revision=++runnerRevision.current;
      void desktop?.runnerStatus().then(r=>{if(live&&!runnerBusy.current&&revision===runnerRevision.current)setRunnerState(r);}).catch(()=>{});
    };
    const foreground=()=>{if(!document.hidden)sync();};
    sync();window.addEventListener("focus",foreground);window.addEventListener("pageshow",foreground);document.addEventListener("visibilitychange",foreground);
    return()=>{live=false;window.removeEventListener("focus",foreground);window.removeEventListener("pageshow",foreground);document.removeEventListener("visibilitychange",foreground);};
  },[node.node_id,node.online,node.device_type,busy]);
  const [agentDraft, setAgentDraft] = useState<Agent | null>(null);
  const [agentDelete, setAgentDelete] = useState<Agent | null>(null);
  const [resetAgent,setResetAgent]=useState<Agent|null>(null);
  const [resetQuota,setResetQuota]=useState<{agentId:string;quota:AgentQuota;agents:Agent[]}|null>(null);
  const [nodeDelete, setNodeDelete] = useState(false);
  const [renaming,setRenaming]=useState(false);

  const [defaultSaving, setDefaultSaving] = useState(false);
  const t = (zh: string, en: string) => lang === "en" ? en : zh;
  const visibleAgents=node.agents.filter(agent=>isBuiltinAgent(node,agent)||(node.type==="cloud"?isReadyAgent(agent):agent.enabled));
  const writable = Boolean(desktop?.isDesktop && runnerState?.node_id===node.node_id && deviceType(node)==="desktop" && !node.ephemeral && node.owned!==false);
  const manageable = node.type!=="cloud"&&!node.ephemeral&&node.owned!==false&&node.supports_agents!==false;
  const localScan = writable&&api.mode==="remote"&&Boolean(desktop?.probeLocalAgents);
  const runnerLabel=t("本机设备","Local device");
  async function runner(start: boolean) {
    if (!desktop || !writable || runnerBusy.current) return;
    runnerBusy.current=true;runnerRevision.current++;setBusy(true);
    const failed=()=>start?t("本机设备启用失败，请重试。","Could not start the local device. Please try again."):t("本机设备停止失败，请重试。","Could not stop the local device. Please try again.");
    try {
      let r=await desktop.runnerStatus();
      if(r.running!==start){
        // Stopping clears the native runner configuration. Reuse the existing
        // authenticated node.save path before restarting, not stale credentials.
        if(start&&!r.configured&&api.mode==="remote"&&!await mutate({type:"node.save",node:{...node,local:true}},()=>{})){
          setRunnerState(r);onNotice?.(failed());return;
        }
        r=await (start?desktop.startRunner():desktop.stopRunner());
      }
      setRunnerState(r);
      if(r.running!==start){
        onNotice?.(start&&!r.configured?t("本机设备尚未配置，无法启用。","The local device is not configured yet."):failed());return;
      }
      if(api.mode==="preview"&&node.online!==r.running)await mutate({type:"node.save",node:{...node,online:r.running}},()=>{});
      onNotice?.(start?t("本机设备已启用","Local device started"):t("本机设备已停止","Local device stopped"));
    } catch (error) {
      // A failed IPC can still have changed the native state. Re-read it.
      try{setRunnerState(await desktop.runnerStatus());}catch{/* keep the last confirmed value */}
      // Keep arbitrary native details private; the known scan failure has a
      // useful localized explanation without the Electron channel wrapper.
      const reason=cleanClientError(error,"en");
      onNotice?.(reason==="Could not scan local agents. Please try again."?cleanClientError(error,lang):failed());
    } finally {
      runnerBusy.current=false;setBusy(false);
    }
  }
  return (
    <div className="detail-view">
      {mobile&&<DetailHeader title={t("设备","Devices")} openList={openList} notificationEntry={notificationEntry}/>}
      <div className="detail-scroll node-detail-scroll">
        <div className="detail-inner">
          <NodeActions key={node.node_id} node={node} lang={lang} transferRevision={transferRevision} onDelete={()=>setNodeDelete(true)} onRename={()=>setRenaming(true)}>
            {menu=><div className="node-detail-main">
              <div className="detail-title-row node-title-row">
                <h1>{nodeDisplayName(node,lang)}</h1>
                {(writable||menu)&&<div className="node-title-actions">
                  {writable&&<div title={runnerLabel}><Toggle label={runnerLabel} checked={runnerState!.running} disabled={busy||state.offline} onChange={value=>void runner(value)}/></div>}
                  {menu}
                </div>}
              </div>
              <Section title={t("设备信息", "Device Info")}>
                {node.alias?.trim()&&node.alias.trim()!==node.name&&<p className="device-original-name muted"><span>{t("原名称","Original name")}</span><span>{node.name}</span></p>}
                {node.type==="cloud" ? <><CloudStorage node={node} lang={lang}/>{node.os_version&&<p className="device-runtime">{node.os_version}</p>}</> : <DeviceRuntime node={node} lang={lang}/>}
              </Section>
              {cloudSuppressed && modernCloud && <Section title={t("模型","Models")}>
                <button type="button" className="secondary" disabled={state.offline} onClick={onCloudModeChange}>{t("刷新云电脑设置","Refresh Cloud Computer settings")}</button>
              </Section>}
              {modernCloud && !cloudSuppressed && cloudSetup && (cloudSetup.user_managed_models
                ? <CloudModelSettings key={state.account?.user_id} client={api} setup={cloudSetup} lang={lang} revision={cloudRevision} offline={state.offline}
                  onProjection={onCloudProjection} onModeChange={onCloudModeChange} onConfigure={onCloudConfigure} onNotice={onNotice}/>
                : <CloudModelReadOnly setup={cloudSetup} lang={lang}/>)}
              {!modernCloud && node.supports_agents !== false && <Section title={t("智能体", "Agents")} action={manageable&&<button type="button" className="icon-button node-add-agent" title={t("管理智能体","Manage agents")} aria-label={t("管理智能体","Manage agents")} onClick={()=>setProbeOpen(true)}><Plus size={15}/></button>}>
                {visibleAgents.map(a=>{
                  const quota=resetQuota?.agents===node.agents&&resetQuota.agentId===a.agent_id&&Date.parse(resetQuota.quota.updated_at||"")>=(Date.parse(a.quota?.updated_at||"")||0)?resetQuota.quota:a.quota;
                  const resetDisabled=api.mode==="remote"&&(state.offline||!node.online||node.owned===false||!a.enabled||a.ready===false||a.runnable===false||a.auth_status==="unauthenticated"||!a.record_id);
                  return <AgentRow key={a.agent_id} agent={quota===a.quota?a:{...a,quota}} node={node} multipleAgents={visibleAgents.length>1} catalog={catalog} lang={lang} saving={defaultSaving}
                    edit={()=>setAgentDraft(a)} remove={()=>setAgentDelete(a)}
                    resetCards={a.kind==="codex"?()=>setResetAgent(a):undefined} resetDisabled={resetDisabled}
                    setDefault={async()=>{setDefaultSaving(true);try{await mutate({type:"node.default-worker",node_id:node.node_id,engine:isBuiltinAgent(node,a)?null:a.kind});}finally{setDefaultSaving(false);}}}/>;
                })}
                {!visibleAgents.length && <p className="section-empty">{t("暂无智能体", "No agents")}</p>}
              </Section>}
            </div>}
          </NodeActions>
          {manageable && probeOpen && <ProbeAgentsDialog key={"probe-"+node.node_id} node={node} lang={lang} readOnly={state.offline} localScan={localScan} close={()=>setProbeOpen(false)} scan={localScan?options=>desktop!.probeLocalAgents!(options):()=>api.probeNodeAgents(node.node_id)} save={(engine,enabled)=>mutate({type:"node.agent.enable",node_id:node.node_id,engine,enabled})}/>}
          {!modernCloud && agentDraft && (
            <AgentConfigDialog
              key={agentDraft.agent_id}
              agent={agentDraft}
              lang={lang}
              close={() => setAgentDraft(null)}
              loadModels={api.managedModels}
              managed={isBuiltinAgent(node,agentDraft)}
              probe={node.agent_probes?.find(p=>p.engine===agentDraft.kind)}
              initialCatalog={catalog}
              save={agent=>mutate({type:"node.agent.save",node_id:node.node_id,agent})}
            />
          )}
          {!modernCloud&&resetAgent&&<ResetCardsDialog key={resetAgent.agent_id} nodeId={node.node_id} agentId={resetAgent.record_id||resetAgent.agent_id} lang={lang} close={()=>setResetAgent(null)} onQuota={quota=>setResetQuota({agentId:resetAgent.agent_id,quota,agents:node.agents})}/>}
          {node.type!=="cloud" && agentDelete && (
            <Modal title={t("删除智能体", "Delete agent")} closeLabel={t("关闭", "Close")} close={() => setAgentDelete(null)}>
              <p>{t("移除","Remove")} {agentDelete.name || agentDelete.kind}{t(" 的登记？"," from this device?")}</p>
              <DialogActions>
                <button
                  className="secondary"
                  onClick={() => setAgentDelete(null)}
                >
                  {t("取消", "Cancel")}
                </button>
                <button
                  className="danger"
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
          {renaming&&<RenameDeviceDialog node={node} lang={lang} close={()=>setRenaming(false)} save={(alias,onError)=>mutate({type:"node.rename",node_id:node.node_id,alias},onError)}/>}
          {nodeDelete && (
            <Modal title={t("删除设备","Delete device")} closeLabel={t("关闭","Close")} close={() => setNodeDelete(false)}>
              <p>
                {t(`确认删除 ${nodeDisplayName(node,lang)}？设备本地文件不受影响，再次登录将作为新设备加入。`,`Delete ${nodeDisplayName(node,lang)}? Local files will not be affected. The device will join as a new device when it signs in again.`)}
              </p>
              <DialogActions>
                <button
                  className="secondary"
                  onClick={() => setNodeDelete(false)}
                >
                  {t("取消","Cancel")}
                </button>
                <button
                  className="danger"
                  onClick={async () => {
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
        </div>
      </div>
    </div>
  );
}

function RenameDeviceDialog({node,lang,close,save}:{
  node:Node;lang:"zh"|"en";close:()=>void;save:(alias:string,onError:(message:string)=>void)=>Promise<boolean>;
}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const [alias,setAlias]=useState(node.alias||"");
  const [saving,setSaving]=useState(false);
  const [error,setError]=useState("");
  return <Modal title={t("修改设备名称","Rename device")} close={close} closeLabel={t("关闭","Close")} dismissible={!saving}
    onSubmit={async e=>{
      e.preventDefault();
      if(saving)return;
      const invalid=aliasValidationError(alias,lang);
      if(invalid){setError(invalid);return;}
      setSaving(true);setError("");
      try{
        if(await save(alias.trim(),setError))close();
      }catch(e){setError(cleanClientError(e,lang));}
      finally{setSaving(false);}
    }}>
    <input autoFocus type="text" aria-label={t("设备名称","Device name")} placeholder={node.name} value={alias}
      disabled={saving} onChange={e=>{setAlias(e.target.value);setError("");}}/>
    {error&&<p className="danger-text small" role="alert">{error}</p>}
    <DialogActions>
      <button className="secondary" type="button" disabled={saving} onClick={close}>{t("取消","Cancel")}</button>
      <button className="primary" disabled={saving}>{t("保存","Save")}</button>
    </DialogActions>
  </Modal>;
}

function AgentRow({agent,node,multipleAgents,catalog,lang,saving,edit,remove,setDefault,resetCards,resetDisabled}:{agent:Agent;node:Node;multipleAgents:boolean;catalog?:ManagedModelList;lang:"zh"|"en";saving:boolean;edit:()=>void;remove:()=>void;setDefault:()=>void;resetCards?:()=>void;resetDisabled?:boolean}){
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const anchor=useRef<HTMLButtonElement>(null);
  const [open,setOpen]=useState(false);
  const builtin=isBuiltinAgent(node,agent);
  const name=builtin?t("默认","Default"):agent.name||agent.kind[0].toUpperCase()+agent.kind.slice(1);
  const reason=!node.online?t("设备离线","Device offline"):!agent.enabled?t("未启用","Disabled"):agent.runnable===false?t("不可用","Unavailable"):agent.ready===false||agent.auth_status==="unauthenticated"?(agent.auth_status==="unauthenticated"?t("尚未登录","Sign-in required"):t("尚未就绪","Not ready")):undefined;
  const capabilities=builtin?catalog:probeCatalog(node.agent_probes?.find(p=>p.engine===agent.kind));
  const config=effectiveConfig(agent,capabilities||{data:[]});
  const knownModel=capabilities?.data.some(model=>model.id===config.model);
  const current=node.default_worker_engine===agent.kind||(!node.default_worker_engine&&builtin);
  const close=()=>setOpen(false);
  const model = config.model ? config.model+((knownModel||agent.thinking)?" · "+thinkingLabel(knownModel?config.thinking:agent.thinking||"off",lang):"") : "";
  return <div className="agent-compact-row">
    <div className="agent-card-header">
      <div className="agent-card-info">
        <div className="agent-name-line"><strong className="agent-name" title={name}>{name}</strong>{model&&<small className="agent-model-line" title={model}>{model}</small>}{current&&multipleAgents&&<span className="linear-pill agent-default-pill">{t("默认执行","Default")}</span>}{reason&&<span className="linear-pill agent-status-pill" role="status">{reason}</span>}</div>
      </div>
      <button type="button" ref={anchor} className="icon-button agent-more" aria-label={name+" · "+t("更多","More")} aria-expanded={open} aria-haspopup="true" onClick={()=>setOpen(value=>!value)}><Ellipsis size={18}/></button>
    </div>
    <AgentQuotaLine agent={agent} lang={lang}/>
  {open&&<Popover className="agent-menu" anchor={anchor} label={name+" · "+t("操作","Actions")} close={close} placement="below">
    <button onClick={()=>{close();edit();}}>{t("模型设置","Model")}</button>
    {resetCards&&<button disabled={resetDisabled} title={resetDisabled?t("Codex 暂不可用","Codex is unavailable"):undefined} onClick={()=>{close();resetCards();}}>{t("重置卡","Reset cards")}</button>}
    {multipleAgents&&!current&&agent.enabled&&!reason&&<button disabled={saving} onClick={()=>{close();setDefault();}}>{t("设为默认","Set as default")}</button>}
    {node.type!=="cloud"&&!builtin&&<button className="danger" onClick={()=>{close();remove();}}>{t("删除","Delete")}</button>}
  </Popover>}</div>;
}

export function AgentConfigDialog({agent,lang,close,loadModels,save,managed=agent.is_builtin===true||agent.kind==="builtin_pi",probe,initialCatalog}:{
 agent:Agent;lang:"zh"|"en";close:()=>void;loadModels:(signal?:AbortSignal)=>Promise<ManagedModelList>;save:(agent:Agent)=>Promise<boolean>;managed?:boolean;probe?:AgentCapability;initialCatalog?:ManagedModelList;
}) {
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const [catalog,setCatalog]=useState<ManagedModelList|undefined>(managed?initialCatalog:probeCatalog(probe));
 const [draft,setDraft]=useState(()=>({model:agent.model||"",thinking:agent.thinking||""}));
 const [failed,setFailed]=useState(false),[saving,setSaving]=useState(false);
 useEffect(()=>{if(!managed)return;const control=new AbortController();void loadModels(control.signal).then(value=>{if(!control.signal.aborted)setCatalog(value);}).catch(()=>{if(!control.signal.aborted)setFailed(true);});return()=>control.abort();},[managed,loadModels]);
 const config=effectiveConfig(draft,catalog||{data:[]});
 const available=Boolean(catalog?.data.some(m=>m.id===config.model));
 const levels=config.levels.length?config.levels:["off"];
 return <Modal className="agent-model-modal" title={t("模型设置","Model")} close={close} closeLabel={t("关闭","Close")} onSubmit={async e=>{e.preventDefault();if(saving||!available)return;setSaving(true);try{if(await save({...agent,model:config.model,thinking:config.thinking}))close();}finally{setSaving(false);}}}>
  <Field label={t("模型","Model")}>
    <select aria-label={t("模型","Model")} value={config.model} disabled={!catalog?.data.length} onChange={e=>{const next=effectiveConfig({model:e.target.value,thinking:config.thinking},catalog!);setDraft({model:next.model,thinking:next.thinking});}}>
      {config.model&&!available&&<option value={config.model} disabled>{config.model}</option>}
      {catalog?.data.map(m=><option key={m.id} value={m.id}>{m.name||m.id}</option>)}
    </select>
  </Field>
  <Field label={t("思考","Thinking")}><select aria-label={t("思考","Thinking")} disabled={!available||levels.length===1} value={config.thinking} onChange={e=>setDraft({model:config.model,thinking:e.target.value})}>{levels.map(level=><option key={level} value={level}>{thinkingLabel(level,lang)}</option>)}</select></Field>
  {!catalog?<p className="muted small">{failed?t("暂时无法加载模型列表","Model catalog unavailable"):t("正在加载…","Loading…")}</p>:!catalog.data.length&&<p className="section-empty">{t("暂无可用模型","No models available")}</p>}
  <DialogActions><button type="button" className="secondary" onClick={close}>{t("取消","Cancel")}</button><button className="primary" disabled={saving||!available}>{t("保存","Save")}</button></DialogActions>
 </Modal>;
}

export function ProbeAgentsDialog({node,lang,close,scan,save,readOnly=false,localScan=false}:{node:Node;lang:"zh"|"en";close:()=>void;scan:(options?:{localOnly?:boolean})=>Promise<AgentCapability[]>;save:(engine:AgentKind,enabled:boolean)=>Promise<boolean>;readOnly?:boolean;localScan?:boolean}) {
 const t=(zh:string,en:string)=>lang==="zh"?zh:en;
 const [rows,setRows]=useState<AgentCapability[]>(node.agent_probes||[]),[scanning,setScanning]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [enabled,setEnabled]=useState<Record<string,boolean>>(()=>Object.fromEntries(node.agents.map(agent=>[agent.kind,agent.enabled])));
 useEffect(()=>setEnabled(Object.fromEntries(node.agents.map(agent=>[agent.kind,agent.enabled]))),[node.agents]);
 useEffect(()=>{if(!localScan)setRows(node.agent_probes||[]);},[node.agent_probes,localScan]);
 const canScan=node.online&&!readOnly;
 const scanRevision=useRef(0);
 const rescan=async()=>{
  if(!canScan)return;
  const revision=++scanRevision.current;
  const current=()=>revision===scanRevision.current;
  setScanning(true);setError("");
  try{
   const local=await (localScan?scan({localOnly:true}):scan());
   if(!current())return;
   setRows(local);setScanning(false);
  }catch{
   if(current()){setScanning(false);setError(t("扫描失败，请重试。","Scan failed. Try again."));}
   return;
  }
  if(!localScan)return;
  // Only enrich the usable local result. An online scan may fail or return
  // incomplete data; it must not erase installation and readiness facts.
  try{
   const remote=await scan({localOnly:false});
   if(!current())return;
   setRows(previous=>[
    ...previous.map(row=>{
     const update=remote.find(candidate=>candidate.engine===row.engine);
     return update?{...row,version:update.version||row.version,models:update.models?.length?update.models:row.models,
      default_model:update.default_model||row.default_model,default_thinking:update.default_thinking||row.default_thinking}:row;
    }),
    ...remote.filter(row=>!previous.some(local=>local.engine===row.engine)),
   ]);
  }catch{/* Keep the local list usable while the network is unavailable. */}
 };
 // Remote devices already report their discovery results through workspace
 // updates. Only the native fast scan runs automatically on opening.
 useEffect(()=>{if(localScan)void rescan();return()=>{scanRevision.current++;};},[]);
 return <Modal title={t("管理智能体","Manage agents")} close={close} closeLabel={t("关闭","Close")} className="manage-agents-modal">
  <div className="manage-agent-list">{supportedAgents.map(({engine,name})=>{
   const row=rows.find(p=>p.engine===engine);
   const available=row?.status==="available"||row?.available===true||(row?.status===undefined&&row?.runnable===true);
   const installed=available||row?.status==="unavailable"||(row?.status===undefined&&row?.found===true);
   const checked=!!enabled[engine];
   const builtin=node.agents.some(agent=>agent.kind===engine&&isBuiltinAgent(node,agent));
   const showSwitch=installed||(checked&&!builtin);
   const status=available?t("可用","Available"):installed?(engine==="pi"?t("不可用","Unavailable"):t("需登录","Sign in required")):row?t("未安装","Not installed"):t("未扫描","Not scanned");
   return <div className="manage-agent-row" key={engine}><div><strong>{name}</strong>{showSwitch&&<span className="linear-pill">{status}</span>}{available&&row?.version&&<small className="muted manage-agent-version">{row.version}</small>}{available&&!!row?.models?.length&&<small className="muted manage-agent-models" title={row.models.map(model=>model.name||model.id).join(" · ")}>{t(`${row.models.length} 个模型`,row.models.length===1?"1 model":`${row.models.length} models`)}</small>}</div>
    {showSwitch?<Toggle label={name} checked={checked} disabled={builtin||scanning||busy||readOnly||(!checked&&(!node.online||!available))} onChange={async value=>{setBusy(true);setError("");try{if(await save(engine,value))setEnabled(old=>({...old,[engine]:value}));else setError(t("更新失败，请重试。","Update failed. Try again."));}catch{setError(t("更新失败，请重试。","Update failed. Try again."));}finally{setBusy(false);}}}/>:<span className="muted small">{!row&&scanning?t("扫描中…","Scanning…"):status}</span>}
   </div>;
  })}</div>{error&&<p role="alert" className="danger-text small">{error}</p>}
  {!canScan&&<p className="muted small">{!node.online?t("设备离线，上线后可重新扫描或启用。","Device is offline. Rescan or enable agents when it is online."):t("网络暂不可用，请在连接恢复后重试。","Network unavailable. Try again when connected.")}</p>}
  <DialogActions><button type="button" className="secondary" disabled={!canScan||scanning||busy} onClick={()=>void rescan()}>{scanning?t("扫描中…","Scanning…"):t("重新扫描","Rescan")}</button><button type="button" className="primary" disabled={busy} onClick={close}>{t("完成","Done")}</button></DialogActions>
 </Modal>;
}
