import type { ModelSelection } from "../api/hostSnapshot";
import "./service-marks.css";

// Product and provider IDs overlap. Keep their identities separate.
const engines = {
  codex:"codex", claude:"claudecode", agy:"antigravity", gemini:"geminicli", copilot:"githubcopilot",
  cursor:"cursor", kimi:"kimi", "pi-agent":"pi", opencode:"opencode", qwen:"qwen",
};
const providers = {
  openai:"chatgpt", "openai-codex":"chatgpt", google:"google", github:"github", "github-copilot":"githubcopilot",
};
function lookup(map:Record<string,string>,key?:string) {
  return key && Object.hasOwn(map,key) ? map[key] : undefined;
}
export const engineMark=(id?:string)=>lookup(engines,id);
export const serviceMark=(id?:string)=>lookup(providers,id);
export function ServiceMark({provider,engine}:{provider?:string;engine?:string}) {
  const mark=engine ? engineMark(engine) : serviceMark(provider);
  return mark ? <i className="service-mark" data-mark={mark} aria-hidden/> : null;
}

const legacySources={codex:"openai",claude:"anthropic",agy:"google",gemini:"google",copilot:"copilot",
  cursor:"cursor",kimi:"moonshot",opencode:"opencode",qwen:"qwen"};
export function agentModelMark(engine?:string,model?:string) {
  const provider=lookup(legacySources,engine);
  return provider && model ? modelBrand({provider,engine,model}) : undefined;
}

// Match the effective ID. Agy and Copilot can serve several model families.
export function modelBrand({provider,engine,model,custom_provider}:ModelSelection & {custom_provider?:boolean}) {
  if(custom_provider)return;
  const id=model.toLowerCase();
  const parts=provider==="openrouter" ? id.split("/") : [provider,id];
  if(parts.length!==2)return;
  const [source,name]=parts;
  const multi=["github-copilot","copilot","cursor","opencode"].includes(provider) ||
    (provider==="google" && (!engine || engine==="agy"));
  const matches=(family:string,...sources:string[])=>(multi || sources.includes(source)) &&
    new RegExp(`^${family}(?:[.:-][a-z0-9._:-]+)?$`).test(name);
  if(source==="anthropic" && ["opus","sonnet","haiku"].includes(name))return "claude";
  if(matches("(?:gpt-(?:[0-9]+o?|oss)|o[134])","openai","openai-codex"))return "chatgpt";
  if(matches("claude-(?:[0-9]+|opus|sonnet|haiku|fable)","anthropic"))return "claude";
  if(matches("gemini-(?:[0-9]+|pro|flash)","google"))return "gemini";
  if(matches("deepseek-(?:chat|reasoner|coder|[vr][0-9]+)","deepseek"))return "deepseek";
  if(matches("qwen(?:[0-9]+|-(?:coder|plus|max|turbo))","alibaba","qwen"))return "qwen";
  if(matches("kimi-(?:k[0-9]+|for-coding)","moonshot","moonshotai","kimi-coding"))return "kimi";
  if(matches("grok-(?:[0-9]+|code)","xai","x-ai"))return "grok";
  if(matches("minimax-m[0-9]+","minimax"))return "minimax";
}
