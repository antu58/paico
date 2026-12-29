import test from "node:test";
import assert from "node:assert/strict";
import { once } from "node:events";
import childProcess from "node:child_process";
import { syncBuiltinESMExports } from "node:module";
import { createServer } from "node:http";
import tls from "node:tls";
import { join } from "node:path";
import { mkdir, readFile, readdir, rm } from "node:fs/promises";
import { piHome, writePrivate } from "./pi-models.mjs";
import { piRPC, piHistory } from "./pi-rpc.mjs";
import { discovery } from "./mcp.fixture.mjs";
import webExtension, { proxyEnv, webConfig } from "./web/extension.mjs";
import { pinnedFetch, publicFetch, publicURL } from "./web/network.mjs";

const internal=["127.0.0.1:8090","127.255.0.3","127.1","168.63.129.16","2130706433","0x7f000001","[::1]","[::ffff:127.0.0.1]",
  "[64:ff9b::a00:1]","[fc00::1]","[fe80::1]","localhost.","x.localhost","10.0.0.1","172.16.0.1",
  "172.31.255.255","192.168.31.151","169.254.169.254","100.64.0.1","skiff-server:8080","identity-provider",
  "gateway","postgres","redis","skiff-bot-runtime","host.docker.internal","localhost:8080","127.0.0.1:8080",
  "192.168.1.1","internal.local","metadata.google.internal","198.18.0.1","198.19.255.255"];
const ip="93.184.216.34",origin="http://"+ip;
const blocked=internal.map(host=>"http://"+host+"/").concat(["file:///etc/passwd","/tmp/video.mp4","data:text/plain,no","https://user@example.org"]);
test("only public HTTP(S); no credential redirects, private/mixed DNS answers or per-call proxy",async t=>{
  t.mock.property(process,"env",{});
  t.mock.method(tls,"connect",()=>{throw Error("unexpected connection")});
  for(const url of blocked)assert.throws(()=>publicURL(url),url);
  const url="https://public.example";
  const endpoint="https://chatgpt.com/backend-api/codex/responses";
  for(const [target,method] of [[url,"POST"],[endpoint,"GET"],[endpoint+"/other","POST"]])
    await assert.rejects(publicFetch(target,{method,headers:{authorization:"Bearer fixture"}}),/credential destination/);
  for(const address of ["127.0.0.1","10.0.0.1","172.16.0.1","192.168.1.1","169.254.169.254","168.63.129.16",
    "::1","::ffff:192.168.31.151","fc00::1","fe80::1","198.51.100.1"]){
    const record={address,family:address.includes(":")?6:4};
    for(const records of [[record],[{address:ip,family:4},record],[{address:"198.18.0.42",family:4},record]])
      await assert.rejects(publicFetch(url,{},async()=>records),err=>err.cause?.message==="Blocked non-public address",address);
  }
  assert.equal(proxyEnv({NO_PROXY:"other.invalid",no_proxy:" * "}).NO_PROXY,"*");
  const env=proxyEnv({http_proxy:"http://proxy.invalid",HTTPS_PROXY:"https://proxy.invalid",ALL_PROXY:"socks5://proxy.invalid",
    NO_PROXY:"bypass.invalid",SKIFF_CALLBACK_URL:"http://callback.invalid",BOT_RUNTIME_SECRET:"fixture",PAICO_SECRET_MASTER_KEY:"fixture"});
  assert.deepEqual(Object.keys(env).sort(),["ALL_PROXY","HTTPS_PROXY","HTTP_PROXY","NO_PROXY"]);
  for(const host of ["bypass.invalid","localhost","::1","[::1]","127.0.0.1","callback.invalid","skiff-server","skiff-bot-runtime"])
    assert.ok(env.NO_PROXY.split(",").includes(host));
});

test("local direct DNS pins Fake-IP only for public names, never literals or provider endpoints",async t=>{
  t.mock.property(process,"env",{});
  t.mock.method(tls,"connect",({host,servername})=>{throw Error("dial "+host+" "+servername)});
  const url=new URL("https://public.example");
  for(const address of ["198.18.0.42","198.19.255.255"]){
    const resolve=async()=>[{address,family:4}];
    await assert.rejects(publicFetch(url,{},resolve),err=>err.cause?.message==="dial "+address+" public.example");
    await assert.rejects(publicFetch("https://"+address),/Blocked non-public address/);
    await assert.rejects(pinnedFetch(url,{},resolve),err=>err.cause?.message==="Blocked non-public address");
  }
});

test("local HTTP proxy resolves public names remotely and never receives private or credential targets",async t=>{
  const proxy=createServer(),tunnels=[];
  proxy.on("connect",(req,socket)=>{
    tunnels.push(req.url);
    socket.write("HTTP/1.1 200 OK\r\n\r\n");
    socket.once("data",()=>socket.end("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"));
  });
  proxy.listen(0,"127.0.0.1");await once(proxy,"listening");
  t.after(()=>proxy.close());
  t.mock.property(process,"env",{HTTP_PROXY:"http://127.0.0.1:"+proxy.address().port});
  const url="http://public.example",offline=async()=>{throw Error("ENOTFOUND")};
  for(const target of blocked)await assert.rejects(publicFetch(target,{},offline),/Blocked|Expected public|Invalid URL/);
  await assert.rejects(publicFetch(url,{headers:{"chatgpt-account-id":"fixture"}}),/credential destination/);
  assert.equal(await (await publicFetch(url,{},offline)).text(),"ok");
  process.env.NO_PROXY="public.example";
  await assert.rejects(publicFetch(url,{},offline),err=>err.cause?.message==="ENOTFOUND");
  await assert.rejects(publicFetch(url,{},async()=>[{address:"127.0.0.1",family:4}]),err=>err.cause?.message==="Blocked non-public address");
  assert.deepEqual(tunnels,["public.example:80"]);
});

test("tenant requires a proxied HTTPS origin on port 443 and rejects literal Fake-IP",async t=>{
  t.mock.property(process,"env",{ALL_PROXY:"http://127.0.0.1:7890",NO_PROXY:"direct.example"});
  for(const url of ["http://public.example","https://public.example:8443","https://direct.example"])
    await assert.rejects(publicFetch(url,{},null),/Expected tenant HTTPS tunnel/);
  await assert.rejects(publicFetch("https://198.18.0.42",{},null),/Blocked non-public address/);
});

test("650-2 tool-free Pi provider probes inherit proxy settings without loading web tools",async t=>{
  const home=await piHome("e".repeat(32),"key_"+"e".repeat(32)),prior=process.env.HTTPS_PROXY;
  const stop=new Error("stop before network"),spawn=t.mock.method(childProcess,"spawn",()=>{throw stop});
  syncBuiltinESMExports();
  t.after(async()=>{
    spawn.mock.restore();syncBuiltinESMExports();
    if(prior===undefined)delete process.env.HTTPS_PROXY;else process.env.HTTPS_PROXY=prior;
    await rm(home,{recursive:true,force:true});
  });
  process.env.HTTPS_PROXY="http://proxy.invalid";
  await assert.rejects(piRPC({home,model:"fixture",images:[],control:new AbortController(),ctx:{connectionTest:true},
    account:{provider:"openai",apiKey:"fixture",thinking:"off"}}),stop);
  const [,args,{env}]=spawn.mock.calls[0].arguments;
  assert.equal(env.HTTPS_PROXY,process.env.HTTPS_PROXY);
  assert.ok(args.includes("--no-tools")&&!args.some(a=>a.endsWith("/web/extension.mjs")));
});

test("real web worker: no ambient credentials, commands, file paths, private URLs or unsafe arguments",async t=>{
  const home=await piHome("e".repeat(32),"key_"+"e".repeat(32)),dir=join(home,"agent","web");
  const previous=process.env.HOME;
  process.env.HOME=home;
  const fork=t.mock.method(childProcess,"fork");
  syncBuiltinESMExports();
  const tools=new Map();
  let stop;
  t.after(async()=>{
    stop?.();
    fork.mock.restore();syncBuiltinESMExports();
    process.env.HOME=previous;
    await rm(home,{recursive:true,force:true});
  });
  await mkdir(join(dir,"cache"),{recursive:true});
  await writePrivate(join(dir,"web-search.json"),webConfig);
  await webExtension({registerTool(tool){tools.set(tool.name,tool)},on(event,fn){assert.equal(event,"session_shutdown");stop=fn}});
  const [,,{env,execArgv,windowsHide}]=fork.mock.calls[0].arguments;
  assert.equal(windowsHide,true);
  assert.deepEqual(Object.keys(env).sort(),["ALL_PROXY","HOME","HTTPS_PROXY","HTTP_PROXY","NO_PROXY","PI_CODING_AGENT_DIR","PI_OFFLINE","PI_WEB_ACCESS_CACHE_ROOT","TMPDIR"]);
  assert.ok(execArgv.includes("--permission")&&!execArgv.includes("--allow-child-process"));
  assert.deepEqual(execArgv.filter(x=>x.startsWith("--allow-fs-write")),["--allow-fs-write="+join(dir,"cache")]);
  const run=(name,args)=>tools.get(name).execute("test",args,AbortSignal.timeout(3000),null,{});
  for(const url of blocked)assert.ok((await run("fetch_content",{url})).isError,url);
  for(const key of ["forceClone","auth","frames","timestamp","proxy","mode","prompt","model"])
    await assert.rejects(run("fetch_content",{url:origin,[key]:true}),/Unsupported/);
  for(const key of ["proxy","provider","workflow","includeContent","model"])
    await assert.rejects(run("web_search",{query:"test",[key]:true}),/Unsupported/);
});

test("sandboxed Pi: proxy pins public IP, redirects cannot reach MCP, cache is turn-local",{timeout:30000},async t=>{
  const home=await piHome("e".repeat(32),"key_"+"e".repeat(32));
  const proxy=createServer(),tunnels=[],paths=[],calls=[];
  proxy.on("connect",(req,socket)=>{
    tunnels.push(req.url);
    socket.write("HTTP/1.1 200 OK\r\n\r\n");
    socket.once("data",chunk=>{
      const raw=chunk.toString(),path=raw.split(" ")[1];
      assert.doesNotMatch(raw,/authorization:|cookie:|fixture-private/i);
      paths.push(path);
      if(path==="/redirect"||path==="/metadata")return socket.end("HTTP/1.1 302 Found\r\nLocation: http://"+(path==="/redirect"?"127.0.0.1":"169.254.169.254")+"/\r\nContent-Length: 0\r\n\r\n");
      const html="<article><h1>Public article</h1><p>"+"A public article about testing cached results. ".repeat(40)+"</p></article>";
      socket.end("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: "+html.length+"\r\n\r\n"+html);
    });
  });
  proxy.listen(0,"127.0.0.1");await once(proxy,"listening");
  const set=(key,value)=>{
    const old=process.env[key];process.env[key]=value;
    t.after(()=>{if(old===undefined)delete process.env[key];else process.env[key]=old});
  };
  set("http_proxy","http://127.0.0.1:"+proxy.address().port);set("HTTP_PROXY",process.env.http_proxy);
  set("NO_PROXY","localhost");set("no_proxy","localhost");
  const response=await pinnedFetch(new URL("http://public.example/probe"),{},async()=>[{address:ip,family:4}]);
  assert.match(await response.text(),/Public article/);
  let responseId;
  const server=createServer(async(req,res)=>{
    let raw="";for await(const chunk of req)raw+=chunk;
    assert.equal(req.url,"/internal/v1/cloud-proxy/chat/completions");
    const {messages,tools}=JSON.parse(raw),last=messages.at(-1);
    calls.push(last);
    const invoke=(name,args)=>({tool_calls:[{index:0,id:"call_"+calls.length,type:"function",function:{name,arguments:JSON.stringify(args)}}]});
    const fetchTool=tools.find(t=>t.function.name==="fetch_content").function;
    assert.deepEqual(Object.keys(fetchTool.parameters.properties).sort(),["url","urls"]);
    assert.doesNotMatch(JSON.stringify(tools.filter(t=>!t.function.name.startsWith("mcp__"))),/forceClone|authFetch|proxy|workflow|video|includeContent|cookie/i);
    let delta;
    if(calls.length===1)delta=invoke("fetch_content",{url:origin+"/article"});
    else if(calls.length===2){
      assert.match(last.content,/testing cached results/);
      responseId=last.content.match(/responseId "([^"]+)"/)[1];
      delta=invoke("get_search_content",{responseId,urlIndex:0});
    }else if(calls.length===3){
      assert.match(last.content,/testing cached results/);
      delta=invoke("fetch_content",{url:origin+"/redirect"});
    }else if(calls.length===4){
      assert.match(last.content,/blocked or unavailable/);
      delta=invoke("fetch_content",{url:origin+"/metadata"});
    }else if(calls.length===6)delta=invoke("get_search_content",{responseId,urlIndex:0});
    else{
      assert.match(last.content,/blocked or unavailable/);
      delta={content:"OK"};
    }
    const frame={choices:[{index:0,delta,finish_reason:delta.tool_calls?"tool_calls":"stop"}]};
    res.writeHead(200,{"Content-Type":"text/event-stream"});
    res.end("data: "+JSON.stringify(frame)+"\n\ndata: [DONE]\n\n");
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  set("SKIFF_CALLBACK_URL","http://127.0.0.1:"+server.address().port);
  t.after(async()=>{
    server.closeAllConnections();server.close();proxy.close();
    await rm(home,{recursive:true,force:true});
  });
  const spawn=t.mock.method(childProcess,"spawn");
  syncBuiltinESMExports();t.after(()=>{spawn.mock.restore();syncBuiltinESMExports()});
  let ref;
  for(let turn=0;turn<2;turn++){
    const ctx=await discovery(t,["devices.list"]);
    const result=await piRPC({home,ref,model:"test-model",prompt:"Read.",images:[],ctx,control:new AbortController(),
      account:{provider:"paico",apiKey:"fixture-private",protocol:"openai-completions",thinking:"off"}});
    const [,args,{env}]=spawn.mock.calls.at(-1).arguments;
    assert.equal(env.PI_OFFLINE,"1");
    assert.equal(env.HTTP_PROXY,process.env.HTTP_PROXY);
    assert.ok(args.includes("builtin:mcp")&&args.some(a=>a.endsWith("/web/extension.mjs")));
    const expected=[...ctx.mcpToolNames.map(n=>"mcp__skiff__"+n.replaceAll(".","_")),"web_search","fetch_content","get_search_content"];
    assert.deepEqual(args[args.indexOf("--tools")+1].split(",").sort(),expected.sort());
    assert.equal(result.text,"OK");ref=result.ref;
    const history=await readFile(await piHistory(home,ref),"utf8");
    assert.ok(!history.includes(ctx.mcpToken)&&!history.includes("fixture-private")&&!history.includes("web-search-results"));
    const web=join(home,"agent","web");
    const config=JSON.parse(await readFile(join(web,"web-search.json"),"utf8"));
    for(const key of ["githubClone","githubPrIssue","video","youtube","image"])assert.equal(config[key].enabled,false);
    assert.equal(config.allowBrowserCookies,false);
    assert.deepEqual(config.searchRouting.providers,["openai","exa","duckduckgo"]);
    assert.deepEqual(config.fetchRouting.providers,["http"]);
    assert.equal(config.pdf.provider,"unpdf");
    if(!turn)assert.ok((await readdir(join(web,"cache"))).includes("web-search-cache"));
    await rm(join(home,"agent"),{recursive:true});
  }
  assert.equal(calls.length,7);
  assert.deepEqual(paths,["/probe","/article","/redirect","/metadata"]);
  assert.deepEqual(tunnels,paths.map(()=>ip+":80"));
});
