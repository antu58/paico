import {fixtureFuel} from "./test-fixtures/fuel.mjs";
import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { access, mkdir, mkdtemp, readFile, readdir, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { assistantTextStream, redactedTextProjection } from "./chat-stream.mjs";
import { redactor } from "./cloud-agents.mjs";

test("stream redaction holds split credentials and replaces sanitized prefixes",()=>{
  const literals=["private token value","fixture-login-private","/private/host/path"];
  const frames=[],projection=redactedTextProjection(frame=>frames.push(frame),redactor(literals,[]),()=>literals);
  projection.update("你好");
  assert.deepEqual(frames,[{type:"delta",delta:"你好"}]);
  for(const text of ["你好 private ","你好 private token ","你好 private token value ","你好 private token value fixture-login-","你好 private token value fixture-login-private ","你好 private token value fixture-login-private https://user:password@","你好 private token value fixture-login-private https://user:password@host 后续"]){projection.update(text)}
  projection.update("你好 private token value fixture-login-private https://user:password@host 后续",true);
  const serialized=JSON.stringify(frames);
  for(const secret of ["private token","fixture-login-","user:password"])assert.ok(!serialized.includes(secret),secret);
  const final=frames.reduce((text,frame)=>frame.type==="snapshot"?frame.text:text+frame.delta,"");
  assert.equal(final,"你好 [redacted] [redacted] https://[redacted]@host 后续");
});

test("Pi text projection excludes thinking/tool data and resets after a tool turn",()=>{
  const frames=[];
  const event=assistantTextStream(frame=>frames.push(frame));
  const update=assistantMessageEvent=>event({type:"message_update",assistantMessageEvent});
  event({type:"message_start",message:{role:"assistant"}});
  update({type:"thinking_delta",delta:"private reasoning"});
  update({type:"text_start",contentIndex:0});
  update({type:"text_delta",delta:"你"});
  update({type:"text_delta",delta:"好"});
  update({type:"text_start",contentIndex:2});
  update({type:"text_delta",delta:"！"});
  update({type:"toolcall_delta",delta:"private tool arguments"});
  event({type:"message_start",message:{role:"toolResult"}});
  event({type:"message_start",message:{role:"assistant"}});
  update({type:"text_start",contentIndex:0});
  update({type:"text_delta",delta:"最终答复"});
  assert.deepEqual(frames,[...['你','好','\n','！'].map(delta=>({type:"delta",delta})),
    {type:"snapshot",text:""},{type:"delta",delta:"最终答复"}]);
});

const listen=async server=>{server.listen(0,"127.0.0.1");await once(server,"listening");return "http://127.0.0.1:"+server.address().port};
const close=server=>new Promise(resolve=>{server.close(resolve);server.closeAllConnections()});
const secret="fixture-runtime-secret".repeat(3);
const piPath=process.env.SKIFF_TEST_BUNDLED_PI||await access("/Applications/派派协作.app/Contents/Resources/app/bin/pi").then(()=>"/Applications/派派协作.app/Contents/Resources/app/bin/pi",()=>"/Applications/轻舟.app/Contents/Resources/app/bin/pi");

function framesReader(response){
  const reader=response.body.getReader(),decoder=new TextDecoder(),frames=[];
  let buffer="";
  return {frames,read:async()=>{
    const {value,done}=await reader.read();
    buffer+=decoder.decode(value,{stream:!done});
    let newline;
    while((newline=buffer.indexOf("\n"))>=0){frames.push(JSON.parse(buffer.slice(0,newline)));buffer=buffer.slice(newline+1)}
    return done;
  }};
}

// Exercise the real installed Pi JSONL subprocess and delayed upstream SSE,
// not a synthetic typewriter fed by an already-completed reply.
test("real Pi HTTP runtime streams, aborts the exact turn, and continues without stale frames",{timeout:60000},async t=>{
  try{await access(piPath)}catch{t.skip("Set SKIFF_TEST_BUNDLED_PI for real Pi runtime integration");return}
  const root=await realpath(await mkdtemp(join(tmpdir(),"skiff-chat-stream-")));
  let release;
  const finalGate=new Promise(resolve=>{release=resolve});
  let releaseNext,oldClosed=false;
  const nextGate=new Promise(resolve=>{releaseNext=resolve});
  let callbackURL,calls=0;
  const callback=http.createServer(async(req,res)=>{
    const chunks=[];for await(const chunk of req)chunks.push(chunk);
    const json=(status,value)=>{res.writeHead(status,{"Content-Type":"application/json"});res.end(JSON.stringify(value))};
    if(req.url==="/internal/v1/cloud-storage/lease")return json(200,{lease:"fixture"});
    if(req.url==="/internal/v1/cloud-storage/release"||req.url==="/internal/v1/cloud-storage/check")return json(200,{});
    if(req.url!=="/v1/chat/completions")return json(404,{error:"unexpected endpoint"});
    assert.equal(req.headers.authorization,"Bearer fixture-fuel-token");
    calls++;
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    const send=(delta,finish_reason)=>res.write("data: "+JSON.stringify({id:"fixture",object:"chat.completion.chunk",created:1,model:"model",choices:[{index:0,delta,finish_reason}]})+"\n\n");
    const input=JSON.stringify(JSON.parse(Buffer.concat(chunks)).messages.at(-1));
    if(input.includes("Wait for abort")){
      send({role:"assistant",content:"停"},null);
      // A real Pi RPC abort must end the upstream SSE connection, not wait
      // for the model to finish or allow this answer to reach the next turn.
      await once(res,"close");oldClosed=true;return;
    }
    if(input.includes("Next prompt")){
      send({role:"assistant",content:"新"},null);
      await nextGate;
      send({content:"轮"},null);
    }else{
      send({role:"assistant",content:"你"},null);
      await finalGate;
      send({content:"好"},null);
    }
    send({},"stop");
    res.end("data: [DONE]\n\n");
  });
  callbackURL=await listen(callback);
  const reservation=http.createServer();
  const runtimeURL=await listen(reservation);await close(reservation);
  const bin=join(root,"bin");await mkdir(bin);
  await writeFile(join(bin,"pi"),"#!/bin/sh\nexec '"+piPath.replaceAll("'","'\\''")+"' \"$@\"\n",{mode:0o700});
  const child=spawn(process.execPath,[fileURLToPath(new URL("./service.mjs",import.meta.url))],{
    // An existing deployment using only the legacy credential must still work.
    env:{...process.env,PATH:bin+":"+process.env.PATH,WORKSPACE_ROOT:root,BOT_RUNTIME_SECRET:"",PI_RUNTIME_SECRET:secret,SKIFF_CALLBACK_URL:callbackURL,PI_PORT:new URL(runtimeURL).port,PI_TURN_SECONDS:"30"},stdio:["ignore","ignore","pipe"]
  });
  let stderr="";child.stderr.setEncoding("utf8").on("data",chunk=>stderr+=chunk);
  try{
    let ready=false;
    for(let n=0;n<100;n++){
      if(await fetch(runtimeURL+"/healthz").then(r=>r.ok).catch(()=>false)){ready=true;break}
      await new Promise(resolve=>setTimeout(resolve,50));
    }
    assert.ok(ready,stderr);
    for (const route of ["/worker","/worker/abort","/worker/cleanup"]) {
      const response=await fetch(runtimeURL+route,{method:"POST",headers:{Authorization:"Bearer "+secret,"Content-Type":"application/json"},body:"{}"});
      assert.equal(response.status,404,route);
    }
    const payload={user_id:"a".repeat(32),bot_id:"b".repeat(32),session_key:"c".repeat(64),token:"d".repeat(64),turn_id:"e".repeat(32),name:"Test",persona:"Test",memory:"",message:"Reply hello",permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",skills:[]};
    const post=(route,body,accept="application/json")=>fetch(runtimeURL+route,{method:"POST",headers:{Authorization:"Bearer "+secret,"Content-Type":"application/json",Accept:accept},body:JSON.stringify(body),signal:AbortSignal.timeout(20000)});
    const request=(accept,overrides={})=>post("/chat",{...payload,...fixtureFuel(callbackURL),...overrides},accept);
    const abort=async turnID=>{
      const response=await post("/chat/abort",{user_id:payload.user_id,session_key:payload.session_key,turn_id:turnID});
      assert.equal(response.status,200);return response.json();
    };
    const result=await request("application/x-ndjson");
    assert.equal(result.status,200,stderr);
    assert.match(result.headers.get("content-type"),/application\/x-ndjson/);
    const {frames,read}=framesReader(result);
    while(!frames.length)assert.equal(await read(),false);
    assert.deepEqual(frames,[{type:"delta",delta:"你"}]);
    release();
    while(!await read()){}
    assert.deepEqual(frames,[{type:"delta",delta:"你"},{type:"delta",delta:"好"},{type:"result",body:{text:"你好"}}]);
    // The same turn's retry cache returns the original JSON contract and
    // does not re-infer or turn the completed answer into synthetic tokens.
    const replay=await request("application/x-ndjson",{turn_id:"f".repeat(32),message_id:payload.turn_id});
    assert.match(replay.headers.get("content-type"),/application\/json/);
    assert.deepEqual(await replay.json(),{text:"你好"});
    assert.equal(calls,1);
    const dir=join(root,payload.user_id,"bots",payload.bot_id,"rpc",payload.session_key);
    const sessionDir=join(dir,"sessions"),history=join(sessionDir,(await readdir(sessionDir)).find(file=>file.endsWith(".jsonl")));
    const before=await readFile(history,"utf8"),oldTurn="1".repeat(32),nextTurn="2".repeat(32);
    const old=framesReader(await request("application/x-ndjson",{turn_id:oldTurn,message:"Wait for abort"}));
    while(!old.frames.length)assert.equal(await old.read(),false);
    assert.deepEqual(old.frames,[{type:"delta",delta:"停"}]);
    assert.deepEqual(await abort(nextTurn),{ok:true,aborted:false},"unrelated turn cannot interrupt the live prompt");
    assert.deepEqual(await abort(oldTurn),{ok:true,aborted:true});
    while(!await old.read()){}
    assert.deepEqual(old.frames.map(frame=>frame.type),["delta","error"]);
    assert.equal(old.frames[1].body.code,"chat_canceled");
    assert.ok(oldClosed,"the actual model SSE must disconnect before cancel returns");
    const after=await readFile(history,"utf8");
    assert.ok(after.startsWith(before),"cancel must preserve all previously committed native history");
    for(const line of after.trimEnd().split("\n"))JSON.parse(line);
    await assert.rejects(access(join(dir,".skiff-turn-result-"+oldTurn+".json")));
    // The mismatched abort above arrived before the nextTurn request. It
    // must fence that exact delayed request while allowing a distinct turn.
    const tooLate=await request("application/x-ndjson",{turn_id:nextTurn,message:"Next prompt"});
    assert.equal(tooLate.status,422);assert.equal((await tooLate.json()).code,"chat_canceled");
    assert.equal(calls,2);
    const newTurn="3".repeat(32),next=framesReader(await request("application/x-ndjson",{turn_id:newTurn,message:"Next prompt"}));
    while(!next.frames.length)assert.equal(await next.read(),false);
    assert.deepEqual(next.frames,[{type:"delta",delta:"新"}]);
    assert.deepEqual(await abort(oldTurn),{ok:true,aborted:false},"late old abort cannot stop the replacement");
    releaseNext();
    while(!await next.read()){}
    assert.deepEqual(next.frames,[{type:"delta",delta:"新"},{type:"delta",delta:"轮"},{type:"result",body:{text:"新轮"}}]);
    assert.equal(calls,3);
  }finally{
    release();
    releaseNext();
    if(child.exitCode===null){child.kill();await once(child,"exit")}
    await close(callback);
    await rm(root,{recursive:true,force:true});
  }
});
