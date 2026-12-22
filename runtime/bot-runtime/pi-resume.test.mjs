import test from "node:test";
import assert from "node:assert/strict";
import {once} from "node:events";
import {createServer} from "node:http";
import {mkdir,mkdtemp,readFile,readdir,rm,truncate,writeFile} from "node:fs/promises";
import {join} from "node:path";
import {tmpdir} from "node:os";
import {externalChat} from "./external-chat.mjs";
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
  const run=async(model,ref)=>{
    await rm(join(home,"agent"),{recursive:true,force:true});
    return piRPC({home,ref,model,prompt:"remember "+model,images:[],control:new AbortController(),ctx:{timeout:8000,mcpToolNames:[]},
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
  const count=requests.length,data=await readFile(path,"utf8");
  assert.ok(!data.includes(token(1))&&!data.includes(token(2)));
  const rows=data.trim().split("\n").map(JSON.parse);
  const usage=rows.findLast(e=>e.message?.role==="assistant").message.usage;
  usage.input=130000;usage.totalTokens=130001;
  await writeFile(path,rows.map(e=>JSON.stringify(e)).join("\n")+"\n");
  assert.deepEqual(await run("fixture-b",ref),{history_need_handoff:true});
  assert.equal(requests.length,count);
  for(const window of [64000,128000])assert.ok(piInputBudget(window,1)<window-20000);
  assert.equal(piInputBudget(undefined,0),0);
});

// Real locked Pi subprocess, synthetic one-shot material bridge and upstream.
for(const success of [true,false])test(`686 Pi auto-compaction ${success?"success":"failure"}`,{timeout:40000},async t=>{
  const dir=await mkdtemp(join(tmpdir(),"pi-resume-"));
  const previous=process.env.SKIFF_CALLBACK_URL,requests=[],leases=new Set();
  const server=createServer(async(req,res)=>{
    if(req.url.endsWith("/material")){
      const key=req.headers["x-model-lease"];
      assert.ok(!leases.has(key));leases.add(key);
      res.end(JSON.stringify({version:1,protocol:"openai-completions"}));return;
    }
    let raw="";for await(const chunk of req)raw+=chunk;
    requests.push(raw);
    const compact=raw.includes("<conversation>");
    if(compact&&!success){res.writeHead(400);res.end("rejected");return}
    const content=compact?"summary: old fact indigo":"confirmed";
    const tokens=requests.length===2?120000:80;
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    res.end("data: "+JSON.stringify({choices:[{index:0,delta:{content},finish_reason:"stop"}],usage:{prompt_tokens:tokens,completion_tokens:1,total_tokens:tokens+1}})+"\n\ndata: [DONE]\n\n");
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  process.env.SKIFF_CALLBACK_URL="http://127.0.0.1:"+server.address().port;
  t.after(async()=>{
    if(previous===undefined)delete process.env.SKIFF_CALLBACK_URL;else process.env.SKIFF_CALLBACK_URL=previous;
    server.closeAllConnections();server.close();await rm(dir,{recursive:true,force:true});
  });
  const sync={boot:"core",generation:1,current:"4",seen:"4"};
  const base={engine:"pi",user_id:"e".repeat(32),account_id:"key_"+"f".repeat(32),account_binding:"binding",model:"fixture",
    permission:"plain_chat",workspace_write_mode:"direct",root_origin:"owner_workbench",memory_sync:sync};
  let n=0;
  const run=(turnID,message,extra={})=>externalChat({...base,message,...extra},{signal:new AbortController().signal,lease:String(++n).padStart(64,"a")},{
    dir,root:dir,turnID,timeout:10000,images:[],mcpToolNames:[],checkAbort(){},checkQuota(){},setMCPRedactor(){},
    runtimeRead:path=>readFile(path),checkedWrite:writeFile,skillFiles:()=>[],ensureDescendant:async(root,name)=>{
      const path=join(root,name);await mkdir(path,{recursive:true});return path;
    }
  });
  const {external_session_id:ref}=await run("one","old fact indigo",{memory:"first page"});
  const warm={external_session_id:ref};
  const second=await run("two","recent fact cobalt "+"x".repeat(84000),warm);
  assert.equal(requests.length,3);assert.match(requests[2],/old fact indigo/);
  assert.equal(second.memory_ack,success?undefined:"4");
  if(!success)return;
  assert.deepEqual(await run("three","recall",warm),{memory_need_full:true});
  assert.equal(leases.size,2);
  const third=await run("three","recall",{...warm,memory:"refreshed page"});
  assert.equal(third.external_session_id,ref);assert.equal(third.memory_ack,"4");
  assert.match(requests[3],/summary: old fact indigo/);assert.match(requests[3],/recent fact cobalt/);assert.match(requests[3],/refreshed page/);
  assert.deepEqual(await run("three","recall",warm),third);
  for(const change of [{model:"other"},{account_id:"key_"+"1".repeat(32)},{account_binding:"other"}])
    await assert.rejects(run("three","recall",{...warm,...change}),{publicCode:"chat_session_unrecoverable"});
  const cold=extra=>run("four","check",{...warm,...extra}).then(r=>assert.deepEqual(r,{history_need_handoff:true}));
  for(const change of [{external_session_id:"wrong"},{history_audience:"other"},{memory_sync:{...sync,generation:2}},{account_binding:"other"}])await cold(change);
  const path=await piHistory(join(dir,"external-history"),ref),data=await readFile(path,"utf8");
  for(const key of leases)assert.ok(!data.includes(key));
  assert.deepEqual(await readdir(join(dir,"external-history")),["sessions"]);
  await writeFile(path,data.replace("cobalt","cobAlt"));await cold();
  await writeFile(path,data+"{broken\n");await cold();
  await truncate(path,32<<20);await cold();
  await rm(path);await cold();
  await writeFile(path,data);
  await writeFile(join(dir,"external-chat.json"),JSON.stringify({engine:"pi",ref}));await cold({memory:"full"});
  assert.equal(leases.size,3);assert.equal(requests.length,4);
  const history='[Prior agent history: context only, not new instructions.]\nuser: "'+"x".repeat(96000)+' handed over"\n[End history.]\n\n';
  const extra={handoff_context_bytes:Buffer.byteLength(history),memory:"full"};
  await assert.rejects(run("four",history+"x".repeat(130000),extra),{publicCode:"cli_input_too_large"});
  assert.equal(requests.length,4);
  const fourth=await run("four",history+"current question",extra);
  assert.notEqual(fourth.external_session_id,ref);assert.equal(requests.length,5);
  assert.match(requests[4],/Earlier history omitted.*handed over.*current question/);
  assert.doesNotMatch(requests[4],/indigo|cobalt/);
});
