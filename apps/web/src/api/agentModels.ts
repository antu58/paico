import type { Agent, AgentCapability, AgentModel, AgentModelList } from "./models";
const labels:Record<string,[string,string]>={
  off:["关闭","Off"], minimal:["极低","Minimal"], low:["低","Low"], medium:["中","Medium"],
  high:["高","High"], xhigh:["极高","Extra High"], max:["最大","Max"], ultra:["超高","Ultra"], persistent:["持续","Persistent"],
};

// Labels never determine capability. The selected installation declares its own IDs.
const validLevel=(id:string)=>/^[a-z][a-z0-9_-]{0,31}$/.test(id);
export function declaredLevels(ids:string[]) {
  return [...new Set(ids.filter(validLevel))].slice(0,32);
}
export function thinkingLabel(id:string,lang:"zh"|"en") {
  if(Object.hasOwn(labels,id))return labels[id][lang==="zh"?0:1];
  return validLevel(id) ? id : lang==="zh" ? "不可用" : "Unavailable";
}

const defaultSpeed:[string,string]=["标准","Standard"];
const levels:Record<string,[string,string]>={
  standard:defaultSpeed,default:defaultSpeed,normal:defaultSpeed,fast:["快速","Fast"],
  flex:["弹性","Flex"],batch:["批量","Batch"],turbo:["极速","Turbo"],
  none:["无","None"],auto:["自动","Auto"],
};
export function modelSpeed(key:string) {
  return key==="priority" ? "fast" : key==="default" || key==="normal" ? "standard" : key;
}
export function levelLabel(key:string,lang:"zh"|"en") {
  key=modelSpeed(key);
  return Object.hasOwn(levels,key) ? levels[key][lang==="zh"?0:1] : thinkingLabel(key,lang);
}
export const supportedLevels=(model?:AgentModel)=>declaredLevels(model?.supported_thinking_levels ?? []);
export const probeCatalog=(probe?:AgentCapability):AgentModelList=>({data:probe?.models||[],default_model:probe?.default_model,default_thinking:probe?.default_thinking});
export function effectiveConfig(agent:Pick<Agent,"model"|"thinking">,catalog:AgentModelList) {
  const model=agent.model||catalog.default_model||catalog.data.find(m=>m.is_default)?.id||catalog.data[0]?.id||"";
  const entry=catalog.data.find(m=>m.id===model),levels=supportedLevels(entry);
  const thinking=agent.thinking ||
    [entry?.default_thinking,catalog.default_thinking,levels[0]].find(v=>v&&levels.includes(v))||"";
  return {model,thinking,levels};
}

export const deviceEngineNames = {
  codex: "Codex", claude: "Claude Code", gemini: "Gemini CLI", agy: "Agy", zcode: "ZCode",
  copilot: "GitHub Copilot CLI", cursor: "Cursor CLI", kimi: "Kimi Code CLI",
  "pi-agent": "Pi Agent", opencode: "OpenCode", qwen: "Qwen Code",
};
export const supportedAgents = (["codex","claude","agy","gemini","zcode","copilot","cursor","kimi","pi-agent","opencode","qwen"] as const)
  .map(engine=>({engine,name:deviceEngineNames[engine]}));
export const previewAgentProbes:AgentCapability[]=supportedAgents.map(({engine},index)=>index>=5?{
  engine,found:true,runnable:true,available:true,status:"available",version:"1.0.0",default_model:engine+"/standard",models:[{id:engine+"/standard"}]
}:({
  engine,found:index!==4,runnable:index===0||index===2||index===3,available:index===0||index===2||index===3,
  status:index===4?"not_installed":index===1?"unavailable":"available",...(index!==4?{version:"1.0.0"}:{}),
  default_model:engine+"/standard",default_thinking:"medium",models:[{id:engine+"/standard",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"medium"},{id:engine+"/fast",supported_thinking_levels:["off"],default_thinking:"off"},...(engine==="codex"?[{id:"gpt-6.2-sol",supported_thinking_levels:["low","medium","high","xhigh"],default_thinking:"xhigh"}]:[])]
}));
