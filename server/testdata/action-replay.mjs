// Run by TestActionBridgeReplay against the real Core and isolated PostgreSQL.
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import catalog from "../../runtime/bot-runtime/actions/catalog.json" with {type:"json"};
import { startSkiffMCP } from "../../runtime/bot-runtime/skiff-mcp.mjs";

const {callback,token,project}=JSON.parse(readFileSync(0));
const bridge=await startSkiffMCP({callback,log(){}});
const grant=bridge.issueGrant({permission:"plain_chat",workspace_write_mode:"direct",root_origin:"owner_workbench",
  token,allowed_tools:Object.values(catalog).map(c=>c.backend)});
bridge.turnContext(grant).requireReviews({mode:"full_auto",seconds:3},false);
let seq=0;
const seen=new Set(),failures=[],missing="0".repeat(32);
async function invoke(action,input={},expected=200){
  const res=await fetch(bridge.url,{method:"POST",headers:{Authorization:"Bearer "+grant},
    body:JSON.stringify({jsonrpc:"2.0",id:++seq,method:"tools/call",params:{name:"use_action",arguments:{action,input}}})});
  const text=(await res.json()).result.content[0].text;
  seen.add(action);
  if(!text.startsWith("HTTP "+expected+":"))failures.push(action+" expected "+expected+" got "+text.slice(0,100));
  try{return JSON.parse(text.slice(10))}catch{return {}}
}
try {
  await invoke("memory.list_topics");
  await invoke("memory.index");
  await invoke("memory.read_topic",{topic:"notes"});
  await invoke("memory.save",{note:"fixture memory"});
  // Upkeep-only actions, unavailable on an ordinary owner turn.
  await invoke("memory.remember",{fact:"hello"},403);
  await invoke("memory.demote",{topic:"notes",fact:"hello"},403);
  await invoke("memory.forget",{fact:"hello"},403);
  await invoke("devices.list");
  await invoke("devices.list_agents",{},403);
  await invoke("devices.rename",{device:"desk",alias:"Studio"});
  await invoke("devices.set_defaults",{device:"desk",model:"custom"},404);
  await invoke("devices.set_defaults",{device:"desk",thinking:"high"},404);
  await invoke("devices.disable_agent",{device:"desk",engine:"codex"},404);
  await invoke("devices.use",{device:"missing",goal:"inspect"},404);
  await invoke("activities.list");
  await invoke("activities.inspect",{activity:missing},403);
  await invoke("activities.cancel",{activity:missing},403);
  await invoke("projects.list");
  await invoke("projects.linked",{},403);
  await invoke("projects.list_nodes",{project_code:project});
  await invoke("projects.create",{name:"Bridge project"},201);
  await invoke("projects.update",{code:project,context_note:"note"});
  await invoke("projects.create_group",{name:"Group"},201);
  await invoke("projects.move_to_group",{project_code:project,group_code:"PG-001"});
  await invoke("projects.set_node_note",{project_code:project,device:"desk",relation_description:"build host"});
  await invoke("admissions.request",{goal:"external only"},403);
  await invoke("tasks.list");
  const task=await invoke("tasks.create",{title:"Bridge task",status:"todo"},201);
  await invoke("tasks.update",{task_code:task.code,status:"doing",expected_version:task.version});
  await invoke("pais.list");
  await invoke("pais.update_self",{summary:"A summary"});
  await invoke("pais.create",{name:"A",summary:"summary",persona:"fixture"},403);
  await invoke("collaborations.list");
  await invoke("collaborations.forward",{target_task_id:missing,message:"hello"},403);
  await invoke("collaborations.send",{pai:"B",kind:"delegate",title:"Test",body:"hello"},202);
  await invoke("collaborations.cancel",{collaboration_id:missing},403);
  await invoke("collaborations.reply",{collaboration_id:missing,status:"completed",summary:"ok"},403);
  await invoke("collaborations.progress",{collaboration_id:missing,progress_note:"ok"},403);
  await invoke("schedules.list");
  const schedule=await invoke("schedules.create",{schedule_kind:"cron",cron_expr:"0 10 * * *",content:"check",executor_pai_name:"B"},201);
  await invoke("schedules.update",{schedule_id:schedule.id,content:"changed"});
  await invoke("schedules.delete",{schedule_id:schedule.id});
  await invoke("event_subscriptions.list");
  const sub=await invoke("event_subscriptions.create",{event_type:"device.online",filters:{device_ids:["desk"]}},201);
  assert.deepEqual(sub.filters?.device_ids,["desk"]);
  const updated=await invoke("event_subscriptions.update",{subscription_id:sub.id,filters:{device_ids:["cloud"]}});
  assert.deepEqual(updated.filters?.device_ids,["cloud"]);
  await invoke("event_subscriptions.delete",{subscription_id:missing},404);
  await invoke("skills.list_mounted");
  await invoke("skills.list_recommended");
  await invoke("skills.list_library");
  const skill=await invoke("skills.create",{name:"Custom",content:"fixture",scope:"pai"},201);
  const skill_id=skill.id;
  await invoke("skills.read",{skill_id});
  await invoke("skills.mount",{skill_id});
  await invoke("skills.unmount",{skill_id});
  await invoke("skills.update",{skill_id,content:"v2"});
  await invoke("skills.install_recommended",{slug:"missing"},404);
  await invoke("sessions.rename",{title:"Workspace"});
  await invoke("sessions.retitle",{session_id:missing,title:"update"},403);
  await invoke("connectors.list",{},403);
  await invoke("connectors.send",{connector_id:missing,text:"no"},403);
  await invoke("search.workspace",{query:"Bridge"});
  await invoke("webhook.request_review",{},403);
  await invoke("items.update",{item_id:missing,status:"doing"},403);
  await invoke("sessions.close",{session_id:missing},403);
  await invoke("projects.propose_relation",{relation_action:"link_existing",code:"P-002"});
  const confirmation=await invoke("skills.delete",{skill_id},202);
  assert.ok(confirmation.question_card?.decision_id); // Another owner's card cannot replace this approval.
  await invoke("tasks.ask",{task_code:task.code,question:"Continue?",options:["Yes","No"]});
  assert.deepEqual([...seen].sort(),Object.keys(catalog).sort());
  assert.deepEqual(failures,[]);
} finally {await bridge.close()}
