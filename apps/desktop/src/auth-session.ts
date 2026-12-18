import {readFileSync,writeFileSync,renameSync,rmSync} from "node:fs";
import type {ServerSettings} from "./server-settings";
export type Session = {token:string;refreshToken?:string;email:string;name?:string;expiresAt:number;gateway:string;clientId:string;loginId?:string};
export type PublicSession=Omit<Session,"refreshToken">;
export type DesktopAuthState={status:"signed_out"|"restoring"|"authenticated";session:PublicSession|null;email?:string;name?:string;gateway?:string;clientId?:string;loginId?:string;error?:string};
export type AccountToken={token:string;expiresAt:number};
type Encryption={isEncryptionAvailable():boolean;encryptString(value:string):Buffer;decryptString(value:Buffer):string;getSelectedStorageBackend?():string};
const advance=120_000;
const accountAdvance=60_000;
const retryDelays=[1_000,2_000,4_000,8_000,15_000];
const restoreTimeout=4_000;
// Only the OS-encrypted rolling refresh credential and account labels are
// persisted; an access token is obtained anew after application restart.
export class AuthSessionStore {
 private current:Session|null=null;
 private disposed=false;
 private refreshQueue:Promise<unknown>=Promise.resolve();
 private account:AccountToken|null=null;
 private timer?:ReturnType<typeof setTimeout>;
 private epoch=0;
 private retryAttempt=0;
 private lastError="";
 private stateVersion=0;
 constructor(private file:string|null,private crypto:Encryption, private settings:()=>ServerSettings,private request:(url:string,init:RequestInit)=>Promise<Response>,private changed:(value:PublicSession|null)=>void,private stateChanged?:(value:DesktopAuthState)=>void){}
 private available(){return this.crypto.isEncryptionAvailable()&&this.crypto.getSelectedStorageBackend?.()!=="basic_text";}
 private persist(){
  // Development/ad-hoc builds keep refresh credentials in memory only.
  if(!this.file)return;
  if(!this.current?.refreshToken||!this.available()){rmSync(this.file,{force:true});return;}
  const {refreshToken,email,name,gateway,clientId,loginId}=this.current;
  const temporary=this.file+".tmp";writeFileSync(temporary,this.crypto.encryptString(JSON.stringify({refreshToken,email,name,gateway,clientId,loginId})),{mode:0o600});renameSync(temporary,this.file);
 }
 publicSession():PublicSession|null {if(!this.current?.token)return null;const {refreshToken:_,...value}=this.current;return value;}
 authState():DesktopAuthState {
  if(this.current){
   const {email,name,gateway,clientId,loginId}=this.current;
   const identity={email,name,gateway,clientId,loginId};
   if(this.current.token)return {status:"authenticated",session:this.publicSession(),...identity};
   if(this.current.refreshToken)return {status:"restoring",session:null,...identity,error:this.lastError||undefined};
  }
  return {status:"signed_out",session:null};
 }
 private notifyState():DesktopAuthState {
  const state=this.authState();
  this.stateVersion++;
  try{this.stateChanged?.(state);}catch{/* The renderer may have closed while restoring. */}
  return state;
 }
 private cancelTimer(){clearTimeout(this.timer);this.timer=undefined;}
 private resetRetry(){this.retryAttempt=0;this.lastError="";}
 private schedule(delay?:number){
  this.cancelTimer();
  if(!this.disposed&&this.current?.refreshToken)this.timer=setTimeout(()=>{this.timer=undefined;void this.refresh().catch(()=>{});},delay??Math.max(1000,this.current.expiresAt-Date.now()-advance));
  this.timer?.unref();
 }
 private retryAfterFailure(){
  this.lastError="暂时无法连接服务器恢复登录，将自动重试。";
  this.schedule(retryDelays[this.retryAttempt]);
  this.retryAttempt=Math.min(this.retryAttempt+1,retryDelays.length-1);
  this.notifyState();
 }
 store(value:Session){
  const settings=this.settings();if(!value||typeof value.token!=="string"||!value.token||value.token.length>32768||typeof value.email!=="string"||value.email.length>1024||typeof value.expiresAt!=="number"||!Number.isFinite(value.expiresAt)||value.gateway!==settings.baseUrl||value.clientId!==settings.clientId||(value.refreshToken!==undefined&&(typeof value.refreshToken!=="string"||value.refreshToken.length>32768)))throw Error("Invalid desktop authentication session");
  this.epoch++;this.account=null;this.current=value;this.resetRetry();this.persist();this.schedule();const result=this.publicSession();this.changed(result);this.notifyState();return result;
 }
 async restore(){
  if(this.current)return this.publicSession();
  if(!this.file)return null;
  let ciphertext:Buffer;
  try{ciphertext=readFileSync(this.file);}catch{return null;}
  if(!this.available())return null;
  // A temporarily unavailable OS keychain must not erase the ciphertext.
  let plaintext:string;
  try{plaintext=this.crypto.decryptString(ciphertext);}catch{return null;}
  try{const entry=JSON.parse(plaintext);const s=this.settings();if(entry.gateway!==s.baseUrl||entry.clientId!==s.clientId||typeof entry.refreshToken!=="string"||!entry.refreshToken){this.clear();return null;}this.current={...entry,token:"",expiresAt:0};}
  catch{rmSync(this.file,{force:true});return null;}
  this.notifyState();
  try{return await this.refresh();}catch{return null;}
 }
 async retryRestore():Promise<DesktopAuthState>{
  const version=this.stateVersion;
  this.cancelTimer();this.resetRetry();
  try{
   if(this.current?.refreshToken)await this.refresh();
   else await this.restore();
  }catch{/* refresh() retains credentials and schedules retries on temporary failure. */}
  // A refresh or restore may already have published the latest state.
  return version===this.stateVersion?this.notifyState():this.authState();
 }
 // Both audiences rotate the same refresh credential. Read it only after
 // entering the queue, and ignore work from a login that has since ended.
 private withRefreshLock<T>(work:()=>Promise<T|null>):Promise<T|null>{
  const epoch=this.epoch;
  const result=this.refreshQueue.then(()=>!this.disposed&&this.epoch===epoch?work():null);
  this.refreshQueue=result.catch(()=>undefined);
  return result;
 }
 private async businessExchange(start:Session){
  // Restoring without a Bearer must not block cold startup or recovery behind
  // a black-holed proxy. Bound the whole exchange, including response parsing.
  const controller=start.token?undefined:new AbortController();
  const exchange=async()=>{
   const response=await this.request(start.gateway+"/oauth2/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:start.refreshToken!,client_id:start.clientId,resource:start.gateway+"/api/skiff"}),...(controller?{signal:controller.signal}:{})});
   const body=await response.json().catch(()=>({}));
   return {response,body};
  };
  if(!controller)return exchange();
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
   return await Promise.race([exchange(),new Promise<never>((_,reject)=>{
    timer=setTimeout(()=>{reject(Error("Login renewal timed out"));controller.abort();},restoreTimeout);
    timer.unref();
   })]);
  }finally{clearTimeout(timer);}
 }
 refresh(rejected?:string):Promise<PublicSession|null>{
  return this.withRefreshLock(async()=>{
   const start=this.current,epoch=this.epoch;
   if(!start)return null;
   if(rejected&&start.token!==rejected&&start.expiresAt>Date.now())return this.publicSession();
   if(!rejected&&start.expiresAt>Date.now()+advance){if(!this.timer)this.schedule();return this.publicSession();}
   if(!start.refreshToken){this.clear();return null;}
   try{
    const {response,body}=await this.businessExchange(start);if(this.epoch!==epoch)return null;
    if(!response.ok){if(["invalid_grant","invalid_token","login_required"].includes(body.error)){this.clear();return null;}throw Error("Login renewal unavailable");}
    if(typeof body.access_token!=="string"||!body.access_token)throw Error("Missing access token");
    this.current={...start,token:body.access_token,refreshToken:body.refresh_token||start.refreshToken,expiresAt:Date.now()+(body.expires_in||900)*1000};this.persist();this.resetRetry();this.schedule();const result=this.publicSession();this.changed(result);this.notifyState();return result;
   }catch(error){
    // Do not retry an exchange from a login that has since ended or changed.
    // A failed explicit refresh of a live login must not replace its pending
    // ordinary renewal. A restore or timer-driven renewal has no such timer.
    if(this.epoch===epoch&&this.current?.refreshToken&&(!this.current.token||!this.timer))this.retryAfterFailure();
    throw error;
   }
  });
 }
 accountToken(rejected?:string):Promise<AccountToken|null>{
  if(this.account&&this.account.token===rejected)this.account=null;
  const cached=()=>this.account&&this.account.token!==rejected&&this.account.expiresAt>Date.now()+accountAdvance?this.account:null;
  if(!this.current)return Promise.resolve(null);
  const existing=cached();
  if(existing)return Promise.resolve(existing);
  return this.withRefreshLock(async()=>{
   const start=this.current,epoch=this.epoch;
   if(!start)return null;
   const existing=cached();
   if(existing)return existing;
   if(!start.refreshToken)throw Error("Account token renewal requires a refresh token");
   const response=await this.request(start.gateway+"/oauth2/token",{method:"POST",credentials:"omit",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:start.refreshToken,client_id:start.clientId,resource:start.gateway.replace(/\/+$/,"")+"/api/me",scope:"account:read account:write"})});
   const body=await response.json().catch(()=>({}));if(this.epoch!==epoch)return null;
   if(!response.ok){
    if(["invalid_grant","invalid_token","login_required"].includes(body.error)){this.clear();return null;}
    const code=typeof body.error==="string"&&/^[a-z_]+$/.test(body.error)?": "+body.error:"";
    throw Error("Account token renewal unavailable (HTTP "+response.status+code+")");
   }
   if(typeof body.refresh_token!=="string"||!body.refresh_token)throw Error("Missing account refresh token");
   // Persist the rotated credential before exposing the account Bearer.
   // The runner and renderer continue using the existing business Bearer.
   this.current={...start,refreshToken:body.refresh_token};this.persist();
   if(typeof body.access_token!=="string"||!body.access_token||!Number.isFinite(body.expires_in)||body.expires_in<=0)throw Error("Invalid account access token response");
   this.account={token:body.access_token,expiresAt:Date.now()+body.expires_in*1000};
   return this.account;
  });
 }
 clear(){this.epoch++;this.cancelTimer();this.resetRetry();this.current=null;this.account=null;if(this.file){rmSync(this.file,{force:true});rmSync(this.file+".tmp",{force:true});}this.changed(null);this.notifyState();}
 // Don't invalidate the in-flight exchange: the server may already have rotated.
 dispose(){this.disposed=true;this.cancelTimer();return this.refreshQueue;}
}
