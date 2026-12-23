import http from "node:http";
import { once } from "node:events";
import { createHash, createHmac, randomBytes, randomUUID } from "node:crypto";
import { redactor } from "./cloud-agents.mjs";
import { conversationScope, privateMemory, preserveOwnerProjectPaths } from "./bot-context.mjs";

import vocabulary from "./actions/vocabulary.json" with {type:"json"};
import catalog from "./actions/catalog.json" with {type:"json"};

const S={type:"string"}, B={type:"boolean"};
const choice=(...values)=>({type:"string",enum:values});
const object=(properties,required=[])=>({type:"object",properties,required,additionalProperties:false});
const durableText=["save_memory","remember_fact","forget_fact","create_project","update_project","create_pai","create_skill","update_skill"];
const taskActions=["list","create","update"];
const cardTask="T-123/32hex;omit new;not title";
const cardTargets={
  owner:["task_id","task_code","expected_version","options","need_callback"],
  pai:["task_id","task_code","project_id","project_code","title","target_task_id","target_activity","target_session_id","depends_on_id","need_callback","attachments"],
  device:["task_id","task_code","project_id","project_code","title","local_path","attachments","need_callback","secret_refs"],
};
const taskGuide={list:"no title",create:"title required,no task",update:"task required"};

// Only Core issues grants. Neither user text nor discovery confers authority.
function grantedNames({allowed_tools}){
  return new Set(Array.isArray(allowed_tools)&&allowed_tools.every(name=>typeof name==="string")?allowed_tools:[]);
}
function memoryOps(grant,names){
  const scope=grant.workspaceWriteMode===undefined?conversationScope(grant):grant;
  if(scope.permission==="memory_upkeep"||!privateMemory(scope))return [];
  const ops=names.has("read_memory_index")?["find"]:[];
  if(names.has("save_memory")&&scope.memoryMode!=="read_only"&&(!scope.ingress||scope.ingress==="full_trust"))ops.push("add",...(scope.ownerReceipt?[]:["update","forget"]));
  return ops;
}
function cardBackend(names,to){
  const target=to==="owner"?(names.has("ask_project_task")?"ask_project_task":"request_external_admission"):
    to?.startsWith("pai:")?"send_to_bot":/^device(?::.+)?$/.test(to)?"dispatch_worker":"";
  return names.has(target)?target:null;
}
function availableAction(grant,names,op){
  if(op===catalog["tasks.read_report"]&&grant.permission!=="plain_chat")return false;
  return !op.direct&&!!op.upkeep===(grant.permission==="memory_upkeep")&&(op.backend==="send_card"?["owner","pai:id","device"].some(to=>cardBackend(names,to)):names.has(op.backend));
}
export function allowedTools(grant){
  const names=grantedNames(grant),tools=[];
  const add=(name,description,properties,required)=>tools.push({name,...(description?{description}:{}),inputSchema:object(properties,required)});
  const actions=taskActions.filter(a=>names.has(catalog["tasks."+a].backend));
  if(actions.length){
    // Some adapters reject top-level oneOf. Expose the granted field union
    // and action hints; resolveCall always validates the exact branch too.
    const only=actions.length===1?actions[0]:null;
    const statuses=a=>catalog["tasks."+a].properties.status.enum;
    const guide=only?only+"("+taskGuide[only]+"):"+statuses(only).join("|")+".":"";
    const reports=availableAction(grant,names,catalog["tasks.read_report"]);
    const fields={action:choice(...actions,...(reports?["read_report"]:[]))};
    if(reports){fields.report_id=S;fields.offset={type:"integer"};fields.query=S}
    if(only!=="create")fields.task=S;
    if(only!=="list")fields.title=S;
    fields.status=choice(...new Set(actions.flatMap(statuses)));
    fields.project=S;
    add("tasks",[guide,reports?"read_report: source task+report_id,offset=0/next_offset":""].filter(Boolean).join(" "),fields,["action",...(only==="create"?["title"]:only==="update"?["task"]:[])]);
  }
  if(availableAction(grant,names,catalog["cards.send"])){
    const fields={to:S,description:S,task:{...S,description:cardTask},need_callback:B};
    const hints=[];
    if(cardBackend(names,"owner"))hints.push(names.has("ask_project_task")?"owner(free-text question)":"owner(approval)");
    if(names.has("send_to_bot"))hints.push("pai:name(files)");
    if(names.has("dispatch_worker")){
      fields.local_path=S;
      if(names.has("list_secrets"))fields.secret_refs={type:"array",items:S};
      hints.push("device[:name](files)");
    }
    if(fields.local_path||names.has("send_to_bot")){
      fields.attachments={type:"array",items:S};
      fields.project_id=S;fields.project_code=S;
    }
    add("send_card","to="+hints.join("|"),fields,["to","description"]);
  }
  const ops=memoryOps(grant,names);
  if(ops.length)add("memory","For explicit owner requests to save, edit or erase and stable cross-chat preferences; omit temporary progress, grant no rights. "+ops.map(op=>op+": "+catalog.memory.operations[op]).join(". "),{...catalog.memory.properties,op:choice(...ops)},["op"]);
  if(names.has("call_mcp_tool")||Object.values(catalog).some(op=>availableAction(grant,names,op))){
    add("find_actions","",{query:S},["query"]);
    add("use_action","",{action:S,input:{type:"object"}},["action","input"]);
  }
  return tools;
}

const domains={
  skills:"技能 推荐 skill",mcp_servers:"MCP 服务 server",
  memory:"记忆 笔记 长期 偏好 memory facts notes",tasks:"任务 计划 task plan",admissions:"外部 请求 准入 批准 审批 external approval",
  secrets:"密钥 密码 代号 凭据 交接 secret password credential handle",devices:"设备 电脑 引擎 device agent engine",projects:"项目 project",pais:"派派 成员 pai",
  cards:"协作 委托 回复 设备 提问 主人 collaboration reply decision device",schedules:"定时 日程 提醒 schedule timer reminder cron",
  sessions:"会话 聊天 session chat",resources:"文件 作品 传输 附件 预览 下载 file artifact transfer preview download",
  connectors:"连接器 渠道 飞书 企微 connector channel",search:"搜索 检索 历史 search history",
};
const aliases={
  mount:"挂载 绑定",unmount:"卸载 解绑",install_recommended:"安装 install",list_recommended:"推荐 recommended",
  files:"引用 下载 预览 reference download preview",artifact:"作品 图表 设计稿 原型 网页 chart html svg mockup",transfer:"传输 复制 移动 copy move",
  ask:"提问 决策 选择 decision approval",request:"申请 执行 admission",index:"索引 热层 核实 全量 MEMORY.md",
  trigger_update:"更新 升级 重启 update upgrade restart",
  list:"列表 查找 查看 查询 find",update:"更新 修改 笔记 编辑 edit",create:"创建 新建 add",delete:"删除 移除 remove",
  use:"使用 执行 run execute",send:"发送 委托 通知 delegate notify",reply:"答复 回复 respond",
  forget:"遗忘 更正 remove",remember:"记住 记录 save",retitle:"标题 改名 rename title",cancel:"取消 终止 stop",
};
function schema(grant,op){
  const properties={...op.properties};
  let description=op.description;
  if(op.backend==="send_card"){
    const names=grantedNames(grant);
    const targets=Object.keys(cardTargets).filter(k=>cardBackend(names,k==="pai"?"pai:name":k));
    const allowed=new Set(["to","description",...targets.flatMap(k=>cardTargets[k])]);
    if(!names.has("list_secrets"))allowed.delete("secret_refs");
    for(const k of Object.keys(properties))if(!allowed.has(k))delete properties[k];
    properties.to={...properties.to,pattern:"^("+targets.map(k=>({owner:"owner",pai:"pai:.+",device:"device(:.+)?"})[k]).join("|")+")$"};
    description+=" "+
      targets.map(k=>k+": "+cardTargets[k].filter(f=>allowed.has(f)&&!["task_id","task_code"].includes(f)).join(", ")+(k==="owner"?(names.has("ask_project_task")?" (free-text answer; no authorization)":" (approval)"):"")).join("; ");
  }
  if(grant.continuation&&op.backend==="update_project"){
    delete properties.name;
  }
  const schema=object(properties,op.required);
  if(description)schema.description=description;
  for(const group of ["anyOf","oneOf"])if(op[group])schema[group]=op[group].map(required=>({required}));
  if(op.timing)schema.oneOf=Object.entries({once:"run_at",cron:"cron_expr",interval:"interval_seconds"})
    .map(([kind,field])=>({properties:{schedule_kind:{const:kind}},required:[field]}));
  return schema;
}
const remoteAction=/^mcp\.mcp_[a-f0-9]{32}\.[A-Za-z0-9_.-]{1,128}$/;
export function findActions(grant,query,lookup){
  const names=grantedNames(grant);
  const [,q,page]=query.trim().toLowerCase().match(/^([\s\S]*?)(?: #(\d+))?$/);
  if(Buffer.byteLength(q)>96&&!remoteAction.test(q)||page?.length>9)return {error:"shorter_query_required"};
  const hits=[],available=new Set();
  const match=words=>words.split(" ").some(word=>word&&q.includes(word.toLowerCase()));
  // An explicit handoff intent outranks a verb embedded in a handle like build-save-demo.
  const handoff=/导出|交接|分享|\b(?:export|share|hand[ -]?(?:off|over)|reveal)\b/.test(q);
  for(const [action,op] of Object.entries(catalog)){
    if(!availableAction(grant,names,op))continue;
    const [domain,verb]=action.split(".");
    available.add(domain);
    const score=action===q?100:q===op.label||q===op.label_en.toLowerCase()?8:
      (match(domain+" "+domains[domain])?4:0)+
      (action==="secrets.export_card"&&handoff?3:match(verb+" "+(aliases[verb]??""))?2:0);
    if(score)hits.push({score,action,inputSchema:schema(grant,op)});
  }

  hits.sort((a,b)=>b.score-a.score);
  const ranked=hits.filter(h=>h.score===hits[0].score),actions=[];
  let index=Number(page)||0;
  for(;index<ranked.length&&actions.length<4;index++){
    const {action,inputSchema}=ranked[index];
    const candidate={actions:[...actions,{action,inputSchema}],next_query:q+" #"+(index+1)};
    if(actions.length&&Buffer.byteLength(JSON.stringify(candidate))>1500)break;
    actions.push({action,inputSchema});
  }
  if(index<ranked.length)return {actions,next_query:q+" #"+index};
  const local=ranked.length?{actions}:{domains:[...available]};
  if(!lookup||!names.has("list_mcp_actions"))return local;
  return lookup(q,index-ranked.length).then(rows=>{
    if(!rows.length)return local;
    for(const row of rows){
      if(actions.length>=4||actions.length&&Buffer.byteLength(JSON.stringify([...actions,row]))>4096)
        return {actions,next_query:(q||"mcp")+" #"+index};
      actions.push(row);index++;
    }
    return q?{actions}:{...local,actions};
  });
}

const record=value=>value!==null&&typeof value==="object"&&!Array.isArray(value);
function invalid(s,v,path=""){
  const expected=type=>(path||"input")+": expected "+type;
  if(s.type==="object"){
    if(!record(v))return expected("object");
    if(!s.properties)return s.additionalProperties?.type==="string"&&!Object.values(v).every(value=>typeof value==="string")?expected("string values"):undefined;
    const keys=Object.keys(s.properties);
    if(Object.keys(v).some(k=>!Object.hasOwn(s.properties,k)))return expected("only "+keys.join(", "));
    for(const key of s.required)if(!Object.hasOwn(v,key))return path+ (path?".":"")+key+": required "+s.properties[key].type;
    for(const [k,value] of Object.entries(v)){
      const error=invalid(s.properties[k],value,path?path+"."+k:k);
      if(error)return error;
    }
    const matches=branch=>branch.required.every(k=>Object.hasOwn(v,k))&&
      (!branch.properties||v.schedule_kind===branch.properties.schedule_kind.const);
    if(s.oneOf&&s.oneOf.filter(matches).length!==1||s.anyOf&&!s.anyOf.some(matches))
      return expected((s.oneOf?"one of ":"at least one of ")+(s.oneOf||s.anyOf).map(b=>b.required.join("+")).join(", "));
    return;
  }
  if(s.type==="array"){
    if(!Array.isArray(v)||v.length<s.minItems||v.length>s.maxItems)return expected("array ("+(s.minItems??0)+".."+(s.maxItems??"n")+")");
    for(const [i,item] of v.entries()){
      const error=invalid(s.items,item,path+"["+i+"]");
      if(error)return error;
    }
    return;
  }
  if(s.type==="integer"){
    if(!Number.isSafeInteger(v)||v<s.minimum||v>s.maximum)return expected("integer ("+(s.minimum??"-n")+".."+(s.maximum??"n")+")");
    return;
  }
  if(typeof v!==s.type)return expected(s.type);
  if(s.enum&&!s.enum.includes(v))return expected(s.enum.join("|"));
  if(s.type==="string"){
    if([...v].length<s.minLength||[...v].length>s.maxLength)return expected("string ("+(s.minLength??0)+".."+(s.maxLength??"n")+" characters)");
    if(s.pattern&&!new RegExp(s.pattern).test(v))return expected("string matching "+s.pattern);
  }
}

function cardInput(raw){
  const input={...raw};
  for(const key of ["task","task_id","task_code","local_path","attachments","secret_refs","options"]){
    const v=input[key];
    if(v==null||typeof v==="string"&&!v.trim()||["attachments","secret_refs","options"].includes(key)&&Array.isArray(v)&&!v.length)delete input[key];
  }
  return input;
}
function resolveCall(grant,name,args){
  const secretWrite=name==="use_action"&&["secrets.save","secrets.export_card"].includes(args?.action);
  const deny={error:403,message:secretWrite?"HTTP 403: Owner approval required for secrets":"HTTP 403: Action unavailable"};
  const bad=(msg,field)=>({error:400,message:"HTTP 400: "+msg,field});
  const tool=allowedTools(grant).find(t=>t.name===name);
  if(!tool)return deny;
  // Normalize before validation and approval hashing. Never coerce false,
  // accept conflicting aliases, or reflect an unknown field or value.
  const report=name==="tasks"&&args?.action==="read_report";
  if((report||name==="send_card")&&record(args)){
    args=report?{...args}:cardInput(args);
    if(report)for(const key of ["offset","query","title","status","project","task","task_code"]){
      if(args[key]==null||typeof args[key]==="string"&&!args[key].trim())delete args[key];
    }
    if(Object.hasOwn(args,"task_code")){
      if(typeof args.task_code!=="string"||!/^T-[0-9]+$/i.test(args.task_code))return bad("task_code: expected T-123","task_code");
      if(args.task!==undefined&&args.task!==args.task_code)return bad("task: conflicts with task_code","task");
      args.task=args.task_code;delete args.task_code;
    }
    if(args.task!==undefined&&(typeof args.task!=="string"||!/^([Tt]-[0-9]+|[a-f0-9]{32})$/.test(args.task)))return bad("task: expected "+cardTask,"task");
    if(report&&!args.task)return bad("task: expected report source task","task");
  }
  const error=invalid(tool.inputSchema,args);
  if(error)return bad(error,error.match(/^(\w+):/)?.[1]);
  if(name==="find_actions")return {discovery:true};
  if(name==="memory"){
    const {op,text,id,rev,query,offset}=args;
    if(id!==undefined&&!id.trim())return bad("Non-empty id","id");
    if(op==="find"){
      if(text!==undefined||rev!==undefined||id&&(query!==undefined||offset!==undefined))return bad("Use query + offset or id","id");
    }else{
      if(query!==undefined||offset!==undefined||op==="add"&&id||rev!==undefined&&!id||op==="update"&&(!id||!rev))
        return bad("Update requires id + rev","rev");
      if(!(op==="forget"&&id)&&!text?.trim()||op==="forget"&&id&&text!==undefined||op==="add"&&text&&[...text].length>4000)
        return bad("Use text (add: 1–4000 characters) or forget by id","text");
    }
    const backend=op==="find"?"read_memory_index":"save_memory";
    return grantedNames(grant).has(backend)?{name:backend,action:"memory",args}:deny;
  }
  let {action,input}=args;
  if(args.task!==undefined&&!args.task.trim())return bad("task: expected "+cardTask,"task");
  const task=args.task?{[/^T-/i.test(args.task)?"task_code":"task_id"]:args.task}:{};
  switch(name){
    case "tasks":
      action="tasks."+action;
      input={...task};
      if(args.project!==undefined)input.project_code=args.project;
      for(const k of ["title","status","report_id","offset","query"])if(k in args)input[k]=args[k];
      break;
    case "send_card":
      action="cards.send";input={...args,...task};delete input.task;
      break;
  }
  if(name==="use_action"&&remoteAction.test(action)&&grantedNames(grant).has("call_mcp_tool"))
    return {name:"call_mcp_tool",action,args:input};
  if(!Object.hasOwn(catalog,action))return deny;
  const op=catalog[action];
  if(!availableAction(grant,grantedNames(grant),op))return deny;
  if(action==="cards.send"&&record(input)){
    input=cardInput(input);
    const prefix=name==="send_card"?"":"input.";
    const target=typeof input.to==="string"?input.to.split(":")[0]:"";
    if(!Object.hasOwn(cardTargets,target)||!new RegExp(op.properties.to.pattern).test(input.to)||input.to.includes(":")&&!input.to.slice(input.to.indexOf(":")+1).trim())return bad(prefix+"to: expected owner, pai:name or device[:name]","to");
    const names=grantedNames(grant);
    if(!cardBackend(names,input.to))return cardBackend(names,"owner")?
      {error:403,message:'HTTP 403: Execution not authorized; cards.send(to="owner") requests owner approval'}:deny;
    for(const k of Object.keys(input)){
      if(Object.hasOwn(op.properties,k)&&!["to","description",...cardTargets[target]].includes(k))
        return bad(prefix+k+": unsupported for "+target,k);
    }
    // Core resolves a pair of explicit IDs and rejects a mismatch.
    if(typeof input.description==="string"){
      const body=input.description.trim();
      if(!body)return bad(prefix+"description: expected non-empty work or question","description");
      if(target==="owner"&&[...body].length>4000)return bad(prefix+"description: owner question max 4000 characters","description");
      if(target==="device"&&Buffer.byteLength(body)>32768)return bad(prefix+"description: device max 32768 UTF-8 bytes","description");
    }
    if(target==="owner"&&input.need_callback===false)return bad(prefix+"need_callback: owner requires true","need_callback");
  }
  const problem=invalid(schema(grant,op),input,name==="use_action"?"input":"");
  if(problem)return bad(problem);
  if(action==="secrets.save"){
    if(Buffer.byteLength(input.value.trim())<6||Buffer.byteLength(input.value)>32768||input.value.includes("\0"))return bad("input.value: expected 6-32768 UTF-8 bytes, no NUL");
    const target=input.kind==="env"?/^[A-Za-z_][A-Za-z0-9_]{0,95}$/:/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,126}$/;
    if(!target.test(input.target_name))return bad("input.target_name: expected env variable or file name");
    if(input.kind==="file"?/^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])(\.|$)|\.$/i.test(input.target_name):
      /^(?:(?:HOME|USERPROFILE|PATH|PATHEXT|COMSPEC|SYSTEMROOT|WINDIR|TMP|TEMP|TMPDIR|SHELL|BASH_ENV|ENV|IFS|CDPATH|PS4|PROMPT_COMMAND|ZDOTDIR|RUBYOPT|PERL5OPT|JAVA_TOOL_OPTIONS|GCONV_PATH|SSL_CERT_FILE|SSL_CERT_DIR|HTTP_PROXY|HTTPS_PROXY|ALL_PROXY|NO_PROXY|PAICO_SECRET_MASTER_KEY)$|LD_|DYLD_|NODE_|PYTHON|DOCKER_|XDG_|BASH_FUNC_|GIT_CONFIG|GIT_SSH|SKIFF_)/i.test(input.target_name))
      return bad("input.target_name: expected non-reserved name");
  }
  const backend=op.backend==="send_card"?cardBackend(grantedNames(grant),input.to):op.backend;
  if(!backend)return deny;
  if(action==="secrets.export_card"&&new Set(input.handles).size!==input.handles.length)return bad("input.handles: expected unique handles");
  return {name:backend,action,args:input};
}
export function authorizeTool(grant,name,args){return !resolveCall(grant,name,args).error}

// Bind an app-server approval to the exact same validated public call as MCP.
// Never forward raw tool arguments to the card or derive a grant from them.
// Canonical encoding matches encoding/json for this closed schema (ASCII
// field names, safe integers). Preserve array order; never log the preimage.
export function approvalDigest(action,input){
  const canonical=JSON.stringify({action,input},(_,value)=>record(value)?
    Object.fromEntries(Object.keys(value).sort().map(k=>[k,value[k]])):value)
    .replace(/[<>&\u2028\u2029]/g,c=>"\\u"+c.charCodeAt(0).toString(16).padStart(4,"0"));
  return createHash("sha256").update(canonical).digest("hex");
}
function internalAction(mode,action){
  return (mode==="direct"||mode==="continuation"||mode==="ingress")&&catalog[action]?.internal===true;
}

// Only public preview fields or opaque destination IDs accompany the digest.
function approvalBinding({action,args}){
  const binding={action,args_digest:approvalDigest(action,args)};
  if(action==="pais.create")return {...binding,name:args.name,summary:args.summary,...(args.host_node_id?{host_node_id:args.host_node_id}:{})};
  if(action==="connectors.send"){
    binding.connector_id=args.connector_id;
    if(args.session_id)binding.session_id=args.session_id;
  }
  return binding;
}

const execSafe=new Set(["lookup_bots","lookup_projects","list_project_tasks",
  "lookup_nodes","list_secrets","list_schedules","read_memory_index","request_external_admission"]);
// Preserve user documents. Translate protocol keys, enum values and errors
// only at the model boundary; client HTTP and persisted records stay intact.
function modelTerm(value){
  return value.replace(/\b[A-Z][A-Z_]+\b|(?<![\w/.])(?:target_worker_id|default_worker_engine|dispatch_worker|worker_receipt|worker_status|worker_ids?|workers?|project_tasks)(?![\w/.])/g,
    k=>Object.hasOwn(vocabulary,k)?vocabulary[k]:k);
}
function project(value){
  if(Array.isArray(value))return value.map(project);
  if(!record(value))return value;
  return Object.fromEntries(Object.entries(value).map(([key,v])=>{
    const field=Object.hasOwn(vocabulary,key)?vocabulary[key]:key.replace(/(^|_)worker(s?)(_|$)/g,"$1device$2$3").replace(/(^|_)bot_/g,"$1pai_").replace(/(^|_)node_/g,"$1device_");
    if(typeof v==="string"&&/^(?:scope|type|kind|action|event|activity_type|decision_kind|status|error|reason|code)$/.test(key))
      v=Object.hasOwn(vocabulary,v)?vocabulary[v]:key==="error"?modelTerm(v):v;
    return [field,project(v)];
  }));
}
const json=(res,status,value)=>{
  res.writeHead(status,{"Content-Type":"application/json","Cache-Control":"no-store"});
  res.end(JSON.stringify(value));
};
const rpcError=(id,code,message)=>({jsonrpc:"2.0",id:id??null,error:{code,message}});
const rpcResult=(id,result)=>({jsonrpc:"2.0",id,result});
const toolResult=(text,isError=false)=>({content:[{type:"text",text}],isError});
const protocolVersions=new Set(["2025-03-26","2025-06-18","2025-11-25"]);
const maxBody=128<<10,maxResponse=2<<20;

async function readRequest(req){
  let length=0;const chunks=[];
  for await(const chunk of req){
    length+=chunk.length;
    if(length>maxBody)throw new Error("MCP request too large");
    chunks.push(chunk);
  }
  return JSON.parse(Buffer.concat(chunks).toString("utf8"));
}
async function responseText(response,clean,preserveTaskPaths,searchResponse,preserveEngineeringText,remote,dispatch){
  const chunks=[];let bytes=0,truncated=false;
  if(response.body)for await(const chunk of response.body){
    const remaining=maxResponse-bytes;
    chunks.push(Buffer.from(chunk.subarray(0,remaining)));bytes+=Math.min(chunk.length,remaining);
    if(chunk.length>remaining){truncated=true;break}
  }
  if(truncated)return toolResult("HTTP "+response.status+': {"error":"result_too_large","truncated":true}',true);
  let content=Buffer.concat(chunks).toString("utf8"),remoteError=false;
  try{
    const parsed=JSON.parse(content);
    if(dispatch&&!response.ok&&parsed?.code&&parsed.reason&&parsed.suggested_action){
      const failure={};
      for(const key of ["code","reason","suggested_action","engine","node_name"]){
        if(typeof parsed[key]==="string")failure[key]=clean(parsed[key]).split(/[\r\n]/,1)[0].replace(/\bcookie\s*[:=].*/i,"[redacted]").slice(0,256);
      }
      return {...toolResult(JSON.stringify(failure),true),structuredContent:failure};
    }
    // The runtime may additionally redact its own secrets or paths from
    // server-sanitized fields. Never leave stale offsets on altered strings.
    if(searchResponse)for(const [group,field] of [["messages","snippet"],["sessions","title"],["projects","snippet"]]){
      for(const item of parsed?.[group]??[])if(typeof item[field]==="string"&&clean(item[field],{preserveProjectPaths:true})!==item[field])item.highlights=[];
    }
    remoteError=remote&&parsed?.isError===true;
    content=JSON.stringify(remote?parsed:project(parsed),(key,value)=>
      /^(?:authorization|password|secret|token|(?:access|refresh|id)[_-]?token|api[_-]?key)$/i.test(key)?"[redacted]":
        typeof value==="string"?clean(value,{preserveProjectPaths:searchResponse||preserveTaskPaths,preserveEngineeringText}):value);
  }catch{content=modelTerm(clean(content))}
  return toolResult("HTTP "+response.status+": "+content,!response.ok||remoteError);
}

const phases=new Set(["initialize","notifications/initialized","ping","tools/list","tools/call"]);
export async function startSkiffMCP({handoffMs=35000,callback=process.env.SKIFF_CALLBACK_URL,ttl=10*60*1000,authorize=authorizeTool,paths=[],log=record=>console.error(JSON.stringify(record))}={}){
  const grants=new Map();
  const valid=grant=>!!grant&&!grant.revoked;
  const active=(grant,turn=grant?.activeTurn)=>valid(grant)&&!!turn&&grant.activeTurn===turn&&Date.now()<turn.expiresAt;
  function deactivateTurn(token){
    const grant=grants.get(token),turn=grant?.activeTurn;
    if(turn){
      grant.activeTurn=null;clearTimeout(turn.timer);clearTimeout(turn.handoffTimer);turn.controller.abort();
    }
  }
  function revokeGrant(token){
    const grant=grants.get(token);
    if(grant){deactivateTurn(token);grant.revoked=true;grants.delete(token)}
  }
  function expireApproval(token,grant,turn){
    if(!active(grant,turn))return;
    deactivateTurn(token);
    turn.review?.onExpired?.();
  }
  function createGrant(body,session){
    const token=randomBytes(32).toString("hex");
    const grant={
      userID:body.user_id,botID:body.bot_id,sessionKey:body.session_key,
      scope:Object.freeze({...conversationScope(body),allowed_tools:Object.freeze([...grantedNames(body)])}),
      session,pi:body.engine==="pi",revoked:false,activeTurn:null,
    };
    grants.set(token,grant);
    return token;
  }
  function activateTurn(token,{turnID,serverCallbackToken,expiresAt=Date.now()+ttl}){
    const grant=grants.get(token);
    if(!valid(grant)||grant.activeTurn)throw new Error("Invalid MCP turn lease");
    const turn={turnID,serverCallbackToken,expiresAt,controller:new AbortController(),correlationID:randomUUID(),ready:Promise.withResolvers(),requests:new Set()};
    // Only the transport sees the callback token.
    turn.requestApproval=async(request,signal)=>{
      if(!active(grant,turn))return {status:"expired"};
      const timeout=AbortSignal.timeout(request.timeout_seconds*1000+1500);
      turn.pendingReviews=(turn.pendingReviews??0)+1;
      try{
        const response=await fetch(callback+"/internal/v1/approvals",{
          method:"POST",redirect:"error",headers:{Authorization:"Bearer "+serverCallbackToken,"Content-Type":"application/json"},
          body:JSON.stringify(request),signal:AbortSignal.any([turn.controller.signal,timeout,signal].filter(Boolean))
        });
        const data=await response.json();
        if(!active(grant,turn)||response.status===409&&data?.code==="APPROVAL_EXPIRED")return {status:"expired"};
        if(response.ok&&["allowed","denied","expired"].includes(data?.status))return data;
      }catch{
        if(timeout.aborted)return {status:"expired"};
      }finally{turn.pendingReviews--}
      return {status:"failed"};
    };
    turn.timer=setTimeout(()=>{if(grant.session)deactivateTurn(token);else revokeGrant(token)},Math.max(0,expiresAt-Date.now())).unref();
    grant.activeTurn=turn;
  }
  function issueGrant(body,{expiresAt=Date.now()+ttl}={}){
    const token=createGrant(body,false);
    activateTurn(token,{turnID:body.turn_id,serverCallbackToken:body.token,expiresAt});
    return token;
  }
  const issueSessionGrant=body=>createGrant(body,true);
  function setRedactor(token,clean){const grant=grants.get(token);if(active(grant))grant.activeTurn.clean=clean}
  // Derive CLI permissions from the issued grant, never from request-supplied names.
  function turnContext(token){
    const grant=grants.get(token);
    if(!active(grant))throw new Error("Inactive MCP turn");
    const turn=grant.activeTurn;
    return {committedCard:()=>turn.committedCard===true,mcpToolNames:allowedTools(grant.scope).map(tool=>tool.name),correlationID:turn.correlationID,
      webAllowed:["plain_chat","full"].includes(grant.scope.permission),
      // CLI service trust permits transport, not an action. For adapters
      // without native item events the bridge itself owns the request ID.
      async mcpReady(signal){
        const deadline=AbortSignal.any([signal,turn.controller.signal,AbortSignal.timeout(10000)]);
        await Promise.race([turn.ready.promise,new Promise((_,reject)=>{
          deadline.throwIfAborted();
          deadline.addEventListener("abort",()=>reject(new Error("Tools unavailable")),{once:true});
        })]);
      },
      onSecretInput(protect){turn.protectSecret=protect},
      sourcePending:()=>turn.sourcePending>0,
      onHandoffTimeout(expire){turn.expireHandoff=expire},
      requireReviews({mode,seconds},onExpired){
        if(!active(grant,turn))throw new Error("Invalid approval lease");
        turn.review={mode,seconds,onExpired};
      },
    };
  }
  const server=http.createServer(async(req,res)=>{
    const started=performance.now();
    let phase="admission",category,toolStatus,callbackStatus,correlationID;
    // Request IDs, method names, inputs and error strings are all untrusted.
    res.once("close",()=>log({event:"skiff_mcp",correlation_id:correlationID??randomUUID(),phase,
      class:!res.writableFinished?"disconnected":category??(res.statusCode>=400?"request_rejected":"ok"),
      http_status:res.headersSent?res.statusCode:undefined,tool_status:toolStatus,callback_status:callbackStatus,
      elapsed_ms:Math.round(performance.now()-started)}));
    if(req.url!=="/mcp"){json(res,404,{error:"not found"});return}
    const token=(req.headers.authorization||"").match(/^Bearer ([a-f0-9]{64})$/)?.[1];
    const grant=grants.get(token);
    if(!valid(grant)||!grant.session&&!active(grant)){json(res,401,{error:"invalid MCP capability"});return}
    const {scope,activeTurn:admittedTurn}=grant;
    correlationID=admittedTurn?.correlationID;
    const origin=req.headers.origin;
    if(origin&&origin!=="http://127.0.0.1:"+server.address().port){json(res,403,{error:"invalid origin"});return}
    if(req.method!=="POST"){res.writeHead(405,{Allow:"POST"});res.end();return}
    let request;
    try{request=await readRequest(req)}catch{json(res,400,rpcError(null,-32700,"Invalid JSON"));return}
    if(!valid(grant)||!grant.session&&!active(grant)){json(res,401,{error:"invalid MCP capability"});return}
    const {id,method,params}=request||{};
    phase=phases.has(method)?method:"unknown";
    if(request?.jsonrpc!=="2.0"||typeof method!=="string"){json(res,400,rpcError(id,-32600,"Invalid request"));return}
    if(method.startsWith("notifications/")&&id===undefined){res.writeHead(202);res.end();return}
    const respond=result=>json(res,200,rpcResult(id,result));
    if(method==="initialize"){
      const version=protocolVersions.has(params?.protocolVersion)?params.protocolVersion:"2025-03-26";
      return respond({protocolVersion:version,capabilities:{tools:{listChanged:false}},serverInfo:{name:"skiff",version:"1.0.0"}});
    }
    if(method==="ping")return respond({});
    if(method==="tools/list"){admittedTurn?.ready.resolve();return respond({tools:allowedTools(scope)})}
    if(method!=="tools/call"){category="unknown_method";json(res,200,rpcError(id,-32601,"Method not found"));return}
    const turn=admittedTurn;
    if(!active(grant,turn)){json(res,401,{error:"inactive MCP turn"});return}
    const rejectTool=(status,message,field)=>{
      if(tool==="memory")message=JSON.stringify({reason_code:status===403?"memory_forbidden":"invalid_memory_arguments",
        field:field??"op",expected:message,retryable:false});
      category=status===403?"tool_forbidden":"invalid_arguments";
      toolStatus=status;
      return respond(toolResult(message,true));
    };
    const tool=params?.name,input=params?.arguments??{};
    if(grant.pi){
      if(!["string","number"].includes(typeof id)||turn.requests.has(id)||turn.requests.size>=1024)
        return respond(toolResult("Duplicate or invalid request",true));
      turn.requests.add(id);
    }
    // Even rejected attempts may be present in native tool history.
    if(tool==="use_action"&&input.action==="secrets.save"&&typeof input.input?.value==="string"&&input.input.value)
      turn.protectSecret?.(input.input.value);
    if(tool==="use_action"&&["mcp_servers.create","mcp_servers.update"].includes(input.action)&&record(input.input?.headers))
      for(const value of Object.values(input.input.headers))if(typeof value==="string"&&value)
        turn.protectSecret?.(value.replace(/^(?:Bearer|Basic)\s+/i,""));
    const call=resolveCall(scope,tool,input);
    try{
      // A rejected save never reaches the vault callback. Send only a
      // turn-keyed match hint for the owner's already submitted message.
      if(tool==="use_action"&&input.action==="secrets.save"&&typeof input.input?.value==="string"&&
        grantedNames(scope).has("save_secret")&&(call.error||turn.review?.mode==="prompt")){
        const bytes=Buffer.from(input.input.value.trim());
        if(bytes.length>=6&&bytes.length<=32768){
          const mac=b=>createHmac("sha256",turn.serverCallbackToken).update(b).digest("hex");
          const tag={Prefix:mac(bytes.subarray(0,6)),Full:mac(bytes),Size:bytes.length};
          bytes.fill(0);
          turn.sourcePending=(turn.sourcePending??0)+1;
          const response=await fetch(callback+"/internal/tools/protect_secret_source",{
            method:"POST",redirect:"error",headers:{Authorization:"Bearer "+turn.serverCallbackToken,"Content-Type":"application/json"},
            body:JSON.stringify({tag}),signal:AbortSignal.any([turn.controller.signal,AbortSignal.timeout(5000)])
          });
          await response.body?.cancel();
          if(!response.ok)return rejectTool(403,"Source protection unavailable");
          turn.sourcePending--;
        }
      }
      if(call.error)return rejectTool(call.error,call.message,call.field);
      const {name,args,action}=call;
      if(authorize!==authorizeTool&&!await authorize({...grant,...scope,turnID:turn.turnID,serverCallbackToken:turn.serverCallbackToken,expiresAt:turn.expiresAt},tool,input))return rejectTool(403,"HTTP 403: Tool not permitted in this conversation");
      if(!active(grant,turn)){json(res,401,{error:"inactive MCP turn"});return}
      const headers={Authorization:"Bearer "+turn.serverCallbackToken,"Content-Type":"application/json"};
      if(call.discovery){
        const found=await findActions(scope,input.query,async(query,offset)=>{
          const response=await fetch(callback+"/internal/tools/list_mcp_actions",{
            method:"POST",redirect:"error",headers,body:JSON.stringify({query,offset}),
            signal:AbortSignal.any([turn.controller.signal,AbortSignal.timeout(5000)])
          });
          if(!response.ok)throw new Error("Discovery unavailable");
          return response.json();
        });
        if(!active(grant,turn)){json(res,401,{error:"inactive MCP turn"});return}
        return respond(toolResult(JSON.stringify(found)));
      }
      const clean=redactor([token,turn.serverCallbackToken,callback,...Object.entries(process.env)
        .filter(([key])=>/(?:SECRET|PASSWORD|TOKEN|_KEY|DATABASE_URL|^FILE_)/i.test(key)).map(([,value])=>value)],paths);
      const redact=(value,options)=>clean(turn.clean?turn.clean(value,options):value,options);
      if(durableText.includes(name)&&Object.values(args).flat().some(v=>typeof v==="string"&&
        (v.includes("<!-- skiff:")||redact(v,name==="create_pai"?{preserveProjectPaths:true}:{preserveEngineeringText:true})!==v)))
        return rejectTool(400,"HTTP 400: Never save credentials or private paths.");
      if(name==="export_secret_card"&&args.note&&redact(args.note,{preserveEngineeringText:true})!==args.note)
        return rejectTool(400,"Invalid note");
      // A grant may outlive a turn. Never throttle another turn or older work.
      const fresh=turn.dispatched;
      if(fresh&&["list_workers","inspect_worker_progress","list_project_tasks"].includes(name)&&action!=="tasks.read_report"){
        const target=args.activity??args.task_id??args.task_code;
        const match=target?fresh.find(d=>d.refs.includes(target)):fresh.at(-1);
        if(match&&match.queries++>0){
          category="async_handoff";toolStatus=202;
          return respond(match.receipt);
        }
      }
      const review=turn.review;
      const internal=internalAction(scope.workspaceWriteMode,action);
      const proofNeeded=(review?.mode==="prompt"&&!internal&&!execSafe.has(name))||action==="connectors.send"||action==="pais.create";
      if(proofNeeded){
        let proof;
        if(review){
          const item_digest=createHash("sha256").update(randomUUID()).digest("hex");
          const data=await turn.requestApproval({operation:"tool",target:"skiff",timeout_seconds:review.seconds,item_digest,...approvalBinding(call)});
          if(data.status==="allowed"&&data.approval_id)proof={approval_id:data.approval_id,item_digest};
          if(data.status==="expired")return expired();
          if(data.status==="denied")return rejectTool(403,"HTTP 403: Approval denied");
        }
        function expired(){
          expireApproval(token,grant,turn);
          category="approval_expired";toolStatus=409;
          return respond(toolResult("HTTP 409: APPROVAL_EXPIRED",true));
        }
        if(!proof||!active(grant,turn))return rejectTool(403,"HTTP 403: Approval absent or expired");
        headers["X-Skiff-Approval"]=proof.approval_id;
        headers["X-Skiff-Item"]=proof.item_digest;
      }
      if(["send_to_bot","dispatch_worker","create_project_task","ask_project_task","export_secret_card","create_pai","create_skill","create_mcp_server","reference_files","propose_transfer","publish_artifact","trigger_update"].includes(name)){
        // Core scopes this typed RPC identity to its trusted source message.
        if(!(typeof id==="string"&&id.length>0&&id.length<=256)&&!Number.isSafeInteger(id))
          return rejectTool(400,"HTTP 400: Missing tool operation ID");
        headers["X-Skiff-Tool-Operation"]=createHash("sha256").update(JSON.stringify(id)).digest("hex");
      }
      const response=await fetch(callback+"/internal/tools/use_action",{
        method:"POST",redirect:"error",headers,
        body:JSON.stringify({action,input:args}),signal:AbortSignal.any([turn.controller.signal,AbortSignal.timeout(name==="call_mcp_tool"?65000:30000)])
      });
      callbackStatus=response.status;
      const workbench=response.ok&&preserveOwnerProjectPaths(scope);
      const preserveMemory=response.ok&&name==="read_memory_index"&&privateMemory(scope)&&
        (workbench||scope.permission==="memory_upkeep"||scope.permission==="full");
      const preserveTaskPaths=workbench&&["cards.send","cards.finish","projects.list","projects.create","projects.update",
        "tasks.list","tasks.create","tasks.update","tasks.read_report"].includes(action);
      const result=await responseText(response,redact,preserveTaskPaths,workbench&&name==="search_workspace",preserveMemory,name==="call_mcp_tool",name==="dispatch_worker");
      const closedSchedule=scope.rootOrigin==="schedule"&&action==="tasks.update"&&args.status==="done";
      if(response.ok&&!result.isError&&(closedSchedule||["ask_project_task","send_to_bot","dispatch_worker","reply_collaboration","export_secret_card","reference_files","propose_transfer","publish_artifact","trigger_update"].includes(name)))turn.committedCard=true;
      if(name==="dispatch_worker"&&response.status===202&&!result.isError){
        const data=JSON.parse(result.content[0].text.replace(/^HTTP 202: /,""));
        if(data.accepted===true && data.activity){
          (turn.dispatched??=[]).push({refs:[args.task_id,args.task_code,data.task_id,data.activity].filter(Boolean),queries:0,receipt:result});
          // First commit wins. Approval waits retain only their original lease.
          const expire=()=>{
            if(!active(grant,turn))return;
            if(turn.pendingReviews||turn.expireHandoff?.()===false)turn.handoffTimer=setTimeout(expire,250).unref();
          };
          turn.handoffTimer??=setTimeout(expire,handoffMs).unref();
        }
      }
      if(action==="memory"){
        try{
          const data=JSON.parse(result.content[0].text.replace(/^HTTP \d+: /,""));
          if(!response.ok)result.content[0].text=JSON.stringify({status:response.status===409?"conflict":"rejected",
            reason_code:data.reason_code??({400:"invalid_memory_arguments",403:"memory_forbidden",409:"memory_conflict"}[response.status]??"memory_unavailable"),
            field:data.field??(response.status===409?"rev":"text"),expected:data.expected??data.error,retryable:response.status>=500,
            error:data.error,rev:data.current_revision});
          else if(name==="save_memory")result.content[0].text=JSON.stringify({status:data.status,id:data.id,rev:data.rev,reason:data.status==="rejected"?data.summary:undefined});
          else {
            const rows=data.entries;
            result.content[0].text=JSON.stringify(rows?{entries:rows.map(r=>({id:r.entry_id,rev:r.revision,text:r.body,locked:r.owner_locked||undefined})),next_offset:data.next_offset,projects:data.projects}:data);
          }
        }catch{/* Preserve transport errors. */}
      }
      if(!active(grant,turn)){json(res,401,{error:"invalid MCP capability"});return}
      category=!response.ok?"callback_http_error":!result.isError?"ok":name==="call_mcp_tool"?"remote_error":"result_too_large";
      toolStatus=response.status;
      return respond(result);
    }catch(error){
      if(!active(grant,turn)){json(res,401,{error:"invalid MCP capability"});return}
      category=error?.name==="TimeoutError"?"callback_timeout":"tool_unavailable";
      toolStatus=503;
      return respond(toolResult("HTTP 503: PaiCo tool unavailable",true));
    }
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");server.unref();
  return {
    url:"http://127.0.0.1:"+server.address().port+"/mcp",issueGrant,issueSessionGrant,activateTurn,deactivateTurn,revokeGrant,setRedactor,
    turnContext,
    close:async()=>{for(const token of grants.keys())revokeGrant(token);await new Promise(resolve=>{server.close(resolve);server.closeAllConnections()})},
  };
}
