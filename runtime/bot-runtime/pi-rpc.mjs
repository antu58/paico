import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import { lstat, mkdir, readdir, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { sandbox } from "./external-cli.mjs";
import { piAccount, piHome, writePrivate } from "./pi-models.mjs";
import { botKernel } from "./bot-context.mjs";
import { fields, proxyEnv, webConfig } from "./web/extension.mjs";

const modules=fileURLToPath(new URL("./node_modules",import.meta.url));
const executable=join(modules,".bin/pi");
const web=fileURLToPath(new URL("./web",import.meta.url));
// Staging directories move between turns. Keep the CLI's cwd fixed and
// free of project settings; only the parent reads authorized context files.
const cwd=fileURLToPath(new URL("./actions",import.meta.url));
const check=ok=>{if(!ok)throw new Error("Invalid model response")};

export async function piHistory(home,ref){
  const dir=join(home,"sessions");
  const entries=await readdir(dir);
  check(entries.length===1&&/^[\w.-]+\.jsonl$/.test(entries[0]));
  const path=join(dir,entries[0]),st=await lstat(path);
  check(st.isFile()&&st.nlink===1&&st.uid===process.getuid()&&st.size<32<<20);
  const data=await readFile(path,"utf8");
  const header=JSON.parse(data.slice(0,data.indexOf("\n")));
  check(header.type==="session"&&header.id===ref&&header.cwd===cwd);
  return path;
}

// No Unicode line splitting: JSON strings can contain U+2028 or U+2029.
// Async iteration also bounds queued stdout while an RPC write is draining.
export async function* piFrames(stdout){
  let tail="",total=0;
  stdout.setEncoding("utf8");
  for await(const chunk of stdout){
    total+=Buffer.byteLength(chunk);
    check(total<=64<<20);
    const lines=(tail+chunk).split("\n");
    tail=lines.pop();
    check(tail.length<=8<<20);
    for(const line of lines){
      check(Buffer.byteLength(line)<=8<<20);
      if(line.trim())yield JSON.parse(line);
    }
  }
  check(!tail);
}
const content=(parts,kind)=>parts.filter(p=>p.type===kind&&!p.redacted&&!p.hidden).map(p=>p[kind]).join("\n");
export async function piRPC({home,ref,model,prompt,images,account,ctx,control,usage,project}){
  const {provider,apiKey,protocol,thinking,vision}=account;
  if(images.length&&!vision)throw Object.assign(new Error("模型不支持图片"),{publicCode:"model_image_unsupported"});
  const dir=join(home,"agent");
  await mkdir(dir,{mode:0o700});
  const sessions=join(home,"sessions");
  if(ref)await piHistory(home,ref);
  else{ref=randomUUID();await mkdir(sessions,{mode:0o700})}
  const env={PATH:"/usr/local/bin:/usr/bin:/bin"+(process.platform==="darwin"?":/opt/homebrew/bin":""),LANG:"C.UTF-8",
    HOME:home,TMPDIR:home,XDG_CONFIG_HOME:home,XDG_DATA_HOME:home,XDG_CACHE_HOME:home,PI_OFFLINE:"1"};
  if(!protocol||ctx.webAllowed)Object.assign(env,proxyEnv(process.env));
  if(ctx.connectionTest)await writePrivate(join(dir,"settings.json"),{retry:{enabled:false,provider:{maxRetries:0}}});
  if(apiKey){
    env.PAICO_TURN_KEY=apiKey;
    const config={apiKey:"$PAICO_TURN_KEY"};
    if(protocol)Object.assign(config,{api:protocol,baseUrl:process.env.SKIFF_CALLBACK_URL+"/internal/v1/cloud-proxy",models:[{id:model}]});
    await writePrivate(join(dir,"models.json"),{providers:{[provider]:config}});
  }else{
    const credentials=JSON.parse(await readFile(join(home,"auth.json"),"utf8"));
    await writePrivate(join(dir,"auth.json"),{[provider]:credentials[provider]});
  }
  const args=["--mode","rpc","--offline","--agent-dir",dir,"--session-dir",sessions,"--session-id",ref,
    "--provider",provider,"--model",model,"--thinking",thinking,"--no-builtin-tools","--no-extensions",
    "--no-approve","--no-context-files","--no-skills","--no-prompt-templates","--no-themes","--system-prompt",botKernel()];
  const readOnly=[modules];
  const codex=provider==="openai-codex"&&!apiKey&&!ctx.connectionTest;
  if(codex){
    const hook=fileURLToPath(new URL("./codex-quota.mjs",import.meta.url));
    readOnly.push(hook);
    args.push("-e",hook);
  }
  const tools=ctx.connectionTest?[]:ctx.mcpToolNames.map(name=>"mcp__skiff__"+name);
  if(tools.length){
    if(ctx.webAllowed){
      await mkdir(join(dir,"web","cache"),{recursive:true,mode:0o700});
      await writePrivate(join(dir,"web","web-search.json"),webConfig);
      readOnly.push(web,join(web,"../package.json"));
      tools.push(...Object.keys(fields));
      args.push("-e",join(web,"extension.mjs"));
    }
    env.SKIFF_MCP_TOKEN=ctx.mcpToken;
    await writePrivate(join(dir,"mcp.json"),{autoEnableCodemode:false,mcpServers:{skiff:{url:ctx.mcpURL,
      headers:{Authorization:"Bearer ${SKIFF_MCP_TOKEN}"},exposure:"direct"}}});
    args.push("-e","builtin:mcp","--tools",tools.join(","));
  }else args.push("--no-tools","--no-mcp");
  const [program,argv]=sandbox(executable,args,{workspace:cwd,home,readOnly,workspaceReadOnly:true});
  control.signal.throwIfAborted();
  const child=spawn(program,argv,{cwd,env,stdio:["pipe","pipe","ignore"],detached:true});
  const closed=new Promise(resolve=>child.once("close",resolve));
  let stopped=false,killer,deadline,settled=false,accepted=false,started=false,final=false,contextReset=false;
  let text="",thinkingText="";
  const blocks=new Map(),thoughts=new Map();
  const kill=()=>{
    if(!child.pid||child.exitCode!==null)return;
    if(process.platform==="linux")child.kill("SIGTERM");
    else try{process.kill(-child.pid,"SIGKILL")}catch{}
  };
  const stop=()=>{
    if(stopped)return;
    clearTimeout(killer);
    stopped=true;
    child.stdin.end('{"id":"abort","type":"abort"}\n');
    killer=setTimeout(kill,1500);
  };
  child.on("error",stop);child.stdin.on("error",()=>{});
  control.external={stop,awaitingApproval:()=>false};
  control.signal.addEventListener("abort",stop,{once:true});
  deadline=setTimeout(stop,ctx.timeout);
  const send=async msg=>{
    check(!stopped&&!child.stdin.destroyed);
    if(!child.stdin.write(JSON.stringify(msg)+"\n"))await Promise.race([once(child.stdin,"drain",{signal:control.signal}),closed]);
  };
  try{
    await send({id:"state",type:"get_state"});
    for await(const e of piFrames(child.stdout)){
      if(stopped)continue;
      if(e.type==="response"){
        const d=e.data;
        check(e.success===true);
        if(e.id==="state"&&!started){
          check(e.command==="get_state"&&d.model?.provider===provider&&d.model.id===model&&d.thinkingLevel===thinking&&d.sessionId===ref);
          if(tools.length)await ctx.mcpReady(control.signal);
          started=true;
          await send({id:"turn",type:"prompt",message:prompt,images:images.map(i=>({...i,type:"image"}))});
        }else{
          check(e.id==="turn"&&e.command==="prompt"&&started&&!accepted&&d.disposition==="started");
          accepted=true;
        }
      }else if(e.type==="message_start"&&e.message?.role==="assistant"){
        final=false;blocks.clear();thoughts.clear();text=thinkingText="";
      }else if(e.type==="message_update"){
        const delta=e.assistantMessageEvent;
        if(delta?.type==="thinking_delta"&&!delta.redacted&&!delta.hidden){
          thoughts.set(delta.contentIndex,(thoughts.get(delta.contentIndex)||"")+delta.delta);
        }else if(delta?.type==="text_delta"){
          const i=delta.contentIndex;
          blocks.set(i,(blocks.get(i)||"")+delta.delta);
          text=[...blocks.values()].join("\n");
          check(text.length<=2<<20);
          project?.(text,false);
        }
      }else if(e.type==="message_end"&&e.message?.role==="assistant"){
        const m=e.message;
        usage?.(m.usage,provider,m.stopReason==="stop");
        final=m.stopReason==="stop"&&!m.errorMessage;
        text=content(m.content,"text");
        thinkingText=m.content.map((part,i)=>part.type==="thinking"&&!part.hidden&&!part.redacted?
          (part.thinking??thoughts.get(i)):"").filter(Boolean).join("\n");
        check(Buffer.byteLength(text+thinkingText)<=2<<20);
      }else if(e.type==="compaction_end"||e.type==="auto_compaction_end"){
        contextReset=true;
        usage?.(e.result?.usage,provider,false);
      }
      else if(e.type==="agent_settled"){
        check(accepted&&final&&e.aborted===false&&!settled);
        settled=true;
        child.stdin.end();
        killer=setTimeout(kill,3000);
      }
    }
    check(await closed===0&&settled&&!stopped);
    await piHistory(home,ref);
    let account_quota;
    if(codex)try{
      const path=join(home,".codex-quota"),st=await lstat(path);
      if(st.isFile()&&st.nlink===1&&st.size<1024)account_quota=JSON.parse(await readFile(path,"utf8"));
    }catch{}
    return {text,thinking:thinkingText,ref,contextReset,denied:new Set(),account_quota};
  }finally{
    clearTimeout(deadline);clearTimeout(killer);
    control.signal.removeEventListener("abort",stop);
    delete control.external;
    kill();await closed;
  }
}

export async function testModel(body,signal){
  const home=await piHome(body.user_id,body.account_id);
  try{
    const timeout=20000;
    const account=await piAccount(body,home,body.lease,timeout,signal,new Set());
    const reply=await piRPC({home,account,control:{signal},ctx:{timeout,mcpToolNames:[],connectionTest:true},model:body.model,prompt:"Reply OK.",images:[]});
    check(reply.text.trim());
    return {};
  }finally{await rm(home,{recursive:true,force:true})}
}
