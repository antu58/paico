import { cloudName } from "#workspace";
import {createContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode} from "react";
import {api} from "../api";
import {HostAcquisition,useHostAcquisition} from "./useHostAcquisition";
import {hostExtensions} from "#host-mode";
import type {HostNode} from "../api/hostCommands";
import type {RunnerStartup,Workspace} from "../api/models";
import type {Lang} from "../preferences";
import {desktop} from "../desktop";
import type {Mutate} from "./BotView";
import {DesktopHostSetup, HostGuide} from "./HostSetup";
import {CreateHostedPai} from "./PaiSetup";
import {useToast} from "./Toast";
import {AddDevice,useHostBaseline,useHostDevices,useWorkspaceNode} from "./HostDevices";
import {Modal} from "./overlays";
import {readyForCreation} from "../api/hostCommands";

export type RefreshHost = (sessions?:string[])=>Promise<void>;
export const RefreshHostContext=createContext<RefreshHost | undefined>(undefined);

export function deviceName(node:HostNode,lang:Lang) {
  if (node.device_type==="cloud") return cloudName(lang,node.name);
  return node.name || (node.device_type==="server" ? "Server" : lang==="zh"?"桌面电脑":"Desktop");
}

type Props={
  runner?:RunnerStartup; retryRunner?:()=>Promise<void>; retryingRunner?:boolean;
  state:Workspace;lang:Lang;mutate:Mutate;refresh:RefreshHost;
  navigation:object;requestDevices:()=>void;openDevice:(id:string)=>void;
  connected?:boolean; canPresent:boolean; created:(id:string)=>void; children:ReactNode;
};

// The authenticated shell owns the guide. Losing a live grant disables
// actions, but never replaces the workspace or rewinds a teaching step.
export function HostRoute({state,lang,mutate,refresh,created,canPresent,connected,children,navigation,requestDevices,openDevice,
  runner,retryRunner,retryingRunner}:Props) {
  const live=useHostDevices(), baseline=useHostBaseline(), sync=api.hosts;
  const [step,setStep]=useState<"initial"|"setup"|"invite"|"create"|"closed"|"manual">("initial");
  const zh=lang==="zh";
  const localOnly=!!desktop || /\bElectron\//.test(navigator.userAgent);
  const local=useWorkspaceNode(state.nodes.find(n=>n.local && n.owned && !n.ephemeral && n.device_type==="desktop"));
  const here=local && baseline?.nodes.find(n=>n.node_id===local.node_id && n.owned && n.host_attached && n.device_type==="desktop");
  const ready=baseline?.nodes.some(readyForCreation);
  const localReady=!!here && readyForCreation(here);
  const [localHint,setLocalHint]=useState<boolean>();
  const user=state.account?.user_id;
  const show=state.show_onboarding_guide;
  const ended=show===false || state.bots.length>0;
  const {show:notify}=useToast();
  // Opening the local guide is not a dismissal. A restart during setup must offer it again.
  useEffect(()=>{
    if(!desktop?.claimSetupHint || !user || state.loading || state.offline || localHint!==undefined)return;
    let active=true;
    void desktop.claimSetupHint(user,"check").catch(()=>true).then(value=>{if(active)setLocalHint(value);});
    return ()=>{active=false;};
  },[user,state.loading,state.offline,localHint]);
  function finishLocal(){
    setLocalHint(false);
    void desktop?.claimSetupHint?.(user!).catch(()=>
      notify(zh?"未能保存本机设置，下次登录时可能再次提示。":"Couldn’t save this choice on this computer. The prompt may appear next time.",{tone:"error"}));
  }
  useEffect(()=>{
    if(localHint && localReady && !state.offline)finishLocal();
  },[localHint,localReady,state.offline]);
  const dismissal=useRef<AbortController>(undefined);
  const pending=useRef(false);
  useLayoutEffect(()=>()=>dismissal.current?.abort(),[]);
  function saveDismissal(){
    if(!api.hostCommands || dismissal.current)return;
    const request=dismissal.current=new AbortController();
    pending.current=false;
    void api.hostCommands.dismissGuide(request.signal).catch(()=>{
      if(request.signal.aborted)return;
      dismissal.current=undefined;
      pending.current=true;
      notify(zh?"未能同步教学状态，下次登录时可能再次显示。":"Couldn’t save this choice. The guide may appear next time.",{tone:"error"});
    });
  }
  useEffect(()=>{
    if(connected && pending.current && !ended)saveDismissal();
  },[connected]);
  useEffect(()=>{
    if(step==="manual"){if(ready)setStep("closed");return;}
    if(step==="closed")return;
    if(!canPresent)return setStep("closed");
    if(step==="create")return;
    if(step==="initial"){
      if(state.offline || (localOnly && (!baseline || localHint===undefined)))return;
      if(document.querySelector("dialog[open]"))return setStep("closed");
    }
    if(localHint && !localReady){
      // Registration identifies this computer. Its first report may already have a ready agent.
      if(!local && runner && runner!=="failed")return;
      return setStep("setup");
    }
    if(ended)return setStep("closed");
    if(step==="initial"){
      if(show===true && (ready || !localOnly))setStep(ready?"invite":"setup");
    }else if(step==="setup" && ready)setStep(localOnly && show!==true?"closed":"invite");
  },[step,show,ended,state.offline,canPresent,ready,localOnly,localHint,localReady,local,runner,baseline]);
  function close(){
    setStep("closed");
    if(localOnly && (step==="setup" || step==="manual"))finishLocal();
    else if(step!=="manual")saveDismissal();
  }
  // Retire acquisition callbacks with the originating guide. The daily
  // device banner still navigates to its exact confirmed destination.
  const scope=useMemo(()=>({}),[navigation,step]);
  const acquisition=useHostAcquisition(sync,scope,state,live,requestDevices,id=>{
    if(step==="setup")return;
    if(step==="manual")setStep("closed");
    openDevice(id);
  });
  const addDevice=useMemo(()=>()=>setStep("manual"),[]);
  const common={lang,close};
  let guide:ReactNode;
  if(step==="create"){
    guide=<CreateHostedPai lang={lang} bots={state.bots} refresh={refresh} close={close}
      guide={{ended,retire:()=>setStep("closed"),preferred:localOnly?local?.node_id:undefined}}
      created={id=>{close();if(canPresent)created(id);}}/>;
  }else if(!ended && step==="invite"){
    guide=<Modal className="host-onboarding" title={zh?"使用教学":"Getting started"}
      closeLabel={zh?"关闭":"Close"} close={close} footer={<>
        <button className="secondary ghost" onClick={close}>{zh?"暂不":"Not now"}</button>
        <button className="primary" onClick={()=>setStep("create")}>{zh?"新建派派":"New Pai"}</button>
      </>}>
      <p>{zh?"现在创建一个派派吗？给它取个名字，告诉它你需要什么帮助。":"Create your first Pai? Give it a name and tell it how it can help."}</p>
    </Modal>;
  }else if(step==="manual" || (step==="setup" && (localOnly || !ended))){
    if(!localOnly)guide=<HostGuide {...common} extensions={sync && hostExtensions(sync)}/>;
    else if(local && here && runner!=="failed" && !retryingRunner){
      const enabled=!state.offline && here.online && sync?.deviceDisplay?.nodes.includes(here)===true && here.capabilities.manage_cli && here.capabilities.configure_agents;
      guide=<DesktopHostSetup {...common} node={local} user={state.account!.user_id} enabled={enabled}
        loginAllowed={!state.offline && here.online && here.supports_terminal && here.capabilities.manage_cli && here.capabilities.configure_agents}
        toggle={async(engine,value)=>enabled && sync?.confirmed?.nodes.includes(here)===true &&
          mutate({type:"node.agent.enable",node_id:local.node_id,engine,enabled:value})}/>;
    }else guide=<DesktopHostSetup {...common} retry={retryRunner}
      status={retryingRunner?"retrying":runner==="failed"?"start_failed":runner==="ready"?"connecting":"starting"}/>;
  }
  return <HostAcquisition.Provider value={acquisition.accept}>
    <AddDevice.Provider value={addDevice}>{children}</AddDevice.Provider>
    {guide}
  </HostAcquisition.Provider>;
}
