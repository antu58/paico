import http from "node:http";
import { once } from "node:events";
import { createHash, randomBytes, randomUUID } from "node:crypto";
import { redactor } from "./cloud-agents.mjs";
import { conversationScope, privateMemory } from "./bot-context.mjs";

// Each action names one fixed Core endpoint and only the fields it accepts.
// Core independently validates inputs and authorizes the operation in its transaction.
const S={type:"string"}, B={type:"boolean"};
const text=(minLength,maxLength)=>({type:"string",...(minLength?{minLength}:{}),...(maxLength?{maxLength}:{})});
const choice=(...values)=>({type:"string",enum:values});
const object=(properties,required=[])=>({type:"object",properties,required,additionalProperties:false});
const fields=(strings="",extra={})=>({...Object.fromEntries(strings.split(" ").filter(Boolean).map(k=>[k,S])),...extra});
const op=(backend,strings="",extra={},required=[])=>({backend,properties:fields(strings,extra),required});
const target="target_session_id target_worker_id target_task_id";
const memoryRead=["list_memory_topics","read_memory_topic"];
const memoryMutations=["save_memory","remember_fact","forget_fact","demote_fact"];
const scheduleTiming={cron_expr:text(0,256),interval_seconds:{type:"integer",minimum:1},run_at:S,timezone:S,schedule_kind:choice("cron","interval","once"),content:text(1,4000)};
const scope=choice("bot","worker","both");
const events={event_type:choice("device.joined","device.offline","device.online"),filters:object({device_types:{type:"array",items:choice("desktop","server","ios","android","cloud")},node_ids:{type:"array",items:S}}),instruction:text(0,4000),enabled:B};
const domains={
  memory:["save returns save_id and status. queued means pending review. Only saved confirms a write.",{
    list_topics:op("list_memory_topics"),read_topic:op("read_memory_topic","topic",{},["topic"]),
    save:op("save_memory","",{save_action:{...choice("remember","update","forget"),default:"remember"},note:text(1,400),topic:{type:"string",pattern:"^[a-z0-9][a-z0-9_-]{0,47}$"}},["note"]),
    remember:op("remember_fact","fact topic detail save_id",{replace_topic:B},["fact"]),
    demote:op("demote_fact","fact topic save_id",{facts:{type:"array",items:S,minItems:1},keep_pointer:B},["topic"]),
    forget:op("forget_fact","fact replacement topic save_id",{delete_topic:B,archive_to:choice("archive")}),
  }],
  devices:["Find devices and their engines; identify devices by name or alias.",{
    list:op("lookup_nodes","project_id",{online_only:B}),list_agents:op("list_agents"),
    rename:op("rename_device","node_id alias",{},["node_id","alias"]),set_defaults:op("set_device_defaults","node_id default_worker_engine engine model thinking",{},["node_id"]),
    disable_agent:op("disable_device_agent","node_id engine",{},["node_id","engine"]),
  }],
  device_tasks:["Dispatch with task_id or task_code; inspect live progress.",{
    dispatch:op("dispatch_worker","task project_code project_id task_title task_description task_id task_code node_id engine local_path",{},["task"]),
    list:op("list_workers","session_id worker_id",{active_only:B}),inspect:op("inspect_worker_progress","worker_id",{},["worker_id"]),cancel:op("cancel_worker","worker_id",{},["worker_id"]),
  }],
  projects:["Find shared projects, propose joining or leaving for owner confirmation, or append new locations with append_context_note.",{
    list:op("lookup_projects","query code"),list_nodes:op("list_project_node_relations","project_code",{},["project_code"]),
    create:op("create_project","name description context_note group_code relation_description",{link_self:B},["name"]),
    update:op("update_project","code project_id name description context_note relation_description",{append_context_note:B}),
    propose_relation:op("propose_project_relation","code name description context_note relation_description",{relation_action:choice("link_existing","create_and_link","unlink"),remember_skipped_location:B},["relation_action"]),
    create_group:op("create_project_group","name description context_note",{},["name"]),move_to_group:op("move_project_to_group","project_code group_code",{},["project_code"]),
    set_node_note:op("update_project_node_relation","project_code node_id relation_description",{},["project_code","node_id","relation_description"]),
  }],
  project_tasks:["Permanent code T-001. Create planned to queue or doing (default) to work. Update by task_code or task_id. List active by default; all includes history.",{
    list:op("list_project_tasks","project_code project_id bot_id session_id task_id task_code",{status:{...choice("","active","planned","in_progress","all","done","canceled"),default:"active"},current_session_only:B}),
    create:op("create_project_task","project_code title description summary",{status:choice("planned","doing")},["title"]),
    update:op("update_project_task","task_id task_code title description summary project_code",{unlink_project:B,status:choice("planned","todo","doing","needs-you","blocked","done","canceled")}),
  }],
  pais:["Find Pais by role or project, or manage your profile. Only Ella can create a Pai.",{
    list:op("lookup_bots","query role",{scope:choice("project","project_group","global")}),
    update_self:op("update_self_profile","persona avatar",{name:text(1,60),summary:text(0,120)}),
    create:op("create_pai","persona avatar role_type project_id",{name:text(1,60),summary:text(1,120)},["name","summary","persona"]),
  }],
  collaborations:["Ask or delegate (task_id or task_code), forward or track.",{
    send:op("send_to_bot","to_bot_id title body project_code depends_on_id collaboration_id task_id task_code "+target,{kind:choice("ask","delegate"),expect_reply:B},["kind","title","body"]),
    forward:op("forward_to_session",target+" project_code message summary"),
    list:op("list_collaborations","project_code collaboration_id",{direction:choice("sent","received","all"),active_only:B}),
    cancel:op("cancel_collaboration","collaboration_id",{},["collaboration_id"]),reply:op("reply_collaboration","collaboration_id summary",{status:choice("completed","failed")},["collaboration_id","status","summary"]),
    progress:op("update_collaboration_progress","collaboration_id",{progress_note:text(1,240)},["collaboration_id","progress_note"]),
  }],
  schedules:["List reminders and scheduled work; run_at is a future RFC3339 timestamp.",{
    list:op("list_schedules","executor_bot_id",{include_completed:B}),create:op("create_schedule","executor_bot_id executor_bot_name",scheduleTiming,["schedule_kind","content"]),
    update:op("update_schedule","schedule_id",{...scheduleTiming,enabled:B},["schedule_id"]),delete:op("delete_schedule","schedule_id",{},["schedule_id"]),
  }],
  event_subscriptions:["Manage subscriptions to device events.",{
    list:op("list_event_subscriptions"),create:op("create_event_subscription","",events,["event_type"]),update:op("update_event_subscription","subscription_id",events,["subscription_id"]),delete:op("delete_event_subscription","subscription_id",{},["subscription_id"]),
  }],
  skills:["Find, mount or manage skills in the owner's library.",{
    list_mounted:op("list_skills"),list_recommended:op("list_recommended_skills","query"),list_library:op("list_skill_library","query"),
    mount:op("mount_skill","skill_id",{},["skill_id"]),unmount:op("unmount_skill","skill_id",{},["skill_id"]),
    install_recommended:op("install_recommended_skill","recommended_skill_id slug name",{scope,mount_self:B}),
    create:op("create_skill","name description content",{scope},["name","content"]),update:op("update_skill","skill_id name description content",{scope},["skill_id"]),delete:op("delete_skill","skill_id",{},["skill_id"]),
  }],
  sessions:["Rename or close your conversation.",{rename:op("rename_session","session_id title",{},["title"]),close:op("close_session","session_id")}],
  connectors:["List enabled destinations or send an owner-requested message.",{list:op("list_connectors"),send:op("send_connector_message","connector_id session_id",{text:text(1,8000)},["connector_id","text"])}],
};
const singles={
  search_workspace:["Search redacted workspace messages, conversations and projects.",op("search_workspace","bot_id",{query:text(1,200),scope:choice("all","messages","sessions","projects"),limit:{type:"integer",minimum:1,maximum:10}},["query"])],
  webhook_needs_attention:["Flag this webhook conversation for owner review.",op("webhook_needs_attention")],
  update_session_title:["Refine the title of an eligible source conversation.",op("update_session_title","session_id",{title:text(1,60)},["session_id","title"])],
  update_item:["Update an authorized item.",op("update_item","item_id decision",{status:choice("todo","doing","needs-you","done","blocked")},["item_id","status"])],
};

// Use the same allow-list for discovery and invocation. Hints can narrow
// actions, never turn an external or background source into owner authority.
function permitted(g){
  const plain=g.permission==="plain_chat", full=g.permission==="full", ro=g.permission==="read_only";
  const webhook=["analyze_only","auto_dispatch"].includes(g.webhookPermission);
  const internal=!g.external&&!g.im&&!g.project&&!g.webhookPermission;
  const owner=g.rootOrigin==="owner_workbench"&&internal&&(plain||full);
  const direct=owner&&g.workspaceWriteMode==="direct"&&!g.background;
  const self=owner&&g.workspaceWriteMode==="self_skills";
  const ownerChat=plain&&!g.external&&!g.project&&!g.webhookPermission;
  const imChat=plain&&g.external&&g.im&&!g.project&&!g.webhookPermission;
  const received=g.hasReceivedCollaborations===true||(g.hasReceivedCollaborations===undefined&&self);
  const result=new Set(),add=(...names)=>names.forEach(x=>result.add(x));
  if(g.permission==="memory_upkeep"&&privateMemory(g)){
    add(...memoryRead,"remember_fact");if(!g.memoryAppendOnly)add("forget_fact","demote_fact");if(!g.memoryAppendOnly&&g.sessionTitleWrite)add("update_session_title");
  }
  if(plain||ro||full){
    if(privateMemory(g))add(...memoryRead);
    add("lookup_bots","lookup_projects","list_skills","list_recommended_skills");
    if(!webhook){
      if(!ro)add("lookup_nodes","dispatch_worker");
      if(ro||plain&&!imChat)add("list_schedules");
      if(full)add("update_item","list_agents");
      if(full||ro||ownerChat||imChat)add("list_project_tasks");
      if(ownerChat||imChat){
        add("forward_to_session","send_to_bot","list_collaborations","cancel_collaboration","list_workers","inspect_worker_progress","cancel_worker");
        if(ownerChat&&received)add("reply_collaboration","update_collaboration_progress");
        if(g.hasConnectors===true||g.im===true)add("list_connectors","send_connector_message");
      }
      if(plain&&privateMemory(g)&&!g.searchRestricted)add("search_workspace");
      if(internal&&!ro)add("list_event_subscriptions");
    }else{
      if(!ro)add("webhook_needs_attention");
      if(ro||full||plain&&!g.project)add("list_project_tasks");
      if(g.webhookPermission==="auto_dispatch"&&!ro){
        add("lookup_nodes","dispatch_worker");
        if(plain&&!g.project)add("forward_to_session","send_to_bot");
      }
    }
    if(plain&&owner&&g.workspaceWriteMode==="direct"&&g.background&&g.ownerWorkerMemorySave)add("save_memory");
    if(direct||self)add("list_skill_library","list_project_node_relations","mount_skill","unmount_skill");
    if(owner&&plain&&g.taskWriteAllowed)add("create_project_task","update_project_task");
    if(direct){
      add("rename_device","set_device_defaults","disable_device_agent","create_project","update_project","propose_project_relation","create_project_group","move_project_to_group","update_project_node_relation","update_self_profile","create_event_subscription","update_event_subscription","delete_event_subscription","install_recommended_skill","create_skill","update_skill","delete_skill","rename_session","close_session");
      if(g.isSecretary===true)add("create_pai");
      if(plain)add("create_schedule","update_schedule","delete_schedule");
      if(plain&&privateMemory(g)&&g.ownerMemoryWrite&&!g.searchRestricted)add("save_memory");
    }
  }
  if(g.memoryOnly){
    const scoped=new Set([...memoryRead,...memoryMutations,"create_pai","lookup_nodes","update_session_title","list_event_subscriptions","create_event_subscription","update_event_subscription","delete_event_subscription"]);
    for(const name of result)if(!scoped.has(name))result.delete(name);
  }
  return result;
}

// Different actions may accept different values for a shared field (status,
// topic, summary). Advertise their union; Core validates the selected action.
function mergeField(old,field){
  if(!old||JSON.stringify(old)===JSON.stringify(field))return field;
  if(old.enum&&field.enum)return choice(...new Set([...old.enum,...field.enum]));
  return {type:field.type};
}
export function allowedTools(grant){
  const names=permitted(grant),tools=[];
  for(const [name,[description,routes]] of Object.entries(domains)){
    const actions=Object.entries(routes).filter(([,op])=>names.has(op.backend));
    if(!actions.length)continue;
    const properties={action:choice(...actions.map(([a])=>a))};
    for(const [,op] of actions)for(const [key,field] of Object.entries(op.properties))properties[key]=mergeField(properties[key],field);
    if(properties.task_code)properties.task_code={type:"string",pattern:"^[Tt]-[0-9]+$"};
    if(name==="memory"&&grant.memoryAppendOnly)delete properties.replace_topic;
    const shared=actions[0][1].required.filter(key=>actions.every(([,op])=>op.required.includes(key)));
    // Make required arguments discoverable even when other actions don't use them.
    const calls=actions.filter(([,op])=>op.required.some(key=>!shared.includes(key)))
      .map(([action,op])=>action+"("+op.required.join(",")+")");
    const help=name!=="memory"?description:grant.permission==="memory_upkeep"?
      "Verify owner evidence. Include the matching save_id on each requested change.":names.has("save_memory")?description:"Read private notes.";
    tools.push({name,description:calls.length?help+" Required: "+calls.join("; ")+".":help,inputSchema:object(properties,["action",...shared])});
  }
  for(const [name,[description,op]] of Object.entries(singles))if(names.has(name))tools.push({name,description,inputSchema:object(op.properties,op.required)});
  return tools;
}
function resolveCall(grant,name,args){
  if(typeof name!=="string"||!args||typeof args!=="object"||Array.isArray(args))return {error:400,message:"HTTP 400: Invalid tool arguments"};
  const names=permitted(grant);
  const grouped=Object.hasOwn(domains,name);
  if(grouped){
    const routes=domains[name][1];
    const allowedActions=Object.entries(routes).filter(([,route])=>names.has(route.backend)).map(([a])=>a);
    if(!allowedActions.length)return {error:403,message:"HTTP 403: Tool not permitted in this conversation"};
    if(typeof args.action!=="string"||!args.action)
      return {error:400,message:`HTTP 400: Missing required parameter "action" for "${name}". Allowed actions: ${allowedActions.join(", ")}`};
    const op=Object.hasOwn(routes,args.action)&&routes[args.action];
    if(!op)
      return {error:400,message:`HTTP 400: Unknown action "${args.action}" for "${name}". Allowed actions: ${allowedActions.join(", ")}`};
    if(!names.has(op.backend))
      return {error:403,message:"HTTP 403: Tool not permitted in this conversation"};
    const data={};
    for(const [key,value] of Object.entries(args)){
      if(key==="action")continue;
      if(grant.memoryAppendOnly&&key==="replace_topic")return {error:403,message:"HTTP 403: Device evidence may only append facts"};
      if(!Object.hasOwn(op.properties,key)){
        const allowedKeys=Object.keys(op.properties);
        return {error:400,message:`HTTP 400: Unexpected parameter "${key}" for "${name}" (action="${args.action}").${allowedKeys.length?" Allowed parameters: "+allowedKeys.join(", "):" This action takes no extra parameters."}`};
      }
      data[key==="relation_action"||key==="save_action"?"action":key]=value;
    }
    return {name:op.backend,args:data};
  }
  const op=Object.hasOwn(singles,name)&&singles[name][1];
  if(!op||!names.has(op.backend))return {error:403,message:"HTTP 403: Tool not permitted in this conversation"};
  const data={};
  for(const [key,value] of Object.entries(args)){
    if(!Object.hasOwn(op.properties,key)){
      const allowedKeys=Object.keys(op.properties);
      return {error:400,message:`HTTP 400: Unexpected parameter "${key}" for "${name}".${allowedKeys.length?" Allowed parameters: "+allowedKeys.join(", "):""}`};
    }
    data[key]=value;
  }
  return {name:op.backend,args:data};
}
export function authorizeTool(grant,name,args){return !resolveCall(grant,name,args).error}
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
async function responseText(response,clean,preserveProjectPaths=false,searchResponse=false,preserveEngineeringText=false,preserveTaskPaths=false){
  const chunks=[];let bytes=0,truncated=false;
  if(response.body)for await(const chunk of response.body){
    const remaining=maxResponse-bytes;
    chunks.push(Buffer.from(chunk.subarray(0,remaining)));bytes+=Math.min(chunk.length,remaining);
    if(chunk.length>remaining){truncated=true;break}
  }
  let content=Buffer.concat(chunks).toString("utf8");
  try{
    const parsed=JSON.parse(content);
    // The runtime may additionally redact its own secrets or paths from
    // server-sanitized fields. Never leave stale offsets on altered strings.
    if(searchResponse)for(const [group,field] of [["messages","snippet"],["sessions","title"],["projects","snippet"]]){
      for(const item of parsed?.[group]??[])if(typeof item[field]==="string"&&clean(item[field],{preserveProjectPaths:true})!==item[field])item.highlights=[];
    }
    content=JSON.stringify(parsed,(key,value)=>
      /^(?:authorization|password|secret|token|(?:access|refresh|id)[_-]?token|api[_-]?key)$/i.test(key)?"[redacted]":
        typeof value==="string"?clean(value,{preserveProjectPaths:searchResponse||preserveTaskPaths||preserveProjectPaths&&key==="context_note",preserveEngineeringText}):value);
  }catch{content=clean(content)}
  return "HTTP "+response.status+": "+content+(truncated?"\n[result truncated]":"");
}

const phases=new Set(["initialize","notifications/initialized","ping","tools/list","tools/call"]);
export async function startSkiffMCP({callback=process.env.SKIFF_CALLBACK_URL,ttl=10*60*1000,authorize=authorizeTool,paths=[],log=record=>console.error(JSON.stringify(record))}={}){
  const grants=new Map();
  const valid=grant=>!!grant&&!grant.revoked;
  const active=(grant,turn=grant?.activeTurn)=>valid(grant)&&!!turn&&grant.activeTurn===turn&&Date.now()<turn.expiresAt;
  function deactivateTurn(token){
    const grant=grants.get(token),turn=grant?.activeTurn;
    if(turn){
      grant.activeTurn=null;clearTimeout(turn.timer);turn.controller.abort();
    }
  }
  function revokeGrant(token){
    const grant=grants.get(token);
    if(grant){deactivateTurn(token);grant.revoked=true;grants.delete(token)}
  }
  function createGrant(body,session){
    const token=randomBytes(32).toString("hex");
    const grant={
      userID:body.user_id,botID:body.bot_id,sessionKey:body.session_key,
      ...conversationScope(body),isSecretary:body.is_secretary===true,
      hasConnectors:body.has_connectors===true,hasReceivedCollaborations:body.has_received_collaborations,
      memoryOnly:body.engine==="zcode",memoryAppendOnly:body.memory_append_only===true,sessionTitleWrite:body.session_title_write===true,ownerMemoryWrite:body.owner_memory_write===true,ownerWorkerMemorySave:body.owner_worker_memory_save===true,searchRestricted:body.search_restricted===true,taskWriteAllowed:body.task_write_allowed===true,session,revoked:false,activeTurn:null,
    };
    grants.set(token,grant);
    return token;
  }
  function activateTurn(token,{turnID,serverCallbackToken,expiresAt=Date.now()+ttl}){
    const grant=grants.get(token);
    if(!valid(grant)||grant.activeTurn)throw new Error("Invalid MCP turn lease");
    const turn={turnID,serverCallbackToken,expiresAt,controller:new AbortController(),correlationID:randomUUID()};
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
    return {mcpToolNames:allowedTools(grant).map(tool=>tool.name),correlationID:grant.activeTurn.correlationID};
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
    const admittedTurn=grant.activeTurn;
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
    if(method==="tools/list")return respond({tools:allowedTools(grant)});
    if(method!=="tools/call"){category="unknown_method";json(res,200,rpcError(id,-32601,"Method not found"));return}
    const turn=admittedTurn;
    if(!active(grant,turn)){json(res,401,{error:"inactive MCP turn"});return}
    const rejectTool=(status,message)=>{
      category=status===403?"tool_forbidden":"invalid_arguments";
      toolStatus=status;
      return respond(toolResult(message,true));
    };
    const tool=params?.name,input=params?.arguments??{};
    const call=resolveCall(grant,tool,input);
    if(call.error)return rejectTool(call.error,call.message);
    try{
      const {name,args}=call;
      if(authorize!==authorizeTool&&!await authorize({...grant,turnID:turn.turnID,serverCallbackToken:turn.serverCallbackToken,expiresAt:turn.expiresAt},tool,input))return rejectTool(403,"HTTP 403: Tool not permitted in this conversation");
      if(!active(grant,turn)){json(res,401,{error:"inactive MCP turn"});return}
      const clean=redactor([token,turn.serverCallbackToken,callback,...Object.entries(process.env)
        .filter(([key])=>/(?:SECRET|PASSWORD|TOKEN|_KEY|DATABASE_URL|^FILE_)/i.test(key)).map(([,value])=>value)],paths);
      const redact=(value,options)=>clean(turn.clean?turn.clean(value,options):value,options);
      if(memoryMutations.includes(name)&&Object.values(args).flat().some(v=>typeof v==="string"&&(v.includes("<!-- skiff:")||redact(v,{preserveEngineeringText:true})!==v)))
        return rejectTool(400,"HTTP 400: 请勿保存凭据或私密路径");
      const headers={Authorization:"Bearer "+turn.serverCallbackToken,"Content-Type":"application/json"};
      if(["send_to_bot","forward_to_session","dispatch_worker","create_project_task"].includes(name)){
        // Core scopes this typed RPC identity to its trusted source message.
        if(!(typeof id==="string"&&id.length>0&&id.length<=256)&&!Number.isSafeInteger(id))
          return rejectTool(400,"HTTP 400: Missing tool operation ID");
        headers["X-Skiff-Tool-Operation"]=createHash("sha256").update(JSON.stringify(id)).digest("hex");
      }
      const response=await fetch(callback+"/internal/tools/"+name,{
        method:"POST",redirect:"error",headers,
        body:JSON.stringify(args),signal:AbortSignal.any([turn.controller.signal,AbortSignal.timeout(30000)])
      });
      callbackStatus=response.status;
      const preserveProjectPaths=response.ok&&grant.permission==="plain_chat"&&!grant.external&&!grant.project&&!grant.webhookPermission&&
        ["lookup_projects","create_project","update_project","propose_project_relation"].includes(name);
      const preserveMemory=response.ok&&memoryRead.includes(name)&&privateMemory(grant);
      const preserveTaskPaths=response.ok&&(name==="inspect_worker_progress"||
        grant.permission==="plain_chat"&&grant.rootOrigin==="owner_workbench"&&!grant.external&&!grant.im&&!grant.project&&!grant.webhookPermission&&
        ["list_project_tasks","list_workers","list_collaborations"].includes(name));
      const text=await responseText(response,redact,preserveProjectPaths,name==="search_workspace",preserveMemory,preserveTaskPaths);
      if(!active(grant,turn)){json(res,401,{error:"invalid MCP capability"});return}
      category=response.ok?"ok":"callback_http_error";
      toolStatus=response.status;
      return respond(toolResult(text,!response.ok));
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
