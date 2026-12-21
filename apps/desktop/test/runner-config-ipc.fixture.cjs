const { app, Notification, dialog, shell } = require("electron");
const assert = require("node:assert/strict");
const childProcess = require("node:child_process");
const { EventEmitter } = require("node:events");
const { PassThrough } = require("node:stream");
const { writeFileSync, readFileSync, mkdirSync } = require("node:fs");
const { join } = require("node:path");
const { assertIsolatedDesktopUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const profile = assertIsolatedDesktopUserData(process.argv.find(arg=>arg.startsWith("--user-data-dir=")).slice("--user-data-dir=".length));
const first=join(profile,"first");
mkdirSync(first,{recursive:true});
const agents=["codex","claude","agy","zcode","gemini","copilot","cursor","kimi"].map(kind=>({kind,enabled:true}));
writeFileSync(join(profile,"runner-settings.json"),JSON.stringify({node_id:"fixture-node",agents,allowed_repos:[first],extra:"keep"}));
const probes=[
  {engine:"codex",found:true,runnable:true,available:true},
  {engine:"gemini",found:true,runnable:true},
  {engine:"agy",available:true,found:true,runnable:false},
  {engine:"zcode",found:true,runnable:true},
  ...["copilot","cursor","kimi"].map(engine=>({engine,found:true,runnable:true})),
  {engine:"claude",found:true,runnable:false,available:false},
];
writeFileSync(process.env.SKIFF_RUNNER_BINARY,"");
const read=(file)=>JSON.parse(readFileSync(join(profile,file),"utf8"));
const configurations=[], stops=[], environments=[];
Notification.isSupported=()=>false; // Never display a real OS notification from a synthetic fixture.
const proxy="http://127.0.0.1:12345";
const serverSettings=require("../dist/server-settings");
const resolveProxy=serverSettings.resolveProxy;
const proxyTargets=[];
// Simulate a system-proxy lookup failure for Gemini and a usable proxy for
// OpenAI. No external network request is made by this fixture.
serverSettings.resolveProxy=async(settings,url,...args)=>{
  proxyTargets.push(url);
  if(url==="https://generativelanguage.googleapis.com/")throw Error("PAC unavailable");
  if(url==="https://api.openai.com/")return proxy;
  return resolveProxy(settings,url,...args);
};
let child;
let probeFailure;
let probeStderr="";
const probeCalls=[];
const spawn=childProcess.spawn, execFile=childProcess.execFile;
childProcess.execFile=(file,args,options,callback)=>{
  if(file!==process.env.SKIFF_RUNNER_BINARY)return execFile(file,args,options,callback);
  const localOnly=args.includes("-probe-local-only");
  probeCalls.push({localOnly,proxyCount:proxyTargets.length});
  assert.deepEqual(args,localOnly?["-probe-agents","-probe-local-only"]:["-probe-agents"]);
  assert.equal(options.env.SKIFF_DESKTOP_DATA,profile);
  assert.equal(options.timeout,localOnly?5_000:15_000);
  assert.ok(options.maxBuffer>=1024<<10);
  if(!localOnly)assert.deepEqual(proxyTargets.slice(-2),["https://generativelanguage.googleapis.com/","https://api.openai.com/"]);
  for(const key of ["HTTP_PROXY","HTTPS_PROXY","ALL_PROXY","http_proxy","https_proxy","all_proxy"])assert.equal(options.env[key],localOnly?"":proxy);
  for(const key of ["SKIFF_TOKEN","SKIFF_LLM_TOKEN","SKIFF_DEFAULT_PI_FIXTURE"])assert.equal(Object.hasOwn(options.env,key),false);
  assert.equal(options.env.OPENAI_API_KEY,"external-fixture-key");
  callback(probeFailure??null,probeFailure?"":JSON.stringify(probes),probeStderr);
};
childProcess.spawn=(file,args,options)=>{
  if(file!==process.env.SKIFF_RUNNER_BINARY)return spawn(file,args,options);
  assert.equal(child?.exitCode??null,child?0:null,"old runner exits before reload");
  configurations.push(read("runner-config.json"));
  environments.push(options.env);
  child=new EventEmitter();
  Object.assign(child,{exitCode:null,signalCode:null,pid:1000+configurations.length,stdin:new PassThrough(),stdout:new PassThrough(),stderr:new PassThrough()});
  const current=child;
  current.kill=()=>{stops.push(current.pid);current.exitCode=0;queueMicrotask(()=>current.emit("exit",0,null));return true;};
  return current;
};
async function check(window){
  await assertDesktopUserData({evaluate:fn=>fn({app})},profile);
  const invoke=(method,...args)=>window.webContents.executeJavaScript(`window.skiffDesktop.${method}(${args.map(JSON.stringify).join(",")})`);
  for(const method of ["allowedRepos","addAllowedRepo","removeAllowedRepo","selectDirectory"])
    assert.equal(await window.webContents.executeJavaScript(`typeof window.skiffDesktop.${method}`),"undefined");
  const legacy=await invoke("runnerStatus");
  assert.equal(legacy.node_id,"fixture-node");
  assert.equal(Object.hasOwn(legacy,"allowed_repos"),false);
  assert.deepEqual(legacy.agents,agents);
  assert.deepEqual(read("runner-settings.json").allowed_repos,[first]);
  assert.equal(read("runner-settings.json").extra,"keep");
  assert.equal(typeof await window.webContents.executeJavaScript("window.skiffDesktop.appVersion"),"string");
  const connection=await invoke("serverSettings");
  const beforeFast=proxyTargets.length;
  const fastRows=await invoke("probeLocalAgents",{localOnly:true});
  assert.deepEqual(probeCalls.at(-1),{localOnly:true,proxyCount:beforeFast});
  assert.equal(proxyTargets.length,beforeFast,"local-only scan must not look up a system proxy");
  const fullRows=await invoke("probeLocalAgents",{localOnly:false});
  assert.deepEqual(fullRows,fastRows);
  assert.equal(probeCalls.at(-1).localOnly,false);
  assert.equal(proxyTargets.length,beforeFast+2);
  const beforeInvalid=probeCalls.length;
  for(const invalid of [null,true,"true",[],{localOnly:"true"},{localOnly:null},{localOnly:true,extra:true}])
    await assert.rejects(invoke("probeLocalAgents",invalid),/无效的 Agent 扫描选项/);
  assert.equal(probeCalls.length,beforeInvalid);
  await invoke("storeAuthSession",{gateway:connection.baseUrl,clientId:connection.clientId,token:"fixture",email:"fixture@example.invalid",loginId:"fixture-login",expiresAt:Date.now()+3600000});
  await invoke("configureRunner",{server:connection.baseUrl,user_id:"a".repeat(32),token:"fixture",agents});
  const beforeStart=proxyTargets.length;
  await invoke("startRunner");
  assert.deepEqual(probeCalls.slice(beforeInvalid),[{localOnly:true,proxyCount:beforeStart}],"runner startup only performs the local scan");
  assert.equal(configurations.length,1);
  const config=configurations[0];
  assert.equal(config.node_id,"fixture-node");
  assert.equal(Object.hasOwn(config,"allowed_repos"),false);
  assert.deepEqual(config.engines,{
    zcode:{executable:"zcode"},
    copilot:{executable:"copilot"}, cursor:{executable:"cursor"}, kimi:{executable:"kimi"},
  });
  assert.deepEqual(read("runner-settings.json").agents,agents);
  const account="a".repeat(32);
  const folders=[];
  const selected=new Set();
  let revealed;
  shell.showItemInFolder=path=>{revealed=path;};
  child.stdin.on("data",line=>{
    const r=JSON.parse(String(line)).folders;if(!r)return;
    if(r.action==="add") folders.push(...r.paths);
    if(r.action==="remove") folders.splice(folders.indexOf(r.paths[0]),1);
    if(r.action==="select")r.paths.forEach(path=>selected.add(path));
    const ok=r.action!=="check"||selected.has(r.paths[0]);
    child.stdout.write("SKIFF_FOLDERS "+JSON.stringify({id:r.id,ok,paths:folders})+"\n");
  });
  dialog.showOpenDialog=async(_parent,options)=>{
    assert.deepEqual(options.properties,["openDirectory","multiSelections"]);
    return {canceled:false,filePaths:["/native/a","/native/b"]};
  };
  dialog.showMessageBox=async()=>({response:1});
  await assert.rejects(invoke("workingFoldersList","b".repeat(32)));
  assert.deepEqual(await invoke("workingFoldersList",account),[]);
  assert.deepEqual(await invoke("workingFoldersAdd",account,["/forged"]),["/native/a","/native/b"]);
  assert.deepEqual(await invoke("workingFoldersRemove",account,"/native/a"),["/native/b"]);
  await assert.rejects(invoke("workingFoldersRemove",account,"/forged"));
  const status=await invoke("runnerStatus");
  assert.equal(Object.hasOwn(status,"allowed_repos"),false);
  if(process.platform==="darwin"){
    const file=join(first,"notes.txt");
    writeFileSync(file,"test");
    await assert.rejects(invoke("revealLocalFile",file,status.node_id));
    dialog.showOpenDialog=async()=>({canceled:false,filePaths:[file,first]});
    await invoke("pickChatFiles");
    await invoke("revealLocalFile",file,status.node_id);
    assert.equal(revealed,file);
    await assert.rejects(invoke("revealLocalFile",first,status.node_id));
  }
  assert.equal(status.os_version,require("../dist/os-version.js").localOSVersion());
  for(const status of ["completed","failed"]){
    await window.webContents.executeJavaScript(`window.transferResult=new Promise(resolve=>{const unsubscribe=window.skiffDesktop.onTransferResult(value=>{unsubscribe();resolve(value);});});true;`);
    const event={id:"fixture-transfer",file_name:"demo.txt",file_size:5,sha256:"fixture",status,saved_path:status==="completed"?join(profile,"demo.txt"):"",error_message:status==="failed"?"直连失败":""};
    child.stdout.write("SKIFF_TRANSFER_EVENT "+JSON.stringify(event)+"\n");
    const result=await window.webContents.executeJavaScript("window.transferResult");
    assert.equal(result.record.status,status);assert.equal(result.record.target_node_id,"fixture-node");assert.match(result.message,status==="completed"?/已接收文件/:/文件接收失败/);
  }
  await invoke("stopRunner");
  assert.equal(stops.length,1);
  assert.deepEqual(read("runner-settings.json").allowed_repos,[first]);
  assert.equal(read("runner-settings.json").node_id,"fixture-node");

  const fallbackAgents=agents.map(agent=>({...agent,enabled:agent.kind!=="zcode"}));
  for(const mode of ["timeout","failure","old runner"]){
    const timedOut=mode==="timeout",oldRunner=mode==="old runner";
    const hidden="fixture private command: "+process.env.SKIFF_RUNNER_BINARY;
    probeFailure=Object.assign(Error(hidden),{killed:timedOut,code:timedOut?null:oldRunner?2:"ENOENT"});
    probeStderr=oldRunner?"flag provided but not defined: -probe-local-only":"";
    let callsBefore=probeCalls.length;
    await assert.rejects(invoke("probeLocalAgents",{localOnly:oldRunner}),error=>{
      assert.match(error.message,oldRunner?/不支持快速扫描，请使用完整扫描/:timedOut?/扫描本机 Agent 超时，请稍后重试/:/无法扫描本机 Agent/);
      assert.doesNotMatch(error.message,/fixture private command|fixture-runner/);
      return true;
    });
    assert.equal(probeCalls.length,callsBefore+1,"unsupported local flag must not fall back to a blocking full scan");
    await invoke("configureRunner",{server:connection.baseUrl,user_id:"a".repeat(32),token:"fixture",agents:fallbackAgents});
    callsBefore=probeCalls.length;
    const fallback=await invoke("startRunner");
    assert.equal(probeCalls.length,callsBefore+1);assert.equal(probeCalls.at(-1).localOnly,true);
    assert.equal(fallback.running,true);
    assert.match(fallback.message,/已先启动本机设备/);
    assert.equal(fallback.message,(await invoke("runnerStatus")).message);
    assert.deepEqual(configurations.at(-1).engines,{
      copilot:{executable:"copilot"}, cursor:{executable:"cursor"}, kimi:{executable:"kimi"},
    });
    await invoke("stopRunner");
  }
  assert.equal(configurations.length,4);
  assert.equal(stops.length,4);

  // An empty selection must retain the provider proxy and
  // locally configured external credentials for later server authorization.
  probeFailure=undefined;
  probeStderr="";
  const emptySelection=agents.map(agent=>({...agent,enabled:false}));
  const configure=(choices,token="fixture")=>invoke("configureRunner",{server:connection.baseUrl,user_id:"a".repeat(32),token,agents:choices});
  await configure(emptySelection);
  await invoke("startRunner");
  assert.deepEqual(configurations.at(-1).engines,{});
  const emptySelectionConfig=read("runner-config.json");
  const environment=environments.at(-1);
  for(const key of ["HTTP_PROXY","HTTPS_PROXY","ALL_PROXY","http_proxy","https_proxy","all_proxy"])assert.equal(environment[key],proxy);
  assert.equal(environment.NO_PROXY,"localhost,127.0.0.1,::1");
  assert.equal(environment.no_proxy,environment.NO_PROXY);
  assert.equal(environment.OPENAI_API_KEY,"external-fixture-key");
  for(const key of ["SKIFF_LLM_TOKEN","SKIFF_DEFAULT_PI_FIXTURE"])assert.equal(Object.hasOwn(environment,key),false);
  assert.equal(environment.SKIFF_TOKEN,"fixture");
  // Agent switches are server-owned; refreshing their compatibility
  // snapshot for the same identity must not kill an in-flight worker.
  const active=child;
  const stdin=[];
  active.stdin.on("data",data=>stdin.push(data.toString()));
  const withCodex=emptySelection.map(agent=>({...agent,enabled:agent.kind==="codex"}));
  assert.equal((await configure(withCodex,"new-fixture-token")).running,true);
  assert.deepEqual((await invoke("runnerStatus")).agents,withCodex);
  assert.deepEqual(read("runner-settings.json").agents,withCodex);
  assert.deepEqual(read("runner-config.json"),emptySelectionConfig);
  assert.deepEqual(stdin.map(line=>JSON.parse(line)),[{token:"new-fixture-token"}]);
  assert.equal(child,active);
  assert.equal((await configure(emptySelection,"new-fixture-token")).running,true);
  assert.deepEqual((await invoke("runnerStatus")).agents,emptySelection);
  assert.equal(child,active);
  assert.equal(configurations.length,5);
  assert.equal(stops.length,4);
  assert.equal(read("runner-settings.json").extra,"keep");
  // Changing the account still uses the existing stop-before-start path.
  await invoke("configureRunner",{server:connection.baseUrl,user_id:"b".repeat(32),token:"another-account",agents:emptySelection});
  assert.equal(configurations.length,6);
  assert.equal(stops.length,5);
  assert.equal(configurations.at(-1).user_id,"b".repeat(32));
  assert.notEqual(child,active);
  await invoke("stopRunner");
  assert.equal(stops.length,6);
}
app.once("browser-window-created",(_event,window)=>window.webContents.once("did-finish-load",()=>check(window).then(()=>app.quit(),error=>{console.error(error);app.exit(1);})));
require("../dist/main");
