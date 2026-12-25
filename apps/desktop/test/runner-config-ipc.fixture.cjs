const { app, Notification, dialog, shell } = require("electron");
const assert = require("node:assert/strict");
const childProcess = require("node:child_process");
const { EventEmitter } = require("node:events");
const { PassThrough } = require("node:stream");
const { writeFileSync, readFileSync, mkdirSync } = require("node:fs");
const { join,dirname } = require("node:path");
const { createHash } = require("node:crypto");
const { assertIsolatedDesktopUserData, assertDesktopUserData } = require("./auth-session-harness.cjs");
const profile = assertIsolatedDesktopUserData(process.argv.find(arg=>arg.startsWith("--user-data-dir=")).slice("--user-data-dir=".length));
const first=join(profile,"first");
mkdirSync(first,{recursive:true});
const agents=["codex","claude","agy","zcode","gemini","copilot","cursor","kimi","pi-agent","opencode","qwen"].map(kind=>({kind,enabled:true}));
writeFileSync(join(profile,"runner-settings.json"),JSON.stringify({node_id:"fixture-node",agents,allowed_repos:[first],extra:"keep"}));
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
let scans=0;
const lifecycle=require("../dist/runner-lifecycle");
const execFile=childProcess.execFile;
childProcess.execFile=(file,...args)=>{
  if(file!==process.env.SKIFF_RUNNER_BINARY)return execFile(file,...args);
  scans++;
  throw Error("Unexpected discovery process");
};
lifecycle.openRunner=async(data,file,configPath,env)=>{
  assert.equal(data,profile);
  assert.equal(file,process.env.SKIFF_RUNNER_BINARY);
  assert.equal(child?.exitCode??null,child?0:null,"old runner exits before reload");
  configurations.push(JSON.parse(readFileSync(configPath)));
  environments.push(env);
  child=new EventEmitter();
  Object.assign(child,{exitCode:null,signalCode:null,pid:1000+configurations.length,stdin:new PassThrough(),stdout:new PassThrough(),stderr:new PassThrough()});
  const current=child;
  current.socket=Object.assign(current,{writable:true,write:current.stdin.write.bind(current.stdin)});
  current.lines=require("node:readline").createInterface({input:current.stdout});
  current.health={};
  current.finish=()=>{current.exitCode=0;current.emit("close");};
  return current;
};
lifecycle.stopInstance=async(_data,current)=>{
  if(current){stops.push(current.pid);current.finish();}
};
async function check(window){
  await assertDesktopUserData({evaluate:fn=>fn({app})},profile);
  const invoke=(method,...args)=>window.webContents.executeJavaScript(`window.skiffDesktop.${method}(${args.map(JSON.stringify).join(",")})`);
  for(const method of ["probeLocalAgents","allowedRepos","addAllowedRepo","removeAllowedRepo","selectDirectory"])
    assert.equal(await window.webContents.executeJavaScript(`typeof window.skiffDesktop.${method}`),"undefined");
  const legacy=await invoke("runnerStatus");
  assert.equal(legacy.node_id,"");
  assert.equal(Object.hasOwn(legacy,"allowed_repos"),false);
  assert.deepEqual(legacy.agents,[]);
  assert.deepEqual(read("runner-settings.json").allowed_repos,[first]);
  assert.equal(read("runner-settings.json").extra,"keep");
  assert.equal(typeof await window.webContents.executeJavaScript("window.skiffDesktop.appVersion"),"string");
  const connection=await invoke("serverSettings");
  const account="a".repeat(32);
  const oldID=createHash("sha256").update([connection.baseUrl,account,"fixture-node"].join("\0")).digest("hex");
  mkdirSync(join(profile,"node-state",account,"hosts",oldID),{recursive:true});
  const login=token=>invoke("storeAuthSession",{gateway:connection.baseUrl,clientId:connection.clientId,token,refreshToken:"refresh",email:"fixture@example.invalid",loginId:"fixture-login",expiresAt:Date.now()+3600000});
  await login("fixture");
  assert.equal((await invoke("runnerStatus")).node_id,"fixture-node");
  assert.equal(await invoke("claimSetupHint",account),true);
  await invoke("configureRunner",{server:connection.baseUrl,user_id:"a".repeat(32),token:"fixture",agents});
  await invoke("startRunner");
  assert.equal(configurations.length,1);
  const config=configurations[0];
  assert.equal(config.node_id,"fixture-node");
  assert.equal(Object.hasOwn(config,"allowed_repos"),false);
  assert.equal(config.host_node, process.env.PAICO_HOST_NODE);
  assert.equal(config.host_module, join(__dirname, "../../../runtime/bot-runtime/host.mjs"));
  assert.deepEqual(config.engines,{});
  const currentRoot=dirname(dirname(config.state_dir));
  const scoped=name=>JSON.parse(readFileSync(join(currentRoot,name)));
  assert.deepEqual(scoped("runner-settings.json").agents,agents);
  const requests=[];
  child.stdin.on("data",line=>{
    const {toolbox_id:id}=JSON.parse(String(line));
    if(!id)return;
    requests.push(id);
    const payload=[{engine:"codex",managed:true,found:false,status:"not_installed",path:profile,command:"private"}];
    setTimeout(()=>child.stdout.write("SKIFF_TOOLBOX "+id+" "+JSON.stringify(payload)+"\n"),50);
  });
  await assert.rejects(invoke("toolboxStatus","other","fixture-node"),/Local device unavailable/);
  await assert.rejects(invoke("toolboxStatus",account,"other"),/Local device unavailable/);
  const readStatus=()=>invoke("toolboxStatus",account,"fixture-node");
  const [one,two]=await Promise.all([readStatus(),readStatus()]);
  assert.deepEqual(one,two);
  assert.equal(requests.length,1);
  assert.equal(one[0].status,"not_installed");
  assert.ok(!Object.hasOwn(one[0],"path")&&!Object.hasOwn(one[0],"command"));
  const folders=[];
  const selected=new Set();
  let revealed;
  shell.showItemInFolder=path=>{revealed=path;};
  child.stdin.on("data",line=>{
    const r=JSON.parse(String(line)).folders;if(!r)return;
    if(r.action==="reveal"){
      const path=join(first,"notes.txt");
      const ok=r.paths[0]==="d".repeat(32)&&selected.has(path);
      return child.stdout.write("SKIFF_FOLDERS "+JSON.stringify({id:r.id,ok,paths:[path]})+"\n");
    }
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
    revealed=undefined;
    const reveal=(id="b".repeat(32),node=status.node_id)=>invoke("revealResourceFile","a".repeat(32),id,node);
    await assert.rejects(reveal(undefined,"other"),/NOT_LOCAL/);
    await assert.rejects(reveal("../notes.txt"),/ACCESS_REVOKED/);
    await assert.rejects(reveal("c".repeat(32)),/NOT_FOUND/);
    await assert.rejects(reveal("d".repeat(32)),/FILE_CHANGED/);
    await assert.rejects(reveal("e".repeat(32)),/NODE_OFFLINE/);
    await assert.rejects(reveal("f".repeat(32)),/INTERRUPTED/);
    selected.clear();
    await assert.rejects(reveal(),/ACCESS_REVOKED/);
    assert.equal(revealed,undefined);
    selected.add(file);
    assert.equal(await reveal(),undefined);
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

  const emptySelection=agents.map(agent=>({...agent,enabled:false}));
  const configure=(choices,token="fixture")=>invoke("configureRunner",{server:connection.baseUrl,user_id:"a".repeat(32),token,agents:choices});
  await configure(emptySelection);
  await invoke("startRunner");
  assert.deepEqual(configurations.at(-1).engines,{});
  const emptySelectionConfig=scoped("runner-config.json");
  const environment=environments.at(-1);
  for(const key of ["HTTP_PROXY","HTTPS_PROXY","ALL_PROXY","http_proxy","https_proxy","all_proxy"])assert.equal(environment[key],proxy);
  assert.equal(environment.NO_PROXY,"localhost,127.0.0.1,::1");
  assert.equal(environment.no_proxy,environment.NO_PROXY);
  assert.equal(environment.OPENAI_API_KEY,undefined);
  assert.equal(environment.CODEX_HOME,join(config.state_dir,"cli-home",".codex"));
  assert.equal(environment.CLAUDE_CONFIG_DIR,join(config.state_dir,"cli-home",".claude"));
  for(const key of ["SKIFF_LLM_TOKEN","SKIFF_DEFAULT_PI_FIXTURE"])assert.equal(Object.hasOwn(environment,key),false);
  assert.equal(environment.SKIFF_TOKEN,"fixture");
  // Agent switches are server-owned; refreshing their compatibility
  // snapshot for the same identity must not kill an in-flight worker.
  const active=child;
  const stdin=[];
  active.stdin.on("data",data=>stdin.push(data.toString()));
  const withCodex=emptySelection.map(agent=>({...agent,enabled:agent.kind==="codex"}));
  await assert.rejects(configure(withCodex,"forged"));
  await invoke("refreshAuthSession","fixture");
  assert.equal((await configure(withCodex,"new-fixture-token")).running,true);
  assert.deepEqual((await invoke("runnerStatus")).agents,withCodex);
  assert.deepEqual(scoped("runner-settings.json").agents,withCodex);
  assert.deepEqual(scoped("runner-config.json"),emptySelectionConfig);
  assert.deepEqual(stdin.map(line=>JSON.parse(line)),[{token:"new-fixture-token"}]);
  assert.equal(child,active);
  assert.equal((await configure(emptySelection,"new-fixture-token")).running,true);
  assert.deepEqual((await invoke("runnerStatus")).agents,emptySelection);
  assert.equal(child,active);
  assert.equal(configurations.length,2);
  assert.equal(stops.length,1);
  assert.equal(read("runner-settings.json").extra,"keep");
  // Switching accounts must reject a status read already sent to the old child.
  const sent=new Promise(resolve=>active.stdin.once("data",resolve));
  const pending=assert.rejects(readStatus(),/Local toolbox unavailable/);
  await sent;
  await login("another-account"); // even a repeated login label cannot rebind the old child
  const other="b".repeat(32);
  const otherStatus=await invoke("runnerStatus");
  assert.notEqual(otherStatus.node_id,"fixture-node");
  assert.deepEqual(otherStatus.agents,[]);
  assert.equal(otherStatus.running,false);
  assert.equal(await invoke("claimSetupHint",account),false);
  assert.equal(await invoke("claimSetupHint",other),true);
  await assert.rejects(configure(agents,"another-account"),/Login changed/);
  await assert.rejects(configure(agents,"new-fixture-token"),/Login changed/);
  await invoke("configureRunner",{server:connection.baseUrl,user_id:other,token:"another-account",agents:[]});
  await invoke("startRunner");
  assert.notEqual(configurations.at(-1).state_dir,config.state_dir);
  assert.notEqual(environments.at(-1).CODEX_HOME,environment.CODEX_HOME);
  await assert.rejects(invoke("workingFoldersList",account));
  await pending;
  await assert.rejects(readStatus(),/Local device unavailable/);
  assert.equal(configurations.length,3);
  assert.equal(stops.length,2);
  assert.equal(configurations.at(-1).user_id,other);
  assert.notEqual(child,active);
  await invoke("clearAuthSession");
  assert.equal(stops.length,3);
  await assert.rejects(configure(agents));
  assert.equal((await invoke("runnerStatus")).node_id,"");
  await login("fixture");
  assert.equal((await invoke("runnerStatus")).node_id,config.node_id);
  assert.equal(await invoke("claimSetupHint",account),false);
  await configure(agents);
  await invoke("startRunner");
  assert.deepEqual(configurations.at(-1),config);
  assert.equal(environments.at(-1).CODEX_HOME,environment.CODEX_HOME);
  await invoke("stopRunner");
  assert.equal(stops.length,4);
  assert.equal(scans,0);
}
app.once("browser-window-created",(_event,window)=>window.webContents.once("did-finish-load",()=>check(window).then(()=>app.quit(),error=>{console.error(error);app.exit(1);})));
require("../dist/main");
