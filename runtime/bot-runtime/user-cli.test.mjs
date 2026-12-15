import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm, mkdir, writeFile, symlink, lstat, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { currentAgyAccount, LoginManager, recommend, probeUser, userLocation, personalAgent, personalEnv } from "./user-cli.mjs";
import { argumentsFor } from "./external-cli.mjs";

const alice="a".repeat(32),bob="b".repeat(32);
const fixture=`#!${process.execPath}
const fs=require('fs'),http=require('http'),path=require('path');
if(process.env.OPENAI_API_KEY||process.env.BOT_RUNTIME_SECRET||process.env.CODEX_HOME)process.exit(1);
if(process.argv[2]==='--version'){console.log('fixture 1.2.3');process.exit(0)}
const engine=path.basename(process.argv[1]);
function save(name,obj){fs.mkdirSync(path.dirname(name),{recursive:true});fs.writeFileSync(name,JSON.stringify(obj))}
console.error('private fixture diagnostic');
if(engine==='codex'){
 if(process.argv.slice(2).join(' ')!=='login --device-auth')process.exit(1);
 if('HTTP_PROXY' in process.env||'https_proxy' in process.env||process.env.HTTPS_PROXY!=='http://proxy.invalid')process.exit(1);
 console.log('https://auth.openai.com/codex/device');
 console.error('ABCD-1234');
 setTimeout(()=>{
  save('.codex/auth.json',{tokens:{access_token:'synthetic-session'}});
  save('.codex/models_cache.json',{models:[{slug:'gpt-6.2-sol',supported_reasoning_levels:[{effort:'low'}]}, {slug:'gpt-6.3-astra'}, {slug:'other',visibility:'hide'}]});
 },350);
}else if(engine==='claude'){
 if(process.argv[2]==='--print'){
   process.stdin.once('data',b=>{
     if(JSON.parse(b).request.subtype!=='initialize')process.exit(1);
     console.log(JSON.stringify({type:'control_response',response:{request_id:'catalog',response:{models:[{value:'default'},{value:'opus',supportedEffortLevels:['high']},{value:'sonnet',supportedEffortLevels:['medium']}]}}}));
   });
   return;
 }
 if(process.argv.slice(2).join(' ')!=='auth login')process.exit(1);
 const server=http.createServer((req,res)=>{
   if(req.url!=='/oauth/callback?code=fixture123&state=expected'){res.writeHead(400);res.end();return}
   save('.claude/.credentials.json',{accessToken:'synthetic-session'});
   res.writeHead(302,{Location:'http://example.invalid/never-follow'});res.end();server.close();
 });
 server.listen(0,'127.0.0.1',()=>console.log('https://claude.ai/oauth/authorize?state=expected&redirect_uri='+encodeURIComponent('http://localhost:'+server.address().port+'/oauth/callback')));
}else if(engine==='gemini'){
 if(process.argv.slice(2).join(' ')!=='models list --output-format json')process.exit(1);
 if(fs.existsSync('.gemini/oauth_creds.json')){console.log(JSON.stringify([{modelId:'gemini-3-flash'},{modelId:'gemini-3-pro'}]));process.exit(0)}
 console.log('https://accounts.google.com/o/oauth2/auth?state=abc');
 process.stdin.once('data',b=>{if(b.toString().trim()!=='4/test-once')process.exit(1);save('.gemini/oauth_creds.json',{refresh_token:'synthetic-session'});process.exit(0)});
}else if(engine==='agy'){
 if(process.argv[3]==='--status')process.exit(1);
 console.log('https://accounts.google.com/o/oauth2/auth?redirect_uri=http%3A%2F%2Flocalhost%3A5432%2F');
 setTimeout(()=>process.exit(1),5000);
}else{console.log('https://evil.example.test/?access_token=synthetic-session');process.exit(1)}
`;
async function setup(t,ttl){
 const root=await realpath(await mkdtemp(join(tmpdir(),"paico-fixture-")));
 const env={SKIFF_USER_CLI_HOMES_DIR:join(root,"profiles"),CLOUD_AGENTS_DIR:root,PATH:"/bin",OPENAI_API_KEY:"synthetic-operator",BOT_RUNTIME_SECRET:"synthetic-runtime"};
 const manager=new LoginManager(env,ttl);
 t.after(async()=>{for(const s of manager.sessions.values())await manager.stop(s.key);await rm(root,{recursive:true,force:true})});
 await mkdir(join(root,"bin"));
 for(const name of ["codex","claude","gemini","agy","zcode"])await writeFile(join(root,"bin",name),fixture,{mode:0o700});
 const call=(method,path,extra={},user_id=alice)=>manager.handle(method,path,{user_id,...extra});
 const start=engine=>call("POST","/login/start",{engine});
 const status=id=>call("GET","/login/"+id);
 async function completed(id){for(let i=0;i<320;i++){const s=await status(id);if(s.status!=="pending"){assert.equal(s.status,"completed");return s}await delay(40)}assert.fail("login timed out")}
 return {env,call,start,status,completed,manager};
}

test("ordinary personal catalog uses files only; one refresh never starts siblings",async t=>{
 const {env,call}=await setup(t);
 const marker=join(env.CLOUD_AGENTS_DIR,"calls");
 for(const engine of ["codex","agy","claude","zcode","kimi","cursor-agent","copilot","gemini"]){
   await writeFile(join(env.CLOUD_AGENTS_DIR,"bin",engine),`#!${process.execPath}
   require("fs").appendFileSync(${JSON.stringify(marker)},${JSON.stringify(engine)}+"\\n");
   console.log("fixture 1.0.0");`,{mode:0o700});
 }
 const codex=(await userLocation(alice,"codex",env)).home;
 await mkdir(join(codex,".codex"));
 await writeFile(join(codex,".codex/auth.json"),JSON.stringify({tokens:{access_token:"fixture"}}));
 await writeFile(join(codex,".codex/models_cache.json"),JSON.stringify({models:["mini"]}));
 const agy=(await userLocation(alice,"agy",env)).home;
 await mkdir(join(agy,".gemini/antigravity-cli"),{recursive:true});
 const main=join(agy,".gemini/antigravity-cli/antigravity-oauth-token-unified");
 await writeFile(main,"fixture");
 const status=()=>call("POST","/probe");
 assert.equal((await status()).logged_in_count,1);
 await writeFile(main+"-session","");
 const start=performance.now(),view=await status();
 assert.equal(view.logged_in_count,2);
 assert.ok(performance.now()-start<200);
 assert.equal(view.available_engines.length,8);
 await writeFile(main+"-session","invalid");
 assert.equal((await status()).logged_in_count,1);
 await assert.rejects(readFile(marker),{code:"ENOENT"});
 await assert.rejects(call("POST","/probe",{engine:"bad"}),{status:400});
 await call("POST","/probe",{engine:"codex"});
 assert.equal(await readFile(marker,"utf8"),"codex\n");
 await rm(join(codex,".codex/auth.json"));
 assert.equal((await status()).logged_in_count,0);
 assert.equal(await readFile(marker,"utf8"),"codex\n");
});
test("isolated device login, exact capabilities, no diagnostic disclosure, delete scope",async t=>{
 const {env,start,call,completed}=await setup(t);
 Object.assign(env,{HTTP_PROXY:"",https_proxy:" \t",HTTPS_PROXY:"http://proxy.invalid",all_proxy:"bad\nproxy",NO_PROXY:"skiff-server"});
 assert.deepEqual(personalEnv(env),{HTTPS_PROXY:"http://proxy.invalid",NO_PROXY:"skiff-server"});
 const writes=[];
 for(const stream of [process.stdout,process.stderr]){
  const original=stream.write;stream.write=function(chunk,...args){writes.push(String(chunk));return original.call(this,chunk,...args)};
  t.after(()=>{stream.write=original});
 }
 assert.equal((await probeUser(alice,env)).logged_in_count,0);
 const s=await start("codex");assert.equal(s.flow,"device_code");assert.equal(s.user_code,"ABCD-1234");
 const result=await completed(s.session_id);
 assert.equal(result.recommended_chat.model,"gpt-6.2-sol");assert.equal(result.recommended_chat.thinking,"low");
 assert.equal(result.recommended_exec.model,"gpt-6.3-astra");assert.equal(result.logged_in_count,1);
 assert.equal(result.available_engines[0].models.length,2);
 assert.equal((await probeUser(bob,env)).logged_in_count,0);
 const a=await userLocation(alice,"codex",env),b=await userLocation(bob,"codex",env);
 assert.equal((await lstat(a.home)).mode&0o777,0o700);
 await mkdir(join(b.home,".codex"));await writeFile(join(b.home,".codex/auth.json"),'{}');
 await call("DELETE","/accounts/"+alice+"/codex");
 assert.equal(await readFile(join(b.home,".codex/auth.json"),"utf8"),"{}");
 assert.equal((await probeUser(alice,env)).logged_in_count,0);
 assert.equal((await start("zcode")).status,"failed");
 assert.ok(!/synthetic|private fixture|ABCD|auth\.openai/.test(writes.join("")+JSON.stringify(result)));
});
test("callback is owner-, process-, state-, port- and path-bound and one shot",async t=>{
 const {call,start,completed}=await setup(t);
 const s=await start("claude"),path="/login/"+s.session_id;
 await assert.rejects(call("GET",path,{},bob),{status:404});
 assert.equal(s.flow,"callback_url");
 const url=new URL(s.auth_url).searchParams.get("redirect_uri")+"?code=fixture123&state=expected";
 const submit=callback=>call("POST",path+"/callback",{callback});
 for(const bad of [url.replace("localhost","127.1"),url.replace("localhost","localhost.evil"),url.replace("://","://evil@"),url.replace(/:\d+\//,":999/"),url.replace("expected","bad"),url.replace("callback","admin"),url+"&code=duplicate",url+"#fragment",url+"&redirect=http://other",url.replace("http:","https:"),"cmd\nexit"]){await assert.rejects(submit(bad))}
 await submit(url.replace("localhost","127.0.0.1"));
 await assert.rejects(submit(url));
 const done=await completed(s.session_id);assert.equal(done.recommended_exec.model,"opus");
 assert.equal(done.available_engines.find(e=>e.engine==="claude").models.length,2);
 assert.ok(!/expected|fixture123|synthetic|auth_url/.test(JSON.stringify(done)));
});
test("ZCode device polling uses the selected v2 model, no invented flags",async t=>{
 const {env,start,completed}=await setup(t);
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/zcode"),`#!${process.execPath}
 const fs=require('fs');
 if(process.argv[2]==='--version'){console.log('fixture 2.0.0');process.exit(0)}
 if(process.argv.slice(2).join(' ')!=='login --no-browser')process.exit(1);
 console.log('https://zcode.z.ai/authorize');
 setTimeout(()=>{
   fs.writeFileSync('.zcode/v2/credentials.json',JSON.stringify({token:'fixture-login'}));
   fs.writeFileSync(process.env.ZCODE_PERSONAL_PROVIDER_CONFIG_FILE,'{}');
   console.log('Model: zai/glm-example');
 },400);
 `);
 const s=await start("zcode");
 assert.equal(s.flow,"device_code");assert.equal(s.user_code,undefined);
 const done=await completed(s.session_id);
 assert.deepEqual(done.recommended_exec,{engine:"zcode",model:"zai/glm-example",thinking:""});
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
 assert.equal(done.logged_in_count,1);assert.equal(done.recommended_exec.model,"gemini-4-neon");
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
 assert.deepEqual(done.recommended_chat,{engine:"agy",model:"gemini-3-flash",thinking:"low"});
 assert.deepEqual(done.recommended_exec,{engine:"agy",model:"gemini-4-neon",thinking:"high"});
 const fresh=await start("agy");
 await call("POST","/login/"+fresh.session_id+"/cancel");
 const account=await personalAgent(alice,"agy",env);
 assert.equal(account.agent.logged_in,true);
 assert.ok(argumentsFor(done.recommended_exec,"","fixture","",account.rawAgyFamilies).includes("gemini-4-neon-high"));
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
 assert.equal((await scan()).agent.recommended_chat.model,"gemini-5-flash");
 assert.equal(await scans(),"mm");
 await call("POST","/probe",{engine:"agy"});
 assert.equal(await scans(),"mmm");
 await rm(join(home,"alternate-store"));
 assert.equal((await scan()).agent.logged_in,false);
 await writeFile(join(home,"alternate-store"),"fixture");
 assert.equal((await scan()).agent.logged_in,true);
 assert.equal(await scans(),"mmmm");
 const login=await start("agy");
 await call("POST","/login/"+login.session_id+"/callback",{callback:"4/fixture-code"});
 assert.equal((await completed(login.session_id)).recommended_chat.model,"gemini-3-flash");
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
 assert.equal(done.logged_in_count,1);assert.equal(done.recommended_exec,null);
 assert.deepEqual(done.incomplete_engines,["agy"]);
 assert.deepEqual(logs,[["cli_login",{engine:"agy",stage:"probe",exit_code:0,reason:"probe_timeout"}]]);
 assert.equal((await personalAgent(alice,"agy",env)).agent.logged_in,true);
});

test("Gemini 0.73 uses manual OAuth via --acp models list, not the anonymous static catalog or a prompt",async t=>{
 const {env,start,call,completed}=await setup(t);
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/gemini"),`#!${process.execPath}
 const fs=require('fs'),args=process.argv.slice(2).join(' ');
 if(args==='--version'){console.log('0.73.0');process.exit(0)}
 if(args==='models list --output-format json'){
   console.log(JSON.stringify(['gemini-3-flash','gemini-3-pro','gemini-3-flash-lite','gemini-3-preview'].map(modelId=>({modelId}))));process.exit(0);
 }
 if(args!=='--acp models list --output-format json'||process.env.NO_BROWSER!=='true'||process.env.GEMINI_FORCE_FILE_STORAGE!=='true')process.exit(2);
 if(JSON.parse(fs.readFileSync('.gemini/settings.json')).security.auth.selectedType!=='oauth-personal')process.exit(3);
 console.log('https://accounts.google.com/o/oauth2/auth?state=fixture&code_challenge=fixture');
 process.stdin.once('data',b=>{
   if(b.toString()!=='4/test-once\\n')process.exit(4);
   fs.writeFileSync('.gemini/oauth_creds.json',JSON.stringify({refresh_token:'synthetic-session'}));
 });`);
 const s=await start("gemini");assert.equal(s.flow,"callback_url");
 await call("POST","/login/"+s.session_id+"/callback",{callback:"4/test-once"});
 const done=await completed(s.session_id),agent=done.available_engines.find(e=>e.engine==="gemini");
 assert.equal(agent.version,"0.73.0");assert.equal(agent.models.length,4);
 assert.equal(done.recommended_chat.model,"gemini-3-flash");assert.equal(done.recommended_exec.model,"gemini-3-pro");
});

test("legacy Google one-time code uses stdin, no CLI input or arbitrary command",async t=>{
 const {call,start,completed}=await setup(t);
 const s=await start("gemini");const path="/login/"+s.session_id+"/callback";
 await assert.rejects(call("POST",path,{callback:"--help; sh"}));
 await call("POST",path,{callback:"4/test-once"});
 const done=await completed(s.session_id);
 assert.equal(done.recommended_chat.model,"gemini-3-flash");assert.equal(done.recommended_exec.model,"gemini-3-pro");
 assert.deepEqual(argumentsFor({engine:"gemini",model:"gemini-3-pro"},"","--test"),["--output-format","stream-json","--model","gemini-3-pro","--prompt=--test"]);
});
test("cancel, supersede and expiry kill login groups; no traversal or symlink",async t=>{
 const logs=[];t.mock.method(console,"warn",(...args)=>logs.push(args));
 const {env,start,call,status,manager}=await setup(t,900);
 for(const bad of ["../../escape",alice+"/../",alice.toUpperCase(),"a",[alice]])await assert.rejects(userLocation(bad,"agy",env));
 for(const bad of ["../codex","pi","__proto__","bash"])await assert.rejects(start(bad));
 const first=await start("agy");const next=await start("agy");
 assert.equal((await status(first.session_id)).status,"canceled");
 const path="/login/"+next.session_id;
 await assert.rejects(call("POST",path+"/callback",{callback:"http://localhost:5432/?code=fixture123"}));
 assert.equal((await call("POST",path+"/cancel")).status,"canceled");
 const third=await start("agy"),child=manager.sessions.get(third.session_id).child;await delay(950);
 assert.equal((await status(third.session_id)).status,"expired");
 assert.ok(child.signalCode);
 assert.deepEqual(logs,[["cli_login",{engine:"agy",stage:"timeout",exit_code:null,reason:"login_timeout"}]]);
 await symlink(join(env.SKIFF_USER_CLI_HOMES_DIR,alice),join(env.SKIFF_USER_CLI_HOMES_DIR,bob));
 await assert.rejects(userLocation(bob,"agy",env));
});
test("Codex 0.177.4 selects the newest observed Astra/Sol and invalidates changed model caches",async t=>{
 const {env}=await setup(t);
 const {home}=await userLocation(alice,"codex",env);
 await mkdir(join(home,".codex"));
 await writeFile(join(home,".codex/auth.json"),JSON.stringify({tokens:{access_token:"synthetic-session"}}));
 const cache=join(home,".codex/models_cache.json");
 const models=["gpt-6.1-astra","gpt-5.10-sol","gpt-6.2-sol","gpt-6.3-astra","gpt-6.4-mini","zz-astral","zz-solar"].map(slug=>({slug}));
 await writeFile(cache,JSON.stringify({models}));
 const scan=async()=> (await personalAgent(alice,"codex",env)).agent;
 const first=await scan();
 assert.equal(first.recommended_exec.model,"gpt-6.3-astra");assert.equal(first.recommended_chat.model,"gpt-6.2-sol");
 await writeFile(cache,JSON.stringify({models:[...models,{slug:"gpt-6.10-astra"},{slug:"gpt-6.11-sol"}]}));
 const next=await scan();
 assert.equal(next.recommended_exec.model,"gpt-6.10-astra");assert.equal(next.recommended_chat.model,"gpt-6.11-sol");
});

test("rank only observed models and efforts, including sparse and empty families",()=>{
 for(const [engine,chat,strong] of [["codex","gpt-6.2-sol","gpt-6.3-astra"],["claude","sonnet","opus"],["agy","gemini-flash","gemini-4-neon"],["gemini","gemini-3-flash","gemini-3-pro"],["zcode","balanced","flagship"]]){
  const models=[{id:strong,supported_thinking_levels:["low","xhigh"]},{id:chat,is_default:true,supported_thinking_levels:["medium","high"]}];
  assert.deepEqual(recommend(engine,models),{engine,model:chat,thinking:"medium"});
  assert.deepEqual(recommend(engine,models,true),{engine,model:strong,thinking:"xhigh"});
  assert.equal(recommend(engine,[]),null);
  for(const exec of [true,false])assert.deepEqual(recommend(engine,[{id:"future"}],exec),{engine,model:"future",thinking:""});
 }
});
