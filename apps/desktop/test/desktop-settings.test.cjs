const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const test=require("node:test");
const assert=require("node:assert/strict");
const {writeFileSync,mkdirSync,symlinkSync}=require("node:fs");
const {join}=require("node:path");
const {claimSetupHint,receiveDirectory,patchDesktopSettings,readDesktopSettings,revealableFile}=require("../dist/desktop-settings.js");
test("download directory defaults and receive settings preserve power setting",()=>{
 const {userData:root,cleanup}=resolveDesktopTestUserData();
 try{
 const path=join(root,"userData","desktop-settings.json"),downloads=join(root,"Downloads"),chosen=join(root,"chosen");
 assert.equal(receiveDirectory(path,downloads),downloads);
 patchDesktopSettings(path,{preventSleep:true});
 patchDesktopSettings(path,{receiveDir:chosen});
 assert.equal(receiveDirectory(path,downloads),chosen);
 assert.deepEqual(readDesktopSettings(path),{preventSleep:true,receiveDir:chosen});
 patchDesktopSettings(path,{receiveDir:downloads});
 assert.equal(receiveDirectory(path,downloads),downloads);
 }finally{cleanup();}
});
test("reveal only regular files contained in canonical receive directory",()=>{
 const {userData:root,cleanup}=resolveDesktopTestUserData();
 try{
 const dir=join(root,"Downloads");mkdirSync(dir);
 const file=join(dir,"file.txt"),outside=join(root,"outside.txt");writeFileSync(file,"ok");writeFileSync(outside,"no");
 assert.match(revealableFile(dir,file),/file.txt$/);
 assert.throws(()=>revealableFile(dir,outside));
 symlinkSync(outside,join(dir,"link"));assert.throws(()=>revealableFile(dir,join(dir,"link")));
 assert.throws(()=>revealableFile(dir,dir));
 }finally{cleanup();}
});
test("checking local setup is read-only and completion stays local to account, device and gateway",()=>{
 const {userData,cleanup}=resolveDesktopTestUserData();
 try {
   const path=join(userData,"desktop-settings.json");
   patchDesktopSettings(path,{preventSleep:true});
   assert.equal(claimSetupHint(path,"one","mac",null),false);
   assert.equal(claimSetupHint(path,"one","mac","user-a","check"),true);
   assert.equal(readDesktopSettings(path).setupHints,undefined);
   assert.equal(claimSetupHint(path,"one","mac","user-a"),true);
   assert.equal(claimSetupHint(path,"one","mac","user-a","check"),false);
   assert.equal(claimSetupHint(path,"one","mac","user-b"),true);
   assert.equal(claimSetupHint(path,"one","pc","user-a"),true);
   assert.equal(claimSetupHint(path,"two","mac","user-a"),true);
   assert.equal(claimSetupHint(path,"one","mac","user-a"),false);
   assert.equal(readDesktopSettings(path).preventSleep,true);
   assert.ok(!JSON.stringify(readDesktopSettings(path)).includes("user-a"));
 } finally { cleanup(); }
});
