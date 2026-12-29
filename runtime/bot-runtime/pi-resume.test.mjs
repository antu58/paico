import test from "node:test";
import assert from "node:assert/strict";
import {once} from "node:events";
import {createServer} from "node:http";
import {readFile,rm,writeFile,mkdtemp} from "node:fs/promises";
import {join} from "node:path";
import {piHistory,piRPC,piInputBudget} from "./pi-rpc.mjs";
import {piHome} from "./pi-models.mjs";
import {zstdDecompressSync} from "node:zlib";

test("686 locked Codex RPC: same-API switch strips signatures, keeps paired calls, rejects oversized projection", {timeout:30000},async t=>{
  const home=await piHome("a".repeat(32),"oauth_openai-codex"),requests=[];
  const previous=process.env.SKIFF_CALLBACK_URL;
  const token=n=>"synthetic."+Buffer.from(JSON.stringify({"https://api.openai.com/auth":{chatgpt_account_id:"fixture"}})).toString("base64url")+"."+n;
  let key=token(1);
  const server=createServer(async(req,res)=>{
    if(req.method!=="POST"){res.writeHead(400);res.end();return}
    assert.equal(req.headers.authorization,"Bearer "+key);
    const chunks=[];for await(const chunk of req)chunks.push(chunk);
    const bytes=Buffer.concat(chunks);
    const body=JSON.parse(req.headers["content-encoding"]==="zstd"?zstdDecompressSync(bytes):bytes);
    requests.push(body);
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    const emit=(type,data)=>res.write("data: "+JSON.stringify({type,...data})+"\n\n");
    const item=value=>{
      emit("response.output_item.added",{item:value});
      emit("response.output_item.done",{item:value});
    };
    if(requests.length===1){
      item({type:"reasoning",id:"rs_private",encrypted_content:"signed-private",summary:[]});
      item({type:"function_call",call_id:"call_686",id:"fc_old",name:"unavailable",arguments:"{}"});
    }else{
      const msg={type:"message",id:"msg",role:"assistant",content:[]};
      emit("response.output_item.added",{item:msg});
      emit("response.content_part.added",{part:{type:"output_text",text:""}});
      emit("response.output_text.delta",{delta:"indigo"});
      emit("response.output_item.done",{item:{...msg,content:[{type:"output_text",text:"indigo",annotations:[]}]}});
    }
    emit("response.completed",{response:{status:"completed",usage:{input_tokens:20,output_tokens:1,total_tokens:21}}});res.end();
  });
  server.on("upgrade",(_,socket)=>socket.destroy());
  server.listen(0,"127.0.0.1");await once(server,"listening");
  process.env.SKIFF_CALLBACK_URL="http://127.0.0.1:"+server.address().port;
  t.after(async()=>{
    if(previous===undefined)delete process.env.SKIFF_CALLBACK_URL;else process.env.SKIFF_CALLBACK_URL=previous;
    server.closeAllConnections();server.close();await rm(home,{recursive:true,force:true});
  });
  const run=async(model,ref,prompt="remember "+model,fitPrompt,base=home)=>{
    await rm(join(base,"agent"),{recursive:true,force:true});
    return piRPC({home:base,ref,model,prompt,fitPrompt,images:[],control:new AbortController(),ctx:{timeout:8000,mcpToolNames:[]},
      account:{provider:"openai-codex",protocol:"openai-codex-responses",apiKey:key,thinking:"off"}});
  };
  const {ref}=await run("fixture-a");
  const path=await piHistory(home,ref);
  assert.match(await readFile(path,"utf8"),/signed-private/);
  key=token(2);
  assert.equal((await run("fixture-b",ref)).ref,ref);
  const second=requests.at(-1);
  assert.equal(second.model,"fixture-b");
  assert.match(JSON.stringify(second.input),/remember fixture-a/);
  assert.doesNotMatch(JSON.stringify(second.input),/rs_private|signed-private|fc_old/);
  assert.deepEqual(second.input.filter(e=>e.type?.startsWith("function_call")).map(e=>[e.type,e.call_id]),
    [["function_call","call_686"],["function_call_output","call_686"]]);
  assert.equal((await run("fixture-a",ref)).ref,ref);
  assert.match(JSON.stringify(requests.at(-1).input),/remember fixture-b/);
  // 40K CJK costs ~40K tokens but 120K bytes. Resume without double-injecting history.
  const before=requests.length;
  assert.equal((await run("fixture-a",ref,"字".repeat(40000))).ref,ref);
  assert.equal(requests.length,before+1);
  const count=requests.length,data=await readFile(path,"utf8");
  assert.deepEqual(await run("fixture-a",ref,"full injection",()=>{throw Error("cannot combine projections")}),{history_need_handoff:true});
  await assert.rejects(run("fixture-a",undefined,"字".repeat(300000),undefined,await mkdtemp(join(home,"projection-"))),{publicCode:"cli_input_too_large"});
  assert.equal(requests.length,count);
  assert.ok(!data.includes(token(1))&&!data.includes(token(2)));
  const rows=data.trim().split("\n").map(JSON.parse);
  const usage=rows.findLast(e=>e.message?.role==="assistant").message.usage;
  usage.input=130000;usage.totalTokens=130001;
  await writeFile(path,rows.map(e=>JSON.stringify(e)).join("\n")+"\n");
  assert.deepEqual(await run("fixture-b",ref),{history_need_handoff:true});
  assert.deepEqual(await run("fixture-a",ref),{history_need_handoff:true});
  assert.equal(requests.length,count);
  for(const window of [64000,128000])assert.ok(piInputBudget(window,1)<window-20000);
  assert.equal(piInputBudget(undefined,0),0);
});
