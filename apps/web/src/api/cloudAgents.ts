export type CloudEngine = "codex" | "claude" | "gemini" | "agy" | "zcode" | "copilot" | "cursor" | "kimi";
export type CloudSelection = { engine: CloudEngine; model: string; thinking: string };
export type PersonalCloudSelection = CloudSelection & { engine: CloudEngine };
export type CloudSetup = {
  auth_mode: "user_cli" | "platform_managed";
  user_managed_models: boolean;
  auth_kind?: "cli_login";
  setup_required: boolean;
  onboarding_completed: boolean;
  logged_in_count: number;
  chat_selection: CloudSelection | null;
  exec_selection: CloudSelection | null;
};
export type CloudModel = {
  id: string;
  name: string;
  is_default?: boolean;
  supported_thinking_levels?: string[];
  default_thinking?: string;
};
export type CloudAgent = {
  engine: CloudEngine;
  name: string;
  auth_kind: "cli_login";
  found: boolean;
  logged_in: boolean;
  available: boolean;
  runnable: boolean;
  status: "available" | "unavailable";
  version?: string;
  default_model?: string;
  default_thinking?: string;
  models: CloudModel[];
  recommended_chat: PersonalCloudSelection | null;
  recommended_exec: PersonalCloudSelection | null;
};
export type CloudCatalog = CloudSetup & {
  available_engines: CloudAgent[];
  recommended_chat: PersonalCloudSelection | null;
  recommended_exec: PersonalCloudSelection | null;
};
// The three authorization fields belong only to the mounted login UI.
export type CloudLoginSession = {
  session_id: string;
  engine: CloudEngine;
  expires_at: string;
  status: "pending" | "completed" | "succeeded" | "failed" | "expired" | "canceled";
  flow?: "device_code" | "callback_url";
  auth_url?: string;
  user_code?: string;
  instructions?: { zh: string; en: string };
  agents?: CloudCatalog;
};
export type SaveCloudPreferences = {
  chat: PersonalCloudSelection;
  exec: PersonalCloudSelection;
  complete_onboarding?: boolean;
};
export interface CloudAgentsApi {
  listCloudAgents(signal?: AbortSignal, engine?: CloudEngine): Promise<CloudCatalog>;
  startCloudLogin(engine: CloudEngine): Promise<CloudLoginSession>;
  getCloudLogin(id: string, signal?: AbortSignal): Promise<CloudLoginSession>;
  submitCloudLogin(id: string, callback: string, signal?: AbortSignal): Promise<CloudLoginSession>;
  cancelCloudLogin(id: string): Promise<CloudLoginSession>;
  updateCloudPreferences(value: SaveCloudPreferences): Promise<CloudCatalog>;
  deleteCloudAgent(engine: CloudEngine, confirm?: boolean): Promise<CloudCatalog>;
}
export type CloudRole = "chat" | "exec";
export const cloudEngineNames: Record<CloudSelection["engine"], string> = {
  codex: "Codex", claude: "Claude Code", gemini: "Gemini CLI", agy: "Agy", zcode: "ZCode",
  copilot: "GitHub Copilot CLI", cursor: "Cursor CLI", kimi: "Kimi Code CLI",
};
export const needsCloudSetup = (setup?: CloudSetup | null) =>
  setup?.user_managed_models === true && setup.setup_required === true;
export function cloudSetupOf({auth_mode,user_managed_models,auth_kind,setup_required,onboarding_completed,logged_in_count,chat_selection,exec_selection}: CloudSetup): CloudSetup {
  return {auth_mode,user_managed_models,...(auth_kind?{auth_kind}:{}),setup_required,onboarding_completed,logged_in_count,chat_selection,exec_selection};
}
export const installedCloudAgents = (catalog?: CloudCatalog) => (catalog?.available_engines ?? []).filter(agent => agent.found);
export const signedInCloudAgents = (catalog?: CloudCatalog) => installedCloudAgents(catalog).filter(agent => agent.logged_in);

export function modelSelection(agent: CloudAgent, model: CloudModel, thinking?: string): PersonalCloudSelection {
  const levels = model.supported_thinking_levels ?? [];
  const selected = [thinking, model.default_thinking, agent.default_thinking].find(level => level !== undefined && levels.includes(level));
  return {engine: agent.engine, model: model.id, thinking: selected ?? levels[0] ?? ""};
}
export function validCloudSelection(catalog: CloudCatalog, selection?: CloudSelection | null): PersonalCloudSelection | null {
  const agent = signedInCloudAgents(catalog).find(agent => agent.engine === selection?.engine);
  const model = agent?.models?.find(model => model.id === selection?.model);
  if (!agent || !model) return null;
  return modelSelection(agent, model, selection?.thinking);
}
export function recommendedCloudSelection(catalog: CloudCatalog, role: CloudRole, engine?: CloudEngine): PersonalCloudSelection | null {
  const key = role === "chat" ? "recommended_chat" : "recommended_exec";
  const agents = signedInCloudAgents(catalog).filter(agent => agent.models?.length);
  const agent = agents.find(agent => agent.engine === engine);
  function fallback(item?: CloudAgent) {
    if (!item) return null;
    const model = item.models.find(model => model.id === item.default_model) ?? item.models.find(model => model.is_default) ?? item.models[0];
    return modelSelection(item, model);
  }
  // Explicitly selecting an engine must never switch back to a different one.
  if (agent) {
    const suggested = validCloudSelection(catalog,agent[key]);
    return suggested?.engine === agent.engine ? suggested : fallback(agent);
  }
  if (engine) return null;
  return validCloudSelection(catalog, catalog[key]) ?? fallback(agents[0]);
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
