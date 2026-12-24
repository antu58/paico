// Real MCP, scoped to the live Core turn supplied on stdin.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { startSkiffMCP } from '../../runtime/bot-runtime/skiff-mcp.mjs';

const {callback,query,...turn}=JSON.parse(readFileSync(0));
const bridge=await startSkiffMCP({callback,log(){}});
const grant=bridge.issueGrant({...turn,permission:'plain_chat',memory_audience:'owner_workbench'});
bridge.turnContext(grant).requireReviews({mode:'prompt',seconds:3});
let id=0;
async function rpc(method,name,args){
  const res=await fetch(bridge.url,{method:'POST',headers:{Authorization:'Bearer '+grant},
    body:JSON.stringify({jsonrpc:'2.0',id:++id,method,params:{name,arguments:args}})});
  return (await res.json()).result;
}
try {
  const {tools}=await rpc('tools/list');
  const direct=turn.workspace_write_mode==='direct',action='working_folders.request_grant';
  for(const name of ['find_actions','use_action','send_card'])assert.ok(tools.some(t=>t.name===name));
  assert.equal(JSON.stringify(tools).includes(action),direct);
  const found=await rpc('tools/call','find_actions',{query});
  const hits=JSON.parse(found.content[0].text).actions??[];
  const paths=['~/Desktop/Project','~/Documents'];
  const request=()=>rpc('tools/call','use_action',{action,input:{node_id:'desk',paths,reason:query}});
  const work={to:'device:desk',description:query,local_path:paths[0]};
  if(direct){
    assert.equal(hits[0]?.action,action);
    assert.deepEqual(hits[0].inputSchema.required,['paths','reason']);
    const blocked=await rpc('tools/call','send_card',work);
    assert.equal(blocked.structuredContent?.code,'folder_grant_required');
    assert.equal(blocked.structuredContent.action,action);
    assert.equal(blocked.structuredContent.node_id,'desk');
    const card=await request();
    assert.match(card.content[0].text,/^HTTP 202: /);
    const data=JSON.parse(card.content[0].text.slice(10));
    assert.equal(data.status,'needs-you');
    assert.equal(data.device,'desk');
    process.stdout.write(JSON.stringify({task_id:data.task_id,activity_id:data.activity_id}));
  }else{
    assert.ok(!hits.some(h=>h.action===action));
    assert.equal((await request()).isError,true);
    const result=await rpc('tools/call','send_card',work);
    assert.match(result.content[0].text,/^HTTP 202: /);
  }
} finally {await bridge.close()}
