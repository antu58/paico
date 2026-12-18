const { resolveDesktopTestUserData } = require("./auth-session-harness.cjs");
const {test}=require('node:test');const assert=require('node:assert/strict');const {readFileSync,existsSync}=require('node:fs');const {join}=require('node:path');const {randomBytes,createCipheriv,createDecipheriv}=require('node:crypto');const {AuthSessionStore}=require('../dist/auth-session');
const key=randomBytes(32),encryption={isEncryptionAvailable:()=>true,encryptString(value){const iv=randomBytes(12),cipher=createCipheriv('aes-256-gcm',key,iv);const encrypted=Buffer.concat([cipher.update(value),cipher.final()]);return Buffer.concat([iv,cipher.getAuthTag(),encrypted]);},decryptString(value){const decipher=createDecipheriv('aes-256-gcm',key,value.subarray(0,12));decipher.setAuthTag(value.subarray(12,28));return Buffer.concat([decipher.update(value.subarray(28)),decipher.final()]).toString();}};
test("temporary sessions never use the keychain and never persist credentials",async()=>{
 const settings={baseUrl:"https://fixture.example",clientId:"skiff-client"};
 const unexpected=()=>{throw Error("Keychain must not be accessed");};
 const make=()=>new AuthSessionStore(null,{isEncryptionAvailable:unexpected,encryptString:unexpected,decryptString:unexpected},()=>settings,async()=>Response.json({access_token:"refreshed"}),()=>{});
 const store=make();
 assert.equal(await store.restore(),null);
 assert.equal(store.store({token:"fixture",refreshToken:"refresh",email:"fixture@test",expiresAt:Date.now()+900000,gateway:settings.baseUrl,clientId:settings.clientId}).token,"fixture");
 assert.equal((await store.refresh("fixture")).token,"refreshed");
 store.dispose();
 const next=make();
 assert.equal(await next.restore(),null);
 next.clear();next.dispose();
});
test("temporarily unavailable keychain does not erase an existing encrypted session", async () => {
 const {userData:root,cleanup}=resolveDesktopTestUserData(),file=join(root,"session.enc");
 const settings={baseUrl:"https://fixture.example",clientId:"skiff-client"};
 const make=crypto=>new AuthSessionStore(file,crypto,()=>settings,async()=>Response.json({access_token:"renewed"}),()=>{});
 const original=make(encryption);
 try {
  original.store({token:"fixture",refreshToken:"fixture-refresh",email:"fixture@test",expiresAt:Date.now()+900000,gateway:settings.baseUrl,clientId:settings.clientId});
  const ciphertext=readFileSync(file);
  let unavailableReads=0;
  const unavailable=make({...encryption,isEncryptionAvailable:()=>false,decryptString(){unavailableReads++;throw Error("Unavailable Keychain must not be read");}});
  assert.equal(await unavailable.restore(),null);
  assert.equal(unavailableReads,0);
  assert.deepEqual(readFileSync(file),ciphertext);
  unavailable.dispose();
  const denied=make({...encryption,decryptString(){throw Error("Keychain access denied");}});
  assert.equal(await denied.restore(),null);
  assert.deepEqual(readFileSync(file),ciphertext);
  denied.dispose();
  const restored=make(encryption);
  assert.equal((await restored.restore()).token,"renewed");
  restored.dispose();
 } finally {original.dispose();cleanup();}
});
test("a stale session from a retired server is not renewed against the public gateway", async () => {
 const {userData:root,cleanup}=resolveDesktopTestUserData(),file=join(root,"session.enc");
 const {loadServerSettings}=require("../dist/server-settings");
 const previous=loadServerSettings(false,{SKIFF_GATEWAY_URL:"http://127.0.0.1:28130"});
 const current=loadServerSettings(true,{});
 let requests=0;
 const make=settings=>new AuthSessionStore(file,encryption,()=>settings,async()=>{requests++;throw Error("Unexpected renewal");},()=>{});
 const legacy=make(previous), locked=make(current);
 try {
  legacy.store({token:"old-access",refreshToken:"old-refresh",email:"fixture@test",expiresAt:Date.now()+900000,gateway:previous.baseUrl,clientId:previous.clientId});
  legacy.dispose();
  assert.equal(await locked.restore(),null);
  assert.equal(requests,0);
  assert.equal(existsSync(file),false);
 } finally {legacy.dispose();locked.dispose();cleanup();}
});
test('encrypted session, restart refresh, single flight, runner callback and logout clear',async()=>{const {userData:root,cleanup}=resolveDesktopTestUserData(),file=join(root,'session.enc'),settings={baseUrl:'https://fixture.example',clientId:'skiff-client'},updates=[];let requests=0;const request=async(url,init)=>{assert.equal(url,settings.baseUrl+'/oauth2/token');assert.equal(init.body.get('client_id'),settings.clientId);assert.equal(init.body.get('resource'),settings.baseUrl+'/api/skiff');assert.equal(init.body.get('refresh_token'),'refresh-'+requests);requests++;await new Promise(r=>setTimeout(r,10));return Response.json({access_token:'new-'+requests,refresh_token:'refresh-'+requests,expires_in:900});};const make=()=>new AuthSessionStore(file,encryption,()=>settings,request,v=>updates.push(v?.token));let store=make();try{store.store({token:'initial',refreshToken:'refresh-0',email:'fixture@test',expiresAt:Date.now()+900000,gateway:settings.baseUrl,clientId:settings.clientId});assert.ok(!readFileSync(file).includes('refresh-0'));assert.ok(!readFileSync(file).includes('fixture@test'));store.dispose();store=make();assert.equal((await store.restore()).token,'new-1');const [a,b]=await Promise.all([store.refresh('new-1'),store.refresh('new-1')]);assert.equal(a.token,'new-2');assert.equal(b.token,'new-2');assert.equal(requests,2);assert.deepEqual(updates,['initial','new-1','new-2']);assert.equal(a.refreshToken,undefined);store.clear();assert.equal(existsSync(file),false);assert.equal(store.publicSession(),null);}finally{store.dispose();cleanup();}});

function accountFixture(t, request) {
 const {userData:root,cleanup}=resolveDesktopTestUserData(),file=join(root,"session.enc");
 const settings={baseUrl:"https://fixture.example:8443",clientId:"skiff-client"};
 const initial={token:"business-0",refreshToken:"refresh-0",email:"fixture@test",expiresAt:Date.now()+900000,gateway:settings.baseUrl,clientId:settings.clientId};
 const updates=[];
 const store=new AuthSessionStore(file,encryption,()=>settings,request,value=>updates.push(value?.token));
 t.after(()=>{store.dispose();cleanup();});
 store.store(initial);
 function persisted(refreshToken){
  assert.deepEqual(JSON.parse(encryption.decryptString(readFileSync(file))),{
   refreshToken,email:initial.email,gateway:initial.gateway,clientId:initial.clientId,
  });
  assert.equal(existsSync(file+".tmp"),false);
 }
 return {store,initial,settings,file,updates,persisted};
}
function deferred() {
 let resolve;
 const promise=new Promise(done=>{resolve=done;});
 return {promise,resolve};
}

function restoreFixture(t,request) {
 const {userData:root,cleanup}=resolveDesktopTestUserData(),file=join(root,"session.enc");
 const settings={baseUrl:"https://fixture.example",clientId:"skiff-client"};
 const initial={token:"initial",refreshToken:"persisted-refresh",email:"fixture@test",name:"Fixture User",expiresAt:Date.now()+900000,gateway:settings.baseUrl,clientId:settings.clientId,loginId:"fixture-login"};
 const states=[],updates=[];
 const make=()=>new AuthSessionStore(file,encryption,()=>settings,request,value=>updates.push(value),state=>states.push(state));
 const original=make();
 original.store(initial);original.dispose();
 states.length=0;updates.length=0;
 const ciphertext=readFileSync(file),store=make();
 t.after(()=>{store.dispose();cleanup();});
 return {store,file,ciphertext,states,updates,initial};
}

const settleTimers=()=>new Promise(resolve=>setImmediate(resolve));

test("cold-start network and server failures retain the credential and retry at 1/2/4/8/15 seconds, followed by immediate manual recovery",async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 let requests=0,online=false;
 const {store,file,ciphertext,states,updates,initial}=restoreFixture(t,async(_url,init)=>{
  assert.equal(init.body.get("refresh_token"),initial.refreshToken);
  requests++;
  if(online)return Response.json({access_token:"renewed",refresh_token:"rotated",expires_in:900});
  if(requests%2)return Promise.reject(Error("fixture network error with sensitive details"));
  return Response.json({error:"temporarily_unavailable"},{status:503});
 });
 assert.deepEqual(store.authState(),{status:"signed_out",session:null});
 const first=store.restore();
 assert.equal(store.authState().status,"restoring");
 assert.equal(await first,null);
 assert.equal(requests,1);
 const assertRestoring=()=>{
  const state=store.authState();
  assert.equal(state.status,"restoring");assert.equal(state.session,null);
  assert.equal(state.email,initial.email);assert.equal(state.name,initial.name);
  assert.equal(state.gateway,initial.gateway);assert.equal(state.clientId,initial.clientId);assert.equal(state.loginId,initial.loginId);
  assert.equal(Object.hasOwn(state,"refreshToken"),false);
  assert.match(state.error,/自动重试/);assert.doesNotMatch(state.error,/fixture|sensitive/);
  assert.deepEqual(states.at(-1),state);
  assert.deepEqual(readFileSync(file),ciphertext);
  assert.equal(store.publicSession(),null);assert.deepEqual(updates,[]);
 };
 assertRestoring();
 for(const delay of [1000,2000,4000,8000,15000,15000]){
  const before=requests;
  t.mock.timers.tick(delay-1);await settleTimers();assert.equal(requests,before);
  t.mock.timers.tick(1);await settleTimers();assert.equal(requests,before+1);
  assertRestoring();
 }
 // A failed manual retry cancels the old 15-second timer and resets its delay.
 let before=requests;
 assert.equal((await store.retryRestore()).status,"restoring");assert.equal(requests,before+1);
 assertRestoring();
 before=requests;
 t.mock.timers.tick(999);await settleTimers();assert.equal(requests,before);
 t.mock.timers.tick(1);await settleTimers();assert.equal(requests,before+1);
 assertRestoring();
 online=true;before=requests;
 const statesBefore=states.length;
 const recovered=await store.retryRestore();
 assert.equal(requests,before+1);
 assert.deepEqual(recovered,{status:"authenticated",session:store.publicSession(),email:initial.email,name:initial.name,gateway:initial.gateway,clientId:initial.clientId,loginId:initial.loginId});
 assert.equal(recovered.session.token,"renewed");assert.equal(recovered.session.refreshToken,undefined);
 assert.deepEqual(states.slice(statesBefore),[recovered]);assert.deepEqual(updates,[recovered.session]);
 assert.equal(JSON.parse(encryption.decryptString(readFileSync(file))).refreshToken,"rotated");
 t.mock.timers.tick(60_000);await settleTimers();assert.equal(requests,before+1);
});

for(const blackhole of ["request","response body"])test(`cold-start restore aborts a stalled ${blackhole} after four seconds and immediately starts backoff`,async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 const stalled=deferred();
 let requests=0,signal,finished=false;
 const {store,file,ciphertext,initial,states,updates}=restoreFixture(t,async(_url,init)=>{
  requests++;
  assert.equal(init.body.get("refresh_token"),initial.refreshToken);
  if(requests===1){
   signal=init.signal;
   return blackhole==="request"?stalled.promise:{ok:true,json:()=>stalled.promise};
  }
  return Response.json({access_token:"renewed",refresh_token:"rotated",expires_in:900});
 });
 const restore=store.restore().then(value=>{finished=true;return value;});
 await settleTimers();
 const expectedIdentity={email:initial.email,name:initial.name,gateway:initial.gateway,clientId:initial.clientId,loginId:initial.loginId};
 assert.deepEqual(store.authState(),{status:"restoring",session:null,...expectedIdentity,error:undefined});
 assert.deepEqual(states.at(-1),store.authState());assert.equal(requests,1);
 assert.ok(signal instanceof AbortSignal);assert.equal(signal.aborted,false);
 t.mock.timers.tick(3999);await settleTimers();assert.equal(finished,false);
 t.mock.timers.tick(1);await settleTimers();assert.equal(await restore,null);
 assert.equal(signal.aborted,true);assert.equal(requests,1);
 assert.equal(store.authState().status,"restoring");assert.match(store.authState().error,/自动重试/);
 assert.deepEqual(readFileSync(file),ciphertext);assert.deepEqual(updates,[]);
 t.mock.timers.tick(999);await settleTimers();assert.equal(requests,1);
 t.mock.timers.tick(1);await settleTimers();assert.equal(requests,2);
 const recovered=store.authState();
 assert.deepEqual(recovered,{status:"authenticated",session:store.publicSession(),...expectedIdentity});
 assert.equal(recovered.session.token,"renewed");
 assert.equal(recovered.session.refreshToken,undefined);assert.equal(recovered.refreshToken,undefined);
 // A late response after the abort must not overwrite the newer login.
 const late={access_token:"late",refresh_token:"late-refresh"};
 stalled.resolve(blackhole==="request"?Response.json(late):late);
 await settleTimers();assert.deepEqual(store.authState(),recovered);
 assert.equal(JSON.parse(encryption.decryptString(readFileSync(file))).refreshToken,"rotated");
});

test("automatic retry publishes restored authentication and resets backoff",async t=>{
 t.mock.timers.enable({apis:["setTimeout","Date"]});
 let requests=0;
 const {store,states,updates}=restoreFixture(t,async()=>{
  requests++;
  if([1,2,4].includes(requests))throw Error("Offline");
  return Response.json({access_token:"renewed-"+requests,expires_in:900});
 });
 assert.equal(await store.restore(),null);
 t.mock.timers.tick(1000);await settleTimers();
 assert.equal(store.authState().status,"restoring");
 t.mock.timers.tick(2000);await settleTimers();
 assert.equal(store.authState().status,"authenticated");assert.equal(store.publicSession().token,"renewed-3");
 assert.deepEqual(states.at(-1),store.authState());assert.deepEqual(updates,[store.publicSession()]);
 // Advance to ordinary renewal (two minutes before expiration).
 t.mock.timers.tick(780_000);await settleTimers();assert.equal(requests,4);
 // The successful restore reset backoff; the next failure starts at 1 second.
 t.mock.timers.tick(999);await settleTimers();assert.equal(requests,4);
 t.mock.timers.tick(1);await settleTimers();
 assert.equal(requests,5);assert.equal(store.publicSession().token,"renewed-5");
});

for(const error of ["invalid_grant","invalid_token","login_required"])test(`restore clears credentials immediately on ${error}`,async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 let requests=0;
 const {store,file,states,updates}=restoreFixture(t,async()=>{
  requests++;
  return Response.json({error},{status:400});
 });
 assert.equal(await store.restore(),null);
 assert.equal(requests,1);assert.equal(existsSync(file),false);
 assert.deepEqual(store.authState(),{status:"signed_out",session:null});
 assert.deepEqual(states.map(state=>state.status),["restoring","signed_out"]);
 assert.deepEqual(updates,[null]);
 t.mock.timers.tick(60_000);await settleTimers();assert.equal(requests,1);
 assert.deepEqual(await store.retryRestore(),{status:"signed_out",session:null});
});

test("an explicit rejection during a manual restore cancels the pending retry",async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 let requests=0;
 const {store,file,states,updates}=restoreFixture(t,async()=>{
  if(++requests===1)throw Error("Offline");
  return Response.json({error:"invalid_grant"},{status:400});
 });
 assert.equal(await store.restore(),null);
 assert.equal(store.authState().status,"restoring");
 assert.deepEqual(await store.retryRestore(),{status:"signed_out",session:null});
 assert.equal(existsSync(file),false);
 assert.equal(states.at(-1).status,"signed_out");assert.deepEqual(updates,[null]);
 t.mock.timers.tick(60_000);await settleTimers();assert.equal(requests,2);
});

test("logout while an initial restore is in flight prevents later retries",async t=>{
 t.mock.timers.enable({apis:["setTimeout"]});
 const started=deferred();
 let requests=0,rejectRequest;
 const {store,file,states}=restoreFixture(t,()=>{
  requests++;
  started.resolve();
  return new Promise((_resolve,reject)=>{rejectRequest=reject;});
 });
 const restoring=store.restore();
 await started.promise;
 store.clear();
 rejectRequest(Error("Offline"));
 assert.equal(await restoring,null);
 assert.equal(existsSync(file),false);
 assert.deepEqual(store.authState(),{status:"signed_out",session:null});
 assert.equal(states.at(-1).status,"signed_out");
 t.mock.timers.tick(60_000);await settleTimers();assert.equal(requests,1);
});

for(const first of ["business","account"])test(`quit waits for the active ${first} rotation and skips queued refreshes`,async t=>{
 const started=deferred(),reply=deferred();
 let requests=0;
 const {store,initial,persisted}=accountFixture(t,()=>{
  requests++;
  started.resolve();
  return reply.promise;
 });
 const active=first==="business"?store.refresh(initial.token):store.accountToken();
 await started.promise;
 const queued=first==="business"?store.accountToken():store.refresh(initial.token);
 let finished=false;
 const quit=store.dispose().then(()=>{finished=true;});
 await settleTimers();
 assert.equal(finished,false);
 reply.resolve(Response.json({access_token:"new",refresh_token:"refresh-1",expires_in:900}));
 await quit;
 persisted("refresh-1");
 assert.ok(await active);
 assert.equal(await queued,null);
 assert.equal(requests,1);
});

for(const first of ["business","account"])test(`business and account renewal share one rolling refresh queue (${first} first)`,async t=>{
 const gates=[deferred(),deferred()],started=[deferred(),deferred()],requests=[];
 let active=0,maxActive=0;
 const {store,initial,settings,updates,persisted}=accountFixture(t,async(url,init)=>{
  const index=requests.length;
  const audience=init.body.get("resource")===settings.baseUrl+"/api/me"?"account":"business";
  assert.equal(url,settings.baseUrl+"/oauth2/token");
  assert.equal(init.method,"POST");
  assert.equal(init.headers["Content-Type"],"application/x-www-form-urlencoded");
  assert.deepEqual(Object.fromEntries(init.body),{
   grant_type:"refresh_token",refresh_token:"refresh-"+index,client_id:settings.clientId,
   resource:settings.baseUrl+(audience==="account"?"/api/me":"/api/skiff"),
   ...(audience==="account"?{scope:"account:read account:write"}:{}),
  });
  requests.push(audience);
  maxActive=Math.max(maxActive,++active);
  started[index].resolve();
  await gates[index].promise;
  active--;
  return Response.json({access_token:audience+"-1",refresh_token:"refresh-"+(index+1),expires_in:900});
 });
 const exchange=audience=>audience==="business"?store.refresh(initial.token):store.accountToken();
 const second=first==="business"?"account":"business";
 const a=exchange(first),b=exchange(second),duplicate=exchange(second);
 await started[0].promise;
 assert.deepEqual(requests,[first]);
 gates[0].resolve();
 assert.equal((await a).token,first+"-1");
 await started[1].promise;
 assert.equal(store.publicSession().token,first==="business"?"business-1":initial.token);
 persisted("refresh-1");
 gates[1].resolve();
 assert.equal((await b).token,second+"-1");
 assert.equal((await duplicate).token,second+"-1");
 assert.deepEqual(requests,[first,second]);
 assert.equal(maxActive,1);
 assert.equal(store.publicSession().token,"business-1");
 assert.deepEqual(updates,[initial.token,"business-1"]);
 persisted("refresh-2");
 assert.equal((await store.accountToken()).token,"account-1");
 assert.equal(requests.length,2);
});

test("account token cache renews rejected and near-expiry tokens, and clears on logout or login replacement",async t=>{
 let count=0;
 const {store,initial,persisted,updates,file}=accountFixture(t,async(_url,init)=>{
  assert.equal(init.body.get("refresh_token"),"refresh-"+count);
  count++;
  return Response.json({access_token:"account-"+count,refresh_token:"refresh-"+count,expires_in:count===2?45:900});
 });
 const first=await store.accountToken();
 assert.equal(first.token,"account-1");
 assert.ok(first.expiresAt>Date.now()+60_000);
 assert.deepEqual(await store.accountToken(),first);
 assert.deepEqual(await store.accountToken("unrelated-token"),first);
 assert.equal(count,1);
 const retry=await Promise.all([store.accountToken(first.token),store.accountToken(first.token)]);
 // The second exchange expires within the renewal window, so the queued
 // caller refreshes again rather than returning an almost-expired token.
 assert.equal(retry[0].token,"account-2");
 assert.equal(retry[1].token,"account-3");
 assert.deepEqual(await store.accountToken(),retry[1]);
 persisted("refresh-3");
 assert.equal(store.publicSession().token,initial.token);
 assert.deepEqual(updates,[initial.token]);
 store.clear();
 assert.equal(await store.accountToken(),null);
 assert.equal(existsSync(file),false);
 assert.equal(store.publicSession(),null);
 store.store({...initial,token:"business-next",refreshToken:"refresh-3"});
 assert.equal((await store.accountToken()).token,"account-4");
 store.store({...initial,token:"business-replaced",refreshToken:"refresh-4"});
 assert.equal((await store.accountToken()).token,"account-5");
 persisted("refresh-5");
});

for (const [status,error] of [[403,"invalid_scope"],[400,"invalid_target"],[400,"unauthorized_client"],[401,"invalid_client"],[503,"temporarily_unavailable"]])
test(`account exchange HTTP ${status} ${error} preserves the business login and queue`,async t=>{
 let requests=0;
 const {store,initial,persisted,updates}=accountFixture(t,async(_url,init)=>{
  requests++;
  // An account failure must not change or lose the current refresh credential.
  assert.equal(init.body.get("refresh_token"),initial.refreshToken);
  if(requests===1)return Response.json({error},{status});
  return Response.json({access_token:"business-1",refresh_token:"refresh-1",expires_in:900});
 });
 const before=store.publicSession();
 const account=store.accountToken(),business=store.refresh(initial.token);
 await assert.rejects(account,new RegExp(error));
 assert.equal((await business).token,"business-1");
 assert.deepEqual(updates,[before.token,"business-1"]);
 persisted("refresh-1");
 assert.equal(requests,2);
});

for(const error of ["invalid_grant","invalid_token"])test(`account exchange ${error} clears the entire session and queued work`,async t=>{
 let requests=0;
 const {store,initial,file,updates}=accountFixture(t,async(_url,init)=>{
  assert.equal(init.body.get("refresh_token"),"refresh-"+requests);
  requests++;
  if(requests===1)return Response.json({access_token:"account-1",refresh_token:"refresh-1",expires_in:900});
  return Response.json({error},{status:400});
 });
 const first=await store.accountToken();
 const account=store.accountToken(first.token),business=store.refresh(initial.token);
 assert.equal(await account,null);
 assert.equal(await business,null);
 assert.equal(await store.accountToken(),null);
 assert.equal(store.publicSession(),null);
 assert.equal(existsSync(file),false);
 assert.deepEqual(updates,[initial.token,undefined]);
 assert.equal(requests,2);
});

test("clearing a login invalidates its in-flight account exchange and queued business refresh",async t=>{
 const started=deferred(),finish=deferred();
 let requests=0;
 const {store,initial,file}=accountFixture(t,async()=>{
  requests++;
  started.resolve();
  await finish.promise;
  return Response.json({access_token:"stale-account",refresh_token:"stale-refresh",expires_in:900});
 });
 const account=store.accountToken(),business=store.refresh(initial.token);
 await started.promise;
 store.clear();
 finish.resolve();
 assert.equal(await account,null);
 assert.equal(await business,null);
 assert.equal(await store.accountToken(),null);
 assert.equal(existsSync(file),false);
 assert.equal(requests,1);
});
