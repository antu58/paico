import test from "node:test";
import assert from "node:assert/strict";
import {execFileSync,spawn} from "node:child_process";
import {createServer} from "node:http";
import {createServer as https} from "node:https";
import {realpathSync,mkdtempSync,readFileSync,writeFileSync,rmSync} from "node:fs";
import {join} from "node:path";
import {tmpdir} from "node:os";
import {once} from "node:events";
import {text} from "node:stream/consumers";

const root=process.env.PAICO_WEB_FIXTURE_ROOT||import.meta.dirname;
const pi=process.env.PAICO_TEST_PI_BIN||join(import.meta.dirname,"node_modules/.bin/pi");
const issue="https://github.com/openai/codex/issues/71129";
const url="https://article.example/story";
test("managed Pi loads only the two web tools and follows a search result through the guarded proxy",{timeout:40000},async t=>{
  const dir=mkdtempSync(join(realpathSync(tmpdir()),"pi-web-"));
  t.after(()=>rmSync(dir,{recursive:true,force:true}));
  const cert=join(dir,"fixture.pem");
  const key=execFileSync("openssl",["req","-x509","-newkey","rsa:2048","-nodes","-subj","/CN=article.example",
    "-addext","subjectAltName=DNS:mcp.exa.ai,DNS:article.example,DNS:tun.example,DNS:github.com","-days","1","-out",cert,"-keyout","-"],{stdio:["ignore","pipe","ignore"]});
  const requests=[],tunnels=[],attempts=[];
  const tls=https({key,cert:readFileSync(cert)},async(req,res)=>{
    assert.equal(req.headers.authorization,undefined);
    assert.equal(req.headers.cookie,undefined);
    if(req.headers.host==="github.com"){
      const id=req.url.split("/").at(-1);
      if(["7","8","9"].includes(id)){
        attempts.push(id);
        if(id==="9"){res.writeHead(403);return res.end()}
        if(id==="8"||attempts.length===1)return res.destroy();
      }
      if(req.url.endsWith("/4")){
        res.writeHead(302,{Location:"https://10.0.0.1/"});
        return res.end();
      }
      const post={author:{name:"first-reporter",url:"https://github.com/first-reporter"},headline:"Fixture issue",articleBody:"Original text",url:issue,datePublished:"2026-12-27T09:10:45Z"};
      if(id==="7")post.url="https://github.com"+req.url;
      if(req.url.endsWith("/2")){post.url="https://github.com"+req.url;delete post.datePublished}
      if(req.url.endsWith("/5")){post.url="https://github.com"+req.url;post.author.name="wrong-name"}
      if(req.url.endsWith("/6")){post.url="https://github.com"+req.url;delete post.author}
      res.setHeader("Content-Type","text/html");
      return res.end('<script type="application/ld+json">'+JSON.stringify(post)+'</script>Later reply 2026-12-28');
    }
    requests.push(req.headers.host);
    if(req.headers.host==="mcp.exa.ai"){
      assert.match(await text(req),/news/);
      res.setHeader("Content-Type","application/json");
      res.end(JSON.stringify({jsonrpc:"2.0",id:1,result:{content:[{type:"text",text:"Title: Fixture\nURL: "+url+"\nText: A public source."}]}}));
    }else{
      if(req.url==="/loopback"||req.url==="/metadata"){
        res.writeHead(302,{Location:"https://"+(req.url==="/loopback"?"127.0.0.1":"169.254.169.254")+"/"});
        return res.end();
      }
      assert.equal(req.url,"/story");
      res.setHeader("Content-Type","text/html");
      res.end("<article><h1>Fixture</h1><p>"+"Retrieved article text. ".repeat(50)+"</p></article>");
    }
  });
  const proxy=createServer();
  let denyTunnel=false;
  proxy.on("connect",(req,socket)=>{
    tunnels.push(req.url);
    if(denyTunnel)return socket.end("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n");
    socket.write("HTTP/1.1 200 Connection Established\r\n\r\n");
    tls.emit("connection",socket);
  });
  proxy.listen(0,"127.0.0.1");await once(proxy,"listening");
  t.after(()=>proxy.close());
  const proxyURL="http://127.0.0.1:"+proxy.address().port;
  tls.listen(0,"127.0.0.1");await once(tls,"listening");
  t.after(()=>tls.close());
  // Test-only DNS and CA. No external resolver or provider is contacted.
  const dns=join(dir,"dns.mjs"),hook=join(dir,"proxy.mjs"),runner=join(dir,"node");
  writeFileSync(dns,`import dns from "node:dns/promises";import tls from "node:tls";import{syncBuiltinESMExports}from"node:module";
    dns.lookup=async host=>{
      if(host!=="tun.example")throw Error("ENOTFOUND");
      return [{address:"198.18.0.42",family:4}];
    };
    const connect=tls.connect;
    tls.connect=opts=>{
      if(opts.socket)return connect(opts);
      if(opts.host!=="198.18.0.42"||opts.servername!=="tun.example")throw Error("unexpected direct connection");
      return connect({...opts,host:"127.0.0.1",port:${tls.address().port}});
    };
    syncBuiltinESMExports();`);
  writeFileSync(hook,`import cp from "node:child_process";import{syncBuiltinESMExports}from"node:module";
    const fork=cp.fork;
    cp.fork=(file,args,opts)=>{
      opts.env.NODE_EXTRA_CA_CERTS=${JSON.stringify(cert)};
      if(!args.includes("--tenant"))opts.execArgv.push("--allow-fs-read="+${JSON.stringify(dns)},"--import",${JSON.stringify(dns)});
      return fork(file,args,opts);
    };syncBuiltinESMExports();`);
  writeFileSync(runner,`#!/bin/sh\nexec "${process.execPath}" --import "${hook}" "$@"\n`,{mode:0o700});
  async function managed(tool,args,env,...flags){
    const c=spawn(runner,[join(root,"web/managed.mjs"),...flags],{env});
    c.stdin.end(JSON.stringify({tool,args}));
    return JSON.parse(await text(c.stdout));
  }
  const tenant=(tool,args)=>managed(tool,args,{HTTPS_PROXY:proxyURL},"--tenant");
  for(const [target,env] of [
    [url,{all_proxy:"http://localhost:"+proxy.address().port}],
    ["https://tun.example/story",{https_proxy:proxyURL,no_proxy:"tun.example"}]
  ]){
    const reply=await managed("fetch_content",{url:target},env);
    assert.equal(reply.ok,true,JSON.stringify(reply));
    assert.match(reply.result,/Retrieved article text/);
  }
  assert.deepEqual(await managed("fetch_content",{url:"https://article.example/metadata"},{HTTPS_PROXY:proxyURL}),{ok:false,code:"redirect"});
  assert.deepEqual(requests.splice(0),["article.example","tun.example","article.example"]);
  assert.deepEqual(tunnels.splice(0),["article.example:443","article.example:443"]);
  let count=0;
  const server=createServer(async(req,res)=>{
    const {tools,messages}=JSON.parse(await text(req));
    assert.deepEqual(tools.map(t=>t.function.name).sort(),["fetch_content","web_search"]);
    const invoke=(name,args)=>({tool_calls:[{index:0,id:"call_"+count,type:"function",function:{name,arguments:JSON.stringify(args)}}]});
    let delta;
    if(!count)delta=invoke("web_search",{query:"news"});
    else if(count===1){
      assert.match(messages.at(-1).content,/article\.example\/story/);
      delta=invoke("fetch_content",{url});
    }else{
      assert.match(messages.at(-1).content,/Retrieved article text/);
      delta={content:"done"};
    }
    count++;
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    res.end("data: "+JSON.stringify({choices:[{index:0,delta,finish_reason:delta.tool_calls?"tool_calls":"stop"}]})+"\n\ndata: [DONE]\n\n");
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  t.after(()=>server.close());
  const provider={baseUrl:"http://127.0.0.1:"+server.address().port+"/v1",api:"openai-completions",apiKey:"fixture-only",models:[{id:"test"}]};
  writeFileSync(join(dir,"models.json"),JSON.stringify({providers:{fixture:provider}}));
  const child=spawn(pi,["--offline","--no-session","--no-extensions","--no-mcp","--no-skills","--no-context-files","--no-approve",
    "--extension",join(root,"web/device.mjs"),"--tools","web_search,fetch_content","--provider","fixture","--model","test","--mode","json","--print","test"],
    {cwd:dir,env:{HOME:dir,PI_CODING_AGENT_DIR:dir,PAICO_WEB_NODE:runner,PATH:process.env.PATH,
      http_proxy:proxyURL,no_proxy:"127.0.0.1"},timeout:25000});
  t.after(()=>child.kill());
  child.stdin.end();
  const [out,err,[code]]=await Promise.all([text(child.stdout),text(child.stderr),once(child,"exit")]);
  assert.equal(code,0,err+out.slice(-500));
  assert.equal(count,3);
  assert.deepEqual(requests,["mcp.exa.ai","article.example"]);
  assert.deepEqual(tunnels.splice(0),["mcp.exa.ai:443","article.example:443"]);
  for(const [tool,args] of [["web_search",{query:"news"}],["fetch_content",{url}]]){
    const result=await tenant(tool,args);
    assert.doesNotMatch(result.result,/get_search_content|responseId/);
    assert.match(result.result,tool==="web_search"?/article\.example/:/Retrieved article text/);
  }
  const post=await tenant("fetch_content",{url:issue});
  assert.equal(post.ok,true,JSON.stringify(post));
  assert.match(post.result,/Fixture issue/);
  assert.match(post.result,/2026-12-27T09:10:45Z/);
  assert.match(post.result,/Original text/);
  assert.match(post.result,/Author: first-reporter/);
  for(const n of ["5","6"]){
    const {ok,result}=await tenant("fetch_content",{url:issue.replace("71129",n)});
    assert.equal(ok,true);
    assert.match(result,/Original text/);
    assert.doesNotMatch(result,/Author:|wrong-name|first-reporter/);
  }
  assert.doesNotMatch(post.result,/Later reply/);
  for(const [args,code] of [
    [{url,forceClone:true},"arguments"],[{url:"file:///etc/passwd"},"policy"],[{url:"https://localhost"},"policy"],
    [{url:"https://10.1.2.3"},"policy"],[{url:"https://198.18.0.42"},"policy"],[{url:"https://article.example/loopback"},"redirect"],
    [{url:"https://article.example/metadata"},"redirect"],[{url:issue.replace("71129","2")},"parse"],
    [{url:issue.replace("71129","3")},"parse"],[{url:issue.replace("71129","4")},"redirect"],
    [{url:"https://github.com/openai/codex"},"plugin"]
  ])assert.deepEqual(await tenant("fetch_content",args),{ok:false,code});
  assert.deepEqual(tunnels,["mcp.exa.ai:443","article.example:443","github.com:443","github.com:443","github.com:443","article.example:443",
    "article.example:443","github.com:443","github.com:443","github.com:443"]);
  const read=id=>tenant("fetch_content",{url:issue.replace("71129",id)});
  const recovered=await read("7");
  assert.equal(recovered.code,"issue");
  assert.match(recovered.result,/Author: first-reporter/);
  assert.deepEqual(await read("8"),{ok:false,code:"network"});
  assert.deepEqual(await read("9"),{ok:false,code:"http"});
  assert.deepEqual(attempts,["7","7","8","8","9"]);
  denyTunnel=true;
  const sent=tunnels.length;
  assert.deepEqual(await read("7"),{ok:false,code:"network"});
  assert.deepEqual(tunnels.slice(sent),["github.com:443"]);
});
