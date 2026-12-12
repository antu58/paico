import type { ChatResources, Agent, AgentCapability, ManagedModel, ManagedModelList, Node } from "./models";
export const isBuiltinAgent=(node:Pick<Node,"type">,agent:Agent)=>Boolean(agent.is_builtin||agent.kind==="builtin_pi"||(node.type==="cloud"&&agent.kind==="pi"));
export const isReadyAgent=(agent:Agent)=>agent.enabled&&agent.ready!==false&&agent.runnable!==false&&agent.auth_status!=="unauthenticated";
const labels:Record<string,[string,string]>={off:["关闭","Off"],minimal:["极低","Minimal"],low:["低","Low"],medium:["中","Medium"],high:["高","High"],xhigh:["极高","Extra High"],max:["最大","Max"]};
export const thinkingLabel=(level:string,lang:"zh"|"en")=>labels[level]?.[lang==="zh"?0:1]||labels.off[lang==="zh"?0:1];
export const supportedLevels=(model?:ManagedModel)=>model?.supported_thinking_levels?.filter(level=>Boolean(labels[level]))||[];
export const probeCatalog=(probe?:AgentCapability):ManagedModelList=>({data:probe?.models||[],default_model:probe?.default_model,default_thinking:probe?.default_thinking});
export function effectiveConfig(agent:Pick<Agent,"model"|"thinking">,catalog:ManagedModelList) {
  const model=agent.model||catalog.default_model||catalog.data.find(m=>m.is_default)?.id||catalog.data[0]?.id||"";
  const entry=catalog.data.find(m=>m.id===model),levels=supportedLevels(entry);
  const thinking=agent.thinking&&levels.includes(agent.thinking)?agent.thinking:
    [entry?.default_thinking,catalog.default_thinking,levels[0]].find(v=>v&&levels.includes(v))||"off";
  return {model,thinking,levels};
}

export const previewModelCatalog:ManagedModelList={default_model:"preview/standard",default_thinking:"medium",data:[
  {id:"preview/standard",name:"Standard",is_default:true,supported_thinking_levels:["off","low","medium","high"],default_thinking:"medium"},
  {id:"preview/reasoning",name:"Reasoning",supported_thinking_levels:["medium","high","xhigh","max"],default_thinking:"high"},
  {id:"preview/fast",name:"Fast",supported_thinking_levels:["off"],default_thinking:"off"},
]};
export const supportedAgents = [{engine:"codex",name:"Codex"},{engine:"claude",name:"Claude Code"},{engine:"agy",name:"Agy"},{engine:"pi",name:"Pi"},{engine:"zcode",name:"ZCode"}] as const;
export const previewAgentProbes:AgentCapability[]=supportedAgents.map(({engine},index)=>({
  engine,found:index!==4,runnable:index===0||index===2||index===3,available:index===0||index===2||index===3,
  status:index===4?"not_installed":index===1?"unavailable":"available",...(index!==4?{version:"1.0.0"}:{}),
  default_model:engine+"/standard",default_thinking:"medium",models:[{id:engine+"/standard",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"medium"},{id:engine+"/fast",supported_thinking_levels:["off"],default_thinking:"off"},...(engine==="codex"?[{id:"gpt-6.2-sol",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"xhigh"}]:[])]
}));

export const previewChatResources: ChatResources = {
  chat_defaults:{engine:"pi",model:"",thinking:"",effective_engine:"pi",
    effective_model:previewModelCatalog.default_model!,effective_thinking:previewModelCatalog.default_thinking!,available:true},
  agents: [
  {engine:"pi", found:true, runnable:true, available:true, models:previewModelCatalog.data, default_model:previewModelCatalog.default_model},
  ...previewAgentProbes.filter(a => a.engine !== "pi"),
]};
