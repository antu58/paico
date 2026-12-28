// Replay public action envelopes against a real isolated Core and PostgreSQL.
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import catalog from "../../runtime/bot-runtime/actions/catalog.json" with {type:"json"};
import { hash } from "node:crypto";

const {callback,token}=JSON.parse(readFileSync(0));
const seen=new Set(),failures=[],missing="0".repeat(32);
let seq=0;
async function invoke(action,input={},expected=200){
  seen.add(action);
  const headers={Authorization:"Bearer "+token,"X-Skiff-Tool-Operation":hash("sha256",String(++seq))};
  const body=JSON.stringify({action,input});
  if(action==="pais.create"){
    const canonical=JSON.stringify({action,input:Object.fromEntries(Object.entries(input).sort())}).replaceAll("&","\\u0026");
    const {name,summary,host_node_id}=input;
    const item_digest=hash("sha256",body);
    const approval=await fetch(callback+"/internal/v1/approvals",{method:"POST",headers,body:JSON.stringify({
      operation:"tool",target:"skiff",action,name,summary,host_node_id,item_digest,args_digest:hash("sha256",canonical),timeout_seconds:5
    })});
    const proof=await approval.json();
    assert.equal(proof.status,"allowed");
    headers["X-Skiff-Approval"]=proof.approval_id;
    headers["X-Skiff-Item"]=item_digest;
  }
  const res=await fetch(callback+"/internal/tools/use_action",{method:"POST",headers,body});
  if(res.status!==expected)failures.push(action+" expected "+expected+" got "+res.status);
  return res.json().catch(()=>({}));
}
{
  await invoke("web_search",{query:"offline"},403);
  await invoke("fetch_content",{url:"https://example.org"},403);
  await invoke("memory",{query:"fixture memory"},403);
  await invoke("memory.remember",{fact:"hello"},403);
  await invoke("memory.forget",{entry_id:"fixture"},403);
  await invoke("executions.list");
  await invoke("executions.inspect",{activity:missing},403);
  await invoke("executions.cancel",{activity:missing},403);
  await invoke("executions.steer",{activity:missing,guidance:"fixture"},403);
  await invoke("devices.list");
  await invoke("executions.list");
  await invoke("executions.inspect",{activity:missing},403);
  await invoke("executions.cancel",{activity:missing},403);
  await invoke("executions.steer",{activity:missing,guidance:"stop"},403);
  await invoke("devices.trigger_update",{node_id:"missing"},409);
  const ref={title:"Example",device:"missing",paths:["/example.txt"]};
  await invoke("resources.files",ref,404);
  await invoke("resources.transfer",{...ref,target:"cloud",operation:"copy"},404);
  const sketch={title:"Compare",content:"<svg><circle r='8'/></svg>"};
  const canvas=await invoke("resources.canvas",sketch);
  assert.deepEqual(Object.keys(canvas).sort(),["message_id","rev"]);
  const revised=await invoke("resources.canvas",{...sketch,content:"<button onclick='this.remove()'>Run</button>",
    message_id:canvas.message_id,expected_version:canvas.rev});
  assert.deepEqual(revised,{message_id:canvas.message_id,rev:2});
  await invoke("resources.canvas",{...sketch,content:"<img src='/leak'>"},400);
  const note=await invoke("resources.artifact",{title:"Note",name:"note.txt",mime_type:"text/plain",content:"Text"});
  await invoke("resources.canvas",{...sketch,message_id:note.message_id,expected_version:1},409);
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
  await invoke("skills.read",{skill_id,version:2},403); // Not in this turn’s issued index.
  await invoke("skills.unmount",{skill_id});
  // Only Host projects these aliases; direct Core calls must fail closed.
  await invoke("remote.read",{report_id:missing},404);
  await invoke("remote.find",{query:"weather",offset:0},403);
  await invoke("remote.call",{action:`mcp.mcp_${missing}.weather`,version:1,input:{}},403);
  await invoke("mcp_servers.list");
  await invoke("mcp_servers.create",{name:"Invalid",url:"https://127.0.0.1"},400);
  await invoke("mcp_servers.update",{id:"mcp_"+missing,enabled:false},404);
  await invoke("mcp_servers.delete",{id:"mcp_"+missing},404);
  await invoke("tasks.list");
  await invoke("tasks.read_report",{task_id:missing,report_id:missing},404);
  const task=await invoke("tasks.create",{title:"Bridge task",status:"todo"},201);
  await invoke("tasks.update",{task_code:task.code,status:"doing",expected_version:task.version});
  const target=await invoke("tasks.create",{title:"Another task",status:"doing"},201);
  const wait=await invoke("tasks.wait_once",{task_id:task.id,event:"task.done",target_task_id:target.id,deadline:new Date(Date.now()+60000).toISOString()});
  assert.equal(wait.status,"registered");
  await invoke("pais.list");
  await invoke("pais.update_profile",{},400);
  await invoke("pais.create",{host_node_id:"fixture-host",name:"Bridge Pai",summary:"Design & UI",persona:"Accessibility"},201);
  await invoke("cards.send",{to:"pai:B",title:"Test",description:"hello"},202);
  await invoke("cards.finish",{card_id:missing,status:"done",summary:"ok"},403);
  await invoke("schedules.list");
  const schedule=await invoke("schedules.create",{schedule_kind:"cron",cron_expr:"0 10 * * *",content:"check",executor_pai_name:"B"},201);
  await invoke("schedules.update",{schedule_id:schedule.id,content:"changed"});
  await invoke("schedules.delete",{schedule_id:schedule.id});
  await invoke("connectors.list",{},403);
  await invoke("connectors.send",{connector_id:missing,text:"no"},403);
  await invoke("search.workspace",{query:"Bridge"});
  await invoke("suggest_topic_split",{title:"Roadmap",context_summary:"Outline next quarter"});
  await invoke("cards.send",{to:"owner",description:"Confirm the same split again?"},409);
  await invoke("web_search",{query:"Roadmap"},403);
  await invoke("fetch_content",{url:"https://example.invalid/"},403);
  await invoke("topics.list");
  const skipped=await invoke("topics.manage",{mode:"restore",session_ids:[missing]});
  assert.equal(skipped.items[0].reason,"unavailable");
  await invoke("context.read",{message_id:missing},403);
  await invoke("topics.read",{session_id:missing},403);
  await invoke("topics.send",{session_id:missing,message:"hello"},403);
  await invoke("cards.send",{to:"owner",task_code:task.code,description:"Continue?",options:["Yes","No"],recommended:0});
  assert.deepEqual([...seen].sort(),Object.keys(catalog).sort());
  assert.deepEqual(failures,[]);
}
