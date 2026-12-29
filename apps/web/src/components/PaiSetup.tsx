import {useContext,useEffect,useLayoutEffect,useRef,useState} from "react";
import {LoaderCircle} from "lucide-react";
import {api} from "../api";
import {cleanClientError} from "../api/clientErrors";
import {unusedAvatar} from "../api/avatars";
import {PaiRejected,configuredForPai,readyForCreation,validName,type HostNode} from "../api/hostCommands";
import type {Bot} from "../api/models";
import type {Lang} from "../preferences";
import {desktop} from "../desktop";
import {AddDevice,useHostBaseline,useHostDevices,useHostValue} from "./HostDevices";
import {deviceName,type RefreshHost} from "./HostRoute";
import {NewPaiAvatar} from "./PaiAvatarDialog";
import {Modal} from "./overlays";
import {Avatar} from "./ui";

function rank(n:HostNode) {
  return n.is_cloud_pc ? 0 : readyForCreation(n) ? 1 : configuredForPai(n) ? 2 : 3;
}

function useRequest() {
  const controller=useRef<AbortController|null>(null);
  useEffect(()=>()=>controller.current?.abort(),[]);
  const [busy,setBusy]=useState(false);
  const [failure,fail]=useState<"rejected"|"unknown">();
  async function run(action:(signal:AbortSignal)=>Promise<void>) {
    if(controller.current)return;
    const request=new AbortController();
    controller.current=request;
    fail(undefined);
    setBusy(true);
    try {await action(request.signal);}
    catch (error) {if(!request.signal.aborted)fail(error instanceof PaiRejected ? "rejected" : "unknown");}
    finally {
      controller.current=null;
      if(!request.signal.aborted)setBusy(false);
    }
  }
  return {busy,failed:failure,run};
}

export function CreateHostedPai({lang,close,created,refresh,bots,guide}:{
  guide?:{ended:boolean;retire:()=>void;preferred?:string};
  lang:Lang;close:()=>void;created:(id:string)=>void;refresh:RefreshHost;bots:Bot[];
}) {
  const live=useHostDevices(),baseline=useHostBaseline();
  const addDevice=useContext(AddDevice);
  const nodes=baseline?.nodes.filter(n=>n.owned && !n.ephemeral && n.host_attached && ["desktop","server","cloud"].includes(n.device_type)).sort((a,b)=>rank(a)-rank(b))??[];
  const [avatar,setAvatar]=useState<string>();
  const [name,rename]=useState(""),[purpose,describe]=useState(""),[selected,select]=useState(guide?.preferred??"");
  const [warning,warn]=useState(false);
  const [receipt,confirm]=useState<string>();
  const attempt=useRef<{input:string;key:string}>(undefined);
  const {busy,failed,run}=useRequest();
  const chosen=nodes.find(n=>n.node_id===selected);
  const locked=busy || failed==="unknown";
  const target=locked ? chosen : chosen && readyForCreation(chosen) ? chosen : nodes.find(readyForCreation);
  const zh=lang==="zh";
  const disabled=busy || !validName(name) || !purpose.trim() || !target || !readyForCreation(target) || !api.hosts?.deviceDisplay?.nodes.includes(target) || warning;
  // A bot.created broadcast can beat this form’s POST. Retire an untouched
  // guide on remote completion, but reconcile a submitted receipt by ID.
  const delivered=useRef(false);
  useEffect(()=>{
    if(guide?.ended && !busy && !receipt)guide.retire();
  },[guide,busy,receipt]);
  const observed=receipt && bots.find(b=>b.bot_id===receipt && b.setup_status && !b.deleting_at);
  // Use the current workspace even when SSE beats the POST response. The
  // selected Pai shows its own progress until the server marks it ready.
  useEffect(()=>{
    if(!delivered.current && observed && live?.bots.some(b=>b.id===observed.bot_id && b.setup_status===observed.setup_status)){
      delivered.current=true;
      created(observed.bot_id);
    }
  },[observed,live,created]);
  if(guide?.ended)return null;
  return <Modal title={zh?"新建派派":"New Pai"} close={close} dismissible={!!guide || !busy || !!receipt}
    closeLabel={zh?"关闭":"Close"} onSubmit={event=>{
      event.preventDefault();
      if(disabled || !target || !live?.nodes.includes(target) || receipt)return;
      void run(async signal=>{
        const fields={name:name.trim(),purpose:purpose.trim(),host_node_id:target.node_id,avatar};
        select(target.node_id);
        const input=JSON.stringify(fields);
        if(attempt.current?.input!==input)attempt.current={input,key:crypto.randomUUID()};
        const result=await api.hostCommands!.create({...fields,idempotency_key:attempt.current.key},signal);
        if(signal.aborted)return;
        confirm(result.id);
        await refresh();
      });
    }} footer={receipt ? <button type="button" className="secondary" onClick={close}>{zh?"返回工作台":"Back to workspace"}</button>
      : <button type="submit" className="primary" disabled={disabled}>{busy ? (zh?"正在创建…":"Creating…") : failed ? (zh?"重试":"Retry") : (zh?"创建":"Create")}</button>}>
    {receipt ? <p role="status">{busy ? (zh?"正在同步派派…":"Syncing Pai…") :
      (zh?"暂未同步到新派派，稍后可在对话列表查看。":"Your new Pai will appear in Chats after syncing.")}</p> :
      <fieldset className="host-creation pai-create" disabled={locked}>
        <NewPaiAvatar value={avatar} fallback={unusedAvatar(bots.map(bot=>bot.avatar))} lang={lang} change={setAvatar}/>
        <label>{zh?"派派名称":"Pai name"}
          <input required autoComplete="off" value={name} onChange={e=>rename(e.target.value)} placeholder={zh?"输入名字":"Enter a name"}/>
        </label>
        {name.trim() && !validName(name) && <small role="alert">{zh?"名称最多 60 字。":"Use up to 60 characters."}</small>}
        <label>{zh?"你需要它做什么":"What do you need it to do?"}
          <textarea rows={3} required value={purpose} onChange={e=>describe(e.target.value)}/>
        </label>
        <label>{zh?"所属设备":"Device"}
          <select disabled={!api.hosts?.deviceDisplay} value={warning?"":target?.node_id??""} onChange={e=>{
            const node=nodes.find(n=>n.node_id===e.target.value);
            if(!node)return;
            warn(!configuredForPai(node));
            if(readyForCreation(node))select(node.node_id);
          }}>
            <option value="" disabled>{target ? (zh?"请选择设备":"Choose a device") : (zh?"暂无可用设备":"No devices available")}</option>
            {nodes.map(n=><option key={n.node_id} value={n.node_id} disabled={configuredForPai(n) && !readyForCreation(n)}>
              {deviceName(n,lang)}{!configuredForPai(n) ? (zh?" · ⚠ 未配置智能体":" · ⚠ No agent configured") :
                !readyForCreation(n) ? (zh?" · 暂不可用":" · Unavailable") : ""}
            </option>)}
          </select>
        </label>
        {!target && api.hosts?.deviceDisplay && addDevice && <button type="button" className="secondary" onClick={()=>{warn(false);addDevice();}}>
          {desktop ? (zh?"配置本机智能体":"Set up a local agent") : (zh?"添加设备":"Add device")}
        </button>}
        {warning && <small role="alert">{zh?"该设备尚未配置可用智能体，请先前往设备页启用后再选择":"This device has no available agent. Enable one in Devices before choosing it."}</small>}
        {failed==="rejected" && <small role="alert">{zh?"创建失败，请检查填写内容和所属设备后重试。":"Check your details and device, then try again."}</small>}
        {failed==="unknown" && <small role="alert">{zh?"未能确认创建结果，请检查派派列表或重试。":"Could not confirm creation. Check Chats or try again."}</small>}
      </fieldset>}
  </Modal>;
}

export function PaiSetup({lang,bot,refresh,remove,onFailure}:{
  lang:Lang;bot:Bot;refresh:RefreshHost;remove:()=>void;onFailure:(id?:string)=>void;
}) {
  const zh=lang==="zh",live=useHostBaseline();
  const {busy,failed,run}=useRequest();
  const [slow,setSlow]=useState(false);
  const current=live?.bots.find(b=>b.id===bot.bot_id && b.host_node_id===bot.host_node_id);
  const [unconfirmed,setUnconfirmed]=useState<number>();
  const projection=useHostValue(()=>unconfirmed===undefined ? undefined : api.hosts?.projection);
  const checking=!current || unconfirmed!==undefined && unconfirmed===projection;
  const configuring=busy || checking || bot.setup_status!=="failed" || current.setup_status!=="failed";
  useLayoutEffect(()=>{
    if(configuring)return;
    onFailure(bot.bot_id);
    return ()=>onFailure();
  },[configuring,bot.bot_id,onFailure]);
  useEffect(()=>{
    setSlow(false);
    if(!configuring)return;
    const timer=setTimeout(()=>setSlow(true),60_000);
    return ()=>clearTimeout(timer);
  },[configuring]);
  const reason=bot.setup_error && cleanClientError(bot.setup_error,lang);
  const ready=live?.nodes.some(n=>n.node_id===bot.host_node_id && readyForCreation(n));
  return <div className="empty pai-setup">
    <Avatar bot={bot} variant="circle" size={54}/>
    <strong>{bot.name}</strong>
    {configuring ? <p role="status"><LoaderCircle className="member-delete-spinner" size={18}/>
      {checking ? (zh?"正在确认配置状态…":"Checking setup…") :
        slow ? (zh?"配置时间较长，可以先处理其他工作。":"Setup is taking longer. You can continue working.") :
        (zh?"正在配置派派…":"Setting up your Pai…")}</p> :
      <>
        <p role="alert">{zh?"配置失败":"Setup failed"}{reason && !/^[A-Z0-9_]+$/.test(reason) && " · "+reason}</p>
        {(!ready || !reason || /^[A-Z0-9_]+$/.test(reason)) && <p>{zh?"请检查所属设备和智能体是否可用。":"Check that the device and agent are available."}</p>}
        {failed && <p role="alert">{zh?"未能确认重试结果。":"Could not confirm the retry."}</p>}
        <button className="secondary" disabled={!ready || !!bot.deleting_at} onClick={()=>api.hosts?.confirmed?.bots.includes(current) && void run(async signal=>{
          // A lost retry response can still mean setup has started.
          try {await api.hostCommands!.retrySetup(bot.bot_id,signal);}
          finally {if(!signal.aborted)await refresh().catch(()=>setUnconfirmed(api.hosts?.projection));}
        })}>{zh?"重试初始化":"Retry setup"}</button>
        <button className="text-button" disabled={!!bot.deleting_at} onClick={remove}>{zh?"删除派派":"Delete Pai"}</button>
      </>}
  </div>;
}
