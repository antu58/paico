export type CloudSetup = {
  auth_mode: "user_cli" | "platform_managed";
  user_managed_models: boolean;
  setup_required: boolean;
  logged_in_count: number;
};
export const needsCloudSetup = (setup?: CloudSetup | null) =>
  setup?.user_managed_models === true && setup.setup_required === true;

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
export type CloudModel = {id:string;thinking?:string[]};
export type CloudCatalog = {accounts:CloudAccount[];chat:CloudSelection|null;exec?:CloudSelection};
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
export const linkedAccount = (a:CloudAccount) => loginSlot(a) && (a.status==="ready" || a.status==="reauth" || (a.status==="unavailable" && a.added===true));
export const accountName = (a:CloudAccount) => loginSlot(a) ? loginBrands[a.provider] : [a.name,keyBrands[a.provider]].filter(Boolean).join(" · ");
export function modelSelection(id:string, model:CloudModel, thinking?:string):CloudSelection {
  return {account_id:id,model:model.id,...(thinking && model.thinking?.includes(thinking) ? {thinking} : {})};
}
export interface CloudAgentsApi {
  listCloudAgents(signal?:AbortSignal):Promise<CloudCatalog>;
  discoverCloudModels(input:DirectoryInput,signal:AbortSignal):Promise<{models:CloudModel[]}>;
  cloudModels(id:string,signal?:AbortSignal,refresh?:boolean):Promise<{id:string;models:CloudModel[]}>;
  startCloudLogin(id:string,method:LoginMethod):Promise<CloudLoginSession>;
  getCloudLogin(id:string,signal?:AbortSignal):Promise<CloudLoginSession>;
  submitCloudLogin(id:string,callback:string,signal?:AbortSignal):Promise<CloudLoginSession>;
  cancelCloudLogin(id:string):Promise<CloudLoginSession>;
  updateCloudPreferences(value:{chat:CloudSelection}|{exec:CloudSelection|null}):Promise<void>;
  createCloudAccount(input:KeyInput):Promise<{id:string}>;
  updateCloudAccount(id:string,patch:Partial<KeyInput>&{enabled?:boolean;revision?:string}):Promise<void>;
  testCloudAccount(id:string):Promise<void>;
  deleteCloudAgent(id:string,confirm?:string):Promise<void>;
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
