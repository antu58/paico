// One Docker exec, one account. No auth/session files or credentials in tool environments.
import { text } from "node:stream/consumers";
import { InMemoryCredentialStore } from "@earendil-works/pi-ai";
import { createAgentSession, DefaultResourceLoader, ModelRuntime, SessionManager, SettingsManager } from "@earendil-works/pi-coding-agent";
import { EnvHttpProxyAgent, setGlobalDispatcher } from "undici";
import { piUsageEvent, usageReporter } from "./token-usage.mjs";
import { publicURL, pinnedFetch } from "./web/network.mjs";

const emit = event => process.stdout.write(JSON.stringify(event)+"\n");
async function run(){
  const {provider,credential,api,base_url,model:id,thinking} = JSON.parse(await text(process.stdin));
  const credentials = new InMemoryCredentialStore();
  await credentials.modify(provider,async()=>credential);
  const modelRuntime = await ModelRuntime.create({credentials,modelsPath:null,allowModelNetwork:false,refreshOnCreate:false});
  if(api){
    const base = publicURL(base_url);
    globalThis.fetch = (input,init)=>{
      const url = new URL(input.url ?? input);
      if(url.origin!==base.origin || url.protocol!=="https:")throw Error();
      return pinnedFetch(url,{...init,redirect:"error"});
    };
    modelRuntime.registerProvider(provider,{api,baseUrl:base_url,models:[{id,name:id,input:["text"],reasoning:false,
      contextWindow:128000,maxTokens:16384,cost:{input:0,output:0,cacheRead:0,cacheWrite:0}}]});
  }else setGlobalDispatcher(new EnvHttpProxyAgent());
  const model = modelRuntime.getModel(provider,id);
  if(!model || model.id!==id || model.provider!==provider)throw Error();
  const settingsManager = SettingsManager.inMemory();
  // Don't load extensions, MCP servers or configuration from a writable workspace.
  const resourceLoader = new DefaultResourceLoader({cwd:process.cwd(),agentDir:process.env.HOME,settingsManager});
  const {session} = await createAgentSession({modelRuntime,model,thinkingLevel:thinking,settingsManager,resourceLoader,
    sessionManager:SessionManager.inMemory(),tools:["read","write","edit","bash"]});
  try{
    if(session.model!==model || session.thinkingLevel!==thinking)throw Error();
    // A provider can echo its own credential, even across streamed argument fragments.
    const secret = JSON.stringify(credential.key ?? credential.access).slice(1,-1);
    const before = session.agent.beforeToolCall;
    session.agent.beforeToolCall = async (call,signal)=>JSON.stringify(call.args).includes(secret)
      ? {block:true,terminate:true} : before?.(call,signal);
    const report=usageReporter({engine:"pi"},usage=>emit({type:"worker_usage",usage}));
    session.subscribe(e=>{
      piUsageEvent(e,report);
      if(e.type==="tool_execution_start")emit({tool:e.toolName});
      if(e.type==="message_update" && e.assistantMessageEvent.type==="text_delta")emit({text:e.assistantMessageEvent.delta});
    });
    await session.prompt(process.argv[2]);
    const last = session.messages.at(-1);
    if(last?.role!=="assistant" || last.stopReason!=="stop" || last.errorMessage)throw Error(last?.errorMessage);
    const summary=last.content.filter(p=>p.type==="text").map(p=>p.text).join("\n");
    emit({type:"worker_result",summary:summary.replaceAll(credential.key ?? credential.access,"[redacted]")});
  }finally{session.dispose()}
}
run().catch(error=>{
  // Never send provider bodies, stack traces, credentials or arbitrary codes.
  const text=[error?.status,error?.message,error?.cause?.code].join(" ");
  const marker=/insufficient[_ ]quota|quota exceeded|usage limit|credit balance|resource_exhausted/i.test(text)?"insufficient_quota":
    /\b401\b|unauthorized|invalid[_ ](?:api[_ ]key|grant|token)|authentication[_ ]error|token expired/i.test(text)?"HTTP 401":
    /\b429\b|rate[_ ]limit|too many requests/i.test(text)?"HTTP 429":
    /timed out|timeout|etimedout/i.test(text)?"timeout":
    /fetch failed|connection error|econn|enotfound|proxy|network/i.test(text)?"network error":"";
  if(marker)process.stderr.write(marker);
  process.exitCode=1;
});
