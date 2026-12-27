import {createContext, useContext, useLayoutEffect, useRef, useState} from "react";
import {ChevronRight,Zap} from "lucide-react";
import {deviceEngineNames,levelLabel,thinkingLabel} from "../api/agentModels";
import {matchesOption,type HostSnapshot,type ModelOption,type ModelSelection,type EffectiveModel} from "../api/hostSnapshot";
import {api} from "../api";
import {authGeneration} from "../api/auth";
import {RefreshHostContext} from "./HostRoute";
import type {Lang} from "../preferences";
import {Toggle} from "./ui";
import {Modal} from "./overlays";
import {canRegisterModels,validModelId,validProviderName} from "../api/hostCommands";
import {engineMark,modelBrand,ServiceMark} from "./ServiceMark";
import "./model-picker.css";

type Device = HostSnapshot["nodes"][number];
type Pai = HostSnapshot["bots"][number];
type Target = "chat" | "worker";
type DeviceSave = (target:Target,value:ModelSelection,signal:AbortSignal)=>Promise<void>;
type PaiSave = (value:ModelSelection|null,signal:AbortSignal)=>Promise<void>;

// Provide only authorized writers, scoped to the signed-in account and confirmed revision.
// Resolve after readback. Reject conflicts without replacing the confirmed value.
export const ModelWriters = createContext<{
  scope:string;
  device?:(node:Device)=>DeviceSave | undefined;
  pai?:(node:Device,bot:Pai)=>PaiSave | undefined;
} | null>(null);

type Common = Pick<Device,"default_chat_model"|"model_catalog"|"online"> & {device_type?:string; managed_models?:boolean; lang:Lang; scope:string; pending?:boolean; host_revision?:string|null};
type DeviceProps = Common & Pick<Device,"default_worker_model"> & {
  registration?:Registration;
  capabilities?:Device["capabilities"];
  effective_chat_model?:EffectiveModel;
  // Explicit null means the saved source no longer resolves, even if its name was reused.
  effective_worker_model?:EffectiveModel|null;
  onResetWorker?:(signal:AbortSignal)=>Promise<void>;
  default_worker_engine?:string|null;
  worker_selection_required?:boolean;
  onSave?:DeviceSave;
};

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
    const inherits=!chat && node.device_type!=="cloud";
    const writer=canEdit && bot.availability!=="moving" ? save : undefined;
    return <ModelRow {...node} scope={scope} lang={lang} target="pai" pending={pending}
      value={inherits && node.model_catalog?.length ? node.default_chat_model : chat}
      effective={bot.effective_chat_model ?? (inherits ? node.effective_chat_model : undefined)}
      onSave={writer} onReset={chat && writer ? signal=>writer(null,signal) : undefined}/>;
  }
  const registration = node.device_type==="desktop" && canRegisterModels(node) && refresh && api.hostCommands?.registerModel && node.agents.some(a=>a.enabled)
    ? {node,refresh} : undefined;
  return <DeviceModels {...node} scope={scope} lang={lang} pending={pending} registration={registration} onSave={canEdit ? writers?.device?.(node) : undefined}/>;
}

export function DeviceModels({onSave,onResetWorker,default_worker_model,default_worker_engine,worker_selection_required,capabilities,registration,...props}:DeviceProps) {
  const cloud=props.device_type==="cloud";
  const chat=onSave && (!capabilities || capabilities.configure_chat);
  const worker=onSave && (!capabilities || (cloud ? capabilities.configure_chat : capabilities.configure_agents));
  return <div className="device-models">
    {!cloud && <ModelRow {...props} target="chat" value={props.default_chat_model} effective={props.effective_chat_model}
      onSave={chat ? (value,signal)=>onSave("chat",value,signal) : undefined}/>}
    <ModelRow {...props} target="worker" registration={registration} value={default_worker_model} effective={props.effective_worker_model}
      selectedEngine={cloud ? null : default_worker_engine} needsSelection={worker_selection_required}
      onReset={worker && default_worker_model ? onResetWorker : undefined}
      onSave={worker ? (value,signal)=>onSave("worker",value,signal) : undefined}/>
  </div>;
}

type RowProps = Common & {
  registration?:Registration;
  target:Target|"pai";
  effective?:EffectiveModel|null;
  value?:ModelSelection|null;
  selectedEngine?:string|null;
  needsSelection?:boolean;
  onSave?:(value:ModelSelection,signal:AbortSignal)=>Promise<void>;
  onReset?:(signal:AbortSignal)=>Promise<void>;
};
function agentName(id:string|undefined,lang:Lang) {
  if(id==="pi-agent")return "Pi";
  return id && Object.hasOwn(deviceEngineNames,id) ? deviceEngineNames[id as keyof typeof deviceEngineNames] :
    id || (lang==="zh"?"未知":"Unknown");
}
const source=(m:Pick<ModelSelection,"engine"|"provider">)=>JSON.stringify([m.engine,m.provider]);
function option(value:ModelSelection,options:ModelOption[]) {
  return options.find(o=>o.provider===value.provider && o.engine===value.engine && o.model===value.model);
}
function concrete(value:ModelSelection,options:ModelOption[]):ModelSelection {
  const item=option(value,options);
  const {provider,engine,model,thinking,speed,permission}=value;
  return {provider,model,...(engine && {engine}),...(permission && {permission}),
    ...(thinking && (thinking!=="off" || item?.thinking_levels.length!==0) && {thinking}),
    ...((item?.speed_levels.length!==0 || speed && speed!=="standard") && {speed:speed || "standard"})};
}
const agentOf=(m:ModelOption)=>m.engine ?? m.agent;
const identity=(m:ModelSelection)=>JSON.stringify([m.engine,m.provider,m.model]);
export function modelParts(value:ModelSelection,lang:Lang,item?:ModelOption,effective?:EffectiveModel,options:ModelOption[]=[]) {
  const engine=item ? agentOf(item) : value.engine;
  const name=effective?.model_label?.trim() || item?.model_label.trim() || value.model;
  const ambiguous=options.some(m=>agentOf(m)===engine && m.provider!==value.provider && (m.model_label.trim() || m.model)===name);
  return {
    agent:engine && agentName(engine,lang),name,
    provider:ambiguous ? item?.provider_label.trim() || effective?.provider_label || value.provider : undefined,
    thinking:value.thinking && value.thinking!==item?.thinking && item?.thinking_levels.includes(value.thinking) ? thinkingLabel(value.thinking,lang) : undefined,
    speed:value.speed==="fast" && item?.speed_levels.includes("fast")!==false ? levelLabel("fast",lang) : undefined
  };
}

export function ModelValue({value,parts,item,unavailable}:{value:ModelSelection;item?:ModelOption;parts:ReturnType<typeof modelParts>;unavailable?:string}) {
  return <span className="model-value">
    {parts.agent && <ServiceMark engine={item ? agentOf(item) : value.engine}/>}
    <span className="model-name">{parts.name}</span>
    {parts.provider && <small className="model-source">{parts.provider}</small>}
    {parts.thinking && <small>{parts.thinking}</small>}
    {parts.speed && <Zap className="model-fast" size={14} fill="currentColor" aria-hidden/>}
    {unavailable && <small>{unavailable}</small>}
  </span>;
}

function ModelRow(props:RowProps) {
  const {target,value,model_catalog,lang}=props;
  const scope=JSON.stringify([props.scope,props.device_type,props.managed_models]);
  const zh=lang==="zh",pai=target==="pai";
  const title=pai ? (zh?"对话模型":"Chat model") : target==="chat" ? (zh?"默认对话":"Default chat") : (zh?"默认执行":"Default execution");
  const physical=props.device_type==="desktop" || props.device_type==="server";
  const managed=props.device_type==="cloud" && props.managed_models===true;
  const catalog=model_catalog?.filter(m=>physical ? !!m.engine : managed && !m.engine && !!m.agent) ?? [];
  const identities=new Set(catalog.map(identity));
  const options=identities.size===catalog.length ? catalog.filter(m=>target==="worker" ? m.supports_worker : m.supports_chat) : [];
  const current=props.effective ?? value;
  const item=current ? option(current,options) : undefined;
  const initial=current && (physical || managed && !current.engine) ? concrete(current,options) : undefined;
  const unavailable=zh?"不可用":"Unavailable";
  const missing=props.effective===null || initial && model_catalog && !props.effective && (!item ||
    initial.thinking && !item.thinking_levels.includes(initial.thinking) ||
    initial.permission && !item.permissions?.some(p=>p.key===initial.permission) ||
    initial.speed==="fast" && !item.speed_levels.includes("fast"));
  const parts=initial && modelParts(initial,lang,item,props.effective ?? undefined,options);
  const engine=props.selectedEngine;
  const shown=parts ? [...Object.values(parts),missing && unavailable].filter(Boolean).join(" · ")
    : engine ? [agentName(engine,lang),model_catalog && !options.some(m=>m.engine===engine) && unavailable].filter(Boolean).join(" · ")
    : props.needsSelection ? (zh?"请选择":"Choose")
    : pai && model_catalog && !options.length ? (zh?"没有可用模型":"No models available") : (zh?"未设置":"Not set");
  const [open,setOpen]=useState<{scope:string;version:string;register?:boolean}>();
  const version=JSON.stringify([props.host_revision,value,initial,props.effective===null,engine,props.needsSelection,model_catalog]);
  useLayoutEffect(()=>setOpen(undefined),[scope]);
  useLayoutEffect(()=>{if(open?.register && !props.registration)setOpen(undefined);},[open,props.registration]);

  return <>
    <button type="button" className="model-row" aria-haspopup="dialog" title={shown} aria-label={title+": "+shown}
      onClick={()=>setOpen({scope,version})}>
      <span>{title}</span>
      {initial && parts ? <ModelValue value={initial} parts={parts} item={item} unavailable={missing ? unavailable : undefined}/> : <span>{shown}</span>}
      <ChevronRight size={15} aria-hidden/>
    </button>
    {open?.scope===scope && (open.register ? props.registration &&
      <RegisterEditor {...props.registration} lang={lang} pending={props.pending} title={channelTitle(lang)} close={()=>setOpen(undefined)}/> :
      <ModelEditor {...props} onRegister={props.registration && (()=>setOpen({...open,register:true}))}
        physical={physical} conflict={open.version!==version} options={options} title={title} value={props.effective===null ? undefined : initial} close={()=>setOpen(undefined)}/>)}
  </>;
}

const channelTitle=(lang:Lang)=>lang==="zh"?"添加或重命名模型渠道":"Add or rename a model channel";

function ModelEditor({onRegister,target,effective,physical,lang,online,conflict,pending:checking,title,options,model_catalog,value,close,onSave,onReset}:RowProps & {
  onRegister?:()=>void;physical:boolean;conflict:boolean;options:ModelOption[];title:string;close:()=>void;
}) {
  const zh=lang==="zh";
  const [reset,setReset]=useState(false);
  const resetLabel=physical ? (zh?"跟随设备默认":"Use device default") : (zh?"跟随平台默认":"Use platform default");
  const [draft,select]=useState(value);
  const [busy,save]=useState(false);
  const [error,fail]=useState("");
  const pending=useRef<AbortController | null>(null);
  const first=useRef<HTMLSelectElement>(null);
  useLayoutEffect(()=>{first.current?.focus();return ()=>pending.current?.abort();},[]);
  const agents=[...new Set(options.map(m=>agentOf(m)!))];
  const model=draft && option(draft,options);
  const [chosen,setAgent]=useState(model && agentOf(model));
  const models=options.filter(m=>agentOf(m)===chosen);
  const groups=new Map<string,ModelOption[]>();
  for(const m of models) {
    if(!groups.has(m.provider))groups.set(m.provider,[]);
    groups.get(m.provider)!.push(m);
  }
  const modes=target==="worker" ? model?.permissions : undefined;
  const permission=draft?.permission ?? (!value?.permission && value?.engine===draft?.engine ? modes?.find(m=>m.default)?.key : undefined);
  const renderModel=(m:ModelOption)=><option key={identity(m)} value={identity(m)} data-mark={modelBrand(m)}>{m.model_label || m.model}</option>;
  const choose=zh?"请选择":"Choose";
  const unavailable=zh?"不可用":"Unavailable";
  const status=busy ? "" : conflict ? (zh?"设置已变化，请重新打开。":"Settings changed. Reopen to review.") : !online ? (zh?"电脑离线":"Computer offline")
    : reset ? resetLabel
    : model_catalog===undefined ? (zh?"正在加载模型…":"Loading models…")
    : model_catalog===null ? (zh?"模型加载失败":"Could not load models")
    : effective===null && !draft ? (zh?"原来源不可用，请重新选择。":"Source unavailable. Choose again.")
    : draft && !model ? draft.model+" · "+(zh?"不可用，请重新选择。":"Unavailable. Choose again.")
    : draft?.speed && draft.speed!=="standard" && model && !model.speed_levels.includes(draft.speed)
      ? (zh?"当前速度不可用，请重新选择。":"Speed unavailable. Choose again.")
    : !options.length ? (zh?"没有可用模型":"No models available")
    : !onSave && !checking ? (zh?"暂时无法更改":"Changes unavailable") : "";
  const valid=!!draft && !!model && (!physical || !!draft.engine) && matchesOption(draft,model) &&
    (target==="worker" ? (!modes?.length || !!permission) && (!value?.permission || !!draft.permission) : !draft.permission);
  const changed=!value || !!draft &&
    (draft.engine!==value.engine || draft.provider!==value.provider || draft.model!==value.model || draft.thinking!==value.thinking || draft.speed!==value.speed || draft.permission!==value.permission);
  const disabled=conflict || checking || busy || !online || (reset ? !onReset : !model_catalog || !onSave || !changed || !valid);
  return <Modal title={title} close={close} closeLabel={zh?"关闭":"Close"} dismissible={!busy}
    onSubmit={async event=>{
      event.preventDefault();
      if(disabled || pending.current)return;
      const controller=new AbortController();
      pending.current=controller;
      fail("");
      save(true);
      try {
        if(reset && onReset)await onReset(controller.signal);
        else if(draft && onSave)await onSave(draft,controller.signal);
        else throw Error("Model unavailable");
        if(!controller.signal.aborted)close();
      } catch(e) {
        if(!controller.signal.aborted) {
          const conflict=[409,412].includes((e as {status?:number})?.status ?? 0);
          if(conflict) {
            setReset(false);
            const original=value && option(value,options);
            setAgent(original && agentOf(original));
            select(value);
          }
          fail(conflict ? (zh?"设置已变化，请重新选择。":"Settings changed. Choose again.")
            : (zh?"未能保存更改，请重试。":"Could not save changes. Try again."));
          pending.current=null;
          save(false);
        }
      }
    }} footer={<button className="primary" type="submit" disabled={disabled}>{busy ? (zh?"保存中…":"Saving…") : (zh?"保存":"Save")}</button>}>
    <fieldset className="host-creation model-fields" disabled={busy || !online} onChange={()=>fail("")}>
      {!reset && !!options.length && <>
      <label>{zh?"智能体":"Agent"}
        <select ref={first} className="brand-select" value={chosen ?? ""} data-mark={chosen && engineMark(chosen)}
          onChange={e=>{setAgent(e.target.value);select(undefined);}}>
          <option disabled value="">{choose}</option>
          {agents.map(id=><option key={id} value={id} data-mark={engineMark(id)}>{agentName(id,lang)}</option>)}
        </select>
      </label>
      <label>{zh?"模型":"Model"}
        <select className="brand-select" data-mark={model && modelBrand(model)} disabled={!models.length} value={model ? identity(model) : ""} onChange={e=>{
          const m=models.find(m=>identity(m)===e.target.value);
          if(!m || m===model)return;
          const prior=draft ?? value;
          select({provider:m.provider,model:m.model,...(m.engine && {engine:m.engine}),
            ...(m.thinking && m.thinking_levels.includes(m.thinking) && {thinking:m.thinking}),
            ...(m.speed_levels.includes("fast") && {speed:"standard"}),
            ...(target==="worker" && prior?.engine===m.engine && prior?.permission && m.permissions?.some(p=>p.key===prior.permission) && {permission:prior.permission})});
        }}>
          <option value="" disabled>{draft && !model ? unavailable : choose}</option>
          {groups.size===1 ? models.map(renderModel) : [...groups].map(([id,items])=>
            <optgroup key={id} label={items[0].provider_label || id}>{items.map(renderModel)}</optgroup>)}
        </select>
      </label>
      </>}
      {!reset && draft && model && <Levels lang={lang} model={model} draft={draft} select={select}/>}
      {!reset && draft && !!modes?.length && <label>{zh?"权限":"Permissions"}
        <select value={permission ?? ""} onChange={e=>select({...draft,permission:e.target.value})}>
          {!modes.some(m=>m.key===permission) && <option disabled value={permission ?? ""}>{unavailable}</option>}
          {modes.map(m=><option key={m.key} value={m.key}>{zh?m.label:m.label_en}</option>)}
        </select>
      </label>}
      {(error || status) && <p role="status">{error || status}</p>}
      {onReset && <button type="button" className="text-button model-reset" disabled={conflict || checking}
        onClick={()=>{fail("");setReset(!reset);}}>{reset ? (zh?"保留当前选择":"Keep current choice") : resetLabel}</button>}
    </fieldset>
    {onRegister && <button type="button" className="text-button model-register" disabled={busy || checking || conflict}
      onClick={onRegister}>{channelTitle(lang)}</button>}
  </Modal>;
}

function Levels({lang,model,draft,select}:{lang:Lang;model:ModelOption;draft:ModelSelection;select:(m:ModelSelection)=>void}) {
  const zh=lang==="zh",choose=zh?"请选择":"Choose",unavailable=zh?"不可用":"Unavailable";
  return (["thinking","speed"] as const).map(k=>{
    const levels=k==="thinking" ? model.thinking_levels : model.speed_levels;
    if(k==="speed" && draft.speed==="fast" && !levels.includes("fast"))return <button key={k} type="button"
      onClick={()=>select({...draft,speed:undefined})}>{zh?"改用标准":"Use standard speed"}</button>;
    if(!levels.length)return k==="thinking" && draft.thinking ? <button key={k} type="button"
      onClick={()=>select({...draft,thinking:undefined})}>{zh?"使用模型默认值":"Use model default"}</button> : null;
    if(k==="speed")return levels.includes("fast") ? <div key={k} className="model-speed">
      <span>{zh?"快速模式":"Fast mode"}</span>
      <Toggle label={zh?"快速模式":"Fast mode"} checked={draft.speed==="fast"}
        onChange={enabled=>select({...draft,speed:enabled?"fast":"standard"})}/>
      <small>{zh?"快速模式会加快用量／额度消耗":"Fast mode uses quota faster"}</small>
    </div> : null;
    const level=draft[k];
    return <label key={k}>{zh?"思考强度":"Thinking"}
      <span className="level-field">
        <select value={level ?? ""} onChange={e=>select({...draft,thinking:e.target.value})}>
          <option value="" disabled>{choose}</option>
          {level && !levels.includes(level) && <option disabled value={level}>{thinkingLabel(level,lang)} · {unavailable}</option>}
          {levels.map(v=><option key={v} value={v}>{thinkingLabel(v,lang)}</option>)}
        </select>
      </span>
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

type Registration = {node:Device;refresh:()=>Promise<void>};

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
  const channels=new Map(catalog.filter(m=>m.engine===draft.engine && m.custom_provider)
    .map(m=>[m.provider,m.provider_label || m.provider]));
  const registered=!!draft.engine && agents.some(a=>a.engine===draft.engine) && (!choice || channels.has(choice));
  const models=catalog.filter(m=>source(m)===source(draft));
  const item=option(draft,models);
  const blocked=models.some(m=>!m.custom_provider);
  const stale=node.host_revision!==original.host_revision || JSON.stringify(node.model_catalog)!==JSON.stringify(original.model_catalog);
  const disabled=busy || pending || stale || !registered || blocked || !validProviderName(name) ||
    !validModelId(draft.provider) || draft.provider.includes("/") || !validModelId(draft.model) ||
    !!item && !matchesOption(draft,item);
  function edit(engine:string,provider:string,model:string) {
    const value={engine,provider,model},m=option(value,catalog);
    set({...value,...(m?.thinking && m.thinking_levels.includes(m.thinking) && {thinking:m.thinking}),
      ...(m?.speed_levels.includes("fast") && {speed:"standard"})});
  }
  if(receipt) {
    const parts=modelParts(receipt,lang,receipt);
    return <Modal title={zh?"已登记":"Registered"} close={close} closeLabel={zh?"关闭":"Close"}>
      <div title={Object.values(parts).filter(Boolean).join(" · ")}>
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
      <label>{zh?"智能体":"Agent"}
        <select className="brand-select" value={draft.engine ?? ""} data-mark={engineMark(draft.engine)}
          onChange={e=>{choose("");rename("");edit(e.target.value,"","");}}>
          <option disabled value="">{zh?"请选择":"Choose"}</option>
          {agents.map(({engine})=><option key={engine} value={engine} data-mark={engineMark(engine)}>{agentName(engine,lang)}</option>)}
        </select>
      </label>
      {draft.engine && <>
        <label>{zh?"来源":"Source"}
          <select value={choice} onChange={e=>{
            choose(e.target.value);
            rename(channels.get(e.target.value) ?? "");
            edit(draft.engine!,e.target.value,"");
          }}>
            <option value="">{zh?"新渠道":"New channel"}</option>
            {[...channels].map(([key,name])=><option key={key} value={key}>{name}</option>)}
          </select>
        </label>
        {!choice && <label>{zh?"来源键":"Provider key"}
          <input name="provider" autoComplete="off" value={draft.provider} onChange={e=>edit(draft.engine!,e.target.value,"")}/>
        </label>}
        <label>{zh?"渠道名称":"Channel name"}
          <input name="provider_name" autoComplete="off" value={name} onChange={e=>rename(e.target.value)}/>
        </label>
        <label>{zh?"模型 ID":"Model ID"}
          <input name="model" autoComplete="off" value={draft.model} list="channel-models" onChange={e=>edit(draft.engine!,draft.provider,e.target.value)}/>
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
