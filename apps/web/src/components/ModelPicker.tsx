import {createContext, useContext, useLayoutEffect, useRef, useState} from "react";
import {ChevronRight,Zap} from "lucide-react";
import {deviceEngineNames,levelLabel} from "../api/agentModels";
import {matchesOption,type HostSnapshot,type ModelOption,type ModelSelection,type EffectiveModel} from "../api/hostSnapshot";
import {api} from "../api";
import {authGeneration} from "../api/auth";
import {RefreshHostContext} from "./HostRoute";
import type {Lang} from "../preferences";
import {Modal} from "./overlays";
import {canRegisterModels,validModelId,validProviderName} from "../api/hostCommands";
import {engineMark,modelBrand,ServiceMark} from "./ServiceMark";
import "./model-picker.css";

type Device = HostSnapshot["nodes"][number];
type Pai = HostSnapshot["bots"][number];
type Target = "chat" | "worker";
type DeviceSave = (target:Target,value:ModelSelection,signal:AbortSignal)=>Promise<void>;
type PaiSave = (value:ModelSelection,signal:AbortSignal)=>Promise<void>;

// Provide only authorized writers, scoped to the signed-in account and confirmed revision.
// Resolve after readback. Reject conflicts without replacing the confirmed value.
export const ModelWriters = createContext<{
  scope:string;
  device?:(node:Device)=>DeviceSave | undefined;
  pai?:(node:Device,bot:Pai)=>PaiSave | undefined;
} | null>(null);

type Common = Pick<Device,"default_chat_model"|"model_catalog"|"online"> & {device_type?:string; managed_models?:boolean; lang:Lang; scope:string; pending?:boolean; host_revision?:string|null};
type DeviceProps = Common & {capabilities?:Device["capabilities"];effective_chat_model?:EffectiveModel; effective_worker_model?:EffectiveModel} & Pick<Device,"default_worker_model"> & {onSave?:DeviceSave};

export function modelWriters(scope:string,refresh:()=>Promise<unknown>) {
  const commands=api.hostCommands;
  if(!commands)return null;
  const confirm=async (save:Promise<void>,signal:AbortSignal)=>{
    try { await save; } finally { if(!signal.aborted)await refresh(); }
  };
  return {
    scope,
    device:(node:Device):DeviceSave|undefined=>["desktop","server"].includes(node.device_type) ?
      (target,value,signal)=>confirm(commands.deviceModel(node,target,value,signal),signal) : undefined,
    pai:(node:Device,bot:Pai):PaiSave|undefined=>node.managed_models && node.capabilities.configure_chat &&
      api.hosts?.snapshot?.onboarding.extensions.node_detail ?
      (value,signal)=>confirm(commands.chooseModel(bot,node.host_revision!,value,signal),signal) : undefined,
  };
}

export function HostModels({node,bot,lang,pending}:{node:Device;bot?:Pai;lang:Lang;pending?:boolean}) {
  const writers=useContext(ModelWriters);
  const refresh=useContext(RefreshHostContext);
  const scope=JSON.stringify([authGeneration(),writers?.scope,node.node_id,node.device_type,bot?.id,bot?.host_epoch]);
  const canEdit=node.owned && node.host_revision && node.online;
  if (bot) {
    const commands=api.hostCommands;
    const save:PaiSave | undefined=node.device_type==="cloud" ? writers?.pai?.(node,bot) :
      node.capabilities.chat && node.capabilities.configure_chat && commands && refresh ? async (value,signal)=>{
        try {
          await commands.chooseModel(bot,node.host_revision!,value,signal);
        } finally {
          if(!signal.aborted)await refresh();
        }
      } : undefined;
    const chat=bot.chat_model;
    const inherits=!chat || (node.model_catalog && !option(chat,node.model_catalog)?.supports_chat);
    return <ModelRow {...node} scope={scope} lang={lang} target="pai" pending={pending}
      value={inherits ? node.default_chat_model : chat} effective={bot.effective_chat_model ?? (inherits ? node.effective_chat_model : undefined)}
      onSave={canEdit && bot.availability!=="moving" ? save : undefined}/>;
  }
  return <>
    <DeviceModels {...node} scope={scope} lang={lang} pending={pending} onSave={canEdit ? writers?.device?.(node) : undefined}/>
    {node.device_type==="desktop" && canRegisterModels(node) && refresh && api.hostCommands?.registerModel && node.agents.some(a=>a.enabled) &&
      <Registration key={scope} node={node} lang={lang} pending={pending} refresh={refresh}/>}
  </>;
}

export function DeviceModels({onSave,default_worker_model,capabilities,...props}:DeviceProps) {
  return <div className="device-models">
    {(["chat","worker"] as const).map(target=><ModelRow key={target} {...props} target={target}
      effective={target==="chat" ? props.effective_chat_model : props.effective_worker_model}
      value={target==="chat" ? props.default_chat_model : default_worker_model}
      onSave={capabilities && !(target==="chat" || props.device_type==="cloud" ? capabilities.configure_chat : capabilities.configure_agents) ? undefined :
        onSave && ((value,signal)=>onSave(target,value,signal))}/>)}
  </div>;
}

type RowProps = Common & {target:Target|"pai";effective?:EffectiveModel;value?:ModelSelection|null;onSave?:PaiSave};
function agentName(id:string|undefined,lang:Lang) {
  if(id==="pi-agent")return "Pi";
  return id && Object.hasOwn(deviceEngineNames,id) ? deviceEngineNames[id as keyof typeof deviceEngineNames] :
    id || (lang==="zh"?"未知":"Unknown");
}
const source=(m:Pick<ModelSelection,"engine"|"provider">)=>JSON.stringify([m.engine,m.provider]);
function channelProps(m:Pick<ModelSelection,"engine">,physical:boolean,lang:Lang,name:string) {
  if(!physical)return {};
  const title=agentName(m.engine,lang)+" · "+name;
  return {"data-mark":engineMark(m.engine),title,"aria-label":title};
}
function option(value:ModelSelection,options:ModelOption[]) {
  return options.find(o=>o.provider===value.provider && o.engine===value.engine && o.model===value.model);
}
function concrete(value:ModelSelection,options:ModelOption[]):ModelSelection {
  const item=option(value,options);
  const {provider,engine,model,thinking,speed,permission}=value;
  return {provider,model,...(engine && {engine}),...(permission && {permission}),
    ...(thinking && item?.thinking_levels.length!==0 && {thinking}),
    ...((item?.speed_levels.length!==0 || speed && speed!=="standard") && {speed:speed || "standard"})};
}
export function modelParts(value:ModelSelection,lang:Lang,physical:boolean,item?:ModelOption,effective?:EffectiveModel,showSource=true) {
  const zh=lang==="zh";
  function level(key:string|undefined,levels:string[]|undefined,fixed:string) {
    if(levels?.length===0 && (fixed==="off" || !key || key===fixed))return levelLabel(fixed,lang);
    if(!key)return zh?"未知":"Unknown";
    if(levels && !levels.includes(key))return zh?"不可用":"Unavailable";
    return levelLabel(key,lang);
  }
  return {
    agent:showSource && physical ? agentName(value.engine,lang) : undefined,
    provider:showSource ? effective?.provider_label?.trim() || item?.provider_label.trim() || value.provider : undefined,
    name:effective?.model_label?.trim() || item?.model_label.trim() || value.model,
    thinking:level(value.thinking,item?.thinking_levels,"off"), speed:level(value.speed,item?.speed_levels,"standard")
  };
}

export function ModelValue({value,parts,item}:{value:ModelSelection;item?:ModelOption;parts:ReturnType<typeof modelParts>}) {
  return <span className="model-value">
    {parts.provider && <><span className="model-source">{parts.agent && <ServiceMark engine={value.engine}/>}{parts.provider}</span>{" · "}</>}
    <span className="model-name">{parts.name}</span>
    {" · "}<span className="model-levels">{parts.thinking} · {value.speed==="fast" && item?.speed_levels.includes("fast")!==false ?
      <Zap className="model-fast" size={14} fill="currentColor" aria-hidden/> : null}{parts.speed}</span>
  </span>;
}

function ModelRow(props:RowProps) {
  const {target,value,model_catalog,lang}=props;
  const scope=JSON.stringify([props.scope,props.device_type,props.managed_models]);
  const zh=lang==="zh",pai=target==="pai";
  const title=pai ? (zh?"对话模型":"Chat model") : target==="chat" ? (zh?"默认对话":"Default chat") : (zh?"默认执行":"Default execution");
  const physical=props.device_type==="desktop" || props.device_type==="server";
  const managed=props.device_type==="cloud" && props.managed_models===true;
  const catalog=model_catalog?.filter(m=>physical ? !!m.engine : managed && m.engine===undefined) ?? [];
  const identities=new Set(catalog.map(m=>JSON.stringify([m.engine,m.provider,m.model])));
  const options=identities.size===catalog.length ? catalog.filter(m=>target==="worker" ? m.supports_worker : m.supports_chat) : [];
  const current=props.effective ?? value;
  const item=current ? option(current,options) : undefined;
  const initial=current && (physical || current.engine===undefined) && (props.effective || item) ? concrete(current,options) : undefined;
  const parts=initial && modelParts(initial,lang,physical,item,props.effective,!pai);
  const shown=parts ? Object.values(parts).filter(Boolean).join(" · ")
    : pai && model_catalog && !options.length ? (zh?"没有可用模型":"No models available") : (zh?"未设置":"Not set");
  const [open,setOpen]=useState<{scope:string;version:string}>();
  const version=JSON.stringify([props.host_revision,value,initial,model_catalog]);
  useLayoutEffect(()=>setOpen(undefined),[scope]);
  return <>
    <button type="button" className="model-row" aria-haspopup="dialog" title={shown} aria-label={title+": "+shown}
      onClick={()=>setOpen({scope,version})}>
      <span>{title}</span>
      {initial && parts ? <ModelValue value={initial} parts={parts} item={item}/> : <span>{shown}</span>}
      <ChevronRight size={15} aria-hidden/>
    </button>
    {open?.scope===scope && <ModelEditor {...props} physical={physical} conflict={open.version!==version} options={options} title={title} value={initial} close={()=>setOpen(undefined)}/>}
  </>;
}

function ModelEditor({target,physical,effective,lang,online,conflict,pending:checking,title,options,model_catalog,value,close,onSave}:RowProps & {
  physical:boolean;conflict:boolean;options:ModelOption[];title:string;close:()=>void;
}) {
  const zh=lang==="zh";
  const [draft,select]=useState(value);
  const [busy,save]=useState(false);
  const [error,fail]=useState("");
  const pending=useRef<AbortController | null>(null);
  const first=useRef<HTMLSelectElement>(null);
  useLayoutEffect(()=>{first.current?.focus();return ()=>pending.current?.abort();},[]);
  const providers=new Map(options.map(m=>[source(m),m]));
  const models=draft ? options.filter(m=>source(m)===source(draft)) : [];
  const channel=draft && providers.get(source(draft));
  const model=draft && option(draft,models);
  const modes=physical && target==="worker" ? model?.permissions : undefined;
  const permission=draft?.permission ?? modes?.find(m=>m.default)?.key;
  const previous=draft && effective && source(draft)===source(effective) ? effective : undefined;
  const provider=channel?.provider_label || previous?.provider_label || draft?.provider || "";
  const choose=zh?"请选择":"Choose";
  const unavailable=zh?"不可用":"Unavailable";
  const status=busy ? "" : conflict ? (zh?"设置已变化，请重新打开。":"Settings changed. Reopen to review.") : !online ? (zh?"电脑离线":"Computer offline")
    : model_catalog===undefined ? (zh?"正在加载模型…":"Loading models…")
    : model_catalog===null ? (zh?"模型加载失败":"Could not load models")
    : draft?.speed && draft.speed!=="standard" && model && !model.speed_levels.includes(draft.speed)
      ? (zh?"当前速度不可用，请重新选择。":"Speed unavailable. Choose again.")
    : !options.length ? (zh?"没有可用模型":"No models available")
    : !onSave && !checking ? (zh?"暂时无法更改":"Changes unavailable") : "";
  const valid=!!draft && !!model && (!physical || !!draft.engine) && matchesOption(draft,model);
  const changed=!value || !!draft &&
    (draft.engine!==value.engine || draft.provider!==value.provider || draft.model!==value.model || draft.thinking!==value.thinking || draft.speed!==value.speed || draft.permission!==value.permission);
  const disabled=conflict || checking || busy || !online || !model_catalog || !onSave || !changed || !valid;
  return <Modal title={title} close={close} closeLabel={zh?"关闭":"Close"} dismissible={!busy}
    onSubmit={async event=>{
      event.preventDefault();
      if(disabled || !onSave || !draft || pending.current)return;
      const controller=new AbortController();
      pending.current=controller;
      fail("");
      save(true);
      try {
        await onSave(draft,controller.signal);
        if(!controller.signal.aborted)close();
      } catch(e) {
        if(!controller.signal.aborted) {
          const conflict=[409,412].includes((e as {status?:number})?.status ?? 0);
          if(conflict)select(value);
          fail(conflict ? (zh?"设置已变化，请重新选择。":"Settings changed. Choose again.")
            : (zh?"未能保存更改，请重试。":"Could not save changes. Try again."));
          pending.current=null;
          save(false);
        }
      }
    }} footer={<button className="primary" type="submit" disabled={disabled}>{busy ? (zh?"保存中…":"Saving…") : (zh?"保存":"Save")}</button>}>
    <fieldset className="host-creation model-fields" disabled={busy || !online || !model_catalog} onChange={()=>fail("")}>
      {!!options.length && <>
      <label>{physical ? (zh?"渠道":"Channel") : (zh?"供应商":"Provider")}
        <select ref={first} className="brand-select" value={draft ? source(draft) : ""}
          {...(draft && channelProps(draft,physical,lang,provider))}
          onChange={e=>{
            const m=providers.get(e.target.value);
            if(m)select({provider:m.provider,...(m.engine && {engine:m.engine}),model:""});
          }}>
          <option disabled value="">{choose}</option>
          {draft && !channel && <option disabled value={source(draft)}>{provider} · {unavailable}</option>}
          {[...providers].map(([id,m])=><option key={id} value={id}
            {...channelProps(m,physical,lang,m.provider_label || m.provider)}>{m.provider_label || m.provider}</option>)}
        </select>
      </label>
      <label>{zh?"模型":"Model"}
        <select className="brand-select" data-mark={model && modelBrand(model)} disabled={!models.length} value={draft?.model ?? ""} onChange={e=>draft && select({provider:draft.provider,...(draft.engine && {engine:draft.engine}),model:e.target.value,...(draft.permission && {permission:draft.permission}),...(models.find(m=>m.model===e.target.value)?.speed_levels.includes("fast") && {speed:"standard"})})}>
          <option value="" disabled>{choose}</option>
          {draft?.model && !model && <option disabled value={draft.model}>{previous?.model_label || draft.model} · {unavailable}</option>}
          {models.map(m=><option key={m.model} value={m.model} data-mark={modelBrand(m)}>{m.model_label || m.model}</option>)}
        </select>
      </label>
      </>}
      {draft && model && <Levels lang={lang} model={model} draft={draft} select={select}/>}
      {draft && !!modes?.length && <label>{zh?"权限":"Permissions"}
        <select value={permission ?? ""} onChange={e=>select({...draft,permission:e.target.value})}>
          {!modes.some(m=>m.key===permission) && <option disabled value={permission ?? ""}>{unavailable}</option>}
          {modes.map(m=><option key={m.key} value={m.key}>{zh?m.label:m.label_en}</option>)}
        </select>
      </label>}
      {(error || status) && <p role="status">{error || status}</p>}
    </fieldset>
  </Modal>;
}

function Levels({lang,model,draft,select}:{lang:Lang;model:ModelOption;draft:ModelSelection;select:(m:ModelSelection)=>void}) {
  const zh=lang==="zh",choose=zh?"请选择":"Choose",unavailable=zh?"不可用":"Unavailable";
  return (["thinking","speed"] as const).map(k=>{
    const levels=k==="thinking" ? model.thinking_levels : model.speed_levels;
    if(k==="speed" && !levels.length && draft.speed)return <button key={k} type="button"
      onClick={()=>select({...draft,speed:undefined})}>{zh?"改用标准":"Use standard speed"}</button>;
    if(!levels.length)return <div className="model-fixed" key={k}>
      {k==="thinking" ? (zh?"思考强度":"Thinking") : (zh?"速度":"Speed")}
      <span>{levelLabel(k==="thinking"?"off":"standard",lang)}</span>
    </div>;
    const level=draft[k];
    const fast=k==="speed" && level==="fast" && levels.includes(level);
    return <label key={k}>{k==="thinking" ? (zh?"思考强度":"Thinking") : (zh?"速度":"Speed")}
      <span className="level-field">
        {fast && <Zap className="model-fast" size={16} fill="currentColor" aria-hidden/>}
        <select className={k==="speed" ? "brand-select" : undefined} value={level ?? ""} onChange={e=>select({...draft,[k]:e.target.value})}>
          <option value="" disabled>{choose}</option>
          {level && !levels.includes(level) && <option disabled value={level}>{levelLabel(level,lang)} · {unavailable}</option>}
          {levels.map(v=><option key={v} value={v}>{levelLabel(v,lang)}</option>)}
        </select>
      </span>
      {k==="speed" && levels.includes("fast") && <small>{zh?"快速模式会加快用量／额度消耗":"Fast mode uses quota faster"}</small>}
    </label>;
  });
}

const registrationErrors:Record<string,[string,string]>={
  HOST_MODEL_UNSUPPORTED:["这台电脑暂不支持登记模型","This computer doesn’t support model registration"],
  HOST_MODEL_UNAVAILABLE:["渠道、模型或档位不可用","Channel, model or level unavailable"],
  HOST_FORBIDDEN:["没有登记权限","You don’t have permission to register models"],
  HOST_NOT_FOUND:["找不到这台电脑","Computer not found"],
  HOST_MANAGED:["托管设备不支持登记","Managed devices don’t support registration"],
  PAI_HOST_OFFLINE:["电脑已离线","Computer offline"],
  INVALID_INPUT:["请检查渠道名称、来源键和模型 ID","Check the channel name, provider key and model ID"],
};

function Registration({node,lang,pending,refresh}:{node:Device;lang:Lang;pending?:boolean;refresh:()=>Promise<void>}) {
  const zh=lang==="zh";
  const [open,show]=useState(false);
  const title=zh?"添加或重命名模型渠道":"Add or rename a model channel";
  return <>
    <button className="text-button model-register" disabled={pending} onClick={()=>show(true)}>{title}</button>
    {open && <RegisterEditor node={node} lang={lang} pending={pending} refresh={refresh} title={title} close={()=>show(false)}/>}
  </>;
}

function RegisterEditor({node,lang,pending,refresh,title,close}:{
  node:Device;lang:Lang;pending?:boolean;refresh:()=>Promise<void>;title:string;close:()=>void;
}) {
  const zh=lang==="zh";
  const [original]=useState(node);
  const [receipt,confirm]=useState<ModelOption>();
  const [choice,choose]=useState("");
  const [draft,set]=useState<ModelSelection>({provider:"",model:""});
  const [name,rename]=useState("");
  const [error,fail]=useState("");
  const [busy,saving]=useState(false);
  const request=useRef<AbortController|null>(null);
  useLayoutEffect(()=>()=>request.current?.abort(),[]);
  const agents=node.agents.filter(a=>a.enabled);
  const catalog=node.model_catalog ?? [];
  const channels=new Map<string,{engine:string;provider:string;name:string}>();
  for(const {engine} of agents){
    channels.set(JSON.stringify([engine]),{engine,provider:"",name:zh?"新渠道":"New channel"});
    for(const m of catalog)if(m.engine===engine && m.custom_provider)
      channels.set(source(m),{engine,provider:m.provider,name:m.provider_label || m.provider});
  }
  const channel=channels.get(choice);
  const models=catalog.filter(m=>source(m)===source(draft));
  const item=option(draft,models);
  const blocked=models.some(m=>!m.custom_provider);
  const stale=node.host_revision!==original.host_revision || JSON.stringify(node.model_catalog)!==JSON.stringify(original.model_catalog);
  const disabled=busy || pending || stale || !channel || blocked || !validProviderName(name) ||
    !validModelId(draft.provider) || draft.provider.includes("/") || !validModelId(draft.model) ||
    !!item && !matchesOption(draft,item);
  function edit(engine:string,provider:string,model:string) {
    const value={engine,provider,model},m=option(value,catalog);
    set({...value,...(m?.thinking && m.thinking_levels.includes(m.thinking) && {thinking:m.thinking}),
      ...(m?.speed_levels.includes("fast") && {speed:"standard"})});
  }
  if(receipt) {
    const parts=modelParts(receipt,lang,true,receipt);
    return <Modal title={zh?"已登记":"Registered"} close={close} closeLabel={zh?"关闭":"Close"}>
      <div {...channelProps(receipt,true,lang,Object.values(parts).slice(1).join(" · "))}>
        <ModelValue value={receipt} parts={parts} item={receipt}/>
      </div>
    </Modal>;
  }
  return <Modal title={title} close={close} closeLabel={zh?"关闭":"Close"} dismissible={!busy}
    onSubmit={async event=>{
      event.preventDefault();
      if(disabled || request.current || !api.hostCommands)return;
      const controller=new AbortController();
      request.current=controller;
      fail("");
      saving(true);
      try {
        const saved=await api.hostCommands.registerModel(node,{...draft,provider_name:name.trim()},controller.signal);
        if(!controller.signal.aborted)await refresh();
        if(!controller.signal.aborted)confirm(saved);
      } catch(e) {
        if(controller.signal.aborted)return;
        const code=(e as {code?:string})?.code;
        fail(code && Object.hasOwn(registrationErrors,code) ? registrationErrors[code][zh?0:1] :
          zh?"未能确认登记，请重试。":"Couldn’t confirm registration. Try again.");
        request.current=null;
        saving(false);
      }
    }} footer={<button className="primary" type="submit" disabled={disabled}>{busy ? (zh?"保存中…":"Saving…") : (zh?"保存":"Save")}</button>}>
    <fieldset className="host-creation model-fields" disabled={busy || stale} onChange={()=>fail("")}>
      <label>{zh?"渠道":"Channel"}
        <select className="brand-select" value={choice} {...(channel && channelProps(channel,true,lang,channel.name))}
          onChange={e=>{
            const next=channels.get(e.target.value)!;
            choose(e.target.value);
            rename(next.provider ? next.name : "");
            edit(next.engine,next.provider,"");
          }}>
          <option disabled value="">{zh?"请选择":"Choose"}</option>
          {[...channels].map(([key,m])=><option key={key} value={key} {...channelProps(m,true,lang,m.name)}>{m.name}</option>)}
        </select>
      </label>
      {channel && <>
        {!channel.provider && <label>{zh?"来源键":"Provider key"}
          <input name="provider" autoComplete="off" value={draft.provider} onChange={e=>edit(channel.engine,e.target.value,"")}/>
        </label>}
        <label>{zh?"渠道名称":"Channel name"}
          <input name="provider_name" autoComplete="off" value={name} onChange={e=>rename(e.target.value)}/>
        </label>
        <label>{zh?"模型 ID":"Model ID"}
          <input name="model" autoComplete="off" value={draft.model} list="channel-models" onChange={e=>edit(channel.engine,draft.provider,e.target.value)}/>
          <datalist id="channel-models">{models.map(m=><option key={m.model} value={m.model}>{m.model_label}</option>)}</datalist>
        </label>
        {!blocked && item && <div className="registration-levels"><Levels lang={lang} model={item} draft={draft} select={set}/></div>}
      </>}
      {!busy && stale ? <p role="alert">{zh?"设置已变化，请重新打开。":"Settings changed. Reopen to review."}</p> :
        blocked ? <p role="alert">{zh?"此渠道不可修改":"This channel can’t be edited"}</p> :
        error && <p role="alert">{error}</p>}
    </fieldset>
  </Modal>;
}
