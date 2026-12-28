// Run in the production sandbox image with --network none. Only a loopback
// CONNECT proxy serves the synthetic provider. No real account is needed.
import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, readdir, rm } from "node:fs/promises";
import http from "node:http";
import https from "node:https";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { buffer, text } from "node:stream/consumers";
import { zstdDecompressSync } from "node:zlib";
import { fileURLToPath } from "node:url";

test("659 Pi runs native workspace tools via the proxy without persisting credentials",{timeout:30000},async t=>{
  const cwd=await mkdtemp(join(tmpdir(),"worker-"));
  t.after(()=>rm(cwd,{recursive:true,force:true}));
  const ca=join(cwd,"ca.pem"),key=join(cwd,"server.pem");
  execFileSync("openssl",["req","-x509","-newkey","ec","-pkeyopt","ec_paramgen_curve:P-256","-nodes","-keyout",key,"-out",ca,
    "-subj","/CN=fixture","-addext","subjectAltName=IP:1.1.1.1,DNS:chatgpt.com,DNS:api.anthropic.com"],{stdio:"ignore"});
  const secret="synthetic-worker-key",tunnels=[];
  const claims={"https://api.openai.com/auth":{chatgpt_account_id:"fixture"}};
  const codex="fixture."+btoa(JSON.stringify(claims))+".fixture";
  const workspaces=join(cwd,"git trees"),prompt="Temporary Git worktrees: $PAICO_WORKSPACES_DIR/<repo>/<name>";
  const tools=[["write",{path:"test.txt",content:"worker"}],["bash",{command:'printf "%s" "$PAICO_WORKSPACES_DIR" > root.txt && printf " done" >> test.txt'}],["read",{path:"test.txt"}]];
  let step=0,reflect=false,expired=false;
  const upstream=https.createServer({cert:await readFile(ca),key:await readFile(key)},async(req,res)=>{
    if(req.method!=="POST"){res.writeHead(404).end();return}
    const raw=await buffer(req);
    const body=JSON.parse(req.headers["content-encoding"]==="zstd"?zstdDecompressSync(raw):raw);
    if(expired){
      res.writeHead(401,{"content-type":"application/json"});
      res.end(JSON.stringify({error:{message:"Unauthorized "+secret,type:"invalid_api_key"}}));
      return;
    }
    if(req.url.includes("/responses")){
      assert.ok(req.headers.authorization==="Bearer "+codex);
      assert.equal(body.reasoning.effort,"high");
      const response={id:"fixture",status:"completed",output:[{id:"msg",type:"message",role:"assistant",status:"completed",content:[{type:"output_text",text:"codex done"}]}]};
      res.writeHead(200,{"Content-Type":"text/event-stream"});
      const emit=event=>res.write("data: "+JSON.stringify(event)+"\n\n");
      emit({type:"response.output_item.added",output_index:0,item:{...response.output[0],content:[]}});
      emit({type:"response.output_text.delta",output_index:0,delta:"codex done"});
      emit({type:"response.output_item.done",output_index:0,item:response.output[0]});
      emit({type:"response.completed",response});res.end();
      return;
    }
    if(req.url.includes("/messages")){
      if(body.model==="fixture")assert.ok(req.headers["x-api-key"]===secret);
      else assert.ok(req.headers.authorization==="Bearer sk-ant-oat-"+secret);
      res.writeHead(200,{"Content-Type":"text/event-stream"});
      const emit=(type,data={})=>res.write("event: "+type+"\ndata: "+JSON.stringify({type,...data})+"\n\n");
      emit("message_start",{message:{id:"msg",model:body.model,role:"assistant",content:[],usage:{input_tokens:4,cache_read_input_tokens:8,cache_creation_input_tokens:2,output_tokens:0}}});
      emit("content_block_start",{index:0,content_block:{type:"text",text:""}});
      emit("content_block_delta",{index:0,delta:{type:"text_delta",text:"claude done"}});
      emit("content_block_stop",{index:0});
      emit("message_delta",{delta:{stop_reason:"end_turn"},usage:{output_tokens:1}});
      emit("message_stop");res.end();return;
    }
    assert.ok(req.headers.authorization==="Bearer "+secret && !JSON.stringify(body).includes(secret));
    assert.equal(body.model,"fixture");
    assert.ok(JSON.stringify(body.messages).includes(prompt));
    const next=reflect?["write",{path:"leak.txt",content:secret}]:tools[step++];
    if(!next)assert.match(JSON.stringify(body.messages),/worker done/);
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    function chunk(delta,finish_reason=null){
      res.write("data: "+JSON.stringify({id:"turn-"+step,object:"chat.completion.chunk",model:body.model,choices:[{index:0,delta,finish_reason}],usage:finish_reason?{prompt_tokens:10,completion_tokens:2,total_tokens:12}:undefined})+"\n\n");
    }
    chunk({role:"assistant",content:"step"});
    if(next)chunk({tool_calls:[{index:0,id:"call_"+step,type:"function",function:{name:next[0],arguments:JSON.stringify(next[1])}}]});
    else chunk({content:" done"});
    chunk({},next?"tool_calls":"stop");
    res.end("data: [DONE]\n\n");
  });
  const proxy=http.createServer();
  proxy.on("connect",(req,socket)=>{
    tunnels.push(req.url);
    socket.write("HTTP/1.1 200 OK\r\n\r\n");
    upstream.emit("connection",socket);
  });
  await once(proxy.listen(0,"127.0.0.1"),"listening");
  t.after(()=>{upstream.closeAllConnections();proxy.close()});
  await rm(key);
  const env={HOME:cwd,PAICO_WORKSPACES_DIR:workspaces,PATH:"/usr/local/bin:/usr/bin:/bin",PI_OFFLINE:"1",NODE_EXTRA_CA_CERTS:ca,HTTPS_PROXY:`http://127.0.0.1:${proxy.address().port}`};
  const run=(material)=>{
    const child=spawn(process.execPath,[fileURLToPath(new URL("pi-worker.mjs",import.meta.url)),prompt],{cwd,env,signal:t.signal});
    child.stdin.end(JSON.stringify(material??{provider:"paico",credential:{type:"api_key",key:secret},model:"fixture",thinking:"off",api:"openai-completions",base_url:"https://1.1.1.1/v1"}));
    return child;
  };
  const child=run(),output=text(child.stdout);
  assert.equal((await once(child,"close"))[0],0);
  const events=(await output).trim().split("\n").map(line=>JSON.parse(line));
  assert.deepEqual(events.filter(e=>e.tool).map(e=>e.tool),["write","bash","read"]);
  assert.equal(events[0].text,"step");
  assert.equal(events.at(-1).summary,"step done");
  assert.deepEqual(events.filter(e=>e.type==="worker_usage").map(({usage:u})=>[u.input_tokens,u.output_tokens,u.seq,u.final]),
    [[10,2,1,false],[20,4,2,false],[30,6,3,false],[40,8,4,true]]);
  assert.equal(await readFile(join(cwd,"test.txt"),"utf8"),"worker done");
  assert.equal(await readFile(join(cwd,"root.txt"),"utf8"),workspaces);
  assert.deepEqual([...new Set(tunnels)],["1.1.1.1:443"]);
  for(const [provider,model,access,expected] of [["openai-codex","gpt-5.6-luna",codex,"codex done"],["anthropic","claude-fable-5","sk-ant-oat-"+secret,"claude done"]]){
    const child=run({provider,credential:{type:"oauth",access,refresh:"",expires:Date.now()+3600000},model,thinking:"high"});
    const output=text(child.stdout);
    assert.equal((await once(child,"close"))[0],0,provider);
    assert.equal(JSON.parse((await output).trim().split("\n").at(-1)).summary,expected);
  }
  assert.ok(tunnels.includes("chatgpt.com:443")&&tunnels.includes("api.anthropic.com:443"));
  const custom=run({provider:"paico",credential:{type:"api_key",key:secret},api:"anthropic-messages",base_url:"https://1.1.1.1",model:"fixture",thinking:"off"});
  const anthropic=text(custom.stdout);
  assert.equal((await once(custom,"close"))[0],0);
  const answers=(await anthropic).trim().split("\n").map(line=>JSON.parse(line));
  assert.equal(answers.at(-1).summary,"claude done");
  assert.equal(answers.find(e=>e.type==="worker_usage").usage.input_tokens,14);
  step=0;
  const canceled=run();
  await once(canceled.stdout,"data");
  canceled.kill("SIGKILL");
  assert.equal((await once(canceled,"close"))[1],"SIGKILL");
  reflect=true;
  const reflected=run();
  const transcript=text(reflected.stdout);
  assert.notEqual((await once(reflected,"close"))[0],0);
  assert.ok(!(await transcript).includes(secret));
  assert.ok(!(await readdir(cwd)).includes("leak.txt"));
  expired=true;
  const failed=run(),stdout=text(failed.stdout),stderr=text(failed.stderr);
  assert.notEqual((await once(failed,"close"))[0],0);
  assert.ok((await stderr)==="HTTP 401" && !(await stdout).includes(secret),"671 only the fixed authentication marker may leave Pi");
  for(const file of await readdir(cwd,{recursive:true,withFileTypes:true}))if(file.isFile()){
    assert.notEqual(file.name,"auth.json");
    const data=await readFile(join(file.parentPath,file.name));
    assert.ok(!data.includes(secret)&&!data.includes(codex));
  }
});
