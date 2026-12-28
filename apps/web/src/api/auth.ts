import { clearInviteHint, inviteHint, normalizeInvite } from "./loginInvite";
import { seatSubscriptionRequests } from "#workspace";
import { basePath, callbackPath, nativeCallback, operationsPath } from "../routes";
import { desktop, type DesktopAuthState } from "../desktop";
import { isPreviewMode } from "./mode";
import { currentLanguage, requestLanguage } from "../preferences";
const tokenKey = "skiff.auth.session";
const pendingKey = "skiff.auth.pending";
const signedOutKey = "skiff.auth.signed-out";
const ssoAttemptKey = "skiff.auth.sso-attempt";
const ssoAttemptWindow = 10_000;
let signedOutInPage = false;
let silentSsoSettled = false;
export type AuthSession = { token: string; email: string; name?: string; expiresAt: number; refreshToken?: string; gateway?: string; clientId?: string; loginId?:string };
let desktopSession: AuthSession | null = null;
let desktopAuthState: DesktopAuthState = {status:"signed_out",session:null};
let desktopStateRevision = 0;
let desktopAuthDisposers: (()=>void)[] = [];
let desktopSignOut = false;
let restoreFlight: Promise<DesktopAuthState> | undefined;
let refreshFlight: Promise<AuthSession|null> | undefined;
let generation = 0;
export const authGeneration = () => generation;
const browserSessionInterval = 5 * 60_000;
const browserSessionTimeout = 10_000;
type BrowserSessionRenewal = {
  identity: string;
  epoch: number;
  renewedAt?: number;
  flight?: Promise<void>;
  controller?: AbortController;
};
let browserSessionRenewal: BrowserSessionRenewal | undefined;
function resetBrowserSessionRenewal() {
  browserSessionRenewal?.controller?.abort();
  browserSessionRenewal = undefined;
}

// Cookie renewal runs independently of bearer rotation. Only an explicit 401
// for this still-current browser login is authoritative about SSO expiry.
export function renewBrowserSession(): Promise<void> {
  if (desktop || isPreviewMode() || typeof document === "undefined" ||
      typeof window === "undefined" || document.visibilityState === "hidden") return Promise.resolve();
  const identity = authIdentity();
  if (!identity) return Promise.resolve();
  if (browserSessionRenewal?.identity !== identity || browserSessionRenewal.epoch !== generation) {
    resetBrowserSessionRenewal();
    browserSessionRenewal = { identity, epoch: generation };
  }
  const renewal = browserSessionRenewal;
  if (renewal.flight) return renewal.flight;
  if (renewal.renewedAt !== undefined && Date.now() - renewal.renewedAt < browserSessionInterval) return Promise.resolve();
  const controller = new AbortController();
  renewal.controller = controller;
  const timer = setTimeout(() => controller.abort(), browserSessionTimeout);
  renewal.flight = (async () => {
    try {
      const response = await fetch("/oauth2/browser-session", {
        method: "POST", credentials: "include", cache: "no-store", redirect: "error",
        headers: { Accept: "application/json" }, signal: controller.signal,
      });
      if(response.status===401 && !controller.signal.aborted && renewal===browserSessionRenewal &&
          renewal.epoch===generation && identity===authIdentity()){
        clearAuth();
        return;
      }
      const value = response.ok ? await response.json() : null;
      renewal.renewedAt = value?.protocol_version === 1 && value.active === true ? Date.now() : undefined;
    } catch {
      renewal.renewedAt = undefined;
    } finally {
      clearTimeout(timer);
    }
  })().finally(() => {
    renewal.flight = undefined;
    renewal.controller = undefined;
  });
  return renewal.flight;
}
type AccountToken = { token: string; expiresAt: number };
let accountToken: (AccountToken & { identity: string }) | undefined;
let refreshQueue: Promise<unknown> = Promise.resolve();
function serializeRefresh<T>(work: () => Promise<T>): Promise<T> {
  const run = () => {
    const locks = globalThis.navigator?.locks;
    return locks && !desktop ? locks.request("skiff.auth.refresh." + gateway, work) : work();
  };
  const next = refreshQueue.then(run, run);
  refreshQueue = next.catch(() => {});
  return next;
}

let refreshTimer: ReturnType<typeof setTimeout> | undefined;
const advance = 120_000;
const storage = () => {try{const local=globalThis.localStorage;if(typeof local?.getItem==="function"&&typeof local?.setItem==="function")return local;}catch{/* storage unavailable */}return sessionStorage;};
const configuredGateway = import.meta.env.VITE_GATEWAY_URL;
const authBase=(import.meta.env.VITE_API_BASE||"").replace(/\/$/,"");
export let gateway = (configuredGateway || (import.meta.env.DEV ? "http://127.0.0.1:28130" : globalThis.location?.origin) || "http://127.0.0.1:28130").replace(/\/$/, "");
let oidcClient = import.meta.env.VITE_OIDC_CLIENT_ID || "skiff-client";
const identityOf=(session:AuthSession|null|undefined)=>session?(session.loginId||JSON.stringify([session.gateway||gateway,session.clientId||oidcClient,session.email])):"";
function storedIdentity(value:string|null){try{return identityOf(JSON.parse(value||"null"));}catch{return "";}}
export const authIdentity=()=>identityOf(getAuth());
export const getDesktopAuthState=()=>desktopAuthState;
export const isDesktopAuthRestoring=()=>desktopAuthState.status==="restoring";
export const desktopAuthIdentity=(state=desktopAuthState)=>state.status==="signed_out"?"":(
  state.loginId||state.session?.loginId||
  JSON.stringify([state.gateway||state.session?.gateway||gateway,state.clientId||state.session?.clientId||oidcClient,state.email||state.session?.email||""])
);

function sessionState(session:AuthSession|null):DesktopAuthState {
  return session ? {status:"authenticated",session,email:session.email,name:session.name,gateway:session.gateway,clientId:session.clientId,loginId:session.loginId} : {status:"signed_out",session:null};
}
function updateDesktopAuth(value:DesktopAuthState, emitLegacy=true) {
  const before=desktopAuthState;
  const previousIdentity=desktopAuthIdentity(before), nextIdentity=desktopAuthIdentity(value);
  if(JSON.stringify(before)===JSON.stringify(value))return;
  desktopAuthState=value;
  desktopSession=value.session;
  desktopStateRevision++;
  const identityChanged=previousIdentity!==nextIdentity;
  if(identityChanged||before.status!==value.status){generation++;accountToken=undefined;}
  const send=(name:string)=>globalThis.window?.dispatchEvent(new Event(name));
  send("skiff:auth-state-changed");
  if(!emitLegacy)return;
  if(value.status==="authenticated"&&(before.status!=="authenticated"||identityChanged))send("skiff:auth-restored");
  else if((value.status==="signed_out"&&before.status!=="signed_out") ||
    (value.status==="restoring"&&(before.status==="authenticated"||before.status==="restoring"&&identityChanged)))send("skiff:auth-cleared");
}
export async function initializeDesktopAuth() {
  if (!desktop) return;
  const bridge=desktop;
  desktopAuthDisposers.forEach(dispose=>dispose());
  desktopAuthDisposers=[];
  const config = await desktop.serverSettings();
  gateway = config.baseUrl;
  oidcClient = config.clientId;
  // Subscribe before the initial reads: a restore may finish while IPC is in flight.
  let receivedState=false;
  const stateDispose=bridge.onAuthState?.(value=>{
    if(desktopSignOut)return;
    receivedState=true;
    updateDesktopAuth(value);
  });
  if(stateDispose)desktopAuthDisposers.push(stateDispose);
  const sessionDispose=bridge.onAuthSession?.(value=>{
    if(desktopSignOut)return;
    // The new channel disambiguates an absent session from an offline restore.
    // Its legacy null event must never turn "restoring" into "signed_out".
    if(receivedState&&bridge.onAuthState)return;
    if(!value&&isDesktopAuthRestoring())return;
    updateDesktopAuth(sessionState(value));
  });
  if(sessionDispose)desktopAuthDisposers.push(sessionDispose);
  const revision=desktopStateRevision;
  const session=bridge.authSession?.().catch(()=>null);
  const state=await bridge.authState?.().catch(()=>undefined);
  if(receivedState)return;
  if(state){receivedState=true;updateDesktopAuth(state);return;}
  const restored=await session;
  if(revision===desktopStateRevision&&bridge.authSession)updateDesktopAuth(sessionState(restored??null));
}
export function retryDesktopAuthRestore():Promise<DesktopAuthState> {
  if(!isDesktopAuthRestoring()||!desktop?.retryAuthRestore)return Promise.resolve(desktopAuthState);
  if(restoreFlight)return restoreFlight;
  const epoch=generation;
  const flight=desktop.retryAuthRestore().then(value=>{
    if(epoch===generation&&!desktopSignOut&&isDesktopAuthRestoring())updateDesktopAuth(value);
    return desktopAuthState;
  }).finally(()=>{if(restoreFlight===flight)restoreFlight=undefined;});
  restoreFlight=flight;
  return flight;
}
const redirect = () => desktop ? gateway + nativeCallback : import.meta.env.VITE_OIDC_REDIRECT_URI || gateway + callbackPath;
// Finish a previously started browser transaction after a root-path upgrade.
const callbackRedirect = () => !desktop && new URL(location.href).pathname === nativeCallback
  ? gateway + nativeCallback : redirect();
const resource = () => desktop ? gateway + "/api/skiff" : import.meta.env.VITE_OIDC_RESOURCE || gateway + "/api/skiff";
export function legacyLogin() {
  const url = new URL(gateway);
  return url.protocol === "http:" && ["127.0.0.1", "localhost", "[::1]"].includes(url.hostname);
}
export function getAuth(): AuthSession | null {
  if(desktop?.authSession||desktop?.authState)return desktopAuthState.status==="authenticated"?desktopSession:null;
  try {
    const data=JSON.parse(storage().getItem(tokenKey)||sessionStorage.getItem(tokenKey)||"null") as AuthSession|null;
    if(data && (!data.gateway || data.gateway===gateway && data.clientId===oidcClient) && (data.refreshToken || data.expiresAt>Date.now()))return data;
  }catch{/* invalid session */}
  return null;
}
async function saveAuth(value:AuthSession,newLogin=false){
  if(newLogin){clearInviteHint();generation++;accountToken=undefined;resetBrowserSessionRenewal();}
  const next={...value,gateway,clientId:oidcClient,...(newLogin?{loginId:crypto.randomUUID()}: {})};
  if(desktop?.storeAuthSession){updateDesktopAuth(sessionState(await desktop.storeAuthSession(next)));}
  else {storage().setItem(tokenKey,JSON.stringify(next));if(storage()!==sessionStorage)sessionStorage.removeItem(tokenKey);}
  signedOutInPage=false;
  sessionStorage.removeItem(signedOutKey);storage().removeItem(signedOutKey);
  if (newLogin && !desktop && !legacyLogin()) {
    // An explicit email-code login can also finish after an interrupted probe.
    sessionStorage.removeItem(pendingKey);
    sessionStorage.removeItem(ssoAttemptKey);
  }
  scheduleRefresh();
}
export function clearAuth() {
  clearInviteHint();
  generation++;accountToken=undefined;resetBrowserSessionRenewal();clearTimeout(refreshTimer);restoreFlight=undefined;
  updateDesktopAuth({status:"signed_out",session:null},false);
  storage().removeItem(tokenKey);sessionStorage.removeItem(tokenKey);sessionStorage.removeItem(pendingKey);
  globalThis.window?.dispatchEvent(new Event("skiff:auth-cleared"));
}
export async function signOut() {
  const user=getAuth();
  const browserSso = !desktop && !legacyLogin();
  if (browserSso) {
    signedOutInPage=true;
    sessionStorage.removeItem(ssoAttemptKey);
  }
  sessionStorage.removeItem(signedOutKey);storage().removeItem(signedOutKey);
  desktopSignOut=true;
  clearAuth();
  if(desktop?.clearAuthSession){try{await desktop.clearAuthSession();}finally{desktopSignOut=false;}}
  else if(user || browserSso){try{await fetch(authBase+"/api/logout",{method:"POST",credentials:"include",...(user?{headers:{Authorization:"Bearer "+user.token}}:{})});}catch{/* local sign-out is unconditional */}}
  desktopSignOut=false;
}
function scheduleRefresh(delay?:number){
  clearTimeout(refreshTimer);
  const current=getAuth();if(!current?.refreshToken || desktop?.authSession||desktop?.authState)return;
  refreshTimer=setTimeout(()=>{void refreshAccessToken().catch(()=>scheduleRefresh(15_000));},delay??Math.max(1000,current.expiresAt-Date.now()-advance));
}
export function startAuthRefresh() {
  scheduleRefresh();
  const foreground = () => { void renewBrowserSession(); };
  if (!desktop && !isPreviewMode()) {
    foreground();
    globalThis.document?.addEventListener("visibilitychange", foreground);
  }
  const sync = (e: StorageEvent) => {
    if (e.key !== tokenKey || desktop) return;
    const identityChanged = storedIdentity(e.oldValue) !== storedIdentity(e.newValue);
    if (identityChanged) { generation++; accountToken=undefined; resetBrowserSessionRenewal(); }
    if (!e.newValue) {
      signedOutInPage = true;
      sessionStorage.removeItem(tokenKey);
      sessionStorage.removeItem(ssoAttemptKey);
      clearTimeout(refreshTimer);
      window.dispatchEvent(new Event("skiff:auth-cleared"));
    } else {
      scheduleRefresh();
      if (identityChanged) {
        signedOutInPage = false;
        sessionStorage.removeItem(signedOutKey);
        storage().removeItem(signedOutKey);
        window.dispatchEvent(new Event("skiff:auth-restored"));
        foreground();
      }
    }
  };
  globalThis.window?.addEventListener("storage",sync);
  return () => {
    clearTimeout(refreshTimer);
    globalThis.window?.removeEventListener("storage",sync);
    globalThis.document?.removeEventListener("visibilitychange",foreground);
  };
}
export function refreshAccessToken(rejectedToken?:string):Promise<AuthSession|null>{
  if(refreshFlight)return refreshFlight;
  const identity=authIdentity();
  const work=async()=>{
    if(authIdentity()!==identity)return null;
    const epoch=generation;
    const current=getAuth();if(!current)return null;
    if(rejectedToken && current.token!==rejectedToken && current.expiresAt>Date.now())return current;
    if(desktop?.refreshAuthSession){
      const next=await desktop.refreshAuthSession(rejectedToken);
      if(epoch!==generation||authIdentity()!==identity)return getAuth();
      if(!next&&desktop.authState){
        const state=await desktop.authState().catch(()=>undefined);
        if(epoch!==generation||authIdentity()!==identity)return getAuth();
        if(!state)throw Error("暂时无法续签登录，请稍后重试");
        updateDesktopAuth(state);
        return getAuth();
      }
      if(next||!isDesktopAuthRestoring())updateDesktopAuth(sessionState(next));
      return desktopSession;
    }
    if(!current.refreshToken){if(rejectedToken||current.expiresAt<=Date.now())clearAuth();return getAuth();}
    if(!rejectedToken && current.expiresAt>Date.now()+advance){scheduleRefresh();return current;}
    const response=await fetch(authBase+"/oauth2/token",{method:"POST",credentials:"include",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",refresh_token:current.refreshToken,client_id:oidcClient,resource:resource()})});
    const data=await response.json().catch(()=>({}));
    if(epoch!==generation||authIdentity()!==identity)return null;
    if(!response.ok){if(data.error==="invalid_grant" || data.error==="invalid_token" || data.error==="login_required"){clearAuth();return null;}throw Error("暂时无法续签登录，请稍后重试");}
    if(typeof data.access_token!=="string"||!data.access_token)throw Error("认证网关没有颁发 access token");
    await saveAuth({...current,token:data.access_token,refreshToken:data.refresh_token||current.refreshToken,expiresAt:Date.now()+(data.expires_in||900)*1000});
    void renewBrowserSession();
    return getAuth();
  };
  // A rotating refresh token must also be serialized across browser tabs.
  refreshFlight=serializeRefresh(work).finally(()=>{refreshFlight=undefined;});
  return refreshFlight;
}
export function accountAuthToken(rejectedToken?: string): Promise<AccountToken | null> {
  const identity=authIdentity();
  if(!identity)return Promise.resolve(null);
  if(desktop) return desktop.accountAuthToken?.(rejectedToken) ?? Promise.resolve(null);
  return serializeRefresh(async () => {
    const current=getAuth(), epoch=generation;
    if(!current || authIdentity()!==identity)return null;
    if(accountToken?.identity===identity && accountToken.token!==rejectedToken && accountToken.expiresAt>Date.now()+30_000)return accountToken;
    if(accountToken?.identity===identity&&accountToken.token===rejectedToken)accountToken=undefined;
    if(!current.refreshToken)throw new AuthRequestError("Account access requires signing in again",401,0,"account_relogin_required");
    const response=await fetch(authBase+"/identity-api/oauth2/token",{method:"POST",credentials:"omit",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"refresh_token",client_id:oidcClient,refresh_token:current.refreshToken,resource:gateway+"/api/me",scope:"account:read account:write"})});
    const data=await response.json().catch(()=>({}));
    if(epoch!==generation||authIdentity()!==identity)return null;
    if(!response.ok){
      if(data.error==="invalid_grant"||data.error==="invalid_token"){clearAuth();return null;}
      throw new AuthRequestError(data.error_description||data.error||"Account access unavailable",response.status,0,data.error);
    }
    if(typeof data.refresh_token!=="string"||!data.refresh_token)throw Error("Missing rotated account refresh token");
    // Persist the rotated refresh token even if the access response is malformed.
    await saveAuth({...current,refreshToken:data.refresh_token});
    if(typeof data.access_token!=="string"||!data.access_token||!Number.isFinite(data.expires_in)||data.expires_in<=0)throw Error("Invalid account access token response");
    accountToken={token:data.access_token,expiresAt:Date.now()+data.expires_in*1000,identity};
    void renewBrowserSession();
    return accountToken;
  });
}
export async function clearDeletedAccount() {
  if(!desktop){
    signedOutInPage=true;
    sessionStorage.removeItem(ssoAttemptKey);
  }
  sessionStorage.removeItem(signedOutKey);storage().removeItem(signedOutKey);
  clearAuth();
  await desktop?.clearAuthSession?.();
}
export async function accountFetch(path: string, init: RequestInit = {}): Promise<Response> {
  if(gate?.blocked)throw new DOMException("Pending login","AbortError");
  if(!path.startsWith("/api/")||path.includes(".."))throw Error("Invalid account endpoint");
  const identity=authIdentity();
  const current=await accountAuthToken();
  const check=()=>{if(gate?.blocked||!identity||authIdentity()!==identity)throw new DOMException("Account changed","AbortError");};
  check();
  if(!current)throw Error("Account session expired");
  const send=(token:string)=>fetch((desktop?"":authBase)+"/identity-api"+path,{...init,redirect:"error",credentials:"omit",headers:{...Object.fromEntries(new Headers(init.headers)),Authorization:"Bearer "+token}});
  let response=await send(current.token);
  check();
  // An incorrect verification code is not a rejected bearer. An expired
  // account bearer can still be silently renewed during reauthentication.
  const verificationRejected=response.status===401&&path==="/api/reauth"&&(await response.clone().json().catch(()=>({}))).error==="reauthentication_failed";
  if(response.status===401 && !verificationRejected && !init.signal?.aborted){
    const next=await accountAuthToken(current.token);check();
    if(next)response=await send(next.token);
    check();
  }
  return response;
}
export async function validAuth():Promise<AuthSession|null>{
 const current=getAuth();if(!current)return null;
 if((current.refreshToken||desktop?.refreshAuthSession)&&current.expiresAt<=Date.now()+advance){try{return await refreshAccessToken();}catch(e){if(current.expiresAt>Date.now())return current;throw e;}}
 return current;
}
const seatRequests = new Set(["GET /api/me","GET /api/v1/seats","GET /api/v1/seats/stream",
  "POST /api/v1/seats/swap","POST /api/v1/seats/cancel","POST /api/v1/seats/logout"]);
export function seatRequestKey(url:string,method:string){
  if(method!=="GET"&&method!=="POST")return "";
  const prefix=new URL(authBase+"/",location.href).href.slice(0,-1);
  const absolute=url.startsWith("/")?location.origin+url:url;
  if(!absolute.startsWith(prefix+"/api/")||new URL(url,document.baseURI).href!==absolute)return "";
  const route=absolute.slice(prefix.length);
  return /^\/api(?:\/[a-zA-Z0-9_-]+)+$/.test(route)?method+" "+route:"";
}
type SeatGate = {readonly blocked:boolean;readonly subscriptionSignal?:AbortSignal;verify:()=>void};
let gate:SeatGate|undefined;
export function bindSeatGate(value:SeatGate){
 gate=value;
 return ()=>{if(gate===value)gate=undefined;};
}
export async function authorizedFetch(url:string,init:RequestInit={},allowRetry=true):Promise<Response>{
 const identity=authIdentity(),epoch=generation;
 const method=init.method??"GET";
 const key=gate?seatRequestKey(url,method):"";
 const subscription=gate?.blocked&&seatSubscriptionRequests.has(key)?gate.subscriptionSignal:undefined;
 const business=!seatRequests.has(key)&&!subscription;
 if(!business){
   const signal=subscription&&init.signal?AbortSignal.any([subscription,init.signal]):subscription??init.signal;
   init={...init,method,signal,cache:"no-store",redirect:"error"};
 }
 const check=()=>{
   if(authIdentity()!==identity||generation!==epoch||business&&gate?.blocked||
      subscription&&(subscription.aborted||subscription!==gate?.subscriptionSignal))
     throw new DOMException("登录身份已切换","AbortError");
 };
 check();
 const current=await validAuth();if(!current)throw Error("登录已过期，请重新登录");
 check();
 const send=(token:string)=>{
   const headers=new Headers(init.headers);
   headers.set("Accept-Language",requestLanguage());
   headers.set("X-Skiff-Client",desktop?"desktop":"web");
   headers.delete("Authorization");
   return fetch(url,{...init,headers:{...Object.fromEntries(headers),Authorization:"Bearer "+token}});
 };
 let response=await send(current.token);check();
 if(allowRetry&&response.status===401&&!init.signal?.aborted){const next=await refreshAccessToken(current.token);check();if(next)response=await send(next.token);check();}
 if(business&&response.status===423&&gate){
   const value=await response.clone().json().catch(()=>null);
   check();
   if(value?.code==="seat_pending"||value?.error==="seat_pending")gate?.verify();
 }
 return response;
}
export function wasSignedOut() {
  return signedOutInPage;
}
export function isAuthCallback() {
  return new URL(location.href).pathname === new URL(callbackRedirect()).pathname;
}
export const b64 = (bytes: Uint8Array) =>
  btoa(String.fromCharCode(...bytes))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
export const random = (n: number) => b64(crypto.getRandomValues(new Uint8Array(n)));
export class AuthRequestError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly retryAfter = 0,
    readonly code = "",
    readonly detail = message,
    readonly path = "",
  ) {
    super(message);
    this.name = "AuthRequestError";
  }
}
type LoginGrant = {redirect_uri: string; response_mode?: "query" | "form_post"; response_parameters: {code: string; state?: string}};
type InviteRequired = {status: "invite_required"; pending_invite_ticket: string; expires_in: number};
export type PendingInvite = {expiresAt: number; activate: (code: string) => Promise<void>};
export type LoginOption = {type: "google" | "apple" | "self"; provider_id: string; authorize_url: string};

function browserGrant(result: LoginGrant) {
  const target = new URL(result.redirect_uri);
  const params = result.response_parameters;
  if (target.origin !== location.origin || target.username || target.password || !params?.code ||
      ![callbackPath, nativeCallback, operationsPath, "/account/"].includes(target.pathname)) {
    throw new AuthRequestError("Invalid callback", 400, 0, "login_context_expired", "", "/login");
  }
  clearInviteHint();
  if (result.response_mode === "form_post") {
    const form = document.createElement("form");
    form.method = "post";
    form.action = target.href;
    for (const key of ["code", "state"] as const) {
      const value = params[key];
      if (value) form.append(Object.assign(document.createElement("input"), {type:"hidden", name:key, value}));
    }
    document.body.append(form);
    form.submit();
    return;
  }
  target.searchParams.set("code", params.code);
  if (params.state) target.searchParams.set("state", params.state);
  location.replace(target.href);
}

export class RemoteAuth {
  private challenge?: {
    identifier: string;
    verifier: string;
    state: string;
    id: string;
  };
  constructor(private base: string) {}
  private async request<T>(path: string, init?: RequestInit): Promise<T> {
    // Keep endpoint context, but not authorization query parameters.
    const endpoint = path.split("?")[0];
    let r: Response;
    try {
      r = await fetch(this.base.replace(/\/$/, "") + path, {
        credentials: "include", redirect: "error", cache: "no-store",
        ...init,
        headers: { Accept: "application/json", "Accept-Language": requestLanguage(), ...init?.headers },
      });
    } catch (error) {
      if (error instanceof TypeError) throw new AuthRequestError(error.message, 0, 0, "network_error", error.message, endpoint);
      throw error;
    }
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const code = data?.code || data?.error || "";
      const detail = data?.error_description || data?.error || "";
      const retry = r.headers.get("Retry-After");
      const delay = retry && !Number.isNaN(Number(retry)) ? Number(retry) : (Date.parse(retry || "") - Date.now()) / 1000;
      const retryAfter = Number.isFinite(delay) ? Math.max(0, Math.ceil(delay)) : 0;
      throw new AuthRequestError(detail || code || `Authentication failed (${r.status})`, r.status, retryAfter, code, detail, endpoint);
    }
    if (endpoint === "/login" && ((r.status === 202) !== (data?.status === "invite_required") ||
        r.status === 202 && (!data.pending_invite_ticket || typeof data.pending_invite_ticket !== "string" ||
          data.pending_invite_ticket.length > 128 || !Number.isInteger(data.expires_in) || data.expires_in <= 0))) {
      throw new AuthRequestError("Invalid login", 400, 0, "login_context_expired");
    }
    return data as T;
  }
  invite(ticket: string, seconds = 600, finish: (grant: LoginGrant) => void | Promise<void> = browserGrant): PendingInvite {
    const expiresAt = ticket ? Date.now() + Math.min(seconds, 600) * 1000 : 0;
    const epoch = generation;
    return {expiresAt, activate: async code => {
      if (epoch !== generation || Date.now() >= expiresAt) throw new AuthRequestError("Expired", 400, 0, "invalid_invite_ticket");
      const result = await this.request<LoginGrant>("/login/activate", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({pending_invite_ticket:ticket, invite_code:normalizeInvite(code)}),
      });
      if (epoch !== generation) throw new DOMException("Account changed", "AbortError");
      await finish(result);
    }};
  }
  private async submitLogin(body: object, finish: (grant: LoginGrant) => void | Promise<void>): Promise<PendingInvite | void> {
    const result = await this.request<LoginGrant | InviteRequired>("/login", {
      method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body),
    });
    if (result && "status" in result && result.status === "invite_required") {
      return this.invite(result.pending_invite_ticket, result.expires_in, finish);
    }
    if (!result || !("response_parameters" in result)) throw new AuthRequestError("Invalid login", 400, 0, "login_context_expired");
    await finish(result);
  }
  async loginOptions(query = new URLSearchParams({client_id:oidcClient, redirect_uri:redirect()})) {
    const params = new URLSearchParams();
    for (const name of ["client_id","redirect_uri","scope","resource","state","nonce","prompt","max_age","login_hint","response_mode","claims","code_challenge","code_challenge_method"]) {
      const value = query.get(name);
      if (value) params.set(name, value);
    }
    const result = await this.request<{login_options: LoginOption[]}>("/oauth2/login-options?" + params);
    return result.login_options.filter(option => ["self", "google", "apple"].includes(option.type));
  }
  // A server-issued browser challenge belongs to the requesting OIDC client,
  // never to the workbench token store. Only the Identity response can select
  // the registered redirect; never take a destination from the login URL.
  browserLogin(challenge: string, providers?: URLSearchParams) {
    return {
      requestCode: (identifier: string) => this.request<void>("/login/codes", {
        method: "POST", headers: {"Content-Type": "application/json"},
        body: JSON.stringify({login_challenge: challenge, identifier}),
      }),
      verifyCode: (identifier: string, verification_code: string) =>
        this.submitLogin({login_challenge:challenge, identifier, verification_code}, browserGrant),
      loginOptions: providers ? () => this.loginOptions(providers) : undefined,
      beginLogin: async (option?: LoginOption) => {
        if (!option) return;
        const target = new URL(option.authorize_url, location.origin);
        if (target.origin !== location.origin || target.pathname !== "/oauth2/authorize" || target.username || target.password) {
          throw new AuthRequestError("Invalid provider", 400, 0, "login_context_expired");
        }
        location.assign(target.href);
      },
    };
  }
  private async authorization(silent = false, external = false) {
    const verifier = random(64), state = desktop && external ? "paico-desktop." + random(24) : random(32), nonce = random(32);
    const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier));
    const pending = { verifier, state, nonce, gateway, clientId: oidcClient, redirect: redirect(), createdAt: Date.now(), ...(silent ? { silent: true } : {}) };
    const params = new URLSearchParams({
      client_id: oidcClient, response_type: "code", redirect_uri: pending.redirect,
      scope: "openid profile skiff.access", resource: resource(), state, nonce,
      code_challenge: b64(new Uint8Array(digest)), code_challenge_method: "S256",
    });
    if (silent) params.set("prompt", "none");
    return { pending, url: gateway + "/oauth2/authorize?" + params };
  }
  async beginLogin(option?: LoginOption) {
    const { pending, url } = await this.authorization(false, !!option);
    const target = new URL(url);
    if (option) {
      target.searchParams.set("identity_provider", option.provider_id);
      target.searchParams.set("prompt", "login");
    }
    if (desktop && inviteHint()) target.searchParams.set("invite", inviteHint());
    sessionStorage.setItem(pendingKey, JSON.stringify(pending));
    if (desktop) await desktop.authorize(target.href);
    else location.assign(target.href);
  }
  async trySilentLogin(): Promise<boolean> {
    const eligible = () => !desktop && !legacyLogin() && !getAuth() &&
      !isAuthCallback() && !wasSignedOut() && !silentSsoSettled;
    if (!eligible()) return false;
    const lastAttempt = sessionStorage.getItem(ssoAttemptKey);
    if (lastAttempt && Date.now() - Number(lastAttempt) < ssoAttemptWindow) {
      // A proxy may have returned the browser to the shell instead of the callback.
      silentSsoSettled = true;
      return false;
    }
    const { pending, url } = await this.authorization(true);
    // The PKCE digest is asynchronous; sign-out or another load may have won.
    if (!eligible()) return false;
    sessionStorage.setItem(pendingKey, JSON.stringify(pending));
    sessionStorage.setItem(ssoAttemptKey, String(Date.now()));
    silentSsoSettled = true;
    location.assign(url);
    return true;
  }
  async completeLogin(): Promise<void> {
    const url = new URL(location.href);
    if (!desktop && !isAuthCallback()) return;
    const browserSso = !desktop && !legacyLogin();
    if (browserSso) {
      // Both a completed probe and an invalid callback end this page's probe.
      silentSsoSettled = true;
      sessionStorage.removeItem(ssoAttemptKey);
    }
    if (!url.searchParams.has("code") && !url.searchParams.has("error")) {
      if (browserSso) {
        sessionStorage.removeItem(pendingKey);
        history.replaceState({}, "", basePath);
        throw new AuthRequestError("Missing authorization code", 400, 0, "login_context_expired", "", "/oauth2/callback");
      }
      return;
    }
    const callback = callbackRedirect();
    const saved = sessionStorage.getItem(pendingKey);
    sessionStorage.removeItem(pendingKey);
    history.replaceState({}, "", basePath);
    const pending = JSON.parse(saved || "null");
    const callbackError = url.searchParams.get("error") || "";
    const noSsoSession = browserSso && !url.searchParams.has("code") &&
      ["login_required", "interaction_required", "consent_required"].includes(callbackError);
    // Browser history may revisit an already-consumed silent callback.
    if (noSsoSession && !pending) return;
    if (!pending || pending.gateway !== gateway || pending.clientId !== oidcClient ||
        pending.redirect !== callback || Date.now() - pending.createdAt > 15 * 60_000 ||
        !pending.state || pending.state !== url.searchParams.get("state")) throw new AuthRequestError("Invalid authorization callback", 400, 0, "login_context_expired", "", "/oauth2/callback");
    if (url.searchParams.has("error")) {
      if (noSsoSession && pending.silent === true) return;
      const code = callbackError;
      const detail = url.searchParams.get("error_description") || code;
      throw new AuthRequestError(detail, 400, 0, code, detail, "/oauth2/callback");
    }
    const code = url.searchParams.get("code");
    if (!code) throw new AuthRequestError("Missing authorization code", 400, 0, "login_context_expired", "", "/oauth2/callback");
    const token = await this.request<{access_token: string; expires_in?: number; refresh_token?:string; id_token?:string}>("/oauth2/token", {
      method: "POST",
      headers: {"Content-Type": "application/x-www-form-urlencoded"},
      body: new URLSearchParams({grant_type:"authorization_code", code, redirect_uri: callback, client_id: oidcClient, code_verifier:pending.verifier, resource: resource()}),
    });
    if (!token.access_token) throw new AuthRequestError("Missing access token", 502, 0, "server_error", "", "/oauth2/token");
    // The ID token returned by the trusted token endpoint supplies display
    // labels only. Skiff authorization uses the resource-bound access token.
    let profile: {name?:string; preferred_username?:string; email?:string} = {};
    try {
      const payload = token.id_token?.split(".")[1];
      if (payload) profile = JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(payload.replace(/-/g,"+").replace(/_/g,"/")), c=>c.charCodeAt(0))));
    } catch { /* labels are optional */ }
    await saveAuth({token:token.access_token,refreshToken:token.refresh_token,email:profile.email || profile.preferred_username || "", name:profile.name || profile.preferred_username || (currentLanguage() === "zh" ? "派派协作用户" : "PaiCo user"), expiresAt:Date.now() + (token.expires_in || 900) * 1000},true);
    sessionStorage.removeItem(signedOutKey);
  }
  async requestCode(identifier: string) {
    this.challenge = undefined;
    identifier = identifier.trim().toLowerCase();
    const verifier = random(64),
      state = random(24);
    const digest = await crypto.subtle.digest(
      "SHA-256",
      new TextEncoder().encode(verifier),
    );
    const params = new URLSearchParams({
      client_id: oidcClient,
      identity_provider: "self",
      response_type: "code",
      redirect_uri: redirect(),
      scope: "openid profile skiff.access",
      resource: resource(),
      state,
      nonce: random(24),
      code_challenge: b64(new Uint8Array(digest)),
      code_challenge_method: "S256",
    });
    if (!desktop && !legacyLogin()) params.set("prompt", "login");
    const { login_challenge: id } = await this.request<{
      login_challenge: string;
    }>("/oauth2/authorize?" + params);
    if (!id) throw new AuthRequestError("Missing login challenge", 400, 0, "login_context_expired", "", "/oauth2/authorize");
    await this.request("/login/codes", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ identifier, login_challenge: id }),
    });
    this.challenge = { identifier, verifier, state, id };
  }
  async verifyCode(identifier: string, code: string) {
    if (!this.challenge || this.challenge.identifier !== identifier.trim().toLowerCase()) throw new AuthRequestError("Missing login challenge", 400, 0, "login_context_expired", "", "/login");
    const { verifier, state, id } = this.challenge;
    identifier = this.challenge.identifier;
    const clear = () => { if (this.challenge?.id === id) this.challenge = undefined; };
    const pending = await this.submitLogin({identifier, login_challenge:id, verification_code:code}, grant => {
      clear();
      return this.exchange(grant, identifier, state, verifier);
    });
    if (pending) clear();
    return pending;
  }
  private async exchange(result: LoginGrant, identifier: string, state: string, verifier: string) {
    if (
      result.redirect_uri !== redirect() ||
      result.response_parameters?.state !== state ||
      !result.response_parameters?.code
    ) {
      throw new AuthRequestError("Invalid authorization callback", 400, 0, "login_context_expired", "", "/login");
    }
    const token = await this.request<{
      access_token: string;
      expires_in?: number;
      refresh_token?: string;
    }>("/oauth2/token", {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: new URLSearchParams({
        grant_type: "authorization_code",
        code: result.response_parameters.code,
        redirect_uri: redirect(),
        client_id: oidcClient,
        code_verifier: verifier,
        resource: resource(),
      }),
    });
    if (!token.access_token) throw new AuthRequestError("Missing access token", 502, 0, "server_error", "", "/oauth2/token");
    await saveAuth({token:token.access_token, refreshToken:token.refresh_token, email:identifier,expiresAt:Date.now()+(token.expires_in||900)*1000},true);
  }
}
