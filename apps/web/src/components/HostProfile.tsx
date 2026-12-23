import {createContext,useContext,useEffect,useRef,useState} from "react";
import "./pai-host.css";
import {api} from "../api";
import {isThinkingLevel,supportedLevels,thinkingLabel} from "../api/agentModels";
import {choices,validHostChoice,type HostNode,type ChatChoice} from "../api/hostCommands";
import type {HostSnapshot} from "../api/hostSnapshot";
import type {Lang} from "../preferences";
import {RefreshHostContext,deviceName} from "./HostRoute";
import {useHostBaseline,useHostDevices} from "./HostDevices";
import {HostModels,effectiveSummary} from "./ModelPicker";
import {Modal} from "./overlays";

type Props={id:string;lang:Lang};
type Pai=HostSnapshot["bots"][number];

// Only scoped summary metadata is allowed. The existing memory endpoint includes the full text.
export const MemorySummary=createContext<((bot:Pai)=>{updated_at:string|null}|undefined)>(bot=>
  bot.memory_updated_at===undefined ? undefined : {updated_at:bot.memory_updated_at});

export function HostOrigin({id,lang}:Props) {
  const bot=useHostDevices()?.bots.find(b=>b.id===id);
  if(!api.hosts)return null;
  const zh=lang==="zh";
  const label=!bot ? (zh?"确认中":"Checking") : bot.online ? (zh?"在线":"Online")
    : bot.host_online ? (zh?"暂不可用":"Unavailable") : (zh?"离线":"Offline");
  return <span className="pai-origin" role="img" aria-label={label} data-online={bot?.online}/>;
}

export function HostIssue({id,lang}:Props) {
  const refresh=useContext(RefreshHostContext);
  const [busy,setBusy]=useState(false);
  const bot=useHostDevices()?.bots.find(b=>b.id===id);
  const zh=lang==="zh";
  if(!bot)return refresh && api.hosts ? <div className="host-issue">
    <button className="text-button" disabled={busy} onClick={async()=>{
      setBusy(true);
      try { await refresh(); } catch { /* Keep history and the retry action. */ }
      finally { setBusy(false); }
    }}>{zh?"重试":"Retry"}</button>
  </div> : null;
  const unavailable={
    ready:"",host_offline:"",agent_unavailable:zh?"智能体不可用":"Agent unavailable",
    model_unavailable:zh?"模型不可用":"Model unavailable",moving:zh?"迁移中":"Moving",
    storage_unavailable:zh?"存储不可用":"Storage unavailable",host_initializing:zh?"准备中":"Preparing",
  }[bot.availability];
  return unavailable ? <small className="host-issue">{unavailable}</small> : null;
}

export function HostProfile({id,lang}:Props) {
  const state=useHostBaseline();
  const live=useHostDevices();
  const summary=useContext(MemorySummary);
  const bot=state?.bots.find(b=>b.id===id);
  const node=state?.nodes.find(n=>n.node_id===bot?.host_node_id);
  const zh=lang==="zh";
  const updated=bot && live && api.hosts?.memory(id) ? summary?.(bot)?.updated_at : undefined;
  const memory=!live ? (zh?"确认中":"Checking") : node?.online===false ? (zh?"设备离线":"Device offline")
    : updated===null ? (zh?"暂无长期记忆":"No long-term memory yet")
    : updated && Number.isFinite(Date.parse(updated)) ? new Date(updated).toLocaleString(zh?"zh-CN":"en",{dateStyle:"medium",timeStyle:"short"})
    : zh?"暂不可用":"Unavailable";
  return <div className="host-profile">
    {node && <div className="host-origin">
      <span>{zh?"所属设备":"Device"}</span>
      <span>{deviceName(node,lang)}</span>
    </div>}
    {bot && <div className="host-origin"><span>{zh?"长期记忆":"Long-term memory"}</span><span>{memory}</span></div>}
    {bot && node?.owned && (node.model_catalog!==undefined || node.default_chat_model!==undefined || bot.chat_model!==undefined || bot.effective_chat_model && !choices(node).length) ?
      <HostModels node={node} bot={bot} lang={lang} pending={!live}/> :
      live &&
      bot && node?.online && node.host_revision && node.capabilities.configure_chat &&
      bot.availability!=="moving" && <HostChoice key={JSON.stringify([id,node.node_id,bot.host_epoch,node.host_revision])}
      bot={bot} node={node} lang={lang}/>}
  </div>;
}

function HostChoice({bot,node,lang}:{bot:Pai;node:HostNode;lang:Lang}) {
  const zh=lang==="zh";
  const [open,show]=useState(false);
  const [busy,save]=useState(false);
  const [error,fail]=useState(false);
  const [draft,select]=useState<ChatChoice | null>(bot.chat);
  const request=useRef<AbortController | null>(null);
  useEffect(()=>()=>request.current?.abort(),[]);
  const refresh=useContext(RefreshHostContext);
  const engines=choices(node);
  const engine=engines.find(e=>e.engine===draft?.engine);
  const model=engine?.models.find(m=>m.id===draft?.model);
  const label=(key:string)=>node.agents.find(a=>a.engine===key)?.name || key;
  const effective=bot.effective_chat;
  const currentModel=engines.find(e=>e.engine===effective?.engine)?.models.find(m=>m.id===effective?.model);
  const effort=effective?.thinking && isThinkingLevel(effective.thinking) ? thinkingLabel(effective.thinking,lang) : "";
  const levels=supportedLevels(model);
  const firstField=useRef<HTMLSelectElement>(null);
  useEffect(()=>{if(open)firstField.current?.focus();},[open]);
  useEffect(()=>{show(false);request.current?.abort();save(false);},[bot.chat?.engine,bot.chat?.model,bot.chat?.thinking]);
  const title=zh?"对话智能体":"Chat agent";
  const follow=zh?"跟随设备默认":"Use device default";
  const valid=!draft || validHostChoice(engines,draft);
  if(!engines.length)return null;
  return <>
    <button className="host-choice" onClick={()=>{select(bot.chat);fail(false);show(true);}}>
      <span>{title}</span>
      <span>{bot.effective_chat_model ? effectiveSummary(bot.effective_chat_model,lang) : effective ? [label(effective.engine),currentModel?.name || effective.model,effort].filter(Boolean).join(" · ") : zh?"重新选择":"Choose again"}</span>
    </button>
    {open && <Modal title={title} close={()=>show(false)} closeLabel={zh?"关闭":"Close"} dismissible={!busy}
      onSubmit={async event=>{
        event.preventDefault();
        if(busy || !valid || !refresh || !api.hostCommands)return;
        const controller=new AbortController();
        request.current=controller;
        save(true);
        let success=false;
        try {
          await api.hostCommands.choose(bot.id,bot.host_epoch,node.host_revision!,draft,controller.signal);
          success=true;
        } catch { /* Always reread instead of displaying a speculative choice. */ }
        if(controller.signal.aborted)return;
        try { await refresh(); } catch { success=false; }
        if(controller.signal.aborted)return;
        if(success)show(false);
        else {select(bot.chat);fail(true);}
        save(false);
      }} footer={<button type="submit" className="primary" disabled={!valid || busy}>{zh?"保存":"Save"}</button>}>
      <fieldset disabled={busy} className="host-creation">
        <label>{zh?"智能体":"Agent"}
          <select ref={firstField} value={draft?.engine??""} onChange={e=>select(e.target.value ? {engine:e.target.value,model:"",thinking:""} : null)}>
            <option value="">{follow}</option>
            {draft && !engine && <option disabled value={draft.engine}>{zh?"不可用":"Unavailable"}</option>}
            {engines.map(e=><option key={e.engine} value={e.engine}>{label(e.engine)}</option>)}
          </select>
        </label>
        {draft && engine && <label>{zh?"模型":"Model"}
          <select value={draft.model} onChange={e=>select({...draft,model:e.target.value,thinking:""})}>
            <option value="">{zh?"跟随智能体":"Use agent default"}</option>
            {draft.model && !model && <option disabled value={draft.model}>{zh?"不可用":"Unavailable"}</option>}
            {engine.models.map(m=><option key={m.id} value={m.id}>{m.name || m.id}</option>)}
          </select>
        </label>}
        {draft && model && (model.supported_thinking_levels.length>0 || draft.thinking) && <label>{zh?"思考强度":"Reasoning"}
          <select required value={draft.thinking} onChange={e=>select({...draft,thinking:e.target.value})}>
            <option value="" disabled>{zh?"选择强度":"Choose effort"}</option>
            {draft.thinking && !levels.includes(draft.thinking) && <option disabled value={draft.thinking}>{zh?"不可用":"Unavailable"}</option>}
            {levels.map(level=><option key={level} value={level}>{thinkingLabel(level,lang)}</option>)}
          </select>
        </label>}
        {error && <p role="alert">{zh?"未能确认更改，请重新选择。":"Could not confirm the change. Choose again."}</p>}
      </fieldset>
    </Modal>}
  </>;
}
