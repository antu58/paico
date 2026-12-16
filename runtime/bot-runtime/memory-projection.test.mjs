import test from "node:test";
import assert from "node:assert/strict";
import { DatabaseSync } from "node:sqlite";
import { copyHistory } from "./external-cli.mjs";
import { mkdtemp, mkdir, writeFile, appendFile, rm, readdir, readFile, symlink, link, rename, truncate } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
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

const agyBase=".gemini/antigravity-cli";
const agyDB=agyBase+"/conversations/"+ref+".db";
const agyLog=agyBase+"/brain/"+ref+"/.system_generated/logs/transcript_full.jsonl";
const copyOptions={checkAbort(){},async checkQuota(){}};
const clock="2026-01-01T00:00:00Z";
function agyInput(prompt){
  return "<USER_REQUEST>\n"+prompt+"\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nfixture\n</ADDITIONAL_METADATA>";
}
async function agyTurn(root,prompt,extra=[]){
  const dbFile=join(root,agyDB),logFile=join(root,agyLog);
  await mkdir(dirname(dbFile),{recursive:true});await mkdir(dirname(logFile),{recursive:true});
  const db=new DatabaseSync(dbFile);
  let records="";
  try{
    db.exec("PRAGMA journal_mode=WAL; CREATE TABLE IF NOT EXISTS trajectory_meta(cascade_id TEXT,trajectory_id TEXT);"+
      "CREATE TABLE IF NOT EXISTS steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB)");
    let i=db.prepare("SELECT count(*) AS n FROM steps").get().n;
    if(!i)db.prepare("INSERT INTO trajectory_meta VALUES(?,?)").run(ref,"fixture-trajectory");
    const add=db.prepare("INSERT INTO steps VALUES(?,?,?,0,?)");
    for(const [code,type,source,content,{dbStatus=3,...details}={},payload=content] of [
      [14,"USER_INPUT","USER_EXPLICIT",agyInput(prompt),{},prompt],...extra,
      [15,"PLANNER_RESPONSE","MODEL","fixture answer",{model:"fixture"}],
    ]){
      add.run(i,code,dbStatus,Buffer.from("fixture:"+payload));
      records+=JSON.stringify({type,source,status:"DONE",step_index:i++,created_at:clock,content,...details})+"\n";
    }
  }finally{db.close()}
  await appendFile(logFile,records);
}

test("Agy native pair: 20 turns, one full, 19 silent, one changed line; no cross-audience reuse",async t=>{
  const parent=await mkdtemp(join(tmpdir(),"agy-pair-"));
  t.after(()=>rm(parent,{recursive:true,force:true}));
  const body={...fixture(),engine:"agy"},empty=botTurnRules({...body,memory:""});
  let state,previousRoot;
  for(let i=0;i<=20;i++){
    const home=join(parent,"home-"+i),root=join(parent,"published-"+i);
    if(previousRoot)await copyHistory("agy",previousRoot,home,copyOptions,ref);
    const previous=previousRoot&&await nativeMemoryProof(home,"agy",ref);
    if(i===20)body.memory=body.memory.replace("第42个项目的周报先列风险，再列下一步。","第42个项目的周报先列结论。");
    const plan=memoryProjection(body,state,previous),rules=botTurnRules(body,false,plan);
    assert.equal(plan.mode,i===0?"full":i<20?"none":"delta");
    if(!i)assert.match(rules,/第60个项目/);
    else if(i<20)assert.equal(rules,empty);
    else {
      assert.deepEqual(plan.delta.previous_lines,[{line:44,remove:1,insert:["- 2026-01-01 第42个项目的周报先列结论。"]}]);
      assert.doesNotMatch(rules,/先列风险/);
    }
    const prompt=rules+"\n\nturn "+i;
    await agyTurn(home,prompt,i?[]:[
      [15,"PLANNER_RESPONSE","MODEL",undefined,{model:"fixture",tool_calls:[{name:"memory",args:{}}]},"call"],
      [132,"GENERIC","MODEL","fixture result"],
      [101,"SYSTEM_MESSAGE","SYSTEM","fixture\n<SYSTEM_MESSAGE>\nnotice\n</SYSTEM_MESSAGE>"],
    ]);
    if(!i){
      for(const path of [agyBase+"/brain/"+ref+"/scratch/artifact",agyBase+"/brain/other/data",agyBase+"/conversations/other.db",".gemini/tmp/stale"]){
        await mkdir(dirname(join(home,path)),{recursive:true});await writeFile(join(home,path),"not for this turn");
      }
    }
    await copyHistory("agy",home,root,copyOptions,ref);
    const proof=await nativeMemoryProof(root,"agy",ref,prompt,previous,"fixture answer");
    assert.ok(proof);assert.ok(!JSON.stringify(proof).includes("fixture"));
    assert.deepEqual((await readdir(root,{recursive:true})).filter(p=>p.includes(".db")||p.endsWith(".jsonl")||/other|scratch|stale/.test(p)).sort(),[agyLog,agyDB]);
    const memory=plan.checkpoint(ref,proof);
    state={ref,memory};body.external_session_id=ref;
    assert.equal(memoryProjection(body,state,proof).mode,"full","no acknowledgement yet");
    body.memory_sync.ack=checkpointID(memory);
    for(const changes of [{history_audience:"other"},{session_key:"elsewhere"},{bot_id:"other"},{user_id:"other"}])
      assert.equal(memoryProjection({...body,...changes},state,proof).mode,"full");
    assert.equal(botTurnRules({...body,external:true},false,plan),empty);
    previousRoot=root;
  }
});

test("Agy accepts paired completed MCP results only, never 132/7 or partial tool batches",async t=>{
  const parent=await mkdtemp(join(tmpdir(),"agy-tools-"));
  t.after(()=>rm(parent,{recursive:true,force:true}));
  const calls=[15,"PLANNER_RESPONSE","MODEL",undefined,{model:"fixture",tool_calls:[
    {name:"memory",args:{op:"add",text:"fixture"}},{name:"tasks",args:{op:"list"}},
  ]},"calls"];
  const result=[132,"GENERIC","MODEL","fixture result"];
  for(const [name,events] of [
    ["complete",[calls,result,result]],
    ["missing",[calls,result]],
    ["extra",[calls,result,result,result]],
    ["orphan",[result]],
    ["error",[calls,result,[...result,{dbStatus:7,status:"ERROR"}]]],
    ["false done",[calls,result,[...result,{dbStatus:7}]]],
    ["running",[calls,result,[...result,{status:"RUNNING"}]]],
    ["false success",[calls,result,[...result,{status:"ERROR"}]]],
    ["unknown",[calls,result,[...result,{dbStatus:99}]]],
  ]){
    const root=join(parent,name),body={...fixture(),engine:"agy"};
    const plan=memoryProjection(body),prompt=botTurnRules(body,false,plan)+"\n\nfixture";
    await agyTurn(root,prompt,events);
    const proof=await nativeMemoryProof(root,"agy",ref,prompt,null,"fixture answer");
    const memory=plan.checkpoint(ref,proof);
    if(name!=="complete"){
      assert.equal(proof,undefined,name);
      assert.equal(memory,undefined,name);
      assert.equal(await nativeMemoryProof(root,"agy",ref),undefined,name);
      continue;
    }
    assert.ok(memory);
    body.external_session_id=ref;
    body.memory_sync.ack=checkpointID(memory);
    const resumed=await nativeMemoryProof(root,"agy",ref);
    assert.equal(memoryProjection(body,{ref,memory},resumed).mode,"none");
    body.memory+="- 2026-01-01 fixture\n";
    const next=memoryProjection(body,{ref,memory},resumed);
    assert.equal(next.mode,"delta");
    assert.deepEqual(next.delta.previous_lines,[{line:63,remove:0,insert:["- 2026-01-01 fixture"]}]);
  }
});

test("Agy proof rejects stale, truncated, ambiguous or unpaired records",async t=>{
  const root=await mkdtemp(join(tmpdir(),"agy-stale-"));
  t.after(()=>rm(root,{recursive:true,force:true}));
  const file=join(root,agyLog),dbFile=join(root,agyDB);
  const proof=(...args)=>nativeMemoryProof(root,"agy",ref,...args);
  const prompt="fixture input\n第二行";
  await agyTurn(root,prompt);
  const first=await proof(prompt);
  assert.ok(first);
  assert.equal(await proof("fixture input"),undefined);
  assert.equal(await proof(prompt,first),undefined);
  assert.equal(await proof(prompt,null,"not this answer"),undefined);
  assert.equal(await nativeMemoryProof(root,"agy","../"+ref),undefined);
  const log=await readFile(file,"utf8");
  for(const altered of [log.slice(0,-1),log.split("\n")[0]+"\n",log.replace("USER_EXPLICIT","MODEL"),
    log.replace("USER_REQUEST","OTHER_REQUEST"),log.replace("DONE","RUNNING"),log.replace('"step_index":1','"step_index":3'),
    log.replace('"status":','"rollback":true,"status":'),log.replace("fixture input","different"),log+"not json\n"]){
    await writeFile(file,altered);assert.equal(await proof(),undefined);
  }
  await writeFile(file,log);
  for(const path of [file,dbFile]){
    await rename(path,path+".saved");
    assert.equal(await proof(),undefined);
    await writeFile(path,"");await truncate(path,(32<<20)+1);
    assert.equal(await proof(),undefined);await rm(path);
    await symlink(path+".saved",path);
    assert.equal(await proof(),undefined);
    await assert.rejects(copyHistory("agy",root,join(root,"rejected"),copyOptions,ref));
    await rm(path);await rename(path+".saved",path);
    await link(path,path+".linked");assert.equal(await proof(),undefined);await rm(path+".linked");
  }
  const brain=join(root,agyBase,"brain");
  await rename(brain,brain+".saved");await symlink(brain+".saved",brain,"dir");
  assert.equal(await proof(),undefined);
  await rm(brain);await rename(brain+".saved",brain);
  await writeFile(dbFile+"-wal","recovery");assert.equal(await proof(),undefined);await rm(dbFile+"-wal");
  await agyTurn(root,"next");
  assert.ok(await proof("next",first));
  const db=new DatabaseSync(dbFile);
  db.exec("UPDATE steps SET step_payload=CAST('new prefix:fixture input'||char(10)||'第二行' AS BLOB) WHERE idx=0");
  db.close();
  assert.equal(await proof("next",first),undefined,"old database steps rewritten");
  const other=new DatabaseSync(dbFile);
  other.exec("UPDATE trajectory_meta SET cascade_id='other'");
  other.close();
  assert.equal(await proof(),undefined);
});

test("Agy checkpoint, summary, rollback and unknown events cannot establish a baseline",async t=>{
  const parent=await mkdtemp(join(tmpdir(),"agy-boundary-"));
  t.after(()=>rm(parent,{recursive:true,force:true}));
  for(const [n,[code,type,content]] of [
    [23,"CHECKPOINT","compressed"],[101,"SYSTEM_MESSAGE","fixture\n<SYSTEM_MESSAGE>\nsummary\n</SYSTEM_MESSAGE>"],
    [101,"SYSTEM_MESSAGE","fixture\n<SYSTEM_MESSAGE>\nrollback\n</SYSTEM_MESSAGE>"],
    [101,"SYSTEM_MESSAGE","fixture\n<SYSTEM_MESSAGE>\ncompact\n</SYSTEM_MESSAGE>"],
    [99,"UNKNOWN","change"],
  ].entries()){
    const root=join(parent,String(n));
    await agyTurn(root,"first");
    const prior=await nativeMemoryProof(root,"agy",ref,"first");
    assert.ok(prior);
    await agyTurn(root,"next",[[code,type,"SYSTEM",content]]);
    assert.equal(await nativeMemoryProof(root,"agy",ref,"next",prior),undefined);
    assert.equal(await nativeMemoryProof(root,"agy",ref),undefined);
  }
});
