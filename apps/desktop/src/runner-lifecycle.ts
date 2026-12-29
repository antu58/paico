import { spawn, execFile, type ChildProcess } from "node:child_process";
import { createHash, createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import { once } from "node:events";
import { copyFileSync, constants, existsSync, lstatSync, readFileSync, realpathSync, unlinkSync } from "node:fs";
import { connect, type Socket } from "node:net";
import { join, sep } from "node:path";
import { createInterface, type Interface } from "node:readline";
import { setTimeout as delay } from "node:timers/promises";

import type { Build } from "./app-install";

export function sameBuild(instance:Build, target:Build) {
  return instance.version === target.version && instance.build_number === target.build_number;
}

type Instance = Build & { pid:number; hash:string; binding:string; profile:string; key:string; address:string };
type Health = { busy:boolean; draining:boolean; generation?:string };
export type Runner = { socket:Socket; lines:Interface; instance:Instance; health:Health; draining:boolean; revoked?:boolean };

const digest = (data:string|Buffer) => createHash("sha256").update(data).digest("hex");
const statePath = (data:string) => join(data,"runner-instance.json");
const invalid = () => Error("Invalid local runner identity");

// Never trust a PID or send a session credential merely because a port is open.
async function attach(data:string):Promise<Runner|undefined> {
  const path = statePath(data);
  if (!existsSync(path)) return;
  const stat = lstatSync(path);
  if (!stat.isFile() || stat.nlink !== 1 || stat.size > 4096 ||
      process.platform !== "win32" && ((stat.mode & 0o077) || stat.uid !== process.getuid?.())) throw invalid();
  const body = readFileSync(path);
  const instance:Instance = JSON.parse(body.toString());
  const port = /^127\.0\.0\.1:(\d{1,5})$/.exec(instance.address)?.[1];
  if (!port || !/^[a-f0-9]{64}$/.test(instance.key) ||
      instance.profile !== digest(realpathSync(data).split(sep).join("/"))) throw invalid();

  const socket = connect(Number(port),"127.0.0.1");
  const lines = createInterface({input:socket});
  const challenge = randomBytes(32).toString("hex");
  return new Promise((resolve,reject)=>{
    const timer = setTimeout(()=>fail(invalid()),4000);
    const done = () => {
      clearTimeout(timer);
      socket.off("close",closed);
      socket.off("error",fail);
      lines.off("line",receive);
    };
    const closed = () => fail(invalid());
    const fail = (error:NodeJS.ErrnoException) => {
      done();
      socket.destroy();
      if(error.code==="ECONNREFUSED") {
        try {
          if(existsSync(path) && readFileSync(path).equals(body)) unlinkSync(path);
          resolve(undefined);
        } catch (err) { reject(err); }
      } else reject(error);
    };
    let verified = false;
    const receive = (line:string) => {
      try {
        if (!verified) {
          const [nonce,proof] = line.split(" ");
          if (!/^[a-f0-9]{64}$/.test(nonce)) throw invalid();
          const mac = (role:string) => createHmac("sha256",instance.key).update(role+digest(body)+challenge+nonce).digest("hex");
          if (!timingSafeEqual(Buffer.from(mac("runner")),Buffer.from(proof))) throw invalid();
          verified = true;
          socket.write(mac("desktop")+"\n");
        } else if (line.startsWith("SKIFF_HEALTH ")) {
          const health:Health = JSON.parse(line.slice("SKIFF_HEALTH ".length));
          done();
          const runner:Runner={socket,lines,health,instance,draining:health.draining};
          lines.on("line",line=>{if(line==="SKIFF_REVOKED")runner.revoked=true;});
          resolve(runner);
        }
      } catch { fail(invalid()); }
    };
    socket.once("error",fail);
    socket.once("close",closed);
    socket.on("error",()=>socket.destroy());
    lines.on("error",()=>socket.destroy());
    lines.on("line",receive);
    socket.write(challenge+"\n");
  });
}

export async function stopInstance(data:string, runner?:Runner|null) {
  const current = runner?.socket.writable ? runner : await attach(data);
  if (!current) return;
  const closed = once(current.socket,"close",{signal:AbortSignal.timeout(6000)});
  current.socket.write('{"control":"stop"}\n');
  await closed;
  if (existsSync(statePath(data))) throw Error("Local runner did not stop");
}

// Ownership survives control socket reconnects. Never signal a PID from disk.
const owned = new Map<string,ChildProcess>();

export async function quitRunner(data:string, runner?:Runner|null) {
  const child = owned.get(data);
  if (!child) {
    // An authenticated legacy instance has no parent pipe. Never kill a PID from disk.
    if (runner) await stopInstance(data, runner);
    return;
  }
  const exited = once(child,"exit",{signal:AbortSignal.timeout(8000)});
  child.stdin!.end();
  const timeout = setTimeout(() => {
    if (child.exitCode!==null || child.signalCode!==null || !child.pid) return;
    try {
      if (process.platform==="win32") {
        execFile(join(process.env.SystemRoot!,"System32","taskkill.exe"),["/PID",String(child.pid),"/T","/F"],
          {windowsHide:true,timeout:3000});
      } else process.kill(-child.pid,"SIGKILL");
    } catch { /* Exit can race escalation. The wait below remains authoritative. */ }
  }, 3000);
  try { await exited; } finally { clearTimeout(timeout); }
}

export async function openRunner(data:string, binary:string, configPath:string, env:NodeJS.ProcessEnv):Promise<Runner> {
  const {server,user_id,node_id,client_version,build_number=0}=JSON.parse(readFileSync(configPath,"utf8"));
  const binding = digest([server,user_id,node_id].join("\0"));
  const hash = digest(readFileSync(binary));
  const prior = await attach(data);
  if (prior) {
    if (prior.instance.binding !== binding) await stopInstance(data,prior);
    else {
      prior.socket.write(JSON.stringify({token:env.SKIFF_TOKEN})+"\n");
      if (prior.draining || prior.instance.hash === hash && sameBuild(prior.instance,{version:client_version,build_number})) return prior;
      prior.draining=true;
      prior.socket.write('{"control":"drain"}\n');
      // A job may have arrived between the health snapshot and the fence.
      // Never hold the IPC lock through a long drain or lose its close event.
      if (prior.health.busy) return prior;
      await Promise.race([once(prior.socket,"close"),delay(500)]);
      if (!prior.socket.closed) return prior;
      if (prior.revoked || existsSync(statePath(data))) throw invalid();
    }
  }
  // Windows cannot move a mapped executable during the application swap.
  if (process.platform==="win32") {
    const copy=join(data,"node-runner-"+hash+".exe");
    if (!existsSync(copy)) copyFileSync(binary,copy,constants.COPYFILE_EXCL);
    if (!lstatSync(copy).isFile() || digest(readFileSync(copy))!==hash) throw invalid();
    binary=copy;
  }
  const args = ["-config",configPath,"-desktop-control","-desktop-parent"];
  const child = spawn(binary,args,{
    detached:process.platform!=="win32", stdio:["pipe","ignore","ignore"], windowsHide:true, cwd:data, env,
  });
  await once(child,"spawn");
  child.unref();
  owned.set(data,child);
  child.once("exit",()=>{ if (owned.get(data)===child) owned.delete(data); });
  try {
    const deadline=Date.now()+6000;
    while (child.exitCode===null && child.signalCode===null && Date.now()<deadline) {
      const runner=await attach(data);
      if (runner) {
        if (runner.instance.pid===child.pid && runner.instance.binding===binding && runner.instance.hash===hash) return runner;
        runner.socket.destroy();
        throw invalid();
      }
      await delay(30);
    }
    throw Error("Could not start local runner");
  } catch (error) {
    if (owned.get(data)===child) await quitRunner(data);
    throw error;
  }
}
