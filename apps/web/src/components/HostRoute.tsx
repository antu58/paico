import {NewPaiAvatar} from "./PaiAvatarDialog";
import {createContext, useEffect, useRef, useState, type ReactNode} from "react";
import {api} from "../api";
import {HostAcquisition,useHostAcquisition} from "./useHostAcquisition";
import {hostExtensions} from "../api/hostMode";
import type {HostNode} from "../api/hostCommands";
import type {RunnerStartup,Workspace} from "../api/models";
import type {Lang,ResolvedTheme} from "../preferences";
import {desktop} from "../desktop";
import type {Mutate} from "./BotView";
import {DesktopHostSetup, FirstPai, HostGuide, HostWaiting} from "./HostSetup";
import {useHostDevices} from "./HostDevices";
import {Modal} from "./overlays";
import {readyForCreation,validName} from "../api/hostCommands";

export type RefreshHost = (sessions?:string[])=>Promise<void>;
export const RefreshHostContext=createContext<RefreshHost | undefined>(undefined);

export function deviceName(node:HostNode,lang:Lang) {
  return node.name || (node.device_type==="server" ? "Server" : node.device_type==="cloud"
    ? lang==="zh"?"云电脑":"Cloud Computer" : lang==="zh"?"桌面电脑":"Desktop");
}

function Target({nodes,selected,select,lang}:{nodes:HostNode[];selected:string;select:(id:string)=>void;lang:Lang}) {
  return <select aria-label={lang==="zh"?"所在设备":"Host device"} value={selected} onChange={e=>select(e.target.value)}>
    <option value="" disabled>{lang==="zh"?"选择设备":"Choose a device"}</option>
    {nodes.map(n=><option key={n.node_id} value={n.node_id}>{deviceName(n,lang)}</option>)}
  </select>;
}

type Props={
  runner?:RunnerStartup; retryRunner?:()=>Promise<void>; retryingRunner?:boolean;
  state:Workspace; theme:ResolvedTheme;lang:Lang;mutate:Mutate;refresh:RefreshHost;
  navigation:object;requestDevices:()=>void;openDevice:(id:string)=>void;
  open:(bot:string,session:string|null)=>void; children:ReactNode; offlineNotice:ReactNode;
};

export function HostRoute({state,theme,lang,mutate,refresh,open,children,offlineNotice,navigation,requestDevices,openDevice,
  runner,retryRunner,retryingRunner}:Props) {
  const hosts=useHostDevices(), sync=api.hosts;
  const setup=hosts?.onboarding;
  const local=desktop && state.nodes.find(n=>n.local && n.owned && n.device_type==="desktop");
  const here=local && hosts?.nodes.find(n=>n.node_id===local.node_id && n.owned && n.host_attached);
  const [skipped,skip]=useState(false);
  const [chosen,select]=useState("");
  const [draft,setDraft]=useState<{scope:string;name:string;avatar?:string}>();
  const [checking,check]=useState(false);
  const [posting,post]=useState<string>();
  const pending=useRef<AbortController | null>(null);
  const started=useRef(false);
  const zh=lang==="zh";
  const account=state.account!.user_id;
  const localID=local?.node_id;
  const acquisition=useHostAcquisition(sync,navigation,state,hosts,requestDevices,id=>{
    started.current=false;
    openDevice(id);
  },id=>{
    if(!draft && !posting && !checking && !chosen)select(id);
  });
  const wrap=(body:ReactNode)=><HostAcquisition.Provider value={acquisition.accept}>
    {body}
    {acquisition.waiting && (hasHistory || initial?.stage==="complete") && <button className="secondary acquired-refresh"
      onClick={requestDevices}>{zh?"刷新设备状态":"Refresh device status"}</button>}
  </HostAcquisition.Provider>;
  const common={theme,lang,refresh};
  useEffect(()=>{
    post(undefined);
    check(false);
    skip(false);
    select("");
    setDraft(undefined);
    return ()=>{ pending.current?.abort(); pending.current=null; };
  },[localID]);
  useEffect(()=>{
    if(!setup)return;
    if(setup.stage!=="complete"){ started.current=true; return; }
    const id=setup.first_bot_id;
    if(acquisition.waiting || !started.current || !id || !state.bots.some(b=>b.bot_id===id))return;
    started.current=false;
    const session=setup.first_session_id;
    if (!session) open(id,null);
    else if (state.sessions.some(s=>s.session_id===session && s.bot_id===id)) {
      open(id,session);
      return;
    }
    const controller=new AbortController();
    const list=session ? Promise.resolve([session]) : api.hostCommands?.sessions(id,controller.signal);
    void list?.then(async ids=>{
      if(controller.signal.aborted || !ids.length)return;
      await refresh(ids);
      if(!controller.signal.aborted && session)open(id,session);
    })
      .catch(()=>{ /* Existing history remains accessible in the workspace. */ });
    return ()=>controller.abort();
  },[setup?.stage,setup?.first_bot_id,state.bots.length]);
  const initial=sync?.snapshot?.onboarding;
  const hasHistory=state.bots.length>0 || state.sessions.length>0;
  const optional=here && !here.host_configured && !skipped && setup?.configured_host_node_ids.length;
  const canSetUp=local && (!runner || runner==="ready") && here?.online && here.capabilities.manage_cli && here.capabilities.configure_agents;
  const firstLocal=here && setup?.setup_host_node_id===here.node_id;
  const toolbox=canSetUp && (setup?.stage==="host_required" || optional ||
    setup?.stage==="first_pai_required" && firstLocal && !here.host_ready);
  const ready=hosts?.nodes.filter(n=>readyForCreation(n) && (!firstLocal || n.node_id===here.node_id)) ?? [];
  const target=ready.length===1 ? ready[0] : ready.find(n=>n.node_id===chosen);
  const scope=JSON.stringify([account,localID,target?.node_id]);
  useEffect(()=>{
    if(setup && draft && (scope!==draft.scope || setup.stage==="complete"))setDraft(undefined);
  },[setup,scope]);
  const extensions=sync && hostExtensions(sync);
  const wait=(status:"offline"|"disabled"|"failed"|"attached")=><HostWaiting {...common} status={status}/>;
  let page:ReactNode;
  if (initial?.stage!=="complete" && (checking || posting && (!setup?.can_create_first || posting!==target?.node_id))) {
    page=<section className="host-step">
      <h1 role="status">{zh?"正在确认创建结果…":"Confirming creation…"}</h1>
      {!posting && <button className="secondary" onClick={()=>void refresh().catch(()=>{})}>{zh?"刷新状态":"Refresh status"}</button>}
    </section>;
  } else if (toolbox && (!hasHistory || optional)) {
    page=<DesktopHostSetup {...common} extensions={setup?.stage==="host_required"?extensions:undefined} user={account} node={local}
      skip={optional ? ()=>skip(true) : undefined}
      toggle={async(engine,enabled)=>!!sync?.confirmed && mutate({type:"node.agent.enable",node_id:local.node_id,engine,enabled})}/>;
  } else if (hasHistory || initial?.stage==="complete") {
    return wrap(children);
  } else if (state.offline) page=offlineNotice;
  else if (desktop && !initial?.can_create_first && (runner==="pending" || runner==="failed" || retryingRunner)) {
    page=<HostWaiting {...common} status={retryingRunner?"retrying":runner==="failed"?"start_failed":"starting"}
      retry={retryRunner} extensions={extensions}/>;
  } else if (!setup) page=wait("failed");
  else if(setup.stage==="host_required") {
    page=desktop ? <HostWaiting {...common} extensions={extensions}
      status={here?.online?"attached":runner==="ready"?"connecting":"failed"}/> :
      <HostGuide {...common} extensions={extensions}/>;
  } else if(!setup.can_create_first || !ready.length) {
    const configured=hosts!.nodes.filter(n=>n.host_configured && (!firstLocal || n===here));
    page=wait(!configured.some(n=>n.online)?"offline":configured.some(n=>n.online && n.all_agents_disabled)?"disabled":"attached");
  } else if(!target) {
    page=<section className="host-step"><h1>{zh?"派派在哪里运行？":"Where will Pai run?"}</h1>
      <Target lang={lang} nodes={ready} selected="" select={select}/></section>;
  } else {
    page=<FirstPai lang={lang} theme={theme} scope={scope}
      locked={!!posting} initialName={draft?.scope===scope ? draft.name : ""} initialAvatar={draft?.scope===scope ? draft.avatar : undefined}
      remember={(name,avatar)=>{select(target.node_id);setDraft({scope,name,avatar});}}
      device={deviceName(target,lang)} change={!posting && ready.length>1?()=>select(""):undefined} create={async (name,avatar)=>{
        if(pending.current || !api.hostCommands)return;
        const request=new AbortController();
        pending.current=request;
        post(target.node_id);
        const result=await api.hostCommands.first(name,target.node_id,request.signal,avatar).catch(()=>"confirm");
        if(request.signal.aborted)return;
        pending.current=null;
        post(undefined);
        if(result==="rejected" || result==="agent_unavailable"){
          await refresh().catch(()=>{});
          throw Error(result);
        }
        check(true);
        await refresh().catch(()=>{ /* Recheck the same intent only. */ });
      }}/>;
  }
  return wrap(<main className="host-entry" data-auth-state="signed-in" data-connection-state={state.offline?"offline":"online"}>{page}
    <button className="text-button host-sign-out" onClick={()=>void mutate({type:"account.logout"})}>{zh?"退出登录":"Sign out"}</button>
  </main>);
}

export function CreateHostedPai({lang,close,created,refresh,defaultAvatar}:{
  defaultAvatar:string;
  lang:Lang;close:()=>void;created:(id:string)=>void;refresh:RefreshHost;
}) {
  const hosts=useHostDevices(),nodes=hosts?.nodes.filter(readyForCreation)??[];
  const [avatar,setAvatar]=useState<string>();
  const [name,rename]=useState(""),[selected,select]=useState("");
  const [busy,setBusy]=useState(false),[failed,fail]=useState(false);
  const controller=useRef<AbortController | null>(null);
  useEffect(()=>()=>controller.current?.abort(),[]);
  const target=nodes.length===1 ? nodes[0].node_id : nodes.find(n=>n.node_id===selected)?.node_id;
  const zh=lang==="zh";
  return <Modal title={zh?"新建派派":"New Pai"} close={close} dismissible={!busy}
    closeLabel={zh?"关闭":"Close"} onSubmit={async e=>{
      e.preventDefault();
      if(!target || !validName(name) || busy || !api.hostCommands)return;
      const request=new AbortController();
      controller.current=request;
      setBusy(true);
      try {
        const id=await api.hostCommands.create(name.trim(),target,request.signal,avatar);
        if(request.signal.aborted)return;
        await refresh();
        if(!request.signal.aborted)created(id);
      } catch { fail(true); }
      finally { setBusy(false); }
    }} footer={<button type="submit" className="primary" disabled={busy || !validName(name) || !target || failed}>{zh?"创建":"Create"}</button>}>
    {nodes.length ? <fieldset className="host-creation" disabled={busy || failed}>
      <NewPaiAvatar value={avatar??defaultAvatar} lang={lang} ella={false} change={setAvatar}/>
      <Target nodes={nodes} selected={target??""} select={select} lang={lang}/>
      <input value={name} onChange={e=>rename(e.target.value)} aria-label={zh?"派派名称":"Pai name"} placeholder={zh?"输入名字":"Enter a name"}/>
    </fieldset> : <p>{zh?"暂无可用设备":"No devices available"}</p>}
    {failed&&<p role="alert">{zh?"创建结果待确认，请先检查派派列表。":"Check your Pai list to confirm creation."}</p>}
  </Modal>;
}
