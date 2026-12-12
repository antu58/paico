import test from "node:test";
import assert from "node:assert/strict";
import {mkdtemp,writeFile,readFile,realpath,stat,rm,symlink,mkdir} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {setTimeout as delay} from "node:timers/promises";
import {DeviceToolManager} from "./device-tools.mjs";

const a="a".repeat(32),b="b".repeat(32);
async function fixture(t){
  const root=await realpath(await mkdtemp(join(tmpdir(),"device-tools-")));
  t.after(()=>rm(root,{recursive:true,force:true}));
  const base=join(root,"homes");
  const events=[];
  const manager=new DeviceToolManager({SKIFF_USER_TOOL_HOMES_DIR:base,PATH:root+":/usr/bin:/bin",GH_TOKEN:"private-fixture"},async user=>{events.push(user)});
  await writeFile(join(root,"gh"),`#!/bin/sh
set -eu
[ -z "\${GH_TOKEN:-}" ] && [ "$GH_CONFIG_DIR" = "$HOME/gh" ] && [ "$GIT_CONFIG_GLOBAL" = "$HOME/.gitconfig" ] || exit 9
case "$*" in
 --version) echo 'gh version 2.23.0';;
 'auth login --hostname github.com --git-protocol https --web')
   echo 'private-fixture' >&2
   printf 'First copy your one-time code: ABCD-' >&2
   sleep .01
   printf '1234\\nOpen this URL to continue in your web browser: https://github.com/login/device\\n' >&2
   while [ ! -f "$HOME/release" ]; do sleep .02; done
   touch "$GH_CONFIG_DIR/hosts.yml";;
 'auth status --hostname github.com')
   case "$HOME" in *${a}*) label=alpha;; *${b}*) label=bravo;; esac
   echo "Logged in to github.com as $label (fixture)" >&2;;
 'auth setup-git --hostname github.com') touch "$HOME/setup";;
 'auth logout --hostname github.com') exit 0;;
 *) exit 1;;
esac
`,{mode:0o700});
  async function call(action,user_id=a,session_id){
    const result=await manager.handle({action,user_id,session_id,tool:"github"});
    assert.doesNotMatch(JSON.stringify(result),/private-fixture/);
    return result;
  }
  async function wait(user,id,done=false){
    for(let n=0;n<100;n++){
      const view=await call("status",user,id);
      if(done?view.status!=="pending":view.user_code)return view;
      await delay(25);
    }
    assert.fail("tool login timeout");
  }
  return {call,wait,base,events,manager};
}

test("isolated device challenges, atomic publish, Git identity, logout and cancellation",async t=>{
  const {call,wait,base,events}=await fixture(t);
  const starts=await Promise.all([call("start",a),call("start",b)]);
  await assert.rejects(call("start",a),{status:409});
  await assert.rejects(call("status",b,starts[0].session_id),{status:404});
  for(const [i,user] of [a,b].entries()){
    const id=starts[i].session_id;
    const pending=await wait(user,id);
    assert.equal(pending.user_code,"ABCD-1234");
    assert.equal(pending.auth_url,"https://github.com/login/device");
    assert.equal((await call("list",user)).tools[0].status,"logged_out");
    await writeFile(join(base,".github-"+user,"release"),"");
    const final=await wait(user,id,true),label=i?"bravo":"alpha";
    assert.equal(final.status,"completed");
    assert.equal(final.tools[0].account_label,label);
    assert.ok(!final.user_code&&!final.auth_url);
    const dir=join(base,user,"github");
    assert.equal((await stat(dir)).mode&0o777,0o700);
    await stat(join(dir,"setup"));
    const config=await readFile(join(dir,".gitconfig"),"utf8");
    assert.ok(config.includes(label+"@users.noreply.github.com")&&config.includes("!gh auth git-credential"));
    assert.doesNotMatch(config,/private-fixture|ABCD-/);
  }
  assert.deepEqual(events,[a,b]);
  await call("logout",a);
  await assert.rejects(stat(join(base,a,"github")),{code:"ENOENT"});
  assert.equal((await call("list",b)).tools[0].account_label,"bravo");
  const next=await call("start",a);
  await wait(a,next.session_id);
  const canceled=await call("cancel",a,next.session_id);
  assert.equal(canceled.status,"canceled");
  assert.ok(!canceled.user_code&&!canceled.auth_url);
  await assert.rejects(stat(join(base,".github-"+a)),{code:"ENOENT"});
});

test("closed registry, owner and path validation, timeout erases the challenge",async t=>{
  const {call,manager,base,wait}=await fixture(t);
  await assert.rejects(call("start","../"),{status:400});
  await assert.rejects(manager.handle({user_id:a,action:"start",tool:"shell"}),{status:400});
  const start=await call("start",a);
  await wait(a,start.session_id);
  const session=manager.sessions.get(a);
  session.control.abort("expired");await session.done;
  assert.equal((await call("status",a,start.session_id)).status,"expired");
  assert.ok(!session.view.auth_url&&!session.view.user_code);
  await mkdir(join(base,b));
  await symlink(join(base,b),join(base,a,"github"));
  await assert.rejects(call("logout",a),{status:503});
  await stat(join(base,b));
});

test("missing CLI and non-official challenges never authorize",async t=>{
  const {call,manager,base,wait}=await fixture(t);
  const missing=new DeviceToolManager({...manager.env,PATH:base});
  assert.equal((await missing.handle({user_id:a,action:"list"})).tools[0].status,"not_installed");
  const gh=join(base,"..","gh");
  await writeFile(gh,`#!/bin/sh
case "$1" in
 --version) echo "gh version 2.82.0";;
 *) echo "First copy your one-time code: TEST-1234"
    echo "https://github.com/login/device?code=invalid"
    echo "private-fixture";;
esac
`);
  const session=await call("start",a);
  const result=await wait(a,session.session_id,true);
  assert.equal(result.status,"failed");
  assert.ok(!result.auth_url&&!result.user_code);
  await assert.rejects(stat(join(base,a,"github")),{code:"ENOENT"});
});
