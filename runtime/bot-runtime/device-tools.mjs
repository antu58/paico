import {spawn} from "node:child_process";
import {randomBytes} from "node:crypto";
import {lstat, readFile, rename, rm, writeFile} from "node:fs/promises";
import {isAbsolute, join, resolve, delimiter} from "node:path";
import {stripVTControlCharacters} from "node:util";
import {personalEnv, privateDir} from "./user-cli.mjs";

const uid = /^[a-f0-9]{32}$/;
const account = /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$/;
const registry = new Map([["github", {id:"github",name:"GitHub",login_flow:"device_code"}]]);
const unavailable = (status=503)=>{throw Object.assign(new Error("Tool unavailable"),{status})};
const lifetime = 300000;

// Only the parent is mounted read-only in this tenant's worker. Until setup
// succeeds, even this user's workers cannot see the login in progress.
async function location(user,env){
  const root=env.SKIFF_USER_TOOL_HOMES_DIR||"/data/user-tool-homes";
  if(!isAbsolute(root)||resolve(root)!==root||root==="/")unavailable();
  await privateDir(root);
  const parent=await privateDir(join(root,user));
  const home=join(parent,"github");
  const info=await lstat(home).catch(e=>{if(e.code!=="ENOENT")throw e});
  if(info)await privateDir(home);
  return {home,stage:join(root,".github-"+user),exists:!!info};
}

function toolEnv(home,env){
  return {...personalEnv(env),HOME:home,PATH:(env.PATH||"").split(delimiter).filter(isAbsolute).join(delimiter),
    GH_CONFIG_DIR:join(home,"gh"),GIT_CONFIG_GLOBAL:join(home,".gitconfig"),GIT_CONFIG_NOSYSTEM:"1",
    GH_HOST:"github.com",GH_BROWSER:"false",GH_NO_UPDATE_NOTIFIER:"1",GH_PROMPT_DISABLED:"1",NO_COLOR:"1",GIT_TERMINAL_PROMPT:"0"};
}

// Don't propagate process errors (they can contain stderr). Capture a bounded
// window for parsing only; never retain diagnostics in the session object.
function run(env,command,args,signal=AbortSignal.timeout(10000),onData){
  return new Promise((resolve,reject)=>{
    if(signal.aborted)return reject(new Error("Canceled"));
    const child=spawn(command,args,{env,cwd:env.HOME,stdio:["ignore","pipe","pipe"],detached:true});
    const stop=()=>{if(child.pid>0)try{process.kill(-child.pid,"SIGKILL")}catch{}};
    signal.addEventListener("abort",stop,{once:true});
    let buffer="",failed=false;
    const receive=data=>{
      if(failed)return;
      buffer+=data;
      if(buffer.length>16384){failed=true;stop();return}
      onData?.(stripVTControlCharacters(buffer));
    };
    child.stdout.on("data",receive);
    child.stderr.on("data",receive);
    child.on("error",()=>{failed=true});
    child.once("close",code=>{
      signal.removeEventListener("abort",stop);
      if(failed||signal.aborted||code!==0)reject(new Error("Tool unavailable"));
      else resolve(stripVTControlCharacters(buffer));
    });
  });
}

async function currentAccount(env,signal){
  const output=await run(env,"gh",["auth","status","--hostname","github.com"],signal);
  const label=output.match(/Logged in to github\.com (?:account|as) ([^\s]+)/)?.[1];
  if(!account.test(label||""))unavailable();
  return label;
}

function snapshot(version,label=""){
  const installed=!!version, logged_in=installed&&!!label;
  return [{...registry.get("github"),installed,logged_in,version,supports_remote_login:installed,
    account_label:logged_in?label:"",account_source:logged_in?"gh":"",status:logged_in?"logged_in":installed?"logged_out":"not_installed"}];
}

export class DeviceToolManager {
  constructor(env=process.env, notify=async()=>{}){
    this.env=env;
    this.notify=notify;
    this.sessions=new Map(); // one per authenticated user; no global session ID lookup
    this.busy=new Set();
  }
  async version(home){
    // The binary is shared, never the profile or a user's environment.
    if(!this.versionPromise||Date.now()-this.checkedAt>60000){
      this.checkedAt=Date.now();
      this.versionPromise=run(toolEnv(home,this.env),"gh",["--version"],AbortSignal.timeout(3000))
        .then(s=>s.match(/gh version (\d{1,5}\.\d{1,5}\.\d{1,5})\b/)?.[1]||"",()=>"");
    }
    return this.versionPromise;
  }
  async probe(home,exists){
    const version=await this.version(resolve(home,".."));
    let label="";
    if(exists){
      const marker=join(home,"account");
      const st=await lstat(marker);
      if(!st.isFile()||st.size>39||st.nlink!==1)unavailable();
      label=await readFile(marker,"utf8");
      if(!account.test(label))unavailable();
    }
    return snapshot(version,label);
  }
  async login(user,paths,session,signal,version){
    const {stage,home}=paths;
    const env=toolEnv(stage,this.env);
    const view=session.view;
    try{
      await rm(stage,{recursive:true,force:true});
      await privateDir(stage);
      await privateDir(env.GH_CONFIG_DIR);
      await run(env,"gh",["auth","login","--hostname","github.com","--git-protocol","https","--web"],signal,text=>{
        if(signal.aborted||view.user_code)return;
        const code=text.match(/one-time code:\s*([A-Z0-9]{4}-[A-Z0-9]{4})(?=\s)/)?.[1];
        if(code&&/(?:^|\s)https:\/\/github\.com\/login\/device(?=\s|$)/.test(text)){
          view.auth_url="https://github.com/login/device";
          view.user_code=code;
        }
      });
      if(!view.user_code)unavailable();
      // Only file-backed configuration can be used by a sibling container.
      // Check metadata, never load or copy the credential in this service.
      const hosts=await lstat(join(env.GH_CONFIG_DIR,"hosts.yml"));
      if(!hosts.isFile()||hosts.nlink!==1)unavailable();
      const label=await currentAccount(env,signal);
      await run(env,"gh",["auth","setup-git","--hostname","github.com"],signal);
      // A portable helper, not the runtime's absolute executable path.
      const config=`[user]\n\tname = ${label}\n\temail = ${label}@users.noreply.github.com\n`+
        `[credential "https://github.com"]\n\thelper =\n\thelper = !gh auth git-credential\n`;
      await writeFile(env.GIT_CONFIG_GLOBAL,config,{mode:0o600});
      await writeFile(join(stage,"account"),label,{mode:0o600,flag:"wx"});
      signal.throwIfAborted();
      await rename(stage,home);
      view.status="completed";
      view.tools=snapshot(version,label);
      void this.notify(user).catch(()=>{});
    }catch{
      delete view.auth_url;
      delete view.user_code;
      await rm(stage,{recursive:true,force:true}).catch(()=>{});
      view.status=signal.aborted?signal.reason:"failed";
    }finally{
      delete view.auth_url;
      delete view.user_code;
      clearTimeout(session.expire);
      setTimeout(()=>{if(this.sessions.get(user)===session)this.sessions.delete(user)},60000).unref();
    }
  }
  async handle({user_id:user,action,tool,session_id:id}){
    if(typeof user!=="string"||!uid.test(user))unavailable(400);
    const existing=this.sessions.get(user);
    if(action==="status"||action==="cancel"){
      if(!existing||existing.view.session_id!==id)unavailable(404);
      if(action==="cancel"&&existing.view.status==="pending"){
        existing.control.abort("canceled");
        await existing.done;
      }
      return {...existing.view};
    }
    if(action!=="list"&&!registry.has(tool))unavailable(400);
    if(action!=="list"&&(this.busy.has(user)||existing?.view.status==="pending"))unavailable(409);
    if(action!=="list")this.busy.add(user);
    try{
      const paths=await location(user,this.env);
      if(action==="list")return {tools:await this.probe(paths.home,paths.exists)};
      if(action==="logout"){
        if(paths.exists){
          await run(toolEnv(paths.home,this.env),"gh",["auth","logout","--hostname","github.com"]).catch(()=>{});
          await rm(paths.home,{recursive:true,force:true});
        }
        this.sessions.delete(user);
        void this.notify(user).catch(()=>{});
        return {tools:snapshot(await this.version(resolve(paths.home,"..")))};
      }
      if(action!=="start")unavailable(400);
      const version=await this.version(resolve(paths.home,".."));
      if(paths.exists||!version)unavailable(409);
      const control=new AbortController();
      const view={tool,session_id:randomBytes(16).toString("hex"),status:"pending",flow:"device_code",expires_at:new Date(Date.now()+lifetime).toISOString()};
      const session={view,control,expire:setTimeout(()=>control.abort("expired"),lifetime).unref()};
      this.sessions.set(user,session);
      session.done=this.login(user,paths,session,control.signal,version);
      return {...view};
    }finally{if(action!=="list")this.busy.delete(user)}
  }
}
