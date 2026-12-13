import { cloudEngineNames, cloudSetupOf, signedInCloudAgents, validCloudSelection, type CloudAgent, type CloudAgentsApi, type CloudCatalog, type CloudEngine, type CloudLoginSession, type CloudModel, type CloudSelection } from "./cloudAgents";
import { RemoteRequestError } from "./remote";

export type PreviewCloudScenario = "onboarding" | "personal" | "platform" | "empty";
export function previewCloudScenario(): PreviewCloudScenario | undefined {
  const scenario = new URLSearchParams(globalThis.location?.search).get("previewCloud");
  if (scenario === "onboarding" || scenario === "personal" || scenario === "platform" || scenario === "empty") return scenario;
}

const model = (id: string, name: string, supported_thinking_levels?: string[], default_thinking?: string): CloudModel => ({id,name,supported_thinking_levels,default_thinking});
const fixtures: Record<CloudEngine, CloudModel[]> = {
  codex: [model("codex-mini","Codex Mini",["low","medium"],"medium"),model("codex-max","Codex Max",["medium","high"],"high"),model("codex-fast","Codex Fast")],
  claude: [model("claude-sonnet","Sonnet",["low","medium","high"],"medium"),model("claude-opus","Opus",["medium","high"],"high")],
  gemini: [model("gemini-flash","Flash"),model("gemini-pro","Pro",["low","high"],"high")],
  agy: [model("agy-standard","Standard"),model("agy-pro","Pro")],
  zcode: [model("zcode-main","ZCode")],
  copilot: [model("gpt-mini","GPT Mini"),model("claude-opus","Claude Opus")],
  cursor: [model("auto","Auto"),model("composer","Composer")],
  kimi: [model("kimi-code/flash","Kimi Flash"),model("kimi-code/thinking","Kimi Thinking")],
};
function mockAgent(engine: CloudEngine, ready: boolean): CloudAgent {
  const models = ready ? fixtures[engine] : [];
  const select = (value?: CloudModel) => value ? {engine,model:value.id,thinking:value.default_thinking ?? ""} : null;
  return {engine,name:cloudEngineNames[engine],auth_kind:"cli_login",found:true,logged_in:ready,available:ready,runnable:ready,
    status:ready?"available":"unavailable",version:"1.2.3",models,recommended_chat:select(models[0]),recommended_exec:select(models[1] ?? models[0])};
}

// Complete offline fixture. No catalog, session, or authorization payload is persisted.
export function createPreviewCloud(scenario: PreviewCloudScenario | undefined, changed: () => void) {
  const platform = scenario === "platform" || !scenario;
  const engines = scenario === "empty" || platform ? [] : Object.keys(fixtures) as CloudEngine[];
  const signedIn = new Set<CloudEngine>(scenario === "personal" ? ["codex"] : []);
  let completed = platform || scenario === "personal";
  let chat: CloudSelection | null = platform ? {engine:"codex",model:"codex/standard",thinking:"medium"} : mockAgent("codex",completed).recommended_chat;
  let exec: CloudSelection | null = platform ? {engine:"agy",model:"agy/standard",thinking:"medium"} : mockAgent("codex",completed).recommended_exec;
  const sessions = new Map<string, {session: CloudLoginSession; reads: number; submitted: boolean}>();
  const fail = (code: string, status = 409) => new RemoteRequestError(code,status,undefined,code);
  function catalog(): CloudCatalog {
    const agents = engines.map(engine => mockAgent(engine,signedIn.has(engine)));
    const preferred = agents.find(agent => agent.logged_in);
    return {
      auth_mode:platform ? "platform_managed" : "user_cli",user_managed_models:!platform,...(!platform?{auth_kind:"cli_login" as const}:{}),
      setup_required:!platform && (!completed || !chat || !exec || signedIn.size === 0),onboarding_completed:completed,logged_in_count:signedIn.size,
      chat_selection:chat,exec_selection:exec,available_engines:agents,recommended_chat:preferred?.recommended_chat ?? null,recommended_exec:preferred?.recommended_exec ?? null,
    };
  }
  function personal() { if (platform) throw fail("CLOUD_MODE_PLATFORM_MANAGED"); }
  function finish(id: string, status: CloudLoginSession["status"]) {
    const row = sessions.get(id)!;
    const {session_id,engine,expires_at} = row.session;
    row.session = {session_id,engine,expires_at,status};
    if (status === "completed") { signedIn.add(engine); changed(); }
  }
  function get(id: string) {
    personal();
    const row = sessions.get(id);
    if (!row) throw fail("CLI_LOGIN_NOT_FOUND",404);
    if (row.session.status === "pending" && Date.parse(row.session.expires_at) <= Date.now()) finish(id,"expired");
    return row;
  }
  const api: CloudAgentsApi = {
    async listCloudAgents(signal) { signal?.throwIfAborted(); return catalog(); },
    async startCloudLogin(engine) {
      personal();
      if (!engines.includes(engine)) throw fail("CLOUD_AGENT_NOT_FOUND",404);
      for (const [id,row] of sessions) {
        if (row.session.engine === engine) sessions.delete(id);
      }
      const session_id = crypto.randomUUID().replaceAll("-", "");
      const device = ["codex","agy","copilot","cursor","kimi"].includes(engine);
      const session: CloudLoginSession = {session_id,engine,status:"pending",expires_at:new Date(Date.now()+300_000).toISOString(),
        flow:device?"device_code":"callback_url",auth_url:"https://example.invalid/preview-authorization",...(device&&engine!=="cursor"?{user_code:"DEMO-CODE"}:{}),
        instructions:engine==="cursor"?{zh:"打开 Cursor 授权页，登录后返回。",en:"Sign in on Cursor’s authorization page, then return."}:device?{zh:"复制设备码，打开授权页并完成登录。",en:"Copy the device code, then open the authorization page to sign in."}:
          {zh:"打开授权页，完成后粘贴回调链接或授权码。预览可使用 preview-code。",en:"Open the authorization page, then paste the callback link or code. Use preview-code in this preview."},
      };
      sessions.set(session_id,{session,reads:0,submitted:false});
      return session;
    },
    async getCloudLogin(id,signal) {
      signal?.throwIfAborted();
      const row = get(id);
      if (row.session.status === "pending" && ++row.reads >= 3 && (row.session.flow === "device_code" || row.submitted)) finish(id,"completed");
      return row.session.status === "completed" ? {...row.session,agents:catalog()} : row.session;
    },
    async submitCloudLogin(id,callback,signal) {
      signal?.throwIfAborted();
      const row = get(id);
      if (row.session.status !== "pending" || row.submitted) throw fail("CLI_LOGIN_NOT_PENDING");
      if (row.session.flow !== "callback_url" || callback !== "preview-code") throw fail("INVALID_CLI_CALLBACK",400);
      row.reads = 2; row.submitted = true;
      return row.session;
    },
    async cancelCloudLogin(id) {
      const row = get(id);
      if (row.session.status === "pending") finish(id,"canceled");
      return row.session;
    },
    async updateCloudPreferences(value) {
      personal();
      const valid = (selection: CloudSelection) => validCloudSelection(catalog(),selection)?.thinking === selection.thinking;
      if (!valid(value.chat) || !valid(value.exec)) throw fail("INVALID_CLOUD_SELECTION",400);
      chat = value.chat; exec = value.exec; completed ||= value.complete_onboarding === true;
      changed();
      return catalog();
    },
    async deleteCloudAgent(engine,confirm) {
      personal();
      if (!signedIn.has(engine)) throw fail("CLOUD_AGENT_NOT_FOUND",404);
      if (signedIn.size === 1 && !confirm) throw fail("LAST_CLOUD_AGENT_CONFIRM_REQUIRED");
      signedIn.delete(engine);
      const next = signedInCloudAgents(catalog())[0];
      if (chat?.engine === engine) chat = next?.recommended_chat ?? null;
      if (exec?.engine === engine) exec = next?.recommended_exec ?? null;
      if (!signedIn.size) completed = false;
      changed();
      return catalog();
    },
  };
  return {api,setup: () => scenario ? cloudSetupOf(catalog()) : undefined};
}
