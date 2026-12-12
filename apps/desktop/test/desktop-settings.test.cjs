const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const test=require("node:test");
const assert=require("node:assert/strict");
const {writeFileSync,mkdirSync,symlinkSync}=require("node:fs");
const {join}=require("node:path");
const {receiveDirectory,patchDesktopSettings,readDesktopSettings,revealableFile}=require("../dist/desktop-settings.js");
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
