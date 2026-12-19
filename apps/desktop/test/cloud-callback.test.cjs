const { test } = require("node:test");
const assert = require("node:assert/strict");
const { get } = require("node:http");
const { createServer } = require("node:net");
const { once } = require("node:events");
const { CloudCallback } = require("../dist/cloud-callback");

const auth = (url, provider="auth.openai.com") =>
  "https://"+provider+"/oauth/authorize?state=fixture&redirect_uri="+encodeURIComponent(url);
const redirect = "http://localhost:1455/auth/callback";
function send(path, port=1455, host="localhost:"+port) {
  return new Promise((resolve,reject)=>{
    get({host:"127.0.0.1",port,path,headers:{Host:host},agent:false}, res=>{
      let body="";
      res.on("data", chunk=>body+=chunk);
      res.on("end",()=>resolve({status:res.statusCode,body}));
    }).on("error",reject);
  });
}

test("649-1 ChatGPT listener rejects foreign requests and accepts one callback without echo",async t=>{
  const listener = new CloudCallback();
  t.after(()=>listener.close());
  const pending = listener.wait(auth(redirect), Date.now()+5000);
  const path="/auth/callback?code=sample&state=fixture";
  for (const invalid of [path+"x",path+"&state=fixture",path+"&code=x",path.replace("auth","x"),path.replace("code","error")])
    assert.equal((await send(invalid)).status,400);
  assert.equal((await send(path,1455,"foreign.invalid")).status,400);
  const response=await send(path);
  assert.equal(response.status,200);
  assert.doesNotMatch(response.body,/sample|fixture/);
  assert.equal(await pending,"http://localhost:1455"+path);
  await assert.rejects(send(path),{code:"ECONNREFUSED"});
});

test("649-2 occupied port, cancel, expiry, foreign challenge and Claude port",async t=>{
  const server=createServer().listen(0,"127.0.0.1");
  await once(server,"listening");
  const {port}=server.address();
  const url=auth("http://localhost:"+port+"/callback","claude.ai");
  const receiver=new CloudCallback();
  t.after(()=>{receiver.close(); server.close()});
  const wait=(value=url,ms=5000)=>receiver.wait(value,Date.now()+ms);
  assert.equal(await wait(),undefined);
  server.close();
  for(const bad of [url.replace("claude.ai","foreign.invalid"),url.replace("state","unused"),auth(redirect+"x"),auth(redirect+"&a")])
    assert.equal(await wait(bad),undefined);
  const first=wait();
  receiver.close();
  assert.equal(await first,undefined);
  assert.equal(await wait(url,50),undefined);
  await assert.rejects(send("/",port),{code:"ECONNREFUSED"});
  const second=wait();
  assert.equal((await send("/callback?code=ok&state=fixture",port)).status,200);
  assert.ok(await second);
});

test("649-4 OpenRouter requires the exact randomized path and no state",async t=>{
  const server=createServer().listen(0,"127.0.0.1");
  await once(server,"listening");
  const {port}=server.address();
  server.close();
  const receiver=new CloudCallback();
  t.after(()=>receiver.close());
  const path="/oauth/callback/11111111-1111-4111-8111-111111111111";
  const host="127.0.0.1:"+port;
  const url="http://"+host+path;
  const pending=receiver.wait("https://openrouter.ai/auth?callback_url="+encodeURIComponent(url),Date.now()+5000);
  assert.equal((await send(path+"x?code=ok",port,host)).status,400);
  assert.equal((await send(path+"?code=ok&state=other",port,host)).status,400);
  assert.equal((await send(path+"?code=ok",port,host)).status,200);
  assert.equal(await pending,url+"?code=ok");
});
