const {test}=require("node:test");
const assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {createHash}=require("node:crypto");
const fs=require("node:fs");
const {join,resolve}=require("node:path");
const {openRunner,stopInstance,quitRunner}=require("../dist/runner-lifecycle");
const {resolveDesktopTestUserData}=require("./auth-session-harness.cjs");
const {runnerProfile}=require("../dist/runner-profile");

test("detached instance verifies directory, account and control, reuses equal binaries and replaces idle old ones and reaps owned children on quit and parent death",{timeout:260000},async t=>{
  const cp=require("node:child_process");
  const spawn=cp.spawn;
  const launched=t.mock.method(cp,"spawn",(file,args,options)=>{
    assert.equal(options.windowsHide,true);
    assert.ok(!options.shell);
    assert.equal(options.detached,process.platform!=="win32");
    assert.equal(options.stdio[0],"pipe");
    assert.ok(args.includes("-desktop-parent"));
    return spawn(file,args,options);
  });
  const a=resolveDesktopTestUserData(),b=resolveDesktopTestUserData();
  t.after(a.cleanup);t.after(b.cleanup);
  const data=a.userData, user="a".repeat(32),server="http://127.0.0.1:1";
  const state=join(data,"runner-instance.json");
  const first=join(data,"first runner.exe"),second=join(data,"第二个 runner.exe");
  for(const binary of [first,second])
    execFileSync("go",["build",...(binary===second?["-ldflags=-s -w"]:[]),"-o",binary,"./node-runner"],{cwd:resolve(__dirname,"../../.."),timeout:120000});
  const open=(root,binary=first,id=user)=>{
    const p=runnerProfile(root,server,id);
    const path=join(p.root,"runner-config.json");
    fs.writeFileSync(path,JSON.stringify({server,user_id:id,node_id:p.node_id,state_dir:p.state,device_type:"desktop",client_version:"1.2.3",
      ...(id===user?{}:{host_node:process.execPath,host_module:join(data,"host.mjs")})}));
    return openRunner(root,binary,path,{SKIFF_TOKEN:"fixture",HOME:root,USERPROFILE:root,PAICO_MANAGED_HOME:p.home,PATH:"",SystemRoot:process.env.SystemRoot});
  };
  const instance=()=>JSON.parse(fs.readFileSync(state));
  const marker=join(data,"descendant");
  const wait=async (check,message)=>{
    const deadline=Date.now()+8000;
    while(!check()){
      assert.ok(Date.now()<deadline,message);
      await new Promise(resolve=>setTimeout(resolve,30));
    }
  };
  const gone=pid=>{
    try { process.kill(pid,0);return false; }
    catch(error){ assert.equal(error.code,"ESRCH");return true; }
  };
  let r,s;
  try {
    r=await open(data);
    assert.equal(launched.mock.callCount(),1);
    const old=instance();
    assert.equal(old.version,"1.2.3");
    assert.equal(old.hash,createHash("sha256").update(fs.readFileSync(first)).digest("hex"));
    assert.equal(JSON.stringify(old).includes("fixture"),false);
    if(process.platform!=="win32"){
      assert.equal(fs.statSync(state).mode&0o777,0o600);
      assert.equal(Number(execFileSync("ps",["-o","pgid=","-p",String(old.pid)])),old.pid);
    }
    r.socket.destroy();r=undefined;
    fs.writeFileSync(state,JSON.stringify({...old,key:"0".repeat(64)}));
    try {await assert.rejects(open(data));} finally {fs.writeFileSync(state,JSON.stringify(old));}
    fs.copyFileSync(state,join(b.userData,"runner-instance.json"));
    await assert.rejects(open(b.userData));
    fs.unlinkSync(join(b.userData,"runner-instance.json"));
    s=await open(b.userData);
    r=await open(data);
    assert.equal(instance().pid,old.pid);
    r.socket.destroy();r=undefined;
    r=await open(data,second);
    const replacement=instance().pid;
    assert.notEqual(replacement,old.pid);
    r.socket.destroy();r=undefined;
    // Hang during the portable runtime check with a real grandchild outside
    // the probe's process group. A bare runner kill must fail this test.
    fs.writeFileSync(join(data,"host.mjs"),`
      import {spawn} from "node:child_process";
      spawn(process.execPath,["-e","process.on('SIGTERM',()=>{});require('fs').writeFileSync('descendant',String(process.pid));setTimeout(()=>{},30000)"],
        {windowsHide:true,detached:process.platform!=="win32",stdio:"ignore"});
    `);
    r=await open(data,second,"b".repeat(32));
    assert.notEqual(instance().pid,replacement);
    assert.notEqual(instance().binding,old.binding);
    {
      await wait(()=>fs.existsSync(marker),"runtime probe did not start");
      const descendant=Number(fs.readFileSync(marker));
      assert.ok(descendant>1&&!gone(descendant));
      fs.unlinkSync(marker);
      const pid=r.instance.pid;
      await quitRunner(data);
      assert.ok(gone(pid));
      await wait(()=>gone(descendant),"runtime descendant survived Quit");
      assert.equal(fs.existsSync(state),false);
      // Lose the launcher without running any Electron quit handlers.
      const config=join(runnerProfile(data,server,"b".repeat(32)).root,"runner-config.json");
      const orphan=Number(execFileSync(process.execPath,["-e",`
        const [modulePath,root,binary,config]=process.argv.slice(1);
        require(modulePath).openRunner(root,binary,config,{SKIFF_TOKEN:"fixture",HOME:root,USERPROFILE:root,PATH:"",SystemRoot:process.env.SystemRoot}).then(r=>{
          const fs=require("node:fs");
          const poll=()=> {
            if(!fs.existsSync("descendant"))return setTimeout(poll,20);
            fs.writeSync(1,String(r.instance.pid));
            process.exit(0);
          };
          poll();
        });
      `,require.resolve("../dist/runner-lifecycle"),data,second,config],{timeout:10000,cwd:data,windowsHide:true}));
      assert.ok(orphan>1);
      const grandchild=Number(fs.readFileSync(marker));
      assert.ok(grandchild>1);
      await wait(()=>gone(orphan)&&gone(grandchild),"runner tree survived launcher exit");
      assert.equal(fs.existsSync(state),false);
    }
    if(process.platform!=="win32"){
      // Hang the runner while Node and its detached child are both alive.
      fs.unlinkSync(marker);
      const config=join(runnerProfile(data,server,"b".repeat(32)).root,"runner-config.json");
      const result=execFileSync(process.execPath,["-e",`
        const [lifecycle,root,binary,config]=process.argv.slice(1);
        const {openRunner,quitRunner}=require(lifecycle);
        openRunner(root,binary,config,{HOME:root,PATH:"",SKIFF_TOKEN:"fixture"}).then(async r=>{
          const fs=require("node:fs");
          while(!fs.existsSync("descendant"))await new Promise(done=>setTimeout(done,10));
          r.socket.destroy();
          process.kill(r.instance.pid,"SIGSTOP");
          await quitRunner(root);
          require("node:fs").writeSync(1,"reaped");
        });
      `,require.resolve("../dist/runner-lifecycle"),data,first,config],{timeout:12000,cwd:data});
      assert.equal(result.toString(),"reaped");
      const detached=Number(fs.readFileSync(marker));
      try { assert.ok(detached>1 && gone(detached),"detached Node survived hung runner"); }
      finally { if(detached>1&&!gone(detached))process.kill(detached,"SIGKILL"); }
      assert.equal(fs.existsSync(state),false);
      r=await open(data);
      await quitRunner(data);
    }
    assert.equal(s.socket.writable,true);
  } finally {
    await Promise.all([stopInstance(data,r),stopInstance(b.userData,s)]);
  }
  assert.equal(fs.existsSync(state),false);
});
