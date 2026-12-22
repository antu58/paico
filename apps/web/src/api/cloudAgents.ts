import type { Lang } from "../preferences";
export function cloudText(lang:Lang){return (zh:string,en:string)=>lang==="zh"?zh:en;}
export function cloudError(error:unknown,lang:Lang) {
  const t=cloudText(lang);
  return cloudErrorCode(error)==="INVALID_CLOUD_SELECTION"?t("模型或思考深度已不可用，请重新选择。","Model or thinking level unavailable. Choose another.")
    :t("无法保存，请重试。","Could not save. Try again.");
}
export type CloudSetup = {
  auth_mode: "user_cli" | "platform_managed";
  user_managed_models: boolean;
  setup_required: boolean;
  logged_in_count: number;
};
export const loginBrands: Record<string,string> = {
  "openai-codex":"ChatGPT", anthropic:"Claude", "github-copilot":"GitHub Copilot",
  "kimi-coding":"Kimi Code", xai:"xAI", openrouter:"OpenRouter", google:"Google",
};
export const keyBrands: Record<string,string> = {
  deepseek:"DeepSeek", qwen:"Qwen", zai:"Z.AI", minimax:"MiniMax", google:"Google Gemini",
  openai:"OpenAI", anthropic:"Anthropic", openrouter:"OpenRouter",
  "openai-completions":"OpenAI · Completions", "anthropic-messages":"Anthropic · Messages",
};
export const customKey = (provider:string) => provider==="openai-completions" || provider==="anthropic-messages";
export type LoginMethod = "browser" | "device_code" | "copy_code";
export type CloudAccount = {
  quota?: import("./models").AgentQuota;
  id: string;
  kind?:string;
  display_name?:string;
  revision?: string;
  added?: boolean;
  provider: string;
  status: "disconnected" | "ready" | "disabled" | "reauth" | "unavailable";
  methods?: LoginMethod[];
  name?: string;
  model?: string;
  base_url?: string;
};
export type CloudSelection = {account_id:string;model:string;thinking?:string};
export type CloudThinking = {state:"auto"|"explicit"|"provider_default"|"unsupported"|"unknown";value?:string};
export type EffectiveModel = {
  status:"ready"|"invalid"|"unconfigured"|"unverified";
  inherited:boolean;
  account_id:string;
  source_kind:string;
  source_display_name:string;
  model:string;
  thinking:CloudThinking;
};
export type CloudModel = {id:string;thinking?:string[];chat_thinking?:CloudThinking;exec_thinking?:CloudThinking};
export type CloudCatalog = {catalog_revision?:string;effective_bot_chat?:EffectiveModel;effective_exec?:EffectiveModel;accounts:CloudAccount[];chat:CloudSelection|null;exec?:CloudSelection|null;chat_inherited?:boolean;exec_inherited?:boolean};
export type KeyInput = {name:string;provider:string;model:string;base_url?:string;api_key:string};
export type DirectoryInput = {provider:"openai-completions";base_url:string;api_key?:string;account_id?:string;revision?:string};
export type CloudLoginSession = {
  session_id:string;
  expires_at:string;
  status:"pending"|"completed"|"failed"|"expired"|"canceled";
  flow?:"device_code"|"callback_url"|"copy_code";
  auth_url?:string;
  user_code?:string;
};
export const loginSlot = (a:CloudAccount) => a.id==="oauth_"+a.provider && Object.hasOwn(loginBrands,a.provider);
export const accountName = (a:CloudAccount) => loginSlot(a) ? loginBrands[a.provider] : [a.name,keyBrands[a.provider]].filter(Boolean).join(" · ");
export function modelSelection(id:string, model:CloudModel, thinking?:string):CloudSelection {
  return {account_id:id,model:model.id,...(thinking && model.thinking?.includes(thinking) ? {thinking} : {})};
}
export interface CloudAgentsApi {
  listCloudAgents(signal?:AbortSignal,botId?:string):Promise<CloudCatalog>;
  cloudModels(id:string,signal?:AbortSignal,refresh?:boolean):Promise<{id:string;models:CloudModel[]}>;
  updateCloudPreferences(value:{chat:CloudSelection|null}|{exec:CloudSelection|null}):Promise<void>;
}

export type ExecutionAgent = {
  id:string;kind:string;display_name:string;model:string;thinking:CloudThinking;
  enabled:boolean;is_default:boolean;status:"ready"|"invalid"|"unverified";
};
export type ExecutionDirectory={all_disabled:boolean;agents:ExecutionAgent[]};
export type AgentChange=CloudSelection | {account_id:string;is_default:true} |
  {account_id:string;enabled:boolean;next_default_id?:string;confirm_disable_all?:true};

export function checkExecution(data:ExecutionDirectory){
  const {agents,all_disabled}=data;
  if(typeof all_disabled!=="boolean"||!Array.isArray(agents)||agents.some(a=>
    !a.id.trim()||!a.display_name.trim()||!a.kind.trim()||typeof a.model!=="string"||!a.thinking?.state||
    !["ready","invalid","unverified"].includes(a.status)||typeof a.enabled!=="boolean"||
    typeof a.is_default!=="boolean"||a.is_default&&!a.enabled)||
    new Set(agents.map(a=>a.id)).size!==agents.length||
    all_disabled&&agents.some(a=>a.enabled)||
    agents.filter(a=>a.is_default).length!==(agents.some(a=>a.enabled)?1:0))
    throw Error("Invalid execution directory");
  return agents;
}

export interface CloudExecutionApi extends CloudAgentsApi {
  executionAgents(signal?:AbortSignal):Promise<ExecutionDirectory>;
  updateExecutionAgent(change:AgentChange):Promise<void>;
  updateCloudPreferences(value:{exec:CloudSelection|null}):Promise<void>;
}

export function cloudErrorCode(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null || !("code" in error)) return;
  return typeof error.code === "string" ? error.code : undefined;
}
export function cloudErrorStatus(error: unknown): number | undefined {
  if (typeof error !== "object" || error === null || !("status" in error)) return;
  return typeof error.status === "number" ? error.status : undefined;
}
export function isCloudConflict(error: unknown, code: string): boolean {
  return cloudErrorStatus(error) === 409 && cloudErrorCode(error) === code;
}
