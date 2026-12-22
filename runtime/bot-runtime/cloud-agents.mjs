import { spawn } from "node:child_process";
import { stripVTControlCharacters } from "node:util";
import { access, lstat, open, realpath } from "node:fs/promises";
import { constants } from "node:fs";
import { delimiter, isAbsolute, join } from "node:path";
import { createHash } from "node:crypto";

const engineKeys={agy:["GEMINI_API_KEY","GOOGLE_API_KEY"]};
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
const configFiles={agy:[...agyCredentials,...agySettings]};
const thinkingLevels={agy:["low","medium","high","xhigh","max"]};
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
export async function resolveAgent(engine,location) {
  if(engine!=="agy")return null;
  for(const base of location.paths){
    const file=join(base,engine);
    try{
      const resolved=await realpath(file);
      if(!(await lstat(resolved)).isFile())continue;
      await access(resolved,constants.X_OK);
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
  for(const key of engineKeys[engine])if(env[key])result[key]=env[key];
  return Object.assign(result,proxyEnv(env));
}
// Metadata and credentials are bounded, regular files, never followed through
// symlinks (including parent components).
export async function readAgentFile(home,relative,max=2<<20) {
  return await checkedFile(home,relative,max)??"";
}
export async function googleBinding(home){
  const binding=await checkedFile(home,".paico-binding",32,true);
  if(binding===undefined)return ""; // legacy Google home
  if(!binding||!/^[0-9a-f]{32}$/.test(binding))throw new Error("Invalid Google binding");
  return binding;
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
function validAgyCredential(name,body){
  return agyTokens.includes(name)?!!agyToken(body):hasAuth(json(body));
}
export function hasAgyCredentials(files,env){
  return engineKeys.agy.some(key=>!!env[key]?.trim())||(files.has(agyUnified)&&files.get(agySession)==="")||
    agyCredentials.some(name=>validAgyCredential(name,files.get(name)||""));
}
// Offline promotion: only owned login files, never settings or environment fallbacks.
export async function stagedAgyFiles(home){
  const files=new Map();
  for(const name of agyCredentials){
    const body=await checkedFile(home,name,2<<20,true);
    if(body===undefined)continue;
    if(!body||!validAgyCredential(name,body))throw Error();
    files.set(name,body);
  }
  if(await readUnified({home,personal:true},files,new Set())==="invalid"||!files.size)throw Error();
  return files;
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
// The stream boundary and the final matcher must agree on which keys may
// continue across a dot. JWT needs its own three-segment validation.
export const providerKeyPrefix=/(?:sk-|whsec_|github_pat_|id_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)/;
const providerKey=new RegExp(providerKeyPrefix.source+"[A-Za-z0-9_.-]{12,}","g");
// Consume the whole leaf. A space can join its next word only when
// that word itself carries an extension, never a later word in prose.
function pathBody(managed=false){
  const atom=/(?:[^\s\/\\\x60"'<>*(),;\[\]，。、；：（）【】“”‘’！？《》]|\([^()\/\\\r\n]*\))/.source;
  const part=managed?"(?:"+atom+"|\\[(?:"+atom+"| )*\\])+":atom+"+";
  return "(?:"+part+"(?: +"+part+")*[/\\\\])*(?:"+part+"(?: +(?=[\\p{L}\\p{N}_-]+\\.)"+part+")?)?";
}
const managedBody=pathBody(true);
export const pathStart=/(^|[\s*_"'\x60=:(\[，。、；：（）【】“”‘’！？《》\p{Script=Han}])(file:\/\/\/|\/(?!\/)|[a-z]:[\\/])/iu;
const absolutePath=new RegExp(pathStart.source+"("+pathBody()+")","giu");
function maskPath(body,managed=false){
  let masked="[redacted-path]";
  // Keep prose only before an unambiguous second root, never inside a managed path.
  if(!managed)for(const [,prose] of body.matchAll(/[a-z0-9_](\p{Script=Han}+)(?=\/(?:etc|root|home|Users|var|tmp|work)\/)/giu))masked+=prose+"[redacted-path]";
  return masked+(body.match(/(?<=[a-z0-9_\]])\p{Script=Han}+$/iu)?.[0]??"");
}

export function redactor(secrets=[],paths=[]) {
  const literals=[...new Set(secrets)].filter(v=>typeof v==="string").map(v=>v.replaceAll("\0","")).filter(Boolean).sort((a,b)=>b.length-a.length);
  const locations=[...new Set(paths)].filter(v=>typeof v==="string"&&v.length>1).sort((a,b)=>b.length-a.length);
  return (value,{preserveProjectPaths=false,preserveEngineeringText=false}={})=>{
    let text=String(value??"").replaceAll("\0","");
    for(const item of literals)text=text.replaceAll(item,"[redacted]");
    for(const path of locations){
      const pattern=path.replace(/[.*+?^${}()|[\]\\]/g,"\\$&");
      text=text.replace(new RegExp(pattern+"(?:[/\\\\]("+managedBody+"))?","gu"),(_,body)=>maskPath(body??"",true));
    }
    // Personal memory tools use exact runtime protection. Ordinary
    // engineering descriptions and user paths are not credential guesses.
    if(preserveEngineeringText)return text;
    // Also cover credentialed URLs not present in the configuration.
    // Markdown emphasis can place '_' immediately before a scheme.
    text=text.replace(/:\/\/[^/\s"<>?#]+@/g,"://[redacted]@");
    text=text.replace(/-----BEGIN [^-]*PRIVATE KEY-----[\s\S]*?(?:-----END [^-]*PRIVATE KEY-----|$)/g,"[redacted]")
      // A quote may close many frames later. Redact through the current
      // end of the value, including escaped quotes, from its first byte.
      .replace(/(?:authorization\s*[:=]\s*(?:bearer|basic|oauth)\s+|(?:bearer|oauth)\s+|(?:api[ _-]?key|access[ _-]?token|refresh[ _-]?token|oauth[ _-]?token|token|password|passwd|secret|BOT_RUNTIME_SECRET|密码|密钥|令牌)["']?\s*[:=：]\s*)(?:"(?:\\[\s\S]?|[^"\\])*"?|'(?:\\[\s\S]?|[^'\\])*'?|`(?:\\[\s\S]?|[^`\\])*`?|[^\s,;，；。]+)/gi,"[redacted]")
      .replace(/(?:(?:AKIA|ASIA)[A-Z0-9]{16,}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)/g,"[redacted]")
      .replace(providerKey,"[redacted]");
    // Trusted engineering paths never bypass the private locations or credentials above.
    if(preserveProjectPaths)return text;
    return text.replace(absolutePath,(all,before,root,body)=>{
      if(!body||root==="/"&&/["'\x60\p{Script=Han}]/u.test(before)&&/^\p{Script=Han}/u.test(body)&&!/[./]/.test(body))return all;
      return before+maskPath(body)+(before==="_"?body.match(/_+$/)?.[0]??"":"");
    });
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
async function probeCommand(engine,executable,location,args,clean,env) {
  return new Promise(resolve=>{
    let child;
    try{
      child=spawn(executable,args,{cwd:location.home,env:agentEnv(engine,location.home,location.paths.join(delimiter),env),detached:true,stdio:["ignore","pipe","pipe"]});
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
      const ok=!failed&&(code===0)&&!login&&!unexpectedPrompt;
      // A status check may print the account email. Only consume the exit status.
      resolve({ok,output:login?"not logged in":ok&&args[0]!=="login"?clean(stdout):"",login,timedOut});
    });
  });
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
const agyDefault=(supported,preferred,level="")=>
  [level,preferred,"medium","high",...supported].find(v=>supported.includes(v))||"";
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
    return {id,name,is_default,supported_thinking_levels:supported,default_thinking:agyDefault(supported,preferred,is_default?defaultLevel:"")};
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
// Chat uses the live family; the cloud worker reads the published directory's
// family IDs (no variant suffix) and its global default_thinking.
export function agyOmittedThinking({agent,rawAgyFamilies,entry}){
  return Object.fromEntries(agent.models.map(({id,supported_thinking_levels:levels})=>{
    const [,chat]=agyModelArguments(id,"",rawAgyFamilies);
    return [id,{chat,exec:chat?agyDefault(levels,entry.default_thinking):""}];
  }));
}
export function cachedAgyFamilies(executable,location,files,env) {
  return agyCache?.key===agyCacheKey(executable,location,files,env)?agyCache.families:undefined;
}
function discovery(clean,limit=40) {
  const models=new Map();
  let defaultModel="",defaultThinking="";
  const add=(id,name)=>{
    if(!validModel(id)||clean(id)!==id||models.size>=limit&&!models.has(id))return;
    const display=typeof name==="string"&&name.length<=128&&!/[\/\\\p{Cc}]/u.test(name)&&!/\[redacted(?:-path)?\]/.test(name)&&clean(name)===name?name:id;
    models.set(id,display||id);
  };
  return {models,add,get defaultModel(){return defaultModel},set defaultModel(v){defaultModel=v},get defaultThinking(){return defaultThinking},set defaultThinking(v){defaultThinking=v},
    rows(rows){
      if(!Array.isArray(rows))return;
      for(const row of rows){
        if(typeof row==="string")add(row);
        else if(row&&typeof row==="object"){
          if(row.hidden===true||row.visibility==="hide"||row.available===false||row.enabled===false)continue;
          const id=field(row,"id")||field(row,"slug")||field(row,"model")||field(row,"modelId");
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
export async function probe(engine,location,rescan,configuration,allSecrets,env,cachedModels,localExecutable) {
  const p={engine,interactive_approval:false,found:false,runnable:false,available:false,status:"not_installed",version:"",default_model:"",default_thinking:"",models:[]};
  // A resolved local executable selects the file-only path. Never spawn on
  // workspace, ordinary settings reads or turn staging, even on cache miss.
  const executable=localExecutable??await resolveAgent(engine,location);
  if(!executable)return {p};
  p.found=true;p.status="unavailable";
  const {files}=configuration;
  const clean=redactor(allSecrets,[location.dir,location.home,executable.file,executable.resolved]);
  // Reserve the public 40-model limit for families, not effort variants.
  const modelLimit=240;
  const d=discovery(clean,modelLimit), cfg=name=>object(json(files.get(name)));
  let rawAgyFamilies,issue;
  const run=async(args)=>{
    if(localExecutable)throw new Error("Unexpected command in local catalog");
    const result=await probeCommand(engine,executable.file,location,args,clean,env);
    if(result.timedOut)issue="probe_timeout";
    return result;
  };
  if(localExecutable)p.version=cachedModels?.version||"";
  const version=localExecutable?{ok:true}:run(["--version"]).then(v=>{
    const number=v.output.match(/\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][A-Za-z0-9.-]+)?\b/)?.[0]||"";
    if(number.length<=64&&clean(number)===number)p.version=number;
    return v;
  });
  let ready=hasAgyCredentials(files,env);
  if(location.personal){
    if(configuration.unified==="invalid"){
      ready=false;issue="login_required";
    }else if(!localExecutable&&(!ready||configuration.unified==="paired"||cachedModels)){
      // In particular, a matching file on disk is not proof of login.
      const status=await run(["login","--status"]);
      if(!status.ok&&!issue)issue=status.login?"login_required":ready?"status_failed":"no_token_file";
      ready=status.ok;
    }
  }
  const reusedModels=!!(ready&&cachedModels&&(await version).ok&&cachedModels.version===p.version);
  const result=localExecutable||reusedModels||location.personal&&!ready?{output:""}:
    location.personal?await run(["models"]):await agyModels(executable.file,location,files,rescan,clean,env);
  if(result.login){ready=false;issue="login_required"}
  const data=reusedModels?cachedModels:json(result.output);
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
  const v=await version;
  if(ready&&v.ok){p.available=p.runnable=true;p.status="available"}
  let model=validModel(d.defaultModel)&&clean(d.defaultModel)===d.defaultModel?d.defaultModel:"";
  if(location.personal&&!d.models.has(model)&&!rawAgyFamilies?.has(agyVariant(model)[0]))model="";
  if(model&&!d.models.has(model)){
    const family=agyVariant(model)[0];
    // Do not invent a raw variant when settings reference a known family.
    // Preserve the suffix for default-level selection if it is supported.
    if(!(rawAgyFamilies.has(family))){
      if(d.models.size===modelLimit)d.models.delete([...d.models.keys()].at(-1));
      d.add(model);
    }
  }
  model ||= [...d.models.keys()][0]||"";
  const levels=thinkingLevels[engine],preferred=levels.includes(d.defaultThinking)?d.defaultThinking:levels.length?"medium":"";
  Object.assign(p,agyCapabilities(d,model,preferred));
  for(const cap of p.models){
    const family=rawAgyFamilies.get(cap.id);
    if(family)family.defaultThinking=cap.default_thinking;
  }
  if(!location.personal)agyCache.families=rawAgyFamilies;
  if(!issue&&location.personal&&!localExecutable&&!p.version)issue="version_failed";
  if(!issue&&!p.available)issue=!v.ok?"version_failed":"no_token_file";
  if(!issue&&location.personal&&!localExecutable&&(!reusedModels&&!result.ok||!p.models.length))issue="models_failed";
  return {p,executable,clean,rawAgyFamilies,issue,reusedModels};
}
const percent = v=>typeof v==="number"&&Number.isFinite(v)&&v>=0&&v<=100;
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
export async function agyQuota(executable,location,clean,env){
  const usage=await probeCommand("agy",executable.file,location,["usage"],clean,env);
  return parseAgyQuota(usage.output,Date.now(),clean);
}
async function scan(rescan) {
  const env={...process.env};
  const location=await agentLocation(env);
  const config=await agentConfiguration("agy",location,env);
  const agy=await probe("agy",location,rescan,config,config.secrets,env);
  const quotas={};
  if(agy.p.available){
    const value=await agyQuota(agy.executable,location,agy.clean,env);
    if(value)quotas.agy=value;
  }
  return {scanned_at:new Date().toISOString(),probes:[agy.p],quotas};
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
