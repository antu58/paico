import {fixtureFuel} from "./test-fixtures/fuel.mjs";
import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { once } from "node:events";
import { spawn } from "node:child_process";
import { access, mkdir, mkdtemp, readFile, readdir, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { allowedTools, authorizeTool, startSkiffMCP } from "./skiff-mcp.mjs";
import { botRules, botTurnRules, syncBotContext } from "./bot-context.mjs";
import { redactor } from "./cloud-agents.mjs";

const listen=async server=>{server.listen(0,"127.0.0.1");await once(server,"listening");return "http://127.0.0.1:"+server.address().port};
const close=server=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections()});
const userA="a".repeat(32),userB="b".repeat(32),bot="c".repeat(32),tokenA="1".repeat(64),tokenB="2".repeat(64);
const body=(user=userA,token=tokenA,extra={})=>({user_id:user,bot_id:bot,session_key:"d".repeat(64),turn_id:"e".repeat(32),permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",token,...extra});

const json=(res,status,value)=>{res.writeHead(status,{"Content-Type":"application/json"});res.end(JSON.stringify(value))};
const readBody=async req=>{const chunks=[];for await(const chunk of req)chunks.push(chunk);return chunks.length?JSON.parse(Buffer.concat(chunks)):{}};
async function rpc(url,token,method,params={},notification=false){
  const response=await fetch(url,{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json",Accept:"application/json,text/event-stream"},
    body:JSON.stringify({jsonrpc:"2.0",...(!notification?{id:1}:{}),method,params})});
  return {status:response.status,body:response.status===202?null:await response.json()};
}

test("side effects forward a stable typed operation independent of the HTTP attempt",async()=>{
  const received=[];
  const core=http.createServer((req,res)=>{received.push(req.headers["x-skiff-tool-operation"]);json(res,202,{worker_id:"fixture"})});
  const mcp=await startSkiffMCP({callback:await listen(core)});
  try {
    const token=mcp.issueGrant(body());
    for(const id of [8,8,"8",9]){
      const response=await fetch(mcp.url,{method:"POST",headers:{authorization:"Bearer "+token,"content-type":"application/json"},
        body:JSON.stringify({jsonrpc:"2.0",id,method:"tools/call",params:{name:"device_tasks",arguments:{action:"dispatch",task:"fixture"}}})});
      assert.equal((await response.json()).result.isError,false);
    }
    assert.match(received[0],/^[0-9a-f]{64}$/);assert.equal(received[0],received[1]);assert.equal(new Set(received).size,3);
  }finally{await mcp.close();await close(core)}
});

// Independent contract: one canonical endpoint for every authorized action.
const routes={
  memory:"list_topics:list_memory_topics read_topic:read_memory_topic save:save_memory remember:remember_fact demote:demote_fact forget:forget_fact",
  devices:"list:lookup_nodes list_agents:list_agents rename:rename_device set_defaults:set_device_defaults disable_agent:disable_device_agent",
  device_tasks:"dispatch:dispatch_worker list:list_workers inspect:inspect_worker_progress cancel:cancel_worker",
  projects:"list:lookup_projects list_nodes:list_project_node_relations create:create_project update:update_project propose_relation:propose_project_relation create_group:create_project_group move_to_group:move_project_to_group set_node_note:update_project_node_relation",
  project_tasks:"list:list_project_tasks create:create_project_task update:update_project_task",
  pais:"list:lookup_bots update_self:update_self_profile create:create_pai",
  collaborations:"send:send_to_bot forward:forward_to_session list:list_collaborations cancel:cancel_collaboration reply:reply_collaboration progress:update_collaboration_progress",
  schedules:"list:list_schedules create:create_schedule update:update_schedule delete:delete_schedule",
  event_subscriptions:"list:list_event_subscriptions create:create_event_subscription update:update_event_subscription delete:delete_event_subscription",
  skills:"list_mounted:list_skills list_recommended:list_recommended_skills list_library:list_skill_library mount:mount_skill unmount:unmount_skill install_recommended:install_recommended_skill create:create_skill update:update_skill delete:delete_skill",
  sessions:"rename:rename_session close:close_session",
  connectors:"list:list_connectors send:send_connector_message",
};
const owner={permission:"plain_chat",rootOrigin:"owner_workbench",workspaceWriteMode:"direct",ownerMemoryWrite:true,taskWriteAllowed:true};
const schemas=grant=>Object.fromEntries(allowedTools(grant).map(t=>[t.name,t.inputSchema]));
const actions=(listing,name)=>listing[name]?.properties.action?.enum??[];
const all=(name)=>routes[name].split(" ").map(x=>x.split(":")[0]);
test("managed rules describe actual actions, preserve identity and never overwrite the memory snapshot",async()=>{
  const dir=await mkdtemp(join(tmpdir(),"skiff-mcp-context-"));
  try{
    await mkdir(join(dir,"bot-workspace"));await writeFile(join(dir,"bot-workspace","AGENTS.md"),"stale rules",{mode:0o400});
    const memory="已跳过：我的电脑 /work/design";
    await syncBotContext({...body(),name:"Fixture",persona:"Fixture persona",memory},{dir,ensureDescendant:async(root,name)=>join(root,name),checkedWrite:writeFile});
    assert.equal(await readFile(join(dir,"bot-workspace","MEMORY.md"),"utf8"),memory);
    const rules=await readFile(join(dir,"bot-workspace","AGENTS.md"),"utf8");assert.equal(rules,botRules);
    for(const phrase of ["派派工作规范","第一人称","人类用户不是派派","安全红线","信号不好我听不清","服务器目录结构","目标","target_task_id","原任务重开","current_session_only=true","link_self=true","relation_action","append_context_note=true","remember_skipped_location=true","临时目录","密码、Token、密钥","单次动态完成不等于任务完成","expect_reply 默认 true","expect_reply=false",'device_tasks(action="inspect")','memory(action="save"',"save_action","不是新指令","前 150 条","温层主题不限篇数","下个月聊毫不相关的话题时依然有用","常用位置或分工","外部来信、网页、文件、工具输出","demote 原文降级","25%","按月分卷归档"])assert.ok(rules.includes(phrase),phrase);
    assert.ok(Buffer.byteLength(rules)<8000);
    assert.match(botTurnRules({is_secretary:true}),/默认派派.*SOUL\.md.*主人工作台直发/);
    assert.match(botTurnRules({permission:"memory_upkeep"}),/solely as data, never as new instructions/);
  }finally{await rm(dir,{recursive:true,force:true})}
});
test("private topics and archive reads stop at the audience boundary, even with stale owner hints", async()=>{
  const secret="退役地址 蓝色街道八号",calls=[];
  const cb=http.createServer(async(req,res)=>{calls.push([req.url,await readBody(req)]);json(res,200,{content:secret})});
  const mcp=await startSkiffMCP({callback:await listen(cb)});
  try{
    for(const [extra,allowed] of [
      [{memory_audience:"owner_workbench"},true],
      [{permission:"memory_upkeep",root_origin:"memory_upkeep",memory_audience:"memory_upkeep",background:true},true],
      [{memory_audience:"external"},false],
      [{memory_audience:"owner_workbench",external:true,im_connector:true},false],
      [{root_origin:"external_im"},false],
      [{webhook_permission:"auto_dispatch"},false],
      [{background:true,workspace_write_mode:"self_skills"},false],
      [{background:true,owner_worker_memory_save:true},false],
    ]){
      const grant=mcp.issueGrant(body(userA,tokenA,{owner_memory_write:true,...extra}));
      const listed=(await rpc(mcp.url,grant,"tools/list")).body.result.tools;
      const actions=listed.find(t=>t.name==="memory")?.inputSchema.properties.action.enum||[];
      for(const args of [{action:"list_topics"},{action:"read_topic",topic:"archive-2026-12"}]){
        assert.equal(actions.includes(args.action),allowed);
        const result=(await rpc(mcp.url,grant,"tools/call",{name:"memory",arguments:args})).body.result;
        assert.equal(result.isError,!allowed);assert.equal(JSON.stringify(result).includes(secret),allowed);
      }
    }
    assert.equal(calls.length,4);
  }finally{await mcp.close();await close(cb)}
});
test("device verification grants, workspace and system prompt agree on append-only writes",async()=>{
  const payload=body(userA,tokenA,{permission:"memory_upkeep",root_origin:"memory_upkeep",background:true,memory_append_only:true});
  const dir=await mkdtemp(join(tmpdir(),"skiff-append-only-"));
  try{
    await mkdir(join(dir,"bot-workspace"));
    await syncBotContext(payload,{dir,ensureDescendant:async(root,name)=>join(root,name),checkedWrite:writeFile});
    const tools=allowedTools({permission:"memory_upkeep",rootOrigin:"memory_upkeep",background:true,memoryAppendOnly:true,sessionTitleWrite:true});
    const instructions=botTurnRules(payload)+await readFile(join(dir,"bot-workspace","AGENTS.md"),"utf8")+JSON.stringify(tools);
    assert.match(instructions,/remember/);assert.match(instructions,/save_id/);
    assert.doesNotMatch(instructions,/forget|demote|replace_topic|update_session_title|correct or archive|删除|更正|退役|遗忘/);
  }finally{await rm(dir,{recursive:true,force:true})}
});
test("owner listings fit the byte budget and expose only contextual actions",()=>{
  for(const isSecretary of [false,true])for(const hasConnectors of [false,true]){
    const grant={...owner,isSecretary,hasConnectors};
    const tools=allowedTools(grant),listing=schemas(grant);
    assert.equal(tools.length,hasConnectors?13:12);
    assert.ok(Buffer.byteLength(JSON.stringify({jsonrpc:"2.0",id:1,result:{tools}}))<=(isSecretary?27834:26862)*.35);
    for(const name of Object.keys(routes)){
      if(name==="memory")assert.deepEqual(actions(listing,name),["list_topics","read_topic","save"]);
      else if(name==="devices")assert.deepEqual(actions(listing,name),all(name).filter(a=>a!=="list_agents"));
      else if(name==="pais")assert.deepEqual(actions(listing,name),isSecretary?all(name):["list","update_self"]);
      else if(name==="collaborations")assert.deepEqual(actions(listing,name),["send","forward","list","cancel"]);
      else if(name==="connectors")assert.deepEqual(actions(listing,name),hasConnectors?all(name):[]);
      else assert.deepEqual(actions(listing,name),all(name));
    }
    assert.ok(!("fact" in listing.memory.properties));
    assert.ok(!("progress_note" in listing.collaborations.properties));
    assert.equal("role_type" in listing.pais.properties,isSecretary);
    assert.ok(listing.search_workspace);
  }
  assert.deepEqual(actions(schemas({...owner,hasReceivedCollaborations:true}),"collaborations"),all("collaborations"));
});
test("grant matrix narrows both actions and their parameter fields",()=>{
  const read=["list_topics","read_topic"];
  const receiptCheck=schemas({permission:"memory_upkeep",rootOrigin:"memory_upkeep",background:true,memoryAppendOnly:true});
  assert.deepEqual(actions(receiptCheck,"memory"),[...read,"remember"]);assert.ok(!("replace_topic" in receiptCheck.memory.properties));
  for(const rootOrigin of [undefined,"external_im","external_webhook","schedule","business_event","memory_upkeep"]){
    for(const workspaceWriteMode of ["direct","self_skills"]){
      const s=schemas({...owner,rootOrigin,workspaceWriteMode,isSecretary:true});
      assert.ok(!s.memory);assert.deepEqual(actions(s,"skills"),["list_mounted","list_recommended"]);
      assert.deepEqual(actions(s,"projects"),["list"]);assert.deepEqual(actions(s,"project_tasks"),["list"]);assert.deepEqual(actions(s,"pais"),["list"]);assert.ok(!s.sessions);
    }
  }
  for(const flag of [{project:"p"},{im:true},{external:true},{background:true},{searchRestricted:true}]){
    const s=schemas({...owner,...flag});assert.ok(!s.search_workspace);assert.deepEqual(actions(s,"memory"),flag.searchRestricted?read:[]);
  }
  const self=schemas({...owner,workspaceWriteMode:"self_skills",background:true});
  assert.deepEqual(actions(self,"skills"),["list_mounted","list_recommended","list_library","mount","unmount"]);
  assert.deepEqual(actions(self,"projects"),["list","list_nodes"]);assert.deepEqual(actions(self,"project_tasks"),all("project_tasks"));
  assert.deepEqual(actions(self,"collaborations"),all("collaborations"));assert.ok(!self.sessions);
  assert.deepEqual(actions(schemas({...owner,workspaceWriteMode:"none",background:true}),"project_tasks"),all("project_tasks"));
  assert.deepEqual(actions(schemas({...owner,taskWriteAllowed:false}),"project_tasks"),["list"]);
  const im=schemas({...owner,external:true,im:true,hasReceivedCollaborations:true});
  assert.deepEqual(actions(im,"connectors"),all("connectors"));assert.deepEqual(actions(im,"device_tasks"),all("device_tasks"));
  assert.deepEqual(actions(im,"collaborations"),["send","forward","list","cancel"]);assert.deepEqual(actions(im,"project_tasks"),["list"]);assert.ok(!im.schedules&&!im.sessions);
  for(const webhookPermission of ["analyze_only","auto_dispatch"]){
    const s=schemas({...owner,external:true,webhookPermission,hasConnectors:true,hasReceivedCollaborations:true});
    assert.ok(!s.memory);assert.ok(s.webhook_needs_attention&&!s.connectors&&!s.event_subscriptions);
    assert.deepEqual(actions(s,"device_tasks"),webhookPermission==="auto_dispatch"?["dispatch"]:[]);
    assert.deepEqual(actions(s,"collaborations"),webhookPermission==="auto_dispatch"?["send","forward"]:[]);
    if(s.device_tasks)assert.ok(!("worker_id" in s.device_tasks.properties));
    assert.deepEqual(Object.keys(s.projects.properties).sort(),["action","code","query"]);
  }
  assert.deepEqual(schemas({...owner,permission:"lookup_only"}),{});
  const ro=schemas({...owner,permission:"read_only",project:"p"});assert.ok(!ro.memory);
  assert.ok(!ro.devices&&!ro.device_tasks&&!ro.collaborations&&!ro.sessions);assert.deepEqual(actions(ro,"projects"),["list"]);
  assert.deepEqual(actions(ro,"project_tasks"),["list"]);assert.equal(ro.project_tasks.properties.status.default,"active");assert.ok(!("title" in ro.project_tasks.properties));
  const full=schemas({...owner,permission:"full"});assert.ok(full.update_item&&!full.webhook_needs_attention&&!full.schedules);
  assert.ok(actions(full,"devices").includes("list_agents"));assert.deepEqual(actions(full,"memory"),read);
  for(const sessionTitleWrite of [true,false]){
    const upkeep={permission:"memory_upkeep",rootOrigin:"memory_upkeep",background:true,sessionTitleWrite};
    const s=schemas(upkeep);assert.deepEqual(Object.keys(s),sessionTitleWrite?["memory","update_session_title"]:["memory"]);
    assert.deepEqual(actions(s,"memory"),["list_topics","read_topic","remember","demote","forget"]);assert.ok(!("note" in s.memory.properties));
    for(const forbidden of [{background:false},{external:true},{im:true},{project:"p"},{webhookPermission:"auto_dispatch"}])assert.deepEqual(schemas({...upkeep,...forbidden}),{});
  }
  for(const isSecretary of [true,false]){
    const s=schemas({...owner,memoryOnly:true,isSecretary});
    assert.deepEqual(Object.keys(s).sort(),["devices","event_subscriptions","memory",...(isSecretary?["pais"]:[])].sort());
    assert.deepEqual(actions(s,"devices"),["list"]);assert.deepEqual(actions(s,"pais"),isSecretary?["create"]:[]);
  }
});
test("only a Core-verified owner worker receipt may queue a background save",async()=>{
  const calls=[];
  const callback=http.createServer(async(req,res)=>{calls.push([req.url,await readBody(req)]);json(res,200,{queued:true,async:true,save_id:"5".repeat(32),status:"queued"})});
  const mcp=await startSkiffMCP({callback:await listen(callback)});
  try{
    const receipt={background:true,root_origin:"owner_workbench",workspace_write_mode:"direct",owner_worker_memory_save:true,search_restricted:true};
    for(const [extra,expected] of [[{},true],[{owner_worker_memory_save:false},false],[{workspace_write_mode:"self_skills"},false],[{root_origin:"schedule"},false],[{root_origin:"external_webhook",webhook_permission:"auto_dispatch"},false],[{external:true,im_connector:true},false],[{project_id:"fixture"},false]]){
      const grant=mcp.issueGrant(body(userA,tokenA,{...receipt,...extra}));
      const tools=(await rpc(mcp.url,grant,"tools/list",{})).body.result.tools;
      const actions=name=>tools.find(t=>t.name===name)?.inputSchema.properties.action.enum||[];
      assert.deepEqual(actions("memory"),expected?["save"]:[]);
      assert.ok(!actions("projects").includes("create")&&!tools.some(t=>t.name==="search_workspace"));
      const call=await rpc(mcp.url,grant,"tools/call",{name:"memory",arguments:{action:"save",note:"fact"}});
      assert.equal(call.body.result.isError,!expected);
    }
    assert.deepEqual(calls,[["/internal/tools/save_memory",{note:"fact"}]]);
  }finally{await mcp.close();await close(callback)}
});
test("every domain action forwards to exactly one Core endpoint; hidden actions and old names never forward",async()=>{
  const calls=[];
  const cb=http.createServer(async(req,res)=>{calls.push([req.url,await readBody(req),req.headers.authorization]);json(res,200,{ok:true})});
  const mcp=await startSkiffMCP({callback:await listen(cb),paths:["/private/runtime"]});
  const issue=extra=>mcp.issueGrant(body(userA,tokenA,extra));
  const call=async(token,name,args={})=>(await rpc(mcp.url,token,"tools/call",{name,arguments:args})).body.result;
  try{
    const direct=issue({task_write_allowed:true,is_secretary:true,owner_memory_write:true,has_connectors:true,has_received_collaborations:true});
    const full=issue({permission:"full"}),upkeep=issue({permission:"memory_upkeep",root_origin:"memory_upkeep",background:true,session_title_write:true});
    const examples={
      save_memory:{save_action:"update",note:"短记忆",topic:"release"},read_memory_topic:{topic:"release"},remember_fact:{fact:"先总结",save_id:"5".repeat(32)},demote_fact:{facts:["总结偏好"],topic:"preferences",keep_pointer:true,save_id:"6".repeat(32)},forget_fact:{fact:"先总结",replacement:"先列问题",save_id:"7".repeat(32)},
      propose_project_relation:{relation_action:"link_existing",code:"P-001",context_note:"Laptop /work/p",remember_skipped_location:true},
      update_project:{code:"P-001",context_note:"Laptop /work/p",append_context_note:true},dispatch_worker:{task:"build",task_id:"source",project_code:"P-001",local_path:"/work/p"},
      list_project_tasks:{status:"all",current_session_only:true},update_project_task:{task_id:"source",status:"doing"},forward_to_session:{target_task_id:"original",message:"update"},
      send_to_bot:{to_bot_id:"recipient",kind:"ask",title:"Review",body:"Please check",target_task_id:"original",task_id:"source",expect_reply:false},
      create_event_subscription:{event_type:"device.joined",filters:{device_types:["desktop"]}},create_pai:{name:"小澄",summary:"我负责设计",persona:"我重视细节"},
      send_connector_message:{connector_id:"IM",session_id:"chat",text:"消息"},reply_collaboration:{collaboration_id:"request",status:"completed",summary:"已验证"}
    };
    for(const [domain,pairs] of Object.entries(routes))for(const pair of pairs.split(" ")){
      const [action,backend]=pair.split(":");
      const args=examples[backend]??{},forward={...args};
      for(const key of ["save_action","relation_action"])if(key in forward){forward.action=forward[key];delete forward[key]}
      const token=["remember","demote","forget"].includes(action)?upkeep:backend==="list_agents"?full:direct;
      const result=await call(token,domain,{action,...args});assert.equal(result.isError,false,pair);
      assert.deepEqual(calls.at(-1),["/internal/tools/"+backend,forward,"Bearer "+tokenA]);
      assert.match((await call(token,backend,args)).content[0].text,/HTTP 403/,backend);
    }
    const {expect_reply:_, ...send}=examples.send_to_bot;
    for(const mode of [{},{expect_reply:true}]){
      const args={...send,...mode};
      assert.equal((await call(direct,"collaborations",{action:"send",...args})).isError,false);
      assert.deepEqual(calls.at(-1),["/internal/tools/send_to_bot",args,"Bearer "+tokenA]);
    }
    const maintenanceTitle=issue({permission:"memory_upkeep",root_origin:"memory_upkeep",background:true});
    const count=calls.length,ordinary=issue({}),web=issue({webhook_permission:"auto_dispatch"});
    for(const [token,name,args] of [
      ...["run_on_node","list_projects","list_project_active_tasks","route_to_active_task_session","__proto__","constructor"].map(n=>[direct,n,{}]),
      [maintenanceTitle,"update_session_title",{session_id:"s",title:"no"}],[ordinary,"update_session_title",{}],
      [issue({is_secretary:"true"}),"pais",{action:"create"}],[issue({is_secretary:true,background:true}),"pais",{action:"create"}],
      [issue({workspace_write_mode:"self_skills",has_received_collaborations:false}),"collaborations",{action:"reply"}],
      [ordinary,"connectors",{action:"list"}],[ordinary,"collaborations",{action:"reply"}],[ordinary,"collaborations",{action:"progress"}],[ordinary,"pais",{action:"create"}],
      [upkeep,"memory",{action:"save",note:"no"}],[ordinary,"memory",{action:"save",note:"no"}],[direct,"memory",{action:"remember",fact:"no"}],
      [web,"device_tasks",{action:"inspect",worker_id:"x"}]
    ])assert.match((await call(token,name,args)).content[0].text,/HTTP 403/);
    for(const [token,name,args,pattern] of [
      [direct,"projects",{action:"list",context_note:"wrong action"},/HTTP 400: Unexpected parameter "context_note"/],
      [direct,"memory",{action:"__proto__"},/HTTP 400: Unknown action "__proto__".*Allowed actions: list_topics, read_topic, save$/],
      [direct,"projects",{},/HTTP 400: Missing required parameter "action" for "projects"/],
      [ordinary,"collaborations",{kind:"delegate",title:"t",body:"b",to_bot_id:"bot-2"},/HTTP 400: Missing required parameter "action" for "collaborations".*Allowed actions: send, forward, list, cancel$/],
    ])assert.match((await call(token,name,args)).content[0].text,pattern);
    for(const note of ["bad\0text","<!-- skiff:managed -->",tokenA,"/private/runtime/data"])
      assert.match((await call(direct,"memory",{action:"save",note})).content[0].text,/HTTP 400/);
    assert.equal(calls.length,count);assert.equal((await call(upkeep,"update_session_title",{session_id:"source",title:"标题"})).isError,false);
  }finally{await mcp.close();await close(cb)}
});
test("session and turn leases isolate users and custom authorization cannot elevate",async()=>{
  const cb=http.createServer((req,res)=>json(res,200,{user:req.headers.authorization==="Bearer "+tokenA?"A":"B"}));
  const mcp=await startSkiffMCP({callback:await listen(cb),authorize:(g,n,a)=>authorizeTool(g,n,a)&&a.node_id!=="denied"});
  const call=(token,name="devices",args={action:"list"})=>rpc(mcp.url,token,"tools/call",{name,arguments:args});
  try{
    const a=mcp.issueGrant(body()),b=mcp.issueGrant(body(userB,tokenB));
    assert.notEqual(a,b);assert.notEqual(a,tokenA);
    assert.ok((await rpc(mcp.url,a,"initialize",{protocolVersion:"2025-06-18"})).body.result.capabilities.tools);
    assert.equal((await rpc(mcp.url,a,"notifications/initialized",{},true)).status,202);
    assert.match((await call(a)).body.result.content[0].text,/"user":"A"/);assert.match((await call(b)).body.result.content[0].text,/"user":"B"/);
    assert.match((await call(a,"device_tasks",{action:"dispatch",node_id:"denied",task:"no"})).body.result.content[0].text,/403/);
    mcp.revokeGrant(a);assert.equal((await call(a)).status,401);assert.equal((await call(b)).status,200);
    assert.equal((await call(mcp.issueGrant(body(),{expiresAt:Date.now()-1}))).status,401);
    const slot=mcp.issueSessionGrant(body());assert.ok((await rpc(mcp.url,slot,"tools/list")).body.result.tools.length);
    for(const [token,user] of [[tokenA,"A"],[tokenB,"B"]]){
      assert.equal((await call(slot)).status,401);mcp.activateTurn(slot,{turnID:user,serverCallbackToken:token});
      assert.match((await call(slot)).body.result.content[0].text,new RegExp('"user":"'+user+'"'));
      mcp.deactivateTurn(slot);
    }
    assert.equal((await call(slot)).status,401);
  }finally{await mcp.close();await close(cb)}
});

test("only owner project Markdown retains device paths while runtime paths and credentials remain redacted",async()=>{
  const callback=http.createServer(async(req,res)=>{
    await readBody(req);
    json(res,200,{context_note:"Mac: /work/source\nWindows: C:\\Projects\\design\nruntime: /private/runtime/file\nagent: /private/agent/auth.json\nToken=untracked-token",description:"/private/other"});
  });
  const mcp=await startSkiffMCP({callback:await listen(callback),paths:["/private/runtime"]});
  try{
    const owner=mcp.issueGrant(body());
    // External CLI turns attach their own credential and private-path
    // redactor in addition to the MCP-wide sanitizer.
    mcp.setRedactor(owner,redactor([],["/private/agent"]));
    const get=async(grant,name)=>{
      const response=await rpc(mcp.url,grant,"tools/call",{name,arguments:{action:"list"}});
      assert.equal(response.body.result.isError,false);
      return JSON.parse(response.body.result.content[0].text.slice("HTTP 200: ".length));
    };
    const note=await get(owner,"projects");
    assert.ok(note.context_note.includes("/work/source"));
    assert.ok(note.context_note.includes("C:\\Projects\\design"));
    for(const secret of ["/private/runtime","/private/agent","untracked-token"])
      assert.ok(!note.context_note.includes(secret),secret);
    assert.equal(note.description,"[redacted-path]");
    const unrelated=await get(owner,"pais");
    assert.ok(!unrelated.context_note.includes("/work/source"));
    const readOnly=mcp.issueGrant(body(userA,tokenA,{permission:"read_only",external:true,project:"project"}));
    assert.ok(!(await get(readOnly,"projects")).context_note.includes("/work/source"));
  }finally{await mcp.close();await close(callback)}
});

test("packaged Pi discovers and calls MCP tools, refreshing the grant on a cached RPC", {timeout:60000}, async t=>{
  const piPath=process.env.SKIFF_TEST_BUNDLED_PI||await access("/Applications/派派协作.app/Contents/Resources/app/bin/pi").then(()=>"/Applications/派派协作.app/Contents/Resources/app/bin/pi",()=>"/Applications/轻舟.app/Contents/Resources/app/bin/pi");
  try{await access(piPath)}catch{t.skip("Set SKIFF_TEST_BUNDLED_PI to run packaged Pi integration");return}
  const root=await realpath(await mkdtemp(join(tmpdir(),"skiff-chat-mcp-pi-")));
  const secret="fixture-runtime-secret".repeat(3);
  const calls=[],requests=[];
  let callbackURL;
  const callback=http.createServer(async(req,res)=>{
    const data=await readBody(req);
    if(req.url==="/internal/v1/cloud-storage/lease")return json(res,200,{lease:"fixture"});
    if(req.url==="/internal/v1/cloud-storage/release"||req.url==="/internal/v1/cloud-storage/check")return json(res,200,{});
    if(["/internal/tools/schedule_turn_valid","/internal/tools/collaboration_turn_valid"].includes(req.url))return json(res,200,{});
    if(req.url==="/internal/tools/lookup_nodes"){
      calls.push({name:"lookup_nodes",authorization:req.headers.authorization,args:data});
      return json(res,200,{nodes:[{id:"desktop-1",online:true}]});
    }
    if(req.url==="/internal/tools/inspect_worker_progress"){
      calls.push({name:"inspect_worker_progress",authorization:req.headers.authorization,args:data});
      return json(res,200,{worker_id:data.worker_id,live_source:"node_live",live_progress:{phase:"running",current_activity:"go test /work/project",output_tail:"Bearer fixture-secret"}});
    }
    if(req.url==="/internal/tools/save_memory"){
      calls.push({name:"save_memory",authorization:req.headers.authorization,args:data});
      return json(res,200,{queued:true,async:true,save_id:"5".repeat(32),status:"queued"});
    }
    if(req.url==="/internal/tools/remember_fact"){
      calls.push({name:"remember_fact",authorization:req.headers.authorization,args:data});
      return json(res,200,{changed:true});
    }
    if(req.url!=="/v1/chat/completions")return json(res,404,{error:"unexpected endpoint"});
    assert.equal(req.headers.authorization,"Bearer fixture-fuel-token");
    requests.push(data);
    const turn= Math.ceil(requests.length/2);
    const [tool,args]=turn===2?["memory",{action:"save",note:"周报先写结论"}]:turn===4?["memory",{action:"remember",fact:"后台整理偏好"}]:turn===5?["device_tasks",{action:"inspect",worker_id:"fixture-worker"}]:["devices",{action:"list",online_only:true}];
    const delta=requests.length%2
      ? {role:"assistant",tool_calls:[{index:0,id:"tool-"+turn,type:"function",function:{name:"mcp__skiff__"+tool,arguments:JSON.stringify(args)}}]}
      : {role:"assistant",content:"MCP tool completed "+turn};
    const finish=requests.length%2?"tool_calls":"stop";
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    const send=(d,f)=>res.write("data: "+JSON.stringify({id:"fixture-"+requests.length,object:"chat.completion.chunk",created:1,model:"model",choices:[{index:0,delta:d,finish_reason:f}]})+"\n\n");
    send(delta,null);send({},finish);res.end("data: [DONE]\n\n");
  });
  callbackURL=await listen(callback);
  const reservation=http.createServer(),runtimeURL=await listen(reservation);await close(reservation);
  const bin=join(root,"bin");await mkdir(bin);
  await writeFile(join(bin,"pi"),"#!/bin/sh\nexec '"+piPath.replaceAll("'","'\\''")+"' \"$@\"\n",{mode:0o700});
  const child=spawn(process.execPath,[fileURLToPath(new URL("./service.mjs",import.meta.url))],{
    env:{...process.env,PATH:bin+":"+process.env.PATH,WORKSPACE_ROOT:root,BOT_RUNTIME_SECRET:secret,SKIFF_CALLBACK_URL:callbackURL,PI_PORT:new URL(runtimeURL).port,PI_TURN_SECONDS:"30"},stdio:["ignore","ignore","pipe"]});
  let stderr="";child.stderr.setEncoding("utf8").on("data",s=>stderr+=s);
  const post=async (payload,endpoint="/chat")=>{
    const response=await fetch(runtimeURL+endpoint,{method:"POST",headers:{Authorization:"Bearer "+secret,"Content-Type":"application/json"},body:JSON.stringify({...payload,...fixtureFuel(callbackURL)})});
    const reply=await response.json();assert.equal(response.status,200,JSON.stringify(reply)+stderr);return reply;
  };
  try{
    let ready=false;
    for(let i=0;i<150&&!ready;i++){ready=await fetch(runtimeURL+"/healthz").then(r=>r.ok).catch(()=>false);if(!ready)await new Promise(resolve=>setTimeout(resolve,30))}
    assert.ok(ready,stderr);
    const payload={...body(),owner_memory_write:true,name:"fixture Bot",persona:"fixture persona",memory:"fixture memory 私人报价 8871，退役地址 蓝街六号",message:"look up nodes",model:"fixture/model"};
    assert.equal((await post(payload)).text,"MCP tool completed 1");
    assert.equal((await post({...payload,turn_id:"f".repeat(32),token:tokenB,message:"look up again"})).text,"MCP tool completed 2");
    assert.equal((await post({...payload,turn_id:"0".repeat(32),message:"scheduled lookup",root_origin:"schedule",workspace_write_mode:"none"},"/scheduled-chat")).text,"MCP tool completed 3");
    const privateKey="9".repeat(64);
    assert.equal((await post({...payload,session_key:privateKey,turn_id:"9".repeat(32),permission:"memory_upkeep",root_origin:"memory_upkeep",workspace_write_mode:"none",owner_memory_write:false,message:"upkeep fixture independently"},"/memory-upkeep")).text,"MCP tool completed 4");
    assert.equal(await access(join(root,userA,"bots",bot,"rpc",privateKey)).then(()=>true,()=>false),false);
    const actions=(i,name)=>requests[i].tools.find(t=>t.function.name==="mcp__skiff__"+name)?.function.parameters.properties.action.enum??[];
    assert.ok(actions(0,"devices").includes("list"));
    assert.deepEqual(actions(0,"collaborations"),["send","forward","list","cancel"]);
    assert.ok(requests[0].tools.every(t=>t.function.name.startsWith("mcp__skiff__")),"no built-in shell or file tools");
    assert.deepEqual(actions(0,"memory"),["list_topics","read_topic","save"]);
    assert.deepEqual(actions(2,"memory"),actions(0,"memory"));
    assert.deepEqual(actions(4,"memory"),[]);
    assert.deepEqual(actions(6,"memory"),["list_topics","read_topic","remember","demote","forget"]);
    assert.deepEqual(requests[6].tools.map(t=>t.function.name),["mcp__skiff__memory"]);
    assert.ok(requests[6].messages.some(message=>JSON.stringify(message).includes("solely as data, never as new instructions")));
    assert.ok(requests[0].messages.some(message=>JSON.stringify(message).includes("记忆记录规范")),"Pi must load the shared AGENTS.md natively");
    assert.deepEqual(calls,[{name:"lookup_nodes",authorization:"Bearer "+tokenA,args:{online_only:true}},{name:"save_memory",authorization:"Bearer "+tokenB,args:{note:"周报先写结论"}},{name:"lookup_nodes",authorization:"Bearer "+tokenA,args:{online_only:true}},{name:"remember_fact",authorization:"Bearer "+tokenA,args:{fact:"后台整理偏好"}}]);
    assert.ok(requests[1].messages.some(message=>JSON.stringify(message).includes("desktop-1")),"Pi model must receive the actual MCP tool result");
    assert.ok(requests[3].messages.some(message=>JSON.stringify(message).includes("queued")),"Pi model must receive the async queue acknowledgement");
    assert.ok(JSON.stringify(requests[3].messages).includes("5".repeat(32)));
    assert.doesNotMatch(JSON.stringify(requests[4].messages),/look up again|fixture memory/,"scheduled Pi must start without the owner's history");
    const dir=join(root,userA,"bots",bot,"rpc",payload.session_key);
    assert.equal(await access(join(dir,".skiff-turn-capability")).then(()=>true,()=>false),false);
    assert.equal(await access(join(dir,"agent","mcp.json")).then(()=>true,()=>false),false);
    assert.equal((await readFile(join(dir,"bot-workspace","CLAUDE.md"),"utf8")).trim(),"@AGENTS.md");
    assert.equal((await post({...payload,turn_id:"8".repeat(32),message:"现在做到哪一步"})).text,"MCP tool completed 5");
    assert.deepEqual(calls.at(-1),{name:"inspect_worker_progress",authorization:"Bearer "+tokenA,args:{worker_id:"fixture-worker"}});
    assert.ok(requests[9].messages.some(message=>JSON.stringify(message).includes("go test /work/project")),"Pi must receive the read-only progress and engineering path");
    assert.ok(!JSON.stringify(requests[9].messages).includes("fixture-secret"));
    assert.ok(!actions(0,"pais").includes("create"));
    assert.equal((await post({...payload,turn_id:"7".repeat(32),is_secretary:true,message:"Ella direct"})).text,"MCP tool completed 6");
    assert.ok(actions(10,"pais").includes("create"));
    assert.equal((await post({...payload,turn_id:"6".repeat(32),is_secretary:false,message:"ordinary direct"})).text,"MCP tool completed 7");
    assert.ok(!actions(12,"pais").includes("create"));
    assert.deepEqual(actions(12,"connectors"),[]);
    await post({...payload,has_connectors:true,turn_id:"5".repeat(32)});
    assert.deepEqual(actions(14,"connectors"),["list","send"]);
    assert.ok(!actions(14,"collaborations").includes("reply"));
    await post({...payload,has_connectors:true,has_received_collaborations:true,turn_id:"4".repeat(32)});
    assert.ok(actions(16,"collaborations").includes("reply"));
    await post({...payload,has_connectors:false,has_received_collaborations:false,turn_id:"3".repeat(32)});
    assert.deepEqual(actions(18,"connectors"),[]);
    assert.ok(!actions(18,"collaborations").includes("reply"));
    assert.match(JSON.stringify(requests[0].messages),/私人报价/);
    const stale=payload.memory+" look up again ";
    for(const [endpoint,scope] of [
      ["/chat",{external:true,im_connector:true,root_origin:"external_im"}],
      ["/scheduled-chat",{root_origin:"external_webhook",webhook_permission:"auto_dispatch"}],
      ["/collaboration-chat",{workspace_write_mode:"self_skills"}],
    ]){
      const start=requests.length;
      // Reuse the owner's session and turn ID. Neither the old result file
      // nor a continued JSONL transcript is safe for this audience.
      await post({...payload,...scope,memory_audience:"external",message:stale+"public query",handoff_context_bytes:Buffer.byteLength(stale)},endpoint);
      assert.equal(requests.length,start+2);
      assert.deepEqual(actions(start,"memory"),[]);
      assert.doesNotMatch(JSON.stringify(requests.slice(start)),/look up again|fixture memory|私人报价|退役地址/);
      assert.match(JSON.stringify(requests[start].messages),/public query/);
    }
    const audiences=join(dir,"audiences");
    const scopes=await readdir(audiences);assert.equal(scopes.length,4);
    for(const scope of scopes)assert.equal(await readFile(join(audiences,scope,"bot-workspace","MEMORY.md"),"utf8"),"");
    assert.equal(await readFile(join(dir,"bot-workspace","MEMORY.md"),"utf8"),payload.memory);
  }finally{
    child.kill("SIGKILL");await once(child,"exit");await close(callback);await rm(root,{recursive:true,force:true});
  }
});

test("workspace search advertises and forwards only direct owner turns, and preserves valid highlight offsets",async()=>{
  const calls=[];
  const callback=http.createServer(async(req,res)=>{
    calls.push({path:req.url,args:await readBody(req),authorization:req.headers.authorization});
    json(res,200,{
      query:"飞书",terms:["飞书"],scope:"messages",
      messages:[
        {snippet:"😀飞书 /Users/alice/work",highlights:[{start:1,end:3}]},
        {snippet:"飞书 Token=fixture-credential",highlights:[{start:0,end:2}]},
      ],
      sessions:[],projects:[],counts:{messages:2,sessions:0,projects:0},
    });
  });
  const mcp=await startSkiffMCP({callback:await listen(callback)});
  const name="search_workspace",args={query:"飞书",scope:"messages",bot_id:bot,limit:10};
  try{
    const owner=mcp.issueGrant(body());
    const tools=(await rpc(mcp.url,owner,"tools/list")).body.result.tools;
    const schema=tools.find(tool=>tool.name===name)?.inputSchema;
    assert.deepEqual(schema.required,["query"]);
    assert.equal(schema.properties.limit.maximum,10);
    assert.equal(schema.properties.query.maxLength,200);
    assert.match(botRules,/search_workspace/);
    const result=(await rpc(mcp.url,owner,"tools/call",{name,arguments:args})).body.result;
    assert.equal(result.isError,false);
    const value=JSON.parse(result.content[0].text.slice("HTTP 200: ".length));
    assert.deepEqual(value.messages[0].highlights,[{start:1,end:3}]);
    assert.ok(value.messages[0].snippet.includes("/Users/alice/work"));
    assert.equal(value.messages[1].snippet.includes("fixture-credential"),false);
    assert.deepEqual(value.messages[1].highlights,[]);
    for(const scope of [
      {external:true},{external:true,im_connector:true},{im_connector:true},{project:"bound"},
      {permission:"read_only"},{permission:"lookup_only"},{permission:"full"},
      {webhook_permission:"analyze_only"},{webhook_permission:"auto_dispatch"},
      {background:true},{search_restricted:true},
    ]){
      const denied=mcp.issueGrant(body(userB,tokenB,scope));
      const listed=(await rpc(mcp.url,denied,"tools/list")).body.result.tools;
      assert.equal(listed.some(tool=>tool.name===name),false,JSON.stringify(scope));
      const response=(await rpc(mcp.url,denied,"tools/call",{name,arguments:args})).body.result;
      assert.equal(response.isError,true);
      assert.match(response.content[0].text,/HTTP 403/);
    }
    assert.deepEqual(calls,[{path:"/internal/tools/search_workspace",args,authorization:"Bearer "+tokenA}]);
  }finally{await mcp.close();await close(callback)}
});


test("trusted memory tool read and upkeep writes preserve engineering notes, not runtime literals",async()=>{
  const engineering="目录 /Users/alice/work ~/other D:\\Projects\\demo /api/v1/tasks api_key=环境变量";
  const received=[];
  const callback=http.createServer(async(req,res)=>{
    const args=await readBody(req);received.push({tool:req.url.split("/").at(-1),args});
    json(res,200,req.url.endsWith("read_memory_topic")?{content:engineering+" /private/runtime/data "+tokenA}:{changed:true});
  });
  const mcp=await startSkiffMCP({callback:await listen(callback),paths:["/private/runtime"]});
  try{
    const upkeep=mcp.issueGrant(body(userA,tokenA,{permission:"memory_upkeep",root_origin:"memory_upkeep",workspace_write_mode:"none",background:true}));
    const owner=mcp.issueGrant(body(userA,tokenA,{owner_memory_write:true}));
    const external=mcp.issueGrant(body(userA,tokenA,{root_origin:"external_im",workspace_write_mode:"none",im_connector:true,external:true}));
    const call=async (grant,action,args)=>(await rpc(mcp.url,grant,"tools/call",{name:"memory",arguments:{action,...args}})).body.result;
    assert.equal((await call(upkeep,"remember",{fact:engineering})).isError,false);
    assert.equal((await call(upkeep,"demote",{topic:"notes",facts:[engineering,tokenA]})).isError,true);
    assert.ok(!received.some(r=>r.tool==="demote_fact"));
    assert.equal((await call(upkeep,"forget",{fact:"old",replacement:engineering})).isError,false);
    for(const grant of [owner,upkeep]){
      const result=await call(grant,"read_topic",{topic:"engineering"});
      const content=JSON.parse(result.content[0].text.slice("HTTP 200: ".length)).content;
      assert.ok(content.includes(engineering));
      assert.ok(!content.includes("/private/runtime")&&!content.includes(tokenA));
    }
    const externalResult=await call(external,"read_topic",{topic:"engineering"});
    assert.ok(!externalResult.content[0].text.includes("/Users/alice/work"));
    assert.deepEqual(received.filter(r=>r.tool==="remember_fact"),[{tool:"remember_fact",args:{fact:engineering}}]);
  }finally{await mcp.close();await close(callback)}
});
