import { fork } from "node:child_process";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export const fields={
  web_search:["query","queries","numResults","recencyFilter","domainFilter"],
  fetch_content:["url","urls"],
  get_search_content:["responseId","query","queryIndex","url","urlIndex","offset","limit","findText","findMode"]
};
const disabled={enabled:false};
const providers=["openai","exa","duckduckgo"];
export const fakeIPRange="198.18.0.0/15";
export const webConfig={
  toolActivation:"eager",tools:{sourceCheck:disabled},
  webSearch:{allowedProviders:providers},
  searchRouting:{providers,fallbackOn:["network","transient","quota","unsupported","invalid-response","empty"]},
  fetchRouting:{providers:["http"],allowRemoteHostedProviders:false},
  fetch:{allowedModes:["readable"]},fetchContent:{redirects:"same-origin"},pdf:{provider:"unpdf"},
  githubClone:disabled,githubPrIssue:disabled,video:disabled,youtube:disabled,image:disabled,allowBrowserCookies:false
};

export function noProxy(env){
  const hosts=new Set([env.NO_PROXY,env.no_proxy].join(",").split(/[,\s]+/).filter(Boolean));
  if(hosts.has("*"))return "*";
  for(const url of [env.SKIFF_CALLBACK_URL,env.SKIFF_CORE_URL,env.CORE_URL])if(url)hosts.add(new URL(url).hostname);
  for(const host of ["127.0.0.1","localhost","::1","[::1]","skiff-server","skiff-bot-runtime","skiff-cloud-node",
    "identity-provider","gateway","file-service","push-service","postgres","redis","event-broker"])hosts.add(host);
  return [...hosts].join(",");
}

export function proxyEnv(env){
  const {HTTP_PROXY,http_proxy,HTTPS_PROXY,https_proxy,ALL_PROXY,all_proxy}=env;
  return {HTTP_PROXY:HTTP_PROXY||http_proxy,HTTPS_PROXY:HTTPS_PROXY||https_proxy||ALL_PROXY||all_proxy||HTTP_PROXY||http_proxy,
    ALL_PROXY:ALL_PROXY||all_proxy,NO_PROXY:noProxy(env)};
}

// Pi retains its MCP grant and account. The package gets only a separate
// directory, no shell/child permissions, and no Pi commands or event hooks.
export default async function web(pi,mode){
  const home=join(process.env.HOME,"agent","web");
  const cache=join(home,"cache");
  const {HTTP_PROXY,HTTPS_PROXY,ALL_PROXY,NO_PROXY}=mode==="--local"?proxyEnv(process.env):process.env;
  const dir=fileURLToPath(new URL(".",import.meta.url));
  const child=fork(join(dir,"worker.mjs"),mode?[mode]:[],{
    cwd:home,windowsHide:true,stdio:["ignore","ignore","ignore","ipc"],
    env:{HOME:cache,TMPDIR:cache,PI_CODING_AGENT_DIR:home,PI_WEB_ACCESS_CACHE_ROOT:cache,
      PI_OFFLINE:"1",HTTP_PROXY,HTTPS_PROXY,ALL_PROXY,NO_PROXY},
    execArgv:["--permission",...(process.allowedNodeEnvironmentFlags.has("--allow-net")?["--allow-net"]:[]),
      "--allow-fs-read="+dir,"--allow-fs-read="+join(dir,"../package.json"),
      "--allow-fs-read="+join(dir,"../node_modules"),"--allow-fs-read="+home,"--allow-fs-write="+cache]
  });
  const ready=Promise.withResolvers(),pending=new Map([[0,ready]]);
  let seq=0;
  child.on("message",({id,result})=>{pending.get(id)?.resolve(result);pending.delete(id)});
  const stop=()=>child.kill("SIGKILL");
  child.on("error",stop);
  child.on("close",()=>{
    for(const call of pending.values())call.reject(new Error("Web tools unavailable"));
    pending.clear();
  });
  pi.on("session_shutdown",stop);
  for(const definition of await ready.promise){
    pi.registerTool({...definition,async execute(_,args,signal,_update,ctx){
      const {name}=definition;
      if(Object.keys(args).some(k=>!fields[name].includes(k)))throw new Error("Unsupported web tool argument");
      const model=ctx.model;
      const access=name==="web_search"&&!process.env.PAICO_TURN_KEY&&model?.provider==="openai-codex"&&ctx.modelRegistry.isUsingOAuth(model)
        ?await ctx.modelRegistry.getApiKeyForProvider(model.provider):undefined;
      signal?.throwIfAborted();
      if(!child.connected)throw new Error("Web tools unavailable");
      const id=++seq,call=Promise.withResolvers();
      pending.set(id,call);
      signal?.addEventListener("abort",stop,{once:true});
      try{
        child.send({id,name,args,access,model:access?model.id:undefined});
        return await call.promise;
      }finally{signal?.removeEventListener("abort",stop)}
    }});
  }
}
