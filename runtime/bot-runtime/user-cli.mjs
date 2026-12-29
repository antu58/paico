import { spawn, execFile } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { chmod, lstat, mkdir, readdir, readFile, readlink, realpath, rename, rm, writeFile } from "node:fs/promises";
import http from "node:http";
import { delimiter, isAbsolute, join, resolve } from "node:path";
import { promisify, stripVTControlCharacters } from "node:util";
import { agyOmittedThinking, agyQuota, agentConfiguration, agentEnv, googleBinding, hasAgyCredentials, probe, proxyEnv, readAgentFile, resolveAgent } from "./cloud-agents.mjs";
import { publishGoogle, piLogin, piCallback, piModels, prepareWorker, serial } from "./pi-models.mjs";

const domains={agy:["accounts.google.com","antigravity.google"]};
const uid = /^[a-f0-9]{32}$/;
const reject = (status=400)=>{throw Object.assign(new Error("Login unavailable"),{status})};
const check = (user, engine)=>{
  if(typeof user!=="string"||!uid.test(user)||engine!=="agy")reject();
};
export async function privateDir(path){
  await mkdir(path,{mode:0o700}).catch(e=>{if(e.code!=="EEXIST")throw e});
  const info=await lstat(path);
  if(!info.isDirectory()||info.uid!==process.getuid()||await realpath(path)!==path)reject(503);
  if((info.mode&0o777)!==0o700)await chmod(path,0o700);
  return path;
}
export async function userLocation(user,engine,env=process.env){
  check(user,engine);
  const root=env.SKIFF_USER_CLI_HOMES_DIR||"/data/user-cli-homes";
  if(!isAbsolute(root)||resolve(root)!==root||root==="/")reject(503);
  await privateDir(root);
  const parent=await privateDir(join(root,user));
  const home=await privateDir(join(parent,engine));
  // Only trusted installation paths, never the tenant's own PATH or the
  // operator's home, keychain, XDG settings, provider variables or API keys.
  const dir=env.CLOUD_AGENTS_DIR||"/data/cloud-agents";
  const paths=[join(dir,"bin"),...(env.PATH||"").split(delimiter).filter(isAbsolute)];
  return {home,dir,paths:[...new Set(paths)],personal:true};
}
export const personalEnv=proxyEnv;

const catalogs=new Map(), flights=new Map();
const loginTTL=60_000, softTTL=8*60_000, modelTTL=30*60_000;
export function personalAgent(user,engine,env=process.env,refresh=false){
  check(user,engine);
  return serial(user+":"+engine,()=>scanAgent(user,engine,env,refresh));
}
function cacheCatalog(home,entry){
  if(!entry){catalogs.delete(home);return}
  if(!catalogs.has(home)&&catalogs.size>=512)catalogs.delete(catalogs.keys().next().value);
  catalogs.set(home,entry);
}
async function snapshot(user,engine,location,executable,sourceEnv){
  const {home}=location;
  const info=await lstat(home);
  const config=await agentConfiguration(engine,location,sourceEnv);
  const binary=await lstat(executable.resolved);
  const binding=await googleBinding(home);
  const owner=[user,engine,info.dev,info.ino].join(":");
  const key=createHash("sha256").update(JSON.stringify([owner,binding,executable.resolved,binary.dev,binary.ino,binary.size,
    binary.mtimeMs,binary.ctimeMs,config.unified,...config.files])).digest("hex");
  return {owner,key,config,binding};
}
// Staging may await quota, skills and history I/O after the account lock
// was released. Fence dispatch against logout, account replacement or refresh.
export function currentAgyAccount(user,account,env=process.env){
  return serial(user+":agy",async()=>{
    const location=await userLocation(user,"agy",env);
    const executable=await resolveAgent("agy",location);
    if(!executable||location.home!==account.location.home)return false;
    return (await snapshot(user,"agy",location,executable,personalEnv(env))).key===account.key;
  });
}
function describe(p){
  const logged_in=p.available;
  if(!logged_in){p.models=[];p.default_model=p.default_thinking=""}
  return {...p,logged_in};
}

async function catalog(home,key){
  let entry=catalogs.get(home);
  if(!entry){
    const raw=await readAgentFile(home,".paico-models.json");
    if(!raw)return;
    // A persisted directory never carries a live login verdict.
    try{
      const {key,at,version,models,default_model,default_thinking}=JSON.parse(raw);
      entry={key,at,version,models,default_model,default_thinking};
    }catch{return}
  }
  const age=Date.now()-entry.at;
  if(entry.key===key&&age>=0&&age<modelTTL&&typeof entry.version==="string"&&Array.isArray(entry.models)&&entry.models.length)return entry;
}

function verifiedLogin(entry){
  const age=Date.now()-entry?.verifiedAt;
  return age>=0&&age<loginTTL;
}

// Ordinary settings and turn staging never spawn a CLI or wait for discovery.
export async function localAgent(user,engine,env=process.env){
  const location=await userLocation(user,engine,env);
  const executable=await resolveAgent(engine,location);
  if(!executable)return null;
  const sourceEnv=personalEnv(env);
  const {config,key,binding}=await snapshot(user,engine,location,executable,sourceEnv);
  const entry=await catalog(location.home,key);
  const {p,rawAgyFamilies,issue,clean}=await probe(engine,location,false,config,config.secrets,sourceEnv,entry,executable);
  return {agent:describe(p),rawAgyFamilies,location,executable,config,sourceEnv,issue,key,binding,entry,clean};
}

async function scanAgent(user,engine,env,refresh,stage,rechecking=false){
  const location=stage||await userLocation(user,engine,env);
  const {home}=location;
  const executable=await resolveAgent(engine,location);
  if(!executable){catalogs.delete(home);return null}
  const sourceEnv=personalEnv(env);
  const {config,key,owner,binding}=await snapshot(user,engine,location,executable,sourceEnv);
  let entry=refresh?null:await catalog(home,key);
  const verified=verifiedLogin(entry)&&config.unified==="absent"&&hasAgyCredentials(config.files,sourceEnv);
  const {p,rawAgyFamilies,issue,reusedModels}=await probe(engine,location,true,config,config.secrets,sourceEnv,entry,verified?executable:null);
  // Both status and model discovery can rotate OAuth files. Never bind
  // results to different credentials, a replacement home or a new binding.
  const current=await snapshot(user,engine,location,executable,sourceEnv);
  if(current.key!==key){
    if(!rechecking&&current.owner===owner&&current.binding===binding)return scanAgent(user,engine,env,true,stage,true);
    reject(503);
  }
  const file=join(home,".paico-models.json");
  if(!issue&&p.available&&p.models.length){
    // Keep only validated effort IDs, including unsuffixed Worker models.
    const models=[...rawAgyFamilies].flatMap(([id,f])=>[...(f.plain?[id]:[]),...f.raw.values()]);
    const at=reusedModels?entry.at:Date.now();
    const verifiedAt=verified?entry.verifiedAt:Date.now();
    entry={key,at,version:p.version,models,default_model:p.default_model,default_thinking:p.default_thinking};
    if(!reusedModels){
      const tmp=join(home,".paico-models-"+randomBytes(16).toString("hex"));
      await writeFile(tmp,JSON.stringify(entry),{mode:0o600,flag:"wx"});
      await rename(tmp,file);
    }
    entry.verifiedAt=verifiedAt;
    if(!stage)cacheCatalog(home,entry);
  }else if(issue==="login_required"||issue==="no_token_file"){
    catalogs.delete(home);
    await rm(file,{force:true});
  }
  return {agent:describe(p),rawAgyFamilies,location,executable,config,sourceEnv,entry,issue,key,binding};
}

export async function probeUser(user,env=process.env,refresh=false,target={}){
  const models=refresh||target.engine==="agy";
  const key=JSON.stringify([env.SKIFF_USER_CLI_HOMES_DIR,user,"agy",refresh,target.binding]);
  if(models&&flights.has(key))return flights.get(key);
  const run=async()=>{
    try{
      let e=await localAgent(user,"agy",env);
      const disconnected=()=>target.binding!==undefined&&e&&
        (e.binding!==target.binding||!hasAgyCredentials(e.config.files,e.sourceEnv)||e.config.unified==="invalid");
      if(models&&e&&!disconnected()&&(refresh||!verifiedLogin(e.entry))){
        e=await personalAgent(user,"agy",env,refresh);
      }
      if(disconnected())return {google:{engine:"agy",found:true,logged_in:false,models:[]},binding:e.binding};
      if(models&&!refresh&&!e?.issue&&Date.now()-e?.entry?.at>=softTTL)void probeUser(user,env,true,target);
      const incomplete=models&&!e||!!e?.issue&&!["login_required","no_token_file"].includes(e.issue);
      return {google:e?.agent,binding:e?.binding||"",incomplete,
        omitted_thinking:models&&!incomplete&&e?.entry?agyOmittedThinking(e):undefined};
    }catch{return {incomplete:true}}
  };
  if(!models)return run();
  const pending=run().finally(()=>flights.delete(key));
  flights.set(key,pending);
  return pending;
}

// A redirect must be part of the provider request itself. Reject alternate
// numeric host spellings, encodings, credentials, fragments and path tricks.
function loopback(raw){
  if(!/^http:\/\/(localhost|127\.0\.0\.1):[1-9]\d{3,4}(?:\/[\w/-]*)?(?:\?[^\s#\\]*)?$/.test(raw))return;
  const url=URL.parse(raw);
  if(url&&Number(url.port)>=1024&&!url.pathname.includes("//"))return url;
}
// HTTPS callbacks are never fetched. Bind them to the exact provider
// endpoint advertised by the CLI before forwarding anything to stdin.
function httpsCallback(engine,raw){
  if(!raw?.startsWith("https://")||/[\x00-\x20\x7f#\\]/.test(raw))return;
  const url=URL.parse(raw);
  if(!url||url.port||!domains[engine].includes(url.hostname))return;
  if(raw.split("?",1)[0]!==url.origin+url.pathname)return;
  return url;
}
function parseLogin(engine,text){
  text=stripVTControlCharacters(text);
  for(const match of text.matchAll(/https:\/\/[^\s<>"'`]+/g)){
    const url=URL.parse(match[0]);
    if(!url||url.username||url.password||url.port||url.hash||!domains[engine].includes(url.hostname)||url.href.length>8192)continue;
    if([...url.searchParams.keys()].some(k=>/token|secret|^code$|password/i.test(k)))continue;
    const uri=url.searchParams.get("redirect_uri");
    const redirect=loopback(uri||url.searchParams.get("redirect_url")||url.searchParams.get("redirect")||"");
    const endpoint=httpsCallback(engine,uri);
    const httpsRedirect=endpoint&&endpoint.origin+endpoint.pathname;
    return {redirect,httpsRedirect,state:url.searchParams.get("state"),public:{flow:"callback_url",auth_url:url.href}};
  }
}
async function ownsListener(pid,port){
  // Match the actual socket, not just a port printed in a URL. The CLI can
  // be an npm wrapper, so include its process group (but no other sessions).
  if(process.platform==="darwin"){
    const {stdout}=await promisify(execFile)("/usr/sbin/lsof",["-nP","-a","-g"+pid,"-iTCP:"+port,"-sTCP:LISTEN","-Fn"],{env:{},windowsHide:true,timeout:1500});
    return stdout.split("\n").some(line=>line==="n127.0.0.1:"+port||line==="n*:"+port);
  }
  const listeners=new Set();
  const hex=Number(port).toString(16).toUpperCase().padStart(4,"0");
  for(const line of (await readFile("/proc/net/tcp","utf8")).split("\n")){
    const fields=line.trim().split(/\s+/);
    if(fields[3]==="0A"&&["0100007F:"+hex,"00000000:"+hex].includes(fields[1]))listeners.add("socket:["+fields[9]+"]");
  }
  if(!listeners.size)return false;
  for(const proc of await readdir("/proc")){
    if(!/^\d+$/.test(proc))continue;
    const stat=await readFile("/proc/"+proc+"/stat","utf8").catch(()=>"");
    if(Number(stat.slice(stat.lastIndexOf(")")+2).split(" ")[2])!==pid)continue;
    const dir="/proc/"+proc+"/fd/";
    for(const fd of await readdir(dir).catch(()=>[]))if(listeners.has(await readlink(dir+fd).catch(()=>"")))return true;
  }
  return false;
}
function validateCallbackFields(params){
  for(const [key,value] of params){
    if(!["code","state","scope","authuser","prompt","hd","iss","session_state"].includes(key)||params.getAll(key).length!==1||/[\x00-\x1f\x7f]/.test(value))reject();
  }
}
async function forward(s,value){
  const {redirect,httpsRedirect,state}=s.info;
  const code=/^[A-Za-z0-9_./~-]{6,2048}(?:#[A-Za-z0-9_-]{1,512})?$/;
  if(!redirect){
    let input=value;
    if(httpsRedirect&&value.startsWith("https://")){
      const url=httpsCallback(s.engine,value);
      if(!url||url.origin+url.pathname!==httpsRedirect)reject();
      const params=url.searchParams;
      validateCallbackFields(params);
      if(params.get("state")!==state)reject();
      value=params.get("code")||"";
    }
    if(!code.test(value)||value.startsWith("/")||value.startsWith("-")||s.child.stdin.destroyed)reject();
    s.child.stdin.end(input+"\n");
    return;
  }
  const url=code.test(value)?new URL(redirect):loopback(value);
  if(!url||url.port!==redirect.port||url.pathname!==redirect.pathname)reject();
  if(code.test(value)){
    url.searchParams.set("code",value);
    if(state)url.searchParams.set("state",state);
  }
  const params=url.searchParams;
  validateCallbackFields(params);
  if(!code.test(params.get("code")||"")||params.get("state")!==state)reject();
  if(!await ownsListener(s.child.pid,redirect.port).catch(()=>false)||s.status!=="pending")reject();
  await new Promise((resolve,reject)=>{
    const req=http.get({host:"127.0.0.1",port:redirect.port,path:redirect.pathname+url.search,headers:{Host:redirect.host},agent:false},res=>{
      res.destroy(); // Never follow a redirect or expose a provider response.
      if(res.statusCode>=200&&res.statusCode<400)resolve();else reject(new Error("Callback failed"));
    });
    req.setTimeout(3000,()=>req.destroy());
    req.on("error",reject);
  });
}

// Diagnostics are an allowlist, never a sanitized copy of CLI output.
function loginIssue(chunk){
  if(/state mismatch|invalid (?:oauth )?state/i.test(chunk))return "state_mismatch";
  if(/token exchange failed|exchang(?:e|ing) (?:the )?authorization code|invalid_grant|failed to authenticate with authorization code/i.test(chunk))return "token_exchange_failed";
  if(/onboarding (?:incomplete|failed|not complete)|failed to onboard/i.test(chunk))return "onboarding_incomplete";
}
function warnLogin(s,stage,reason){
  console.warn("cli_login",{engine:s.engine,stage,exit_code:s.child?.exitCode??null,reason});
}

export class LoginManager {
  sessions=new Map();
  constructor(env=process.env,ttl=300000){this.env=env;this.ttl=ttl}
  async finish(s,status){
    if(s.status!=="pending")return;
    if(s.committed)status="completed";
    s.controller.abort();
    clearTimeout(s.timer);clearTimeout(s.flush);
    if(s.child?.pid)try{process.kill(-s.child.pid,"SIGKILL")}catch{}
    s.child?.stdin.destroy();
    // Pi errors may contain provider responses or OAuth material. Log only
    // the controlled phase, never the error or the authorization challenge.
    if(s.engine==="pi"&&status==="failed")warnLogin(s,s.phase||(s.submitted?"exchange":s.info?"authorize":"start"),"oauth_login_failed");
    delete s.info;
    if(s.engine==="agy"){
      let stage="probe_unavailable",reason;
      if(status==="expired")warnLogin(s,"timeout","login_timeout");
      if(status==="failed")warnLogin(s,"exit",s.issue||"cli_exit");
      try{
        if(status==="completed"){
          if(s.lease)await writeFile(join(s.stage.home,".paico-binding"),s.id,{flag:"wx",mode:0o600});
          const account=await scanAgent(s.user,s.engine,this.env,true,s.stage);
          if(!account?.agent.available){reason=s.issue||account?.issue||"probe_failed";reject()}
          if(s.engine==="agy"&&!hasAgyCredentials(account.config.files,account.sourceEnv)){reason="no_token_file";reject()}
          if(account.issue==="probe_timeout")warnLogin(s,"probe",account.issue);
          stage="publish";
          // Never publish a partially authorized or canceled login. Preserve
          // the old account until the replacement has successfully signed in.
          const {home}=await userLocation(s.user,s.engine,this.env);
          catalogs.delete(home);
          const previous=home+".previous";
          if(Date.now()>=s.expires)reject();
          let moved=false;
          try{
            if(s.lease)await publishGoogle(s.lease,s.id,"stage");
            await rm(previous,{recursive:true,force:true});
            await rename(home,previous);moved=true;
            await rename(s.stage.home,home);
            if(s.lease)await publishGoogle(s.lease,s.id,"login");
          }catch(e){
            // Never undo a committed rename on a lost ACK. An indeterminate
            // outcome leaves both homes intact and the Core fence in charge.
            const {committed}=s.lease?await publishGoogle(s.lease,s.id,"status"):{committed:false};
            if(typeof committed!=="boolean")reject(503);
            if(!committed){
              if(moved){
                await rm(home,{recursive:true,force:true});
                await rename(previous,home);
              }
              if(s.lease)await publishGoogle(s.lease,s.id,"rollback");
              throw e;
            }
          }
          await rm(previous,{recursive:true,force:true}).catch(()=>{});
          // Rename preserves the inode. Reuse the staged result only when
          // credentials and executable still match, avoiding a second cold scan.
          cacheCatalog(home,account.entry);
        }
      }catch{
        warnLogin(s,stage,reason||(stage==="publish"?"publish_failed":"probe_failed"));
        status="failed";
      }
      await rm(s.stage.home,{recursive:true,force:true}).catch(()=>{});
    }
    s.status=status;s.ready();
    delete s.child;delete s.stage;delete s.lease;
    setTimeout(()=>this.sessions.delete(s.id),300000).unref();
  }
  async stop(key){
    for(const s of this.sessions.values())if(s.key===key&&s.status==="pending")await this.finish(s,"canceled");
  }
  async start(user,provider,method,lease,signal){
    const engine=provider==="google"?"agy":"pi";
    const key=user+":"+(engine==="agy"?"agy":"oauth_"+provider);
    const s=await serial(key,async()=>{
      await this.stop(key);
      if(this.sessions.size>=2048||[...this.sessions.values()].filter(s=>s.status==="pending").length>=64)reject(429);
      const id=randomBytes(16).toString("hex");
      const {promise,resolve:ready}=Promise.withResolvers();
      const s={id,key,user,provider,method,engine,lease,controller:new AbortController(),ready,promise,status:"pending",
        deadline:expires=>{
          clearTimeout(s.timer);s.expires=expires;
          s.timer=setTimeout(()=>serial(key,()=>this.finish(s,"expired")),expires-Date.now()).unref();
        }
      };
      if(engine==="pi"){
        piLogin(s,lease).then(()=>serial(key,()=>this.finish(s,"completed")),()=>serial(key,()=>this.finish(s,"failed")));
      }else{
        const location=await userLocation(user,engine,this.env);
        const exe=await resolveAgent(engine,location);
        if(!exe)reject(404);
        const home=await privateDir(location.home+".login");
        await rm(home,{recursive:true,force:true});
        await privateDir(home);
        const env=agentEnv(engine,home,location.paths.join(delimiter),personalEnv(this.env));
        Object.assign(env,{NO_BROWSER:"true",BROWSER:"false",TMPDIR:home});
        s.stage={...location,home};
        this.launch(s,exe.file,env,["login","--no-browser"]);
      }
      this.sessions.set(id,s);
      s.deadline(Date.now()+this.ttl);
      return s;
    });
    const cancel=()=>serial(key,()=>this.finish(s,"canceled"));
    if(signal?.aborted)await cancel();else signal?.addEventListener("abort",cancel,{once:true});
    await Promise.race([s.promise,new Promise(r=>setTimeout(r,8000).unref())]);
    return this.view(s);
  }
  launch(s,file,env,args){
    const {engine,ready}=s;
    const done=status=>serial(s.key,()=>this.finish(s,status));
    let child;
    try{child=s.child=spawn(file,args,{cwd:s.stage.home,env,windowsHide:true,detached:process.platform!=="win32",stdio:"pipe"})}
    catch{s.issue="spawn_failed";done("failed");return}
    let text="";
    const collect=chunk=>{
      if(s.status!=="pending")return;
      s.issue||=loginIssue(chunk);
      if(s.info)return;
      if(text.length+chunk.length>65536){child.stdout.pause();child.stderr.pause();s.issue="output_limit";done("failed");return}
      text+=chunk;
      clearTimeout(s.flush);
      s.flush=setTimeout(()=>{
        if(s.status!=="pending")return;
        s.info=parseLogin(engine,text);
        if(s.info){text="";ready()}
      },80);
    };
    child.stdout.setEncoding("utf8").on("data",collect);
    child.stderr.setEncoding("utf8").on("data",collect);
    child.stdin.on("error",()=>{});
    child.once("error",()=>{s.issue="spawn_failed";done("failed")});
    child.once("close",code=>{
      if(Date.now()>=s.expires)return done("expired");
      done(code===0?"completed":"failed");
    });
  }
  async view(s){
    const result={session_id:s.id,provider:s.provider,status:s.status,expires_at:new Date(s.expires).toISOString()};
    if(s.status==="pending")Object.assign(result,s.info?.public);
    return result;
  }
  async handle(method,path,body,signal){
    const user=body?.user_id;
    if(typeof user!=="string"||!uid.test(user))reject();
    if(path==="/probe"&&method==="POST")return probeUser(user,this.env,body.validate==="true",body);
    if(path==="/worker"&&method==="POST")return prepareWorker(body,signal);
    if(path==="/usage"&&method==="POST"){
      const e=await localAgent(user,"agy",this.env);
      if(!e?.agent.logged_in||e.binding!==body.binding)reject(409);
      const quota=await agyQuota(e.executable,e.location,e.clean,e.sourceEnv);
      if(!quota||!await currentAgyAccount(user,e,this.env))reject(503);
      return {...quota,scope:"user"};
    }
    if(path==="/models"&&method==="POST")return piModels(user,body.provider,body.lease,signal);
    if(path==="/login/start"&&method==="POST")return this.start(user,body.provider,body.method,body.lease,signal);
    const account=path.match(/^\/accounts\/([a-f0-9]{32})\/([a-z]+)$/);
    if(account&&method==="DELETE"&&account[1]===user){
      const engine=account[2],key=user+":"+engine;
      check(user,engine);
      await serial(key,async()=>{
        const {home}=await userLocation(user,engine,this.env);
        if(body.binding!==undefined&&await googleBinding(home)!==body.binding&&(await readdir(home)).length)reject(409);
        await this.stop(key);
        catalogs.delete(home);
        await rm(home,{recursive:true,force:true});
        await rm(home+".login",{recursive:true,force:true});
        await rm(home+".previous",{recursive:true,force:true});
      });
      return {deleted:true};
    }
    const route=path.match(/^\/login\/([a-f0-9]{32})(?:\/(callback|cancel))?$/);
    const s=route&&this.sessions.get(route[1]);
    if(!s||s.user!==user||method!==(route[2]?"POST":"GET"))reject(404);
    // A read can still return pending while a slow catalog probe holds the
    // publication lock. Only callbacks and cancellation mutate the session.
    if(!route[2])return this.view(s);
    await serial(s.key,async()=>{
      if(route[2]==="cancel")await this.finish(s,"canceled");
      if(route[2]==="callback"){
        if(s.status!=="pending"||s.submitted||!["callback_url","copy_code"].includes(s.info?.public.flow))reject(409);
        if(typeof body.callback!=="string"||!body.callback||body.callback.length>8192)reject();
        if(s.engine==="pi"){
          if(!s.manual||!piCallback(s.info,body.callback))reject();
          s.manual(body.callback);
        }else await forward(s,body.callback);
        s.submitted=true;
      }
    });
    return this.view(s);
  }
}
