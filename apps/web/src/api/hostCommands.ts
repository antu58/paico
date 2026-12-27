import {authorizedFetch,authGeneration} from "./auth";
import {supportedLevels} from "./agentModels";
import {matchesOption,modelOption,setupStatus,selection,type ModelSelection,type HostSnapshot} from "./hostSnapshot";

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

export function configuredForPai(node:HostNode) {
  return node.is_cloud_pc || (node.has_configured_agent ?? (node.host_configured && !node.all_agents_disabled &&
    node.agents.some(a=>a.enabled && a.ready && ["authenticated","not_required"].includes(a.auth_status))));
}

export function readyForCreation(node:HostNode) {
  return node.owned && node.host_attached && !node.ephemeral && node.online && node.capabilities.chat &&
    (node.is_cloud_pc || !node.all_agents_disabled && configuredForPai(node)) && (node.ready_for_bots ?? (node.is_cloud_pc ? node.host_ready : chatAgents(node).length>0));
}

export class PaiRejected extends Error {}
export type CreatePai = {name:string;purpose:string;host_node_id:string;avatar?:string;idempotency_key:string};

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

export function canRegisterModels(node:HostNode) {
  return node.owned && node.online && node.model_catalog!==null && ["desktop","server"].includes(node.device_type) &&
    node.capabilities.configure_agents===true && node.capabilities.register_models===true;
}

export function validProviderName(name:string) {
  return typeof name==="string" && validName(name) && !/[\p{Cc}\u2028\u2029]/u.test(name);
}

// Same public ID grammar as ValidAgentModelID. Provider keys additionally exclude '/'.
export function validModelId(id:string) {
  return typeof id==="string" && /^[A-Za-z0-9_][A-Za-z0-9_.:/+@-]{0,199}$/.test(id) && !/\.\.|:\/\/|^.:\//.test(id);
}

// Only write selection fields, never labels, inheritance, or legacy read aliases.
function modelBody({provider,model,engine,thinking,speed,permission}:ModelSelection) {
  return {provider,model,engine,thinking,speed,permission};
}

function confirmedModel(raw:unknown,requested:ModelSelection|null) {
  const saved=selection(raw);
  if(!saved || !requested)return saved===requested;
  return saved.provider===requested.provider && saved.engine===requested.engine && saved.model===requested.model &&
    (saved.thinking===requested.thinking || !requested.thinking && saved.thinking==="off") &&
    saved.permission===requested.permission && (saved.speed===requested.speed || !requested.speed && saved.speed==="standard");
}

const registrationCodes=["INVALID_INPUT","HOST_MODEL_UNSUPPORTED","HOST_MODEL_UNAVAILABLE",
  "HOST_FORBIDDEN","HOST_NOT_FOUND","HOST_MANAGED","PAI_HOST_OFFLINE"];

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
    async dismissGuide(signal:AbortSignal) {
      const {status,data}=await send("workspace/onboarding","PATCH",{dismissed:true},signal);
      if(status!==200 || data?.show_onboarding_guide!==false)throw Error("Guide dismissal unconfirmed");
    },
    async create({name,purpose,host_node_id,avatar,idempotency_key}:CreatePai,signal:AbortSignal) {
      if(!validName(name) || !purpose.trim() || !idempotency_key ||
         !current()?.nodes.some(n=>n.node_id===host_node_id && readyForCreation(n)))throw new PaiRejected("No ready device");
      const {status,data}=await send("bots","POST",{name:name.trim(),purpose:purpose.trim(),host_node_id,avatar,idempotency_key},signal);
      if([400,403,404,409,422].includes(status))throw new PaiRejected("Creation rejected");
      if(status<200 || status>=300 || typeof data?.id!=="string" || !/^[a-f0-9]{32}$/.test(data.id) || data.host_node_id!==host_node_id)
        throw Error("Creation unconfirmed");
      return {id:data.id as string,status:setupStatus(data.setup_status)};
    },
    async retrySetup(id:string,signal:AbortSignal) {
      const snapshot=current();
      const bot=snapshot?.bots.find(b=>b.id===id);
      if(bot?.setup_status!=="failed" || !snapshot?.nodes.some(n=>n.node_id===bot.host_node_id && readyForCreation(n)))
        throw Error("Setup unavailable");
      const {status}=await send("bots/"+id+"/retry-setup","POST",undefined,signal);
      if(status<200 || status>=300)throw Error("Retry failed");
    },
    async registerModel(node:HostNode,value:ModelSelection & {provider_name:string},signal:AbortSignal) {
      const {engine,provider,model,provider_name,thinking,speed}=value;
      const sameSource=(m:ModelSelection)=>m.engine===engine && m.provider===provider;
      const allowed=(host:HostNode)=>canRegisterModels(host) && host.agents.some(a=>a.engine===engine && a.enabled) &&
        !host.model_catalog?.some(m=>sameSource(m) && m.custom_provider!==true);
      if(!current()?.nodes.includes(node) || !allowed(node))
        throw Object.assign(Error("Registration unavailable"),{code:"HOST_MODEL_UNAVAILABLE"});
      const option=node.model_catalog?.find(m=>sameSource(m) && m.model===model);
      if(!engine || !validModelId(provider) || provider.includes("/") || !validModelId(model) || !validProviderName(provider_name) ||
         (option ? !matchesOption(value,option) : thinking!==undefined || speed!==undefined))
        throw Object.assign(Error("Invalid registration"),{code:"INVALID_INPUT"});
      const body={...modelBody(value),provider_name:provider_name.trim()};
      const {status,data}=await send("nodes/"+node.node_id+"/models","PUT",body,signal);
      if(status!==200)throw Object.assign(Error("Registration rejected"),{status,
        code:registrationCodes.includes(data?.code) ? data.code : undefined});
      const saved=modelOption(data);
      const live=current()?.nodes.find(n=>n.node_id===node.node_id);
      if(!live || live.host_revision!==node.host_revision || !allowed(live) ||
         !saved.custom_provider || !sameSource(saved) || saved.model!==model || saved.provider_label!==body.provider_name ||
         (thinking && (saved.thinking!==thinking || !saved.thinking_levels.includes(thinking))) ||
         (speed && (saved.speed!==speed || !saved.speed_levels.includes(speed))))
        throw Error("Registration unconfirmed");
      return saved;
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
      const model=modelBody(value);
      const {status,data}=await send("nodes/"+host.node_id,"PATCH",{[field]:model},signal);
      if(status!==200 || data?.node_id!==host.node_id || !confirmedModel(data[field],model))
        throw Object.assign(Error("Choice unconfirmed"),{status});
    },
    async chooseModel(bot:HostSnapshot["bots"][number],revision:string,value:ModelSelection|null,signal:AbortSignal) {
      const state=current();
      const pai=state?.bots.find(b=>b.id===bot.id);
      const node=state?.nodes.find(n=>n.node_id===bot.host_node_id);
      if(!node?.online || !node.owned || !node.capabilities.chat || !node.capabilities.configure_chat || node.host_revision!==revision ||
          (node.device_type==="cloud" ? !node.managed_models || !state?.onboarding.extensions.node_detail || value?.engine!==undefined : value && !value.engine) ||
          !pai || pai.host_epoch!==bot.host_epoch || pai.host_node_id!==bot.host_node_id || pai.availability==="moving" ||
          !node.model_catalog || (value!==null && !node.model_catalog.some(m=>m.supports_chat && matchesOption(value,m))))
        throw Error("Model unavailable");
      const chat_model=value && modelBody(value);
      const {status,data}=await send("bots/"+pai.id,"PATCH",{chat_model},signal,
        {"X-Pai-Host-Epoch":String(pai.host_epoch),"X-Pai-Host-Revision":revision});
      if(status!==200 || data?.id!==pai.id || data.host_epoch!==pai.host_epoch || data.host_node_id!==node.node_id ||
          !confirmedModel(data.chat_model,chat_model))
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
