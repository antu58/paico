// Real Electron IPC integration using a dedicated temporary userData, downloads,
// native folder-picker fixture and real Go runner probe.
const assert=require("node:assert/strict");
const {writeFileSync,mkdirSync,readFileSync,realpathSync,existsSync}=require("node:fs");
const {resolve,join}=require("node:path");
const {spawnSync}=require("node:child_process");
const {_electron}=require("playwright");
const {resolveDesktopTestUserData,assertDesktopUserData}=require("../../../apps/desktop/test/auth-session-harness.cjs");
const executablePath=require("../../../apps/desktop/node_modules/electron");
const {userData:profile,cleanup}=resolveDesktopTestUserData();
const root=profile,downloads=join(root,"Downloads"),chosen=join(root,"chosen"),home=join(root,"home");
const binary=join(root,"node-runner"),entry=join(root,"entry.cjs"),codex=join(root,"codex");
const agentConfig=Object.fromEntries(["codex","claude","agy","gemini","zcode"].map(name=>[name,{executable:name==="codex"?codex:join(root,"missing-"+name)}]));
function prepareFixture(){
 for(const dir of [downloads,chosen,home])mkdirSync(dir);
 writeFileSync(codex,"#!/bin/sh\nprintf 'codex fixture 1.0\\n'\n",{mode:0o700});
 const result=spawnSync("go",["build","-o",binary,"./node-runner"],{cwd:resolve(__dirname,"../../.."),stdio:"inherit"});
 if(result.status!==0)throw Error("runner build failed");
 writeFileSync(entry,`
const { app,dialog }=require("electron");
app.setName("Skiff Stage1 Audit");
app.setPath("userData",${JSON.stringify(profile)});
app.setPath("sessionData",${JSON.stringify(profile)});
app.setPath("downloads",${JSON.stringify(downloads)});
const native=dialog.showOpenDialog.bind(dialog);
dialog.showOpenDialog=(win,opts)=>opts?.title==="选择接收文件目录"?Promise.resolve({canceled:false,filePaths:[${JSON.stringify(chosen)}]}):native(win,opts);
require(${JSON.stringify(resolve(__dirname,"../../../apps/desktop/dist/main.js"))});
`);
}
let current;
async function launch(){
 current=await _electron.launch({executablePath,args:[entry,"--user-data-dir="+profile,"--disable-gpu"],env:{...process.env,HOME:home,SKIFF_WEB_URL:process.env.SKIFF_AUDIT_URL||"http://127.0.0.1:5190",SKIFF_GATEWAY_URL:"http://127.0.0.1:28130",SKIFF_RUNNER_BINARY:binary,SKIFF_AGENT_CONFIG:JSON.stringify(agentConfig)},timeout:30000});
 await assertDesktopUserData(current,profile);
 const page=await current.firstWindow();await page.locator(".app-shell").waitFor();
 return page;
}
(async()=>{
 try{
 prepareFixture();
 let page=await launch();
 assert.equal(await page.evaluate(()=>window.skiffDesktop.receiveDir()),downloads);
 const probes=await page.evaluate(()=>window.skiffDesktop.probeLocalAgents());
 assert.equal(probes.length,5);
 assert.equal(probes.find(x=>x.engine==="codex").found,true);
 // The real runner reports the normalized version, not the CLI banner.
 assert.equal(probes.find(x=>x.engine==="codex").version,"1.0");
 assert.equal(probes.filter(x=>!x.found).length,4);
 await page.locator("nav[aria-label=主导航]").getByRole("button",{name:"设备",exact:true}).click();
 await page.getByRole("button",{name:/本机.*Desktop/}).click();
 await page.getByRole("button",{name:"管理智能体",exact:true}).click();
 const dialog=page.getByRole("dialog");
 await dialog.getByText("Codex",{exact:true}).waitFor();
 // The preview dialog uses its own deterministic catalog. The actual local
 // runner's one-found/four-missing result is asserted via real IPC above.
 await dialog.getByRole("button",{name:"重新扫描",exact:true}).waitFor();
 await dialog.getByText("未安装",{exact:true}).waitFor();
 assert.equal(await dialog.locator(".manage-agent-row").count(),5);
 assert.equal(await dialog.getByRole("switch").count(),4);
 assert.equal(await dialog.getByRole("switch",{name:"Codex",exact:true}).isEnabled(),true);
 assert.equal(await dialog.getByRole("switch",{name:"Claude Code",exact:true}).isDisabled(),true);
 assert.equal(await dialog.getByText("未安装",{exact:true}).count(),1);
 const box=await dialog.boundingBox(),viewport=await page.evaluate(()=>({width:innerWidth,height:innerHeight}));
 assert.ok(box.x>=0&&box.y>=0&&box.x+box.width<=viewport.width+1&&box.y+box.height<=viewport.height+1);
 if(process.env.SKIFF_QA_DIR){
  mkdirSync(process.env.SKIFF_QA_DIR,{recursive:true});
  await page.screenshot({path:join(process.env.SKIFF_QA_DIR,"electron-manage-agents.png"),animations:"disabled"});
 }
 await page.keyboard.press("Escape");
 await page.getByRole("button",{name:/研发 Mac|MacBook Pro/}).click();
 assert.equal(await page.getByRole("button",{name:"管理智能体",exact:true}).count(),0);
 assert.equal(await page.evaluate(()=>window.skiffDesktop.selectReceiveDir()),realpathSync(chosen));
 assert.equal(JSON.parse(readFileSync(join(profile,"desktop-settings.json"),"utf8")).receiveDir,realpathSync(chosen));
 await current.close();current=undefined;
 page=await launch();
 assert.equal(await page.evaluate(()=>window.skiffDesktop.receiveDir()),realpathSync(chosen));
 assert.equal(await page.evaluate(()=>window.skiffDesktop.resetReceiveDir()),downloads);
 assert.equal(JSON.parse(readFileSync(join(profile,"desktop-settings.json"),"utf8")).receiveDir,downloads);
 assert.equal(existsSync(join(home,".skiff")),false);
 console.log("PASS real Electron IPC, isolated userData, native picker fixture, receiveDir persisted/reloaded/reset; real Go probe found 1/missing 4; modal bounded; no retired directory");
 }finally{if(current)await current.close();cleanup();}
})().catch(err=>{console.error(err);process.exitCode=1});
