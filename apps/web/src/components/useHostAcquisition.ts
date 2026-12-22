import {createContext,useLayoutEffect,useMemo,useState} from "react";
import {readyForCreation} from "../api/hostCommands";
import type {HostSync} from "../api/hostSync";
import {validNodeId,type HostSnapshot} from "../api/hostSnapshot";
import type {Workspace} from "../api/models";

export const HostAcquisition=createContext<((id:string)=>boolean)|undefined>(undefined);
export const acquisitionLifetime=30_000;

type Pending={id:string;before?:HostSnapshot["onboarding"];expires:number};

// The shell outlives a granted slot. Its visibility may end before the result
// arrives. Only a newer confirmed projection can authorize the destination.
export function useHostAcquisition(sync:HostSync|undefined, navigation:object, state:Workspace,
  hosts:HostSnapshot|undefined, request:()=>void, open:(id:string)=>void, name:(id:string)=>void) {
  const [pending,setPending]=useState<Pending>();
  const scope=useMemo(()=>{
    let active=false, intent:Pending|undefined;
    let timer:ReturnType<typeof setTimeout>|undefined;
    const finish=()=>{
      clearTimeout(timer);
      intent=undefined;
      if(active)setPending(undefined);
    };
    const accept=(id:string)=>{
      if(!active || !sync || intent || !validNodeId(id))return false;
      intent={id,before:sync.snapshot?.onboarding,expires:Date.now()+acquisitionLifetime};
      setPending(intent);
      timer=setTimeout(finish,acquisitionLifetime);
      request();
      return true;
    };
    return {accept,finish,owns:(value:Pending)=>active && intent===value,
      start(){active=true;return ()=>{active=false;finish();};}};
  },[sync,navigation]);
  useLayoutEffect(()=>{
    setPending(undefined);
    return scope.start();
  },[scope]);
  useLayoutEffect(()=>{
    if(!pending || !scope.owns(pending) || !hosts || hosts.onboarding===pending.before || state.offline)return;
    const {id}=pending, setup=hosts.onboarding;
    if(Date.now()>=pending.expires)return scope.finish();
    const node=hosts.nodes.find(n=>n.node_id===id);
    if(!node)return;
    if(!node.owned || !node.host_attached || node.host_protocol!==1)return scope.finish();
    const row=state.nodes.find(n=>n.node_id===id);
    if(!row || row.device_type!==node.device_type)return;
    if(!row.owned || row.ephemeral)return scope.finish();
    if(setup.stage==="complete" && state.bots.some(b=>b.bot_id===setup.first_bot_id)){
      scope.finish();
      open(id);
    }else if(setup.stage==="first_pai_required" && setup.can_create_first){
      const target=hosts.nodes.find(n=>n.node_id===setup.setup_host_node_id);
      if(!target?.owned || !readyForCreation(target))return;
      scope.finish();
      name(target.node_id);
    }
  },[scope,pending,state,hosts]);
  return {accept:scope.accept,waiting:!!pending && scope.owns(pending)};
}
