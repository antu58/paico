import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import dns from "node:dns";
import { once } from "node:events";
import { readFile, rm } from "node:fs/promises";
import http from "node:http";
import https from "node:https";
import { join } from "node:path";
import tls from "node:tls";
import { piHome } from "./pi-models.mjs";

// Exercise the service entry point and Pi's real fetch, without external DNS or OAuth.
test("650-1 ChatGPT device login and exchange use CONNECT; Core and loopback stay direct",{timeout:15000},async t=>{
  const user="e".repeat(32),home=await piHome(user,"key_"+user),key=join(home,"key.pem");
  t.after(()=>rm(home,{recursive:true,force:true}));
  const cert=execFileSync("openssl",["req","-x509","-newkey","ec","-pkeyopt","ec_paramgen_curve:P-256","-nodes",
    "-keyout",key,"-subj","/CN=auth.openai.com","-addext","subjectAltName=DNS:auth.openai.com"],{stdio:["ignore","pipe","ignore"]});
  tls.setDefaultCACertificates([cert.toString()]);
  const paths=[],tunnels=[];
  const claims={"https://api.openai.com/auth":{chatgpt_account_id:"fixture"}};
  const replies={
    "/api/accounts/deviceauth/usercode":{device_auth_id:"fixture",user_code:"DEMO-CODE",interval:1},
    "/api/accounts/deviceauth/token":{authorization_code:"fixture",code_verifier:"fixture"},
    "/oauth/token":{access_token:"fixture."+btoa(JSON.stringify(claims))+".fixture",refresh_token:"fixture",expires_in:3600}
  };
  const oauth=https.createServer({cert,key:await readFile(key)},(req,res)=>{
    paths.push(req.url);res.end(JSON.stringify(replies[req.url]));
  });
  const proxy=http.createServer((req,res)=>res.writeHead(403).end());
  proxy.on("connect",(req,socket)=>{
    tunnels.push(req.url);
    socket.write("HTTP/1.1 200 OK\r\n\r\n");
    oauth.emit("connection",socket);
  });
  const core=http.createServer((req,res)=>res.end("{}")),ipv6=http.createServer((req,res)=>res.end());
  const listen=http.Server.prototype.listen;
  // Bind even the service and MCP listeners to ephemeral loopback ports.
  const listeners=t.mock.method(http.Server.prototype,"listen",function(){
    t.after(()=>{this.closeAllConnections();this.close()});
    return listen.call(this,0,this===ipv6?"::1":"127.0.0.1");
  });
  await Promise.all([core,proxy,ipv6].map(server=>once(server.listen(),"listening")));
  t.after(()=>oauth.closeAllConnections());
  const {lookup}=dns;
  t.mock.method(dns,"lookup",(_,options,done)=>lookup("127.0.0.1",options,done));
  const url="http://127.0.0.1:"+proxy.address().port,port=core.address().port;
  delete process.env.http_proxy;delete process.env.https_proxy;
  Object.assign(process.env,{HTTP_PROXY:url,HTTPS_PROXY:url,NO_PROXY:"first.invalid",no_proxy:"second.invalid",
    SKIFF_CALLBACK_URL:"http://callback.invalid:"+port,SKIFF_CORE_URL:"http://core.invalid:1234",CORE_URL:"https://other.invalid",
    BOT_RUNTIME_SECRET:"fixture".repeat(6),WORKSPACE_ROOT:home});
  await import("./service.mjs");
  const runtime=listeners.mock.calls.at(-1).this;
  if(!runtime.listening)await once(runtime,"listening");
  for(const host of ["localhost","127.0.0.1","skiff-server","core.invalid","other.invalid","first.invalid","second.invalid"]){
    const res=await fetch(`http://${host}:${port}/check`);
    assert.ok(res.ok,host);await res.text();
  }
  assert.ok((await fetch(`http://[::1]:${ipv6.address().port}/check`)).ok);
  assert.equal((await fetch(`http://outside.invalid:${port}/check`)).status,403);
  const login=once(core,"request");
  const res=await fetch(`http://127.0.0.1:${runtime.address().port}/internal/user-cli/login/start`,{
    method:"POST",headers:{Authorization:"Bearer "+process.env.BOT_RUNTIME_SECRET},
    body:JSON.stringify({user_id:user,provider:"openai-codex",method:"device_code",lease:"b".repeat(64)})});
  assert.equal((await res.json()).user_code,"DEMO-CODE");
  assert.equal((await login)[0].url,"/internal/v1/cloud-model/login");
  assert.deepEqual(paths,Object.keys(replies));
  assert.deepEqual([...new Set(tunnels)],["auth.openai.com:443"]);
});
