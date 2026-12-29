const {app,Tray}=require("electron");
let menu;
const setMenu=Tray.prototype.setContextMenu;
Tray.prototype.setContextMenu=function(value){menu=value;return setMenu.call(this,value);};
const assert=require("node:assert/strict");
const fs=require("node:fs");
const {join}=require("node:path");
const {assertIsolatedDesktopUserData,assertDesktopUserData}=require("./auth-session-harness.cjs");
const profile=assertIsolatedDesktopUserData(process.argv.find(arg=>arg.startsWith("--user-data-dir=")).slice("--user-data-dir=".length));
async function check(window){
  await assertDesktopUserData({evaluate:fn=>fn({app})},profile);
  const call=(method,...args)=>window.webContents.executeJavaScript(`window.skiffDesktop.${method}(${args.map(JSON.stringify).join(",")})`);
  const settings=await call("serverSettings");
  const session={gateway:settings.baseUrl,clientId:settings.clientId,token:"fixture",email:"fixture@example.invalid",expiresAt:Date.now()+3600000};
  if(process.env.PHASE==="logout"){
    await window.webContents.executeJavaScript("void window.skiffDesktop.clearAuthSession()");
    await fetch(settings.baseUrl+"/pending",{signal:AbortSignal.timeout(5000)});
    return;
  }
  if(process.env.PHASE==="upgrade"){
    require("../dist/auth-session").AuthSessionStore.prototype.restore=function(){return this.store(session);};
    await call("authSession");
    const state=()=>JSON.parse(fs.readFileSync(join(profile,"runner-instance.json")));
    const {pid}=state();
    await call("configureRunner",{server:settings.baseUrl,user_id:"a".repeat(32),token:"fixture",agents:[]});
    const started=await call("startRunner");
    assert.equal(started.running,true);
    assert.equal(state().pid,pid);
    assert.equal((await call("skillCacheStats")).protectedVersions,1);
    assert.equal(started.draining,true);
    await fetch(settings.baseUrl+"/finish");
    for(let i=0;i<150;i++){
      await new Promise(r=>setTimeout(r,40));
      const s=await call("runnerStatus");
      if(s.running&&!s.draining)break;
    }
    assert.notEqual(state().pid,pid);
    assert.equal((await call("runnerStatus")).draining,false);
    await call("clearAuthSession");
    return;
  }
  await call("storeAuthSession",session);
  assert.equal((await call("runnerStatus")).running,false);
  assert.equal((await call("skillCacheStats")).versions,2);
  assert.equal((await call("skillCacheStats")).protectedVersions,1);
  assert.deepEqual(await call("clearSkillCache"),{bytes:4,versions:1,protectedVersions:1,skippedVersions:0,skippedNodes:0,releasedBytes:4,clearedVersions:1});
  assert.equal((await call("skillCacheStats")).bytes,4);
  // Exercise the authenticated control protocol, then quit without stopping.
  // The session endpoint is a test-owned loopback socket, never the real desktop.
  const dir=join(require("../dist/runner-profile").runnerProfile(profile,settings.baseUrl,"a".repeat(32)).state,"skill-cache","b".repeat(32),"3");
  fs.mkdirSync(dir,{recursive:true});fs.writeFileSync(join(dir,"SKILL.md"),"body",{mode:0o400});fs.chmodSync(join(dir,"SKILL.md"),0o400);fs.chmodSync(dir,0o500);
  await call("configureRunner",{server:settings.baseUrl,user_id:"a".repeat(32),token:"fixture",agents:[]});
  assert.equal((await call("startRunner")).running,true);
  try {
    assert.equal((await call("skillCacheStats")).protectedVersions,1);
    assert.deepEqual(await call("clearSkillCache"),{bytes:4,versions:1,protectedVersions:1,skippedVersions:0,skippedNodes:0,releasedBytes:4,clearedVersions:1});
    assert.equal(fs.existsSync(dir),false);
    // Closing the window keeps the busy runner. The actual tray action must stop it.
    await fetch(settings.baseUrl+"/ready",{signal:AbortSignal.timeout(10000)});
    window.close();
    assert.equal(window.isDestroyed(),false);
    assert.equal(window.isVisible(),false);
    assert.equal((await call("runnerStatus")).running,true);
  } catch(error) {await call("stopRunner");throw error;}
}
app.once("browser-window-created",(_event,window)=>window.webContents.once("did-finish-load",()=>check(window).then(()=>menu.items.find(i=>["退出派派协作","Quit PaiCo"].includes(i.label)).click()).catch(error=>{console.error(error);app.exit(1);})));
require("../dist/main");
