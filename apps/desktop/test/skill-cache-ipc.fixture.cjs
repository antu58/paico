const {app}=require("electron");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const {join}=require("node:path");
const {assertIsolatedDesktopUserData,assertDesktopUserData}=require("./auth-session-harness.cjs");
const profile=assertIsolatedDesktopUserData(process.argv.find(arg=>arg.startsWith("--user-data-dir=")).slice("--user-data-dir=".length));
async function check(window){
  await assertDesktopUserData({evaluate:fn=>fn({app})},profile);
  const call=(method,...args)=>window.webContents.executeJavaScript(`window.skiffDesktop.${method}(${args.map(JSON.stringify).join(",")})`);
  const settings=await call("serverSettings");
  await call("storeAuthSession",{gateway:settings.baseUrl,clientId:settings.clientId,token:"fixture",email:"fixture@example.invalid",expiresAt:Date.now()+3600000});
  assert.equal((await call("runnerStatus")).running,false);
  assert.equal((await call("skillCacheStats")).versions,2);
  assert.equal((await call("skillCacheStats")).protectedVersions,1);
  assert.deepEqual(await call("clearSkillCache"),{bytes:4,versions:1,protectedVersions:1,skippedVersions:0,skippedNodes:0,releasedBytes:4,clearedVersions:1});
  assert.equal((await call("skillCacheStats")).bytes,4);
  // Exercise the live stdin/stdout protocol with the real managed process.
  // The loopback fixture deliberately never registers a worker connection.
  const dir=join(require("../dist/runner-profile").runnerProfile(profile,settings.baseUrl,"a".repeat(32)).state,"skill-cache","b".repeat(32),"3");
  fs.mkdirSync(dir,{recursive:true});fs.writeFileSync(join(dir,"SKILL.md"),"body",{mode:0o400});fs.chmodSync(join(dir,"SKILL.md"),0o400);fs.chmodSync(dir,0o500);
  await call("configureRunner",{server:settings.baseUrl,user_id:"a".repeat(32),token:"fixture",agents:[]});
  assert.equal((await call("startRunner")).running,true);
  try {
    assert.equal((await call("skillCacheStats")).protectedVersions,1);
    assert.deepEqual(await call("clearSkillCache"),{bytes:4,versions:1,protectedVersions:1,skippedVersions:0,skippedNodes:0,releasedBytes:4,clearedVersions:1});
    assert.equal(fs.existsSync(dir),false);
    assert.equal((await call("runnerStatus")).running,true);
  } finally {await call("stopRunner");}
}
app.once("browser-window-created",(_event,window)=>window.webContents.once("did-finish-load",()=>check(window).then(()=>app.quit(),error=>{console.error(error);app.exit(1);})));
require("../dist/main");
