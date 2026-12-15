import { spawn, execFile } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { chmod, lstat, mkdir, readdir, readFile, readlink, realpath, rename, rm, writeFile } from "node:fs/promises";
import http from "node:http";
import { delimiter, isAbsolute, join, resolve } from "node:path";
import { promisify, stripVTControlCharacters } from "node:util";
import { agentConfiguration, agentEnv, engines, hasAgyCredentials, probe, proxyEnv, resolveAgent, validModel } from "./cloud-agents.mjs";

// No shell, PTY, provider selection, argv or arbitrary stdin from the client.
// Gemini 0.73 gates manual OAuth on isInteractive(). --acp enables that
// branch with pipes; the models subcommand exits before the ACP server or
// prompt loop starts. Keep the ordinary catalog probe non-interactive.
const commands = {
  copilot:["login"],cursor:["login"],kimi:["login"],
  codex: ["login", "--device-auth"], claude: ["auth", "login"],
  gemini: ["--acp", "models", "list", "--output-format", "json"],
  agy: ["login", "--no-browser"], zcode: ["login", "--no-browser"]
};
const domains = {
  copilot:["github.com"],cursor:["cursor.com","www.cursor.com","authenticator.cursor.sh"],
  kimi:["kimi.com","www.kimi.com","auth.kimi.com","kimi.moonshot.cn"],
  codex: ["auth.openai.com", "chatgpt.com"], claude: ["claude.ai", "platform.claude.com", "console.anthropic.com"],
  gemini: ["accounts.google.com"], agy: ["accounts.google.com", "antigravity.google"],
  zcode: ["z.ai", "chat.z.ai", "zcode.z.ai", "open.bigmodel.cn", "bigmodel.cn"]
};
const instructions = {
  device_code: {zh:"打开官方授权页，输入设备码，完成后返回。", en:"Open the official link, enter the device code and return."},
  callback_url: {zh:"在官方页面登录，粘贴完整回调链接或一次性授权码。", en:"Sign in and paste the full redirect URL or one-time code."}
};
const uid = /^[a-f0-9]{32}$/;
const reject = (status=400)=>{throw Object.assign(new Error("Login unavailable"),{status})};
const check = (user, engine)=>{
  if(typeof user!=="string"||!uid.test(user)||!engines.includes(engine))reject();
};
const locks = new Map();
async function serial(key, task){
  const next=(locks.get(key)||Promise.resolve()).catch(()=>{}).then(task);
  locks.set(key,next);
  try{return await next}finally{if(locks.get(key)===next)locks.delete(key)}
}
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

const preferences={
  copilot:[[/mini|haiku|flash/i,/sonnet|^auto$/i],[/opus|codex|pro/i,/sonnet/i]],
  cursor:[[/^auto$/i,/mini|flash|haiku/i],[/opus|codex|pro/i,/sonnet|composer/i]],
  kimi:[[/flash|turbo|lite/i],[/thinking|reason|pro/i]],
  codex:[[/\bsol\b/i,/mini/i,/balanced|chat/i],[/\bastra\b/i,/pro|codex|reason/i]],
  claude:[[/sonnet/i,/haiku/i],[/opus/i,/sonnet/i]],
  gemini:[[/flash(?!-lite)|balanced|standard/i,/flash/i],[/neon/i,/pro/i]],
  zcode:[[/balanced|standard|flash/i],[/flagship|pro|max|ultra|plus/i]]
};
export function recommend(engine,models,exec=false){
  if(!models.length)return null;
  const patterns=preferences[engine==="agy"?"gemini":engine][exec?1:0];
  const rank=m=>{
    const i=patterns.findIndex(pattern=>pattern.test(m.id));
    if(!exec&&engine==="zcode"&&m.is_default)return -1;
    if(i!==-1)return i;
    if(exec&&/mini|lite|flash|haiku|nano/i.test(m.id))return 100;
    return patterns.length+(!exec&&!m.is_default?1:0);
  };
  const best=[...models].sort((a,b)=>rank(a)-rank(b)||b.id.localeCompare(a.id,"en",{numeric:true}))[0];
  const scale=["off","minimal","low","medium","high","xhigh","max"];
  const distance=level=>Math.abs(scale.indexOf(level)-(exec?4:3));
  const levels=[...(best.supported_thinking_levels||[])].sort((a,b)=>distance(a)-distance(b)||scale.indexOf(b)-scale.indexOf(a));
  return {engine,model:best.id,thinking:levels[0]||""};
}

// Only sanitized capability metadata may be cached. Re-read the credential
// files on every lookup; a deleted/replaced account cannot hit an old entry.
const catalogs=new Map();
const loginTTL=60_000, modelTTL=30*60_000;
export function personalAgent(user,engine,env=process.env,refresh=false){
  check(user,engine);
  return serial(user+":"+engine,()=>scanAgent(user,engine,env,refresh));
}
function cacheCatalog(home,entry){
  if(!entry){catalogs.delete(home);return}
  if(catalogs.size>=512)catalogs.delete(catalogs.keys().next().value);
  catalogs.set(home,entry);
}
async function snapshot(user,engine,location,executable,sourceEnv){
  const {home}=location;
  const info=await lstat(home);
  const config=await agentConfiguration(engine,location,sourceEnv);
  const binary=await lstat(executable.resolved);
  const owner=[user,engine,info.dev,info.ino].join(":");
  const key=createHash("sha256").update(JSON.stringify([owner,executable.resolved,binary.dev,binary.ino,binary.size,
    binary.mtimeMs,binary.ctimeMs,config.unified,...config.files])).digest("hex");
  return {owner,key,config};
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
  return {...p,auth_kind:"cli_login",logged_in,recommended_chat:recommend(p.engine,p.models),recommended_exec:recommend(p.engine,p.models,true)};
}

// Do not queue ordinary reads or chat behind a slow interactive discovery.
// Only the serialized login/refresh path writes catalogs. The immutable
// snapshot key binds cached models to this installation and login generation.
export async function localAgent(user,engine,env=process.env){
  const location=await userLocation(user,engine,env);
  const executable=await resolveAgent(engine,location,true);
  if(!executable)return null;
  const sourceEnv=personalEnv(env);
  const {config,key}=await snapshot(user,engine,location,executable,sourceEnv);
  const cached=catalogs.get(location.home);
  const models=cached?.key===key&&cached.models&&Date.now()-cached.models.at<modelTTL?cached.models:null;
  const {p,rawAgyFamilies,issue}=await probe(engine,location,false,config,config.secrets,sourceEnv,models,executable);
  return {agent:describe(p),rawAgyFamilies,location,executable,config,sourceEnv,issue,key};
}

async function scanAgent(user,engine,env,refresh,stage,rechecking=false){
  const location=stage||await userLocation(user,engine,env);
  const {home}=location;
  const cached=refresh?null:catalogs.get(home);
  // Drop stale entries even when resolution, discovery or publication fails.
  catalogs.delete(home);
  const executable=await resolveAgent(engine,location);
  if(!executable)return null;
  const sourceEnv=personalEnv(env);
  const {config,key,owner}=await snapshot(user,engine,location,executable,sourceEnv);
  const prior=cached?.key===key?cached:null;
  const now=Date.now();
  const models=prior?.models&&now-prior.models.at<modelTTL?prior.models:null;
  let result=prior?.login&&now-prior.login.at<loginTTL&&(!prior.models||models)?prior.login.result:null;
  let entry=prior,issue;
  if(!result){
    const discovery=await probe(engine,location,true,config,config.secrets,sourceEnv,models);
    const {p,rawAgyFamilies}=discovery;
    issue=discovery.issue;
    if(engine==="agy"){
      // Both status and model discovery can rotate OAuth files. Re-probe
      // once under the same account lock; never bind old models to new bytes.
      const current=await snapshot(user,engine,location,executable,sourceEnv);
      if(current.key!==key){
        if(!rechecking&&current.owner===owner)return scanAgent(user,engine,env,true,stage,true);
        p.available=p.runnable=false;p.status="unavailable";issue="login_required";
      }
    }
    if(engine==="agy"&&p.available&&rawAgyFamilies&&!discovery.reusedModels){
      const models=[...rawAgyFamilies.values()].flatMap(family=>[...family.raw.values()]);
      const tmp=join(home,".paico-models-"+randomBytes(16).toString("hex"));
      await writeFile(tmp,JSON.stringify({models}),{mode:0o600,flag:"wx"});
      await rename(tmp,join(home,".paico-models.json"));
    }
    result={agent:describe(p),rawAgyFamilies};
    entry=undefined;
    if(!issue&&p.available&&p.models.length){
      const at=Date.now();
      const login=discovery.fromStatus?null:{at,result};
      // Absolute TTL: a steady stream of status checks cannot extend the catalog.
      const metadata=discovery.reusedModels?models:{at,version:p.version,models:p.models,
        default_model:p.default_model,default_thinking:p.default_thinking,rawAgyFamilies};
      entry={key,login,models:metadata};
    }else if(!discovery.fromStatus&&issue==="no_token_file"){
      entry={key,login:{at:Date.now(),result}};
    }
  }
  if(!stage)cacheCatalog(home,entry);
  return {...result,location,executable,config,sourceEnv,entry,issue,key};
}
export async function probeUser(user,env=process.env,targets=[],refresh=false){
  for(const target of targets)check(user,target);
  const incomplete=[];
  const entries=await Promise.all(engines.map(async engine=>{
    if(targets.includes(engine))return personalAgent(user,engine,env,refresh);
    try{return await localAgent(user,engine,env)}
    catch{incomplete.push(engine);return null}
  }));
  const available_engines=entries.filter(Boolean).map(e=>e.agent);
  const first=available_engines.find(e=>e.logged_in&&e.models.length);
  // An unreachable CLI is not a confirmed logout. Only send engine IDs,
  // never command output or account details, to the workspace projector.
  for(const e of entries)if(e&&(e.issue==="probe_timeout"||e.issue==="version_failed"||
    e.agent.logged_in&&!e.agent.models.length))incomplete.push(e.agent.engine);
  return {available_engines,...(incomplete.length?{incomplete_engines:incomplete}:{}),logged_in_count:available_engines.filter(e=>e.logged_in).length,
    recommended_chat:first?.recommended_chat??null,recommended_exec:first?.recommended_exec??null};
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
    if(engine==="copilot"&&url.pathname!=="/login/device")continue;
    if(engine==="cursor"&&!/^\/(?:loginDeepControl|login|auth|cli|signin)(?:[/-]|$)/i.test(url.pathname))continue;
    if(["copilot","cursor","kimi"].includes(engine)&&[...url.searchParams.keys()].some(k=>!/^(?:user_code|userCode|uuid|challenge|mode|redirectTarget|supportsSelectedTeamLogin|source|client_id|state|cli|device|type)$/i.test(k)))continue;
    const device=["codex","zcode","copilot","kimi"].includes(engine)&&(
      (url.searchParams.get("user_code")||url.searchParams.get("userCode"))?.match(/^[A-Z0-9]{3,8}-?[A-Z0-9]{3,8}$/)?.[0]||
      text.match(/(?:[Uu]ser[_ ]?[Cc]ode|[Dd]evice [Cc]ode|[Oo]ne-time [Cc]ode|设备码)["\s:：=]+([A-Z0-9]{3,8}-?[A-Z0-9]{3,8})\b/)?.[1]||
      text.match(/(?:^|\s)([A-Z0-9]{3,6}-[A-Z0-9]{3,6})(?=\s|$)/)?.[1]);
    if(engine==="kimi"&&!device&&!/verif|authoriz|device/i.test(url.pathname))continue;
    if((engine==="codex"||engine==="copilot")&&!device)continue;
    const uri=url.searchParams.get("redirect_uri");
    const redirect=loopback(uri||url.searchParams.get("redirect_url")||url.searchParams.get("redirect")||"");
    const endpoint=httpsCallback(engine,uri);
    const httpsRedirect=endpoint&&endpoint.origin+endpoint.pathname;
    const flow=device||engine==="cursor"||engine==="kimi"||engine==="zcode"&&!redirect?"device_code":"callback_url";
    return {redirect,httpsRedirect,state:url.searchParams.get("state"),public:{flow,auth_url:url.href,user_code:device||undefined,instructions:flow==="device_code"&&!device?{zh:"打开官方授权页，登录后返回。",en:"Open the official link, sign in and return."}:instructions[flow]}};
  }
}
async function ownsListener(pid,port){
  // Match the actual socket, not just a port printed in a URL. The CLI can
  // be an npm wrapper, so include its process group (but no other sessions).
  if(process.platform==="darwin"){
    const {stdout}=await promisify(execFile)("/usr/sbin/lsof",["-nP","-a","-g"+pid,"-iTCP:"+port,"-sTCP:LISTEN","-Fn"],{env:{},timeout:1500});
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
      // Agy accepts a full callback and can verify state itself. Preserve
      // only validated OAuth fields; other CLIs expect just the decoded code.
      if(s.engine!=="agy")input=value;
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
    clearTimeout(s.timer);clearTimeout(s.flush);
    if(s.child?.pid)try{process.kill(-s.child.pid,"SIGKILL")}catch{}
    s.child?.stdin.destroy();
    delete s.info;
    let stage="probe_unavailable",reason;
    if(status==="expired")warnLogin(s,"timeout","login_timeout");
    if(status==="failed")warnLogin(s,"exit",s.issue||"cli_exit");
    try{
      if(status==="completed"){
        if(s.engine==="zcode"&&validModel(s.loginModel)){
          const models=[{id:s.loginModel,is_default:true,supported_thinking_levels:[]}];
          await writeFile(join(s.stage.home,".paico-models.json"),JSON.stringify({models}),{mode:0o600,flag:"wx"});
        }
        const account=await scanAgent(s.user,s.engine,this.env,true,s.stage);
        if(!account?.agent.available){reason=s.issue||account?.issue||"probe_failed";reject()}
        if(s.engine==="agy"&&!hasAgyCredentials(account.config.files,account.sourceEnv)){reason="no_token_file";reject()}
        if(account.issue==="probe_timeout")warnLogin(s,"probe",account.issue);
        stage="publish";
        // Never publish a partially authorized or canceled login. Preserve
        // the old account until the replacement has successfully signed in.
        const {home}=await userLocation(s.user,s.engine,this.env);
        catalogs.delete(home);
        await rm(home,{recursive:true,force:true});
        await rename(s.stage.home,home);
        // Rename preserves the inode. Reuse the staged result only when
        // credentials and executable still match, avoiding a second cold scan.
        cacheCatalog(home,account.entry);
      }
    }catch{
      warnLogin(s,stage,reason||(stage==="publish"?"publish_failed":"probe_failed"));
      status="failed";
    }
    await rm(s.stage.home,{recursive:true,force:true}).catch(()=>{});
    s.status=status;s.ready();
    delete s.child;delete s.stage;delete s.loginModel;
    setTimeout(()=>this.sessions.delete(s.id),300000).unref();
  }
  async stop(key){
    for(const s of this.sessions.values())if(s.key===key&&s.status==="pending")await this.finish(s,"canceled");
  }
  async start(user,engine){
    check(user,engine);
    const key=user+":"+engine;
    const s=await serial(key,async()=>{
      await this.stop(key);
      if(this.sessions.size>=2048||[...this.sessions.values()].filter(s=>s.status==="pending").length>=64)reject(429);
      const location=await userLocation(user,engine,this.env);
      const exe=await resolveAgent(engine,location);
      if(!exe)reject(404);
      const id=randomBytes(16).toString("hex");
      const home=await privateDir(location.home+".login");
      await rm(home,{recursive:true,force:true});
      await privateDir(home);
      const env=agentEnv(engine,home,location.paths.join(delimiter),personalEnv(this.env));
      Object.assign(env,{NO_BROWSER:"true",BROWSER:"false",TMPDIR:home});
      // Copilot treats BROWSER itself as evidence that web auth is possible.
      if(engine==="copilot")delete env.BROWSER;
      if(engine==="zcode"){
        const dir=await privateDir(join(await privateDir(join(home,".zcode")),"v2"));
        env.ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=join(dir,"selection.json");
      }
      if(engine==="gemini"){
        env.GEMINI_FORCE_FILE_STORAGE="true";
        await privateDir(join(home,".gemini"));
        await writeFile(join(home,".gemini/settings.json"),JSON.stringify({security:{auth:{selectedType:"oauth-personal"}}}),{mode:0o600,flag:"wx"});
      }
      const {promise,resolve:ready}=Promise.withResolvers();
      const s={id,key,user,engine,stage:{...location,home},ready,promise,status:"pending",expires:Date.now()+this.ttl};
      this.sessions.set(id,s);
      s.timer=setTimeout(()=>serial(key,()=>this.finish(s,"expired")),this.ttl).unref();
      this.launch(s,exe.file,env,commands[engine]);
      return s;
    });
    await Promise.race([s.promise,new Promise(r=>setTimeout(r,8000).unref())]);
    return this.view(s);
  }
  launch(s,file,env,args){
    const {engine,ready}=s;
    const done=status=>serial(s.key,()=>this.finish(s,status));
    let child;
    try{child=s.child=spawn(file,args,{cwd:s.stage.home,env,detached:true,stdio:"pipe"})}
    catch{s.issue="spawn_failed";done("failed");return}
    let text="";
    let storagePrompt="";
    const collect=chunk=>{
      if(s.status!=="pending")return;
      s.issue||=loginIssue(chunk);
      // The headless build may request confirmation after the device grant.
      // Answer only the file-storage prompt, in the private staging HOME.
      if(engine==="copilot"&&s.info&&!child.stdin.writableEnded){
        storagePrompt=stripVTControlCharacters((storagePrompt+chunk).slice(-1024));
        if(/(?:store|save)[^\r\n]{0,100}(?:token|credentials)[^\r\n]{0,100}plain\s*text[^\r\n]*\?/i.test(storagePrompt)){
          child.stdin.end("y\n");storagePrompt="";
        }
      }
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
    let last="";
    child.stdout.setEncoding("utf8").on("data",chunk=>{
      if(engine==="zcode"){
        const lines=(last+chunk).split(/\r?\n/);
        last=lines.pop().slice(-256);
        for(const line of lines){
          const match=stripVTControlCharacters(line).match(/^Model: (\S+)$/);
          if(match&&validModel(match[1]))s.loginModel=match[1];
        }
      }
      collect(chunk);
    });
    child.stderr.setEncoding("utf8").on("data",collect);
    child.stdin.on("error",()=>{});
    child.once("error",()=>{s.issue="spawn_failed";done("failed")});
    child.once("close",code=>{
      if(Date.now()>=s.expires)return done("expired");
      // Older releases without --acp can authenticate on models list
      // directly. Never retry after a URL was issued or a code submitted.
      if(engine==="gemini"&&args[0]==="--acp"&&code>0&&!s.info&&!s.issue&&!parseLogin(engine,text)){
        clearTimeout(s.flush);
        return serial(s.key,()=>{if(s.status==="pending")this.launch(s,file,env,args.slice(1))});
      }
      done(code===0?"completed":"failed");
    });
  }
  async view(s){
    const result={session_id:s.id,engine:s.engine,status:s.status,expires_at:new Date(s.expires).toISOString()};
    if(s.status==="pending")Object.assign(result,s.info?.public);
    if(s.status==="completed")Object.assign(result,await probeUser(s.user,this.env));
    return result;
  }
  async handle(method,path,body){
    const user=body?.user_id;
    if(typeof user!=="string"||!uid.test(user))reject();
    if(path==="/probe"&&method==="POST"){
      const validate=body.validate==="true";
      const targets=body.engine===undefined?[]:[body.engine];
      if(body.exec_engine!==undefined){
        if(!validate||!targets.length)reject();
        targets.push(body.exec_engine);
      }
      return probeUser(user,this.env,targets,!validate);
    }
    if(path==="/login/start"&&method==="POST")return this.start(user,body.engine);
    const account=path.match(/^\/accounts\/([a-f0-9]{32})\/([a-z]+)$/);
    if(account&&method==="DELETE"&&account[1]===user){
      const engine=account[2],key=user+":"+engine;
      check(user,engine);
      await serial(key,async()=>{
        await this.stop(key);
        const {home}=await userLocation(user,engine,this.env);
        catalogs.delete(home);
        await rm(home,{recursive:true,force:true});
        await rm(home+".login",{recursive:true,force:true});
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
        if(s.status!=="pending"||s.submitted||s.info?.public.flow!=="callback_url")reject(409);
        if(typeof body.callback!=="string"||!body.callback||body.callback.length>8192)reject();
        await forward(s,body.callback);
        s.submitted=true;
      }
    });
    return this.view(s);
  }
}
