import {authorizedFetch,authGeneration} from "./auth";
import {supportedLevels} from "./agentModels";
import {matchesOption,selection,type ModelSelection,type HostSnapshot} from "./hostSnapshot";

export type HostNode = HostSnapshot["nodes"][number];
export type ChatChoice = {engine:string; model:string; thinking:string};
type Current = () => HostSnapshot | undefined;

function chatAgents(node:HostNode) {
  if (!node.online || !node.host_ready || !node.capabilities.chat || node.device_type==="cloud") return [];
  return node.agent_probes.filter(p=>p.managed && p.found && p.runnable && p.available && p.supports_chat &&
    ["ready","update_available"].includes(p.status) && node.agents.some(a=>a.engine===p.engine &&
      a.enabled && a.ready && ["authenticated","not_required"].includes(a.auth_status)));
}

export function choices(node:HostNode) {
  return node.capabilities.configure_chat ? chatAgents(node) : [];
}

export function readyForCreation(node:HostNode) {
  // The abbreviated onboarding projection has no probe catalog.
  return node.host_ready && (node.host_protocol===undefined || node.device_type==="cloud" || chatAgents(node).length>0);
}

export function validHostChoice(engines:ReturnType<typeof choices>,chat:ChatChoice) {
  const probe=engines.find(p=>p.engine===chat.engine);
  if(!probe)return false;
  if(!chat.model)return !chat.thinking;
  const model=probe.models.find(m=>m.id===chat.model);
  return !!model && (model.supported_thinking_levels.length ? supportedLevels(model).includes(chat.thinking) : !chat.thinking);
}

export function validName(name:string) {
  return !!name.trim() && Array.from(name.trim()).length<=60 && !/\p{Cc}/u.test(name.trim());
}

export function hostCommands(base:string,current:Current) {
  const root=base.replace(/\/$/,"")+"/api/v1/";
  async function send(path:string,method:string,body:unknown,signal:AbortSignal,headers?:Record<string,string>) {
    const generation=authGeneration();
    const response=await authorizedFetch(root+path,{
      method,cache:"no-store",redirect:"error",headers:{"Content-Type":"application/json",...headers},
      body:JSON.stringify(body),signal:AbortSignal.any([signal,AbortSignal.timeout(30_000)]),
    },false);
    const data=await response.json().catch(()=>undefined);
    signal.throwIfAborted();
    if(generation!==authGeneration())throw new DOMException("Account changed","AbortError");
    return {status:response.status,data};
  }
  return {
    async create(name:string,node:string,signal:AbortSignal,avatar?:string) {
      const snapshot=current();
      if(!validName(name) || snapshot?.onboarding.stage!=="complete" || !snapshot.nodes.some(n=>n.node_id===node && readyForCreation(n)))throw Error("No ready host");
      const {status,data}=await send("bots","POST",{name:name.trim(),host_node_id:node,avatar},signal);
      if(status!==201 || typeof data?.id!=="string" || !/^[a-f0-9]{32}$/.test(data.id) || data.host_node_id!==node)
        throw Error("Creation unconfirmed");
      return data.id as string;
    },
    async first(name:string,node:string,signal:AbortSignal,avatar?:string) {
      const snapshot=current();
      if (!validName(name) || !snapshot?.onboarding.can_create_first || !snapshot.nodes.some(n=>n.node_id===node && readyForCreation(n))) return "rejected";
      const {status,data}=await send("bots/first","POST",{name:name.trim(),host_node_id:node,avatar},signal);
      // A lost ACK or another device winning must never unlock a different intent.
      if(status===409 && data?.code==="HOST_AGENT_UNAVAILABLE")return "agent_unavailable";
      if(status===400 && data?.code==="INVALID_INPUT" || status===403 ||
        status===404 && data?.code==="HOST_NOT_FOUND" || status===409 && ["HOST_UNSUPPORTED","PAI_HOST_OFFLINE","HOST_STORAGE_UNAVAILABLE"].includes(data?.code) ||
        (status===409 && data?.accepted===false && data.code!=="FIRST_PAI_EXISTS"))return "rejected";
      return "confirm";
    },
    async sessions(id:string,signal:AbortSignal) {
      if(current()?.onboarding.first_bot_id!==id)throw Error("Unknown Pai");
      const {status,data}=await send("bots/"+id+"/sessions","GET",undefined,signal);
      if(status!==200 || !Array.isArray(data?.items))throw Error("Sessions unavailable");
      return data.items.map((s:{id:string})=>{
        if(typeof s?.id!=="string" || !/^[a-f0-9]{32}$/.test(s.id))throw Error("Invalid session");
        return s.id;
      }) as string[];
    },
    async deviceModel(node:HostNode,target:"chat"|"worker",value:ModelSelection,signal:AbortSignal) {
      const host=current()?.nodes.find(n=>n.node_id===node.node_id);
      const chat=target==="chat";
      if(!host?.owned || !host.online || !host.host_revision || host.host_revision!==node.host_revision ||
         !["desktop","server"].includes(host.device_type) || !value.engine ||
         !(chat ? host.capabilities.configure_chat : host.capabilities.configure_agents) ||
         !host.model_catalog?.some(m=>(chat ? m.supports_chat : m.supports_worker) && matchesOption(value,m)))
        throw Error("Model unavailable");
      const field=chat ? "default_chat_model" : "default_worker_model";
      const model=selection(value);
      const {status,data}=await send("nodes/"+host.node_id,"PATCH",{[field]:model},signal);
      if(status!==200 || data?.node_id!==host.node_id || JSON.stringify(selection(data[field]))!==JSON.stringify(model))
        throw Object.assign(Error("Choice unconfirmed"),{status});
    },
    async chooseModel(bot:HostSnapshot["bots"][number],revision:string,value:ModelSelection|null,signal:AbortSignal) {
      const state=current();
      const pai=state?.bots.find(b=>b.id===bot.id);
      const node=state?.nodes.find(n=>n.node_id===bot.host_node_id);
      if(!node?.online || !node.owned || !node.capabilities.chat || !node.capabilities.configure_chat || node.host_revision!==revision ||
          (node.device_type==="cloud" && (!node.managed_models || !state?.onboarding.extensions.node_detail || value?.engine)) ||
          !pai || pai.host_epoch!==bot.host_epoch || pai.host_node_id!==bot.host_node_id || pai.availability==="moving" ||
          !node.model_catalog || (value!==null && !node.model_catalog.some(m=>m.supports_chat && matchesOption(value,m))))
        throw Error("Model unavailable");
      const chat_model=selection(value);
      const {status,data}=await send("bots/"+pai.id,"PATCH",{chat_model},signal,
        {"X-Pai-Host-Epoch":String(pai.host_epoch),"X-Pai-Host-Revision":revision});
      if(status!==200 || data?.id!==pai.id || data.host_epoch!==pai.host_epoch || data.host_node_id!==node.node_id ||
          JSON.stringify(selection(data.chat_model))!==JSON.stringify(chat_model))
        throw Object.assign(Error("Choice unconfirmed"),{status});
    },
    async choose(id:string,epoch:number,revision:string,chat:ChatChoice|null,signal:AbortSignal) {
      const state=current();
      const bot=state?.bots.find(b=>b.id===id);
      const node=state?.nodes.find(n=>n.node_id===bot?.host_node_id);
      if(!node || !bot || bot.host_epoch!==epoch || node.host_revision!==revision ||
          bot.availability==="moving" || !node.online || !node.capabilities.configure_chat)throw Error("Host changed");
      if(chat && !validHostChoice(choices(node),chat))throw Error("Invalid selection");
      const {status,data}=await send("bots/"+id,"PATCH",{chat:chat && {engine:chat.engine,model:chat.model,thinking:chat.thinking}},signal,
        {"X-Pai-Host-Epoch":String(epoch),"X-Pai-Host-Revision":revision});
      if(status!==200 || data?.id!==id || data.host_epoch!==epoch || data.host_node_id!==node.node_id)
        throw Error("Choice unavailable");
    },
  };
}
