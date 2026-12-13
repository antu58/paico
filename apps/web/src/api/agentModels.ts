import { cloudEngineNames } from "./cloudAgents";
import type { ChatResources, Agent, AgentCapability, AgentModel, AgentModelList } from "./models";
export const isReadyAgent=(agent:Agent)=>agent.enabled&&agent.ready!==false&&agent.runnable!==false&&agent.auth_status!=="unauthenticated";
const labels:Record<string,[string,string]>={off:["关闭","Off"],minimal:["极低","Minimal"],low:["低","Low"],medium:["中","Medium"],high:["高","High"],xhigh:["极高","Extra High"],max:["最大","Max"]};
export const thinkingLabel=(level:string,lang:"zh"|"en")=>labels[level]?.[lang==="zh"?0:1]||labels.off[lang==="zh"?0:1];
export const supportedLevels=(model?:AgentModel)=>model?.supported_thinking_levels?.filter(level=>Boolean(labels[level]))||[];
export const probeCatalog=(probe?:AgentCapability):AgentModelList=>({data:probe?.models||[],default_model:probe?.default_model,default_thinking:probe?.default_thinking});
export function effectiveConfig(agent:Pick<Agent,"model"|"thinking">,catalog:AgentModelList) {
  const model=agent.model||catalog.default_model||catalog.data.find(m=>m.is_default)?.id||catalog.data[0]?.id||"";
  const entry=catalog.data.find(m=>m.id===model),levels=supportedLevels(entry);
  const thinking=agent.thinking&&levels.includes(agent.thinking)?agent.thinking:
    [entry?.default_thinking,catalog.default_thinking,levels[0]].find(v=>v&&levels.includes(v))||"off";
  return {model,thinking,levels};
}

export const supportedAgents = (["codex","claude","agy","gemini","zcode","copilot","cursor","kimi"] as const)
  .map(engine=>({engine,name:cloudEngineNames[engine]}));
export const previewAgentProbes:AgentCapability[]=supportedAgents.map(({engine},index)=>index>=5?{
  engine,found:true,runnable:true,available:true,status:"available",version:"1.0.0",default_model:engine+"/standard",models:[{id:engine+"/standard"}]
}:({
  engine,found:index!==4,runnable:index===0||index===2||index===3,available:index===0||index===2||index===3,
  status:index===4?"not_installed":index===1?"unavailable":"available",...(index!==4?{version:"1.0.0"}:{}),
  default_model:engine+"/standard",default_thinking:"medium",models:[{id:engine+"/standard",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"medium"},{id:engine+"/fast",supported_thinking_levels:["off"],default_thinking:"off"},...(engine==="codex"?[{id:"gpt-6.2-sol",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"xhigh"}]:[])]
}));

export const previewChatResources: ChatResources = {
  chat_defaults:{engine:"codex",model:"",thinking:"",effective_engine:"codex",
    effective_model:"codex/standard",effective_thinking:"medium",available:true},
  agents:previewAgentProbes,
};
