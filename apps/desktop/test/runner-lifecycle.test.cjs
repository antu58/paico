const {test}=require("node:test");
const assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {createHash}=require("node:crypto");
const fs=require("node:fs");
const {join,resolve}=require("node:path");
const {openRunner,stopInstance,quitRunner}=require("../dist/runner-lifecycle");
const {resolveDesktopTestUserData}=require("./auth-session-harness.cjs");
const {runnerProfile}=require("../dist/runner-profile");

test("detached instance verifies directory, account and control, reuses equal binaries and replaces idle old ones and drains only owned macOS children",{timeout:260000},async t=>{
  const a=resolveDesktopTestUserData(),b=resolveDesktopTestUserData();
  t.after(a.cleanup);t.after(b.cleanup);
  const data=a.userData, user="a".repeat(32),server="http://127.0.0.1:1";
  const state=join(data,"runner-instance.json");
  const first=join(data,"first"),second=join(data,"second");
  for(const binary of [first,second])
    execFileSync("go",["build",...(binary===second?["-ldflags=-s -w"]:[]),"-o",binary,"./node-runner"],{cwd:resolve(__dirname,"../../.."),timeout:120000});
  const open=(root,binary=first,id=user)=>{
    const p=runnerProfile(root,server,id);
    const path=join(p.root,"runner-config.json");
    fs.writeFileSync(path,JSON.stringify({server,user_id:id,node_id:p.node_id,state_dir:p.state,device_type:"desktop",client_version:"1.2.3"}));
    return openRunner(root,binary,path,{SKIFF_TOKEN:"fixture",HOME:root,USERPROFILE:root,PAICO_MANAGED_HOME:p.home,PATH:"",SystemRoot:process.env.SystemRoot});
  };
  const instance=()=>JSON.parse(fs.readFileSync(state));
  let r,s;
  try {
    r=await open(data);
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
    r=await open(data,second,"b".repeat(32));
    assert.notEqual(instance().pid,replacement);
    assert.notEqual(instance().binding,old.binding);
    if(process.platform==="darwin"){
      const pid=r.instance.pid;
      await quitRunner(data);
      assert.throws(()=>process.kill(pid,0),{code:"ESRCH"});
      assert.equal(fs.existsSync(state),false);
      // Lose the launcher without running any Electron quit handlers.
      const config=join(runnerProfile(data,server,"b".repeat(32)).root,"runner-config.json");
      const orphan=Number(execFileSync(process.execPath,["-e",`
        const [modulePath,root,binary,config]=process.argv.slice(1);
        require(modulePath).openRunner(root,binary,config,{SKIFF_TOKEN:"fixture",HOME:root,PATH:""}).then(r=>{
          require("node:fs").writeSync(1,String(r.instance.pid));
          process.exit(0);
        });
      `,require.resolve("../dist/runner-lifecycle"),data,second,config],{timeout:10000}));
      assert.ok(orphan>1);
      const deadline=Date.now()+6000;
      for(;;){
        try { process.kill(orphan,0); }
        catch(error){ assert.equal(error.code,"ESRCH"); break; }
        assert.ok(Date.now()<deadline,"runner survived launcher exit");
        await new Promise(resolve=>setTimeout(resolve,30));
      }
      assert.equal(fs.existsSync(state),false);
    }
    assert.equal(s.socket.writable,true);
  } finally {
    await Promise.all([stopInstance(data,r),stopInstance(b.userData,s)]);
  }
  assert.equal(fs.existsSync(state),false);
});
