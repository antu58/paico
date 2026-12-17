import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { syncBuiltinESMExports } from "node:module";
import { readFile } from "node:fs/promises";
import { applyMemoryDelta, memoryProjection } from "./memory-projection.mjs";
import { botTurnRules } from "./bot-context.mjs";

const page="# Memory\n\n"+Array.from({length:60},(_,i)=>`- 2026-01-01 第${i+1}个项目的周报先列风险，再列下一步。\n`).join("");
const owner={permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",memory_audience:"owner_workbench",name:"派派"};
const sync={boot:"core-a",generation:1,current:"0"};
for(const engine of ["codex","claude","gemini","agy","zcode","copilot","cursor","kimi"]){
  test(engine+": one full, 19 silent turns, latest changes and cold recovery",()=>{
    const first={...owner,engine,model:"one",memory:page,memory_sync:sync};
    const plan=memoryProjection(first,null);
    assert.equal(plan.mode,"full");
    assert.match(botTurnRules(first,true,plan),/第42个项目/);
    const state={engine,ref:"session",version:plan.version};
    const body={...owner,engine,model:"one",external_session_id:"session",memory_sync:{...sync,seen:"0"}};
    for(let i=0;i<19;i++){
      const projection=memoryProjection(body,state);
      assert.equal(projection.mode,"none");
      assert.equal(botTurnRules(body,true,projection),botTurnRules(owner,true));
      assert.equal(JSON.stringify(body).includes("第42个项目"),false);
    }
    const delta=[{at:2,remove:0,lines:["新条目"]},{at:43,remove:1,lines:["已更正"]}];
    const changed={...body,memory_sync:{...sync,current:"20",seen:"0"},memory_delta:delta};
    const projection=memoryProjection(changed,state);
    assert.equal(projection.mode,"delta");
    assert.match(botTurnRules(changed,true,projection),/已更正/);
    assert.doesNotMatch(botTurnRules(changed,true,projection),/第42个项目/);
    assert.equal(applyMemoryDelta(page,delta),page.replace("\n\n","\n\n新条目\n").replace(/- .*第42个项目.*/,"已更正"));
    for(const extra of [{model:"two"},{engine:"other"},{external_session_id:"other"},{history_audience:"other"},{memory_sync:{...sync,boot:"core-b"}}]){
      assert.equal(memoryProjection({...body,...extra},state).mode,"need_full");
    }
    assert.equal(memoryProjection(body,null).mode,"need_full");
    assert.equal(memoryProjection(body,{...state,version:{...state.version,boot:"old"}}).mode,"need_full");
    const empty={...body,memory:""};
    assert.match(botTurnRules(empty,true,memoryProjection(empty,state)),/"memory":""/);
  });
}

test("version selection never opens, stats or lists native history",t=>{
  let calls=0;
  const forbidden=()=>{ calls++; throw new Error("unexpected filesystem probe") };
  try{
    for(const name of ["open","readFile","readdir","lstat","stat","access","realpath"]){
      t.mock.method(fs.promises,name,forbidden);
      t.mock.method(fs,name+"Sync",forbidden);
    }
    t.mock.method(fs,"createReadStream",forbidden);
    syncBuiltinESMExports();
    for(const engine of ["codex","claude","agy","gemini","copilot","cursor","kimi","zcode"]){
      const first={...owner,engine,memory_sync:sync,memory:page};
      const {version}=memoryProjection(first,null);
      const next={...owner,engine,external_session_id:"session",memory_sync:{...sync,seen:"0"}};
      assert.equal(memoryProjection(next,{engine,ref:"session",version}).mode,"none");
      assert.equal(memoryProjection(next,null).mode,"need_full");
    }
    assert.equal(calls,0);
  }finally{
    t.mock.restoreAll();
    syncBuiltinESMExports();
  }
});

test("no private transcript or database access from projection, telemetry or resume selection",async()=>{
  for(const name of ["memory-projection","external-cli","external-chat","cloud-agents"]){
    const source=await readFile(new URL(`./${name}.mjs`,import.meta.url),"utf8");
    assert.doesNotMatch(source,/node:sqlite|protobuf|\.jsonl|trajectory_meta|transcript_full|token_count|\.db\b|\.system_generated|nativeMemoryProof/);
    if(name==="memory-projection")assert.doesNotMatch(source,/node:fs|readFile|readdir|lstat|spawn/);
  }
  assert.throws(()=>applyMemoryDelta(page,[{at:1000,remove:1,lines:[]}]));
});
