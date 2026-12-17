// Run by TestActionBridgeReplay against the real Core and isolated PostgreSQL.
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import catalog from "../../runtime/bot-runtime/actions/catalog.json" with {type:"json"};
import { startSkiffMCP } from "../../runtime/bot-runtime/skiff-mcp.mjs";

const {callback,token,project}=JSON.parse(readFileSync(0));
const bridge=await startSkiffMCP({callback,log(){}});
const grant=bridge.issueGrant({permission:"plain_chat",workspace_write_mode:"direct",root_origin:"owner_workbench",
  token,allowed_tools:[...Object.values(catalog).map(c=>c.backend),"save_memory"]});
bridge.turnContext(grant).requireReviews({mode:"full_auto",seconds:3},false);
let seq=0;
const seen=new Set(),failures=[],missing="0".repeat(32);
async function invoke(action,input={},expected=200){
  const res=await fetch(bridge.url,{method:"POST",headers:{Authorization:"Bearer "+grant},
    body:JSON.stringify({jsonrpc:"2.0",id:++seq,method:"tools/call",params:action==="memory"?{name:"memory",arguments:input}:{name:"use_action",arguments:{action,input}}})});
  const text=(await res.json()).result.content[0].text;
  seen.add(action);
  if(action==="memory")return JSON.parse(text);
  if(!text.startsWith("HTTP "+expected+":"))failures.push(action+" expected "+expected+" got "+text.slice(0,100));
  try{return JSON.parse(text.slice(10))}catch{return {}}
}
try {
  const saved=await invoke("memory",{op:"add",text:"fixture memory"});
  assert.equal(saved.status,"saved");assert.equal(saved.rev,1);
  const search=await invoke("memory",{op:"find",query:"fixture memory"});
  assert.equal(search.entries[0].id,saved.id);
  const {entries}=await invoke("memory",{op:"find",topic:"notes",query:"fixture"});
  const patch={op:"update",topic:"notes",id:entries[0].id,rev:1,old_text:"fixture",text:"edited"};
  assert.equal((await invoke("memory",patch)).rev,2);
  assert.equal((await invoke("memory",{...patch,text:"racing"})).status,"conflict");
  assert.equal((await invoke("memory",{op:"forget",id:saved.id,rev:1})).status,"saved");
  await invoke("memory.list_topics",{},403);
  await invoke("memory.index",{},403);
  await invoke("memory.read_topic",{topic:"notes"},403);
  // Upkeep-only actions, unavailable on an ordinary owner turn.
  await invoke("memory.remember",{fact:"hello"},403);
  await invoke("memory.demote",{topic:"notes",fact:"hello"},403);
  await invoke("memory.forget",{fact:"hello"},403);
  await invoke("devices.list");
  assert.deepEqual(await invoke("secrets.list"),[]);
  await invoke("devices.use",{device:"missing",goal:"inspect"},404);
  await invoke("projects.list");
  await invoke("projects.create",{name:"Bridge project"},201);
  await invoke("projects.update",{code:project,context_note:"note"});
  await invoke("admissions.request",{goal:"external only"},403);
  await invoke("tasks.list");
  await invoke("tasks.read_report",{task_id:missing,report_id:missing},404);
  const task=await invoke("tasks.create",{title:"Bridge task",status:"todo"},201);
  await invoke("tasks.update",{task_code:task.code,status:"doing",expected_version:task.version});
  await invoke("pais.list");
  await invoke("collaborations.list");
  await invoke("collaborations.send",{pai:"B",kind:"delegate",title:"Test",body:"hello"},202);
  await invoke("collaborations.reply",{collaboration_id:missing,status:"completed",summary:"ok"},403);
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
  await invoke("sessions.retitle",{session_id:missing,title:"update"},403);
  await invoke("connectors.list",{},403);
  await invoke("connectors.send",{connector_id:missing,text:"no"},403);
  await invoke("search.workspace",{query:"Bridge"});
  await invoke("tasks.ask",{task_code:task.code,question:"Continue?",options:["Yes","No"]});
  assert.deepEqual([...seen].sort(),Object.keys(catalog).sort());
  assert.deepEqual(failures,[]);
} finally {await bridge.close()}
