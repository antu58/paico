const { test, before, after } = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync, execFile } = require("node:child_process");
const { promisify } = require("node:util");
const { createServer } = require("node:http");
const { createHash } = require("node:crypto");
const { EventEmitter } = require("node:events");
const { PassThrough } = require("node:stream");
const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const { SkillCacheControl } = require("../dist/skill-cache");

const user = "a".repeat(32), skill = "b".repeat(32), worker = "c".repeat(32);
const digest = contents => createHash("sha256").update(contents).digest("hex");
let buildProfile, binary;
before(() => {
  buildProfile = resolveDesktopTestUserData();
  binary = join(buildProfile.userData, process.platform === "win32" ? "node-runner.exe" : "node-runner");
  execFileSync("go", ["build", "-o", binary, "./node-runner"], { cwd: resolve(__dirname, "../../.."), timeout: 120000 });
});
after(() => buildProfile?.cleanup());

// Restore only test-owned fixture modes for teardown; never traverse links.
function thaw(path) {
  const info = fs.lstatSync(path);
  if (!info.isDirectory()) return;
  fs.chmodSync(path, 0o700);
  for (const child of fs.readdirSync(path)) thaw(join(path, child));
}
function fixture(t) {
  const {userData, cleanup} = resolveDesktopTestUserData();
  t.after(() => { thaw(userData); cleanup(); });
  const node = id => join(userData, "node-state", id);
  function version(v, {id=user, skillId=skill, body="body", references=false}={}) {
    const dir = join(node(id), "skill-cache", skillId, String(v));
    fs.mkdirSync(dir, {recursive: true, mode: 0o700});
    fs.writeFileSync(join(dir,"SKILL.md"), body, {mode: 0o400});
    fs.chmodSync(join(dir,"SKILL.md"), 0o400);
    let bytes = Buffer.byteLength(body);
    if (references) {
      const content = "reference content";
      const manifest = JSON.stringify([{path:"references/nested/readme.txt",size:Buffer.byteLength(content),content_hash:digest(content)}]);
      const refs = join(dir,"references","nested");
      fs.mkdirSync(refs,{recursive:true});
      fs.writeFileSync(join(refs,"readme.txt"),content,{mode:0o400});
      fs.chmodSync(join(refs,"readme.txt"),0o400);
      fs.writeFileSync(join(dir,".skiff-references.json"),manifest,{mode:0o400});
      fs.chmodSync(join(dir,".skiff-references.json"),0o400);
      fs.chmodSync(refs,0o500);fs.chmodSync(join(dir,"references"),0o500);
      bytes += Buffer.byteLength(manifest) + Buffer.byteLength(content);
    }
    fs.chmodSync(dir,0o500);
    return {dir,bytes};
  }
  const json = (name,value,id=user) => {
    const file=join(node(id),name);
    fs.mkdirSync(resolve(file,".."),{recursive:true});
    fs.writeFileSync(file,JSON.stringify(value),{mode:0o600});
    return file;
  };
  const control = new SkillCacheControl();
  return {userData,node,version,json,stats:()=>control.run(binary,userData,null,false),clear:()=>control.run(binary,userData,null,true)};
}
const pin = version => ({skill_id:skill,version,content_hash:digest("body"),name:"Fixture",description:""});

test("stats and cleanup traverse immutable skill packages across nodes, then remove empty skill directories", async t => {
  const f=fixture(t);
  const a=f.version(1,{body:"你好",references:true}), b=f.version(2,{id:"d".repeat(32)});
  const credential=f.json("node-identity.json",{secret:"unchanged"});
  fs.writeFileSync(join(f.userData,"desktop-settings.json"),"settings");
  fs.mkdirSync(join(f.node(user),"worker-sessions"));
  fs.writeFileSync(join(f.node(user),"worker-sessions","draft"),"draft");
  if(process.platform!=="win32"){
    assert.equal(fs.statSync(a.dir).mode&0o777,0o500);
    assert.equal(fs.statSync(join(a.dir,"SKILL.md")).mode&0o777,0o400);
  }
  assert.deepEqual(await f.stats(),{bytes:a.bytes+b.bytes,versions:2,protectedVersions:0,skippedVersions:0,skippedNodes:0,releasedBytes:0,clearedVersions:0});
  assert.deepEqual(await f.clear(),{bytes:0,versions:0,protectedVersions:0,skippedVersions:0,skippedNodes:0,releasedBytes:a.bytes+b.bytes,clearedVersions:2});
  assert.equal(fs.existsSync(resolve(a.dir,"..")),false);
  assert.equal(fs.existsSync(resolve(b.dir,"..")),false);
  assert.equal(fs.readFileSync(credential,"utf8"),'{"secret":"unchanged"}');
  assert.equal(fs.readFileSync(join(f.userData,"desktop-settings.json"),"utf8"),"settings");
  assert.equal(fs.readFileSync(join(f.node(user),"worker-sessions","draft"),"utf8"),"draft");
  assert.equal((await f.clear()).clearedVersions,0);
});

test("pending and running command receipts plus durable worker pins protect exactly their versions", async t => {
  const f=fixture(t);
  const a=f.version(1),b=f.version(2),c=f.version(3),d=f.version(4);
  const pinFile=f.json(`worker-skills/${worker}.json`,[pin(1),pin(1)]);
  const stateFile=f.json(`worker-state/${worker}.json`,{user_id:user,node_id:"desktop-fixture",commands:[
    {command_id:"first",worker_id:worker,command_type:"worker_resume",status:"accepted",job:{worker_id:worker,user_id:user,node_id:"desktop-fixture",skills:[pin(2)]}},
    {command_id:"second",worker_id:worker,command_type:"worker_resume",status:"started",job:{worker_id:worker,user_id:user,node_id:"desktop-fixture",skills:[pin(3)]}},
    {command_id:"prior",worker_id:worker,command_type:"worker_resume",status:"handled"},
  ]});
  const retired=f.json("retired-skills.json",{[`${skill}/1`]:true});
  const before=[pinFile,stateFile,retired].map(file=>fs.readFileSync(file,"utf8"));
  assert.equal((await f.stats()).protectedVersions,3);
  const result=await f.clear();
  assert.deepEqual(result,{bytes:a.bytes+b.bytes+c.bytes,versions:3,protectedVersions:3,skippedVersions:0,skippedNodes:0,releasedBytes:d.bytes,clearedVersions:1});
  for(const row of [a,b,c])assert.equal(fs.readFileSync(join(row.dir,"SKILL.md"),"utf8"),"body");
  assert.deepEqual([pinFile,stateFile,retired].map(file=>fs.readFileSync(file,"utf8")),before);
  assert.equal(fs.existsSync(d.dir),false);
  fs.unlinkSync(pinFile);fs.unlinkSync(stateFile);
  assert.equal((await f.clear()).clearedVersions,3);
});

test("invalid sidecars protect the entire affected node but not other nodes", async t=>{
  const f=fixture(t); const a=f.version(1), b=f.version(1,{id:"d".repeat(32)});
  const record=f.json(`worker-skills/${worker}.json`,[{skill_id:skill,version:1}]);
  const result=await f.clear();
  assert.deepEqual(result,{bytes:a.bytes,versions:1,protectedVersions:0,skippedVersions:1,skippedNodes:1,releasedBytes:b.bytes,clearedVersions:1});
  for(const malformed of ["{","null",'{"not":"an array"}']){
    fs.writeFileSync(record,malformed);
    assert.equal((await f.clear()).clearedVersions,0);
  }
  fs.unlinkSync(record);
  const command=f.json(`worker-state/${worker}.json`,{user_id:user,node_id:"desktop-fixture",commands:[{worker_id:worker,command_type:"worker_resume",status:"started"}]});
  assert.equal((await f.clear()).skippedVersions,1);
  fs.unlinkSync(command);
  const retired=f.json("retired-skills.json",{bad:true});
  assert.equal((await f.clear()).skippedVersions,1);
  fs.unlinkSync(retired);
  assert.equal((await f.clear()).clearedVersions,1);
});

test("a failed live request never falls back to offline deletion", async t=>{
  const f=fixture(t),row=f.version(1),control=new SkillCacheControl();
  const child=new PassThrough();
  child.once("data",data=>{
    const request=JSON.parse(data.toString());
    assert.equal(request.cache_action,"clear");
    assert.equal(control.receiveLine(child,"SKIFF_CACHE_RESULT "+JSON.stringify({id:"not-our-request",failed:false})),true);
    queueMicrotask(()=>child.destroy());
  });
  await assert.rejects(control.run(binary,f.userData,child,true),/Could not inspect local skill cache/);
  assert.equal(fs.existsSync(row.dir),true);
  assert.equal(child.listenerCount("close"),0);
});

test("symlinks, hardlinks and unexpected files are never traversed or chmodded", {skip:process.platform==="win32"}, async t=>{
  const f=fixture(t); const a=f.version(1), b=f.version(2), c=f.version(3), d=f.version(4);
  const outside=join(f.userData,"outside");fs.mkdirSync(outside);const sentinel=join(outside,"sentinel");fs.writeFileSync(sentinel,"private",{mode:0o400});
  fs.chmodSync(a.dir,0o700);fs.symlinkSync(outside,join(a.dir,"references"),"dir");fs.chmodSync(a.dir,0o500);
  fs.chmodSync(b.dir,0o700);fs.unlinkSync(join(b.dir,"SKILL.md"));fs.linkSync(sentinel,join(b.dir,"SKILL.md"));fs.chmodSync(b.dir,0o500);
  fs.chmodSync(c.dir,0o700);fs.writeFileSync(join(c.dir,"unexpected.txt"),"do not touch");fs.chmodSync(c.dir,0o500);
  fs.symlinkSync(outside,join(f.userData,"node-state","f".repeat(32)),"dir");
  fs.symlinkSync(outside,join(f.node(user),"skill-cache","e".repeat(32)),"dir");
  fs.symlinkSync(outside,join(resolve(a.dir,".."),"5"),"dir");
  const result=await f.clear();
  assert.equal(result.clearedVersions,1);assert.equal(result.releasedBytes,d.bytes);assert.equal(result.versions,3);assert.equal(result.skippedVersions,3);
  assert.equal(fs.readFileSync(sentinel,"utf8"),"private");assert.equal(fs.statSync(sentinel).mode&0o777,0o400);
  assert.equal(fs.readFileSync(join(c.dir,"unexpected.txt"),"utf8"),"do not touch");
  const pinDir=join(f.node(user),"worker-skills");fs.symlinkSync(outside,pinDir,"dir");
  assert.equal((await f.clear()).skippedNodes,1);
  fs.unlinkSync(pinDir);
  const cacheRoot=join(f.node(user),"skill-cache");fs.renameSync(cacheRoot,cacheRoot+"-old");fs.symlinkSync(outside,cacheRoot,"dir");
  assert.equal((await f.clear()).skippedNodes,1);assert.equal(fs.readFileSync(sentinel,"utf8"),"private");
});

test("real Electron tray quits a busy device; an attached upgrade still drains before switching", async t=>{
  const f=fixture(t); const a=f.version(1),b=f.version(2);
  f.json(`worker-skills/${worker}.json`,[pin(1)]);
  const {WebSocketServer}=require("ws");
  const session="e".repeat(32);
  let peer,registrations=0;
  const firstFrame=Promise.withResolvers(),logout=Promise.withResolvers();
  const events=[];
  const endpoint=require("node:net").createServer(socket=>{peer=socket;socket.write("before");});
  await new Promise(resolve=>endpoint.listen(0,"127.0.0.1",resolve));
  const gateway=createServer((req,res)=>{
    if(req.url==="/pending")return logout.promise.then(()=>res.end());
    if(req.url==="/api/logout"&&registrations===0){logout.resolve(Date.now());return;}
    if(req.url==="/ready")return firstFrame.promise.then(()=>res.end());
    if(req.url==="/finish")peer.write("after");
    res.end(req.url==="/api/me"?JSON.stringify({user_id:user}):"<!doctype html><title>Skill cache fixture</title>");
  });
  const ws=new WebSocketServer({server:gateway,path:"/ws/node"});
  ws.on("connection",client=>client.on("message",raw=>{
    const m=JSON.parse(raw);
    const send=frame=>client.send(JSON.stringify(frame));
    if(m.type==="register"){
      send({type:"registered",user_id:user,node_id:m.node_id});
      if(++registrations<=4)send({type:"desktop_open",session_id:session});
    }else if(m.type==="desktop_output"){
      const value=Buffer.from(m.data,"base64").toString();
      events.push(value);
      if(value==="before")firstFrame.resolve();
      if(value==="after")send({type:"terminal_open",session_id:worker});
    }else if(m.type==="terminal_close"&&m.session_id===worker){
      events.push(m.error);
      peer.end();
    }else if(m.type==="desktop_close")events.push("ended");
  }));
  try{
    await new Promise((resolve,reject)=>{gateway.once("error",reject);gateway.listen(0,"127.0.0.1",resolve);});
    const origin="http://127.0.0.1:"+gateway.address().port;
    const profile=require("../dist/runner-profile").runnerProfile(f.userData,origin,user);
    const root=profile.state;
    for(const name of fs.readdirSync(f.node(user)))fs.renameSync(join(f.node(user),name),join(root,name));
    const isolatedHome=resolveDesktopTestUserData();t.after(isolatedHome.cleanup);
    const home=isolatedHome.userData;
    const env={...process.env,HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,XDG_CONFIG_HOME:home,XDG_CACHE_HOME:home,CODEX_HOME:home,CLAUDE_CONFIG_DIR:home,PI_CODING_AGENT_DIR:home,SKIFF_WEB_URL:origin,SKIFF_GATEWAY_URL:origin,SKIFF_OIDC_CLIENT_ID:"skiff-local-cli",SKIFF_RUNNER_BINARY:binary,SKIFF_AGENT_CONFIG:"{}"};
    delete env.ELECTRON_RUN_AS_NODE;
    delete env.CLOUD_NODE_SECRET;
    const upgraded=join(buildProfile.userData,"upgraded.exe");
    execFileSync("go",["build","-ldflags=-s -w","-o",upgraded,"./node-runner"],{cwd:resolve(__dirname,"../../.."),timeout:120000});
    env.SKIFF_ENABLE_REMOTE_DESKTOP="true";
    env.SKIFF_ENABLE_TERMINAL="false";
    env.SKIFF_VNC_ADDR="127.0.0.1:"+endpoint.address().port;
    const launch=phase=>promisify(execFile)(require("electron"),[join(__dirname,"skill-cache-ipc.fixture.cjs"),"--user-data-dir="+f.userData,"--use-mock-keychain","--disable-gpu"],{env:{...env,PHASE:phase},timeout:45000,killSignal:"SIGKILL"});
    const state=join(f.userData,"runner-instance.json");
    try {
      await launch("logout");
      assert.ok(Date.now()-await logout.promise<4000,"tray quit waited for stalled logout");
      await launch("first");
      assert.equal(fs.existsSync(state),false,"tray quit left a busy runner");
      assert.equal(registrations,1);
      assert.equal(peer.destroyed,true);
      events.length=0;
      // An older launcher provided no parent pipe. Lose IPC during a busy upgrade.
      const lifecycle=require("../dist/runner-lifecycle");
      const config=join(profile.root,"runner-config.json");
      for(const crash of [false,true]){
        const legacy=require("node:child_process").spawn(binary,["-config",config,"-desktop-control"],
          {cwd:f.userData,env:{...env,SKIFF_TOKEN:"fixture",PAICO_MANAGED_HOME:profile.home},windowsHide:true,stdio:"ignore"});
        try {
          for(let i=0;!events.length&&i<200;i++)await new Promise(r=>setTimeout(r,25));
          if(crash){
            const pid=execFileSync(process.execPath,["-e",`
              const [modulePath,root,binary,config]=process.argv.slice(1);
              require(modulePath).openRunner(root,binary,config,{SKIFF_TOKEN:"fixture"}).then(r=>{
                require("node:fs").writeSync(1,String(r.instance.pid));
                process.exit(0);
              });
            `,require.resolve("../dist/runner-lifecycle"),f.userData,upgraded,config],{timeout:10000,windowsHide:true});
            assert.equal(Number(pid),legacy.pid);
            for(let i=0;fs.existsSync(state)&&i<120;i++)await new Promise(r=>setTimeout(r,25));
          }else{
            const old=await lifecycle.openRunner(f.userData,upgraded,config,{SKIFF_TOKEN:"fixture"});
            assert.equal(old.instance.pid,legacy.pid);
            assert.ok(old.health.busy&&old.draining);
            old.socket.destroy();
            const record=fs.readFileSync(state);
            fs.appendFileSync(state," ");
            try { await assert.rejects(lifecycle.quitRunner(f.userData),/identity/); }
            finally { fs.writeFileSync(state,record); }
            assert.equal(peer.destroyed,false);
            await lifecycle.quitRunner(f.userData);
          }
          assert.equal(fs.existsSync(state),false,"lost busy legacy instance");
          events.length=0;
        } finally {
          if(legacy.exitCode===null)await lifecycle.stopInstance(f.userData);
        }
      }
      // A still-running launcher, not an orphan, owns this upgrade fixture.
      const active=await require("../dist/runner-lifecycle").openRunner(f.userData,binary,join(profile.root,"runner-config.json"),
        {...env,SKIFF_TOKEN:"fixture",PAICO_MANAGED_HOME:profile.home});
      active.socket.destroy();
      for(let i=0;!events.length&&i<200;i++)await new Promise(r=>setTimeout(r,25));
      assert.deepEqual(events,["before"]);
      env.SKIFF_RUNNER_BINARY=upgraded;
      await launch("upgrade");
      assert.deepEqual(events,["before","after","Device updating, retry later","ended"]);
      assert.equal(fs.existsSync(state),false);
    } finally {
      if(fs.existsSync(state))await require("../dist/runner-lifecycle").stopInstance(f.userData);
    }
    assert.equal(fs.existsSync(join(root,"skill-cache",skill,"1")),true);assert.equal(fs.existsSync(join(root,"skill-cache",skill,"2")),false);
  }finally{
    peer?.destroy();endpoint.close();
    for(const socket of ws.clients)socket.terminate();
    ws.close();
    await new Promise(resolve=>gateway.close(resolve));
  }
});
