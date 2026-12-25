import { createCipheriv, createDecipheriv, createHash, randomBytes } from "node:crypto";
import { lstat, mkdir, mkdtemp, readFile, realpath, rm, statfs, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { setTimeout as delay } from "node:timers/promises";
import { join } from "node:path";
import { validModel } from "./cloud-agents.mjs";

const domains={
  "openai-codex":["auth.openai.com"],anthropic:["claude.ai"],"github-copilot":["github.com"],
  "kimi-coding":["auth.kimi.com","kimi.com","www.kimi.com"],xai:["auth.x.ai","accounts.x.ai","x.ai"],openrouter:["openrouter.ai"]
};
const providers=new Set([...Object.keys(domains),"google","deepseek","openai","minimax"]);
const ensure=ok=>{if(!ok)throw new Error("Model unavailable")};
// Shared OAuth refresh lock. Turn homes and transcripts still use body.user_id.
export const providerPool="00000000000000000000000000000000";
const busy=new Map();
export async function serial(key,task){
  const next=(busy.get(key)||Promise.resolve()).catch(()=>{}).then(task);
  busy.set(key,next);
  try{return await next}finally{if(busy.get(key)===next)busy.delete(key)}
}

export async function piHome(user,account){
  ensure(/^[0-9a-f]{32}$/.test(user)&&(/^key_[0-9a-f]{32}$/.test(account)||account.startsWith("oauth_")&&Object.hasOwn(domains,account.slice(6))));
  const linux=process.platform==="linux";
  let dir=linux?"/run/paico-pi":join(await realpath(tmpdir()),"paico-pi-"+process.getuid());
  if(linux)ensure(process.getuid()===1000&&(await statfs(dir)).type===0x01021994);
  for(const name of ["",user,account]){
    dir=join(dir,name);
    await mkdir(dir,{mode:0o700}).catch(e=>{if(e.code!=="EEXIST")throw e});
    const st=await lstat(dir);
    ensure(st.isDirectory()&&st.uid===process.getuid()&&(st.mode&0o777)===0o700&&await realpath(dir)===dir);
  }
  return mkdtemp(join(dir,"turn-"));
}
export const writePrivate=(path,data)=>writeFile(path,JSON.stringify(data),{flag:"wx",mode:0o600});
const runtime=async(home,signal)=>{
  const {ModelRuntime}=await import("@earendil-works/pi-coding-agent");
  return ModelRuntime.create({authPath:join(home,"auth.json"),modelsPath:null,allowModelNetwork:false,refreshOnCreate:false,signal});
};
const levels=async model=>{
  if(!model.reasoning)return [];
  const {getSupportedThinkingLevels}=await import("@earendil-works/pi-ai");
  return getSupportedThinkingLevels(model).sort((a,b)=>Number(b==="medium")-Number(a==="medium"));
};
const defaultThinking=options=>options[0]||"off";
async function publicModels(available){
  const models=[];
  for(const m of available){
    if(!validModel(m.id))continue;
    const thinking=await levels(m);
    models.push({id:m.id,auto_thinking:defaultThinking(thinking),...(thinking.length&&{thinking}),
      ...(Number.isSafeInteger(m.contextWindow)&&m.contextWindow>=4096&&m.contextWindow<=(16<<20)&&{context_window:m.contextWindow})});
  }
  ensure(models.length);
  return {models};
}
export async function piModels(user,provider,lease,signal){
  ensure(providers.has(provider));
  if(!lease){
    // Same offline builtins as ModelRuntime, without a HOME, auth or lock.
    // Core retains the public result per provider until an explicit refresh.
    const {builtinProviders}=await import("@earendil-works/pi-ai/providers/all");
    return publicModels(builtinProviders().find(p=>p.id===provider).getModels());
  }
  const account="oauth_"+provider;
  const home=await piHome(user,account);
  try{
    return await serial(user+":"+account,async()=>{
      signal?.throwIfAborted();
      const data=await bridge(lease,"material",null,signal);
      ensure(data.version===1&&data.provider===provider&&!data.protocol&&data.value);
      const rt=await oauthRuntime(home,provider,data.value,data.writeback,0,signal);
      return publicModels(await rt.getAvailable(provider,{signal}));
    });
  }finally{await rm(home,{recursive:true,force:true})}
}

export const publishGoogle=(lease,binding,op)=>bridge(lease,op,null,null,binding);
async function bridge(lease,op,value,signal,binding=""){
  ensure(/^[0-9a-f]{64}$/.test(lease));
  const secret=process.env.BOT_RUNTIME_SECRET;
  const key=createHash("sha256").update("paico/runtime/v1:"+op+":"+lease+":"+secret).digest();
  let body;
  if(value){
    const nonce=randomBytes(12);
    const box=createCipheriv("aes-256-gcm",key,nonce);
    body=JSON.stringify(Buffer.concat([nonce,box.update(JSON.stringify(value)),box.final(),box.getAuthTag()]).toString("base64"));
  }
  // Reuse the exact sealed packet, including its nonce. Never replay
  // material acquisition, login or inference on an ambiguous response.
  const retry=op==="refresh"||op==="status"||op==="rollback";
  let data;
  for(let attempt=0;;attempt++){
    let res;
    try{
      res=await fetch(process.env.SKIFF_CALLBACK_URL+"/internal/v1/cloud-model/"+op,{
        method:"POST",headers:{Authorization:"Bearer "+secret,"X-Model-Lease":lease,"X-Google-Binding":binding,"Content-Type":"application/json"},
        redirect:"error",body,signal:AbortSignal.any([AbortSignal.timeout(retry?3000:10000),...(signal?[signal]:[])])
      });
      if(res.status===200){data=await res.json();break}
      await res.body?.cancel();
    }catch{}
    ensure(retry&&attempt<2&&(!res||res.ok||res.status>=500));
    await delay(100*(attempt+1));
  }
  if(data.sealed){
    const sealed=Buffer.from(data.sealed,"base64");
    const box=createDecipheriv("aes-256-gcm",key,sealed.subarray(0,12));
    box.setAuthTag(sealed.subarray(-16));
    data.value=Buffer.concat([box.update(sealed.subarray(12,-16)),box.final()]).toString();
  }
  return data;
}

export function piCallback(info,raw){
  const {state,redirect,public:{flow}}=info;
  if(flow==="copy_code")return /^[A-Za-z0-9._~-]+#[A-Za-z0-9_-]+$/.test(raw)&&raw.split("#")[1]===state;
  if(flow!=="callback_url"||/[\s#\\\x00-\x1f]/.test(raw)||raw.split("?")[0]!==redirect)return false;
  const url=URL.parse(raw),p=url?.searchParams;
  return !!p&&p.getAll("code").length===1&&/^[\w.~-]+$/.test(p.get("code"))&&
    (state?p.getAll("state").length===1&&p.get("state")===state:!p.has("state"))&&
    [...p.keys()].every(k=>["code","state","scope","iss","session_state"].includes(k)&&p.getAll(k).length===1);
}

export function piInteraction(s){
  const {provider,method,controller:{signal}}=s;
  return {signal,
    async prompt(p){
      signal.throwIfAborted();
      if(p.type==="select"&&p.options.some(x=>x.id===method))return method;
      if(p.type==="text"&&provider==="github-copilot")return "";
      ensure(p.type==="manual_code"&&!s.manual);
      const deferred=Promise.withResolvers();
      s.manual=deferred.resolve;
      const abort=()=>deferred.reject(new Error("Canceled"));
      signal.addEventListener("abort",abort,{once:true});
      p.signal?.addEventListener("abort",abort,{once:true});
      if(p.signal?.aborted)abort();
      return deferred.promise.finally(()=>{delete s.manual;signal.removeEventListener("abort",abort);p.signal?.removeEventListener("abort",abort)});
    },
    notify(e){
      signal.throwIfAborted();
      if(e.type==="info"||e.type==="progress")return;
      const device=method==="device_code";
      ensure(e.type===(device?"device_code":"auth_url"));
      const url=new URL(device?e.verificationUri:e.url);
      ensure(url.protocol==="https:"&&!url.port&&!url.username&&!url.password&&!url.hash&&domains[provider].includes(url.hostname)&&url.href.length<=8192);
      // The pinned SDK uses boolean switches whose names resemble credentials.
      // Match the exact endpoint and method, and reject duplicate flags.
      const codex=provider==="openai-codex"&&method==="browser";
      const claude=provider==="anthropic"&&["browser","copy_code"].includes(method);
      if(codex||claude){
        ensure(e.url.startsWith(url.origin+"/oauth/authorize?"));
        const flags=codex?["id_token_add_organizations","codex_cli_simplified_flow"]:["code"];
        const fields=["response_type","client_id","redirect_uri","scope","code_challenge","code_challenge_method","state"];
        for(const [key,value] of url.searchParams){
          ensure(url.searchParams.getAll(key).length===1);
          ensure(flags.includes(key)?value==="true":fields.includes(key)||codex&&key==="originator");
        }
      }else ensure(![...url.searchParams.keys()].some(k=>/token|secret|^code$|password|api[_-]?key|credential|code_verifier/i.test(k)));
      const flow=device?"device_code":method==="copy_code"?"copy_code":"callback_url";
      const info={public:{flow,auth_url:url.href}};
      if(device){
        ensure(/^[a-z0-9-]{3,64}$/i.test(e.userCode));
        info.public.user_code=e.userCode;
        if(e.expiresInSeconds>0)s.deadline(Math.min(s.expires,Date.now()+1000*e.expiresInSeconds));
      }else{
        const router=provider==="openrouter";
        const name=router?"callback_url":"redirect_uri";
        ensure(url.searchParams.getAll(name).length===1);
        const redirect=url.searchParams.get(name);
        if(router)ensure(/^http:\/\/(localhost|127\.0\.0\.1):\d{4,5}\/oauth\/callback\/[a-f0-9-]{36}$/.test(redirect));
        else{
          ensure(url.searchParams.getAll("state").length===1&&url.searchParams.get("state"));
          info.state=url.searchParams.get("state");
          ensure(provider==="openai-codex"?redirect==="http://localhost:1455/auth/callback":
            method==="copy_code"?redirect==="https://platform.claude.com/oauth/code/callback":/^http:\/\/localhost:\d{4,5}\/callback$/.test(redirect));
        }
        info.redirect=redirect;
      }
      s.info=info;s.ready();
    }
  };
}
export async function piLogin(s,lease){
  ensure(Object.hasOwn(domains,s.provider));
  const home=await piHome(s.user,"oauth_"+s.provider);
  try{
    const signal=s.controller.signal;
    const rt=await runtime(home,signal);
    const credential=await rt.login(s.provider,"oauth",piInteraction(s));
    s.phase="verify";
    await rt.settleCredentialWrites();
    ensure(credential.type==="oauth"&&credential.access&&(await rt.getAvailable(s.provider,{signal})).length);
    await serial(s.key,async()=>{
      signal.throwIfAborted();
      ensure(s.status==="pending"&&Date.now()<s.expires);
      s.phase="publish";
      await bridge(lease,"login",credential,signal);
      s.committed=true;
    });
  }finally{await rm(home,{recursive:true,force:true})}
}

// Serial per login generation, not per conversation. Persist rotations
// before handing an isolated, sufficiently long-lived snapshot to the CLI.
async function oauthRuntime(home,provider,value,writeback,timeout,signal,known){
  const file=join(home,"auth.json"),credential=JSON.parse(value);
  ensure(credential.type==="oauth"&&credential.access);
  await writePrivate(file,{[provider]:credential});
  const rt=await runtime(home,signal);
  const validity=timeout+360000;
  signal?.throwIfAborted();
  // Pi races getAuth with its signal but the provider may already have
  // invalidated the refresh token. Finish this bounded operation in isolation.
  let auth,failure;
  try{auth=await rt.getAuth(provider,{env:{},signal:AbortSignal.timeout(20000),minOAuthValidityMs:validity})}
  catch(error){failure=error}
  await rt.settleCredentialWrites();
  const st=await lstat(file);
  ensure(st.isFile()&&st.nlink===1&&st.uid===process.getuid()&&st.size<128<<10);
  const next=JSON.parse(await readFile(file,"utf8"))[provider];
  if(next?.type==="oauth"&&next.access&&JSON.stringify(next)!==value){
    await bridge(writeback,"refresh",next);
  }else{
    for(let e=failure;e;e=e.cause){
      if(/\binvalid_grant\b|refresh unauthorized|(?:\bstatus[= :]+|refresh failed \()40[13]\b/i.test(e.message)){
        await bridge(writeback,"reauth");
        break;
      }
    }
  }
  signal?.throwIfAborted();
  ensure(auth&&next?.access&&Number.isFinite(next.expires)&&next.expires>Date.now()+validity);
  for(const token of [credential.access,credential.refresh,next.access,next.refresh])if(token)known?.add(token);
  return rt;
}
export async function prepareWorker(body,signal){
  const home=await piHome(body.user_id,body.account_id);
  try{
    const {thinking,apiKey}=await piAccount(body,home,body.lease,15*60_000,signal,new Set());
    ensure(!apiKey);
    return {thinking};
  }finally{await rm(home,{recursive:true,force:true})}
}

export async function piAccount(body,home,lease,timeout,signal,known){
  const {account_id,model}=body;
  ensure(validModel(model));
  return serial(providerPool+":"+account_id,async()=>{
    signal.throwIfAborted();
    const {version,provider,protocol,value,writeback}=await bridge(lease,"material",null,signal);
    ensure(version===1);
    if(protocol){
      ensure(account_id.startsWith("key_")&&["openai-completions","anthropic-messages"].includes(protocol)&&!value);
      return {provider:"paico",apiKey:lease,protocol,thinking:"off",vision:false};
    }
    ensure(providers.has(provider)&&value);
    known.add(value);
    const oauth=account_id==="oauth_"+provider;
    ensure(oauth||account_id.startsWith("key_"));
    const rt=oauth?await oauthRuntime(home,provider,value,writeback,timeout,signal,known):await runtime(home,signal);
    const m=rt.getModel(provider,model);
    ensure(m&&m.id===model&&m.provider===provider);
    const options=await levels(m);
    const thinking=body.thinking||defaultThinking(options);
    ensure(!body.thinking||options.includes(body.thinking));
    if(oauth)ensure((await rt.getAvailable(provider,{signal})).some(entry=>entry.id===model));
    return {provider,apiKey:oauth?undefined:value,thinking,vision:m.input.includes("image")};
  });
}
