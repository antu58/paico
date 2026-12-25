// Run by TestActionBridgeReplay against the real Core and isolated PostgreSQL.
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import catalog from "../../runtime/bot-runtime/actions/catalog.json" with {type:"json"};
import { startSkiffMCP } from "../../runtime/bot-runtime/skiff-mcp.mjs";

const {callback,token}=JSON.parse(readFileSync(0));
const bridge=await startSkiffMCP({callback,log(){}});
const grant=bridge.issueGrant({permission:"plain_chat",workspace_write_mode:"direct",root_origin:"owner_workbench",
  token,allowed_tools:[...Object.values(catalog).map(c=>c.backend),"send_to_bot","ask_task","dispatch_worker"]});
bridge.turnContext(grant).requireReviews({mode:"full_auto",seconds:3});
let seq=0;
const seen=new Set(),failures=[],missing="0".repeat(32);
async function invoke(action,input={},expected=200){
  const res=await fetch(bridge.url,{method:"POST",headers:{Authorization:"Bearer "+grant},
    body:JSON.stringify({jsonrpc:"2.0",id:++seq,method:"tools/call",params:catalog[action]?.direct?{name:action,arguments:input}:{name:"use_action",arguments:{action,input}}})});
  const text=(await res.json()).result.content[0].text;
  seen.add(action);
  if(action.startsWith("memory")){assert.match(text,/403|denied|forbidden|unavailable|无权/i);return;}
  if(!text.startsWith("HTTP "+expected+":"))failures.push(action+" expected "+expected+" got "+text.slice(0,100));
  try{return JSON.parse(text.slice(10))}catch{return {}}
}
try {
  await invoke("memory",{query:"fixture memory"});
  await invoke("memory.remember",{fact:"hello"});
  await invoke("memory.forget",{entry_id:"fixture"});
  await invoke("executions.list");
  await invoke("executions.inspect",{activity:missing},403);
  await invoke("executions.cancel",{activity:missing},403);
  await invoke("executions.steer",{activity:missing,guidance:"fixture"},403);
  await invoke("devices.list");
  await invoke("executions.list");
  await invoke("executions.inspect",{activity:missing},403);
  await invoke("executions.cancel",{activity:missing},403);
  await invoke("executions.steer",{activity:missing,guidance:"stop"},403);
  const folders=await invoke("working_folders.request_grant",{paths:["/src/a","/src/b"],reason:"Build"},202);
  assert.equal(folders.status,"needs-you");
  await invoke("devices.trigger_update",{node_id:"missing"},409);
  const ref={title:"Example",device:"missing",paths:["/example.txt"]};
  await invoke("resources.files",ref,404);
  await invoke("resources.transfer",{...ref,target:"cloud",operation:"copy"},404);
  const draft={title:"Design",name:"design.html",mime_type:"text/html",content:"<p>version 1</p>"};
  const artifact=await invoke("resources.artifact",draft);
  assert.equal(artifact.rev,1);
  const update=await invoke("resources.artifact",{...draft,content:"<p>version 2</p>",message_id:artifact.message_id,expected_version:1});
  assert.equal(update.rev,2);
  assert.equal(update.message_id,artifact.message_id);
  assert.deepEqual(await invoke("secrets.list"),[]);
  const credential={name:"BRIDGE_AUTH",value:crypto.randomUUID()};
  const result=await invoke("secrets.save",credential,201);
  assert.ok(result.name==="BRIDGE_AUTH"&&!JSON.stringify(result).includes(credential.value));
  await invoke("secrets.save",credential,409);
  assert.deepEqual(await invoke("secrets.list"),[{name:"BRIDGE_AUTH",description:""}]);
  await invoke("cards.send",{to:"device:missing",description:"inspect"},404);
  await invoke("skills.list");
  await invoke("skills.list_recommended");
  await invoke("skills.install_recommended",{recommended_skill_id:missing},404);
  const {skill_id}=await invoke("skills.create",{name:"Bridge skill",content:"fixture"},201);
  await invoke("skills.update",{skill_id,content:"new version"});
  await invoke("skills.mount",{skill_id});
  await invoke("skills.unmount",{skill_id});
  await invoke("mcp_servers.list");
  await invoke("mcp_servers.create",{name:"Invalid",url:"https://127.0.0.1"},400);
  await invoke("mcp_servers.update",{id:"mcp_"+missing,enabled:false},404);
  await invoke("mcp_servers.delete",{id:"mcp_"+missing},404);
  await invoke("tasks.list");
  await invoke("tasks.read_report",{task_id:missing,report_id:missing},404);
  const task=await invoke("tasks.create",{title:"Bridge task",status:"todo"},201);
  await invoke("tasks.update",{task_code:task.code,status:"doing",expected_version:task.version});
  const resource={task_id:task.id,device:"desk",resource:"ios-sim:iPad"};
  const lease=await invoke("resources.lease",{...resource,op:"acquire",ttl_seconds:60});
  assert.deepEqual(failures,[]);
  assert.equal(lease.status,"acquired");
  const wait=await invoke("tasks.wait_once",{...resource,event:"resource.released",deadline:new Date(Date.now()+60000).toISOString()});
  assert.equal(wait.status,"registered");
  await invoke("resources.lease",{...resource,op:"release",lease_id:lease.lease_id});
  await invoke("pais.list");
  await invoke("pais.create",{host_node_id:"fixture-host",name:"Bridge Pai",summary:"Design & UI",persona:"Accessibility"},201);
  await invoke("cards.send",{to:"pai:B",title:"Test",description:"hello"},202);
  await invoke("cards.milestone",{card_id:missing,milestone_key:"contract.ready",version:1,digest:"a".repeat(64),summary:"ready"},403);
  await invoke("cards.finish",{card_id:missing,status:"done",summary:"ok"},403);
  await invoke("schedules.list");
  const schedule=await invoke("schedules.create",{schedule_kind:"cron",cron_expr:"0 10 * * *",content:"check",executor_pai_name:"B"},201);
  await invoke("schedules.update",{schedule_id:schedule.id,content:"changed"});
  await invoke("schedules.delete",{schedule_id:schedule.id});
  await invoke("connectors.list",{},403);
  await invoke("connectors.send",{connector_id:missing,text:"no"},403);
  await invoke("search.workspace",{query:"Bridge"});
  await invoke("suggest_topic_split",{title:"Roadmap",context_summary:"Outline next quarter"});
  await invoke("topics.list");
  await invoke("context.read",{message_id:missing},403);
  await invoke("topics.read",{session_id:missing},403);
  await invoke("topics.send",{session_id:missing,message:"hello"},403);
  await invoke("cards.send",{to:"owner",task_code:task.code,description:"Continue?",options:["Yes","No"],recommended:0});
  assert.deepEqual([...seen].sort(),Object.keys(catalog).sort());
  assert.deepEqual(failures,[]);
} finally {await bridge.close()}
