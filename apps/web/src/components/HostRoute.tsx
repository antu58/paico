import {createContext, useEffect, useState, type ReactNode} from "react";
import {api} from "../api";
import {HostAcquisition,useHostAcquisition} from "./useHostAcquisition";
import {hostExtensions} from "../api/hostMode";
import type {HostNode} from "../api/hostCommands";
import type {RunnerStartup,Workspace} from "../api/models";
import type {Lang,ResolvedTheme} from "../preferences";
import {desktop} from "../desktop";
import type {Mutate} from "./BotView";
import {DesktopHostSetup, HostGuide, HostWaiting} from "./HostSetup";
import {useHostDevices} from "./HostDevices";
import {Modal} from "./overlays";
import {readyForCreation} from "../api/hostCommands";

export type RefreshHost = (sessions?:string[])=>Promise<void>;
export const RefreshHostContext=createContext<RefreshHost | undefined>(undefined);

export function deviceName(node:HostNode,lang:Lang) {
  return node.name || (node.device_type==="server" ? "Server" : node.device_type==="cloud"
    ? lang==="zh"?"云电脑":"Cloud Computer" : lang==="zh"?"桌面电脑":"Desktop");
}

type Props={
  runner?:RunnerStartup; retryRunner?:()=>Promise<void>; retryingRunner?:boolean;
  state:Workspace; theme:ResolvedTheme;lang:Lang;mutate:Mutate;refresh:RefreshHost;
  navigation:object;requestDevices:()=>void;openDevice:(id:string)=>void;
  offerCreation:boolean; create:()=>void; children:ReactNode; offlineNotice:ReactNode;
};

export function HostRoute({state,theme,lang,mutate,refresh,create,offerCreation,children,offlineNotice,navigation,requestDevices,openDevice,
  runner,retryRunner,retryingRunner}:Props) {
  const live=useHostDevices(), sync=api.hosts;
  // Keep the last page while SSE catches up. Only a live grant permits actions.
  const hosts=live ?? sync?.snapshot;
  const setup=hosts?.onboarding;
  const local=desktop && state.nodes.find(n=>n.local && n.owned && n.device_type==="desktop");
  const here=local && hosts?.nodes.find(n=>n.node_id===local.node_id && n.owned && n.host_attached);
  const [skipped,skip]=useState(false);
  const [dismissed,dismiss]=useState(false);
  const [entered,enter]=useState(false);
  const zh=lang==="zh";
  const account=state.account!.user_id;
  const localID=local?.node_id;
  const acquisition=useHostAcquisition(sync,navigation,state,live,requestDevices,openDevice);
  const wrap=(body:ReactNode)=><HostAcquisition.Provider value={acquisition.accept}>
    {body}
  </HostAcquisition.Provider>;
  const common={theme,lang,refresh};
  useEffect(()=>skip(false),[localID]);
  useEffect(()=>{if(live?.bots.length && state.bots.length)dismiss(false);},[live,state.bots.length]);
  const hasHistory=state.bots.length>0 || state.sessions.length>0;
  const optional=here && !here.host_configured && !skipped && setup?.configured_host_node_ids.length;
  const canSetUp=local && (!runner || runner==="ready") && here?.online && here.capabilities.manage_cli && here.capabilities.configure_agents;
  const firstLocal=here && setup?.setup_host_node_id===here.node_id;
  const toolbox=canSetUp && (setup?.stage==="host_required" || optional ||
    setup?.stage==="first_pai_required" && firstLocal && !here.host_ready);
  const ready=hosts?.nodes.some(readyForCreation);
  const workspace=entered || hasHistory || setup?.stage==="complete" || ready;
  useEffect(()=>{
    if(live && workspace && !toolbox)enter(true);
  },[live,workspace,toolbox]);
  const extensions=sync && hostExtensions(sync);
  const wait=(status:"offline"|"disabled"|"failed"|"attached")=><HostWaiting {...common} status={status}/>;
  let page:ReactNode;
  if (toolbox && (optional || !entered && !hasHistory)) {
    page=<DesktopHostSetup {...common} extensions={setup?.stage==="host_required"?extensions:undefined} user={account} node={local}
      skip={optional ? ()=>skip(true) : undefined}
      toggle={async(engine,enabled)=>!!sync?.confirmed && mutate({type:"node.agent.enable",node_id:local.node_id,engine,enabled})}/>;
  } else if (workspace) {
    const invite=offerCreation && !dismissed && !state.offline && live && ready &&
      !live.bots.length && !state.bots.length && !acquisition.waiting;
    return wrap(<>{children}
      {invite && <Modal title={zh?"创建你的第一个派派？":"Create your first Pai?"}
        closeLabel={zh?"关闭":"Close"} close={()=>dismiss(true)} footer={<>
          <button className="secondary ghost" onClick={()=>dismiss(true)}>{zh?"暂不":"Not now"}</button>
          <button className="primary" onClick={()=>{dismiss(true);create();}}>{zh?"新建派派":"New Pai"}</button>
        </>}>
        <p>{zh?"给派派取个名字，告诉它你需要什么帮助。":"Give your Pai a name and tell it how it can help."}</p>
      </Modal>}
    </>);
  } else if (state.offline) page=offlineNotice;
  else if (desktop && (runner==="pending" || runner==="failed" || retryingRunner)) {
    page=<HostWaiting {...common} status={retryingRunner?"retrying":runner==="failed"?"start_failed":"starting"}
      retry={retryRunner} extensions={extensions}/>;
  } else if (!setup) page=wait("failed");
  else if(setup.stage==="host_required") {
    page=desktop ? <HostWaiting {...common} extensions={extensions}
      status={here?.online?"attached":runner==="ready"?"connecting":"failed"}/> :
      <HostGuide {...common} extensions={extensions}/>;
  } else {
    const configured=hosts!.nodes.filter(n=>n.host_configured && (!firstLocal || n===here));
    page=wait(!configured.some(n=>n.online)?"offline":configured.some(n=>n.online && n.all_agents_disabled)?"disabled":"attached");
  }
  return wrap(<main className="host-entry" data-auth-state="signed-in" data-connection-state={state.offline?"offline":"online"}>{page}
    <button className="text-button host-sign-out" onClick={()=>void mutate({type:"account.logout"})}>{zh?"退出登录":"Sign out"}</button>
  </main>);
}
