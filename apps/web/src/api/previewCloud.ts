import {loginBrands, type CloudAccount, type CloudAgentsApi, type CloudLoginSession, type CloudSelection, type LoginMethod} from "./cloudAgents";
import { RemoteRequestError } from "./remote";

export type PreviewCloudScenario = "onboarding" | "personal" | "platform" | "empty";
export function previewCloudScenario(): PreviewCloudScenario | undefined {
  const scenario = new URLSearchParams(globalThis.location?.search).get("previewCloud");
  if (scenario === "onboarding" || scenario === "personal" || scenario === "platform" || scenario === "empty") return scenario;
}

export function createPreviewCloud(scenario: PreviewCloudScenario | undefined, changed: () => void) {
  const platform = scenario==="platform" || !scenario;
  const personal = scenario==="personal";
  const google = "oauth_google";
  const accounts:CloudAccount[] = Object.keys(loginBrands).filter(p=>!platform||p==="google").map(provider=>{
    const methods:LoginMethod[] = provider==="openai-codex" ? ["browser","device_code"] : provider==="anthropic" ? ["browser","copy_code"]
      : ["google","openrouter"].includes(provider) ? ["browser"] : ["device_code"];
    return {provider,revision:"preview",id:"oauth_"+provider,status:provider==="google"&&(platform||personal)?"ready":"disconnected",...(!platform&&{methods})};
  });
  let chat:CloudSelection|null = platform||personal ? {account_id:google,model:"gemini-pro",thinking:"medium"} : null;
  let exec:CloudSelection|undefined;
  const fail = (code:string,status=409)=>new RemoteRequestError(code,status,undefined,code);
  function writable(){
    if(platform)throw fail("CLOUD_MODE_PLATFORM_MANAGED");
  }
  function account(id:string){
    const a=accounts.find(a=>a.id===id);
    if(!a)throw fail("CLOUD_ACCOUNT_NOT_FOUND",404);
    return a;
  }
  const sessions=new Map<string,{account:string;login:CloudLoginSession;reads:number}>();
  function finish(id:string,status:CloudLoginSession["status"]){
    const row=sessions.get(id)!;
    row.login={session_id:id,status,expires_at:row.login.expires_at};
    if(status==="completed"){account(row.account).status="ready";changed();}
    return row.login;
  }
  function pending(id:string) {
    writable();
    const row=sessions.get(id);
    if(!row)throw fail("CLOUD_LOGIN_FAILED",404);
    if(row.login.status==="pending"&&Date.parse(row.login.expires_at)<=Date.now())finish(id,"expired");
    return row;
  }
  const customModels=[{id:"preview-chat"},{id:"preview-fast"}];
  const api:CloudAgentsApi={
    async discoverCloudModels({base_url},signal){
      writable();
      signal.throwIfAborted();
      if(base_url==="https://denied.example.invalid")throw fail("CLOUD_DIRECTORY_DENIED",403);
      return {models:customModels};
    },
    async listCloudAgents(signal){signal?.throwIfAborted();return {accounts:accounts.map(a=>({...a})),chat,exec};},
    async cloudModels(id,signal){
      signal?.throwIfAborted();
      const a=account(id);
      if(a.status!=="ready")throw fail("INVALID_CLOUD_SELECTION");
      const prefix=id===google?"gemini":a.provider;
      return {id,models:a.model?[{id:a.model}]:a.provider==="openai-completions"?customModels:[{id:prefix+"-pro",thinking:["medium","low","high"]},{id:prefix+"-fast"}]};
    },
    async startCloudLogin(id,method){
      writable();
      if(!account(id).methods?.includes(method))throw fail("INVALID_LOGIN_METHOD",400);
      for(const [sid,s] of sessions)if(s.account===id)sessions.delete(sid);
      const session_id=crypto.randomUUID().replaceAll("-","");
      const login:CloudLoginSession={session_id,status:"pending",expires_at:new Date(Date.now()+300000).toISOString(),
        flow:method==="browser"?"callback_url":method,auth_url:"https://example.invalid/authorization",...(method==="device_code"&&{user_code:"DEMO-CODE"})};
      sessions.set(session_id,{account:id,login,reads:0});
      return login;
    },
    async getCloudLogin(id,signal){
      signal?.throwIfAborted();
      const row=pending(id);
      if(row.login.status==="pending"&&row.login.flow==="device_code"&&++row.reads>=3)return finish(id,"completed");
      return row.login;
    },
    async submitCloudLogin(id,callback,signal){
      signal?.throwIfAborted();
      const row=pending(id);
      if(row.login.status!=="pending"||row.login.flow==="device_code"||!callback.trim())throw fail("INVALID_CLI_CALLBACK",400);
      return finish(id,"completed");
    },
    async cancelCloudLogin(id){const row=pending(id);return row.login.status==="pending"?finish(id,"canceled"):row.login;},
    async createCloudAccount({name,provider,model,base_url}){
      writable();
      const id="key_"+crypto.randomUUID().replaceAll("-","");
      accounts.push({id,revision:"preview",name,provider,model,base_url,status:"ready"});changed();return {id};
    },
    async updateCloudAccount(id,{api_key:_,enabled,...patch}){
      writable();
      if(exec?.account_id===id&&(enabled===false||_||patch.model!==undefined))exec=undefined;
      Object.assign(account(id),patch,enabled===undefined?{}:{status:enabled?"ready":"disabled"});changed();
    },
    async testCloudAccount(id){writable();if(account(id).status!=="ready")throw fail("CLOUD_TEST_FAILED");},
    async updateCloudPreferences(value){
      writable();
      const d="chat" in value?value.chat:value.exec;
      if(d&&!(await api.cloudModels(d.account_id)).models.some(m=>m.id===d.model&&(!d.thinking||m.thinking?.includes(d.thinking))))throw fail("INVALID_CLOUD_SELECTION");
      if("chat" in value)chat=value.chat;
      else exec=value.exec??undefined;
      changed();
    },
    async deleteCloudAgent(id,confirm){
      writable();
      const a=account(id);
      if(confirm!==undefined&&confirm!==a.revision)throw fail("CLOUD_ACCOUNT_CHANGED");
      if(!confirm&&(accounts.filter(a=>a.status==="ready").length<=1||chat?.account_id===id||exec?.account_id===id))throw fail("LAST_CLOUD_AGENT_CONFIRM_REQUIRED");
      if(exec?.account_id===id)exec=undefined;
      if(a.methods)a.status="disconnected";else accounts.splice(accounts.indexOf(a),1);
      changed();
    },
  };
  return {api,setup:()=>scenario?{user_managed_models:!platform,auth_mode:platform?"platform_managed" as const:"user_cli" as const,
    setup_required:!platform&&!accounts.some(a=>a.id===chat?.account_id&&a.status==="ready"),logged_in_count:accounts.filter(a=>a.status==="ready").length}:undefined};
}
