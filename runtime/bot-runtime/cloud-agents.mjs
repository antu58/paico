import { spawn } from "node:child_process";
import { stripVTControlCharacters } from "node:util";
import { tmpdir } from "node:os";
import { access, lstat, mkdtemp, open, readdir, realpath, mkdir, writeFile, rename, rm } from "node:fs/promises";
import { constants } from "node:fs";
import { delimiter, isAbsolute, join } from "node:path";
import { createHash, randomUUID } from "node:crypto";

export const engines = ["codex","claude","agy","zcode","gemini","copilot","cursor","kimi"];
export const engineKeys = {
  copilot:["COPILOT_GITHUB_TOKEN","GH_TOKEN","GITHUB_TOKEN"],
  cursor:["CURSOR_API_KEY"],
  kimi:["KIMI_API_KEY"],
  codex:["OPENAI_API_KEY"],claude:["ANTHROPIC_API_KEY","ANTHROPIC_AUTH_TOKEN"],
  gemini:["GEMINI_API_KEY","GOOGLE_API_KEY"],agy:["GEMINI_API_KEY","GOOGLE_API_KEY"],zcode:["ZCODE_API_KEY"]
};
const proxyKeys = ["HTTP_PROXY","HTTPS_PROXY","ALL_PROXY","NO_PROXY","http_proxy","https_proxy","all_proxy","no_proxy"];
const agyTokens = [
  ".gemini/antigravity-cli/antigravity-oauth-token",
  ".gemini/antigravity-cli/jetski-standalone-oauth-token",
  ".config/antigravity/antigravity-oauth-token"
];
export const agyUnified = agyTokens[0]+"-unified";
export const agySession = agyUnified+"-session";
const agyCredentials = [...agyTokens,".gemini/oauth_creds.json",".gemini/credentials.json"];
const agySettings = [".gemini/settings.json",".gemini/antigravity-cli/settings.json"];
export const configFiles = {
  copilot:[".copilot/config.json",".copilot/settings.json",".copilot/hosts.json",".copilot/apps.json",".copilot/oauth.json",".copilot/auth.json",".copilot/credentials.json",".copilot/models.json"],
  cursor:[".config/cursor/auth.json",".config/cursor/cli-config.json",".config/cursor/credentials.json",".config/cursor/models.json",".cursor/auth.json",".cursor/cli-config.json",".cursor/credentials.json",".cursor/models.json"],
  kimi:[".kimi/credentials/kimi-code.json",".kimi/device_id",".kimi/credentials.json",".kimi/oauth.json",".kimi/config.toml",".kimi/config.json",".kimi-code/credentials/kimi-code.json",".kimi-code/device_id",".kimi-code/credentials.json",".kimi-code/oauth.json",".kimi-code/config.toml",".kimi-code/config.json"],
  codex:[".codex/auth.json",".codex/config.toml",".codex/models_cache.json"],
  claude:[".claude/.credentials.json",".claude/settings.json",".claude.json"],
  agy:[...agyCredentials,...agySettings],
  gemini:[".gemini/oauth_creds.json",".gemini/google_accounts.json",".gemini/settings.json",".gemini/models.json"],
  zcode:[".zcode/auth.json",".zcode/config.json",".zcode/settings.json",".config/zcode/config.json",".zcode/v2/credentials.json",".zcode/v2/credential-secret",".zcode/v2/credential-source",".zcode/v2/selection.json",".paico-models.json"]
};
export const thinkingLevels = {copilot:[],cursor:[],kimi:[],gemini:["low","medium","high"],codex:["low","medium","high","xhigh"],claude:["off","low","medium","high","max"],agy:["low","medium","high","xhigh","max"],zcode:["off","low","medium","high","max"]};
export const validModel = id=>typeof id==="string"&&/^[A-Za-z0-9_][A-Za-z0-9_.:/+@-]{0,199}$/.test(id)&&!id.includes("..")&&!id.includes("://")&&!/^.:\//.test(id);
const object = value=>value&&typeof value==="object"&&!Array.isArray(value)?value:{};
const json = value=>{try{return JSON.parse(value)}catch{return null}};
const field = (obj,key)=>typeof obj?.[key]==="string"?obj[key].trim():"";
const digest = value=>createHash("sha256").update(value).digest("hex");
const directory = async path=>{try{return (await lstat(path)).isDirectory()&&!((await lstat(path)).isSymbolicLink())}catch{return false}};

export async function agentLocation(env=process.env) {
  const dir=env.CLOUD_AGENTS_DIR||"";
  const candidate=dir&&join(dir,"home");
  const home=candidate&&await directory(candidate)?candidate:env.CLOUD_AGENTS_HOME||env.HOME||"/tmp";
  const paths=[...(dir?[join(dir,"bin"),join(dir,"home",".local","bin"),join(dir,"home",".npm-global","bin")]:[]),...(env.PATH||"").split(delimiter)].filter(isAbsolute);
  return {dir,home:await realpath(home).catch(()=>home),paths:[...new Set(paths)]};
}
const cursorIdentities=new Map();
export async function resolveAgent(engine,location,localOnly=false) {
  if(!engines.includes(engine))return null;
  const names=engine==="cursor"?["cursor-agent","agent"]:[engine];
  for(const name of names)for(const base of location.paths){
    const file=join(base,name);
    try{
      const resolved=await realpath(file);
      if(!(await lstat(resolved)).isFile())continue;
      await access(resolved,constants.X_OK);
      if(name==="agent"){
        const st=await lstat(resolved),identity=[st.dev,st.ino,st.ctimeMs,st.size].join(":");
        if(cursorIdentities.get(resolved)===identity)return {file,resolved};
        if(localOnly)continue;
        // Never give an ambiguous binary tenant credentials, cwd or HOME.
        const home=await mkdtemp(join(tmpdir(),"paico-identity-"));
        try{
          const isolated={...location,home,personal:false};
          const help=await probeCommand(engine,file,isolated,["--help"],redactor(),{});
          if(!/\bcursor(?:-agent| (?:cli|agent)|\.com)\b/i.test(help.output))continue;
        }finally{await rm(home,{recursive:true,force:true})}
        cursorIdentities.set(resolved,identity);
      }
      return {file,resolved};
    }catch{}
  }
  return null;
}
export function proxyEnv(env=process.env) {
  const result={};
  for(const key of proxyKeys){
    const value=env[key];
    if(typeof value==="string"&&value.trim()!==""&&!/[\0\r\n]/.test(value))result[key]=value;
  }
  return result;
}
export function agentEnv(engine,home,path,env=process.env) {
  const result={HOME:home,PATH:path,LANG:"C.UTF-8",LC_ALL:"C.UTF-8",TERM:"dumb",NO_COLOR:"1"};
  if(engine==="cursor")Object.assign(result,{NO_OPEN_BROWSER:"1",XDG_CONFIG_HOME:join(home,".config")});
  if(engine==="copilot")result.COPILOT_HOME=join(home,".copilot");
  for(const key of engineKeys[engine])if(env[key])result[key]=env[key];
  return Object.assign(result,proxyEnv(env));
}
// Metadata and credentials are bounded, regular files, never followed through
// symlinks (including parent components).
export async function readAgentFile(home,relative,max=2<<20) {
  return await checkedFile(home,relative,max)??"";
}
// Distinguish a missing path (undefined) and an unsafe/read-failed path
// (null) from a verified zero-length regular file ("").
async function checkedFile(home,relative,max,personal=false) {
  let file=home;
  try{
    if(personal){
      const root=await lstat(home);
      if(!root.isDirectory()||root.uid!==process.getuid()||await realpath(home)!==home)return null;
    }
    const parts=relative.split("/");
    let target;
    for(let i=0;i<parts.length;i++){
      file=join(file,parts[i]);
      const info=await lstat(file);
      if(personal&&info.uid!==process.getuid())return null;
      if(i<parts.length-1?!info.isDirectory():!info.isFile()||info.nlink!==1||info.size>max)return null;
      target=info;
    }
    const handle=await open(file,constants.O_RDONLY|constants.O_NOFOLLOW|constants.O_NONBLOCK);
    try{
      const matches=info=>info.isFile()&&info.nlink===1&&info.dev===target.dev&&info.ino===target.ino&&
        info.size===target.size&&info.ctimeMs===target.ctimeMs;
      if(!matches(await handle.stat())||personal&&await realpath(file)!==file)return null;
      const buf=Buffer.alloc(target.size);
      const {bytesRead}=await handle.read(buf,0,buf.length,0);
      if(bytesRead!==buf.length||!matches(await handle.stat())||!matches(await lstat(file)))return null;
      return buf.toString("utf8");
    }finally{await handle.close()}
  }catch(error){return error.code==="ENOENT"?undefined:null}
}
const authKeys = /^(.*token|client.?secret|api.?key|key|access|password|secret|auth|authorization|.*_api_key|.*_auth_token)$/i;
function authValues(value,values,depth=0) {
  if(depth>20||!value||typeof value!=="object")return;
  for(const [key,v] of Object.entries(value)){
    if(/^(?:copilot_?|oauth_?|github_?)?tokens$/i.test(key)&&v&&typeof v==="object"){
      for(const token of Object.values(v))if(typeof token==="string"&&token.trim())values.add(token.trim());
    }
    // Kimi stores a reference such as oauth/kimi-code in config.json;
    // it is not a credential when the separate token file was removed.
    if(key==="key"&&value.storage&&typeof v==="string"&&v.startsWith("oauth/"))continue;
    if(authKeys.test(key)&&typeof v==="string"&&v.trim())values.add(v.trim());
    else if(typeof v==="object")authValues(v,values,depth+1);
  }
}
function hasAuth(value) {const values=new Set();authValues(value,values);return values.size>0}
const decodeCredential = value=>{try{return decodeURIComponent(value)}catch{return value}};
function proxySecrets(value,secrets){
  if(typeof value!=="string"||!value)return;
  let url;try{url=new URL(value)}catch{return}
  if(!url.username&&!url.password)return;
  const user=decodeCredential(url.username),password=decodeCredential(url.password);
  // Cover full URLs as well as raw/decoded credentials printed separately
  // by CLI libraries. Keep proxy hosts without credentials visible.
  for(const item of [value,url.password,password,url.username+":"+url.password,user+":"+password,...(!url.password?[url.username,user]:[])])
    if(item)secrets.add(item);
}
export function hasAgyCredentials(files,env){
  return hasEnv("agy",env)||(files.has(agyUnified)&&files.get(agySession)==="")||
    agyCredentials.some(name=>agyTokens.includes(name)?!!agyToken(files.get(name)||""):hasAuth(json(files.get(name))));
}
async function readUnified(location,files,secrets){
  const [body,marker]=await Promise.all([
    checkedFile(location.home,agyUnified,2<<20,true),
    checkedFile(location.home,agySession,0,true)
  ]);
  // Also redact rotated credentials in ext-home, even if the CLI already
  // removed the marker. Only a personal profile may supply a pair for use.
  if(body){
    secrets.add(body.trim());
    const decoded=json(body);
    authValues(decoded,secrets);
    const token=agyToken(body);
    if(typeof token==="string"&&token)secrets.add(token);
  }
  if(!location.personal||body===undefined&&marker===undefined)return "absent";
  if(!body||!agyToken(body)||marker!=="")return "invalid";
  files.set(agyUnified,body);
  files.set(agySession,marker);
  return "paired";
}
export async function agentConfiguration(engine,location,env=process.env) {
  const files=new Map(),secrets=new Set();
  for(const name of configFiles[engine]){
    const body=await readAgentFile(location.home,name);
    if(!body)continue;
    files.set(name,body);
    const decoded=json(body);
    if(decoded!==null)authValues(decoded,secrets);
    else if(name.endsWith(".toml")){
      for(const line of body.split("\n")){
        const m=line.match(/^\s*([A-Za-z0-9_-]+)\s*=\s*(?:"([^"]+)"|'([^']+)')/);
        if(m&&authKeys.test(m[1])&&!(m[1]==="key"&&(m[2]||m[3]).startsWith("oauth/")))secrets.add(m[2]||m[3]);
      }
    }
    if(name.endsWith("/credential-secret")||name.endsWith("/device_id"))secrets.add(body.trim());
    if(name.endsWith("oauth-token")){
      const token=agyToken(body);
      if(typeof token==="string"&&token)secrets.add(token);
    }
  }
  for(const name of engineKeys[engine])if(env[name])secrets.add(env[name]);
  for(const name of proxyKeys)proxySecrets(env[name],secrets);
  // Service secrets are never passed through, but also redact them if echoed
  // by a prompt or a malicious CLI.
  for(const [name,value] of Object.entries(env))
    if(/(?:SECRET|PASSWORD|TOKEN|_KEY|DATABASE_URL|SKIFF_CALLBACK_URL|^FILE_)/i.test(name)&&value)secrets.add(value);
  const unified=engine==="agy"?await readUnified(location,files,secrets):undefined;
  return {files,secrets,unified};
}
export function redactor(secrets=[],paths=[]) {
  const literals=[...new Set(secrets)].filter(v=>typeof v==="string"&&v.length>0).sort((a,b)=>b.length-a.length);
  const locations=[...new Set(paths)].filter(v=>typeof v==="string"&&v.length>1).sort((a,b)=>b.length-a.length);
  return (value,{preserveProjectPaths=false,preserveEngineeringText=false}={})=>{
    let text=String(value??"").replaceAll("\0","");
    for(const item of literals)text=text.replaceAll(item,"[redacted]");
    for(const path of locations){
      const pattern=path.replace(/[.*+?^${}()|[\]\\]/g,"\\$&");
      text=text.replace(new RegExp(pattern+"(?:[/\\\\][^\\s\"'`<>),;]*)?","g"),"[redacted-path]");
    }
    // Personal memory tools use exact runtime protection. Ordinary
    // engineering descriptions and user paths are not credential guesses.
    if(preserveEngineeringText)return text;
    // Also cover credentialed URLs not present in the configuration.
    text=text.replace(/(\b[a-z][a-z0-9+.-]*:\/\/)[^/\s"<>?#]+@/gi,"$1[redacted]@");
    text=text.replace(/-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?(?:-----END [^-]*PRIVATE KEY-----|$)/g,"[redacted]")
      .replace(/(?:authorization\s*[:=]\s*(?:bearer|basic|oauth)\s+|(?:bearer|oauth)\s+|(?:api[ _-]?key|access[ _-]?token|refresh[ _-]?token|oauth[ _-]?token|token|password|passwd|secret|BOT_RUNTIME_SECRET|密码|密钥|令牌)["']?\s*[:=：]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s"',;，；。]+)/gi,"[redacted]")
      .replace(/(?:eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[A-Za-z0-9_.-]{12,})/g,"[redacted]");
    // Only a trusted owner project context_note may opt out of generic
    // filesystem masking. Known private runtime paths and secrets above
    // remain redacted even for that field.
    if(preserveProjectPaths)return text;
    return text
      // Remove absolute filesystem paths, not provider/model IDs or URLs.
      .replace(/file:\/\/\/[^\s"'`<>),;]+/gi,"[redacted-path]")
      .replace(/(^|[\s"'=`:(\[])(?:\/(?!\/)[^\s"'`<>),;\]]+|[A-Za-z]:[\\/][^\s"'<>),;\]]+)/g,"$1[redacted-path]");
  };
}
function agyToken(raw) {
  raw=raw.trim();
  if(!raw)return false;
  const decoded=json(raw);
  if(decoded!==null)return typeof decoded==="string"?decoded.trim():hasAuth(decoded);
  return !/^[{["]/.test(raw)&&!/[\s\p{Cc}]/u.test(raw)?raw:false;
}
// Only CLI prompts, never user messages or JSON assistant text.
export function agyAuthWatcher(){
  let tail="";
  return chunk=>{
    const text=tail+chunk;
    // Bound overlap for split writes, without inventing a new line start.
    tail=text.length>512?"…"+text.slice(-512):text;
    return /(?:^|[\r\n])[ \t]*(?:authentication required|waiting for authentication|not (?:logged in|signed in|authenticated)|please (?:log in|sign in|run [a-z-]+ (?:auth )?login)|login required|sign in required)\b/i.test(stripVTControlCharacters(text));
  };
}
const loginError = text=>/not logged in|not signed in|not authenticated|please log in|login required|unauthorized|sign in required/i.test(text);
async function probeCommand(engine,executable,location,args,clean,env,input="") {
  return new Promise(resolve=>{
    let child;
    try{
      child=spawn(executable,args,{cwd:location.home,env:agentEnv(engine,location.home,location.paths.join(delimiter),env),detached:true,stdio:[input?"pipe":"ignore","pipe","pipe"]});
      if(input){
        child.stdin.on("error",()=>{});
        child.stdin.write(input);
      }
    }catch{
      resolve({ok:false,output:"",login:false});return;
    }
    let failed=false,timedOut=false,stdout="",stderr="";
    const kill=()=>{if(child.pid)try{process.kill(-child.pid,"SIGKILL")}catch{}};
    // Leave headroom for the caller's 25s request deadline on cold starts.
    const timeout=["--version","--help"].includes(args[0])?(location.personal?8000:2000):
      ["login","usage"].includes(args[0])?8000:20000;
    const timer=setTimeout(()=>{timedOut=failed=true;kill()},timeout);
    const collect=(chunk,prior)=>{
      if(prior.length+chunk.length>2<<20){failed=true;kill();return prior}
      return prior+chunk;
    };
    let authPrompt=false;
    const outPrompt=agyAuthWatcher(),errPrompt=agyAuthWatcher();
    child.stdout.setEncoding("utf8").on("data",chunk=>{
      if(engine==="agy"&&outPrompt(chunk)){authPrompt=true;kill();return}
      stdout=collect(chunk,stdout);
      if(input&&stdout.split("\n").some(line=>{
        const row=json(line);
        return engine==="codex"?row?.id===2:row?.type==="control_response"&&row.response?.request_id==="catalog";
      }))kill();
    });
    child.stderr.setEncoding("utf8").on("data",chunk=>{
      if(engine==="agy"&&errPrompt(chunk)){authPrompt=true;kill();return}
      stderr=collect(chunk,stderr);
    });
    child.on("error",()=>{failed=true});
    child.once("close",code=>{
      clearTimeout(timer);kill();
      const login=authPrompt||["models","--list-models","login"].includes(args[0])&&loginError(stdout+"\n"+stderr);
      const unexpectedPrompt=args[0]==="login"&&/https?:\/\/|authorization code/i.test(stdout+"\n"+stderr);
      const ok=!failed&&(code===0||!!input)&&!login&&!unexpectedPrompt;
      // A status check may print the account email. Only consume the exit status.
      resolve({ok,output:login?"not logged in":ok&&args[0]!=="login"?clean(stdout):"",login,timedOut});
    });
  });
}
function toml(raw) {
  const result={};
  for(const line of (raw||"").split("\n")){
    if(line.trim().startsWith("["))break;
    const m=line.match(/^\s*(model|model_reasoning_effort)\s*=\s*(?:"([^"]+)"|'([^']+)')\s*(?:#.*)?$/);
    if(m)result[m[1]]=m[2]||m[3];
  }
  return result;
}
const agyOrchestrator=id=>/^gemini-pro-orchestrator(?:-|$)/i.test(id);
function agyVariant(id) {
  const match=!agyOrchestrator(id)&&id.match(/-(low|medium|high|xhigh|max)$/i);
  const family=match?id.slice(0,-match[0].length):id;
  return match&&validModel(family)?[family,match[1].toLowerCase()]:[id,""];
}
function agyFamilies(models) {
  const families=new Map();
  for(const [id,name] of models){
    const [family,level]=agyVariant(id);
    const cleanName=level?(name===id?family:name.replace(/\s*\(default\)\s*$/i,"").replace(/\s*\((low|medium|high|xhigh|max)\)\s*$/i,"").trim()||family):name;
    if(!families.has(family))families.set(family,{name:cleanName,raw:new Map(),plain:false});
    const item=families.get(family);
    if(level){
      if(!item.raw.has(level))item.raw.set(level,id);
      if(item.name===family)item.name=cleanName;
    }else{item.plain=true;item.name=cleanName}
  }
  return families;
}
function agyCapabilities(d,model,preferred) {
  const [defaultFamily,defaultLevel]=agyVariant(model);
  const families=agyFamilies(d.models);
  const ids=[...families.keys()];
  if(ids.length>40){
    ids.length=40;
    if(defaultFamily&&!ids.includes(defaultFamily))ids[39]=defaultFamily;
  }
  const models=ids.sort().map(id=>{
    const {name,raw,plain}=families.get(id),is_default=id===defaultFamily;
    const supported=agyOrchestrator(id)?[]:thinkingLevels.agy.filter(level=>plain||raw.has(level));
    const candidates=[is_default?defaultLevel:"",preferred,"medium","high",...supported];
    return {id,name,is_default,supported_thinking_levels:supported,default_thinking:candidates.find(level=>supported.includes(level))||""};
  });
  return {default_model:defaultFamily,default_thinking:models.find(m=>m.is_default)?.default_thinking??preferred,models};
}
export function agyModelArguments(model,thinking,families) {
  if(agyOrchestrator(model))return [model,""];
  const [family,suffix]=agyVariant(model);
  const item=families?.get(family);
  const effort=thinkingLevels.agy.includes(thinking)?thinking:!thinking&&!suffix&&!item?.plain?item?.defaultThinking||"":"";
  if(suffix){
    const target=effort&&effort!==suffix&&item?.raw.get(effort);
    return target?[target,effort]:[model,suffix];
  }
  return [item?.raw.get(effort)||model,effort];
}
export function cachedAgyFamilies(executable,location,files,env) {
  return agyCache?.key===agyCacheKey(executable,location,files,env)?agyCache.families:undefined;
}
function discovery(clean,limit=40) {
  const models=new Map(),efforts=new Map();
  let defaultModel="",defaultThinking="";
  const add=(id,name)=>{
    if(!validModel(id)||clean(id)!==id||models.size>=limit&&!models.has(id))return;
    const display=typeof name==="string"&&name.length<=128&&!/[\/\\\p{Cc}]/u.test(name)&&!/\[redacted(?:-path)?\]/.test(name)&&clean(name)===name?name:id;
    models.set(id,display||id);
  };
  return {models,add,efforts,get defaultModel(){return defaultModel},set defaultModel(v){defaultModel=v},get defaultThinking(){return defaultThinking},set defaultThinking(v){defaultThinking=v},
    rows(rows){
      if(!Array.isArray(rows))return;
      for(const row of rows){
        if(typeof row==="string")add(row);
        else if(row&&typeof row==="object"){
          if(row.hidden===true||row.visibility==="hide"||row.available===false||row.enabled===false)continue;
          const id=field(row,"id")||field(row,"slug")||field(row,"model")||field(row,"modelId");
          const effort=row.supported_thinking_levels??row.supported_reasoning_levels??row.supportedReasoningEfforts;
          if(Array.isArray(effort))efforts.set(id,effort.map(v=>typeof v==="string"?v:v?.effort??v?.reasoningEffort));
          add(id,field(row,"name"));
          if(!defaultModel&&(row.is_default===true||row.default===true))defaultModel=id;
        }
      }
    }};
}
let agyCache=null, snapshotCache=null, inFlight=null;
const agyCacheKey=(executable,location,files,env)=>digest(JSON.stringify([executable,location.home,...agyCredentials.map(name=>digest(files.get(name)||"")),...[...engineKeys.agy,...proxyKeys].map(name=>digest(env[name]||""))]));
async function agyModels(executable,location,files,rescan,clean,env) {
  const key=agyCacheKey(executable,location,files,env);
  if(!rescan&&agyCache?.key===key&&Date.now()-agyCache.at<300000)return agyCache.value;
  const value=await probeCommand("agy",executable,location,["models"],clean,env);
  agyCache={key,at:Date.now(),value};
  return value;
}
const hasEnv = (engine,env)=>engineKeys[engine].some(key=>!!env[key]?.trim());
export async function probe(engine,location,rescan,configuration,allSecrets,env,cachedModels,localExecutable) {
  const p={engine,interactive_approval:engine==="codex",found:false,runnable:false,available:false,status:"not_installed",version:"",default_model:"",default_thinking:"",models:[]};
  // A resolved local executable selects the file-only path. Never spawn on
  // workspace, ordinary settings reads or turn staging, even on cache miss.
  const executable=localExecutable??await resolveAgent(engine,location);
  if(!executable)return {p};
  p.found=true;p.status="unavailable";
  const {files}=configuration;
  const clean=redactor(allSecrets,[location.dir,location.home,executable.file,executable.resolved]);
  // Reserve the public 40-model limit for families, not effort variants.
  const modelLimit=engine==="agy"?240:40;
  const d=discovery(clean,modelLimit), cfg=name=>object(json(files.get(name)));
  let rawAgyFamilies,issue,fromStatus=false;
  const run=async(args,input)=>{
    if(localExecutable)throw new Error("Unexpected command in local catalog");
    const result=await probeCommand(engine,executable.file,location,args,clean,env,input);
    if(result.timedOut)issue="probe_timeout";
    return result;
  };
  if(localExecutable)p.version=cachedModels?.version||"";
  const version=localExecutable?{ok:true}:run(["--version"]).then(v=>{
    const number=v.output.match(/\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][A-Za-z0-9.-]+)?\b/)?.[0]||"";
    if(number.length<=64&&clean(number)===number)p.version=number;
    return v;
  });
  let ready=hasEnv(engine,env);
  // Model metadata is not evidence of authorization. Only consult it after
  // the engine's independent login check and a successful version check.
  async function reuseModels(){
    if(!location.personal||!ready||!cachedModels||!(await version).ok||cachedModels.version!==p.version)return;
    const {models,default_model,default_thinking,rawAgyFamilies}=cachedModels;
    Object.assign(p,{available:true,runnable:true,status:"available",models,default_model,default_thinking});
    return {p,executable,clean,rawAgyFamilies,fromStatus,reusedModels:true};
  }
  if(engine==="codex"){
    ready||=location.personal?hasAuth(cfg(".codex/auth.json")):Object.keys(cfg(".codex/auth.json")).length>0;
    const c=toml(files.get(".codex/config.toml"));
    d.defaultModel=c.model||"";d.defaultThinking=c.model_reasoning_effort||"";
    d.rows(cfg(".codex/models_cache.json").models);
    // A fresh device login need not have warmed the CLI's model cache yet.
    if(!localExecutable&&location.personal&&ready&&!d.models.size){
      const hit=await reuseModels();
      if(hit)return hit;
      const requests=[
        {method:"initialize",id:1,params:{clientInfo:{name:"paico",version:"1"}}},
        {method:"initialized"},{method:"model/list",id:2,params:{limit:40}}
      ].map(v=>JSON.stringify(v)+"\n").join("");
      const result=await run(["app-server"],requests);
      d.rows(result.output.split("\n").map(json).find(r=>r?.id===2)?.result?.data);
    }
  }else if(engine==="claude"){
    const login=cfg(".claude.json");
    ready||=hasAuth(cfg(".claude/.credentials.json"))||hasAuth(login)||!!field(login.oauthAccount,"accountUuid");
    const c=cfg(".claude/settings.json");
    d.defaultModel=field(c,"model")||"sonnet";d.defaultThinking=field(c,"effortLevel");
    d.rows(c.models);
    if(location.personal){
      // Query the authenticated SDK control channel without a user prompt.
      // "default" is an alias for the account default, not a model ID.
      if(!localExecutable&&ready&&!d.models.size){
        const hit=await reuseModels();
        if(hit)return hit;
        const init=JSON.stringify({type:"control_request",request_id:"catalog",request:{subtype:"initialize"}})+"\n";
        const result=await run(["--print","--verbose","--input-format","stream-json","--output-format","stream-json"],init);
        const response=result.output.split("\n").map(json).find(r=>r?.type==="control_response"&&r.response?.request_id==="catalog")?.response?.response;
        if(Array.isArray(response?.models))d.rows(response.models.filter(m=>m?.value&&m.value!=="default").map(m=>({
          id:m.value,name:m.displayName,supported_thinking_levels:m.supportedEffortLevels??[]
        })));
      }
    }else if(!d.models.size)d.rows(["sonnet","opus","haiku"]);
  }else if(engine==="gemini"){
    ready||=hasAuth(cfg(".gemini/oauth_creds.json"))||(!location.personal&&!!field(cfg(".gemini/google_accounts.json"),"active"));
    const c=cfg(".gemini/settings.json");
    d.defaultModel=field(c.model,"name")||field(c,"model");
    d.defaultThinking=field(c.model,"thinkingLevel").toLowerCase();
    d.rows(c.models);
    const list=cfg(".gemini/models.json");
    d.rows(list.models??list);
    if(!localExecutable&&ready&&!d.models.size){
      const hit=await reuseModels();
      if(hit)return hit;
      const result=await run(["models","list","--output-format","json"]);
      const data=json(result.output);
      d.rows(data?.models??data);
    }
  }else if(engine==="agy"){
    ready=hasAgyCredentials(files,env);
    // File presence alone does not establish a live unified login. Never
    // let a status-only fallback validate a broken pair or follow its links.
    if(location.personal&&configuration.unified==="invalid"){
      ready=false;issue="login_required";
    }else if(!localExecutable&&location.personal&&(!ready||configuration.unified==="paired")){
      fromStatus=true;
      ready=(await run(["login","--status"])).ok;
      if(!ready&&!issue&&configuration.unified==="paired")issue="login_required";
    }
    // Unified and status-only profiles recheck on every access. For legacy
    // files a stale short-lived login must also be checked
    // before reusing models; older CLIs may only support the live models call.
    if(!localExecutable&&location.personal&&ready&&cachedModels&&(fromStatus||(await run(["login","--status"])).ok)){
      const hit=await reuseModels();
      if(hit)return hit;
    }
    // The raw effort mapping is also staged for Workers; it is not proof
    // of login and is never passed through as executable configuration.
    const result=localExecutable?{output:ready&&!cachedModels?await readAgentFile(location.home,".paico-models.json"):""}:
      location.personal?(ready?await run(["models"]):{output:""}):await agyModels(executable.file,location,files,rescan,clean,env);
    if(result.login){ready=false;issue="login_required"}
    const data=json(result.output);
    if(data!==null){
      d.rows(Array.isArray(data)?data:data.models);
      d.defaultModel=field(data,"default_model")||d.defaultModel;d.defaultThinking=field(data,"default_thinking");
    }else for(const line of result.output.split("\n")){
      const [id,name=""]=line.trim().split("\t").map(v=>v.trim());
      if(/^(gemini|claude|gpt)-/.test(id)){
        d.add(id,name);
        if(/\(default\)$/i.test(name)&&!d.defaultModel)d.defaultModel=id;
      }
    }
    rawAgyFamilies=agyFamilies(d.models);
    for(const name of agySettings){
      const c=cfg(name);
      d.defaultModel=field(c,"model")||field(c.model,"name")||field(c,"defaultModel")||d.defaultModel;
      d.defaultThinking=["effort","thinking","thinkingLevel","defaultThinkingLevel","reasoningEffort"].map(k=>field(c,k)).find(Boolean)||field(c.model,"effort")||d.defaultThinking;
    }
    if(!location.personal)ready||=d.models.size>0;
  }else if(["copilot","cursor","kimi"].includes(engine)){
    for(const [name,body] of files){
      const decoded=json(body),c=object(decoded);
      if(name.endsWith(".toml")){
        const selected=body.match(/^\s*default_model\s*=\s*["']([^"']+)["']/m);
        d.defaultModel=selected?.[1]||d.defaultModel;
        for(const m of body.matchAll(/^\s*\[models\.(?:"([^"]+)"|'([^']+)'|([\w-]+))\]/gm))d.add(m[1]||m[2]||m[3]);
        ready||=/^\s*api_key\s*=\s*["'][^"']+["']/m.test(body);
        continue;
      }
      ready||=hasAuth(c);
      d.defaultModel ||= field(c,"default_model")||field(c,"model")||field(c.model,"modelId")||field(c.model,"id");
      d.rows(Array.isArray(decoded)?decoded:c.models);
      if(engine==="kimi")for(const id of Object.keys(object(c.models)))d.add(id);
    }
    if(!localExecutable&&ready&&engine==="copilot"&&!d.models.size){
      const hit=await reuseModels();
      if(hit)return hit;
      // Some releases publish their accepted IDs as Commander choices.
      const help=await run(["--help"]);
      const choices=help.output.match(/--model\s+<[^>]+>[^()]{0,256}\(choices:\s*([^)]+)\)/i);
      if(choices)for(const item of choices[1].matchAll(/"([\w.+-]+)"/g))d.add(item[1]);
    }
    // Cursor uses this command for login validation as well as discovery.
    if(!localExecutable&&ready&&engine==="cursor"){
      const list=await run(["--list-models"]);
      if(list.login)ready=false;
      const data=json(list.output);
      d.rows(data?.models??data);
      for(const line of list.output.split("\n")){
        const m=line.match(/^\s*(?:[•*]\s*)?([\w.+-]+)\s+(?:-|–|—)\s+(.+)$/);
        if(m)d.add(m[1]);
      }
    }
    // No invented "models" subcommand: bare words can be billable prompts.
    // Map a missing catalog to the CLI's own default, not a fixed model.
    if(!localExecutable&&ready&&!d.models.size){
      d.add(d.defaultModel);
      if(!d.models.size)d.add(engine==="kimi"?"default":"auto");
    }
  }else{
    const c=configFiles.zcode.slice(1,4).map(cfg).find(v=>Object.keys(v).length)||{};
    ready||=hasAuth(cfg(".zcode/auth.json"))||hasAuth(c)||Object.keys(cfg(".zcode/v2/credentials.json")).length>0;
    d.defaultModel=field(c,"model");d.defaultThinking=field(c,"thinking");d.rows(c.models);
    // Standalone v2 selects the provider default at login; it has no
    // models subcommand. Never send a bogus command as a paid prompt.
    if(location.personal&&ready&&!d.models.size)d.rows(cfg(".paico-models.json").models);
  }
  if(localExecutable&&ready&&cachedModels)return reuseModels();
  const v=await version;
  if(ready&&v.ok){p.available=p.runnable=true;p.status="available"}
  let model=validModel(d.defaultModel)&&clean(d.defaultModel)===d.defaultModel?d.defaultModel:"";
  if(location.personal&&!d.models.has(model)&&!rawAgyFamilies?.has(agyVariant(model)[0]))model="";
  if(model&&!d.models.has(model)){
    const family=engine==="agy"?agyVariant(model)[0]:model;
    // Do not invent a raw variant when settings reference a known family.
    // Preserve the suffix for default-level selection if it is supported.
    if(!(engine==="agy"&&rawAgyFamilies.has(family))){
      if(d.models.size===modelLimit)d.models.delete([...d.models.keys()].at(-1));
      d.add(model);
    }
  }
  model ||= [...d.models.keys()][0]||"";
  const levels=thinkingLevels[engine],preferred=levels.includes(d.defaultThinking)?d.defaultThinking:levels.length?"medium":"";
  if(engine==="agy"){
    Object.assign(p,agyCapabilities(d,model,preferred));
    for(const cap of p.models){
      const family=rawAgyFamilies.get(cap.id);
      if(family)family.defaultThinking=cap.default_thinking;
    }
    if(!location.personal)agyCache.families=rawAgyFamilies;
  }else {
    p.default_model=model;p.default_thinking=preferred;
    p.models=[...d.models.keys()].sort().map(id=>{
      const supported=d.efforts.has(id)?levels.filter(level=>d.efforts.get(id).includes(level)):engine==="gemini"?geminiLevels(id):levels;
      return {id,name:id,is_default:id===model,supported_thinking_levels:supported,default_thinking:supported.includes(preferred)?preferred:supported[0]||""};
    });
    p.default_thinking=p.models.find(m=>m.is_default)?.default_thinking??preferred;
  }
  if(!issue&&!p.available)issue=!v.ok?"version_failed":"no_token_file";
  return {p,executable,clean,rawAgyFamilies,issue,fromStatus};
}
function geminiLevels(id){
  if(!/^gemini-[34]/i.test(id))return [];
  return /3(?:\.0)?-pro/i.test(id)?["low","high"]:thinkingLevels.gemini;
}
const percent = v=>typeof v==="number"&&Number.isFinite(v)&&v>=0&&v<=100;
const windowName = n=>n%1440===0?n/1440+"天窗口":n%60===0?n/60+"小时窗口":n+"分钟窗口";
export function parseCodexRateLimit(line,now=Date.now()) {
  if(!line.includes('"rate_limits"'))return null;
  const event=json(line),at=Date.parse(event?.timestamp);
  if(event?.type!=="event_msg"||event.payload?.type!=="token_count"||!event.payload.rate_limits||!Number.isFinite(at)||at>now+60000)return null;
  const windows=[];
  for(const w of [event.payload.rate_limits.primary,event.payload.rate_limits.secondary]){
    if(!w||!percent(w.used_percent)||!Number.isSafeInteger(w.window_minutes)||w.window_minutes<=0)continue;
    const reset=Number(w.resets_at)*1000;
    if(reset>0?reset<=now||reset>8640000000000000:at+w.window_minutes*60000<=now)continue;
    windows.push({name:windowName(w.window_minutes),used_percent:w.used_percent,...(reset>0?{resets_at:new Date(reset).toISOString()}:{})});
  }
  return {at,quota:windows.length?{scope:"shared",updated_at:new Date(at).toISOString(),windows}:null};
}
async function latestCodexQuotaEvent(home,now) {
  const files=[],stack=[join(home,".codex","sessions")];
  let entries=0;
  if(!await directory(join(home,".codex")))return null;
  while(stack.length&&entries<20000){
    const dir=stack.pop();
    if(!await directory(dir))continue;
    for(const entry of await readdir(dir,{withFileTypes:true}).catch(()=>[])){
      if(++entries>20000)break;
      const path=join(dir,entry.name);
      if(entry.isDirectory())stack.push(path);
      else if(entry.isFile()&&entry.name.endsWith(".jsonl")){
        const info=await lstat(path).catch(()=>null);
        if(info?.isFile())files.push({path,size:info.size,mtime:info.mtimeMs});
      }
    }
  }
  files.sort((a,b)=>b.mtime-a.mtime);
  let best=null,budget=16<<20;
  for(const {path,size,mtime} of files){
    if(budget<=0||best&&mtime<best.at)break;
    const handle=await open(path,constants.O_RDONLY|constants.O_NOFOLLOW|constants.O_NONBLOCK).catch(()=>null);
    if(!handle)continue;
    try{
      const info=await handle.stat();
      if(!info.isFile()||info.size!==size)continue;
      const n=Math.min(size,budget,4<<20),buf=Buffer.alloc(n);
      budget-=n;
      const {bytesRead}=await handle.read(buf,0,n,size-n);
      if(bytesRead!==n)continue;
      const lines=buf.toString("utf8").split("\n");
      if(size>n)lines.shift();
      for(let i=lines.length-1;i>=0;i--){
        const found=parseCodexRateLimit(lines[i],now);
        if(found){if(!best||found.at>best.at)best=found;break}
      }
    }finally{await handle.close()}
  }
  return best;
}
// Workers never merge their isolated transcripts or refreshed credentials
// into the shared login HOME. Publish only the validated rate-limit event
// fields, so real cloud executions contribute to the shared usage snapshot.
let codexUsageTail=Promise.resolve();
export async function recordCodexUsage(workerHome,location) {
  const event=await latestCodexQuotaEvent(workerHome,Date.now());
  if(!event||!location.dir||await realpath(join(location.dir,"home")).catch(()=>null)!==location.home)return;
  const persist=async()=>{
    let dir=location.home;
    for(const name of [".codex","sessions"]){
      dir=join(dir,name);
      await mkdir(dir,{mode:0o700}).catch(error=>{if(error.code!=="EEXIST")throw error});
      if(!await directory(dir))throw new Error("Invalid Codex quota metadata directory");
    }
    const target=join(dir,".skiff-cloud-quota.jsonl");
    const prior=parseCodexRateLimit(await readAgentFile(location.home,".codex/sessions/.skiff-cloud-quota.jsonl"),Date.now());
    if(prior&&prior.at>event.at)return;
    const limits={};
    for(const [i,w] of (event.quota?.windows||[]).entries()){
      const m=w.name.match(/^(\d+)(天|小时|分钟)窗口$/);
      if(!m)continue;
      limits[i===0?"primary":"secondary"]={used_percent:w.used_percent,window_minutes:Number(m[1])*({"天":1440,"小时":60,"分钟":1}[m[2]]),...(w.resets_at?{resets_at:Date.parse(w.resets_at)/1000}:{})};
    }
    const body=JSON.stringify({timestamp:new Date(event.at).toISOString(),type:"event_msg",payload:{type:"token_count",rate_limits:limits}})+"\n";
    const temp=join(dir,".skiff-quota-"+randomUUID());
    try{await writeFile(temp,body,{flag:"wx",mode:0o600});await rename(temp,target)}
    finally{await rm(temp,{force:true})}
  };
  const task=codexUsageTail.then(persist);
  codexUsageTail=task.catch(()=>{});
  await task;
}
export function parseAgyQuota(output,now=Date.now(),clean=redactor()) {
  const windows=[],seen=new Set();
  for(const line of output.split("\n")){
    const [group,label,remaining,reset,...rest]=line.trim().split("\t").map(v=>v.trim());
    if(rest.length||!group||group.length>128||/[\/\\\p{Cc}]/u.test(group)||/\[redacted(?:-path)?\]/.test(group)||clean(group)!==group)continue;
    const name=label==="Weekly Limit Remaining"?"7天窗口":label==="Five Hour Limit Remaining"?"5小时窗口":"";
    if(!name||!/^\d+(?:\.\d+)?%$/.test(remaining||"")||!/^\d{4}-\d\d-\d\dT/.test(reset||""))continue;
    const value=Number(remaining.slice(0,-1)),at=Date.parse(reset);
    if(!percent(value)||!Number.isFinite(at)||at>0&&at<=now)continue;
    const key=group+"\0"+name;
    if(seen.has(key))continue;
    seen.add(key);
    windows.push({group,name,used_percent:100-value,...(at>0?{resets_at:new Date(at).toISOString()}:{})});
  }
  return windows.length?{scope:"shared",updated_at:new Date(now).toISOString(),windows}:null;
}
async function scan(rescan) {
  const env={...process.env};
  const location=await agentLocation(env);
  const configurations=await Promise.all(engines.map(engine=>agentConfiguration(engine,location,env)));
  const allSecrets=new Set(configurations.flatMap(c=>[...c.secrets]));
  const results=await Promise.all(engines.map((engine,i)=>probe(engine,location,rescan,configurations[i],allSecrets,env)));
  const quotas={},now=Date.now();
  const codex=results[0],agy=results[2];
  if(codex.p.found){
    const value=(await latestCodexQuotaEvent(location.home,now))?.quota;
    if(value)quotas.codex=value;
  }
  if(agy.p.available){
    const usage=await probeCommand("agy",agy.executable.file,location,["usage"],agy.clean,env);
    const value=parseAgyQuota(usage.output,Date.now(),agy.clean);
    if(value)quotas.agy=value;
  }
  return {scanned_at:new Date().toISOString(),probes:results.map(r=>r.p).filter(p=>p.found||!["gemini","copilot","cursor","kimi"].includes(p.engine)),quotas};
}
export async function probeCloudAgents(rescan=false) {
  // Serialize refreshes, including explicit rescan, to avoid spawning a
  // storm of CLI processes when multiple requests arrive together.
  if(rescan!==true&&snapshotCache&&Date.now()-snapshotCache.at<60000)return snapshotCache.value;
  if(inFlight){
    await inFlight.catch(()=>{});
    return probeCloudAgents(rescan);
  }
  inFlight=scan(rescan);
  try{
    const value=await inFlight;
    snapshotCache={at:Date.now(),value};
    return value;
  }finally{inFlight=null}
}
