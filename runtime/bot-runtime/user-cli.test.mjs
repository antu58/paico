import test from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, realpath, rm, mkdir, writeFile, symlink, lstat, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { LoginManager, recommend, probeUser, userLocation, personalAgent, personalEnv } from "./user-cli.mjs";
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
 async function completed(id){for(let i=0;i<90;i++){const s=await status(id);if(s.status!=="pending"){assert.equal(s.status,"completed");return s}await delay(40)}assert.fail("login timed out")}
 return {env,call,start,status,completed,manager};
}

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
async function setupAgy(t,redirect="https://antigravity.google/oauth-callback"){
 const ctx=await setup(t);
 const {env}=ctx;
 await writeFile(join(env.CLOUD_AGENTS_DIR,"bin/agy"),`#!${process.execPath}
 const fs=require('fs');
 if(process.argv[2]==='--version'){console.log('fixture 2.0.0');process.exit(0)}
 if(process.argv[2]==='models'){
   console.log(JSON.stringify({models:['gemini-4-neon-high','gemini-3-flash-low']}));
   process.exit(0);
 }
 if(process.argv.slice(2).join(' ')!=='login --no-browser')process.exit(1);
 console.log('https://accounts.google.com/o/oauth2/auth?state=fixture&redirect_uri=${encodeURIComponent(redirect)}');
 process.stdin.once('data',b=>{
   if(b.toString()!=='4/fixture-code\\n')process.exit(1);
   fs.mkdirSync('.gemini/antigravity-cli',{recursive:true});
   fs.writeFileSync('.gemini/antigravity-cli/antigravity-oauth-token','fixture-login');
   process.exit(0);
 });
 `);
 return ctx;
}
test("Agy accepts only the advertised HTTPS callback and writes just its decoded code",async t=>{
 const {start,call,completed}=await setupAgy(t);
 const s=await start("agy");
 assert.equal(s.flow,"callback_url");
 const submit=callback=>call("POST","/login/"+s.session_id+"/callback",{callback});
 const url="https://antigravity.google/oauth-callback?state=fixture&code=4%2Ffixture-code&scope=openid";
 for(const bad of [
   url.replace("antigravity.google","antigravity.google.evil.test"),url.replace("antigravity.google","accounts.google.com"),
   url.replace("oauth-callback","other"),url.replace("oauth-callback","other/../oauth-callback"),
   url.replace("https:","http:"),url.replace("://","://evil@"),url+"#fragment",
   url.replace("state=fixture","state=other"),url.replace("state=fixture&",""),url+"&state=fixture",
   url.replace("code=","missing="),url+"&code=duplicate",url.replace("4%2F","--"),
   url.replace("4%2F","4%0A"),url.replace("4%2F","4\n"),url+"&extra=%00"
 ])await assert.rejects(submit(bad),{status:400});
 await submit(url);
 await assert.rejects(submit(url),{status:409});
 assert.equal((await completed(s.session_id)).logged_in_count,1);
});
test("Agy ignores a redirect outside its provider allowlist",async t=>{
 const endpoint="https://other.invalid/oauth-callback";
 const {start,call}=await setupAgy(t,endpoint);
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
test("Google one-time code uses stdin, no CLI input or arbitrary command",async t=>{
 const {call,start,completed}=await setup(t);
 const s=await start("gemini");const path="/login/"+s.session_id+"/callback";
 await assert.rejects(call("POST",path,{callback:"--help; sh"}));
 await call("POST",path,{callback:"4/test-once"});
 const done=await completed(s.session_id);
 assert.equal(done.recommended_chat.model,"gemini-3-flash");assert.equal(done.recommended_exec.model,"gemini-3-pro");
 assert.deepEqual(argumentsFor({engine:"gemini",model:"gemini-3-pro"},"","--test"),["--output-format","stream-json","--model","gemini-3-pro","--prompt=--test"]);
});
test("cancel, supersede and expiry kill login groups; no traversal or symlink",async t=>{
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
 await symlink(join(env.SKIFF_USER_CLI_HOMES_DIR,alice),join(env.SKIFF_USER_CLI_HOMES_DIR,bob));
 await assert.rejects(userLocation(bob,"agy",env));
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
