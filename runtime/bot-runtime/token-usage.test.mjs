import test from "node:test";
import assert from "node:assert/strict";
import { piUsageEvent, usageReporter } from "./token-usage.mjs";

test("Pi tool loops and compaction accumulate only assistant usage, including cache reads and writes",async()=>{
  const reports=[];
  const report=usageReporter({engine:"pi",model:"test"},snapshot=>{reports.push(snapshot);throw Error("offline")});
  report(undefined);
  report({input:0,output:0});
  report({input:-1,output:3});
  for(const e of [
    {type:"message_end",message:{role:"toolResult",usage:{input:9,output:2}}},
    {type:"message_end",message:{role:"assistant",stopReason:"toolUse",usage:{input:3,cacheRead:7,cacheWrite:5,output:4}}},
    {type:"compaction_end",result:{usage:{input:1,output:8}}},
    {type:"message_end",message:{role:"assistant",stopReason:"stop",usage:{input:2,output:2}}}
  ])piUsageEvent(e,report,"openai");
  await Promise.resolve();
  assert.deepEqual(reports.map(u=>[u.seq,u.input_tokens,u.output_tokens,u.final]),[[1,15,4,false],[2,16,12,false],[3,18,14,true]]);
});

test("Agy missing or incomplete usage is absent; cached tokens are already input",async()=>{
  const reports=[];
  const report=usageReporter({engine:"agy"},data=>reports.push(data));
  for(const u of [null,{}, {input_tokens:10},{input_tokens:0,output_tokens:0},{input_tokens:10,cached_input_tokens:9,output_tokens:4,total_tokens:17}])report(u,"google",true);
  await Promise.resolve();
  assert.deepEqual(reports,[{model:"",seq:1,input_tokens:10,output_tokens:7,final:true}]);
});
