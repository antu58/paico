import type { CloudAccount, CloudAgentsApi, CloudSelection } from "./cloudAgents";
import { RemoteRequestError } from "./remote";

export type PreviewCloudScenario = "pool" | "empty" | "unconfigured";
export function previewCloudScenario(): PreviewCloudScenario | undefined {
  const scenario = new URLSearchParams(globalThis.location?.search).get("previewCloud");
  if (scenario === "pool" || scenario === "empty" || scenario === "unconfigured") return scenario;
}

export function createPreviewCloud(scenario:PreviewCloudScenario|undefined,changed:()=>void) {
  const accounts:CloudAccount[]=scenario==="empty"?[]:[
    {id:"oauth_google",provider:"google",status:"ready"},
    {id:"oauth_openai-codex",provider:"openai-codex",status:"ready"},
    {id:"oauth_anthropic",provider:"anthropic",status:"ready"},
    {id:"key_studio",name:"Studio",provider:"openai-completions",status:"ready"},
    {id:"key_east",name:"East",provider:"openai-completions",status:"ready"},
  ];
  const systemChat:CloudSelection|null = scenario==="unconfigured"||!accounts.length?null:{account_id:"oauth_google",model:"gemini-pro",thinking:"medium"};
  let chat:CloudSelection|null=null,exec:CloudSelection|undefined;
  const fail=()=>new RemoteRequestError("Invalid selection",409,undefined,"INVALID_CLOUD_SELECTION");
  const api:CloudAgentsApi={
    async listCloudAgents(signal){signal?.throwIfAborted();return {accounts,chat:chat??systemChat,exec,chat_inherited:!chat,exec_inherited:!exec};},
    async cloudModels(id,signal){
      signal?.throwIfAborted();
      const a=accounts.find(a=>a.id===id);
      if(!a)throw fail();
      const prefix=a.provider==="google"?"gemini":a.provider;
      return {id,models:id.startsWith("key_")?[{id:"preview-chat"},{id:"preview-fast"}]:
        [{id:prefix+"-pro",thinking:["medium","low","high"]},{id:prefix+"-fast"}]};
    },
    async updateCloudPreferences(value){
      const d="chat" in value?value.chat:value.exec;
      if(d&&!(await api.cloudModels(d.account_id)).models.some(m=>m.id===d.model&&(!d.thinking||m.thinking?.includes(d.thinking))))throw fail();
      if("chat" in value)chat=value.chat;
      else exec=value.exec??undefined;
      changed();
    },
  };
  return {api,setup:()=>scenario?{user_managed_models:false,auth_mode:"platform_managed" as const,
    setup_required:!chat&&!systemChat,logged_in_count:accounts.length}:undefined};
}
