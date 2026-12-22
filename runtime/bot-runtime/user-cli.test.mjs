import test from "node:test";
import {spawnSync} from "node:child_process";
import {fileURLToPath} from "node:url";
import {providerPool} from "./pi-models.mjs";
import assert from "node:assert/strict";
import { chmod, mkdtemp, realpath, readdir, rm, mkdir, writeFile, symlink, lstat, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { currentAgyAccount, LoginManager, userLocation, personalAgent, personalEnv } from "./user-cli.mjs";
import { argumentsFor } from "./external-cli.mjs";

const alice="a".repeat(32),bob="b".repeat(32);
async function setup(t,ttl){
 const root=await realpath(await mkdtemp(join(tmpdir(),"paico-fixture-")));
 const env={SKIFF_USER_CLI_HOMES_DIR:join(root,"profiles"),CLOUD_AGENTS_DIR:root,PATH:"/bin",OPENAI_API_KEY:"synthetic-operator",BOT_RUNTIME_SECRET:"synthetic-runtime"};
 const manager=new LoginManager(env,ttl);
 t.after(async()=>{for(const s of manager.sessions.values())await manager.stop(s.key);await rm(root,{recursive:true,force:true})});
 await mkdir(join(root,"bin"));
 await writeFile(join(root,"bin/agy"),"",{mode:0o700});
 const call=(method,path,extra={},user_id=alice)=>manager.handle(method,path,{user_id,...extra});
 const start=()=>call("POST","/login/start",{provider:"google",method:"browser"});
 const status=id=>call("GET","/login/"+id);
 async function completed(id){for(let i=0;i<320;i++){const s=await status(id);if(s.status!=="pending"){assert.equal(s.status,"completed");return s}await delay(40)}assert.fail("login timed out")}
 return {env,call,start,status,completed,manager};
}

function stageGoogle(env,mode,status,...options){
 const r=spawnSync(process.execPath,[fileURLToPath(new URL("./stage-google.mjs",import.meta.url)),mode,alice,...options],{env,encoding:"utf8"});
 assert.equal(r.status,status);
 assert.doesNotMatch(r.stdout+r.stderr,/synthetic-only|private settings|private chat|[0-9a-f]{32}/);
 return r.stdout;
}

test("677 offline Google staging only binds an explicitly approved, intact legacy profile",async t=>{
 const {env}=await setup(t);
 const {home}=await userLocation(alice,"agy",env);
 const target=join(env.SKIFF_USER_CLI_HOMES_DIR,providerPool,"agy");
 const flag="--allow-legacy-unbound-google";
 const dir=".gemini/antigravity-cli",main=dir+"/antigravity-oauth-token";
 const token=join(home,main),marker=join(home,".paico-binding");
 stageGoogle(env,"--check",1,flag);
 await mkdir(join(home,dir),{recursive:true,mode:0o700});
 await writeFile(join(home,"history"),"private chat");
 await writeFile(join(home,".gemini/settings.json"),"private settings");
 await writeFile(token,'{"token":',{mode:0o600});
 stageGoogle(env,"--stage",1,flag);
 await rm(token);
 await symlink(join(home,"history"),token);
 stageGoogle(env,"--check",1,flag);
 await rm(token);
 await writeFile(token,"synthetic-only",{mode:0o600});
 await writeFile(marker,"corrupt");
 stageGoogle(env,"--stage",1,flag);
 await rm(marker);
 await chmod(home,0o755);
 stageGoogle(env,"--check",1,flag);
 await chmod(home,0o700);
 const before=await lstat(home),original=await lstat(token);
 stageGoogle(env,"--check",1);
 stageGoogle(env,"--stage",1);
 stageGoogle(env,"--check",1,flag,flag);
 assert.match(stageGoogle(env,"--check",0,flag),/--stage.*32-hex .paico-binding.*staged copy only/);
 await assert.rejects(lstat(target),{code:"ENOENT"});
 stageGoogle(env,"--stage",0,flag);
 const binding=join(target,".paico-binding");
 assert.match(await readFile(binding,"utf8"),/^[0-9a-f]{32}$/);
 for(const path of [target,join(target,".gemini"),join(target,dir)])assert.equal((await lstat(path)).mode&0o777,0o700);
 for(const path of [binding,join(target,main)])assert.equal((await lstat(path)).mode&0o777,0o600);
 assert.deepEqual((await readdir(target,{recursive:true})).sort(),[".gemini",dir,main,".paico-binding"]);
 stageGoogle(env,"--check",1,flag);
 stageGoogle(env,"--stage",1,flag);
 await assert.rejects(lstat(marker),{code:"ENOENT"});
 assert.equal((await lstat(home)).ctimeMs,before.ctimeMs);
 assert.equal((await lstat(token)).ctimeMs,original.ctimeMs);
 for(const base of [home,target])assert.equal(await readFile(join(base,main),"utf8"),"synthetic-only");
});

test("665 offline Google staging verifies the pair, excludes private data and never overwrites",async t=>{
 const {env}=await setup(t);
 const {home}=await userLocation(alice,"agy",env);
 const target=join(env.SKIFF_USER_CLI_HOMES_DIR,providerPool,"agy");
 const main=".gemini/antigravity-cli/antigravity-oauth-token-unified";
 const body=JSON.stringify({token:{access_token:"synthetic-only"}});
 await mkdir(join(home,".gemini/antigravity-cli"),{recursive:true});
 await writeFile(join(home,".paico-binding"),bob);
 await writeFile(join(home,".gemini/settings.json"),"private settings");
 await writeFile(join(home,"history"),"private chat");
 await writeFile(join(home,main),body);
 stageGoogle(env,"--stage",1,"--allow-legacy-unbound-google");
 stageGoogle(env,"--stage",1);
 await writeFile(join(home,main+"-session"),"");
 stageGoogle(env,"--check",0);
 await assert.rejects(lstat(target),{code:"ENOENT"});
 stageGoogle(env,"--stage",0);
 stageGoogle(env,"--stage",1);
 for(const dir of [home,target]){
   assert.equal(await readFile(join(dir,main),"utf8"),body);
   assert.equal((await lstat(join(dir,main+"-session"))).size,0);
   assert.equal(await readFile(join(dir,".paico-binding"),"utf8"),bob);
 }
 for(const name of ["history",".gemini/settings.json"])await assert.rejects(lstat(join(target,name)),{code:"ENOENT"});
});

const agyCallback="https://antigravity.google/oauth-callback?state=fixture&code=4%2Ffixture-code&scope=openid";
async function setupAgy(t,{redirect="https://antigravity.google/oauth-callback",input="4/fixture-code",slow=false}={}){
 const ctx=await setup(t);
 const {env}=ctx;
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/agy"),`#!${process.execPath}
 const fs=require('fs');
 if(process.argv[2]==='--version'){console.log('agy '+(fs.existsSync('version')?fs.readFileSync('version','utf8'):'1.5.30'));process.exit(0)}
 if(process.argv.slice(2).join(' ')==='login --status'){
   fs.appendFileSync('status-scans','s');
   console.error('private-account@example.invalid');
   process.exit(fs.existsSync('alternate-store')?0:1);
 }
 if(process.argv[2]==='usage'){
   if(process.env.OPENAI_API_KEY||process.env.BOT_RUNTIME_SECRET)process.exit(1);
   console.log("Gemini Models\\tFive Hour Limit Remaining\\t78%\\t2099-01-01T00:00:00Z");
   process.exit(0);
 }
 if(process.argv[2]==='models'){
   fs.appendFileSync('model-scans','m');
   const models=fs.existsSync('version')?['gemini-5-flash-low']:['gemini-4-neon-high','gemini-3-flash-low'];
   setTimeout(()=>console.log(JSON.stringify({models})),${slow?8250:0});
   return;
 }
 if(process.argv.slice(2).join(' ')!=='login --no-browser')process.exit(1);
 console.log('https://accounts.google.com/o/oauth2/auth?state=fixture&redirect_uri=${encodeURIComponent(redirect)}');
 process.stdin.once('data',b=>{
   if(b.toString()!==${JSON.stringify(input+"\n")})process.exit(1);
   fs.mkdirSync('.gemini/antigravity-cli',{recursive:true});
   fs.writeFileSync('.gemini/antigravity-cli/antigravity-oauth-token','fixture-login');
   process.exit(0);
 });
 `);
 return ctx;
}
test("660 personal Google usage must match owner and live binding",async t=>{
 const {env,call}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 await mkdir(join(home,".gemini/antigravity-cli"),{recursive:true});
 await writeFile(join(home,".gemini/antigravity-cli/antigravity-oauth-token"),"fixture-login");
 await writeFile(join(home,".paico-binding"),alice,{mode:0o600});
 assert.ok((await personalAgent(alice,"agy",env)).agent.logged_in);
 const quota=await call("POST","/usage",{binding:alice});
 assert.equal(quota.scope,"user");
 assert.equal(quota.windows[0].used_percent,22);
 await assert.rejects(call("POST","/usage",{binding:bob}));
 await assert.rejects(call("POST","/usage",{binding:alice},bob));
});
test("Google reserves before rename, failed reservation keeps A, stale logout cannot delete B",async t=>{
 const {call,env,status,completed}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 const marker=()=>readFile(join(home,".paico-binding"),"utf8").catch(()=>"");
 const ops=[];
 let failure="";
 t.mock.method(globalThis,"fetch",async(url,options)=>{
   const op=url.split("/").pop();
   ops.push([op,await marker()]);
   if(op==="status"){
     if(failure==="stage"||failure==="unknown")return new Response(null,{status:409});
     return Response.json({committed:failure==="lostAck"});
   }
   if(["lostAck","unknown"].includes(failure)&&op==="login")throw Error("commit acknowledgement lost");
   return Response.json({},{status:failure===op?409:200});
 });
 const login=async()=>{
   const s=await call("POST","/login/start",{provider:"google",method:"browser",lease:"b".repeat(64)});
   await call("POST","/login/"+s.session_id+"/callback",{callback:"4/fixture-code"});
   if(!failure||failure==="lostAck")await completed(s.session_id);
   else{
     for(let n=0;n<120&&(await status(s.session_id)).status==="pending";n++)await delay(30);
     assert.equal((await status(s.session_id)).status,"failed");
   }
   return s.session_id;
 };
 const a=await login();
 assert.deepEqual(ops.splice(0),[["stage",""],["login",a]]);
 const first=await call("POST","/probe",{engine:"agy",binding:a});
 assert.equal(first.google.logged_in,true);
 assert.equal(first.google.models.length,2);
 assert.deepEqual(first.omitted_thinking,{"gemini-4-neon":{chat:"high",exec:"high"},"gemini-3-flash":{chat:"low",exec:"low"}});
 assert.equal(await readFile(join(home,"model-scans"),"utf8"),"m");
 failure="stage";await login();assert.equal(await marker(),a);
 assert.deepEqual(ops.splice(0),[["stage",a],["status",a]]);
 failure="login";const rejected=await login();
 assert.equal(await marker(),a);
 assert.deepEqual(ops.splice(0),[["stage",a],["login",rejected],["status",rejected],["rollback",a]]);
 failure="lostAck";const b=await login();
 assert.deepEqual(ops.splice(0),[["stage",a],["login",b],["status",b]]);
 assert.equal((await call("POST","/probe")).binding,b);
 failure="unknown";const c=await login();
 assert.deepEqual(ops,[["stage",b],["login",c],["status",c]]);
 const path="/accounts/"+alice+"/agy";
 await assert.rejects(call("DELETE",path,{binding:a}),{status:409});
 assert.equal(await marker(),c);
 assert.equal(await readFile(join(home+".previous",".paico-binding"),"utf8"),b);
 await call("DELETE",path,{binding:c});
 await assert.rejects(lstat(home+".previous"),{code:"ENOENT"});
 await call("DELETE",path,{binding:c}); // previous acknowledgement lost
 assert.equal(await marker(),"");
 await mkdir(home,{mode:0o700});
 await symlink(join(env.CLOUD_AGENTS_DIR,"bin/agy"),join(home,".paico-binding"));
 await assert.rejects(call("DELETE",path,{binding:""}));
});

test("Agy preserves the validated HTTPS callback and only scans a cold model catalog once",async t=>{
 const {start,call,completed,status,env}=await setupAgy(t,{input:agyCallback,slow:true});
 const s=await start("agy");
 assert.equal(s.flow,"callback_url");
 const submit=callback=>call("POST","/login/"+s.session_id+"/callback",{callback});
 const url=agyCallback;
 for(const bad of [
   url.replace("antigravity.google","antigravity.google.evil.test"),url.replace("antigravity.google","accounts.google.com"),
   url.replace("oauth-callback","other"),url.replace("oauth-callback","other/../oauth-callback"),
   url.replace("https:","http:"),url.replace("://","://evil@"),url+"#fragment",
   url.replace("state=fixture","state=other"),url.replace("state=fixture&",""),url+"&state=fixture",
   url.replace("code=","missing="),url+"&code=duplicate",url.replace("4%2F","--"),
   url.replace("4%2F","4%0A"),url.replace("4%2F","4\n"),url+"&extra=%00",url+"&redirect=other",url+"&scope=other"
 ])await assert.rejects(submit(bad),{status:400});
 await submit(url);
 await delay(400);
 assert.equal((await status(s.session_id)).status,"pending");
 const done=await completed(s.session_id);
 await assert.rejects(submit(url),{status:409});
 assert.equal(await readFile(join((await userLocation(alice,"agy",env)).home,"model-scans"),"utf8"),"m");
});
test("Agy ignores a redirect outside its provider allowlist",async t=>{
 const endpoint="https://other.invalid/oauth-callback";
 const {start,call}=await setupAgy(t,{redirect:endpoint});
 const s=await start("agy");
 await assert.rejects(call("POST","/login/"+s.session_id+"/callback",{callback:endpoint+"?state=fixture&code=4/fixture-code"}),{status:400});
});
test("Agy accepts a bare code and personal families survive canceled replacement without sibling variants",async t=>{
 const {env,start,call,completed}=await setupAgy(t);
 const s=await start("agy");
 await call("POST","/login/"+s.session_id+"/callback",{callback:"4/fixture-code"});
 const done=await completed(s.session_id);
 assert.equal(done.status,"completed");
 const fresh=await start("agy");
 await call("POST","/login/"+fresh.session_id+"/cancel");
 const account=await personalAgent(alice,"agy",env);
 assert.equal(account.agent.logged_in,true);
 assert.ok(argumentsFor({engine:"agy",model:"gemini-4-neon",thinking:"high"},"","fixture","",account.rawAgyFamilies).includes("gemini-4-neon-high"));
 assert.equal((await personalAgent(bob,"agy",env)).agent.models.length,0);
});
test("Agy rechecks status but reuses only the current owner's versioned models",async t=>{
 const {env,call,start,completed}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 const scan=()=>personalAgent(alice,"agy",env);
 const scans=()=>readFile(join(home,"model-scans"),"utf8");
 await writeFile(join(home,"alternate-store"),"fixture");
 const [first,second]=await Promise.all([scan(),scan()]);
 assert.deepEqual(first.agent,second.agent);
 assert.equal(second.rawAgyFamilies.get("gemini-4-neon").raw.get("high"),"gemini-4-neon-high");
 assert.equal(await scans(),"m");
 assert.equal(await readFile(join(home,"status-scans"),"utf8"),"ss");
 assert.equal((await personalAgent(bob,"agy",env)).agent.logged_in,false);
 await writeFile(join(home,"version"),"1.6.0");
 assert.equal((await scan()).agent.default_model,"gemini-5-flash");
 assert.equal(await scans(),"mm");
 await call("POST","/probe",{engine:"agy",validate:"true"});
 assert.equal(await scans(),"mmm");
 await rm(join(home,"alternate-store"));
 assert.equal((await scan()).agent.logged_in,false);
 await writeFile(join(home,"alternate-store"),"fixture");
 assert.equal((await scan()).agent.logged_in,true);
 assert.equal(await scans(),"mmmm");
 const login=await start("agy");
 await call("POST","/login/"+login.session_id+"/callback",{callback:"4/fixture-code"});
 assert.equal((await completed(login.session_id)).status,"completed");
 assert.equal(await scans(),"m");
 await call("DELETE","/accounts/"+alice+"/agy");
 assert.equal((await scan()).agent.logged_in,false);
 await writeFile(join(home,"alternate-store"),"fixture");
 await scan();
 assert.equal(await scans(),"m");
});
test("Agy unified revalidates login, account, pair and refreshed bytes before dispatch",async t=>{
 const {env,call}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 const main=".gemini/antigravity-cli/antigravity-oauth-token-unified";
 const marker=join(home,main+"-session");
 await mkdir(join(home,".gemini/antigravity-cli"),{recursive:true});
 const body=value=>JSON.stringify({token:{access_token:"private-"+value}});
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/agy"),`#!${process.execPath}
 const fs=require("fs"),file=${JSON.stringify(main)};
 const read=()=>JSON.parse(fs.readFileSync(file)).token.access_token;
 if(process.argv[2]==="--version"){console.log("agy 1.5.31");process.exit(0)}
 if(process.argv[3]==="--status"){
   if(fs.existsSync("expired"))process.exit(1);
   process.exit(0);
 }
 if(process.argv[2]!=="models")process.exit(1);
 fs.appendFileSync("scans","m");
 const old=read();
 if(old==="private-old")fs.writeFileSync(file,${JSON.stringify(body("new"))});
 console.log(JSON.stringify({models:[old==="private-new"?"gemini-new":"gemini-alt",old]}));
 `);
 const scan=()=>personalAgent(alice,"agy",env);
 await writeFile(join(home,main),body("old"));
 assert.equal((await scan()).agent.logged_in,false);
 await writeFile(marker,"");
 const fresh=await scan();
 assert.equal(fresh.config.files.get(main),body("new"));
 assert.equal(fresh.config.files.get(main+"-session"),"");
 assert.equal(fresh.agent.default_model,"gemini-new");
 assert.ok(!JSON.stringify(fresh.agent).includes("private"));
 assert.equal(await currentAgyAccount(alice,fresh,env),true);
 assert.equal((await scan()).agent.default_model,"gemini-new");
 assert.equal(await readFile(join(home,"scans"),"utf8"),"mm");
 await writeFile(join(home,main),body("alt"));
 assert.equal(await currentAgyAccount(alice,fresh,env),false);
 const switched=await scan();
 assert.equal(switched.agent.default_model,"gemini-alt");
 await writeFile(join(home,"expired"),"");
 assert.equal((await scan()).agent.logged_in,false);
 await rm(join(home,"expired"));await rm(marker);
 assert.equal((await scan()).agent.logged_in,false);
 assert.equal(await currentAgyAccount(alice,switched,env),false);
 await writeFile(marker,"");await rm(join(home,main));
 assert.equal((await scan()).agent.logged_in,false);
 await writeFile(join(home,main),body("alt"));
 const active=await scan();
 const [deleted,current]=await Promise.all([call("DELETE","/accounts/"+alice+"/agy"),currentAgyAccount(alice,active,env)]);
 assert.equal(deleted.deleted,true);assert.equal(current,false);
});

test("Agy model TTL is absolute and reinstalling the CLI invalidates identical version strings",async t=>{
 const {env}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 await writeFile(join(home,"alternate-store"),"fixture");
 const scan=()=>personalAgent(alice,"agy",env);
 let now=Date.now();
 t.mock.method(Date,"now",()=>now);
 await scan();
 now+=29*60_000;
 await scan();
 assert.equal(await readFile(join(home,"model-scans"),"utf8"),"m");
 now+=2*60_000;
 await scan();
 assert.equal(await readFile(join(home,"model-scans"),"utf8"),"mm");
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/agy"),"\n// updated installation\n",{flag:"a"});
 await scan();
 assert.equal(await readFile(join(home,"model-scans"),"utf8"),"mmm");
});
test("account discovery singleflights, revalidates disk, refreshes softly and fences stale logins",async t=>{
 const {env,call}=await setup(t);
 const {home}=await userLocation(alice,"agy",env);
 const file=name=>join(home,name);
 const put=(name,value="")=>writeFile(file(name),value);
 const token=".gemini/antigravity-cli/antigravity-oauth-token-unified";
 const binary=join(env.CLOUD_AGENTS_DIR,"bin/agy");
 await mkdir(file(".gemini/antigravity-cli"),{recursive:true});
 await put(token,"fixture-private");await put(token+"-session");
 await put(".paico-binding",alice);
 await writeFile(binary,`#!${process.execPath}
 const fs=require("fs");
 if(process.argv[2]==="--version"){console.log("agy 1.5.31");process.exit(0)}
 if(process.argv[2]==="login"){
   fs.appendFileSync("status-checks","s");
   if(fs.existsSync("expired")){console.error("not logged in");process.exit(1)}
   if(fs.existsSync("unreachable"))process.exit(2);
   process.exit(0);
 }
 if(process.argv[2]!=="models")process.exit(2);
 fs.appendFileSync("scans","m");
 if(fs.existsSync("failed"))process.exit(2);
 if(fs.existsSync("empty"))process.exit(0);
 const id=fs.existsSync("new")?"gemini-new":"gemini-old";
 console.log(JSON.stringify({models:[id,"gemini-plain","gemini-variant-low","fixture-private"]}));
 `);
 const query={engine:"agy",binding:alice};
 const read=(refresh=false)=>call("POST","/probe",refresh?{...query,validate:"true"}:query);
 const scans=()=>readFile(file("scans"),"utf8");
 const many=async refresh=>{
   const results=await Promise.all(Array.from({length:10},()=>read(refresh)));
   for(const item of results)assert.deepEqual(item,results[0]);
   return results[0];
 };
 let now=Date.now();t.mock.method(Date,"now",()=>now);
 const first=await many(false);
 assert.equal(first.google.default_model,"gemini-old");
 assert.deepEqual((await read()).google.models,first.google.models);
 assert.equal(await scans(),"m");
 const disk=await readFile(file(".paico-models.json"),"utf8");
 assert.ok(!disk.includes("fixture-private")&&!disk.includes(alice)&&!disk.includes("verifiedAt"));
 const cold=async tag=>{
   const {LoginManager}=await import("./user-cli.mjs?"+tag);
   return new LoginManager(env).handle("POST","/probe",{...query,user_id:alice});
 };
 assert.deepEqual((await cold("restart")).google.models,first.google.models);
 assert.equal(await scans(),"m");
 assert.equal(await readFile(file("status-checks"),"utf8"),"ss");
 await put("unreachable");
 assert.equal((await cold("status-failed")).incomplete,true);
 await rm(file("unreachable"));
 assert.equal((await many(true)).incomplete,false);
 assert.equal(await scans(),"mm");
 await put("new");now+=9*60_000;
 assert.equal((await many(false)).google.default_model,"gemini-old");
 // Join the in-flight background refresh rather than starting another.
 assert.equal((await read(true)).google.default_model,"gemini-new");
 assert.equal(await scans(),"mmm");
 await put("failed");now+=9*60_000;
 assert.equal((await read()).google.default_model,"gemini-new");
 assert.equal((await read(true)).incomplete,true);
 assert.equal(await scans(),"mmmm");
 assert.equal(JSON.parse(await readFile(file(".paico-models.json"),"utf8")).default_model,"gemini-new");
 await rm(file("failed"));await put("empty");
 assert.equal((await read(true)).incomplete,true);
 await rm(file("empty"));
 now+=31*60_000;await rm(file("new"));
 assert.equal((await read()).google.default_model,"gemini-old");
 await put(".paico-binding",bob);
 assert.equal((await read()).google.logged_in,false);
 await put(".paico-binding",alice);
 const latest=JSON.parse(await readFile(file(".paico-models.json"),"utf8"));
 await put("expired");
 assert.equal((await read(true)).google.logged_in,false);
 await assert.rejects(lstat(file(".paico-models.json")),{code:"ENOENT"});
 await put(".paico-models.json",JSON.stringify({...latest,verifiedAt:now}));
 assert.equal((await cold("expired")).google.logged_in,false);
 await put(".paico-models.json",JSON.stringify(latest));
 await rm(file(token+"-session"));
 assert.equal((await cold("no-marker")).google.logged_in,false);
 await rm(binary);assert.equal((await read()).incomplete,true);
});

test("Agy personal status is checked afresh without a file; compatible tokens are redacted and invalidate cache",async t=>{
 const {env}=await setupAgy(t);
 const {home}=await userLocation(alice,"agy",env);
 const scan=()=>personalAgent(alice,"agy",env);
 assert.equal((await scan()).agent.logged_in,false);
 const alternate=join(home,"alternate-store");
 await writeFile(alternate,"fixture");
 const account=await scan();
 assert.equal(account.agent.logged_in,true);assert.equal(account.agent.models.length,2);
 assert.ok(!JSON.stringify(account.agent).includes("private-account"));
 await rm(alternate);assert.equal((await scan()).agent.logged_in,false);
 for(const [dir,name] of [[".gemini/antigravity-cli","jetski-standalone-oauth-token"],[".config/antigravity","antigravity-oauth-token"]]){
   await mkdir(join(home,dir),{recursive:true});
   const file=join(home,dir,name);
   await writeFile(file,JSON.stringify({refresh_token:"fixture-private"}));
   const result=await scan();
   assert.ok(result.agent.logged_in&&result.config.secrets.has("fixture-private"));
   await rm(file);assert.equal((await scan()).agent.logged_in,false);
 }
});

test("login failures emit only safe enums, never child output, user, credential, callback or path",async t=>{
 const logs=[];
 t.mock.method(console,"warn",(...args)=>logs.push(args));
 const {env,start,call,status}=await setup(t);
 const file=join(env.CLOUD_AGENTS_DIR,"bin/agy");
 for(const [message,exit,stage,reason] of [
   ["OAuth token exchange failed",9,"exit","token_exchange_failed"],
   ["oauth callback state mismatch",1,"exit","state_mismatch"],
   ["onboarding incomplete",1,"exit","onboarding_incomplete"],
   ["unknown",0,"probe_unavailable","no_token_file"],
   ["publish",0,"publish","publish_failed"]
 ]){
   await writeFile(file,`#!${process.execPath}
   if(process.argv[2]==='--version'){console.log('agy 1.5.30');process.exit(0)}
   if(process.argv[3]==='--status')process.exit(1);
   if(process.argv[2]==='models'){console.log('gemini-4-neon');process.exit(0)}
   console.log('https://accounts.google.com/o/oauth2/auth?state=fixture&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback');
   process.stdin.once('data',b=>{
     console.error('${message}',b.toString(),process.cwd(),'access_token=private-fixture secret=private-value');
     if('${stage}'==='publish'){
       const fs=require('fs');fs.mkdirSync('.gemini');fs.writeFileSync('.gemini/oauth_creds.json',JSON.stringify({refresh_token:'fixture-private'}));
     }
     process.exit(${exit});
   });`);
   const s=await start("agy");
   if(stage==="publish"){
     const {home}=await userLocation(alice,"agy",env);
     await rm(home,{recursive:true});await symlink(env.CLOUD_AGENTS_DIR,home);
   }
   await call("POST","/login/"+s.session_id+"/callback",{callback:agyCallback});
   for(let i=0;i<60&&(await status(s.session_id)).status==="pending";i++)await delay(30);
   assert.equal((await status(s.session_id)).status,"failed");
   assert.ok(!/https?:|fixture|secret|private-value|accounts\.google|oauth-callback|[a-f0-9]{32}/i.test(JSON.stringify(logs)));
   assert.deepEqual(logs.splice(0),[["cli_login",{engine:"agy",stage,exit_code:exit,reason}]]);
 }
});

test("Agy reports a cold probe timeout without discarding valid credentials",async t=>{
 const {env,start,call,completed}=await setupAgy(t,{slow:true});
 const logs=[];t.mock.method(console,"warn",(...args)=>logs.push(args));
 const original=setTimeout;
 t.mock.method(globalThis,"setTimeout",(fn,ms,...args)=>original(fn,ms===20000?100:ms,...args));
 const s=await start("agy");
 await call("POST","/login/"+s.session_id+"/callback",{callback:"4/fixture-code"});
 const done=await completed(s.session_id);
 assert.equal(done.status,"completed");
 assert.deepEqual(logs,[["cli_login",{engine:"agy",stage:"probe",exit_code:0,reason:"probe_timeout"}]]);
 assert.equal((await personalAgent(alice,"agy",env)).agent.logged_in,true);
 assert.equal((await call("POST","/probe",{engine:"agy",binding:""})).incomplete,true);
});
