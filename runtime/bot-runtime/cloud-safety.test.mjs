import test from "node:test";
import assert from "node:assert/strict";
import { createCipheriv, createDecipheriv, createHash, randomBytes } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import childProcess from "node:child_process";
import { createServer } from "node:http";
import { syncBuiltinESMExports } from "node:module";
import { piAccount, piHome, piModels } from "./pi-models.mjs";
import { testModel } from "./pi-rpc.mjs";

const user="a".repeat(32),lease="b".repeat(64),writeback="c".repeat(64);
const secret="synthetic-runtime".repeat(3);
function fixture(t,url){
  for(const [key,value] of Object.entries({SKIFF_CALLBACK_URL:url,BOT_RUNTIME_SECRET:secret})){
    const old=process.env[key];process.env[key]=value;
    t.after(()=>{if(old===undefined)delete process.env[key];else process.env[key]=old});
  }
}
const key=(op,ticket)=>createHash("sha256").update(`paico/runtime/v1:${op}:${ticket}:${secret}`).digest();
function seal(raw){
  const nonce=randomBytes(12),box=createCipheriv("aes-256-gcm",key("material",lease),nonce);
  return Buffer.concat([nonce,box.update(raw),box.final(),box.getAuthTag()]).toString("base64");
}

for(const outcome of ["normal","cancel","short","invalid_grant","transient","first503","disconnect","lostAck","exhausted","conflict"]){
  test(`ModelRuntime rotation: ${outcome}`,async t=>{
    fixture(t,"http://core.invalid");
    const control=new AbortController(),ops=[],packets=[];
    const initial={type:"oauth",refresh:"fixture-before",access:"fixture-expired",expires:1};
    t.mock.method(globalThis,"fetch",async(url,opts)=>{
      const endpoint=new URL(url);
      if(endpoint.protocol==="https:"){
        ops.push("rotate");
        if(outcome==="cancel")control.abort();
        if(outcome==="invalid_grant")return Response.json({error:"invalid_grant"},{status:400});
        if(outcome==="transient")return new Response(null,{status:503});
        return Response.json({refresh_token:"fixture-after",access_token:"fixture-new",expires_in:outcome==="short"?330:7200});
      }
      const op=endpoint.pathname.split("/").pop();ops.push(op);
      assert.equal(opts.signal.aborted,false);
      if(op==="material")return Response.json({version:1,provider:"anthropic",sealed:seal(JSON.stringify(initial)),writeback});
      assert.equal(opts.headers["X-Model-Lease"],writeback);
      if(op==="refresh"){
        packets.push(opts.body);
        if(outcome==="conflict")return new Response(null,{status:409});
        if(outcome==="exhausted"||outcome==="first503"&&packets.length===1)return new Response(null,{status:503});
        if(outcome==="disconnect"&&packets.length===1)throw Error("network unavailable");
        if(outcome==="lostAck"&&packets.length>1)return Response.json({});
        const b=Buffer.from(JSON.parse(opts.body),"base64");
        const box=createDecipheriv("aes-256-gcm",key(op,writeback),b.subarray(0,12));
        box.setAuthTag(b.subarray(-16));
        const saved=JSON.parse(Buffer.concat([box.update(b.subarray(12,-16)),box.final()]));
        assert.equal(saved.refresh,"fixture-after");
        assert.equal(saved.access,"fixture-new");
      }
      ops.push("stored");
      if(outcome==="lostAck")throw Error("response lost");
      return Response.json({});
    });
    if(["first503","disconnect","lostAck","exhausted","conflict"].includes(outcome)){
      const account_id="oauth_anthropic",model=(await piModels(user,"anthropic")).models[0].id;
      const home=await piHome(user,account_id);
      t.after(()=>fs.rm(home,{recursive:true,force:true}));
      const ready=piAccount({user_id:user,account_id,model},home,lease,1000,control.signal,new Set());
      if(outcome==="exhausted"||outcome==="conflict")await assert.rejects(ready);
      else assert.equal((await ready).provider,"anthropic");
    }else{
      const catalog=piModels(user,"anthropic",lease,control.signal);
      if(outcome==="normal")assert.ok((await catalog).models.length);
      else await assert.rejects(catalog);
    }
    const expected=["material","rotate"];
    assert.ok(new Set(packets).size<=1,"retry must preserve nonce, ciphertext and tag");
    if(outcome==="exhausted")expected.push("refresh","refresh","refresh");
    else if(outcome==="conflict")expected.push("refresh");
    else if(outcome!=="transient"){
      if(["first503","disconnect"].includes(outcome))expected.push("refresh");
      expected.push(outcome==="invalid_grant"?"reauth":"refresh","stored");
      if(outcome==="lostAck")expected.push("refresh");
    }
    assert.deepEqual(ops,expected);
  });
}

test("connection tests: no provider or agent retries, including direct preset",{timeout:120000},async t=>{
  let protocol,failure,posts,received;
  const server=createServer(async(req,res)=>{
    for await(const _ of req){}
    if(req.url.endsWith("/material")){
      res.setHeader("Content-Type","application/json");
      return res.end(JSON.stringify(protocol?{version:1,protocol}:{version:1,provider:"deepseek",sealed:seal("fixture-direct")}));
    }
    if(req.method==="POST")posts++;
    received=req.headers["x-api-key"]||req.headers.authorization;
    if(failure==="timeout")return;
    if(failure==="disconnect"){
      res.writeHead(200,{"Content-Type":"text/event-stream"});
      res.write('data: {"choices":[{"delta":{"content":"partial"}}]}\n\n',()=>res.destroy());return;
    }
    res.writeHead(failure,{"Content-Type":"application/json","Retry-After":"0"});res.end('{"error":{"message":"temporary failure"}}');
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  t.after(()=>{server.closeAllConnections();server.close()});
  const url="http://127.0.0.1:"+server.address().port;
  fixture(t,url);
  // Change only the test child's destination and timeout, never a wire field.
  const spawn=t.mock.method(childProcess,"spawn");
  const write=fs.writeFile;
  const mock=t.mock.method(fs,"writeFile",async(path,data,opts)=>{
    if(path.endsWith("/agent/models.json")&&!protocol){
      const config=JSON.parse(data);config.providers.deepseek.baseUrl=url+"/direct";data=JSON.stringify(config);
    }
    if(path.endsWith("/agent/settings.json")){
      const config=JSON.parse(data);config.retry.provider.timeoutMs=350;data=JSON.stringify(config);
    }
    return write(path,data,opts);
  });
  syncBuiltinESMExports();t.after(()=>{spawn.mock.restore();mock.mock.restore();syncBuiltinESMExports()});
  const preset=(await piModels(user,"deepseek")).models[0].id;
  for(protocol of ["openai-completions","anthropic-messages",""]){
    for(failure of [503,429,"timeout","disconnect"]){
      posts=0;received="";
      const body={user_id:user,account_id:"key_"+user,model:protocol?"fixture-model":preset,lease};
      await assert.rejects(testModel(body,AbortSignal.timeout(7500)));
      const [,args,{env}]=spawn.mock.calls.at(-1).arguments;
      assert.ok(args.includes("--no-tools")&&args.includes("--no-mcp")&&!args.includes("-e"));
      assert.equal(env.PI_OFFLINE,"1");
      assert.equal(posts,1,`${protocol||"deepseek"} ${failure}`);
      assert.equal(received,protocol==="anthropic-messages"?lease:"Bearer "+(protocol?lease:"fixture-direct"));
    }
  }
});
