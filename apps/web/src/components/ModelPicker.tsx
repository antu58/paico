import {createContext, useContext, useLayoutEffect, useRef, useState} from "react";
import {ChevronRight} from "lucide-react";
import {deviceEngineNames,isThinkingLevel,thinkingLabel} from "../api/agentModels";
import {matchesOption,type HostSnapshot,type ModelOption,type ModelSelection,type EffectiveModel} from "../api/hostSnapshot";
import {api} from "../api";
import {authGeneration} from "../api/auth";
import {RefreshHostContext} from "./HostRoute";
import type {Lang} from "../preferences";
import {Modal} from "./overlays";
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

type Common = Pick<Device,"default_chat_model"|"model_catalog"|"online"> & {lang:Lang; scope:string; pending?:boolean; host_revision?:string|null};
type DeviceProps = Common & {effective_chat_model?:EffectiveModel; effective_worker_model?:EffectiveModel} & Pick<Device,"default_worker_model"> & {onSave?:DeviceSave};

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
  const scope=JSON.stringify([authGeneration(),writers?.scope,node.node_id,bot?.id,bot?.host_epoch]);
  const canEdit=!pending && node.owned && node.host_revision && node.online;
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
    return <ModelRow {...node} scope={scope} lang={lang} target="pai" pending={pending} value={bot.chat_model} effective={bot.effective_chat_model}
      onSave={canEdit && bot.availability!=="moving" ? save : undefined}/>;
  }
  return <DeviceModels {...node} scope={scope} lang={lang} pending={pending} onSave={canEdit ? writers?.device?.(node) : undefined}/>;
}

export function DeviceModels({onSave,default_worker_model,...props}:DeviceProps) {
  return <div className="device-models">
    {(["chat","worker"] as const).map(target=><ModelRow key={target} {...props} target={target}
      effective={target==="chat" ? props.effective_chat_model : props.effective_worker_model}
      value={target==="chat" ? props.default_chat_model : default_worker_model}
      onSave={onSave && ((value,signal)=>onSave(target,value!,signal))}/>)}
  </div>;
}

type RowProps = Common & {target:Target|"pai";effective?:EffectiveModel;value?:ModelSelection|null;onSave?:PaiSave};
const source=(m:ModelSelection)=>JSON.stringify([m.provider,m.engine]);
function provider(m:ModelSelection,option?:ModelOption) {
  const engine=m.engine && (Object.hasOwn(deviceEngineNames,m.engine) ?
    deviceEngineNames[m.engine as keyof typeof deviceEngineNames] : m.engine);
  return [option?.provider_label || m.provider,engine].filter(Boolean).join(" · ");
}
function label(level:string,lang:Lang,speed=false) {
  if(!speed && isThinkingLevel(level))return thinkingLabel(level,lang);
  if(speed && ["fast","normal","standard","default"].includes(level)) {
    if(lang==="en")return level[0].toUpperCase()+level.slice(1);
    if(level==="default")return "默认";
    if(level==="fast")return "快速";
    if(level==="standard")return "标准";
    if(level==="normal")return "普通";
  }
  return level;
}
function summary(value:ModelSelection,options:ModelOption[],lang:Lang) {
  const item=options.find(o=>source(o)===source(value) && o.model===value.model);
  return [provider(value,item),item?.model_label || value.model,value.thinking && label(value.thinking,lang),
    value.speed && label(value.speed,lang,true)].filter(Boolean).join(" · ");
}

export function effectiveSummary(effective:EffectiveModel,lang:Lang,options:ModelOption[]=[]) {
  const zh=lang==="zh";
  const inherited=effective.inherited && (effective.inherited_from==="platform" ? (zh?"跟随平台默认":"Platform default")
    : effective.inherited_from==="device" ? (zh?"跟随设备默认":"Device default") : (zh?"继承默认设置":"Inherited"));
  return [inherited,summary(effective,options,lang)].filter(Boolean).join(" · ");
}

function ModelRow(props:RowProps) {
  const {scope,target,value,model_catalog,lang,default_chat_model}=props;
  const zh=lang==="zh",pai=target==="pai";
  const title=pai ? (zh?"对话模型":"Chat model") : target==="chat" ? (zh?"默认对话":"Default chat") : (zh?"默认执行":"Default execution");
  const options=model_catalog?.filter(m=>target==="worker" ? m.supports_worker : m.supports_chat) ?? [];
  const follow=zh?"跟随电脑默认":"Use computer default";
  const effective=props.effective;
  const shown=effective ? effectiveSummary(effective,lang,options)
    : pai && value===null ? [follow,default_chat_model && summary(default_chat_model,options,lang)].filter(Boolean).join(" · ")
    : value ? summary(value,options,lang) : zh?"未设置":"Not set";
  const [open,setOpen]=useState<{scope:string;version:string}>();
  const version=JSON.stringify([props.host_revision,value,model_catalog]);
  useLayoutEffect(()=>setOpen(undefined),[scope]);
  return <>
    <button type="button" className="model-row" aria-haspopup="dialog" onClick={()=>setOpen({scope,version})}>
      <span>{title}</span><span>{shown}</span><ChevronRight size={15} aria-hidden/>
    </button>
    {open?.scope===scope && <ModelEditor {...props} conflict={open.version!==version} options={options} title={title} follow={follow} close={()=>setOpen(undefined)}/>}
  </>;
}

function ModelEditor({lang,online,conflict,pending:checking,title,target,options,model_catalog,value,follow,close,onSave}:RowProps & {
  conflict:boolean;options:ModelOption[];title:string;follow:string;close:()=>void;
}) {
  const zh=lang==="zh",pai=target==="pai";
  const [draft,select]=useState(value);
  const [busy,save]=useState(false);
  const [error,fail]=useState("");
  const pending=useRef<AbortController | null>(null);
  const first=useRef<HTMLSelectElement>(null);
  useLayoutEffect(()=>{first.current?.focus();return ()=>pending.current?.abort();},[]);
  const providers=new Map(options.map(m=>[source(m),m]));
  const models=draft ? options.filter(m=>source(m)===source(draft)) : [];
  const model=models.find(m=>m.model===draft?.model);
  const choose=zh?"请选择":"Choose";
  const unavailable=zh?"不可用":"Unavailable";
  const status=conflict ? (zh?"设置已变化，请重新打开。":"Settings changed. Reopen to review.") : !online ? (zh?"电脑离线":"Computer offline")
    : model_catalog===undefined ? (zh?"正在加载模型…":"Loading models…")
    : model_catalog===null ? (zh?"模型加载失败":"Could not load models")
    : !options.length ? (zh?"没有可用模型":"No models available")
    : !onSave && !checking ? (zh?"暂时无法更改":"Changes unavailable") : "";
  const valid=draft===null ? pai : !!draft && !!model && matchesOption(draft,model);
  const changed=draft===null || !value ? draft!==value : !!draft &&
    (source(draft)!==source(value) || draft.model!==value.model || draft.thinking!==value.thinking || draft.speed!==value.speed);
  const stale=draft && model && ((!model.speed_levels.length && draft.speed) || (!model.thinking_levels.length && draft.thinking));
  const disabled=conflict || busy || !online || !model_catalog || !onSave || !changed || !valid;
  return <Modal title={title} close={close} closeLabel={zh?"关闭":"Close"} dismissible={!busy}
    onSubmit={async event=>{
      event.preventDefault();
      if(disabled || !onSave || draft===undefined || pending.current)return;
      const controller=new AbortController();
      pending.current=controller;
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
      <label>{zh?"供应商":"Provider"}
        <select ref={first} value={draft ? source(draft) : ""} onChange={e=>{
          const m=providers.get(e.target.value);
          select(m ? {provider:m.provider,...(m.engine && {engine:m.engine}),model:""} : null);
        }}>
          <option disabled={!pai} value="">{pai ? follow : choose}</option>
          {draft && !models.length && <option disabled value={source(draft)}>{provider(draft)} · {unavailable}</option>}
          {[...providers].map(([id,m])=><option key={id} value={id}>{provider(m,m)}</option>)}
        </select>
      </label>
      {(!pai || draft) && <label>{zh?"模型":"Model"}
        <select disabled={!models.length} value={draft?.model ?? ""} onChange={e=>draft && select({provider:draft.provider,...(draft.engine && {engine:draft.engine}),model:e.target.value})}>
          <option value="" disabled>{choose}</option>
          {draft?.model && !model && <option disabled value={draft.model}>{draft.model} · {unavailable}</option>}
          {models.map(m=><option key={m.model} value={m.model}>{m.model_label || m.model}</option>)}
        </select>
      </label>}
      {draft && model && (["thinking","speed"] as const).map(k=>{
        const levels=k==="thinking" ? model.thinking_levels : model.speed_levels;
        if(!levels.length)return null;
        const level=draft[k];
        return <label key={k}>{k==="thinking" ? (zh?"思考强度":"Thinking") : (zh?"速度":"Speed")}
          <select value={level ?? ""} onChange={e=>select({...draft,[k]:e.target.value})}>
            <option value="" disabled>{choose}</option>
            {level && !levels.includes(level) && <option disabled value={level}>{level} · {unavailable}</option>}
            {levels.map(v=><option key={v} value={v}>{label(v,lang,k==="speed")}</option>)}
          </select>
        </label>;
      })}
      {stale && <button type="button" className="text-button" onClick={()=>select({...draft,model:"",thinking:undefined,speed:undefined})}>
        {zh?"原设置不可用，重新选择":"Unavailable settings. Choose again"}
      </button>}
      {(error || status) && <p role="status">{error || status}</p>}
    </fieldset>
  </Modal>;
}
