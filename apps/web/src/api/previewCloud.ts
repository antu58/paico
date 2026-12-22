import type { CloudAccount, CloudExecutionApi, CloudModel, CloudSelection, EffectiveModel } from "./cloudAgents";
import { RemoteRequestError } from "./remote";

export type PreviewCloudScenario = "pool" | "empty" | "unconfigured";
export function previewCloudScenario(): PreviewCloudScenario | undefined {
  const scenario = new URLSearchParams(globalThis.location?.search).get("previewCloud");
  if (scenario === "pool" || scenario === "empty" || scenario === "unconfigured") return scenario;
}

export function createPreviewCloud(scenario:PreviewCloudScenario|undefined,changed:()=>void,botChat?:(id:string)=>CloudSelection|null|undefined) {
  const accounts:CloudAccount[]=scenario==="empty"?[]:[
    {id:"oauth_google",provider:"google",status:"ready",kind:"oauth_google",display_name:"Google"},
    {id:"oauth_openai-codex",provider:"openai-codex",status:"ready",kind:"oauth_openai",display_name:"OpenAI"},
    {id:"oauth_anthropic",provider:"anthropic",status:"ready",kind:"oauth_anthropic",display_name:"Claude"},
    {id:"key_studio",provider:"openai-completions",status:"ready",kind:"api_key",display_name:"Studio"},
    {id:"key_east",provider:"openai-completions",status:"ready",kind:"api_key",display_name:"East"},
    {id:"key_lab",provider:"google",status:"ready",kind:"api_key",display_name:"International Design and Research Studio"},
  ];
  const systemChat:CloudSelection|null = scenario==="unconfigured"||!accounts.length?null:{account_id:"oauth_google",model:"gemini-pro",thinking:"medium"};
  const systemExec:CloudSelection|null = scenario==="unconfigured"||!accounts.length?null:{account_id:"oauth_google",model:"gemini-fast"};
  let exec:CloudSelection|null=null;
  const fail=()=>new RemoteRequestError("Invalid selection",409,undefined,"INVALID_CLOUD_SELECTION");
  function models(id:string):CloudModel[]{
    const a=accounts.find(a=>a.id===id);
    if(!a)throw fail();
    const fixed=(id:string):CloudModel=>({id,chat_thinking:{state:"unsupported"},exec_thinking:{state:"unsupported"}});
    if(a.kind==="api_key")return [fixed("preview-chat"),fixed("preview-fast")];
    const prefix=a.provider==="google"?"gemini":a.provider;
    const rows:CloudModel[]=[{id:prefix+"-pro",thinking:["low","medium","high"],chat_thinking:{state:"auto",value:"medium"},exec_thinking:{state:"auto",value:"low"}},fixed(prefix+"-fast")];
    if(prefix==="gemini")rows.push({id:"gemini-plain",thinking:["low","high"],chat_thinking:{state:"provider_default"},exec_thinking:{state:"provider_default"}},fixed("gemini-lite"),fixed("gemini-mini"));
    return rows;
  }
  function effective(d:CloudSelection|null,inherited:boolean,chat:boolean):EffectiveModel {
    const a=accounts.find(a=>a.id===d?.account_id);
    const model=a&&models(a.id).find(m=>m.id===d?.model);
    return {status:!d?"unconfigured":model?"ready":"invalid",inherited,account_id:a?.id??"",model:d?.model??"",
      source_display_name:a?.display_name??"",source_kind:a?.kind??"",thinking:d?.thinking?{state:"explicit",value:d.thinking}:
        (chat?model?.chat_thinking:model?.exec_thinking)??{state:"unknown"}};
  }
  const choices=new Map<string,CloudSelection>();
  const enabled=new Set(accounts.map(a=>a.id));
  let primary:string|undefined=accounts[0]?.id;
  const api:CloudExecutionApi={
    async executionAgents(signal){
      signal?.throwIfAborted();
      return {all_disabled:!!accounts.length&&!enabled.size,agents:accounts.map(({id,kind,display_name})=>{
        const value=choices.get(id)??(systemExec?.account_id===id?systemExec:{account_id:id,model:models(id)[0].id});
        const {model,thinking}=effective(value,false,false);
        return {id,kind:kind!,display_name:display_name!,enabled:enabled.has(id),is_default:primary===id,model,thinking,status:"ready" as const};
      })};
    },
    async updateExecutionAgent(change){
      const id=change.account_id;
      if(!accounts.some(a=>a.id===id))throw fail();
      if("model" in change){
        if(!models(id).some(m=>m.id===change.model&&(m.thinking?.length?m.thinking.includes(change.thinking??""):!change.thinking)))throw fail();
        choices.set(id,change);
      }else if("is_default" in change){
        if(!enabled.has(id))throw fail();
        primary=id;
      }else if(change.enabled){
        if(!enabled.size)primary=id;
        enabled.add(id);
      }else{
        if(primary===id){
          if(enabled.size===1?!change.confirm_disable_all:!change.next_default_id||!enabled.has(change.next_default_id)||change.next_default_id===id)throw fail();
          primary=change.next_default_id;
        }
        enabled.delete(id);
      }
      changed();
    },
    async listCloudAgents(signal,botId){
      signal?.throwIfAborted();
      const chat=botId?botChat?.(botId):null;
      return {accounts,chat:systemChat,exec:exec??systemExec,chat_inherited:true,exec_inherited:!exec,catalog_revision:"preview",
        effective_exec:effective(exec??systemExec,!exec,false),...(botId&&{effective_bot_chat:effective(chat??systemChat,!chat,true)})};
    },
    async cloudModels(id,signal){signal?.throwIfAborted();return {id,models:models(id)};},
    async updateCloudPreferences(value){
      const d=value.exec;
      // Legacy exec callers may omit the level. They cannot reactivate a disabled source.
      if(d){
        if(!enabled.has(d.account_id)||!models(d.account_id).some(m=>m.id===d.model&&
          (d.thinking===undefined||m.thinking?.includes(d.thinking))))throw fail();
        primary=d.account_id;
        choices.set(primary,d);
      }
      exec=d;
      changed();
    },
  };
  return {api,setup:()=>scenario?{user_managed_models:false,auth_mode:"platform_managed" as const,
    setup_required:!systemChat,logged_in_count:accounts.length}:undefined};
}
