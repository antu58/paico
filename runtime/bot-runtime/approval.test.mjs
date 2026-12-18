import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { once } from "node:events";
import {approvalConfig} from "./external-chat.mjs";
import {startSkiffMCP} from "./skiff-mcp.mjs";
const reviewModes=[["pi","prompt"],["pi","full_auto"],["agy","prompt"],["agy","full_auto"]];
test("Core approval conflict revokes only an expired turn and never executes the action",async t=>{
  let expired=false,reviews=0,actions=0;
  const core=createServer(async(req,res)=>{
    for await(const _ of req){}
    if(req.url==="/internal/v1/approvals")reviews++;else actions++;
    res.statusCode=409;
    res.end(JSON.stringify(expired?{code:"APPROVAL_EXPIRED"}:{code:"DUPLICATE_APPROVAL_ITEM",error:"approval expired"}));
  });
  core.listen(0,"127.0.0.1");await once(core,"listening");
  const callback="http://127.0.0.1:"+core.address().port;
  const mcp=await startSkiffMCP({callback,log(){}});
  t.after(async()=>{await mcp.close();core.closeAllConnections();core.close()});
  for(const [engine,mode] of reviewModes)for(expired of [false,true]){
    const grant={engine,turn_id:"turn",allowed_tools:["send_connector_message","update_project_task"]};
    const token=mcp.issueGrant(grant),ctx=mcp.turnContext(token);
    let stopped=false,revoked=false;
    ctx.requireReviews({mode,seconds:2},()=>{revoked=true;stopped=true});
    const params={name:"use_action",arguments:mode==="prompt"?{action:"tasks.update",input:{task_code:"T-001",status:"done"}}:
      {action:"connectors.send",input:{connector_id:"a".repeat(32),text:"test"}}};
    const rpc=method=>fetch(mcp.url,{method:"POST",headers:{Authorization:"Bearer "+token},
      body:JSON.stringify({jsonrpc:"2.0",id:1,method,params})});
    const {result:reply}=await (await rpc("tools/call")).json();
    assert.equal(reply.isError,true);
    assert.match(reply.content[0].text,expired?/409: APPROVAL_EXPIRED/:/403:/);
    assert.equal(stopped,expired);
    assert.equal(revoked,expired);
    assert.equal((await rpc("tools/list")).status,expired?401:200);
    mcp.revokeGrant(token);
  }
  assert.equal(reviews,8);assert.equal(actions,0);
});

test("only prompt and full_auto are valid",()=>{
  assert.deepEqual(approvalConfig({}),{mode:"prompt",seconds:150});
  assert.throws(()=>approvalConfig({CLOUD_CLI_APPROVAL_MODE:"agent"}));
});
