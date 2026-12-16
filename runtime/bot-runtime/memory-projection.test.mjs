import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, mkdir, writeFile, appendFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { botTurnRules } from "./bot-context.mjs";
import { checkpointID, memoryProjection, nativeMemoryProof } from "./memory-projection.mjs";

const ref="synthetic-thread";
function fixture(){
  const memory="# Memory\n\n"+Array.from({length:60},(_,n)=>"- 2026-01-01 第"+(n+1)+"个项目的周报先列风险，再列下一步。\n").join("");
  return {name:"小派",profile_notes:"协助整理项目。",user_id:"sample",bot_id:"pai",session_key:"sample-chat",
    permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",memory_audience:"owner_workbench",
    engine:"codex",memory,memory_sync:{epoch:1,seen:"0",current:"0"}};
}

test("native proof + committed checkpoint: one full, 19 silent, then a private diff",async t=>{
  const root=await mkdtemp(join(tmpdir(),"memory-projection-"));
  t.after(()=>rm(root,{recursive:true,force:true}));
  const dir=join(root,".codex/sessions"),file=join(dir,"rollout-"+ref+".jsonl");
  const row=value=>JSON.stringify(value)+"\n";
  await mkdir(dir,{recursive:true});
  await writeFile(file,row({type:"session_meta",payload:{id:ref}}));
  const body=fixture(),empty=botTurnRules({...body,memory:""},true);
  let state;
  for(let i=0;i<20;i++){
    const proof=await nativeMemoryProof(root,"codex",ref);
    const projection=memoryProjection(body,state,proof);
    assert.equal(projection.mode,i?"none":"full");
    const rules=botTurnRules(body,true,projection);
    if(i)assert.equal(rules,empty);else assert.match(rules,/第60个项目/);
    const prompt=rules+"\n\ninput "+i;
    await appendFile(file,row({type:"response_item",payload:{role:"user",content:[{type:"input_text",text:prompt}]}}));
    const evidence=await nativeMemoryProof(root,"codex",ref,prompt,i?proof:null);
    const memory=projection.checkpoint(ref,evidence);
    assert.ok(memory);
    assert.ok(!JSON.stringify(memory).includes("周报"));
    state=JSON.parse(JSON.stringify({engine:"codex",ref,memory}));
    body.external_session_id=ref;
    assert.equal(memoryProjection(body,state,evidence).mode,"full","history alone is not a committed reply");
    body.memory_sync.ack=checkpointID(memory);
  }
  const proof=await nativeMemoryProof(root,"codex",ref);
  for(const extra of [{session_key:"new"},{model:"new"},{history_audience:"other"},{engine:"claude"},
      {external_session_id:"other"},{handoff_context_bytes:1},{memory:"new\n".repeat(100)}])
    assert.equal(memoryProjection({...body,...extra},state,proof).mode,"full");
  for(const extra of [{epoch:2},{seen:"9"},{gap:true},{ack:"invalid"}])
    assert.equal(memoryProjection({...body,memory_sync:{...body.memory_sync,...extra}},state,proof).mode,"full");
  assert.equal(memoryProjection(body,state,null).mode,"full");
  assert.equal(memoryProjection(body,{...state,memory:{...state.memory,lines:[]}},proof).mode,"full");
  body.memory_sync.current="1";
  body.memory=body.memory.replace("第42个项目的周报先列风险，再列下一步。","新事实");
  const plan=memoryProjection(body,state,proof);
  assert.equal(plan.mode,"delta");
  assert.deepEqual(plan.delta.previous_lines,[{line:44,remove:1,insert:["- 2026-01-01 新事实"]}]);
  const delta=botTurnRules(body,true,plan);
  assert.doesNotMatch(delta,/周报/);
  assert.match(delta,/新事实/);
  await appendFile(file,row({type:"compacted"})+row({type:"response_item",payload:{role:"user",content:[{text:delta}]}}));
  const compressed=await nativeMemoryProof(root,"codex",ref,delta,proof);
  assert.equal(plan.checkpoint(ref,compressed),undefined);
  assert.equal(memoryProjection(body,state,compressed).mode,"full");
  await rm(file);
  assert.equal(await nativeMemoryProof(root,"codex",ref),undefined);
});

test("managed lines participate without events; removal carries positions, not old values",()=>{
  const body=fixture(),proof={hash:"verified"};
  body.memory+="<!-- managed -->\n保密旧值\n";
  const memory=memoryProjection(body).checkpoint(ref,proof);
  body.external_session_id=ref;
  body.memory_sync.ack=checkpointID(memory);
  body.memory=body.memory.replace("保密旧值\n","");
  const delta=memoryProjection(body,{ref,memory},proof);
  assert.equal(delta.mode,"delta");
  assert.doesNotMatch(JSON.stringify(delta),/保密旧值/);
  assert.equal(botTurnRules({...body,external:true},true,delta),botTurnRules({...body,memory:""},true));
});

test("Claude transcript proof is scoped, appended, and invalidated by compaction",async t=>{
  const root=await mkdtemp(join(tmpdir(),"memory-proof-"));
  t.after(()=>rm(root,{recursive:true,force:true}));
  const dir=join(root,".claude/projects/test"),file=join(dir,ref+".jsonl");
  await mkdir(dir,{recursive:true});
  const item=JSON.stringify({sessionId:ref,type:"user",message:{role:"user",content:"test prompt"}})+"\n";
  await writeFile(file,item);
  const proof=await nativeMemoryProof(root,"claude",ref,"test prompt");
  assert.ok(proof);
  assert.equal(await nativeMemoryProof(root,"claude",ref,"test prompt",proof),undefined);
  await appendFile(file,'{"type":"system","subtype":"compact_boundary"}\n');
  assert.equal(await nativeMemoryProof(root,"claude",ref,"test prompt"),undefined);
  assert.equal(await nativeMemoryProof(root,"agy",ref),undefined);
});
