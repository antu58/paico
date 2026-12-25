// Run in an isolated Linux container with the compiled sandbox and probe.
import test from "node:test";
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { existsSync } from "node:fs";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

const sandbox="/app/external-sandbox",probe="/tmp/probe";
const gone=pids=>{
  assert.equal(new Set(pids).size,4);
  for(const pid of pids)assert.ok(!existsSync(`/proc/${pid}`),`PID ${pid} still present (including zombies)`);
};

test("only setpgid(0,0) succeeds; process guards EPERM, Landlock EACCES, exact stdio and wait status",async t=>{
  const dir=await mkdtemp("/tmp/boundary-");
  t.after(()=>rm(dir,{recursive:true,force:true}));
  const outside=join(dir,"outside"),input='{"fixture":true}\n';
  await writeFile(outside,"private");
  const result=spawnSync(sandbox,["rx",probe,"--",probe,"boundary",outside],{input,encoding:"utf8",timeout:3000});
  assert.equal(result.stderr,"");assert.equal(result.stdout,input);assert.equal(result.status,37);
  const killed=spawnSync(sandbox,["--","/bin/sh","-c","kill -TERM $$"]);
  assert.equal(killed.status,null);assert.equal(killed.signal,"SIGTERM");
});

async function tree(mode){
  const child=spawn(sandbox,["rx",probe,"--",probe,mode],{detached:true,stdio:["ignore","pipe","inherit"]});
  const closed=once(child,"close");
  const [line]=await once(child.stdout,"data",{signal:AbortSignal.timeout(2000)});
  const pids=JSON.parse(line);
  assert.equal(child.pid,pids[0]);
  return {child,closed,pids};
}

test("subreaper drains nested groups on TERM, INT and leader exit without affecting a concurrent turn",{timeout:8000},async()=>{
  const a=await tree("wait"),b=await tree("wait");
  a.child.kill("SIGTERM");
  assert.deepEqual(await a.closed,[null,"SIGTERM"]);gone(a.pids);
  for(const pid of b.pids)assert.ok(existsSync(`/proc/${pid}`));
  b.child.kill("SIGINT");
  assert.deepEqual(await b.closed,[null,"SIGINT"]);gone(b.pids);
  for(let i=0;i<16;i++){
    const c=await tree("exit");
    assert.deepEqual(await c.closed,[43,null]);gone(c.pids);
  }
});

test("exited orphans are reaped while the CLI is still active",{timeout:4000},async()=>{
  const {child,closed,pids}=await tree("orphan");
  const orphan=pids.at(-1);
  for(let i=0;i<50&&existsSync(`/proc/${orphan}`);i++)await delay(10);
  assert.ok(!existsSync(`/proc/${orphan}`));
  assert.ok(existsSync(`/proc/${pids[1]}`));
  child.kill("SIGTERM");await closed;gone(pids);
});
