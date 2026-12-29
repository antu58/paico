import { spawn } from "node:child_process";
import { tokens } from "./host-context.mjs";
import { createHash, randomUUID } from "node:crypto";
import { once } from "node:events";
import { lstat, mkdir, readdir, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { sandbox } from "./external-cli.mjs";
import { piAccount, piHome, writePrivate } from "./pi-models.mjs";
import { piUsageEvent } from "./token-usage.mjs";
import { botKernel } from "./bot-context.mjs";
import { fields, proxyEnv, webConfig } from "./web/extension.mjs";

const modules=fileURLToPath(new URL("./node_modules",import.meta.url));
const executable=join(modules,".bin/pi");
const web=fileURLToPath(new URL("./web",import.meta.url));
// Staging directories move between turns. Keep the CLI's cwd fixed and
// free of project settings; only the parent reads authorized context files.
const cwd=fileURLToPath(new URL("./actions",import.meta.url));
const check=ok=>{if(!ok)throw new Error("Invalid model response")};

export async function piArchive(home,ref){
  const dir=join(home,"sessions");
  check((await lstat(dir)).isDirectory());
  const entries=await readdir(dir);
  check(entries.length===1&&/^[\w.-]+\.jsonl$/.test(entries[0]));
  const path=join(dir,entries[0]),st=await lstat(path);
  check(st.isFile()&&st.nlink===1&&st.uid===process.getuid()&&st.size<32<<20);
  const bytes=await readFile(path);
  const data=new TextDecoder("utf-8",{fatal:true}).decode(bytes);
  check(data.endsWith("\n")&&entries[0].endsWith("_"+ref+".jsonl"));
  const [first,...lines]=data.trimEnd().split("\n"),header=JSON.parse(first);
  check(header.type==="session"&&header.version===3&&header.id===ref&&header.cwd===cwd);
  // Pi tolerates broken JSONL lines. Our RPC appends a single branch only.
  const ids=new Set();
  let parent=null,last;
  for(const line of lines){
    const entry=JSON.parse(line);
    check(entry.id&&!ids.has(entry.id)&&entry.parentId===parent);
    if(entry.type==="compaction")check(entry.summary&&ids.has(entry.firstKeptEntryId));
    ids.add(entry.id);
    if(entry.type==="message"&&entry.message.role==="assistant")last=entry.message;
    parent=entry.id;
  }
  check(last?.stopReason==="stop"&&last.provider&&last.api&&last.model);
  return {path,checksum:createHash("sha256").update(bytes).digest("hex"),provider:last.provider,api:last.api,model:last.model};
}

export async function piHistory(home,ref){
  return (await piArchive(home,ref)).path;
}

// No Unicode line splitting: JSON strings can contain U+2028 or U+2029.
// Async iteration also bounds queued stdout while an RPC write is draining.
export async function* piFrames(stdout){
  let tail="",total=0,part=0;
  stdout.setEncoding("utf8");
  for await(const chunk of stdout){
    total+=Buffer.byteLength(chunk);
    check(total<=64<<20);
    for(let start=0;start<chunk.length;){
      const end=chunk.indexOf("\n",start),slice=chunk.slice(start,end<0?chunk.length:end);
      part+=Buffer.byteLength(slice);
      check(part<=8<<20);
      tail+=slice;
      if(end<0)break;
      if(tail.trim())yield JSON.parse(tail);
      tail="";part=0;start=end+1;
    }
  }
  check(!tail);
}
const content=(parts,kind)=>parts.filter(p=>p.type===kind&&!p.redacted&&!p.hidden).map(p=>p[kind]).join("\n");
// Use the projected context, not lifetime usage. Reserve Pi's compaction
// margin, tools/system, images and tokenizer drift. Wire limits are separate.
export function piInputBudget(window,images){
  return Number.isSafeInteger(window)?Math.max(0,Math.floor(window*0.9)-Math.min(24576,Math.floor(window/2))-images*4096):0;
}
export async function piRPC({home,ref,archive,model,prompt,fitPrompt,images,account,ctx,control,project}){
  const {provider,apiKey,protocol,thinking,vision}=account;
  if(images.length&&!vision)throw Object.assign(new Error("模型不支持图片"),{publicCode:"model_image_unsupported"});
  const dir=join(home,"agent");
  await mkdir(dir,{mode:0o700});
  const sessions=join(home,"sessions");
  if(ref)archive??=await piArchive(home,ref);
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
  const tools=ctx.connectionTest?[]:ctx.mcpToolNames.map(name=>"mcp__skiff__"+name.replaceAll(".","_"));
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
  const child=spawn(program,argv,{cwd,env,stdio:["pipe","pipe","ignore"],windowsHide:true,detached:process.platform!=="win32"});
  const closed=new Promise(resolve=>child.once("close",resolve));
  let stopped=false,killer,deadline,settled=false,accepted=false,started=false,final=false,contextReset=false;
  let text="",thinkingText="",window;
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
      if(ctx.usage)piUsageEvent(e,ctx.usage,provider);
      if(stopped)continue;
      if(e.type==="response"){
        const d=e.data;
        if(started){
          check(e.success&&e.id==="turn"&&e.command==="prompt"&&!accepted&&d.disposition==="started");
          accepted=true;
          continue;
        }
        if(e.id==="state"){
          check(e.success&&e.command==="get_state"&&d.model?.provider===provider&&d.model.id===model&&d.thinkingLevel===thinking&&d.sessionId===ref);
          window=d.model.contextWindow;
          if(archive){
            if(fitPrompt||!d.messageCount||archive.provider!==provider||archive.api!==d.model.api||
              archive.model!==model&&["paico","openrouter","github-copilot"].includes(provider))return {history_need_handoff:true};
            await send({id:"stats",type:"get_session_stats"});
            continue;
          }else{
            const budget=piInputBudget(Number.isSafeInteger(window)&&window>=4096&&window<=16777216?window:128<<10,images.length);
            if(fitPrompt)prompt=fitPrompt(budget);
            if(tokens(prompt)>budget)throw Object.assign(new Error("单次输入过长，请分段发送"),{publicCode:"cli_input_too_large"});
          }
        }else{
          check(e.id==="stats"&&e.command==="get_session_stats"&&archive);
          const usage=d?.contextUsage;
          if(!e.success||!Number.isSafeInteger(usage?.tokens)||usage.tokens<0||usage.contextWindow!==window||
            usage.tokens+tokens(prompt)>piInputBudget(window,images.length))return {history_need_handoff:true};
        }
        if(tools.length)await ctx.mcpReady(control.signal);
        started=true;
        await send({id:"turn",type:"prompt",message:prompt,images:images.map(i=>({...i,type:"image"}))});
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
        final=m.stopReason==="stop"&&!m.errorMessage;
        text=content(m.content,"text");
        thinkingText=m.content.map((part,i)=>part.type==="thinking"&&!part.hidden&&!part.redacted?
          (part.thinking??thoughts.get(i)):"").filter(Boolean).join("\n");
        check(Buffer.byteLength(text+thinkingText)<=2<<20);
      }else if((e.type==="compaction_end"||e.type==="auto_compaction_end")&&e.result?.summary&&!e.aborted&&!e.errorMessage)contextReset=true;
      else if(e.type==="agent_settled"){
        check(accepted&&final&&e.aborted===false&&!settled);
        settled=true;
        child.stdin.end();
        killer=setTimeout(kill,3000);
      }
    }
    check(await closed===0&&settled&&!stopped);
    // Validate the final file after scrubbing, at publication. Losing the
    // archive must not turn a completed model/tool run into a retry.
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
